"""Take the knocks out of bed_rain.wav (the user's QA, 27 Dec).

The recording (rain on leaves, a microphone on a helmet) has two drips that fall like metronomes on
it, and loud single drops that come back every time the 12 s loop does. Every moment standing
12 dB or more over the rain around it, in either channel, from 800 Hz up or from 3 kHz up, is found
by measurement. There, and at the drips' measured times, the short-time spectrum cells louder than
the rain either side are turned down to it. Nothing is copied from elsewhere in the loop, so no
piece of rain is heard twice, and smaller drops stay. The length and the loop points stay, and away
from a hit the samples only take the one gain that restores the loudness. The loop is treated as a
circle, so a hit at the join is mended too.

    python3 scripts/repair_rain.py IN.wav OUT.wav     # prints the hits before and after

prepare_audio.py runs the same repair when it builds the bed.
"""

from __future__ import annotations

import sys

import numpy as np
from scipy import ndimage, signal
from scipy.io import wavfile

# The two drips' times, seconds into the 12 s bed built from Freesound 719747. They are mended even
# where one is under the 12 dB, or the rest of its train would still be heard keeping time.
# fmt: off
DRIPS = (
    0.190, 0.535, 0.932, 1.125, 1.722, 2.051, 2.319, 3.177, 3.514, 4.111, 4.302, 4.707, 5.304,
    5.428, 5.899, 6.493, 6.555, 7.086, 7.683, 8.273, 8.808, 9.468, 9.933, 10.069, 10.676, 11.061,
    11.270, 11.869,
)
# fmt: on

BANDS_HZ = (800.0, 3000.0)
KNOCK_DB = 12.0  # nothing this far over the rain around it is left
FIND_DB = 11.0  # found and mended from here, for a margin under KNOCK_DB
EDGE_DB = 6.0  # a found hit lasts while it is this far over
RATE = 500  # envelope points a second
NFFT = 512
HOP = 128
LOW_HZ = 350.0  # below this the hits are lost in the rain's rumble
CAP = 2.0  # a mended cell is at most this many times the rain's median power there
BEFORE_S = 0.010
AFTER_S = 0.045  # how long a drip rings
PASSES = 8


def over_rain(x: np.ndarray, sr: int, low_hz: float) -> np.ndarray:
    """The loop's envelope above low_hz over its running median, dB, (RATE points a second, 2)."""
    sos = signal.butter(4, low_hz, "highpass", fs=sr, output="sos")
    y = signal.sosfiltfilt(sos, np.concatenate([x[-sr:], x, x[:sr]]), axis=0)[sr:-sr]
    step = sr // RATE
    env = np.sqrt(ndimage.uniform_filter1d(y**2, step, axis=0, mode="wrap"))[::step]
    floor = ndimage.median_filter(env, size=(RATE // 2 + 1, 1), mode="wrap")
    return 20 * np.log10((env + 1e-9) / (floor + 1e-9))


def knocks(x: np.ndarray, sr: int, db: float = KNOCK_DB) -> list[tuple[float, float]]:
    """(start, end) seconds of every moment db or more over the rain, either band or channel.

    A span that crosses the loop join starts before 0 or ends past the loop's length."""
    spans = []
    for low_hz in BANDS_HZ:
        level = over_rain(x, sr, low_hz).max(axis=1)
        n = len(level)
        # Three turns of the loop, so a hit on the join is one span.
        turns = np.tile(level, 3)
        label, _ = ndimage.label(turns > EDGE_DB)
        for (run,) in ndimage.find_objects(label):
            if turns[run].max() >= db and n <= run.start + int(turns[run].argmax()) < 2 * n:
                rate = sr / (sr // RATE)
                spans.append(((run.start - n) / rate, (run.stop - n) / rate))
    return sorted(spans)


def strength(x: np.ndarray, sr: int, times=DRIPS, low_hz: float = 800.0) -> np.ndarray:
    """Each time's loudest moment over the rain around it, dB, per channel."""
    over = over_rain(x, sr, low_hz)
    rate = sr / (sr // RATE)
    out = []
    for t in times:
        i = np.arange(round((t - BEFORE_S) * rate), round((t + 0.02) * rate)) % len(over)
        out.append(over[i].max(axis=0))
    return np.array(out)


def repair(x: np.ndarray, sr: int) -> np.ndarray:
    """x (frames, 2), floats, a seamless loop; returns the mended loop."""
    n = len(x)
    length = n / sr
    pad = sr  # a second of the loop either side, so the join is mended like any other moment

    def spectrum(y):
        wrapped = np.concatenate([y[-pad:], y, y[:pad]])
        freqs, times, z = signal.stft(wrapped.T, sr, nperseg=NFFT, noverlap=NFFT - HOP)
        return freqs, times - pad / sr, z

    freqs, times, first = spectrum(x)
    bins = freqs >= LOW_HZ
    spans = [(t - BEFORE_S, t + AFTER_S) for t in DRIPS]
    y = x
    for _ in range(PASSES):
        found = knocks(y, sr, FIND_DB)
        if not found and y is not x:
            return y
        spans = sorted(set(spans) | {(a - 0.004, b + 0.006) for a, b in found})
        every = [(a + k * length, b + k * length) for a, b in spans for k in (-1, 0, 1)]
        dirty = np.zeros(len(times), bool)
        for a, b in every:
            dirty |= (times >= a) & (times <= b)
        z = spectrum(y)[2]
        gain = np.ones(z.shape)
        for a, b in every:
            cols = np.flatnonzero((times >= a) & (times <= b))
            if len(cols) == 0:
                continue
            mid = (a + b) / 2
            near = np.flatnonzero((np.abs(times - mid) < 0.5) & ~dirty)
            if len(near) == 0:
                raise RuntimeError(f"no clean rain near {mid:.3f} s")
            level = np.median(np.abs(first[:, :, near]) ** 2, axis=2)  # (2, bins)
            turn = np.sqrt(CAP * level[:, :, None]) / (np.abs(z[:, :, cols]) + 1e-12)
            gain[:, :, cols] = np.where(bins[None, :, None], np.minimum(turn, 1.0), 1.0)
        _, change = signal.istft(z * (gain - 1), sr, nperseg=NFFT, noverlap=NFFT - HOP)
        y = y + change.T[pad : pad + n]
    if knocks(y, sr):
        raise RuntimeError("knocks are left after every pass")
    return y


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
    if np.median(strength(x, sr)) < KNOCK_DB:
        sys.exit("repair_rain: the drips don't stand out here (already mended, or another file)")
    y = mend(x, sr)
    if np.abs(y).max() >= 1.0:
        sys.exit("repair_rain: matching the loudness would clip")
    pcm = np.clip(np.round(y * 32768.0), -32768, 32767).astype(np.int16)
    wavfile.write(sys.argv[2], sr, pcm)
    y = pcm.astype(np.float64) / 32768.0
    for label, v in (("before", x), ("after", y)):
        for low_hz in BANDS_HZ:
            over = over_rain(v, sr, low_hz)
            d = strength(v, sr, low_hz=low_hz)
            print(
                f"{label}, {low_hz:.0f} Hz up: loudest over the rain left {over[:, 0].max():.1f} "
                f"right {over[:, 1].max():.1f} dB; drips' median left {np.median(d[:, 0]):.1f} "
                f"right {np.median(d[:, 1]):.1f} dB"
            )
        print(f"{label}: {len(knocks(v, sr))} hits {KNOCK_DB:.0f} dB or more over (both bands)")
    print(f"frames {len(x)} -> {len(y)} ({len(y) / sr:.3f} s)")
    print(f"loudness {loudness(x, sr):.2f} -> {loudness(y, sr):.2f} LUFS")
    gain = np.median(np.abs(y[np.abs(x) > 0.01] / x[np.abs(x) > 0.01]))
    changed = np.any(np.abs(pcm - data * gain) > 2, axis=1)
    print(f"samples repaired {changed.mean() * 100:.1f}%, peak {np.abs(y).max():.3f}")
    step = np.abs(np.diff(y, axis=0))
    print(f"loop join step {np.abs(y[0] - y[-1]).max():.4f}, typical {np.percentile(step, 99):.4f}")


if __name__ == "__main__":
    main()
