"""Shared model registry for vdfusion neural backend & downloader."""

from __future__ import annotations

DEFAULT_MODEL_ID = "dinov2-vits14"

MODEL_CONFIGS: dict[str, dict] = {
    "dinov2-vits14": {
        "id": "dinov2-vits14",
        "name": "DINOv2-Small (vits14)",
        "onnx_filename": "dinov2-vits14_fp16.onnx",
        "coreml_prefix": "dinov2-vits14_fp16",
        "url": "https://huggingface.co/Xenova/dinov2-small/resolve/main/onnx/model_fp16.onnx",
        "input_size": 224,
        "embedding_dim": 384,
        "mean": [0.485, 0.456, 0.406],
        "std": [0.229, 0.224, 0.225],
        "preferred_output": "last_hidden_state",
    },
}


def get_model_config(model_id: str | None) -> dict:
    key = (model_id or DEFAULT_MODEL_ID).strip() or DEFAULT_MODEL_ID
    if key not in MODEL_CONFIGS:
        raise ValueError(f"Unsupported neural model '{key}'. Available: {list(MODEL_CONFIGS.keys())}")
    return MODEL_CONFIGS[key]
