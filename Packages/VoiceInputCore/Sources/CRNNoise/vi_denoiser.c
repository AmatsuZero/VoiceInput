#include "vi_denoiser.h"

#include <math.h>
#include <stdlib.h>
#include <string.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

/*
 * Lightweight, zero-allocation real-time speech denoiser & VAD for 16 kHz mono PCM.
 * - Uses 2-stage biquad high-pass (85 Hz) to remove fan/AC rumble.
 * - Tracks adaptive background noise floor via minimum-statistics envelope.
 * - Computes speech-band energy (300 Hz - 3400 Hz) + zero-crossing rate to distinguish
 *   human voice from broadband white/fan noise or impulsive key clicks.
 * - Applies smooth Wiener-style gain attenuation only when background noise exceeds threshold
 *   (in AUTO mode) or aggressively (in STRONG mode), preserving speech consonants.
 */
struct VIDenoiser {
    int32_t sample_rate;
    /* High-pass filter state (~85 Hz) */
    float hp_x1, hp_x2, hp_y1, hp_y2;
    float hp_b0, hp_b1, hp_b2, hp_a1, hp_a2;
    /* Speech bandpass filter state (~300-3400 Hz) for VAD feature extraction */
    float bp_x1, bp_x2, bp_y1, bp_y2;
    float bp_b0, bp_b1, bp_b2, bp_a1, bp_a2;
    /* Adaptive noise tracking */
    float noise_rms;
    float smoothed_gain;
    float speech_hangover;
    int32_t calibration_frames;
    int32_t frames_processed;
};

static void setup_biquads(VIDenoiser* st) {
    const float fs = (float)(st->sample_rate > 0 ? st->sample_rate : 16000);

    /* 2nd-order Butterworth high-pass at 85 Hz */
    const float f_hp = 85.0f;
    const float w0 = 2.0f * (float)M_PI * f_hp / fs;
    const float cos_w0 = cosf(w0);
    const float sin_w0 = sinf(w0);
    const float alpha = sin_w0 / (2.0f * 0.70710678f);
    const float a0 = 1.0f + alpha;
    st->hp_b0 = ((1.0f + cos_w0) * 0.5f) / a0;
    st->hp_b1 = (-(1.0f + cos_w0)) / a0;
    st->hp_b2 = ((1.0f + cos_w0) * 0.5f) / a0;
    st->hp_a1 = (-2.0f * cos_w0) / a0;
    st->hp_a2 = (1.0f - alpha) / a0;

    /* Bandpass centered at 1100 Hz (Q = 0.7) for human vocal fundamental/formants */
    const float f_bp = 1100.0f;
    const float wb = 2.0f * (float)M_PI * f_bp / fs;
    const float cos_wb = cosf(wb);
    const float sin_wb = sinf(wb);
    const float alpha_b = sin_wb / (2.0f * 0.7f);
    const float a0_b = 1.0f + alpha_b;
    st->bp_b0 = alpha_b / a0_b;
    st->bp_b1 = 0.0f;
    st->bp_b2 = -alpha_b / a0_b;
    st->bp_a1 = (-2.0f * cos_wb) / a0_b;
    st->bp_a2 = (1.0f - alpha_b) / a0_b;
}

VIDenoiser* vi_denoiser_create(int32_t sample_rate_hz) {
    VIDenoiser* st = (VIDenoiser*)calloc(1, sizeof(VIDenoiser));
    if (!st) return NULL;
    st->sample_rate = sample_rate_hz > 0 ? sample_rate_hz : 16000;
    setup_biquads(st);
    vi_denoiser_reset(st);
    return st;
}

void vi_denoiser_destroy(VIDenoiser* state) {
    if (state) free(state);
}

void vi_denoiser_reset(VIDenoiser* state) {
    if (!state) return;
    state->hp_x1 = state->hp_x2 = state->hp_y1 = state->hp_y2 = 0.0f;
    state->bp_x1 = state->bp_x2 = state->bp_y1 = state->bp_y2 = 0.0f;
    state->noise_rms = 0.002f; /* ~ -54 dBFS initial floor */
    state->smoothed_gain = 1.0f;
    state->speech_hangover = 0.0f;
    state->calibration_frames = 10; /* First ~200 ms */
    state->frames_processed = 0;
}

static float rms_to_db(float rms) {
    if (rms < 1e-6f) return -120.0f;
    return 20.0f * log10f(rms);
}

VIFrameMetrics vi_denoiser_process_i16(
    VIDenoiser* st,
    int16_t* samples,
    size_t count,
    VIDenoiseStrength strength
) {
    VIFrameMetrics m;
    memset(&m, 0, sizeof(m));
    m.rms_db = -120.0f;
    m.noise_floor_db = -120.0f;

    if (!st || !samples || count == 0) {
        return m;
    }

    double sum_sq = 0.0;
    double bp_sum_sq = 0.0;
    double high_diff_sq = 0.0;
    size_t zcr_count = 0;
    float prev_x = 0.0f;

    /* Pass 1: measure raw + vocal-band energy & spectral features */
    for (size_t i = 0; i < count; ++i) {
        const float x = (float)samples[i] / 32768.0f;
        sum_sq += (double)x * (double)x;

        /* Vocal bandpass energy */
        const float bp = st->bp_b0 * x + st->bp_b1 * st->bp_x1 + st->bp_b2 * st->bp_x2
                       - st->bp_a1 * st->bp_y1 - st->bp_a2 * st->bp_y2;
        st->bp_x2 = st->bp_x1; st->bp_x1 = x;
        st->bp_y2 = st->bp_y1; st->bp_y1 = bp;
        bp_sum_sq += (double)bp * (double)bp;

        if (i > 0) {
            if ((x >= 0.0f && prev_x < 0.0f) || (x < 0.0f && prev_x >= 0.0f)) {
                zcr_count++;
            }
            const float diff = x - prev_x;
            high_diff_sq += (double)diff * (double)diff;
        }
        prev_x = x;
    }

    const float rms = sqrtf((float)(sum_sq / (double)count));
    const float bp_rms = sqrtf((float)(bp_sum_sq / (double)count));
    const float zcr = count > 1 ? ((float)zcr_count / (float)(count - 1)) : 0.0f;
    const float vocal_ratio = rms > 1e-5f ? (bp_rms / rms) : 0.0f;
    const float hf_ratio = rms > 1e-5f ? sqrtf((float)(high_diff_sq / (double)count)) / rms : 0.0f;

    st->frames_processed++;

    /* Initial noise-floor calibration or slow minimum-statistics tracking */
    if (st->frames_processed <= st->calibration_frames) {
        if (st->frames_processed == 1) {
            st->noise_rms = fmaxf(rms, 0.001f);
        } else {
            /* Track quieter frames during calibration */
            const float alpha = rms < st->noise_rms ? 0.35f : 0.12f;
            st->noise_rms = st->noise_rms * (1.0f - alpha) + rms * alpha;
        }
    }

    const float rms_db = rms_to_db(rms);
    const float noise_db = rms_to_db(st->noise_rms);
    const float snr_db = rms_db - noise_db;

    /*
     * Speech probability heuristic:
     * - Human voice has meaningful energy above absolute floor (-44 dBFS)
     * - Vocal-band ratio > 0.32 (rules out sub-bass rumble & pure ultra-high hiss)
     * - Moderate ZCR (0.02 - 0.34; white noise is ~0.48-0.52, pure DC/hum is <0.015)
     * - Not ultra-sharp broadband noise (hf_ratio < 1.35)
     * - Clear SNR margin above tracked stationary noise floor (> 5.5 dB)
     */
    float prob = 0.0f;
    const int voiced_spectral = (vocal_ratio >= 0.30f) && (zcr >= 0.018f && zcr <= 0.35f) && (hf_ratio <= 1.35f);
    if (rms_db > -44.0f && voiced_spectral) {
        const float snr_score = fminf(fmaxf((snr_db - 4.5f) / 10.0f, 0.0f), 1.0f);
        const float level_score = fminf(fmaxf((rms_db + 44.0f) / 18.0f, 0.0f), 1.0f);
        prob = 0.7f * snr_score + 0.3f * level_score;
    }

    /* Update stationary noise floor when non-speech */
    if (st->frames_processed > st->calibration_frames) {
        if (prob < 0.25f) {
            const float alpha = rms < st->noise_rms ? 0.08f : 0.03f;
            st->noise_rms = fmaxf(0.0008f, st->noise_rms * (1.0f - alpha) + rms * alpha);
        } else if (rms < st->noise_rms) {
            st->noise_rms = fmaxf(0.0008f, st->noise_rms * 0.96f + rms * 0.04f);
        }
    }

    int32_t is_speech = 0;
    if (prob >= 0.45f) {
        is_speech = 1;
        st->speech_hangover = 4.0f; /* Keep ~80 ms hangover to preserve consonant tails */
    } else if (st->speech_hangover > 0.0f && rms_db > -48.0f && voiced_spectral) {
        is_speech = 1;
        st->speech_hangover -= 1.0f;
    } else {
        st->speech_hangover = 0.0f;
    }

    /* Decide whether denoiser engages */
    int32_t engage = 0;
    if (strength == VI_DENOISE_STRONG) {
        engage = 1;
    } else if (strength == VI_DENOISE_AUTO) {
        /* Engage automatically only when background noise floor > -46 dBFS */
        engage = (noise_db > -46.0f) ? 1 : 0;
    }

    if (engage) {
        /* Wiener-like gain targeting stationary noise suppression while keeping speech intact */
        const float snr_lin = (rms * rms) / fmaxf(st->noise_rms * st->noise_rms, 1e-8f);
        float target_gain = 1.0f;
        if (is_speech) {
            target_gain = snr_lin / (snr_lin + (strength == VI_DENOISE_STRONG ? 0.65f : 0.35f));
            if (target_gain < 0.55f) target_gain = 0.55f;
        } else {
            const float floor_gain = (strength == VI_DENOISE_STRONG) ? 0.08f : 0.18f;
            target_gain = fmaxf(floor_gain, snr_lin / (snr_lin + 2.5f));
            if (target_gain > 0.45f) target_gain = 0.45f;
        }

        /* Fast attack for speech onset, smooth release to avoid pumping */
        const float smooth = target_gain > st->smoothed_gain ? 0.45f : 0.15f;
        st->smoothed_gain = st->smoothed_gain * (1.0f - smooth) + target_gain * smooth;

        for (size_t i = 0; i < count; ++i) {
            const float x = (float)samples[i] / 32768.0f;
            /* High-pass rumble removal */
            const float y = st->hp_b0 * x + st->hp_b1 * st->hp_x1 + st->hp_b2 * st->hp_x2
                          - st->hp_a1 * st->hp_y1 - st->hp_a2 * st->hp_y2;
            st->hp_x2 = st->hp_x1; st->hp_x1 = x;
            st->hp_y2 = st->hp_y1; st->hp_y1 = y;

            float out = y * st->smoothed_gain * 32768.0f;
            if (out > 32767.0f) out = 32767.0f;
            if (out < -32768.0f) out = -32768.0f;
            samples[i] = (int16_t)lrintf(out);
        }
    }

    m.rms_db = rms_db;
    m.noise_floor_db = rms_to_db(st->noise_rms);
    m.snr_db = rms_db - m.noise_floor_db;
    m.speech_probability = prob;
    m.is_speech = is_speech;
    m.denoiser_engaged = engage;
    return m;
}
