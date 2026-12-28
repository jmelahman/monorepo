"""Take the repeating drip knocks out of bed_rain.wav (the user's QA, 27 Dec).

The recording (rain on leaves, a microphone on a helmet) has two drips that fall like metronomes on
it: one every 1.126 s and a fainter one every 0.598 s, each 10-30 dB over the rain around it. Only
the short-time spectrum cells of those hits that stand out of the neighbouring rain are replaced, by
the same cells of a clean moment nearby. The length and the loop points stay, and away from a hit
the samples only take the one small gain that restores the loudness. The loop is treated as a
circle, so a hit at the join is mended too.

    python3 scripts/repair_rain.py IN.wav OUT.wav     # prints the hits before and after

prepare_audio.py runs the same repair when it builds the bed.
"""

from __future__ import annotations

import sys

import numpy as np
from scipy import ndimage, signal
from scipy.io import wavfile

# Seconds into the loop, measured on the 12 s bed built from Freesound 719747.
HITS_SLOW = (0.190, 0.932, 2.051, 3.177, 4.302, 5.428, 6.555, 7.683, 8.808, 9.933, 11.061)
# fmt: off
HITS_FAST = (
    0.535, 1.125, 1.722, 2.319, 3.514, 4.111, 4.707, 5.304, 5.899,
    6.493, 7.086, 8.273, 9.468, 10.069, 10.676, 11.270, 11.869,
)
# fmt: on
HITS = tuple(sorted(HITS_SLOW + HITS_FAST))

NFFT = 512
HOP = 128
LOW_HZ = 350.0  # below this the hits are lost in the rain's rumble
OVER = 2.0  # a cell is part of a hit above this many times the rain's median power there
BEFORE_S = 0.010
AFTER_S = 0.045  # the longest a hit rings


def strength(x: np.ndarray, sr: int, times=HITS) -> np.ndarray:
    """Each time's loudest moment over the rain around it, dB, per channel (800 Hz up)."""
    sos = signal.butter(4, 800, "highpass", fs=sr, output="sos")
    pad = sr
    y = signal.sosfiltfilt(sos, np.concatenate([x[-pad:], x, x[:pad]]), axis=0)[pad:-pad]
    step = sr // 500
    env = np.sqrt(ndimage.uniform_filter1d(y**2, step, axis=0, mode="wrap"))[::step]
    floor = ndimage.median_filter(env, size=(251, 1), mode="wrap")
    over = 20 * np.log10((env + 1e-9) / (floor + 1e-9))
    rate = sr / step
    out = []
    for t in times:
        i = np.arange(round((t - BEFORE_S) * rate), round((t + 0.02) * rate)) % len(over)
        out.append(over[i].max(axis=0))
    return np.array(out)


def repair(x: np.ndarray, sr: int) -> np.ndarray:
    """x (frames, 2), floats, a seamless loop; returns the mended loop."""
    n = len(x)
    pad = sr  # a second of the loop either side, so the join is mended like any other moment
    wrapped = np.concatenate([x[-pad:], x, x[:pad]])
    freqs, times, z = signal.stft(wrapped.T, sr, nperseg=NFFT, noverlap=NFFT - HOP)
    times = times - pad / sr
    power = np.abs(z) ** 2
    every = [t + k * n / sr for t in HITS for k in (-1, 0, 1)]
    dirty = np.zeros(len(times), bool)
    for t in every:
        dirty |= (times >= t - BEFORE_S) & (times <= t + AFTER_S)
    out = z.copy()
    bins = freqs >= LOW_HZ
    logp = np.log(power[:, bins] + 1e-12)
    for t in every:
        cols = np.flatnonzero((times >= t - BEFORE_S) & (times <= t + AFTER_S))
        if len(cols) == 0 or cols[0] < 0 or times[cols[0]] < -0.1 or t > n / sr + 0.1:
            continue
        near = np.flatnonzero((np.abs(times - t) < 0.5) & ~dirty)
        level = np.median(power[:, :, near], axis=2)  # (2, bins)
        # The clean moment nearby whose surroundings sound most like this one's.
        around = np.r_[cols[0] - 8 : cols[0], cols[-1] + 1 : cols[-1] + 9]
        around = around[~dirty[around]]
        best, donor = None, 0
        reach = int(0.6 * sr / HOP)
        for shift in range(-reach, reach + 1):
            src = cols + shift
            if src[0] < 0 or src[-1] >= len(times) or dirty[src].any():
                continue
            if around.size and (around[0] + shift < 0 or around[-1] + shift >= len(times)):
                continue
            diff = logp[:, :, around + shift].mean(axis=2) - logp[:, :, around].mean(axis=2)
            score = float((diff**2).mean())
            if best is None or score < best:
                best, donor = score, shift
        if best is None:
            raise RuntimeError(f"no clean rain near {t:.3f} s")
        hit = power[:, :, cols] > OVER * level[:, :, None]
        hit &= bins[None, :, None]
        # One cell of margin round each, so no edge of the hit is left ringing.
        hit = ndimage.binary_dilation(hit, structure=np.ones((1, 3, 3)))
        hit &= bins[None, :, None]
        fill = z[:, :, cols + donor]
        cap = np.sqrt(OVER * level[:, :, None]) / (np.abs(fill) + 1e-12)
        fill = fill * np.minimum(cap, 1.0)
        out[:, :, cols] = np.where(hit, fill, z[:, :, cols])
    _, change = signal.istft(out - z, sr, nperseg=NFFT, noverlap=NFFT - HOP)
    change = change.T[: len(wrapped)]
    return x + change[pad : pad + n]


def loudness(x: np.ndarray, sr: int) -> float:
    """Integrated loudness, LUFS (ITU-R BS.1770-4, gated), of the loop."""

    def biquad(kind: str, f0: float, q: float, gain_db: float = 0.0):
        k = np.tan(np.pi * f0 / sr)
        a0 = 1 + k / q + k * k
        a = [1.0, 2 * (k * k - 1) / a0, (1 - k / q + k * k) / a0]
        if kind == "highpass":
            return [1.0, -2.0, 1.0], a
        vh = 10 ** (gain_db / 20)
        vb = vh**0.4996667741545416
        b = [(vh + vb * k / q + k * k) / a0, 2 * (k * k - vh) / a0, (vh - vb * k / q + k * k) / a0]
        return b, a

    y = np.concatenate([x[-sr:], x])
    for section in (
        biquad("shelf", 1681.974450955533, 0.7071752369554196, 3.999843853973347),
        biquad("highpass", 38.13547087602444, 0.5003270373238773),
    ):
        y = signal.lfilter(*section, y, axis=0)
    y = y[sr:]
    block, step = round(0.4 * sr), round(0.1 * sr)
    z = np.array([(y[i : i + block] ** 2).mean(0).sum() for i in range(0, len(y) - block, step)])
    lk = -0.691 + 10 * np.log10(z + 1e-20)
    z = z[lk > -70]
    z = z[-0.691 + 10 * np.log10(z) > -0.691 + 10 * np.log10(z.mean()) - 10]
    return float(-0.691 + 10 * np.log10(z.mean()))


def mend(x: np.ndarray, sr: int) -> np.ndarray:
    """repair(), then the whole loop raised to the loudness it had (the knocks carried some)."""
    y = repair(x, sr)
    return y * 10 ** ((loudness(x, sr) - loudness(y, sr)) / 20)


def main() -> None:
    if len(sys.argv) != 3:
        sys.exit("usage: repair_rain.py IN.wav OUT.wav")
    sr, data = wavfile.read(sys.argv[1])
    if data.dtype != np.int16 or data.ndim != 2:
        sys.exit("repair_rain: wants 16-bit stereo")
    x = data.astype(np.float64) / 32768.0
    before = strength(x, sr)
    if np.median(before) < 12.0:
        sys.exit("repair_rain: the hits don't stand out here (already mended, or another file)")
    y = mend(x, sr)
    if np.abs(y).max() >= 1.0:
        sys.exit("repair_rain: matching the loudness would clip")
    pcm = np.clip(np.round(y * 32768.0), -32768, 32767).astype(np.int16)
    wavfile.write(sys.argv[2], sr, pcm)
    y = pcm.astype(np.float64) / 32768.0
    after = strength(y, sr)
    for name, ch in (("left", 0), ("right", 1)):
        for label, s in (("before", before), ("after", after)):
            print(
                f"{name} {label}: {int((s[:, ch] >= 12).sum())} of {len(HITS)} hits 12 dB over "
                f"the rain, median {np.median(s[:, ch]):.1f} dB, worst {s[:, ch].max():.1f} dB"
            )
    print(f"frames {len(x)} -> {len(y)} ({len(y) / sr:.3f} s)")
    print(f"loudness {loudness(x, sr):.2f} -> {loudness(y, sr):.2f} LUFS")
    gain = np.median(np.abs(y[np.abs(x) > 0.01] / x[np.abs(x) > 0.01]))
    changed = np.any(np.abs(pcm - data * gain) > 2, axis=1)
    print(f"samples repaired {changed.mean() * 100:.1f}%, peak {np.abs(y).max():.3f}")
    step = np.abs(np.diff(y, axis=0))
    print(f"loop join step {np.abs(y[0] - y[-1]).max():.4f}, typical {np.percentile(step, 99):.4f}")


if __name__ == "__main__":
    main()
