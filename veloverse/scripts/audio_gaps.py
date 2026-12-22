#!/usr/bin/env python3
"""Cuts a ride's sound out of the game's raw recording and checks it for gaps.

    audio_gaps.py RAW.pcm --out CLIP.wav   cut CLIP.wav, then check it
    audio_gaps.py CLIP.wav                 check a 16-bit stereo clip

RAW is what SDL's disk driver writes: 48 kHz float32, 6 channels, the ride's sound in the first
two, from boot on. A gap is a short run of exact zeros in both: the mixer had nothing to play.
The clip runs from the first sound to the last. Exit 1 when gaps are more than --limit of it, or
it has no sound at all.
"""

import argparse
import re
import sys
import wave
from array import array

RATE = 48000
RAW_CHANNELS = 6
# An underrun is at least 256 frames of zeros; a sound crossing zero is a few.
MIN_GAP_S = 0.002
# Longer than any frame: a silence the game meant (a pause, a menu).
MAX_GAP_S = 2.0
LIMIT = 0.005


def read_raw(path):
    """The first two channels of a raw recording, as interleaved 16-bit stereo."""
    samples = array("f")
    with open(path, "rb") as f:
        data = f.read()
    frame = RAW_CHANNELS * samples.itemsize
    samples.frombytes(data[: len(data) - len(data) % frame])
    stereo = array("h", bytes(len(samples) // RAW_CHANNELS * 4))
    for side in (0, 1):
        stereo[side::2] = array(
            "h",
            (max(-32768, min(32767, round(v * 32767))) for v in samples[side::RAW_CHANNELS]),
        )
    return stereo


def read_wav(path):
    with wave.open(path, "rb") as f:
        if f.getsampwidth() != 2 or f.getnchannels() != 2:
            raise ValueError(f"{path}: not 16-bit stereo")
        rate = f.getframerate()
        samples = array("h", f.readframes(f.getnframes()))
    return samples, rate


def write_wav(path, stereo):
    with wave.open(path, "wb") as f:
        f.setnchannels(2)
        f.setsampwidth(2)
        f.setframerate(RATE)
        f.writeframes(stereo.tobytes())


def sounding(stereo):
    """A byte a frame: 0 where both channels are exactly zero."""
    left, right = (bytes(map(bool, stereo[side::2])) for side in (0, 1))
    both = int.from_bytes(left, "big") | int.from_bytes(right, "big")
    return both.to_bytes(len(left), "big")


def trim(stereo):
    """The clip from its first sound to its last; empty when it has none."""
    mask = sounding(stereo)
    first = mask.find(1)
    if first < 0:
        return array("h")
    return stereo[first * 2 : (mask.rfind(1) + 1) * 2]


def gaps(stereo, rate=RATE):
    """The lengths, in frames, of the short runs of exact zeros."""
    runs = re.finditer(rb"\x00{%d,}" % max(1, int(MIN_GAP_S * rate)), sounding(stereo))
    return [len(m[0]) for m in runs if len(m[0]) <= MAX_GAP_S * rate]


def check(stereo, rate=RATE, limit=LIMIT):
    """(passed, one line saying what was found)."""
    stereo = trim(stereo)
    frames = len(stereo) // 2
    if not frames:
        return False, "the clip is silent"
    found = gaps(stereo, rate)
    share = sum(found) / frames
    line = (
        f"{share:.2%} of {frames / rate:.1f} s is short-gap silence "
        f"({len(found)} gaps, longest {max(found, default=0) / rate * 1000:.0f} ms; "
        f"limit {limit:.2%})"
    )
    return share <= limit, line


def main(argv=None):
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("input", help="raw recording with --out, else a WAV clip")
    parser.add_argument("--out", help="the clip to cut from a raw recording")
    parser.add_argument("--limit", type=float, default=LIMIT, help="allowed share (default 0.005)")
    args = parser.parse_args(argv)
    if args.out:
        stereo, rate = trim(read_raw(args.input)), RATE
        write_wav(args.out, stereo)
    else:
        stereo, rate = read_wav(args.input)
    passed, line = check(stereo, rate, args.limit)
    print(f"audio_gaps: {'ok' if passed else 'FAIL'}: {args.out or args.input}: {line}")
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main())
