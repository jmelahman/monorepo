#!/usr/bin/env python3
"""Cut the world's recorded sounds (waterfall, animals, harbour, town, night, Inner Sound).

    nix develop -c python3 scripts/world_sounds.py            every sound, plus CREDITS.txt
    nix develop -c python3 scripts/world_sounds.py cow_1 river    only those

Each source is the Freesound original (<id>__*) from anywhere under OC_FAB_AUDIO when it is
there, else the public MP3 preview, kept in OC_FAB_AUDIO/previews and fetched if missing. So an
original dropped into OC_FAB_AUDIO/originals is used on the next run, with the same cut points.
WAVs go to OC_AUDIO_OUT (default Veloverse/Content/Audio, gitignored). Sources, licences and
where each sound should play: docs/audio/world-sounds.md.
"""

from __future__ import annotations

import glob
import os
import re
import subprocess
import sys
import urllib.request
from typing import NamedTuple

import numpy as np
from scipy import ndimage, signal

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import audio_credits
import prepare_audio as P

SR = P.TARGET_SR


class Loop(NamedTuple):
    """A seamless loop: `seconds` from `start`, set to `lufs` (less if the peak limits)."""

    sound_id: int
    start: float
    seconds: float
    lufs: float
    hp_hz: float = 40.0
    lp_hz: float | None = None
    xfade: float = 3.0
    mono: bool = False
    level: tuple[float, float, float] | None = None  # see `level_out`


# Crowd voices: 3:1 above 3 dB over the middle level, so no one voice jumps out.
VOICES = (50.0, 3.0, 3.0)


class Call(NamedTuple):
    """A single mono sound with short fades, peak 0.65."""

    sound_id: int
    start: float
    seconds: float
    hp_hz: float = 100.0
    fade_out: float = 0.2
    lp_hz: float | None = None


SOUNDS: dict[str, Loop | Call] = {
    "waterfall_near": Loop(849934, 13.0, 60.0, -15.0, hp_hz=35.0),
    "waterfall_far": Loop(849934, 13.0, 60.0, -22.0, hp_hz=35.0, lp_hz=1600.0),
    "cow_1": Call(181955, 43.3, 1.0),
    "cow_2": Call(233130, 0.78, 2.52, hp_hz=80.0),
    "cow_3": Call(233133, 0.52, 1.88, hp_hz=80.0),
    "goat_1": Call(581240, 0.32, 1.02),
    "goat_2": Call(722658, 0.9, 1.4),
    "goat_3": Call(200333, 1.42, 1.06, fade_out=0.08),
    "sheep_1": Call(710300, 0.0, 1.8, fade_out=0.08),
    "sheep_2": Call(692900, 0.15, 1.75),
    "sheep_3": Call(210511, 1.29, 1.3),
    "night_crickets": Loop(530978, 13.5, 40.0, -24.0),
    "evening_insects": Loop(701473, 158.5, 40.0, -24.0),
    "night_owl_1": Call(202917, 6.66, 2.31, hp_hz=150.0),
    "night_owl_2": Call(59229, 19.3, 2.5, hp_hz=150.0),
    "hull_lap": Loop(361112, 135.5, 30.0, -22.0, mono=True),
    "rigging": Loop(658517, 1.0, 40.0, -23.0, hp_hz=70.0),
    "rope_creak_1": Call(145721, 31.1, 3.0, hp_hz=80.0, lp_hz=10000.0),
    "rope_creak_2": Call(145721, 54.2, 2.8, hp_hz=80.0, lp_hz=10000.0),
    "waterfront_quiet": Loop(682200, 6.5, 40.0, -20.0),
    "tram_pass": Call(861335, 5.35, 8.38, hp_hz=40.0),
    "city_hum": Loop(688276, 64.5, 45.0, -24.0, hp_hz=70.0),
    "people_quiet_street": Loop(689548, 114.0, 45.0, -23.0, hp_hz=110.0, level=VOICES),
    "people_square": Loop(659242, 24.0, 40.0, -22.0, hp_hz=110.0, level=VOICES),
    "pass_bike_2": Call(194860, 6.0, 6.5, hp_hz=80.0, fade_out=0.6),
    "stream_1": Loop(715694, 8.0, 30.0, -20.0, hp_hz=80.0, lp_hz=12000.0),
    "stream_2": Loop(136403, 17.0, 40.0, -20.0),
    "river": Loop(660252, 9.0, 30.0, -19.0),
    "cay_surf": Loop(569009, 1.0, 40.0, -18.0),
    "cay_palms": Loop(346106, 202.0, 45.0, -20.0),
    "terraces_insects_a": Loop(805467, 10.5, 30.0, -23.0, hp_hz=200.0, lp_hz=11000.0),
    "terraces_insects_b": Loop(198549, 28.0, 40.0, -23.0, mono=True),
    "jade_birds_stream": Loop(812934, 9.5, 40.0, -20.0, hp_hz=120.0),
    "jade_frogs": Loop(473572, 1.0, 45.0, -22.0),
    "steam_bubbling": Loop(829623, 0.0, 25.0, -20.0, hp_hz=70.0, xfade=2.0),
    "steam_hiss": Loop(79275, 12.5, 30.0, -21.0, hp_hz=70.0),
    "crown_wind": Loop(454092, 18.5, 45.0, -19.0),
    "glacier_crack_1": Call(376184, 38.52, 2.41, hp_hz=60.0),
    "glacier_crack_2": Call(376184, 8.36, 0.96, hp_hz=60.0),
    "cave_drips": Loop(402929, 81.0, 40.0, -24.0, hp_hz=150.0, level=(80.0, 0.0, 10.0)),
}

# The uploader's number in each preview's address.
PREVIEW_USER = {
    59229: 446095,
    79275: 8043,
    136403: 649468,
    145721: 981371,
    181955: 71257,
    194860: 213393,
    198549: 2739243,
    200333: 3159560,
    202917: 1635617,
    210511: 770707,
    233130: 4056007,
    233133: 4056007,
    346106: 801328,
    361112: 4415905,
    376184: 2776171,
    402929: 270868,
    454092: 612689,
    473572: 2409224,
    530978: 4424897,
    569009: 1648170,
    581240: 2247456,
    658517: 9034501,
    659242: 1648170,
    660252: 11673893,
    682200: 10938187,
    688276: 9034501,
    689548: 13504080,
    692900: 14166079,
    701473: 9034501,
    710300: 201532,
    715694: 97550,
    722658: 3200333,
    805467: 13973196,
    812934: 676927,
    829623: 9250976,
    849934: 18634554,
    861335: 15375955,
}


def library() -> str:
    """OC_FAB_AUDIO, the Unreal sandbox's library, or the host cache's."""
    if env := os.environ.get("OC_FAB_AUDIO"):
        return env
    if os.path.isdir("/workspace/ue/fab/audio"):
        return "/workspace/ue/fab/audio"
    script = os.path.join(P.REPO, "scripts", "cache_dir.sh")
    cache = subprocess.run(["bash", script], check=True, capture_output=True, text=True).stdout
    return os.path.join(cache.strip(), "fab", "audio")


def preview_url(sound_id: int) -> str:
    user = PREVIEW_USER[sound_id]
    return f"https://cdn.freesound.org/previews/{sound_id // 1000}/{sound_id}_{user}-hq.mp3"


def source(lib: str, sound_id: int) -> tuple[str, str]:
    """(path, "original" or "preview"); fetches the preview when there is neither."""
    found = sorted(
        glob.glob(os.path.join(glob.escape(lib), "**", f"{sound_id}__*"), recursive=True)
    )
    found = [p for p in found if not p.endswith((".part", ".crdownload"))]
    if found:
        return found[0], "original"
    path = os.path.join(lib, "previews", f"{sound_id}.mp3")
    if not os.path.isfile(path):
        os.makedirs(os.path.dirname(path), exist_ok=True)
        print(f"fetching the preview of {sound_id}")
        with urllib.request.urlopen(preview_url(sound_id), timeout=600) as r:
            data = r.read()
        with open(path + ".part", "wb") as f:
            f.write(data)
        os.replace(path + ".part", path)
    return path, "preview"


def decode(path: str) -> np.ndarray:
    """Up to 15 minutes as 44.1 kHz stereo floats, without DC."""
    raw = subprocess.run(
        ["ffmpeg", "-v", "error", "-t", "900", "-i", path, *f"-f f32le -ac 2 -ar {SR} -".split()],
        check=True,
        capture_output=True,
    ).stdout
    x = np.frombuffer(raw, np.float32).copy().reshape(-1, 2)
    return x - x.mean(0)


def lufs(a: np.ndarray) -> float:
    channels = 1 if a.ndim == 1 else a.shape[1]
    log = subprocess.run(
        f"ffmpeg -nostats -f f32le -ar {SR} -ac {channels} -i - -af ebur128 -f null -".split(),
        input=a.astype(np.float32).tobytes(),
        check=True,
        capture_output=True,
    ).stderr.decode()
    return float(re.findall(r"I:\s+(-?[\d.]+) LUFS", log)[-1])


def level_out(a: np.ndarray, percentile: float, above_db: float, ratio: float) -> np.ndarray:
    """Gentle compression of a loop: what is `above_db` over the `percentile` of its 50 ms level
    is turned down `ratio` to one. The windows wrap around, so the loop's join stays seamless."""
    power = (a * a).reshape(len(a), -1).max(axis=1).astype(float)
    env = np.sqrt(ndimage.uniform_filter1d(power, int(0.05 * SR), mode="wrap") + 1e-12)
    over = np.maximum(20 * np.log10(env / np.percentile(env, percentile)) - above_db, 0)
    gain = ndimage.uniform_filter1d(-over * (1 - 1 / ratio), int(0.1 * SR), mode="wrap")
    gain = 10 ** (gain / 20)
    return a * (gain if a.ndim == 1 else gain[:, None])


def cut_loop(x: np.ndarray, c: Loop) -> np.ndarray:
    seconds = min(c.seconds, len(x) / SR - c.xfade - 0.5)
    a = P.make_seamless_loop(
        x,
        seconds,
        start_sec=c.start,
        xfade_sec=c.xfade,
        hp_hz=c.hp_hz,
        lp_hz=c.lp_hz,
        target_rms=0.08,
    )
    if c.mono:
        a = a.mean(1)
    if c.level:
        a = level_out(a, *c.level)
    a = a * 10 ** ((c.lufs - lufs(a)) / 20)
    peak = float(np.abs(a).max())
    return a * (0.92 / peak) if peak > 0.92 else a


def cut_call(x: np.ndarray, c: Call) -> np.ndarray:
    sos = signal.butter(3, c.hp_hz, btype="highpass", fs=SR, output="sos")
    mono = signal.sosfiltfilt(sos, x.mean(1))
    if c.lp_hz:
        low = signal.butter(2, c.lp_hz, btype="lowpass", fs=SR, output="sos")
        mono = signal.sosfiltfilt(low, mono)
    start = round(c.start * SR)
    a = mono[start : start + round(c.seconds * SR)].copy()
    fade_in, fade_out = int(0.03 * SR), min(int(c.fade_out * SR), len(a) // 2)
    a[:fade_in] *= np.sin(np.linspace(0, np.pi / 2, fade_in))
    a[-fade_out:] *= np.cos(np.linspace(0, np.pi / 2, fade_out))
    return a * (0.65 / (np.abs(a).max() + 1e-9))


def main() -> None:
    names = sys.argv[1:] or list(SOUNDS)
    if unknown := [n for n in names if n not in SOUNDS]:
        sys.exit(f"no sound called {', '.join(unknown)}; there are: {', '.join(SOUNDS)}")
    lib = library()
    taken: dict[int, tuple[np.ndarray, str]] = {}
    previews = []
    for name in names:
        c = SOUNDS[name]
        if c.sound_id not in taken:
            path, grade = source(lib, c.sound_id)
            taken = {c.sound_id: (decode(path), grade)}  # one take in memory at a time
        x, grade = taken[c.sound_id]
        a = cut_loop(x, c) if isinstance(c, Loop) else cut_call(x, c)
        P.write_wav(f"{name}.wav", a.reshape(len(a), -1))
        if grade == "preview":
            previews.append(name)
    if not sys.argv[1:]:
        with open(os.path.join(P.OUT, "CREDITS.txt"), "w", encoding="utf-8") as f:
            f.write(audio_credits.text())
    print(f"cut {len(names)} sounds, {len(previews)} from previews: {' '.join(previews) or '-'}")


if __name__ == "__main__":
    main()
