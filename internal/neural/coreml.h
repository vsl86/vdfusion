#ifndef COREML_BRIDGE_H
#define COREML_BRIDGE_H

#include <stdint.h>
#include <stdbool.h>

#ifdef __cplusplus
extern "C" {
#endif

// coreml_init initializes or compiles and loads the default CLIP ViT-B/32 CoreML model.
// Returns 0 on success, or non-zero error code.
// If an error occurs, *error_out will point to an allocated C string that must be freed with free().
int coreml_init(const char *model_path, char **error_out);

// coreml_init_with_config initializes a CoreML model with explicit input normalization,
// output embedding dimension, and preferred output feature name.
int coreml_init_with_config(
    const char *model_path,
    int input_size,
    int out_dim,
    const float *mean,
    const float *std,
    const char *preferred_output,
    char **error_out
);

// coreml_embed_image processes raw image bytes (JPEG/PNG), scales to input_size x input_size RGB,
// normalizes with configured mean/std, runs inference, and writes out_dim L2-normalized floats to out_vec.
// out_vec must be pre-allocated to at least out_dim floats.
// Returns 0 on success, or non-zero error code.
int coreml_embed_image(const uint8_t *data, int len, float *out_vec, char **error_out);

// coreml_is_loaded returns true if model is loaded into memory and ready for inference.
bool coreml_is_loaded(void);

// coreml_close releases the model resources.
void coreml_close(void);

#ifdef __cplusplus
}
#endif

#endif // COREML_BRIDGE_H
