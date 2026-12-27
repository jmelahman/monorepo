"""Capture and assemble Veloverse trailers (teaser v3, hero loop, and v1.1 Steam trailer).

Usage:
  # Dry run of the v1.1 Steam 60 s gameplay trailer (stdlib only, no Unreal or ffmpeg):
  python3 scripts/build_trailer.py --steam --dry-run [--batch 1]

  # Capture batch 1..4 inside vv (resumable ~15 min Unreal jobs):
  python3 -I scripts/build_trailer.py --steam --batch 1 --skip-existing

  # Assemble final 1080p30 Steam MP4 (numpy/scipy/pillow + ffmpeg):
  python3 scripts/build_trailer.py --steam --assemble-only [--ffmpeg /path/to/ffmpeg]

  # Rebuild only the soundtrack over an existing MP4 (video stream copied):
  python3 scripts/build_trailer.py --steam \\
    --sound-only steam-release/trailer/veloverse_steam_1080p.mp4 \\
    --out-mp4 /path/to/trailer_sound_v2.mp4 [--ffmpeg /path/to/ffmpeg]

  # Legacy teaser v3 / landing-page loop:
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
import signal
import subprocess
import sys
import wave
from dataclasses import dataclass, replace

HERE = os.path.dirname(os.path.abspath(__file__))
if HERE not in sys.path:
    sys.path.insert(0, HERE)
import oc_map  # noqa: E402

REPO_ROOT = os.path.dirname(HERE)
UE_BIN = os.path.join(os.environ.get("UE_ROOT", ""), "Engine/Binaries/Linux/UnrealEditor")
PROJECT = "/workspace/ue/Veloverse/Veloverse.uproject"
MAP = oc_map.resolve_level()
AUDIO_DIRS = (
    "/workspace/ue/Veloverse/Content/Audio",
    os.path.expanduser("~/.cache/veloverse/Veloverse/Content/Audio"),
    "/workspace/veloverse/Veloverse/Content/Audio",
    os.path.join(REPO_ROOT, "Veloverse/Content/Audio"),
)
FAB_AUDIO = "/workspace/ue/fab/audio"
FONT_DIRS = (
    "/workspace/ue/Veloverse/Content/Menu",
    os.path.expanduser("~/.cache/veloverse/Veloverse/Content/Menu"),
    os.path.join(REPO_ROOT, "steam-release/fonts"),
    os.path.join(REPO_ROOT, "Veloverse/Fonts"),
)


def _resolve_ffmpeg(override: str | None = None) -> str:
    for candidate in (override, os.environ.get("FFMPEG"), shutil.which("ffmpeg")):
        if candidate and os.path.exists(candidate):
            return candidate
    try:
        import imageio_ffmpeg

        return imageio_ffmpeg.get_ffmpeg_exe()
    except ImportError as exc:
        raise RuntimeError(
            "ffmpeg not found: pass --ffmpeg, set FFMPEG, install imageio-ffmpeg, or run inside vv"
        ) from exc


def _resolve_audio_path(rel_or_abs: str) -> str | None:
    if os.path.isabs(rel_or_abs):
        return rel_or_abs if os.path.exists(rel_or_abs) else None
    for base in AUDIO_DIRS:
        cand = os.path.join(base, rel_or_abs)
        if os.path.exists(cand):
            return cand
    return None


def _font_path(filename: str) -> str:
    for base in FONT_DIRS:
        cand = os.path.join(base, filename)
        if os.path.exists(cand):
            return cand
    raise FileNotFoundError(f"Font {filename} not found in {FONT_DIRS}")


def _load_scratch():
    spec = importlib.util.spec_from_file_location("scratch", os.path.join(HERE, "scratch.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


scratch = _load_scratch()
OUT_ROOT = os.environ.get("OC_TRAILER_OUT") or scratch.scratch_path("trailer")
DEFAULT_MUSIC = os.path.join(OUT_ROOT, "Nocturnal Pulse.wav")
# Suno paid-plan track "Open Quest" (105.87 BPM -> 2.2669 s/bar, first beat at 0.130 s).
# Kept outside git like other Suno takes (docs/audio/suno-tracks.md).
STEAM_MUSIC = os.environ.get("OC_STEAM_MUSIC") or os.path.expanduser(
    "~/.cache/veloverse-suno/Open-Quest.wav"
)
STEAM_MUSIC_OFFSET = 0.130  # measured first downbeat of Open-Quest.wav
STEAM_BPM = 105.87
STEAM_BAR = 240.0 / STEAM_BPM  # ~2.2669 s per bar (~1.1335 s half-bar)
STEAM_VIDEO_KBPS = 9000
STEAM_MIN_KBPS = 6500
STEAM_MAX_KBPS = 14000
STEAM_BUF_KBPS = 18000
# The same cut refilmed at 3840x2160 for YouTube (--steam --4k).
YOUTUBE_4K_KBPS = (52000, 45000, 65000, 104000)  # video, min, max, buffer
# Lakefront walkers and traffic arrived in the game after the cut was approved.
YOUTUBE_4K_ARGS = ("-RideLakefrontLife=0", "-RideTraffic=0")
STEAM_SUBTITLE = "Open-world indoor cycling"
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
    batch: int = 1  # resumable ~15 min capture batch (1..4 for STEAM_SHOTS)
    island: str = ""  # region label for dry-run coverage checks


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


# ---------------------------------------------------------------------------
# v1.1 Steam gameplay trailer — Step 2 retake plan
# 49.87 s = 22.0 bars @ 105.87 BPM (Open-Quest.wav, Suno paid plan, offset 0.130 s;
# kept outside git in ~/.cache/veloverse-suno/, credited in docs/audio/suno-tracks.md).
# Matches steam-release/trailer/SHOTS.md: world-first, rider small/from behind,
# zero face close-ups, first ~9 s legible without sound, 72.7% HUD-on gameplay (10/13 shots),
# 9/13 real in-game chase/cockpit cameras, all five named regions (two landmasses joined by
# two bridges), rain spray, falling snow, 2-abreast bridge pack (-RidePacer=2), bright midday
# workout, 2-rider warm afternoon lakefront (-RidePacer=1) + lighthouse finale. Zero spaces
# inside any Unreal CLI arg.
#
# Every cut lands on a whole bar (and every 2-bar showcase lands on an even bar):
#   - Bar  4.0 ( 9.07 s): bass drop lands on s03_coast_turnout_hud (Coast cliff bend)
#   - Bar  8.0 (18.14 s): s06_vael_valley_wide holds full 2.0 bars (4.53 s)
#   - Bar 12.0 (27.20 s): phrase drop lands on s08_frostholm_snow (2.0 bars)
#   - Bar 16.0 (36.27 s): phrase shift lands on s11_harbor_workout (2.0 bars)
#   - Bar 18.0 (40.80 s): s12_harbor_peloton_eve (2-rider scene, 2.0 bars) builds to drop
#   - Bar 20.0 (45.34 s): final drop = Outro (s13_finale_lighthouse + title card)
# ---------------------------------------------------------------------------
STEAM_CUT_BARS: tuple[float, ...] = (
    0.0,  # s01_harbor_open        (2.0 bars = 4.53 s)
    2.0,  # s02_vael_bridge_pack   (2.0 bars = 4.53 s)
    4.0,  # s03_coast_turnout_hud  (1.0 bar  = 2.27 s)  <- Bar 4 bass drop
    5.0,  # s04_greenwood_descent  (1.0 bar  = 2.27 s)
    6.0,  # s05_greenwood_cockpit  (2.0 bars = 4.53 s)
    8.0,  # s06_vael_valley_wide   (2.0 bars = 4.53 s)  <- full 2 bars on even bar 8
    10.0,  # s07_vael_tower_hud    (2.0 bars = 4.53 s)
    12.0,  # s08_frostholm_snow    (2.0 bars = 4.53 s)  <- Bar 12 phrase downbeat
    14.0,  # s09_moor_hud          (1.0 bar  = 2.27 s)
    15.0,  # s10_coast_rain_spray  (1.0 bar  = 2.27 s)
    16.0,  # s11_harbor_workout    (2.0 bars = 4.53 s)  <- Bar 16 phrase shift
    18.0,  # s12_harbor_peloton_eve (2.0 bars = 4.53 s) <- 2-rider build into Bar 20
    20.0,  # s13_finale_lighthouse (2.0 bars = 4.53 s)  <- Bar 20 final drop = outro
    22.0,  # end                   (22.0 bars = 49.87 s)
)
STEAM_CUTS: tuple[float, ...] = tuple(b * STEAM_BAR for b in STEAM_CUT_BARS)

# Start points (tour metres along The Grand Tour) — kept in one table because world rebuilds
# shift road metres slightly. Edit here or pass --starts shot=metre,... after checking stills.
STEAM_START_METRES: dict[str, int] = {
    "s01_harbor_open": 72680,
    "s02_vael_bridge_pack": 26750,
    "s03_coast_turnout_hud": 13000,
    "s04_greenwood_descent": 19535,
    "s05_greenwood_cockpit": 25500,
    "s06_vael_valley_wide": 36200,
    "s07_vael_tower_hud": 38850,
    "s08_frostholm_snow": 40265,
    "s09_moor_hud": 62950,
    "s10_coast_rain_spray": 10050,
    "s11_harbor_workout": 71100,
    "s12_harbor_peloton_eve": 73170,
}

# Finale drone path targeting the relocated lighthouse (3451, 2212, 8) from slightly higher over
# the bay so the lighthouse islet's low foreground tip stays clean behind the trees.
STEAM_FINALE_DRONE = "3780,2020,38,3340,2250,18,3700,2060,44,3280,2270,20"


def steam_span(i: int) -> float:
    return STEAM_CUTS[i + 1] - STEAM_CUTS[i]


def _start_arg(name: str) -> str:
    return f"-RideStart={STEAM_START_METRES[name]}"


def parse_start_overrides(spec: str) -> dict[str, int]:
    """Parse 'shot1=12345,shot2=67890' into a dict of shot-name -> integer tour metre."""
    overrides: dict[str, int] = {}
    if not spec.strip():
        return overrides
    for item in spec.split(","):
        item = item.strip()
        if not item:
            continue
        if "=" not in item:
            raise ValueError(f"Invalid --starts entry {item!r}; expected shot_name=metre")
        name, val = item.split("=", 1)
        name = name.strip()
        metre = round(float(val.strip()))
        if metre < 0:
            raise ValueError(f"Negative start metre for {name}: {metre}")
        overrides[name] = metre
    return overrides


def apply_start_overrides(shots: list[Shot], overrides: dict[str, int]) -> list[Shot]:
    """Return a copy of shots with -RideStart= replaced for any shot named in overrides."""
    if not overrides:
        return list(shots)
    known = {s.name for s in shots}
    unknown = sorted(set(overrides) - known)
    if unknown:
        raise ValueError(f"Unknown shot name(s) in --starts: {', '.join(unknown)}")
    out: list[Shot] = []
    for s in shots:
        if s.name not in overrides:
            out.append(s)
            continue
        if not any(a.startswith("-RideStart=") for a in s.extra_args):
            raise ValueError(f"{s.name} does not use -RideStart= (drone shot)")
        new_args = [
            f"-RideStart={overrides[s.name]}" if a.startswith("-RideStart=") else a
            for a in s.extra_args
        ]
        out.append(replace(s, extra_args=new_args))
    return out


STEAM_SHOTS: list[Shot] = [
    Shot(
        "s01_harbor_open",
        steam_span(0),
        [
            _start_arg("s01_harbor_open"),
            "-RideWatts=215",
            "-RideFtp=260",
            "-RideView=2",
            "-RideBody=male",
            "-RideBike=road_midnight",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
        ],
        settle_sec=10.0,
        hud=True,
        story_text="Ride a whole world from home.",
        story_start=0.25,
        story_dur=3.60,
        story_pos="upper",
        story_fade=0.35,
        batch=1,
        island="Harbor",
    ),
    Shot(
        "s02_vael_bridge_pack",
        steam_span(1),
        [
            _start_arg("s02_vael_bridge_pack"),
            # 142 W stays below the 2.0 W/kg pacer's pass threshold so the player never pulls
            # out into the left passing lane (strictly 2-abreast pairs throughout).
            "-RideWatts=142",
            "-RideView=2",
            "-RideBody=male",
            "-RideBike=road_midnight",
            # Staggered 5-rider echelon (at most 2 abreast; never 3-wide/3-deep).
            "-RidePacer=2",
            "-RideTimeOfDay=1",
            "-RideWeather=1",
            "-RideSunYaw=-41",
            "-RideSunPitch=16",
            "-RideFogMul=0.6",
            "-RideCine=track,-24,0.3,5.2,4.2,54",
        ],
        settle_sec=10.0,
        hud=True,
        story_text="Five regions. One open road.",
        story_start=0.30,
        story_dur=3.55,
        story_pos="upper",
        story_fade=0.35,
        batch=1,
        island="Vael",
    ),
    Shot(
        "s03_coast_turnout_hud",
        steam_span(2),
        [
            # Sweeping Big Sur cliff curve (+38.7 deg) in real chase view; hits Bar 4 bass drop.
            _start_arg("s03_coast_turnout_hud"),
            "-RideWatts=210",
            "-RideView=2",
            "-RideBody=female",
            "-RideBike=gravel_ochre",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunPitch=34",
        ],
        settle_sec=12.0,
        hud=True,
        batch=1,
        island="The Coast",
    ),
    Shot(
        "s04_greenwood_descent",
        steam_span(3),
        [
            _start_arg("s04_greenwood_descent"),
            "-RideWatts=210",
            "-RideView=2",
            "-RideBody=male",
            "-RideBike=road_coral",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunPitch=34",
            "-RideFogMul=2.6",
            "-RideTreeCull=800",
            "-RideSway",
            "-RideMotion=2",
        ],
        settle_sec=12.0,
        hud=True,
        batch=2,
        island="Greenwood",
    ),
    Shot(
        "s05_greenwood_cockpit",
        steam_span(4),
        [
            _start_arg("s05_greenwood_cockpit"),
            "-RideWatts=205",
            "-RideFtp=260",
            "-RideView=1",
            "-RideBody=female",
            "-RideBike=endurance_jade",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunPitch=38",
        ],
        settle_sec=12.0,
        hud=True,
        story_text="Connect your smart trainer.",
        story_start=0.30,
        story_dur=3.55,
        story_pos="upper",
        story_fade=0.35,
        batch=2,
        island="Greenwood",
    ),
    Shot(
        "s06_vael_valley_wide",
        steam_span(5),
        [
            # High bird's-eye Vael angle above pine tops (z=8.5 m, lookZ=4.2 m) with alpine
            # midday sun shining down the valley (SunYaw=-35, SunPitch=54) so road, meadow, and
            # distant snow peaks are brightly lit; kept at full 2.0 bars per user.
            _start_arg("s06_vael_valley_wide"),
            "-RideWatts=195",
            "-RideView=2",
            "-RideBody=female",
            "-RideBike=road_midnight",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunYaw=-35",
            "-RideSunPitch=54",
            "-RideCine=track,-20,-3.5,8.5,4.2,52",
        ],
        settle_sec=10.0,
        hud=False,
        batch=2,
        island="Vael",
    ),
    Shot(
        "s07_vael_tower_hud",
        steam_span(6),
        [
            # Sunlit lush green Vael valley descent (38850 m, well before the Frostholm paint
            # border) with snow peaks visible ahead, in real chase view.
            _start_arg("s07_vael_tower_hud"),
            "-RideWatts=205",
            "-RideView=2",
            "-RideBody=male",
            "-RideBike=endurance_jade",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunYaw=-25",
            "-RideSunPitch=54",
        ],
        settle_sec=12.0,
        hud=True,
        batch=3,
        island="Vael",
    ),
    Shot(
        "s08_frostholm_snow",
        steam_span(7),
        [
            _start_arg("s08_frostholm_snow"),
            "-RideWatts=225",
            "-RideFtp=260",
            "-RideView=2",
            "-RideBody=female",
            "-RideBike=gravel_ochre",
            "-RideTimeOfDay=2",
            "-RideWeather=3",
        ],
        settle_sec=12.0,
        hud=True,
        story_text="Sun, rain and snow.",
        story_start=0.30,
        story_dur=3.55,
        story_pos="upper",
        story_fade=0.35,
        batch=3,
        island="Frostholm",
    ),
    Shot(
        "s09_moor_hud",
        steam_span(8),
        [
            _start_arg("s09_moor_hud"),
            "-RideWatts=230",
            "-RideFtp=260",
            "-RideView=2",
            "-RideBody=male",
            "-RideBike=gravel_ochre",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunPitch=30",
            "-RideTreeCull=900",
        ],
        settle_sec=26.0,
        hud=True,
        batch=3,
        island="The Moor",
    ),
    Shot(
        "s10_coast_rain_spray",
        steam_span(9),
        [
            _start_arg("s10_coast_rain_spray"),
            "-RideWatts=240",
            "-RideView=2",
            "-RideBody=female",
            "-RideBike=road_coral",
            "-RideTimeOfDay=2",
            "-RideWeather=3",
        ],
        settle_sec=12.0,
        hud=True,
        batch=4,
        island="The Coast",
    ),
    Shot(
        "s11_harbor_workout",
        steam_span(10),
        [
            # Bright midday clear Harbor approach bend so the structured workout HUD reads cleanly
            # (rain is already featured in s10).
            _start_arg("s11_harbor_workout"),
            "-RideWatts=205",
            "-RideView=1",
            "-RideBody=male",
            "-RideBike=endurance_jade",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunPitch=32",
            "-RideWorkout=Sweet",
            "-RideWorkoutSkip=615",
        ],
        settle_sec=12.0,
        hud=True,
        story_text="Structured workouts. Built in.",
        story_start=0.30,
        story_dur=3.55,
        story_pos="upper",
        story_fade=0.35,
        batch=4,
        island="Harbor",
    ),
    Shot(
        "s12_harbor_peloton_eve",
        steam_span(11),
        [
            # 2-rider scene from the game's own cockpit view with the HUD (the user's pick, 26 Dec);
            # 73170 m, 12 s settle. The solo pacer sits 4.5 m up and 80 cm toward the middle, so the
            # whole bike is clear of the bars and the HUD; out of its wheel there is no draft, so
            # 145 W against its 2.0 W/kg holds the gap. Sun from the water side (yaw 235, pitch 16):
            # at yaw 55 it sat behind the park trees and left riders and path in shade. Lumen's
            # screen probe history left dark crescents trailing the back wheel, so it is off for
            # this capture only (the game keeps it: it is what holds the bounce light steady).
            _start_arg("s12_harbor_peloton_eve"),
            "-RideWatts=145",
            "-RideFtp=260",
            "-RideView=1",
            "-RideBody=female",
            "-RideBike=road_midnight",
            "-RidePacer=1",
            "-RidePacerAhead=4.5",
            "-RidePacerOut=-80",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSunPitch=16",
            "-RideSunYaw=235",
            "-RideFogMul=0.5",
            "-RideExec=r.Lumen.ScreenProbeGather.Temporal 0",
            "-RideExecAt=1",
        ],
        settle_sec=12.0,
        hud=True,
        batch=4,
        island="Harbor",
    ),
    Shot(
        "s13_finale_lighthouse",
        steam_span(12),
        [
            # Bright blue-to-gold late-afternoon lighthouse drone (TimeOfDay=2, side-lit sun
            # illuminating lighthouse, skyline, and green lawn) landing on the Bar 20 final drop;
            # upper-sky title card leaves lower 58% (bay + lighthouse) 100% transparent.
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            f"-RideSunYaw={os.environ.get('OC_S13_SUN_YAW', '20')}",
            f"-RideSunPitch={os.environ.get('OC_S13_SUN_PITCH', '16')}",
            "-RideFogMul=0.35",
            "-RideTreeCull=900",
            f"-RideDrone={STEAM_FINALE_DRONE}",
        ],
        settle_sec=10.0,
        hud=False,
        fade_in=0.35,
        fade_out=1.20,
        title_overlay=True,
        batch=4,
        island="Harbor",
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


def assemble_hero(
    shots: list[Shot], clips_dir: str, fps: int, out_mp4: str, ffmpeg_bin: str | None = None
) -> None:
    """Crossfade the takes into one seamless loop and encode it for the web (H.264, no audio)."""
    ffmpeg = _resolve_ffmpeg(ffmpeg_bin)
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


def build_capture_cmd(
    shot: Shot,
    width: int,
    height: int,
    fps: int,
    shot_dir: str,
    profile: str | None = None,
) -> list[str]:
    cmd = [
        # The shared derived data cache, no core dumps, and an isolated clean profile (or caller's).
        "bash",
        os.path.join(HERE, "ue_env.sh"),
        "--isolate",
        *(["--profile", profile] if profile else []),
        "--",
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
        f"-RideClipFrames={max(1, round(shot.seconds * fps))}",
        f"-RideClipHud={1 if shot.hud else 0}",
        *shot.extra_args,
    ]
    # Every shot rides with the handlebar motion on Low (the user, 5 Dec): on the default the bars
    # rocked with each stroke and the dappled shadows under the trees swung with them.
    if not any(a.startswith("-RideMotion=") for a in shot.extra_args):
        cmd.append("-RideMotion=1")
    return cmd


def _count_pngs(shot_dir: str) -> int:
    if not os.path.isdir(shot_dir):
        return 0
    return sum(1 for f in os.listdir(shot_dir) if f.endswith(".png"))


def _shot_raw_mp4(clips_dir: str, name: str) -> str:
    return os.path.join(clips_dir, f"{name}_raw.mp4")


def _review_still(clips_dir: str, name: str) -> str:
    return os.path.join(clips_dir, "review", f"{name}.png")


def _free_gb(path: str) -> float:
    probe = path if os.path.exists(path) else os.path.dirname(path) or "/"
    return shutil.disk_usage(probe).free / (1024**3)


def _check_disk(path: str, min_free_gb: float, label: str) -> None:
    if min_free_gb <= 0:
        return
    free = _free_gb(path)
    print(f"[disk] {label}: {free:.1f} GB free (min {min_free_gb:.1f} GB)", flush=True)
    if free < min_free_gb:
        raise RuntimeError(f"Low disk space ({free:.1f} GB free < {min_free_gb:.1f} GB); stopping")


def encode_raw_and_clean(
    shot: Shot,
    width: int,
    height: int,
    fps: int,
    clips_dir: str,
    ffmpeg_bin: str | None = None,
) -> None:
    """Save one full-size mid-shot review still, encode raw PNGs to MP4, and delete the PNGs."""
    shot_dir = os.path.join(clips_dir, shot.name)
    pngs = sorted(f for f in os.listdir(shot_dir) if f.endswith(".png"))
    frames = max(1, round(shot.seconds * fps))
    if len(pngs) < frames:
        raise RuntimeError(f"{shot.name}: expected {frames} PNGs, found {len(pngs)}")

    # Save first, middle, and last full-size review stills.
    review_dir = os.path.join(clips_dir, "review")
    os.makedirs(review_dir, exist_ok=True)
    mid_dst = _review_still(clips_dir, shot.name)
    first_dst = os.path.join(review_dir, f"{shot.name}_first.png")
    last_dst = os.path.join(review_dir, f"{shot.name}_last.png")
    shutil.copy2(os.path.join(shot_dir, pngs[0]), first_dst)
    shutil.copy2(os.path.join(shot_dir, pngs[len(pngs) // 2]), mid_dst)
    shutil.copy2(os.path.join(shot_dir, pngs[-1]), last_dst)

    ffmpeg = _resolve_ffmpeg(ffmpeg_bin)
    raw_mp4 = _shot_raw_mp4(clips_dir, shot.name)
    cmd = [
        ffmpeg,
        "-nostdin",
        "-y",
        "-framerate",
        str(fps),
        "-i",
        os.path.join(shot_dir, "f_%05d.png"),
        "-t",
        f"{shot.seconds:.3f}",
        "-vf",
        f"scale={width}:{height}:flags=lanczos",
        "-c:v",
        "libx264",
        "-preset",
        "fast",
        "-crf",
        "14",
        "-pix_fmt",
        "yuv420p",
        raw_mp4,
    ]
    subprocess.run(cmd, check=True, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL)
    mb = os.path.getsize(raw_mp4) / (1024 * 1024)
    shutil.rmtree(shot_dir)
    print(
        f"[clean] {shot.name}: saved {mid_dst}, encoded {raw_mp4} ({mb:.1f} MB), deleted raw PNGs",
        flush=True,
    )


def run_capture_process(
    cmd: list[str],
    log_path: str,
    timeout: float = 1800,
    term_wait: float = 15.0,
) -> int:
    """Run a capture command in its own session; on timeout, stop the whole process group."""
    with open(log_path, "wb") as lf:
        proc = subprocess.Popen(cmd, stdout=lf, stderr=subprocess.STDOUT, start_new_session=True)
        try:
            return proc.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            # ue_env.sh --isolate stays as the parent process, so signal the entire group so both
            # Unreal and ue_env.sh exit (and ue_env.sh's trap removes the private home).
            with contextlib.suppress(ProcessLookupError):
                os.killpg(proc.pid, signal.SIGTERM)
            try:
                proc.wait(timeout=term_wait)
            except subprocess.TimeoutExpired:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(proc.pid, signal.SIGKILL)
                proc.wait()
            raise


def capture_shot(
    shot: Shot,
    width: int,
    height: int,
    fps: int,
    clips_dir: str,
    skip_existing: bool = False,
    encode_clean: bool = False,
    min_free_gb: float = 0.0,
    ffmpeg_bin: str | None = None,
    profile: str | None = None,
    timeout: float = 1800,
    term_wait: float = 15.0,
) -> None:
    shot_dir = os.path.join(clips_dir, shot.name)
    raw_mp4 = _shot_raw_mp4(clips_dir, shot.name)
    frames = max(1, round(shot.seconds * fps))
    if skip_existing and (
        _count_pngs(shot_dir) >= frames
        or (encode_clean and os.path.exists(raw_mp4) and os.path.getsize(raw_mp4) > 0)
    ):
        print(f"[skip] {shot.name}: already captured", flush=True)
        return
    _check_disk(clips_dir, min_free_gb, f"before {shot.name}")
    if os.path.islink(shot_dir):
        os.unlink(shot_dir)
    elif os.path.exists(shot_dir):
        shutil.rmtree(shot_dir)
    os.makedirs(shot_dir, exist_ok=True)
    os.chmod(shot_dir, 0o777)

    cmd = build_capture_cmd(shot, width, height, fps, shot_dir, profile=profile)
    log_path = os.path.join(clips_dir, f"{shot.name}.log")
    print(f"[capture] {shot.name}: {frames} frames @ {width}x{height} {fps}fps ...", flush=True)
    rc = run_capture_process(cmd, log_path, timeout=timeout, term_wait=term_wait)
    pngs = _count_pngs(shot_dir)
    print(f"[capture] {shot.name}: exit={rc}, {pngs}/{frames} PNGs", flush=True)
    if pngs < frames:
        raise RuntimeError(f"{shot.name} produced only {pngs}/{frames} frames (see {log_path})")
    if encode_clean:
        encode_raw_and_clean(shot, width, height, fps, clips_dir, ffmpeg_bin=ffmpeg_bin)
        _check_disk(clips_dir, min_free_gb, f"after {shot.name}")


def _resolve_steam_music(override: str | None = None) -> tuple[str | None, float]:
    """Return (music_path, default_offset_sec) for the Steam trailer."""
    if override is not None:
        return override, STEAM_MUSIC_OFFSET
    if os.path.exists(STEAM_MUSIC):
        return STEAM_MUSIC, STEAM_MUSIC_OFFSET
    # Check standard local Suno folders without silently substituting a different-BPM track.
    for cand in (
        os.path.expanduser("~/Music/veloverse-suno/Open-Quest.wav"),
        os.path.expanduser("~/.cache/veloverse-suno/Open-Quest.wav"),
        os.path.expanduser("~/Downloads/Open-Quest.wav"),
    ):
        if os.path.exists(cand):
            return cand, STEAM_MUSIC_OFFSET
    return STEAM_MUSIC, STEAM_MUSIC_OFFSET


def load_wav_48k(path: str, normalize: bool = True):
    import numpy as np
    from scipy import signal
    from scipy.io import wavfile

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


def loop_slice(x, n: int):
    import numpy as np

    reps = (n // max(len(x), 1)) + 2
    return np.tile(x, (reps, 1))[:n].copy()


def equal_power_fade(seg, fi_sec: float = 0.0, fo_sec: float = 0.0, sr: int = TARGET_SR):
    """Apply equal-power sin/cos fade-in and fade-out in place and return seg."""
    import numpy as np

    n = len(seg)
    if n == 0:
        return seg
    n_fi = min(max(0, round(fi_sec * sr)), n)
    n_fo = min(max(0, round(fo_sec * sr)), n)
    if n_fi > 0:
        t = np.linspace(0.0, 0.5 * np.pi, n_fi, dtype=np.float32)[:, None]
        seg[:n_fi] *= np.sin(t)
    if n_fo > 0:
        t = np.linspace(0.0, 0.5 * np.pi, n_fo, dtype=np.float32)[:, None]
        seg[-n_fo:] *= np.cos(t)
    return seg


def filter_audio(
    x,
    hp_hz: float | None = None,
    lp_hz: float | None = None,
    notch_hz: float | None = None,
    notch_q: float = 4.0,
    sr: int = TARGET_SR,
):
    """Apply zero-phase 2nd-order Butterworth high/low-pass and optional narrowband notch."""
    import numpy as np
    from scipy import signal

    y = x.astype(np.float32, copy=True)
    if len(y) < 16:
        return y
    nyq = 0.5 * sr
    if hp_hz is not None and 0.0 < hp_hz < nyq * 0.95:
        sos = signal.butter(2, hp_hz, btype="highpass", fs=sr, output="sos")
        y = signal.sosfiltfilt(sos, y, axis=0).astype(np.float32)
    if lp_hz is not None and 0.0 < lp_hz < nyq * 0.95:
        sos = signal.butter(2, lp_hz, btype="lowpass", fs=sr, output="sos")
        y = signal.sosfiltfilt(sos, y, axis=0).astype(np.float32)
    if notch_hz is not None and 0.0 < notch_hz < nyq * 0.95:
        b, a = signal.iirnotch(notch_hz, Q=notch_q, fs=sr)
        y = signal.filtfilt(b, a, y, axis=0).astype(np.float32)
    return y


def slice_loop(x, n: int, offset_sec: float = 0.0, rate: float = 1.0, sr: int = TARGET_SR):
    """Extract n stereo frames starting at offset_sec with optional speed/pitch rate."""
    import numpy as np

    if n <= 0 or len(x) == 0:
        return np.zeros((max(0, n), 2), dtype=np.float32)
    m = len(x)
    start = (offset_sec * sr) % m
    if abs(rate - 1.0) < 1e-4:
        i0 = round(start) % m
        rolled = np.roll(x, -i0, axis=0)
        return loop_slice(rolled, n)
    pos = (start + np.arange(n, dtype=np.float64) * rate) % m
    i0 = np.floor(pos).astype(np.int64)
    i1 = (i0 + 1) % m
    frac = (pos - i0).astype(np.float32)[:, None]
    return (x[i0] * (1.0 - frac) + x[i1] * frac).astype(np.float32)


def smooth_level_bed(x, sr: int = TARGET_SR, window_sec: float = 1.4, max_excess_db: float = 2.5):
    """Gently tame transient wave/gust surges in an ambience bed without hard clipping."""
    import numpy as np
    from scipy import signal

    if len(x) < 32:
        return x.astype(np.float32, copy=True)
    mono_sq = np.mean(x * x, axis=1).astype(np.float64)
    cutoff = max(0.15, 0.5 / max(window_sec, 0.2))
    sos = signal.butter(2, cutoff, btype="lowpass", fs=sr, output="sos")
    env_rms = np.sqrt(np.maximum(signal.sosfiltfilt(sos, mono_sq), 1e-12))
    med = float(np.median(env_rms))
    if med <= 1e-6:
        return x.astype(np.float32, copy=True)
    ceil = med * (10.0 ** (max_excess_db / 20.0))
    gain = np.where(env_rms > ceil, ceil / env_rms, 1.0).astype(np.float32)
    y = x * gain[:, None]
    rms = float(np.sqrt(np.mean(y * y) + 1e-12))
    if rms > 1e-6:
        y *= 0.16 / rms
    return y.astype(np.float32)


def _k_weight_48k(x):
    """Apply ITU-R BS.1770-4 K-weighting filters (48 kHz coefficients)."""
    import numpy as np
    from scipy import signal

    b1 = np.array([1.53512485958697, -2.69169618940638, 1.19839281085285], dtype=np.float64)
    a1 = np.array([1.0, -1.69065929318241, 0.73248077421585], dtype=np.float64)
    b2 = np.array([1.0, -2.0, 1.0], dtype=np.float64)
    a2 = np.array([1.0, -1.99004745483398, 0.99007225036621], dtype=np.float64)
    y = signal.lfilter(b1, a1, x.astype(np.float64), axis=0)
    return signal.lfilter(b2, a2, y, axis=0)


def measure_lufs_and_true_peak(x, sr: int = TARGET_SR) -> tuple[float, float]:
    """Return (integrated_lufs, true_peak_dbfs) per ITU-R BS.1770-4 (4x oversampled peak)."""
    import numpy as np
    from scipy import signal

    if len(x) == 0:
        return -70.0, -120.0
    if sr != TARGET_SR:
        g = int(np.gcd(sr, TARGET_SR))
        x = signal.resample_poly(x, TARGET_SR // g, sr // g, axis=0).astype(np.float32)
    kw = _k_weight_48k(x)
    win = round(0.4 * TARGET_SR)
    hop = round(0.1 * TARGET_SR)
    if len(kw) < win:
        ms = float(np.mean(kw[:, 0] ** 2) + np.mean(kw[:, 1] ** 2))
        lufs = -0.691 + 10.0 * np.log10(ms + 1e-18)
    else:
        n_blocks = (len(kw) - win) // hop + 1
        energies = np.empty(n_blocks, dtype=np.float64)
        for idx in range(n_blocks):
            blk = kw[idx * hop : idx * hop + win]
            energies[idx] = np.mean(blk[:, 0] ** 2) + np.mean(blk[:, 1] ** 2)
        block_lufs = -0.691 + 10.0 * np.log10(energies + 1e-18)
        abs_mask = block_lufs > -70.0
        if not np.any(abs_mask):
            lufs = -70.0
        else:
            ungated = -0.691 + 10.0 * np.log10(float(np.mean(energies[abs_mask])) + 1e-18)
            rel_mask = abs_mask & (block_lufs > ungated - 10.0)
            use = rel_mask if np.any(rel_mask) else abs_mask
            lufs = -0.691 + 10.0 * np.log10(float(np.mean(energies[use])) + 1e-18)
    over = signal.resample_poly(x.astype(np.float32), 4, 1, axis=0)
    tp = float(np.max(np.abs(over)))
    tp_dbfs = 20.0 * np.log10(tp + 1e-12)
    return float(lufs), float(tp_dbfs)


def apply_true_peak_ceiling(x, ceiling_dbfs: float = -1.8, sr: int = TARGET_SR):
    """Keep 4x-oversampled true peak below ceiling_dbfs with transparent soft-knee limiting."""
    import numpy as np

    y = x.astype(np.float32, copy=True)
    _, tp_db = measure_lufs_and_true_peak(y, sr=sr)
    if tp_db <= ceiling_dbfs:
        return y
    ceiling = float(10.0 ** (ceiling_dbfs / 20.0))
    knee = ceiling * 0.85
    mag = np.abs(y)
    over = mag > knee
    if np.any(over):
        span = ceiling - knee
        y[over] = np.sign(y[over]) * (knee + span * np.tanh((mag[over] - knee) / span))
    _, tp_after = measure_lufs_and_true_peak(y, sr=sr)
    if tp_after > ceiling_dbfs:
        y *= float(10.0 ** ((ceiling_dbfs - tp_after) / 20.0))
    return y


def compute_music_duck_gain(music, sr: int = TARGET_SR, max_duck_db: float = 4.5):
    """Smooth gain curve [10^(-max_duck_db/20)..1.0] that ducks SFX under active music."""
    import numpy as np
    from scipy import signal

    if len(music) < 32:
        return np.ones((len(music), 1), dtype=np.float32)
    kw = _k_weight_48k(music) if sr == TARGET_SR else music.astype(np.float64)
    power = np.mean(kw * kw, axis=1)
    sos = signal.butter(2, 1.8, btype="lowpass", fs=sr, output="sos")
    env_rms = np.sqrt(np.maximum(signal.sosfiltfilt(sos, power), 1e-12))
    env_db = 20.0 * np.log10(env_rms + 1e-12)
    # Map quiet music (~-28 dB) -> 0 dB duck, full groove (~-15 dB) -> -max_duck_db.
    lo_db = float(np.percentile(env_db, 15))
    hi_db = float(np.percentile(env_db, 90))
    if hi_db - lo_db < 1.5:
        lo_db, hi_db = hi_db - 6.0, hi_db
    activity = np.clip((env_db - lo_db) / (hi_db - lo_db), 0.0, 1.0)
    duck_db = -max_duck_db * activity
    return (10.0 ** (duck_db / 20.0)).astype(np.float32)[:, None]


# Shot-level bike/surface metadata for the v1.1 Steam trailer soundtrack.
# Speeds and pedalling state come from the HUD in steam-release/trailer/veloverse_steam_1080p.mp4
# (every riding shot pedals at ~80-82 rpm; there is no coasting, so bike_coast_loop is never used).
STEAM_BIKE_PROFILES: dict[str, dict] = {
    "s01_harbor_open": {
        "surface": "concrete",
        "speed_kmh": 23.0,
        "pedaling": True,
        "camera_gain": 0.90,
        "offset_sec": 0.3,
    },
    "s02_vael_bridge_pack": {
        "surface": "bridge",
        "speed_kmh": 22.0,
        "pedaling": True,
        "camera_gain": 0.48,
        "offset_sec": 2.4,
    },
    "s03_coast_turnout_hud": {
        "surface": "asphalt",
        "speed_kmh": 28.0,
        "pedaling": True,
        "camera_gain": 0.95,
        "offset_sec": 4.2,
    },
    "s04_greenwood_descent": {
        "surface": "asphalt",
        "speed_kmh": 43.0,
        "pedaling": True,
        "camera_gain": 1.05,
        "offset_sec": 1.1,
    },
    "s05_greenwood_cockpit": {
        "surface": "asphalt",
        "speed_kmh": 17.0,
        "pedaling": True,
        "camera_gain": 1.15,
        "offset_sec": 3.5,
    },
    "s06_vael_valley_wide": {
        "surface": "gravel",
        "speed_kmh": 36.0,
        "pedaling": True,
        "camera_gain": 0.42,
        "offset_sec": 0.5,
    },
    "s07_vael_tower_hud": {
        "surface": "gravel",
        "speed_kmh": 39.0,
        "pedaling": True,
        "camera_gain": 0.95,
        "offset_sec": 3.1,
    },
    "s08_frostholm_snow": {
        "surface": "snow",
        "speed_kmh": 34.0,
        "pedaling": True,
        "camera_gain": 0.78,
        "offset_sec": 5.0,
    },
    "s09_moor_hud": {
        "surface": "gravel",
        "speed_kmh": 36.0,
        "pedaling": True,
        "camera_gain": 0.92,
        "offset_sec": 1.7,
    },
    "s10_coast_rain_spray": {
        "surface": "wet_asphalt",
        "speed_kmh": 25.0,
        "pedaling": True,
        "camera_gain": 0.95,
        "offset_sec": 2.9,
    },
    "s11_harbor_workout": {
        "surface": "asphalt",
        "speed_kmh": 26.0,
        "pedaling": True,
        "camera_gain": 1.10,
        "offset_sec": 4.8,
    },
    "s12_harbor_peloton_eve": {
        "surface": "concrete",
        "speed_kmh": 25.0,
        "pedaling": True,
        "camera_gain": 0.90,
        "offset_sec": 1.8,
    },
    "s13_finale_lighthouse": {
        "surface": "none",
        "speed_kmh": 0.0,
        "pedaling": False,
        "camera_gain": 0.0,
        "offset_sec": 0.0,
    },
}

# Every Content/Audio WAV used by the Steam trailer soundtrack (verified against CREDITS.txt).
STEAM_SOUND_ASSETS: tuple[str, ...] = (
    "bed_harbour_lake.wav",
    "bed_bridge.wav",
    "bed_coast_surf.wav",
    "bed_forest.wav",
    "bed_moor.wav",
    "bed_rain.wav",
    "tire_asphalt.wav",
    "tire_gravel.wav",
    "bike_pedal_loop.wav",
)

STEAM_TARGET_LUFS = -16.0
STEAM_TRUE_PEAK_CEILING_DBFS = -1.8
STEAM_XFADE_SEC = 0.80  # equal-power overlap across biome cuts (0.5-1.0 s)


def _is_steam_shots(shots: list[Shot]) -> bool:
    return bool(shots) and all(s.name.startswith("s") and "_" in s.name for s in shots)


def _build_steam_soundtrack(
    shots: list[Shot],
    out_wav: str,
    music_path: str | None = None,
    music_offset: float = STEAM_MUSIC_OFFSET,
    sfx_out_wav: str | None = None,
) -> dict[str, float]:
    """Mix the v1.1 Steam trailer soundtrack with equal-power crossfades, surface-matched
    quiet tyres/drivetrain (no freewheel clicking while pedalling), music-led ducking,
    and BS.1770-4 loudness mastering (~-16 LUFS, true peak < -1.5 dBFS).
    """
    import numpy as np

    total_sec = sum(s.seconds for s in shots)
    n_total = round(total_sec * TARGET_SR)
    amb_bus = np.zeros((n_total, 2), dtype=np.float32)
    bike_bus = np.zeros((n_total, 2), dtype=np.float32)

    spans: dict[str, tuple[float, float]] = {}
    t = 0.0
    for s in shots:
        spans[s.name] = (t, t + s.seconds)
        t += s.seconds

    wav_cache: dict[tuple[str, float | None, float | None, float | None, bool], np.ndarray] = {}

    def get_bed(
        name: str,
        hp_hz: float | None = 85.0,
        lp_hz: float | None = 6500.0,
        notch_hz: float | None = None,
        level_smooth: bool = False,
    ):
        key = (name, hp_hz, lp_hz, notch_hz, level_smooth)
        if key in wav_cache:
            return wav_cache[key]
        path = _resolve_audio_path(name)
        if not path:
            return None
        x = load_wav_48k(path, normalize=False)
        x -= np.mean(x, axis=0, keepdims=True)
        if hp_hz is not None or lp_hz is not None or notch_hz is not None:
            x = filter_audio(x, hp_hz=hp_hz, lp_hz=lp_hz, notch_hz=notch_hz)
        if level_smooth:
            x = smooth_level_bed(x)
        else:
            rms = float(np.sqrt(np.mean(x * x) + 1e-12))
            if rms > 1e-6:
                x *= 0.16 / rms
        wav_cache[key] = x
        return x

    def add_stem(
        bus,
        name: str,
        t0: float,
        t1: float,
        gain: float,
        fi: float = STEAM_XFADE_SEC,
        fo: float = STEAM_XFADE_SEC,
        offset_sec: float = 0.0,
        rate: float = 1.0,
        hp_hz: float | None = 85.0,
        lp_hz: float | None = 6500.0,
        notch_hz: float | None = None,
        level_smooth: bool = False,
    ) -> None:
        if gain <= 0.0:
            return
        src = get_bed(name, hp_hz=hp_hz, lp_hz=lp_hz, notch_hz=notch_hz, level_smooth=level_smooth)
        if src is None:
            return
        # Clip to timeline while preserving exact fade phase if t0 < 0 or t1 > total_sec.
        raw_i0 = round(t0 * TARGET_SR)
        raw_i1 = round(t1 * TARGET_SR)
        if raw_i1 <= 0 or raw_i0 >= n_total or raw_i1 <= raw_i0:
            return
        seg = slice_loop(src, raw_i1 - raw_i0, offset_sec=offset_sec, rate=rate) * float(gain)
        equal_power_fade(seg, fi_sec=fi, fo_sec=fo)
        clip_left = max(0, -raw_i0)
        clip_right = max(0, raw_i1 - n_total)
        dst_i0 = max(0, raw_i0)
        dst_i1 = min(n_total, raw_i1)
        bus[dst_i0:dst_i1] += seg[clip_left : len(seg) - clip_right]

    xf = STEAM_XFADE_SEC
    half_xf = 0.5 * xf

    def shot_range(*names: str) -> tuple[float, float] | None:
        present = [spans[n] for n in names if n in spans]
        if not present:
            return None
        return min(a for a, _ in present), max(b for _, b in present)

    # 1. Continuous ambience beds overlapping cuts by 0.80 s with equal-power fades.
    #    Every bed slice is shorter than its source loop (12-39 s), so no ambience repeats.
    if r := shot_range("s01_harbor_open"):
        # Start past the 1.5-2.5 s splash in bed_harbour_lake.wav for steady calm water;
        # slightly softer during the delicate kalimba intro so water never competes with music.
        add_stem(
            amb_bus,
            "bed_harbour_lake.wav",
            r[0],
            r[1] + half_xf,
            gain=0.40,
            fi=0.15,
            fo=xf,
            offset_sec=2.8,
            hp_hz=100.0,
            lp_hz=5800.0,
            level_smooth=True,
        )

    if r := shot_range("s02_vael_bridge_pack"):
        # Low-pass bed_bridge.wav at 5.8 kHz to remove its un-filtered 10-22 kHz hiss shelf.
        add_stem(
            amb_bus,
            "bed_bridge.wav",
            r[0] - half_xf,
            r[1] + half_xf,
            gain=0.42,
            fi=xf,
            fo=xf,
            offset_sec=2.0,
            hp_hz=100.0,
            lp_hz=5600.0,
            level_smooth=True,
        )

    if r := shot_range("s03_coast_turnout_hud", "s04_greenwood_descent"):
        # Continuous coastal surf across s03 -> s04 (10.8 s < 14 s loop).
        # High-pass at 110 Hz and keep restrained so ocean sits cleanly behind the music.
        add_stem(
            amb_bus,
            "bed_coast_surf.wav",
            r[0] - half_xf,
            r[1] + half_xf,
            gain=0.38,
            fi=xf,
            fo=xf,
            offset_sec=0.5,
            hp_hz=110.0,
            lp_hz=5600.0,
            level_smooth=True,
        )

    if r := shot_range("s05_greenwood_cockpit"):
        # Clean 0.90 s equal-power crossfade from coastal surf into forest breeze at 20.0 s
        # (no double-stacking of two full-level beds before the cut).
        add_stem(
            amb_bus,
            "bed_forest.wav",
            r[0] - half_xf,
            r[1] + half_xf,
            gain=0.46,
            fi=xf,
            fo=xf,
            offset_sec=0.6,
            hp_hz=90.0,
            lp_hz=6200.0,
            level_smooth=True,
        )

    # Alpine / winter / moor air: phase-coherent bed_moor across s06 -> s07 -> s08 -> s09.
    if r := shot_range("s06_vael_valley_wide", "s07_vael_tower_hud"):
        add_stem(
            amb_bus,
            "bed_moor.wav",
            r[0] - half_xf,
            r[1] + half_xf,
            gain=0.44,
            fi=xf,
            fo=1.0,
            offset_sec=0.4,
            hp_hz=90.0,
            lp_hz=6200.0,
        )

    if r := shot_range("s08_frostholm_snow"):
        # Snow softens high frequencies: same continuous moor air phase, low-passed and gently
        # hushed instead of cutting ambience to silence.
        base_t0 = spans.get("s06_vael_valley_wide", r)[0] - half_xf
        phase_off = 0.4 + ((r[0] - 0.5) - base_t0)
        add_stem(
            amb_bus,
            "bed_moor.wav",
            r[0] - 0.5,
            r[1] + 0.5,
            gain=0.41,
            fi=1.0,
            fo=1.0,
            offset_sec=phase_off,
            hp_hz=85.0,
            lp_hz=2600.0,
        )

    if r := shot_range("s09_moor_hud"):
        base_t0 = spans.get("s06_vael_valley_wide", r)[0] - half_xf
        phase_off = 0.4 + ((r[0] - 0.5) - base_t0)
        add_stem(
            amb_bus,
            "bed_moor.wav",
            r[0] - 0.5,
            r[1] + half_xf,
            gain=0.43,
            fi=1.0,
            fo=xf,
            offset_sec=phase_off,
            hp_hz=90.0,
            lp_hz=6200.0,
        )
        # Distant ocean surf is visible over the moor cliffs.
        add_stem(
            amb_bus,
            "bed_coast_surf.wav",
            r[0] - half_xf,
            r[1] + half_xf,
            gain=0.16,
            fi=xf,
            fo=xf,
            offset_sec=6.2,
            hp_hz=100.0,
            lp_hz=4000.0,
            level_smooth=True,
        )

    # Rain covers only shots actually filmed in rain (s10 in Step 2; legacy
    # s11_harbor_workout_evening if passed via --sound-only). Clear s11_harbor_workout
    # joins the continuous dry Harbor water bed.
    rain_names = ["s10_coast_rain_spray"]
    if "s11_harbor_workout_evening" in spans:
        rain_names.append("s11_harbor_workout_evening")
    if r := shot_range(*rain_names):
        # bed_rain.wav is 81% sub-300 Hz rumble, so high-pass at 550 Hz to bring out real
        # 1-6 kHz raindrop patter and notch out only the 6.95 kHz helmet-baffle resonance.
        add_stem(
            amb_bus,
            "bed_rain.wav",
            r[0] - 0.5,
            r[1] + 0.55,
            gain=0.60,
            fi=1.0,
            fo=1.1,
            offset_sec=0.5,
            hp_hz=550.0,
            lp_hz=8500.0,
            notch_hz=6950.0,
            level_smooth=True,
        )
        if s10 := spans.get("s10_coast_rain_spray"):
            add_stem(
                amb_bus,
                "bed_coast_surf.wav",
                s10[0] - half_xf,
                s10[1] + half_xf,
                gain=0.15,
                fi=xf,
                fo=xf,
                offset_sec=9.8,
                hp_hz=100.0,
                lp_hz=3800.0,
                level_smooth=True,
            )

    harbor_end_names = [
        n
        for n in ("s11_harbor_workout", "s12_harbor_peloton_eve", "s13_finale_lighthouse")
        if n in spans
    ]
    if r := shot_range(*harbor_end_names):
        # Continuous calm harbour water across dry Harbor finale shots (13.98 s < 14.0 s loop).
        # Offset 2.6 s skips the 1.5 s opening splash; level_smooth tames the 8.0 s swell.
        add_stem(
            amb_bus,
            "bed_harbour_lake.wav",
            r[0] - 0.38,
            r[1],
            gain=0.50,
            fi=0.90,
            fo=3.0,
            offset_sec=2.6,
            hp_hz=90.0,
            lp_hz=5800.0,
            level_smooth=True,
        )

    if r := shot_range("s13_finale_lighthouse"):
        # Gentle open-bay swell rising slowly under the finale drone shot.
        add_stem(
            amb_bus,
            "bed_coast_surf.wav",
            r[0] - 0.3,
            r[1],
            gain=0.14,
            fi=1.6,
            fo=3.0,
            offset_sec=3.4,
            hp_hz=85.0,
            lp_hz=4800.0,
            level_smooth=True,
        )

    # 2. Surface- and speed-matched tyres + quiet pedalling drivetrain (zero freewheel clicking).
    bike_xf = 0.50
    bike_half = 0.5 * bike_xf
    for s in shots:
        prof = STEAM_BIKE_PROFILES.get(s.name)
        if not prof or prof["surface"] == "none" or prof["camera_gain"] <= 0.0:
            continue
        t0, t1 = spans[s.name]
        v_mps = prof["speed_kmh"] / 3.6
        # Match RideAudio.cpp speed-to-pitch scaling: Rate = clamp(0.68 + v * 0.055, 0.72, 1.38).
        rate = max(0.72, min(1.38, 0.68 + v_mps * 0.055))
        speed_gain = max(0.45, min(1.25, (v_mps / 9.0) ** 0.75))
        cam = prof["camera_gain"]
        off = prof["offset_sec"]
        surf = prof["surface"]
        seg_t0 = t0 if t0 <= 0.0 else (t0 - bike_half)
        seg_t1 = t1 + bike_half
        fi = 0.15 if t0 <= 0.0 else bike_xf
        fo = bike_xf

        if surf == "concrete":
            add_stem(
                bike_bus,
                "tire_asphalt.wav",
                seg_t0,
                seg_t1,
                gain=0.22 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=off,
                rate=rate,
                hp_hz=100.0,
                lp_hz=1850.0,
            )
        elif surf == "bridge":
            add_stem(
                bike_bus,
                "tire_asphalt.wav",
                seg_t0,
                seg_t1,
                gain=0.20 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=off,
                rate=rate,
                hp_hz=110.0,
                lp_hz=1600.0,
            )
        elif surf == "asphalt":
            lp_hz = 1550.0 + 1450.0 * max(0.0, min(1.0, (prof["speed_kmh"] - 16.0) / 28.0))
            add_stem(
                bike_bus,
                "tire_asphalt.wav",
                seg_t0,
                seg_t1,
                gain=0.26 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=off,
                rate=rate,
                hp_hz=95.0,
                lp_hz=lp_hz,
            )
        elif surf == "gravel":
            # Gravel crunch + warm low-end tyre roll body; softer and darker on wide s06.
            lp_gravel = 2400.0 if cam < 0.7 else 4200.0
            add_stem(
                bike_bus,
                "tire_gravel.wav",
                seg_t0,
                seg_t1,
                gain=0.24 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=off,
                rate=rate * 0.95,
                hp_hz=160.0,
                lp_hz=lp_gravel,
            )
            add_stem(
                bike_bus,
                "tire_asphalt.wav",
                seg_t0,
                seg_t1,
                gain=0.11 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=(off + 2.1) % 7.0,
                rate=rate,
                hp_hz=90.0,
                lp_hz=900.0,
            )
        elif surf == "snow":
            # Snow-flanked winter road: high frequencies damped, subtle cold grit texture.
            add_stem(
                bike_bus,
                "tire_asphalt.wav",
                seg_t0,
                seg_t1,
                gain=0.18 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=off,
                rate=rate * 0.92,
                hp_hz=95.0,
                lp_hz=1250.0,
            )
            add_stem(
                bike_bus,
                "tire_gravel.wav",
                seg_t0,
                seg_t1,
                gain=0.07 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=(off + 1.3) % 7.0,
                rate=rate * 0.88,
                hp_hz=200.0,
                lp_hz=1800.0,
            )
        elif surf == "wet_asphalt":
            add_stem(
                bike_bus,
                "tire_asphalt.wav",
                seg_t0,
                seg_t1,
                gain=0.24 * speed_gain * cam,
                fi=fi,
                fo=fo,
                offset_sec=off,
                rate=rate,
                hp_hz=110.0,
                lp_hz=2800.0,
            )

        if prof["pedaling"]:
            # Ultra-subtle, band-limited drivetrain warmth (LP 4.2 kHz prevents any chain hiss).
            pedal_gain = 0.032 * cam * (1.15 if cam > 1.0 else 0.85)
            add_stem(
                bike_bus,
                "bike_pedal_loop.wav",
                seg_t0,
                seg_t1,
                gain=pedal_gain,
                fi=fi,
                fo=fo,
                offset_sec=(off * 1.17) % 6.4,
                rate=1.0,
                hp_hz=500.0,
                lp_hz=4200.0,
            )

    sfx_bus = amb_bus + bike_bus

    # Master SFX balance and music-led ducking.
    if music_path and os.path.exists(music_path):
        mus = load_wav_48k(music_path, normalize=False)
        off = max(0, round(music_offset * TARGET_SR))
        if off + n_total <= len(mus):
            m_seg = mus[off : off + n_total].copy()
        else:
            m_seg = loop_slice(mus[off:], n_total)
        # Preserve the opening kalimba attack at 0.115 s (tiny de-click), warm 3.2 s ending fade.
        equal_power_fade(m_seg, fi_sec=0.015, fo_sec=3.2)
        duck = compute_music_duck_gain(m_seg, sr=TARGET_SR, max_duck_db=4.5)
        # Keep SFX gently supportive (~17-23 dB below music) and ducked under music phrases so
        # ocean/wind/tyres add place without ever competing with the music.
        sfx_scale = 0.17
        sfx_ducked = sfx_bus * sfx_scale * duck
        equal_power_fade(sfx_ducked, fi_sec=0.05, fo_sec=3.0)
        mix = m_seg + sfx_ducked
    else:
        equal_power_fade(sfx_bus, fi_sec=0.05, fo_sec=3.0)
        mix = sfx_bus.copy()
        sfx_ducked = sfx_bus

    # Master to target integrated loudness (~-16 LUFS) with true peak safely below -1.5 dBFS.
    if music_path and os.path.exists(music_path):
        lufs_before, _ = measure_lufs_and_true_peak(mix, sr=TARGET_SR)
        if lufs_before > -60.0:
            gain_lin = float(10.0 ** ((STEAM_TARGET_LUFS - lufs_before) / 20.0))
            mix *= gain_lin
            sfx_ducked = sfx_ducked * gain_lin
    mix = apply_true_peak_ceiling(mix, ceiling_dbfs=STEAM_TRUE_PEAK_CEILING_DBFS, sr=TARGET_SR)

    lufs_final, tp_final = measure_lufs_and_true_peak(mix, sr=TARGET_SR)

    def _write_wav(path: str, audio) -> None:
        pcm = np.clip(audio * 32767.0, -32768.0, 32767.0).astype(np.int16)
        with wave.open(path, "wb") as wf:
            wf.setnchannels(2)
            wf.setsampwidth(2)
            wf.setframerate(TARGET_SR)
            wf.writeframes(pcm.tobytes())

    _write_wav(out_wav, mix)
    if sfx_out_wav:
        _write_wav(sfx_out_wav, apply_true_peak_ceiling(sfx_ducked, ceiling_dbfs=-1.8))
    print(
        f"[audio] wrote {out_wav} ({total_sec:.2f}s @ 48 kHz stereo, "
        f"{lufs_final:.2f} LUFS, true peak {tp_final:.2f} dBFS)",
        flush=True,
    )
    return {"integrated_lufs": lufs_final, "true_peak_dbfs": tp_final}


def build_soundtrack(
    shots: list[Shot],
    out_wav: str,
    music_path: str | None = None,
    music_offset: float = 6.86,
    sfx_out_wav: str | None = None,
) -> dict[str, float] | None:
    if _is_steam_shots(shots):
        return _build_steam_soundtrack(
            shots,
            out_wav,
            music_path=music_path,
            music_offset=music_offset,
            sfx_out_wav=sfx_out_wav,
        )

    import numpy as np

    total_sec = sum(s.seconds for s in shots)
    n_total = round(total_sec * TARGET_SR)
    mix = np.zeros((n_total, 2), dtype=np.float32)

    def add_bed(
        rel_or_abs: str, t0: float, dur: float, gain: float, fi: float = 0.2, fo: float = 0.25
    ):
        path = _resolve_audio_path(rel_or_abs)
        if not path:
            return
        i0 = max(0, round(t0 * TARGET_SR))
        n = min(round(dur * TARGET_SR), n_total - i0)
        if n <= 0:
            return
        seg = loop_slice(load_wav_48k(path), n) * gain
        equal_power_fade(seg, fi_sec=fi, fo_sec=fo)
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
        equal_power_fade(m_seg, fi_sec=0.8, fo_sec=3.2)
        mix = mix * 0.22 + m_seg * 1.05

    mix = np.tanh(mix * 1.12) * 0.92
    pcm = np.clip(mix * 32767.0, -32768.0, 32767.0).astype(np.int16)
    with wave.open(out_wav, "wb") as wf:
        wf.setnchannels(2)
        wf.setsampwidth(2)
        wf.setframerate(TARGET_SR)
        wf.writeframes(pcm.tobytes())
    print(f"[audio] wrote {out_wav} ({total_sec:.2f}s @ 48 kHz stereo)", flush=True)
    return None


def remux_sound(
    shots: list[Shot],
    in_mp4: str,
    out_mp4: str,
    music: str | None,
    music_offset: float,
    wav_path: str | None = None,
    sfx_wav_path: str | None = None,
    ffmpeg_bin: str | None = None,
) -> dict[str, float] | None:
    """Rebuild only the soundtrack and mux it over an existing MP4 with video copied verbatim."""
    if not os.path.isfile(in_mp4):
        raise FileNotFoundError(f"Input MP4 not found: {in_mp4}")
    if os.path.abspath(in_mp4) == os.path.abspath(out_mp4):
        raise ValueError("Refusing to overwrite input MP4 in place; choose a distinct --out-mp4")
    ffmpeg = _resolve_ffmpeg(ffmpeg_bin)
    out_dir = os.path.dirname(os.path.abspath(out_mp4))
    os.makedirs(out_dir, exist_ok=True)
    wav = wav_path or os.path.join(out_dir, "soundtrack.wav")
    stats = build_soundtrack(shots, wav, music, music_offset, sfx_out_wav=sfx_wav_path)
    cmd = [
        ffmpeg,
        "-nostdin",
        "-y",
        "-i",
        in_mp4,
        "-i",
        wav,
        "-map",
        "0:v:0",
        "-map",
        "1:a:0",
        "-c:v",
        "copy",
        "-c:a",
        "aac",
        "-ar",
        str(TARGET_SR),
        "-b:a",
        "256k",
        "-shortest",
        "-movflags",
        "+faststart",
        out_mp4,
    ]
    subprocess.run(cmd, check=True, stdin=subprocess.DEVNULL)
    mb = os.path.getsize(out_mp4) / (1024 * 1024)
    print(f"[done] {out_mp4} (video copied from {in_mp4}, {mb:.1f} MB)", flush=True)
    return stats


def make_story_card(text: str, pos: str, width: int, height: int, out_png: str) -> None:
    from PIL import Image, ImageDraw, ImageFilter, ImageFont

    scale = height / 1080.0
    if pos == "upper":
        px = 62
        pad_x, pad_y, radius, blur = (
            round(64 * scale),
            round(24 * scale),
            round(38 * scale),
            round(36 * scale),
        )
    else:
        px = 76 if len(text) > 28 else 84
        pad_x, pad_y, radius, blur = (
            round(72 * scale),
            round(28 * scale),
            round(44 * scale),
            round(40 * scale),
        )
    font = ImageFont.truetype(_font_path("SourceSerif4-Semibold.ttf"), round(px * scale))
    cx = width // 2
    # y_frac=0.24 clears the top-centre telemetry bar (~9.5%), RoboPacer pill (~16.9%),
    # stacked segment banner (~21%), left/right HUD panels, and riders (>=56%);
    # checked against steam-release/screenshots/02-robopacers-bridge.png (2560x1440).
    y_frac = {"top": 0.04, "upper": 0.24, "center": 0.43, "bottom": 0.78}.get(pos, 0.24)
    y = int(height * y_frac)

    scrim = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    sdraw = ImageDraw.Draw(scrim)
    bbox = sdraw.textbbox((0, 0), text, font=font)
    tw, th = bbox[2] - bbox[0], bbox[3] - bbox[1]
    top_off = bbox[1]
    x0 = cx - tw / 2
    sdraw.rounded_rectangle(
        [x0 - pad_x, y + top_off - pad_y, x0 + tw + pad_x, y + top_off + th + pad_y],
        radius=radius,
        fill=(6, 10, 12, 125),
    )
    scrim = scrim.filter(ImageFilter.GaussianBlur(radius=blur))

    draw = ImageDraw.Draw(scrim)
    off_x = max(1, round(2 * scale))
    off_y = max(2, round(3 * scale))
    draw.text((x0 + off_x, y + off_y), text, font=font, fill=(6, 8, 10, 210))
    draw.text((x0, y), text, font=font, fill=(252, 249, 244, 255))
    scrim.save(out_png)


def make_title_card(
    width: int, height: int, out_png: str, subtitle: str = "Open-world indoor cycling"
) -> None:
    from PIL import Image, ImageDraw, ImageFilter, ImageFont

    scale = height / 1080.0
    img = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)

    # Gentle upper-sky gradient only (top 42% of frame) so the sunlit horizon, water, and
    # lighthouse remain warm and bright instead of sitting behind a full-screen dark veil.
    grad_h = int(height * 0.42)
    for y in range(grad_h):
        u = y / max(1, grad_h)
        alpha = int(105 * ((1.0 - u) ** 1.6))
        if alpha > 0:
            draw.line([(0, y), (width, y)], fill=(8, 10, 14, alpha))

    serif = ImageFont.truetype(_font_path("Fraunces-SemiBold.ttf"), round(128 * scale))
    sub_f = ImageFont.truetype(_font_path("Inter-Medium.ttf"), round(30 * scale))

    cx = width // 2
    title = "Veloverse"
    tw = draw.textlength(title, font=serif)
    sw = draw.textlength(subtitle, font=sub_f)
    ty = int(height * 0.13)
    sy = ty + round(148 * scale)

    shadow = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    sdraw = ImageDraw.Draw(shadow)
    sdraw.text((cx - tw / 2, ty + round(4 * scale)), title, font=serif, fill=(0, 0, 0, 175))
    sdraw.text((cx - sw / 2, sy + round(2 * scale)), subtitle, font=sub_f, fill=(0, 0, 0, 175))
    shadow = shadow.filter(ImageFilter.GaussianBlur(radius=max(2, round(8 * scale))))
    img = Image.alpha_composite(img, shadow)

    draw = ImageDraw.Draw(img)
    draw.text((cx - tw / 2, ty), title, font=serif, fill=(252, 248, 240, 255))
    draw.text((cx - sw / 2, sy), subtitle, font=sub_f, fill=(238, 232, 222, 240))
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
    out_fps: int = 60,
    subtitle: str = "Open-world indoor cycling",
    video_kbps: int | None = None,
    min_kbps: int | None = None,
    max_kbps: int | None = None,
    buf_kbps: int | None = None,
    ffmpeg_bin: str | None = None,
) -> None:
    ffmpeg = _resolve_ffmpeg(ffmpeg_bin)
    wav_path = os.path.join(clips_dir, "soundtrack.wav")
    build_soundtrack(shots, wav_path, music, music_offset)

    title_png = os.path.join(clips_dir, "title_card.png")
    make_title_card(width, height, title_png, subtitle=subtitle)

    seg_mp4s: list[str] = []
    for s in shots:
        shot_dir = os.path.join(clips_dir, s.name)
        raw_mp4 = _shot_raw_mp4(clips_dir, s.name)
        if os.path.exists(raw_mp4) and os.path.getsize(raw_mp4) > 0:
            vid_in = ["-i", raw_mp4]
        else:
            vid_in = ["-framerate", str(cap_fps), "-i", os.path.join(shot_dir, "f_%05d.png")]
        seg_out = os.path.join(clips_dir, f"{s.name}.mp4")
        base_vf = [f"scale={width}:{height}:flags=lanczos", f"fps={out_fps}"]
        if s.mirror:
            base_vf.append("hflip")
        if s.push > 0:
            n_frames = max(1, round(s.seconds * out_fps))
            base_vf.append(
                f"zoompan=z='1+{s.push}*on/{n_frames}':x='iw/2-(iw/zoom/2)':y='ih/2-(ih/zoom/2)'"
                f":d=1:s={width}x{height}:fps={out_fps}"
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
            title_in_st = min(1.2, max(0.6, s.seconds * 0.18))
            title_in_d = min(1.0, max(0.6, s.seconds * 0.18))
            f_complex = (
                f"[0:v]scale={width}:{height}:flags=lanczos,fps={out_fps}{bg_in}[bg];"
                f"[1:v]format=rgba,fade=t=in:st={title_in_st:.2f}:d={title_in_d:.2f}:alpha=1[ov];"
                f"[bg][ov]overlay=0:0:shortest=1,"
                f"fade=t=out:st={fade_st:.2f}:d={s.fade_out:.2f}[v]"
            )
            cmd = [
                ffmpeg,
                "-nostdin",
                "-y",
                *vid_in,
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
                *vid_in,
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
                *vid_in,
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

    if video_kbps:
        rate_args = [
            "-b:v",
            f"{video_kbps}k",
            "-minrate",
            f"{min_kbps or video_kbps}k",
            "-maxrate",
            f"{max_kbps or video_kbps * 3 // 2}k",
            "-bufsize",
            f"{buf_kbps or video_kbps * 2}k",
        ]
    else:
        rate_args = ["-crf", "18"]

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
        "-profile:v",
        "high",
        *rate_args,
        "-pix_fmt",
        "yuv420p",
        "-c:a",
        "aac",
        "-ar",
        str(TARGET_SR),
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


def validate_shots(shots: list[Shot]) -> list[str]:
    """Return human-readable validation issues for a shot list (empty means clean)."""
    issues: list[str] = []
    for s in shots:
        for arg in s.extra_args:
            # -ExecCmds= and -RideExec= take console commands passed as a single argv element.
            if any(ch.isspace() for ch in arg) and not (
                arg.startswith(("-ExecCmds=", "-RideExec="))
                and not any(ch in "\t\r\n" for ch in arg)
            ):
                issues.append(f"{s.name}: arg contains whitespace: {arg!r}")
        if any(a.startswith("-RideWorkoutSkip=") for a in s.extra_args) and not any(
            a.startswith("-RideWorkout=") for a in s.extra_args
        ):
            issues.append(f"{s.name}: -RideWorkoutSkip requires -RideWorkout")
        if any(a.startswith("-RideDroneDelay=") for a in s.extra_args) and not any(
            a.startswith("-RideDrone=") for a in s.extra_args
        ):
            issues.append(f"{s.name}: -RideDroneDelay requires -RideDrone")
        if s.seconds <= 0:
            issues.append(f"{s.name}: non-positive duration {s.seconds}")
    return issues


def dry_run(
    shots: list[Shot],
    selected: list[Shot],
    clips_dir: str,
    width: int,
    height: int,
    cap_fps: int,
    out_fps: int,
    out_mp4: str,
    music: str | None,
    music_offset: float,
    assemble_only: bool,
    skip_existing: bool,
    video_kbps: int | None,
) -> int:
    issues = validate_shots(shots)
    total = sum(s.seconds for s in shots)
    hud_sec = sum(s.seconds for s in shots if s.hud)
    hud_pct = (100.0 * hud_sec / total) if total > 0 else 0.0
    print(f"[dry-run] Output: {out_mp4}")
    print(f"[dry-run] Spec: {width}x{height}, capture {cap_fps}fps -> output {out_fps}fps")
    if video_kbps:
        print(f"[dry-run] Target video bitrate: {video_kbps} kbps (+ 256 kbps AAC 48 kHz)")
    print(
        f"[dry-run] Shots: {len(shots)} total, {total:.2f}s, HUD on {hud_sec:.2f}s ({hud_pct:.1f}%)"
    )
    print(
        f"[dry-run] Music: {music or '(none)'} "
        f"(exists={bool(music and os.path.exists(music))}, offset={music_offset:.3f}s)"
    )
    print(
        f"[dry-run] Fonts: SourceSerif4={_font_path('SourceSerif4-Semibold.ttf')}, "
        f"Fraunces={_font_path('Fraunces-SemiBold.ttf')}, "
        f"Inter={_font_path('Inter-Medium.ttf')}"
    )
    if not assemble_only:
        sel_frames = sum(max(1, round(s.seconds * cap_fps)) for s in selected)
        print(f"[dry-run] Selected capture shots: {len(selected)} ({sel_frames} frames)")
        for s in selected:
            frames = max(1, round(s.seconds * cap_fps))
            shot_dir = os.path.join(clips_dir, s.name)
            present = _count_pngs(shot_dir)
            state = "skip" if (skip_existing and present >= frames) else "capture"
            hud = "HUD:ON" if s.hud else "HUD:OFF"
            print(
                f"  [batch {s.batch}] {s.name:24s} {s.seconds:4.2f}s ({frames:3d}f) "
                f"{hud:7s} {s.island:10s} [{state} {present}/{frames}]"
            )
            cmd = build_capture_cmd(s, width, height, cap_fps, shot_dir)
            print("    cmd:", " ".join(cmd))
    else:
        print("[dry-run] Assemble-only mode: would encode segments and mux soundtrack:")
        for s in shots:
            frames = max(1, round(s.seconds * cap_fps))
            shot_dir = os.path.join(clips_dir, s.name)
            present = _count_pngs(shot_dir)
            hud = "HUD:ON" if s.hud else "HUD:OFF"
            print(
                f"  {s.name:24s} {s.seconds:4.2f}s ({frames:3d}f) {hud:7s} "
                f"[pngs={present}/{frames}]"
            )
    if issues:
        for msg in issues:
            print(f"[dry-run][ERROR] {msg}", file=sys.stderr)
        return 1
    print("[dry-run] OK (0 validation issues)")
    return 0


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument(
        "--steam",
        action="store_true",
        help="Use the v1.1 Steam gameplay trailer shot list (steam-release/trailer/SHOTS.md)",
    )
    ap.add_argument(
        "--starts",
        default="",
        help=(
            "Override -RideStart= tour metres per shot, e.g. "
            "s01_harbor_open=72680,s03_coast_turnout_hud=13120"
        ),
    )
    ap.add_argument(
        "--master",
        action="store_true",
        help="Render 4K 60fps master (default: 1080p 30->60fps teaser v3)",
    )
    ap.add_argument(
        "--4k",
        dest="uhd",
        action="store_true",
        help="With --steam: refilm the approved cut at 3840x2160 for YouTube",
    )
    ap.add_argument(
        "--assemble-only",
        action="store_true",
        help="Skip UE capture and re-assemble existing PNGs",
    )
    ap.add_argument(
        "--sound-only",
        default="",
        metavar="IN_MP4",
        help="Rebuild only the soundtrack and mux over an existing MP4 (video stream copied)",
    )
    ap.add_argument(
        "--out-mp4",
        default="",
        help="Explicit output MP4 path (useful with --sound-only or --assemble-only)",
    )
    ap.add_argument(
        "--sfx-wav",
        default="",
        help="Optional path to also write the SFX/ambience-only WAV stem for inspection",
    )
    ap.add_argument("--shots", default="", help="Comma-separated subset of shot names to capture")
    ap.add_argument(
        "--batch",
        type=int,
        default=0,
        help="Capture only shots assigned to this ~15 min batch number (e.g. 1..4)",
    )
    ap.add_argument(
        "--skip-existing",
        action="store_true",
        help="Skip capture for shots that already have all required PNG frames or raw MP4",
    )
    ap.add_argument(
        "--encode-and-clean",
        action="store_true",
        help="After each shot captures, save one review still, encode *_raw.mp4, and delete PNGs",
    )
    ap.add_argument(
        "--capture-only",
        action="store_true",
        help="Capture selected shots and exit without running assemble()",
    )
    ap.add_argument(
        "--min-free-gb",
        type=float,
        default=0.0,
        help="Stop before/after a shot if free space drops below this many GB (0 disables)",
    )
    ap.add_argument(
        "--dry-run",
        action="store_true",
        help="Validate shot list and print capture/cut plan without running Unreal or ffmpeg",
    )
    ap.add_argument(
        "--out-dir",
        default="",
        help="Override output root directory (default: OC_TRAILER_OUT or shared scratch)",
    )
    ap.add_argument(
        "--ffmpeg",
        default="",
        help="Explicit path to ffmpeg executable for assembly",
    )
    ap.add_argument(
        "--music",
        default=None,
        help="Optional WAV music track to layer under the sound design",
    )
    ap.add_argument(
        "--music-offset",
        type=float,
        default=None,
        help="Start offset (seconds) into the music track for beat alignment",
    )
    ap.add_argument(
        "--hero",
        action="store_true",
        help="Capture and encode the landing page's seamless loop (1080p30, no audio)",
    )
    ap.add_argument(
        "--profile",
        default="",
        help="Optional profile.json to use in the isolated capture home (default: clean profile)",
    )
    args = ap.parse_args()
    if args.uhd and (not args.steam or args.hero):
        ap.error("--4k needs --steam")
    profile = args.profile or os.environ.get("OC_PROFILE") or None
    if profile is not None:
        profile = os.path.abspath(profile)
        if not os.path.isfile(profile):
            raise SystemExit(f"profile not found: {profile}")
    out_root = args.out_dir or OUT_ROOT
    if not args.dry_run:
        with contextlib.suppress(OSError, ValueError):
            scratch.prune_scratch()

    if args.hero:
        clips_dir = os.path.join(out_root, "hero_1080p30")
        if not args.dry_run:
            os.makedirs(clips_dir, exist_ok=True)
        want = {s.strip() for s in args.shots.split(",") if s.strip()}
        shots = hero_shots()
        selected = [s for s in shots if not want or s.name in want]
        out_mp4 = os.path.join(out_root, "veloverse_hero_loop.mp4")
        if args.dry_run:
            return dry_run(
                shots,
                selected,
                clips_dir,
                1920,
                1080,
                30,
                30,
                out_mp4,
                None,
                0.0,
                args.assemble_only,
                args.skip_existing,
                HERO_KBPS,
            )
        if not args.assemble_only:
            for s in selected:
                capture_shot(
                    s,
                    1920,
                    1080,
                    30,
                    clips_dir,
                    skip_existing=args.skip_existing,
                    profile=profile,
                )
        assemble_hero(shots, clips_dir, 30, out_mp4, ffmpeg_bin=args.ffmpeg or None)
        return 0

    if args.steam:
        shots = apply_start_overrides(STEAM_SHOTS, parse_start_overrides(args.starts))
        width, height, cap_fps, out_fps = 1920, 1080, 30, 30
        tag = "steam_1080p"
        default_music, default_offset = _resolve_steam_music(args.music)
        music = default_music
        music_offset = args.music_offset if args.music_offset is not None else default_offset
        video_kbps, min_kbps, max_kbps, buf_kbps = (
            STEAM_VIDEO_KBPS,
            STEAM_MIN_KBPS,
            STEAM_MAX_KBPS,
            STEAM_BUF_KBPS,
        )
        subtitle = STEAM_SUBTITLE
        if args.uhd:
            width, height, tag = 3840, 2160, "steam_4k"
            video_kbps, min_kbps, max_kbps, buf_kbps = YOUTUBE_4K_KBPS
            shots = [replace(s, extra_args=(*s.extra_args, *YOUTUBE_4K_ARGS)) for s in shots]
    else:
        shots = apply_start_overrides(SHOTS, parse_start_overrides(args.starts))
        width, height, cap_fps = (3840, 2160, 60) if args.master else (1920, 1080, 30)
        out_fps = 60
        tag = "teaser_v3_4k60" if args.master else "teaser_v3_1080p60"
        default_music = DEFAULT_MUSIC if os.path.exists(DEFAULT_MUSIC) else None
        music = args.music if args.music is not None else default_music
        music_offset = args.music_offset if args.music_offset is not None else 6.86
        video_kbps = min_kbps = max_kbps = buf_kbps = None
        subtitle = "Open-world indoor cycling"

    clips_dir = os.path.join(out_root, tag)
    out_name = "youtube_4k" if args.uhd else tag
    out_mp4 = args.out_mp4 or os.path.join(out_root, f"veloverse_{out_name}.mp4")

    if args.sound_only:
        if args.dry_run:
            issues = validate_shots(shots)
            total = sum(s.seconds for s in shots)
            print(f"[dry-run] Sound-only remux: {args.sound_only} -> {out_mp4}")
            print(f"[dry-run] Shots: {len(shots)} total, {total:.2f}s (video stream copied)")
            print(
                f"[dry-run] Music: {music or '(none)'} "
                f"(exists={bool(music and os.path.exists(music))}, offset={music_offset:.3f}s)"
            )
            if issues:
                for msg in issues:
                    print(f"[dry-run][ERROR] {msg}", file=sys.stderr)
                return 1
            print("[dry-run] OK (0 validation issues)")
            return 0
        remux_sound(
            shots,
            args.sound_only,
            out_mp4,
            music,
            music_offset,
            sfx_wav_path=args.sfx_wav or None,
            ffmpeg_bin=args.ffmpeg or None,
        )
        return 0

    want = {s.strip() for s in args.shots.split(",") if s.strip()} if args.shots else None
    selected = [
        s
        for s in shots
        if (not want or s.name in want) and (not args.batch or s.batch == args.batch)
    ]

    if args.dry_run:
        return dry_run(
            shots,
            selected,
            clips_dir,
            width,
            height,
            cap_fps,
            out_fps,
            out_mp4,
            music,
            music_offset,
            args.assemble_only,
            args.skip_existing,
            video_kbps,
        )

    os.makedirs(clips_dir, exist_ok=True)
    if not args.assemble_only:
        for s in selected:
            capture_shot(
                s,
                width,
                height,
                cap_fps,
                clips_dir,
                skip_existing=args.skip_existing,
                encode_clean=args.encode_and_clean,
                min_free_gb=args.min_free_gb,
                ffmpeg_bin=args.ffmpeg or None,
                profile=profile,
            )
        if args.capture_only or (args.batch and not args.shots):
            return 0

    assemble(
        shots,
        clips_dir,
        width,
        height,
        cap_fps,
        out_mp4,
        music,
        music_offset,
        out_fps=out_fps,
        subtitle=subtitle,
        video_kbps=video_kbps,
        min_kbps=min_kbps,
        max_kbps=max_kbps,
        buf_kbps=buf_kbps,
        ffmpeg_bin=args.ffmpeg or None,
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
