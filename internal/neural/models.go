package neural

import "fmt"

const (
	ModelCLIPViTB32  = "clip-vit-b32"
	ModelDINOv2Small = "dinov2-vits14"
	DefaultModelID   = ModelCLIPViTB32
)

// ModelSpec describes a supported neural vision model.
type ModelSpec struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	EmbeddingDim    int        `json:"embedding_dim"`
	InputSize       int        `json:"input_size"`
	Mean            [3]float32 `json:"-"`
	Std             [3]float32 `json:"-"`
	CoreMLPkgName   string     `json:"-"`
	CoreMLCompName  string     `json:"-"`
	PreferredOutput string     `json:"-"`
	ZipURL          string     `json:"-"`
	ApproxSizeMB    int        `json:"approx_size_mb"`

	// CrossQualitySlack is how far (in normalised score) below the user's threshold a pair may
	// still be accepted when enough individual frames match sharply (peak-frame verification).
	// Score distributions differ per model, so this is calibrated per model with cmd/neuralcalib;
	// 0 turns the relaxation off for that model.
	CrossQualitySlack float64 `json:"-"`
}

var supportedModels = map[string]ModelSpec{
	ModelCLIPViTB32: {
		ID:              ModelCLIPViTB32,
		Name:            "CLIP ViT-B/32",
		Description:     "Default 512-d OpenAI CLIP visual encoder. Compatible with all existing scanned libraries.",
		EmbeddingDim:    512,
		InputSize:       224,
		Mean:            [3]float32{0.48145466, 0.4578275, 0.40821073},
		Std:             [3]float32{0.26862954, 0.26130258, 0.27577711},
		CoreMLPkgName:   "clip-vit-b32-visual_fp16_bs1.mlpackage",
		CoreMLCompName:  "clip-vit-b32-visual_fp16_bs1.mlmodelc",
		PreferredOutput: "image_embeds",
		ZipURL:          "https://github.com/vsl86/vdfusion/releases/download/latest/clip-vit-b32-visual_fp16_bs1.zip",
		ApproxSizeMB:    155,
		// Calibrated on CLIP at a 96% threshold.
		CrossQualitySlack: 0.02,
	},
	ModelDINOv2Small: {
		ID:              ModelDINOv2Small,
		Name:            "DINOv2-Small (vits14)",
		Description:     "Self-supervised 384-d vision encoder. Immune to genre/lighting noise, 4x smaller, 2x faster.",
		EmbeddingDim:    384,
		InputSize:       224,
		Mean:            [3]float32{0.485, 0.456, 0.406},
		Std:             [3]float32{0.229, 0.224, 0.225},
		CoreMLPkgName:   "dinov2-vits14_fp16_bs1.mlpackage",
		CoreMLCompName:  "dinov2-vits14_fp16_bs1.mlmodelc",
		PreferredOutput: "last_hidden_state",
		ZipURL:          "https://github.com/vsl86/vdfusion/releases/download/latest/dinov2-vits14_fp16_bs1.zip",
		ApproxSizeMB:    45,
		// Off: on a 56k-file library at 84% a 2-point slack accepted 75% of all pairs in that band and
		// tripled the groups, because frame scores spread much wider than CLIP's. See cmd/neuralcalib.
		CrossQualitySlack: 0,
	},
}

// GetModelSpec returns the ModelSpec for modelID (defaulting to clip-vit-b32 when empty).
func GetModelSpec(modelID string) (ModelSpec, error) {
	if modelID == "" {
		modelID = DefaultModelID
	}
	spec, ok := supportedModels[modelID]
	if !ok {
		return ModelSpec{}, fmt.Errorf("unsupported neural model %q", modelID)
	}
	return spec, nil
}

// ListModelSpecs returns all supported model specs in deterministic order.
func ListModelSpecs() []ModelSpec {
	return []ModelSpec{
		supportedModels[ModelCLIPViTB32],
		supportedModels[ModelDINOv2Small],
	}
}
