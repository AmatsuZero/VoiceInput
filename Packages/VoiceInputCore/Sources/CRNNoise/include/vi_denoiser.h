#ifndef VI_DENOISER_H
#define VI_DENOISER_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct VIDenoiser VIDenoiser;

typedef enum {
    VI_DENOISE_OFF = 0,
    VI_DENOISE_AUTO = 1,
    VI_DENOISE_STRONG = 2
} VIDenoiseStrength;

typedef struct {
    float rms_db;
    float noise_floor_db;
    float snr_db;
    float speech_probability;
    int32_t is_speech;
    int32_t denoiser_engaged;
} VIFrameMetrics;

/// Creates a stateful 16 kHz mono frame denoiser & speech-band VAD.
VIDenoiser* vi_denoiser_create(int32_t sample_rate_hz);

/// Releases denoiser state.
void vi_denoiser_destroy(VIDenoiser* state);

/// Resets adaptive noise floor & smoothing state between dictation sessions.
void vi_denoiser_reset(VIDenoiser* state);

/// Processes an in-place Int16 PCM frame (recommended 160–320 samples at 16 kHz, i.e. 10–20 ms).
/// Returns per-frame acoustic metrics and speech detection probability.
VIFrameMetrics vi_denoiser_process_i16(
    VIDenoiser* state,
    int16_t* samples,
    size_t count,
    VIDenoiseStrength strength
);

#ifdef __cplusplus
}
#endif

#endif /* VI_DENOISER_H */
