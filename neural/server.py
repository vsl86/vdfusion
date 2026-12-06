"""
vdfusion neural backend — CLIP ViT-B/32 frame embedding service.

POST /embed   — accepts multipart/form-data with image files, returns embeddings
GET  /health  — liveness probe
GET  /info    — model metadata

Runs on ONNX Runtime with CoreML execution provider on Apple Silicon,
falling back to CPU on any other platform.
"""

from __future__ import annotations

import io
import os
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Annotated

import threading
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Annotated

import numpy as np
from fastapi import FastAPI, File, UploadFile, HTTPException
from fastapi.responses import JSONResponse
import onnxruntime as ort
from PIL import Image

import sys

try:
    import coremltools as ct
    # CoreML is only available on macOS
    if sys.platform != "darwin":
        COREML_AVAILABLE = False
    else:
        COREML_AVAILABLE = True
except ImportError:
    COREML_AVAILABLE = False

from models_config import DEFAULT_MODEL_ID, MODEL_CONFIGS, get_model_config

# ---------------------------------------------------------------------------
# Constants & Active Model Selection
# ---------------------------------------------------------------------------

MODEL_DIR = Path(os.environ.get("MODEL_DIR", "/models"))
MODEL_ID = os.environ.get("NEURAL_MODEL", DEFAULT_MODEL_ID)
MODEL_CFG = get_model_config(MODEL_ID)

VISUAL_MODEL_ONNX = MODEL_DIR / MODEL_CFG["onnx_filename"]
VISUAL_MODEL_COREML = MODEL_DIR / f"{MODEL_CFG['coreml_prefix']}.mlpackage"
VISUAL_MODEL_MLMODELC = MODEL_DIR / f"{MODEL_CFG['coreml_prefix']}.mlmodelc"

import psutil

# First, check env vars, then apply defaults based on system memory
mem = psutil.virtual_memory()

# Check if env var is set; if not, set defaults based on system memory
compiled_batch_size_env = os.environ.get("COMPILED_BATCH_SIZE")
max_batch_env = os.environ.get("MAX_BATCH")
preprocess_workers_env = os.environ.get("PREPROCESS_WORKERS")
force_onnx_env = os.environ.get("FORCE_ONNX")

# Auto-enable FORCE_ONNX only when CoreML is unavailable. On low-memory Macs we
# instead use a smaller CoreML micro-batch and verify it with worker warmup.
if not COREML_AVAILABLE:
    FORCE_ONNX = True
    print(f"[neural] CoreML not available, auto-enabling FORCE_ONNX")
else:
    FORCE_ONNX = force_onnx_env == "1"

if compiled_batch_size_env is not None:
    COMPILED_BATCH_SIZE = int(compiled_batch_size_env)
else:
    if mem.total < 12 * 1024**3:
        # M1/M2 Air 8GB-class machines can hang in CoreML/ANE warmup at bs4.
        # Prefer a known-small micro-batch instead of probing upward.
        COMPILED_BATCH_SIZE = 2
    elif mem.total < 16 * 1024**3:
        COMPILED_BATCH_SIZE = 4
    elif mem.total < 32 * 1024**3:
        COMPILED_BATCH_SIZE = 16
    else:
        COMPILED_BATCH_SIZE = 32

if max_batch_env is not None:
    MAX_BATCH = int(max_batch_env)
else:
    # REST batch size is independent from the CoreML compiled micro-batch. Large
    # incoming requests are split into COMPILED_BATCH_SIZE chunks for ANE.
    MAX_BATCH = 32

if preprocess_workers_env is not None:
    PREPROCESS_WORKERS = int(preprocess_workers_env)
else:
    if mem.total < 16 * 1024**3:
        PREPROCESS_WORKERS = 1
    elif mem.total < 32 * 1024**3:
        PREPROCESS_WORKERS = 3
    else:
        PREPROCESS_WORKERS = 4

print(f"[neural] System memory: {mem.total / (1024**3):.1f} GB, using MAX_BATCH={MAX_BATCH}, PREPROCESS_WORKERS={PREPROCESS_WORKERS}, COMPILED_BATCH_SIZE={COMPILED_BATCH_SIZE}")

def _resolve_model_paths(cfg: dict) -> tuple[Path, bool]:
    onnx_path = MODEL_DIR / cfg["onnx_filename"]
    if FORCE_ONNX:
        return onnx_path, False

    prefix = cfg["coreml_prefix"]
    batch_specific_mlpackage = MODEL_DIR / f"{prefix}_bs{COMPILED_BATCH_SIZE}.mlpackage"
    batch_specific_mlmodelc = MODEL_DIR / f"{prefix}_bs{COMPILED_BATCH_SIZE}.mlmodelc"
    coreml_pkg = MODEL_DIR / f"{prefix}.mlpackage"
    coreml_c = MODEL_DIR / f"{prefix}.mlmodelc"

    if batch_specific_mlpackage.exists() and COREML_AVAILABLE:
        print(f"[neural] Found batch-specific MLModel package: {batch_specific_mlpackage}")
        return batch_specific_mlpackage, True
    if batch_specific_mlmodelc.exists() and COREML_AVAILABLE:
        print(f"[neural] Found batch-specific MLModelC: {batch_specific_mlmodelc}")
        return batch_specific_mlmodelc, True
    if coreml_pkg.exists() and COREML_AVAILABLE:
        return coreml_pkg, True
    if coreml_c.exists() and COREML_AVAILABLE:
        return coreml_c, True
    return onnx_path, False


VISUAL_MODEL, USE_COREML = _resolve_model_paths(MODEL_CFG)
print(f"[neural] Active model: {MODEL_ID} | Forced ONNX: {FORCE_ONNX}, Using CoreML: {USE_COREML}")

# Model-specific normalisation params
NORM_MEAN = np.array(MODEL_CFG["mean"], dtype=np.float32)
NORM_STD = np.array(MODEL_CFG["std"], dtype=np.float32)
INPUT_SIZE = int(MODEL_CFG["input_size"])

EMBEDDING_DIM = int(MODEL_CFG["embedding_dim"])
MODEL_NAME = MODEL_CFG["name"]
VERSION = "1.1.0"

# Parallel preprocessing with thread pool & thread safety lock for CoreML inference
_preprocess_executor = ThreadPoolExecutor(max_workers=PREPROCESS_WORKERS, thread_name_prefix="preprocess")
_inference_lock = threading.Lock()

# ---------------------------------------------------------------------------
# ONNX / CoreML session bootstrap
# ---------------------------------------------------------------------------

def _build_session(model_path: Path) -> object:
    """Create an inference session, preferring CoreML MLProgram/MLModelC via dedicated worker process."""
    global USE_COREML, VISUAL_MODEL

    if USE_COREML:
        print(f"[neural] Spawning CoreML worker process ({model_path.name}) for ANE acceleration…")
        try:
            from coreml_worker import CoreMLProcessBridge
            # Allow user to override compute units via COREML_COMPUTE_UNITS env var
            # Valid values: 0=CPU_ONLY, 1=CPU_AND_GPU, 2=CPU_AND_NE, 3=ALL
            compute_units_env = os.environ.get("COREML_COMPUTE_UNITS")
            compute_units = int(compute_units_env) if compute_units_env is not None else None
            startup_timeout = float(os.environ.get("COREML_STARTUP_TIMEOUT", "60"))
            predict_timeout = float(os.environ.get("COREML_PREDICT_TIMEOUT", "60"))
            bridge = CoreMLProcessBridge(
                model_path,
                compute_units=compute_units,
                compiled_batch_size=COMPILED_BATCH_SIZE,
                preferred_output=MODEL_CFG.get("preferred_output", "image_embeds"),
                startup_timeout=startup_timeout,
                predict_timeout=predict_timeout,
            )
            print(f"[neural] Loaded {model_path.name} via CoreML worker process!")
            return bridge
        except Exception as e:
            print(f"[neural] CoreML worker process failed ({e}). Falling back to ONNX Runtime…")
            print(
                f"[neural] Try smaller ANE footprint with: "
                f"COMPILED_BATCH_SIZE=2 MAX_BATCH={MAX_BATCH} PREPROCESS_WORKERS=1"
            )
            model_path = VISUAL_MODEL_ONNX
            VISUAL_MODEL = VISUAL_MODEL_ONNX
            USE_COREML = False

    # ONNX Runtime fallback
    print(f"[neural] Loading ONNX model ({model_path.name}) with CoreML provider…")

    available = ort.get_available_providers()
    print(f"[neural] Available providers: {available}")

    opts = ort.SessionOptions()
    opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_DISABLE_ALL
    opts.inter_op_num_threads = int(os.environ.get("ORT_THREADS", "4"))

    providers: list = []
    if "CoreMLExecutionProvider" in available:
        providers.append("CoreMLExecutionProvider")
    providers.append("CPUExecutionProvider")

    try:
        session = ort.InferenceSession(str(model_path), sess_options=opts, providers=providers)
    except Exception as e:
        print(f"[neural] Failed initializing with preferred providers: {e}")
        print("[neural] Falling back to CPU only")
        session = ort.InferenceSession(str(model_path), sess_options=opts, providers=["CPUExecutionProvider"])

    active = session.get_providers()
    print(f"[neural] Loaded {model_path.name} (ONNX) | active providers: {active}")
    return session


_session: ort.InferenceSession | None = None
_start_time = time.time()


def get_session() -> ort.InferenceSession:
    global _session
    if _session is None:
        if not VISUAL_MODEL.exists():
            raise RuntimeError(
                f"Model not found at {VISUAL_MODEL}. "
                "Run `python download_model.py` inside the container or mount a model volume."
            )
        _session = _build_session(VISUAL_MODEL)
    return _session


# ---------------------------------------------------------------------------
# Image preprocessing
# ---------------------------------------------------------------------------

def preprocess(image_bytes: bytes) -> np.ndarray:
    """Load and preprocess a single image into a (3, INPUT_SIZE, INPUT_SIZE) float32 array."""
    img = Image.open(io.BytesIO(image_bytes)).convert("RGB")
    img = img.resize((INPUT_SIZE, INPUT_SIZE), Image.BICUBIC)
    arr = np.array(img, dtype=np.float32) / 255.0          # (H, W, 3)
    arr = (arr - NORM_MEAN) / NORM_STD                     # normalise
    arr = arr.transpose(2, 0, 1)                            # (3, H, W)
    return arr


# ---------------------------------------------------------------------------
# Application
# ---------------------------------------------------------------------------

app = FastAPI(
    title="vdfusion neural backend",
    description="CLIP ViT-B/32 video-frame embedding service",
    version=VERSION,
)


@app.on_event("startup")
async def _warmup() -> None:
    """Pre-load the model so the first real request isn't slow."""
    try:
        sess = get_session()
        # Warmup with a blank image — model expects float32 input
        dummy = np.zeros((COMPILED_BATCH_SIZE, 3, INPUT_SIZE, INPUT_SIZE), dtype=np.float32)

        if USE_COREML:
            # CoreML worker already performed load + first prediction before INIT_OK.
            print("[neural] CoreML worker warmup already complete.")
        else:
            # ONNX Runtime API
            input_name = sess.get_inputs()[0].name
            sess.run(None, {input_name: dummy})
        print("[neural] Warmup complete.")
    except Exception as exc:
        print(f"[neural] Warmup failed (model may not be present yet): {exc}")


@app.get("/health")
async def health() -> JSONResponse:
    ready = VISUAL_MODEL.exists()
    return JSONResponse(
        content={
            "status": "ok" if ready else "model_missing",
            "model_id": MODEL_ID,
            "model": MODEL_NAME,
            "embedding_dim": EMBEDDING_DIM,
            "uptime_seconds": round(time.time() - _start_time, 1),
        },
        status_code=200 if ready else 503,
    )


@app.get("/info")
async def info() -> dict:
    available_models = [
        mid for mid, mcfg in MODEL_CONFIGS.items()
        if (MODEL_DIR / mcfg["onnx_filename"]).exists()
        or (MODEL_DIR / f"{mcfg['coreml_prefix']}_bs{COMPILED_BATCH_SIZE}.mlpackage").exists()
        or (MODEL_DIR / f"{mcfg['coreml_prefix']}.mlpackage").exists()
    ]
    return {
        "model_id": MODEL_ID,
        "model": MODEL_NAME,
        "embedding_dim": EMBEDDING_DIM,
        "input_size": INPUT_SIZE,
        "available_models": available_models,
        "supported_models": list(MODEL_CONFIGS.keys()),
        "version": VERSION,
        "providers": ort.get_available_providers(),
        "engine": "coreml" if USE_COREML else "onnx",
        "model_path": str(VISUAL_MODEL),
        "max_batch": MAX_BATCH,
        "compiled_batch_size": COMPILED_BATCH_SIZE if USE_COREML else None,
        "preprocess_workers": PREPROCESS_WORKERS,
        "memory_total_gb": round(mem.total / (1024**3), 1),
        "memory_available_gb": round(psutil.virtual_memory().available / (1024**3), 1),
    }


@app.post("/switch-model")
async def switch_model(payload: dict) -> dict:
    """Switch active neural model at runtime (downloading if missing)."""
    global MODEL_ID, MODEL_CFG, VISUAL_MODEL_ONNX, VISUAL_MODEL_COREML, VISUAL_MODEL_MLMODELC
    global VISUAL_MODEL, USE_COREML, NORM_MEAN, NORM_STD, INPUT_SIZE, EMBEDDING_DIM, MODEL_NAME, _session

    target_id = str(payload.get("model_id", "")).strip()
    try:
        new_cfg = get_model_config(target_id)
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc))

    with _inference_lock:
        if target_id == MODEL_ID and _session is not None:
            return {"status": "ok", "model_id": MODEL_ID, "model": MODEL_NAME, "embedding_dim": EMBEDDING_DIM}

        new_path, new_use_coreml = _resolve_model_paths(new_cfg)
        if not new_path.exists():
            from download_model import download
            download(MODEL_DIR, COMPILED_BATCH_SIZE, model_id=target_id)
            new_path, new_use_coreml = _resolve_model_paths(new_cfg)

        if _session is not None and hasattr(_session, "close"):
            try:
                _session.close()
            except Exception:
                pass
        _session = None

        MODEL_ID = target_id
        MODEL_CFG = new_cfg
        VISUAL_MODEL_ONNX = MODEL_DIR / new_cfg["onnx_filename"]
        VISUAL_MODEL_COREML = MODEL_DIR / f"{new_cfg['coreml_prefix']}.mlpackage"
        VISUAL_MODEL_MLMODELC = MODEL_DIR / f"{new_cfg['coreml_prefix']}.mlmodelc"
        VISUAL_MODEL = new_path
        USE_COREML = new_use_coreml
        NORM_MEAN = np.array(new_cfg["mean"], dtype=np.float32)
        NORM_STD = np.array(new_cfg["std"], dtype=np.float32)
        INPUT_SIZE = int(new_cfg["input_size"])
        EMBEDDING_DIM = int(new_cfg["embedding_dim"])
        MODEL_NAME = new_cfg["name"]

        _session = _build_session(VISUAL_MODEL)

    return {
        "status": "ok",
        "model_id": MODEL_ID,
        "model": MODEL_NAME,
        "embedding_dim": EMBEDDING_DIM,
        "engine": "coreml" if USE_COREML else "onnx",
    }


@app.post("/embed")
async def embed(
    images: Annotated[list[UploadFile], File(description="JPEG/PNG frames to embed")],
) -> dict:
    """
    Accept up to MAX_BATCH images and return their L2-normalised CLIP embeddings.

    Response:
        {"embeddings": [[f32, ...], ...]}   — one list per input image, same order
    """
    if not images:
        raise HTTPException(status_code=422, detail="No images provided")
    if len(images) > MAX_BATCH:
        raise HTTPException(status_code=422, detail=f"Batch too large (max {MAX_BATCH})")

    sess = get_session()

    # Read all images first (this is I/O bound, not worth parallelizing)
    image_bytes_list = []
    filenames = []
    for upload in images:
        raw = await upload.read()
        image_bytes_list.append(raw)
        filenames.append(upload.filename)

    # Preprocess in parallel (decode + resize + normalize)
    t_preprocess_start = time.time()
    futures = [_preprocess_executor.submit(preprocess, raw) for raw in image_bytes_list]
    batch = []
    for i, f in enumerate(futures):
        try:
            arr = f.result()
            batch.append(arr)
        except Exception as exc:
            raise HTTPException(status_code=422, detail=f"Bad image ({filenames[i]}): {exc}")
    t_preprocess_ms = (time.time() - t_preprocess_start) * 1000

    num_real_images = len(batch)  # store original count before padding
    batch_arr = np.stack(batch, axis=0)  # (N, 3, 224, 224) float32
    t_stack_ms = (time.time() - t_preprocess_start - t_preprocess_ms) * 1000

    try:
        t0 = time.time()
        with _inference_lock:
            if USE_COREML:
                # CoreML models are compiled for a fixed micro-batch size. Accept
                # larger REST batches by running multiple fixed-size chunks.
                output_chunks = []
                for start in range(0, num_real_images, COMPILED_BATCH_SIZE):
                    chunk = batch_arr[start:start + COMPILED_BATCH_SIZE]
                    real_in_chunk = chunk.shape[0]
                    if real_in_chunk < COMPILED_BATCH_SIZE:
                        padding_size = COMPILED_BATCH_SIZE - real_in_chunk
                        padding = np.zeros((padding_size, 3, INPUT_SIZE, INPUT_SIZE), dtype=np.float32)
                        chunk = np.vstack([chunk, padding])

                    # print(
                    #     f"[embed] Using CoreML micro_batch={chunk.shape[0]} "
                    #     f"for images {start}:{start + real_in_chunk}"
                    # )
                    chunk_output = sess.predict(chunk)
                    output_chunks.append(chunk_output[:real_in_chunk])

                output = np.concatenate(output_chunks, axis=0)
            else:
                # ONNX Runtime inference (no padding needed)
                input_name = sess.get_inputs()[0].name
                output_name = sess.get_outputs()[0].name
                print(f"[embed] Using ONNX input={input_name}, output={output_name}, batch_size={batch_arr.shape[0]}")
                output = sess.run([output_name], {input_name: batch_arr})[0]  # (N, 512)

        elapsed_ms = (time.time() - t0) * 1000
        engine_label = "CoreML" if USE_COREML else "ONNX"
        print(f"[embed] Preprocessing: {t_preprocess_ms:.1f}ms | {engine_label} inference: {elapsed_ms:.1f}ms | Total for {num_real_images} images")
    except Exception as exc:
        import traceback
        traceback.print_exc()
        raise HTTPException(status_code=500, detail=f"Inference error: {exc}")

    # Handle sequence outputs (e.g. DINOv2 last_hidden_state: (N, 257, 384)) by taking CLS token
    if output.ndim == 3:
        output = output[:, 0, :]

    # L2-normalise each embedding so cosine similarity = dot product
    t0 = time.time()
    norms = np.linalg.norm(output, axis=1, keepdims=True)
    norms = np.where(norms == 0, 1.0, norms)
    output = output / norms
    postproc_ms = (time.time() - t0) * 1000

    return {"embeddings": output.tolist()}
