//! PCM frontend for the pinned SenseVoice Small int8 graph.

use std::f64::consts::TAU;
use std::sync::OnceLock;

const SAMPLE_RATE: f32 = 16_000.0;
const FRAME_SAMPLES: usize = 400; // 25 ms
const HOP_SAMPLES: usize = 160; // 10 ms
const FFT_SIZE: usize = 512;
const SPECTRUM_BINS: usize = FFT_SIZE / 2;
pub(crate) const MEL_BINS: usize = 80;
const PREEMPHASIS: f32 = 0.97;

/// Returns row-major SenseVoice features with `MEL_BINS * window_size` columns.
/// Input is 16 kHz mono PCM at its original i16 scale. Complete filterbank frames
/// are stacked without padding, then normalized with the model metadata.
pub(crate) fn extract_features(
    pcm: &[i16],
    window_size: usize,
    window_shift: usize,
    neg_mean: &[f32],
    inv_stddev: &[f32],
) -> Vec<f32> {
    if pcm.len() < FRAME_SAMPLES || window_size == 0 || window_shift == 0 {
        return Vec::new();
    }

    let frame_count = (pcm.len() - FRAME_SAMPLES) / HOP_SAMPLES + 1;
    if frame_count < window_size {
        return Vec::new();
    }
    let columns = window_size * MEL_BINS;
    if neg_mean.len() != columns || inv_stddev.len() != columns {
        return Vec::new();
    }

    static FRONTEND: OnceLock<Filterbank> = OnceLock::new();
    let frontend = FRONTEND.get_or_init(Filterbank::new);
    let mut frames = Vec::with_capacity(frame_count * MEL_BINS);
    for start in (0..=pcm.len() - FRAME_SAMPLES).step_by(HOP_SAMPLES) {
        frames.extend(frontend.compute_frame(&pcm[start..start + FRAME_SAMPLES]));
    }

    let output_frames = (frame_count - window_size) / window_shift + 1;
    let mut output = Vec::with_capacity(output_frames * columns);
    for frame_index in (0..=frame_count - window_size).step_by(window_shift) {
        let start = frame_index * MEL_BINS;
        let stacked = &frames[start..start + columns];
        output.extend(
            stacked
                .iter()
                .zip(neg_mean)
                .zip(inv_stddev)
                .map(|((&value, &mean), &scale)| (value + mean) * scale),
        );
    }
    output
}

struct Filterbank {
    window: [f32; FRAME_SAMPLES],
    bit_reversed: [usize; FRAME_SAMPLES],
    twiddles: [(f32, f32); SPECTRUM_BINS],
    mel_weights: [Vec<(usize, f32)>; MEL_BINS],
}

impl Filterbank {
    fn new() -> Self {
        let window = std::array::from_fn(|i| {
            let phase = (TAU / (FRAME_SAMPLES - 1) as f64) * i as f64;
            (0.54 - 0.46 * phase.cos()) as f32
        });
        let bit_reversed = std::array::from_fn(|i: usize| {
            i.reverse_bits() >> (usize::BITS - FFT_SIZE.trailing_zeros())
        });
        let twiddles = std::array::from_fn(|i| {
            let (sin, cos) = (-TAU * i as f64 / FFT_SIZE as f64).sin_cos();
            (cos as f32, sin as f32)
        });

        let to_mel = |hz: f32| 1127.0 * (1.0 + hz / 700.0).ln();
        let low = to_mel(20.0);
        let high = to_mel(SAMPLE_RATE / 2.0);
        let spacing = (high - low) / (MEL_BINS + 1) as f32;
        let spectrum_mels: [f32; SPECTRUM_BINS] =
            std::array::from_fn(|i| to_mel(i as f32 * (SAMPLE_RATE / FFT_SIZE as f32)));
        let mel_weights = std::array::from_fn(|band| {
            let left = low + band as f32 * spacing;
            let center = low + (band + 1) as f32 * spacing;
            let right = low + (band + 2) as f32 * spacing;
            spectrum_mels
                .iter()
                .copied()
                .enumerate()
                .filter(|&(_, mel)| left < mel && mel < right)
                .map(|(i, mel)| {
                    let weight = if mel <= center {
                        (mel - left) / (center - left)
                    } else {
                        (right - mel) / (right - center)
                    };
                    (i, weight)
                })
                .collect()
        });

        Self {
            window,
            bit_reversed,
            twiddles,
            mel_weights,
        }
    }

    fn compute_frame(&self, frame: &[i16]) -> [f32; MEL_BINS] {
        let mean =
            frame.iter().map(|&sample| f32::from(sample)).sum::<f32>() / FRAME_SAMPLES as f32;
        // Bit-reversed input lets the in-place FFT emit naturally ordered bins.
        let mut spectrum = [(0.0, 0.0); FFT_SIZE];
        let mut previous = f32::from(frame[0]) - mean;
        for ((&sample, &weight), &reversed) in
            frame.iter().zip(&self.window).zip(&self.bit_reversed)
        {
            let centered = f32::from(sample) - mean;
            spectrum[reversed].0 = (centered - PREEMPHASIS * previous) * weight;
            previous = centered;
        }

        for stage in 1..=FFT_SIZE.trailing_zeros() {
            let width = 1 << stage;
            let stride = FFT_SIZE / width;
            for chunk in spectrum.chunks_exact_mut(width) {
                let (left, right) = chunk.split_at_mut(width / 2);
                for (i, (lower, upper)) in left.iter_mut().zip(right.iter_mut()).enumerate() {
                    let (cos, sin) = self.twiddles[i * stride];
                    let (re, im) = *upper;
                    let rotated_re = re * cos - im * sin;
                    let rotated_im = re * sin + im * cos;
                    *upper = (lower.0 - rotated_re, lower.1 - rotated_im);
                    *lower = (lower.0 + rotated_re, lower.1 + rotated_im);
                }
            }
        }

        let powers: [f32; SPECTRUM_BINS] = std::array::from_fn(|i| {
            let (re, im) = spectrum[i];
            re * re + im * im
        });
        std::array::from_fn(|band| {
            let energy = self.mel_weights[band]
                .iter()
                .map(|&(i, weight)| powers[i] * weight)
                .sum::<f32>();
            energy.max(f32::EPSILON).ln()
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn stacks_complete_frames_and_applies_cmvn() {
        // DC removal makes all frames silent. Distinct offsets show column order.
        let pcm = vec![123; FRAME_SAMPLES + 12 * HOP_SAMPLES];
        let columns = 7 * MEL_BINS;
        let means: Vec<f32> = (0..columns).map(|i| i as f32 * 0.01).collect();
        let scales = vec![0.5; columns];

        let features = extract_features(&pcm, 7, 6, &means, &scales);
        assert_eq!(features.len(), 2 * columns);
        for frame in features.chunks_exact(columns) {
            for (&value, &mean) in frame.iter().zip(&means) {
                assert_eq!(value, (f32::EPSILON.ln() + mean) * 0.5);
            }
        }
    }

    #[test]
    fn matches_reference_log_mel_features() {
        let pcm: Vec<i16> = (0..720)
            .map(|i| (((i * 7919 + i * i * 17) % 65_536) - 32_768) as i16)
            .collect();
        let features = extract_features(&pcm, 1, 1, &[0.0; MEL_BINS], &[1.0; MEL_BINS]);
        assert_eq!(features.len(), 3 * MEL_BINS);
        // Captured from kaldi-native-fbank 1.22.3 with the pinned SenseVoice settings.
        for (index, expected) in [
            (0, 15.33289),
            (29, 22.84744),
            (79, 28.21404),
            (80, 13.94904),
            (94, 20.35954),
            (135, 24.884_5),
            (171, 19.48856),
            (239, 25.97886),
        ] {
            assert!((features[index] - expected).abs() < 0.0002, "bin {index}");
        }
    }

    #[test]
    fn skips_partial_lfr_window() {
        let pcm = vec![0; FRAME_SAMPLES + 6 * HOP_SAMPLES - 1];
        let means = [0.0; 7 * MEL_BINS];
        let scales = [1.0; 7 * MEL_BINS];
        assert!(extract_features(&pcm, 7, 6, &means, &scales).is_empty());
    }
}
