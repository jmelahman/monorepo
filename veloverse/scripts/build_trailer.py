"""Capture and assemble the Veloverse 30.34 s cinema teaser v3 (1080p or 4K60 master).

Usage (``--hero`` instead captures the landing page's 18 s seamless loop, no text or HUD):
  uv run -q --no-project --with numpy --with scipy --with pillow --with imageio-ffmpeg \\
    python -I scripts/build_trailer.py [--master] [--assemble-only] \\
    [--shots 09_mc_coast_eve,14_ui_stats_basic] [--music /path/to/track.wav] [--music-offset 26.16]
"""

from __future__ import annotations

import argparse
import contextlib
import importlib.util
import os
import shutil
import subprocess
import sys
import wave
from dataclasses import dataclass, replace

import imageio_ffmpeg
import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont
from scipy import signal
from scipy.io import wavfile

UE_BIN = os.path.join(os.environ.get("UE_ROOT", ""), "Engine/Binaries/Linux/UnrealEditor")
PROJECT = "/workspace/ue/Veloverse/Veloverse.uproject"
MAP = "/Game/World/L_World"
AUDIO_DIR = "/workspace/veloverse/Veloverse/Content/Audio"
FAB_AUDIO = "/workspace/ue/fab/audio"
FONT_DIR = "/workspace/ue/Veloverse/Content/Menu"


def _load_scratch():
    here = os.path.dirname(os.path.abspath(__file__))
    spec = importlib.util.spec_from_file_location("scratch", os.path.join(here, "scratch.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


scratch = _load_scratch()
OUT_ROOT = os.environ.get("OC_TRAILER_OUT") or scratch.scratch_path("trailer")
DEFAULT_MUSIC = os.path.join(OUT_ROOT, "Nocturnal Pulse.wav")
TARGET_SR = 48000

# Exact bar duration at 146.3 BPM (73.15 BPM half-time): 1 bar = 1.640 s, half-bar = 0.820 s.
BAR = 1.64
HALF_BAR = BAR / 2.0


@dataclass
class Shot:
    name: str
    seconds: float
    extra_args: list[str]
    settle_sec: float = 4.5
    hud: bool = False
    fade_in: float = 0.0
    fade_out: float = 0.0
    title_overlay: bool = False
    story_text: str = ""
    story_start: float = 0.5
    story_dur: float = 2.2
    story_pos: str = "upper"  # "upper" | "center" | "bottom"
    story_fade: float = 0.45  # the card's fade in: the shot's own fade_in to rise with it
    dark: bool = False  # graded down and vignetted: the opening's low-key look
    vignette: float = 0.0  # a vignette alone, its angle in radians (ffmpeg's default is pi/5)
    push: float = 0.0  # a slow zoom in over the shot, as a fraction of the frame
    mirror: bool = False  # flipped left to right before the text, to set the direction of travel


# 30.5 s beat-locked teaser v3, shot in the 5 Dec world. Starts are metres along
# the Grand Tour (Harbor 0-2000, Coast -14700, Greenwood -27150, Vael -40550, Frostholm -53950,
# Moor -63450, Coast -71950, Harbor). The user (5 Dec): open dark on the wheels, into a wide
# evening bridge crossing; interesting places over straight roads; fewer cuts after the drop; a
# longer ride from behind out to the coast; no workouts menu or stats page; an outro with the
# skyscrapers against the sun setting over the ocean.
#    0.00 -  3.38 s: the wheels on the Big Sur coast road in the evening (pushing in)
#    3.38 -  6.90 s: the bridge in the evening, from behind-left, toward Vael's peaks
#    6.90 - 11.48 s: the cockpit along Greenwood's meadow edge by day, to the drop
#   11.48 - 15.51 s: the drop: four 1.0 s cockpit cuts (the lakefront skyline, snow, harbour
#                    lamps, rain)
#   15.51 - 20.54 s: down out of Greenwood's shore wood into the bay, by day from behind
#   20.54 - 25.13 s: a rainy workout
#   25.13 - 30.50 s: over the harbour to the lighthouse, the skyline across the bay, the title
# Every cut, in the cut's time at the default music offset, on a measured onset of the track. The
# bridge hands to the ride on the swell after the loud hit at 6.40 (the user, 5 Dec: the cut on
# the hit itself felt "half a second early"), and the chain ticks from about 10 s. After the drop
# the hits come every 0.255 s, and the four cockpit cuts take four of them each, 1.0 s (the user:
# "1.2s max").
CUTS = (0.0, 3.38, 6.90, 7 * BAR, 12.48, 13.48, 14.50, 15.51, 16.52, 17.53, 20.17, 25.13, 30.50)


def span(i: int) -> float:
    """The length of shot i, from cut i to cut i + 1."""
    return CUTS[i + 1] - CUTS[i]


SHOTS: list[Shot] = [
    Shot(
        "01_wheels_dark",
        span(0),
        [
            # Backlit low-angle Big Sur silhouette (v2 mood in the 5 Dec world): crisp rider/bike
            # silhouette against the dusk sky, wildflowers on the bank, heading right to left into
            # the bridge with clean framing.
            "-RideStart=12580",
            "-RideWatts=220",
            "-RideView=2",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSunYaw=155",
            "-RideSunPitch=7",
            "-RideCine=track,1.65,-1.05,0.48,0.62,54",
            "-ExecCmds=r.Streaming.FullyLoadUsedTextures 1,grass.CullDistanceScale 2.5",
        ],
        settle_sec=12.0,
        fade_in=1.4,
        push=0.18,
        vignette=0.4,
        story_text="An open world to ride indoors.",
        story_start=0.0,
        story_dur=3.2,
        story_fade=1.4,
        story_pos="center",
    ),
    Shot(
        "02_bridge_eve",
        span(1),
        [
            "-RideStart=26950",
            "-RideWatts=195",
            "-RideView=2",
            # Low evening sun over the bay so the water shimmers gold behind the silhouetted rider
            # and sweeping telephoto bridge cables (v2 drama in the 5 Dec world). Disable Lumen
            # diffuse indirect + motion blur on this tracking shot so neither wall ghosting nor
            # spoke noise appears around the wheels.
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSunYaw=142",
            "-RideSunPitch=18",
            "-RideCine=track,6.5,-13.5,5.0,1.0,36",
            "-ExecCmds=r.Lumen.DiffuseIndirect.Allow 0,r.MotionBlurQuality 0",
        ],
        settle_sec=12.0,
    ),
    Shot(
        "03_cockpit_green",
        span(2),
        [
            # Greenwood forest road by day: dense knee-high green grass with subtle wildflowers
            # under tall sunlit trees and dappled shadows.
            "-RideStart=25500",
            "-RideWatts=185",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
        ],
        settle_sec=12.0,
    ),
    # The drop: six beat-locked cockpit cuts across distinct biomes and weather, with Low motion
    # and no sway.
    Shot(
        "04_mc_lakefront",
        span(3),
        ["-RideStart=72705", "-RideWatts=185", "-RideView=1", "-RideTimeOfDay=2", "-RideWeather=1"],
        settle_sec=12.0,
    ),
    Shot(
        "05_mc_frostholm",
        span(4),
        ["-RideStart=40265", "-RideWatts=195", "-RideView=1", "-RideTimeOfDay=2", "-RideWeather=1"],
        settle_sec=12.0,
    ),
    Shot(
        "06_mc_greenwood",
        span(5),
        [
            # Sunlit Greenwood asphalt between snow and Moor, with lush grass and wildflowers.
            "-RideStart=22500",
            "-RideWatts=190",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideSunPitch=42",
            "-RideTreeCull=900",
            "-RideWeather=1",
        ],
        settle_sec=12.0,
    ),
    Shot(
        "07_mc_moor",
        span(6),
        [
            "-RideStart=62950",
            "-RideWatts=185",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideSunPitch=16",
            "-RideWeather=1",
        ],
        settle_sec=12.0,
    ),
    Shot(
        "08_mc_bridge_eve",
        span(7),
        [
            "-RideStart=26950",
            "-RideWatts=195",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSunYaw=115",
            "-RideSunPitch=8",
        ],
        settle_sec=12.0,
    ),
    Shot(
        "09_mc_rain",
        span(8),
        [
            # Coastal rain with dense grass, wet reflective puddles, guardrail, and cliffs.
            "-RideStart=10050",
            "-RideWatts=185",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=3",
        ],
        settle_sec=12.0,
    ),
    # Emerging from Greenwood's wooded hill into the coastal right-hand bend, smooth lean without
    # excess pedaling sway.
    Shot(
        "10_coast_descent",
        span(9),
        [
            "-RideStart=19535",
            "-RideWatts=210",
            "-RideFogMul=2.6",
            "-RideSunPitch=34",
            "-RideTreeCull=800",
            "-RideView=2",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSway",
            "-RideMotion=2",
        ],
        settle_sec=12.0,
    ),
    Shot(
        "13_workout_rain",
        span(10),
        [
            # Grassy coastal approach to Harbor in evening rain with dense 3D grass and wet tarmac.
            "-RideStart=71000",
            "-RideWatts=195",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=3",
            "-RideWorkout=Sweet spot",
            "-RideWorkoutSkip=593",
            "-RideMotion=1",
        ],
        settle_sec=12.0,
        hud=True,
        fade_in=0.3,
        story_text="Structured workouts. Built in.",
        story_start=0.6,
        story_dur=3.5,
        story_pos="center",
    ),
    # The outro: over the open bay toward the sunset, lighthouse on the right point and skyline
    # across the water, with the title over the golden shimmer.
    Shot(
        "15_finale_lighthouse",
        span(11),
        [
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSunYaw=348",
            "-RideSunPitch=5",
            "-RideFogMul=0.55",
            "-RideTreeCull=900",
            "-RideDrone=3850,2250,24,1950,2750,28,3960,2350,38,1950,2750,24",
        ],
        settle_sec=12.0,
        fade_in=0.60,
        fade_out=1.3,
        title_overlay=True,
    ),
]


# The landing page's background loop (docs/media/hero-loop.mp4): six calm takes of the teaser's
# shots, with no title, story text or HUD: the evening bridge, Greenwood and the lakefront from the
# bars, the coast road above the sea stacks (the site's Coast still) and the S-bend just below it,
# and the lighthouse sunset, which dissolves back into the bridge. The chase takes hold 3.4 s on
# screen and the rest 2.6 s (the user, 12 Dec: the third-person ones are the coolest). Each take
# is captured a crossfade longer, and the last dissolves into the first take's opening frames, so
# the end joins the start without a seam: 3 x 3.4 s + 3 x 2.6 s = 18 s.
HERO_XFADE = 0.4
HERO_TAKE = 2.6 + HERO_XFADE
HERO_CHASE = 3.4 + HERO_XFADE
HERO_KBPS = 3300  # 18 s at 3.3 Mb/s is about 7.6 MB with overhead, under the 8 MB budget
# The takes by name, each a teaser shot ("from", else the same name) with its length and settle
# time changed and args replaced by prefix (None drops one).
HERO_TAKES: dict[str, dict] = {
    "02_bridge_eve": {"seconds": HERO_CHASE},
    "03_cockpit_green": {},
    "04_mc_lakefront": {},
    # The site's Coast still (docs/img/coast-descent.jpg): the right-hander at 19.575 km with the
    # sea stacks ahead. A 100 m run-up at 450 W brings the rider into it faster than the teaser,
    # so the bike leans further (the user, 12 Dec: more lean), on the same motion Medium. The
    # rider holds the 210 W seated pose rather than 450 W's tuck (RideEffort, from W/kg), and the
    # FTP is raised so 450 W isn't a sprint and the bike doesn't rock.
    "10_coast_sea": {
        "from": "10_coast_descent",
        "seconds": HERO_CHASE,
        "settle_sec": 10.5,
        "args": {
            "-RideStart=": "-RideStart=19475",
            "-RideWatts=": "-RideWatts=450",
            "-RideEffort=": "-RideEffort=0.9",
            "-RideFtp=": "-RideFtp=500",
        },
    },
    # Three seconds later than the teaser, the rider is at about 44 km/h on the exit of the
    # right-hander and takes the left flick at 19.68 km (R 80 m) through the take, on the
    # teaser's motion Medium (High rolled the bike too far here, the user, 12 Dec).
    "10_coast_descent": {"seconds": HERO_CHASE, "settle_sec": 15.0},
    "15_finale_lighthouse": {},
}


def hero_shots() -> list[Shot]:
    """The hero takes: the teaser shots' camera and world args, without any text or grading."""
    by_name = {s.name: s for s in SHOTS}
    shots = []
    for name, change in HERO_TAKES.items():
        base = by_name[change.get("from", name)]
        args = list(base.extra_args)
        for prefix, arg in change.get("args", {}).items():
            args = [a for a in args if not a.startswith(prefix)] + ([arg] if arg else [])
        shots.append(
            replace(
                base,
                name=name,
                seconds=change.get("seconds", HERO_TAKE),
                extra_args=args,
                settle_sec=change.get("settle_sec", base.settle_sec),
                hud=False,
                fade_in=0.0,
                fade_out=0.0,
                title_overlay=False,
                story_text="",
                dark=False,
                vignette=0.0,
                push=0.0,
            )
        )
    return shots


def assemble_hero(shots: list[Shot], clips_dir: str, fps: int, out_mp4: str) -> None:
    """Crossfade the takes into one seamless loop and encode it for the web (H.264, no audio)."""
    ffmpeg = imageio_ffmpeg.get_ffmpeg_exe()
    x = HERO_XFADE
    inputs: list[str] = []
    graph: list[str] = []
    for i, s in enumerate(shots):
        inputs += ["-framerate", str(fps), "-i", os.path.join(clips_dir, s.name, "f_%05d.png")]
        graph.append(
            f"[{i}:v]trim=duration={s.seconds:.3f},setpts=PTS-STARTPTS,"
            f"fps={fps},format=yuv420p,settb=AVTB[t{i}]"
        )
    # The first take's opening half second is held back for the end, where the last take
    # dissolves into it; the loop then restarts on the very next frame of that take.
    graph.append("[t0]split[h0][b0]")
    graph.append(f"[h0]trim=duration={x:.3f},setpts=PTS-STARTPTS[head]")
    graph.append(f"[b0]trim=start={x:.3f},setpts=PTS-STARTPTS[body]")
    prev, length = "body", shots[0].seconds - x
    chain = [f"t{i}" for i in range(1, len(shots))] + ["head"]
    for j, nxt in enumerate(chain):
        out = "v" if j == len(chain) - 1 else f"x{j}"
        graph.append(
            f"[{prev}][{nxt}]xfade=transition=fade:duration={x:.3f}:offset={length - x:.3f}[{out}]"
        )
        length += (shots[j + 1].seconds if nxt != "head" else x) - x
        prev = out
    common = [
        ffmpeg,
        "-nostdin",
        "-y",
        *inputs,
        "-filter_complex",
        ";".join(graph),
        "-map",
        "[v]",
        "-an",
        "-c:v",
        "libx264",
        "-preset",
        "slow",
        "-profile:v",
        "high",
        "-pix_fmt",
        "yuv420p",
        "-b:v",
        f"{HERO_KBPS}k",
        "-maxrate",
        f"{HERO_KBPS * 3 // 2}k",
        "-bufsize",
        f"{HERO_KBPS * 2}k",
        "-g",
        str(fps * 2),
        "-passlogfile",
        os.path.join(clips_dir, "x264pass"),
    ]
    subprocess.run(
        [*common, "-pass", "1", "-f", "mp4", os.devnull],
        check=True,
        stdin=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    subprocess.run([*common, "-pass", "2", "-movflags", "+faststart", out_mp4], check=True)
    mb = os.path.getsize(out_mp4) / (1024 * 1024)
    print(f"[done] {out_mp4} ({length:.2f} s, {mb:.1f} MB)", flush=True)


def capture_shot(shot: Shot, width: int, height: int, fps: int, clips_dir: str) -> None:
    shot_dir = os.path.join(clips_dir, shot.name)
    if os.path.islink(shot_dir):
        os.unlink(shot_dir)
    elif os.path.exists(shot_dir):
        shutil.rmtree(shot_dir)
    os.makedirs(shot_dir, exist_ok=True)
    os.chmod(shot_dir, 0o777)

    frames = max(1, round(shot.seconds * fps))
    cmd = [
        # The shared derived data cache, and no core dumps.
        "bash",
        os.path.join(os.path.dirname(os.path.abspath(__file__)), "ue_env.sh"),
        UE_BIN,
        PROJECT,
        MAP,
        "-game",
        "-RenderOffscreen",
        "-Unattended",
        "-NoLoadingScreen",
        "-windowed",
        f"-resx={width}",
        f"-resy={height}",
        # Without it the engine clamps the window to the (absent) display and every frame came
        # out 888x500 whatever -resx asked for (5 Dec).
        "-ForceRes",
        "-nosplash",
        "-Benchmark",
        f"-FPS={fps}",
        "-RideQuality=3",
        f"-RideClip={shot_dir}",
        f"-RideClipStart={shot.settle_sec:.2f}",
        f"-RideClipFrames={frames}",
        f"-RideClipHud={1 if shot.hud else 0}",
        *shot.extra_args,
    ]
    # Every shot rides with the handlebar motion on Low (the user, 5 Dec): on the default the bars
    # rocked with each stroke and the dappled shadows under the trees swung with them.
    if not any(a.startswith("-RideMotion=") for a in shot.extra_args):
        cmd.append("-RideMotion=1")
    log_path = os.path.join(clips_dir, f"{shot.name}.log")
    print(f"[capture] {shot.name}: {frames} frames @ {width}x{height} {fps}fps ...", flush=True)
    with open(log_path, "wb") as lf:
        rc = subprocess.run(cmd, stdout=lf, stderr=subprocess.STDOUT, timeout=1800).returncode
    pngs = sorted(f for f in os.listdir(shot_dir) if f.endswith(".png"))
    print(f"[capture] {shot.name}: exit={rc}, {len(pngs)}/{frames} PNGs", flush=True)
    if len(pngs) < frames:
        raise RuntimeError(
            f"{shot.name} produced only {len(pngs)}/{frames} frames (see {log_path})"
        )


def load_wav_48k(path: str, normalize: bool = True) -> np.ndarray:
    sr, data = wavfile.read(path)
    if data.dtype == np.int16:
        x = data.astype(np.float32) / 32768.0
    elif data.dtype == np.int32:
        x = data.astype(np.float32) / 2147483648.0
    else:
        x = data.astype(np.float32)
    if x.ndim == 1:
        x = np.stack([x, x], axis=1)
    elif x.shape[1] > 2:
        x = x[:, :2]
    if sr != TARGET_SR:
        g = int(np.gcd(sr, TARGET_SR))
        x = signal.resample_poly(x, TARGET_SR // g, sr // g, axis=0).astype(np.float32)
    if normalize:
        x -= np.mean(x, axis=0, keepdims=True)
        rms = float(np.sqrt(np.mean(x * x) + 1e-12))
        if rms > 1e-6:
            x *= 0.16 / rms
    return x


def loop_slice(x: np.ndarray, n: int) -> np.ndarray:
    reps = (n // max(len(x), 1)) + 2
    return np.tile(x, (reps, 1))[:n].copy()


def build_soundtrack(
    shots: list[Shot],
    out_wav: str,
    music_path: str | None = None,
    music_offset: float = 6.86,
) -> None:
    total_sec = sum(s.seconds for s in shots)
    n_total = round(total_sec * TARGET_SR)
    mix = np.zeros((n_total, 2), dtype=np.float32)

    def add_bed(
        rel_or_abs: str, t0: float, dur: float, gain: float, fi: float = 0.2, fo: float = 0.25
    ):
        path = rel_or_abs if os.path.isabs(rel_or_abs) else os.path.join(AUDIO_DIR, rel_or_abs)
        if not os.path.exists(path):
            return
        i0 = max(0, round(t0 * TARGET_SR))
        n = min(round(dur * TARGET_SR), n_total - i0)
        if n <= 0:
            return
        seg = loop_slice(load_wav_48k(path), n) * gain
        n_fi = min(round(fi * TARGET_SR), n // 2)
        n_fo = min(round(fo * TARGET_SR), n // 2)
        if n_fi > 0:
            seg[:n_fi] *= np.linspace(0.0, 1.0, n_fi, dtype=np.float32)[:, None]
        if n_fo > 0:
            seg[-n_fo:] *= np.linspace(1.0, 0.0, n_fo, dtype=np.float32)[:, None]
        mix[i0 : i0 + n] += seg

    freehub = os.path.join(
        FAB_AUDIO,
        "bike/freehub/splicesound_back_wheel_coasting/218302__splicesound__bike-back-wheel-coasting.wav",
    )
    wind_rush = os.path.join(FAB_AUDIO, "bike/wind/air_rush/267899__chemicatz__air_rush.wav")
    t = 0.0
    for s in shots:
        if s.name == "01_wheels_dark":
            add_bed("tire_asphalt.wav", t, s.seconds + 0.2, 0.60, fi=1.2, fo=0.25)
            add_bed(freehub, t + 0.3, 2.4, 0.42, fi=0.6, fo=0.4)
        elif s.name == "02_bridge_eve":
            add_bed(wind_rush, t, s.seconds + 0.2, 0.50, fi=0.25, fo=0.25)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.44, fi=0.2, fo=0.2)
            add_bed("bed_coast_surf.wav", t, s.seconds + 0.2, 0.26, fi=0.4, fo=0.3)
        elif s.name == "03_cockpit_green":
            add_bed(wind_rush, t, s.seconds + 0.2, 0.62, fi=0.2, fo=0.3)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.48, fi=0.15, fo=0.2)
            add_bed(freehub, t + 3.1, 1.75, 0.36, fi=0.2, fo=0.35)
        elif (
            s.name.startswith("04_mc_")
            or s.name.startswith("05_mc_")
            or s.name.startswith("06_mc_")
            or s.name.startswith("07_mc_")
            or s.name.startswith("08_mc_")
        ) and not s.name.endswith("lakefront"):
            add_bed("tire_asphalt.wav", t, s.seconds, 0.44, fi=0.06, fo=0.06)
        elif s.name == "09_mc_rain":
            add_bed("bed_rain.wav", t, s.seconds + 0.1, 0.62, fi=0.06, fo=0.08)
        elif s.name == "04_mc_lakefront":
            add_bed(wind_rush, t, s.seconds + 0.1, 0.52, fi=0.06, fo=0.08)
        elif s.name == "10_coast_descent":
            add_bed("bed_coast_surf.wav", t, s.seconds + 0.2, 0.40, fi=0.3, fo=0.3)
            add_bed(wind_rush, t, s.seconds + 0.2, 0.50, fi=0.1, fo=0.2)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.50, fi=0.08, fo=0.15)
            add_bed(freehub, t + 0.4, 2.0, 0.40, fi=0.15, fo=0.3)
        elif s.name == "13_workout_rain":
            add_bed("bed_rain.wav", t - 0.1, s.seconds + 0.4, 0.68, fi=0.2, fo=0.5)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.38, fi=0.15, fo=0.3)
        elif s.name == "15_finale_lighthouse":
            add_bed("bed_harbour_lake.wav", t - 0.3, s.seconds + 0.3, 0.48, fi=0.6, fo=2.0)
            add_bed("bed_coast_surf.wav", t, s.seconds, 0.34, fi=0.6, fo=2.2)
        t += s.seconds

    if music_path and os.path.exists(music_path):
        mus = load_wav_48k(music_path, normalize=False)
        off = max(0, round(music_offset * TARGET_SR))
        if off + n_total <= len(mus):
            m_seg = mus[off : off + n_total].copy()
        else:
            m_seg = loop_slice(mus[off:], n_total)
        fi = min(round(0.8 * TARGET_SR), n_total // 4)
        fo = min(round(3.2 * TARGET_SR), n_total // 3)
        m_seg[:fi] *= np.linspace(0.0, 1.0, fi, dtype=np.float32)[:, None]
        m_seg[-fo:] *= np.linspace(1.0, 0.0, fo, dtype=np.float32)[:, None]
        mix = mix * 0.22 + m_seg * 1.05

    mix = np.tanh(mix * 1.12) * 0.92
    pcm = np.clip(mix * 32767.0, -32768.0, 32767.0).astype(np.int16)
    with wave.open(out_wav, "wb") as wf:
        wf.setnchannels(2)
        wf.setsampwidth(2)
        wf.setframerate(TARGET_SR)
        wf.writeframes(pcm.tobytes())
    print(f"[audio] wrote {out_wav} ({total_sec:.2f}s @ 48 kHz stereo)", flush=True)


def make_story_card(text: str, pos: str, width: int, height: int, out_png: str) -> None:
    scale = height / 1080.0
    px = 78 if len(text) > 28 else 86
    font = ImageFont.truetype(os.path.join(FONT_DIR, "Fraunces-SemiBold.ttf"), round(px * scale))
    cx = width // 2
    y_frac = {"top": 0.04, "upper": 0.18, "center": 0.43, "bottom": 0.78}.get(pos, 0.18)
    y = int(height * y_frac)

    scrim = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    sdraw = ImageDraw.Draw(scrim)
    bbox = sdraw.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    pad_x, pad_y = round(64 * scale), round(28 * scale)
    x0 = cx - tw / 2
    sdraw.rounded_rectangle(
        [x0 - pad_x, y - pad_y, x0 + tw + pad_x, y + th + pad_y],
        radius=round(40 * scale),
        fill=(6, 8, 7, 95),
    )
    scrim = scrim.filter(ImageFilter.GaussianBlur(radius=round(34 * scale)))

    draw = ImageDraw.Draw(scrim)
    off = max(2, round(3 * scale))
    for dx, dy in ((off, off), (-off // 2, off), (off, -off // 2)):
        draw.text((x0 + dx, y + dy), text, font=font, fill=(6, 8, 7, 235))
    draw.text((x0, y), text, font=font, fill=(248, 244, 236, 255))
    scrim.save(out_png)


def make_title_card(width: int, height: int, out_png: str) -> None:
    img = Image.new("RGBA", (width, height), (8, 10, 9, 148))
    draw = ImageDraw.Draw(img)
    scale = height / 1080.0
    serif = ImageFont.truetype(os.path.join(FONT_DIR, "Fraunces-SemiBold.ttf"), round(136 * scale))
    sub_f = ImageFont.truetype(os.path.join(FONT_DIR, "Inter-Medium.ttf"), round(24 * scale))

    cx, cy = width // 2, int(height * 0.46)
    title = "Veloverse"
    tw = draw.textlength(title, font=serif)
    draw.text((cx - tw / 2, cy - round(76 * scale)), title, font=serif, fill=(243, 238, 228, 255))

    sub = "Open-world indoor cycling"
    sw = draw.textlength(sub, font=sub_f)
    draw.text((cx - sw / 2, cy + round(88 * scale)), sub, font=sub_f, fill=(214, 208, 196, 225))
    img.save(out_png)


def assemble(
    shots: list[Shot],
    clips_dir: str,
    width: int,
    height: int,
    cap_fps: int,
    out_mp4: str,
    music: str | None,
    music_offset: float,
) -> None:
    ffmpeg = imageio_ffmpeg.get_ffmpeg_exe()
    wav_path = os.path.join(clips_dir, "soundtrack.wav")
    build_soundtrack(shots, wav_path, music, music_offset)

    title_png = os.path.join(clips_dir, "title_card.png")
    make_title_card(width, height, title_png)

    seg_mp4s: list[str] = []
    for s in shots:
        shot_dir = os.path.join(clips_dir, s.name)
        seg_out = os.path.join(clips_dir, f"{s.name}.mp4")
        base_vf = [f"scale={width}:{height}:flags=lanczos", "fps=60"]
        if s.mirror:
            base_vf.append("hflip")
        if s.push > 0:
            n_frames = max(1, round(s.seconds * 60))
            base_vf.append(
                f"zoompan=z='1+{s.push}*on/{n_frames}':x='iw/2-(iw/zoom/2)':y='ih/2-(ih/zoom/2)'"
                f":d=1:s={width}x{height}:fps=60"
            )
        if s.dark:
            base_vf.append("eq=gamma=0.95:saturation=0.9:contrast=1.06,vignette=angle=PI/3.6")
        elif s.vignette > 0:
            base_vf.append(f"vignette=angle={s.vignette:.3f}")
        if s.fade_in > 0:
            base_vf.append(f"fade=t=in:st=0:d={s.fade_in:.2f}")
        if s.fade_out > 0 and not s.title_overlay:
            fade_st = max(0.0, s.seconds - s.fade_out)
            base_vf.append(f"fade=t=out:st={fade_st:.2f}:d={s.fade_out:.2f}")

        if s.title_overlay:
            fade_st = max(0.0, s.seconds - s.fade_out)
            bg_in = f",fade=t=in:st=0:d={s.fade_in:.2f}" if s.fade_in > 0 else ""
            f_complex = (
                f"[0:v]scale={width}:{height}:flags=lanczos,fps=60{bg_in}[bg];"
                f"[1:v]format=rgba,fade=t=in:st=1.4:d=1.1:alpha=1[ov];"
                f"[bg][ov]overlay=0:0:shortest=1,"
                f"fade=t=out:st={fade_st:.2f}:d={s.fade_out:.2f}[v]"
            )
            cmd = [
                ffmpeg,
                "-nostdin",
                "-y",
                "-framerate",
                str(cap_fps),
                "-i",
                os.path.join(shot_dir, "f_%05d.png"),
                "-loop",
                "1",
                "-i",
                title_png,
                "-t",
                f"{s.seconds:.3f}",
                "-filter_complex",
                f_complex,
                "-map",
                "[v]",
                "-c:v",
                "libx264",
                "-crf",
                "17",
                "-pix_fmt",
                "yuv420p",
                seg_out,
            ]
        elif s.story_text:
            card_png = os.path.join(clips_dir, f"card_{s.name}.png")
            make_story_card(s.story_text, s.story_pos, width, height, card_png)
            t_in = s.story_start
            t_out = max(t_in + s.story_fade + 0.3, s.story_start + s.story_dur - 0.45)
            f_complex = (
                f"[0:v]{','.join(base_vf)}[bg];"
                f"[1:v]format=rgba,"
                f"fade=t=in:st={t_in:.2f}:d={s.story_fade:.2f}:alpha=1,"
                f"fade=t=out:st={t_out:.2f}:d=0.45:alpha=1[ov];"
                f"[bg][ov]overlay=0:0:shortest=1[v]"
            )
            cmd = [
                ffmpeg,
                "-nostdin",
                "-y",
                "-framerate",
                str(cap_fps),
                "-i",
                os.path.join(shot_dir, "f_%05d.png"),
                "-loop",
                "1",
                "-i",
                card_png,
                "-t",
                f"{s.seconds:.3f}",
                "-filter_complex",
                f_complex,
                "-map",
                "[v]",
                "-c:v",
                "libx264",
                "-crf",
                "17",
                "-pix_fmt",
                "yuv420p",
                seg_out,
            ]
        else:
            cmd = [
                ffmpeg,
                "-nostdin",
                "-y",
                "-framerate",
                str(cap_fps),
                "-i",
                os.path.join(shot_dir, "f_%05d.png"),
                "-t",
                f"{s.seconds:.3f}",
                "-vf",
                ",".join(base_vf),
                "-c:v",
                "libx264",
                "-crf",
                "17",
                "-pix_fmt",
                "yuv420p",
                seg_out,
            ]
        subprocess.run(
            cmd,
            check=True,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
        )
        seg_mp4s.append(seg_out)
        print(f"[encode] {s.name} -> {seg_out}", flush=True)

    concat_txt = os.path.join(clips_dir, "concat.txt")
    with open(concat_txt, "w") as f:
        for seg in seg_mp4s:
            f.write(f"file '{seg}'\n")

    cmd_final = [
        ffmpeg,
        "-nostdin",
        "-y",
        "-f",
        "concat",
        "-safe",
        "0",
        "-i",
        concat_txt,
        "-i",
        wav_path,
        "-c:v",
        "libx264",
        "-preset",
        "slow",
        "-crf",
        "18",
        "-pix_fmt",
        "yuv420p",
        "-c:a",
        "aac",
        "-b:a",
        "256k",
        "-shortest",
        "-movflags",
        "+faststart",
        out_mp4,
    ]
    subprocess.run(cmd_final, check=True, stdin=subprocess.DEVNULL)
    mb = os.path.getsize(out_mp4) / (1024 * 1024)
    print(f"[done] {out_mp4} ({mb:.1f} MB)", flush=True)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument(
        "--master",
        action="store_true",
        help="Render 4K 60fps master (default: 1080p 30->60fps teaser v3)",
    )
    ap.add_argument(
        "--assemble-only",
        action="store_true",
        help="Skip UE capture and re-assemble existing PNGs",
    )
    ap.add_argument("--shots", default="", help="Comma-separated subset of shot names to capture")
    ap.add_argument(
        "--music",
        default=DEFAULT_MUSIC if os.path.exists(DEFAULT_MUSIC) else None,
        help="Optional WAV music track to layer under the sound design",
    )
    ap.add_argument(
        "--music-offset",
        type=float,
        default=6.86,
        help="Start offset (seconds) into the music track for beat-drop alignment",
    )
    ap.add_argument(
        "--hero",
        action="store_true",
        help="Capture and encode the landing page's seamless loop (1080p30, no audio)",
    )
    args = ap.parse_args()
    with contextlib.suppress(OSError, ValueError):
        scratch.prune_scratch()

    if args.hero:
        clips_dir = os.path.join(OUT_ROOT, "hero_1080p30")
        os.makedirs(clips_dir, exist_ok=True)
        want = {s.strip() for s in args.shots.split(",") if s.strip()}
        shots = hero_shots()
        if not args.assemble_only:
            for s in shots:
                if not want or s.name in want:
                    capture_shot(s, 1920, 1080, 30, clips_dir)
        assemble_hero(shots, clips_dir, 30, os.path.join(OUT_ROOT, "veloverse_hero_loop.mp4"))
        return

    width, height, cap_fps = (3840, 2160, 60) if args.master else (1920, 1080, 30)
    tag = "teaser_v3_4k60" if args.master else "teaser_v3_1080p60"
    clips_dir = os.path.join(OUT_ROOT, tag)
    os.makedirs(clips_dir, exist_ok=True)

    want = {s.strip() for s in args.shots.split(",") if s.strip()} if args.shots else None
    if not args.assemble_only:
        for s in SHOTS:
            if want and s.name not in want:
                continue
            capture_shot(s, width, height, cap_fps, clips_dir)

    out_mp4 = os.path.join(OUT_ROOT, f"veloverse_{tag}.mp4")
    assemble(SHOTS, clips_dir, width, height, cap_fps, out_mp4, args.music, args.music_offset)


if __name__ == "__main__":
    sys.exit(main())
