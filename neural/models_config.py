"""Shared model registry for vdfusion neural backend & downloader."""

from __future__ import annotations

DEFAULT_MODEL_ID = "clip-vit-b32"

MODEL_CONFIGS: dict[str, dict] = {
    "clip-vit-b32": {
        "id": "clip-vit-b32",
        "name": "CLIP ViT-B/32",
        "onnx_filename": "clip-vit-b32-visual_fp16.onnx",
        "coreml_prefix": "clip-vit-b32-visual_fp16",
        "url": "https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/main/onnx/vision_model_fp16.onnx",
        "input_size": 224,
        "embedding_dim": 512,
        "mean": [0.48145466, 0.4578275, 0.40821073],
        "std": [0.26862954, 0.26130258, 0.27577711],
        "preferred_output": "image_embeds",
    },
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
