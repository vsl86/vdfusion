#!/usr/bin/env python3
"""
Download visual ONNX model(s) and optionally convert to CoreML (MLProgram format).

Usage (inside container or local venv):
    python download_model.py [--model clip-vit-b32|dinov2-vits14|all] [--output-dir /models] [--batch-size 32]
    python download_model.py [--model dinov2-vits14] [--output-dir /models] [--batch-sizes 1,2,4,8,16,32]
"""

import argparse
import hashlib
import os
import sys
from pathlib import Path
from urllib.request import urlretrieve

from models_config import DEFAULT_MODEL_ID, MODEL_CONFIGS, get_model_config

EXPECTED_SHA256 = None  # set to None to skip integrity check (safe for dev)


def _sha256(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def _convert_to_coreml(onnx_path: Path, output_dir: Path, cfg: dict, batch_size: int) -> Path:
    """Convert ONNX model to CoreML MLProgram format for ANE optimization."""
    try:
        from onnx2coreml import convert
        import onnx
    except ImportError as e:
        print(f"[convert] onnx2coreml not installed: {e}")
        print("[convert] Install with: pip install onnx2coreml")
        return onnx_path

    prefix = cfg["coreml_prefix"]
    input_size = cfg["input_size"]
    coreml_filename = f"{prefix}_bs{batch_size}.mlpackage"
    coreml_path = output_dir / coreml_filename
    mlmodelc_filename = f"{prefix}_bs{batch_size}.mlmodelc"
    mlmodelc_path = output_dir / mlmodelc_filename

    if coreml_path.exists():
        if mlmodelc_path.exists():
            print(f"[convert] Pre-compiled CoreML model already present at {mlmodelc_path}, skipping.")
            return coreml_path

        print(f"[convert] Pre-compiling existing CoreML model to {mlmodelc_path.name}…")
        try:
            from coremltools.models.utils import compile_model
            compile_model(str(coreml_path), destination_path=str(mlmodelc_path))
            print(f"[convert] Pre-compiled model ready at {mlmodelc_path}")
        except Exception as e:
            print(f"[convert] Pre-compilation failed: {e}")
        return coreml_path

    print(f"[convert] Converting {cfg['name']} ONNX to CoreML MLProgram format with batch size {batch_size}…")
    print(f"          Source : {onnx_path}")
    print(f"          Dest   : {coreml_path}")

    try:
        coreml_onnx_model = onnx.load(str(onnx_path))

        for input_node in coreml_onnx_model.graph.input:
            for i, dim in enumerate(input_node.type.tensor_type.shape.dim):
                if dim.dim_value == 0 or dim.dim_param:
                    dim.ClearField('dim_param')
                    if i == 0:
                        dim.dim_value = batch_size
                    elif i == 1:
                        dim.dim_value = 3
                    elif i == 2:
                        dim.dim_value = input_size
                    elif i == 3:
                        dim.dim_value = input_size

        mlmodel = convert(coreml_onnx_model)
        mlmodel.save(str(coreml_path))
        print(f"[convert] Done — {coreml_path.stat().st_size / 1e6:.1f} MB")

        print(f"[convert] Pre-compiling CoreML model to {mlmodelc_path.name}…")
        try:
            from coremltools.models.utils import compile_model
            compile_model(str(coreml_path), destination_path=str(mlmodelc_path))
            print(f"[convert] Pre-compiled model ready at {mlmodelc_path}")
        except Exception as e:
            print(f"[convert] Pre-compilation failed: {e}")

        return coreml_path

    except Exception as e:
        print(f"[convert] Conversion failed: {e}")
        print("[convert] Falling back to ONNX model.")
        return onnx_path


def download(output_dir: Path, batch_size: int, model_id: str = DEFAULT_MODEL_ID) -> Path:
    cfg = get_model_config(model_id)
    output_dir.mkdir(parents=True, exist_ok=True)
    onnx_dest = output_dir / cfg["onnx_filename"]

    if not onnx_dest.exists():
        print(f"[download] Downloading {cfg['name']} visual encoder…")
        print(f"           Source : {cfg['url']}")
        print(f"           Dest   : {onnx_dest}")

        def _progress(count, block_size, total_size):
            if total_size > 0:
                pct = count * block_size / total_size * 100
                sys.stdout.write(f"\r  {min(pct, 100):.1f}%")
                sys.stdout.flush()

        urlretrieve(cfg["url"], onnx_dest, reporthook=_progress)
        print()

        if EXPECTED_SHA256:
            actual = _sha256(onnx_dest)
            if actual != EXPECTED_SHA256:
                onnx_dest.unlink(missing_ok=True)
                raise RuntimeError(
                    f"SHA-256 mismatch!\n  expected: {EXPECTED_SHA256}\n  actual  : {actual}"
                )
            print("[download] Integrity check passed.")

        print(f"[download] Done — {onnx_dest.stat().st_size / 1e6:.1f} MB")
    else:
        print(f"[download] ONNX model already present at {onnx_dest}, skipping.")

    return _convert_to_coreml(onnx_dest, output_dir, cfg, batch_size)


def download_batch_variants(output_dir: Path, batch_sizes: list[int], model_id: str = DEFAULT_MODEL_ID) -> list[Path]:
    """Download ONNX once, then convert one CoreML variant per fixed batch size."""
    paths = []
    for batch_size in batch_sizes:
        paths.append(download(output_dir, batch_size, model_id=model_id))
    return paths


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--model",
        type=str,
        default=os.environ.get("NEURAL_MODEL", DEFAULT_MODEL_ID),
        help=f"Model ID to download ({', '.join(MODEL_CONFIGS.keys())}, or 'all')",
    )
    parser.add_argument("--output-dir", default="/models", type=Path)
    parser.add_argument("--batch-size", type=int, default=32, help="Compiled batch size for ANE (default: 32)")
    parser.add_argument(
        "--batch-sizes",
        type=str,
        default=None,
        help="Comma-separated compiled batch sizes to generate, e.g. 1,2,4,8,16,32",
    )
    args = parser.parse_args()

    target_models = list(MODEL_CONFIGS.keys()) if args.model == "all" else [args.model]

    for m_id in target_models:
        if args.batch_sizes:
            batch_sizes = [int(part.strip()) for part in args.batch_sizes.split(",") if part.strip()]
            download_batch_variants(args.output_dir, batch_sizes, model_id=m_id)
        else:
            download(args.output_dir, args.batch_size, model_id=m_id)
