"""Capture and assemble the Veloverse 30.34 s cinema teaser v3 (1080p or 4K60 master).

Usage:
  uv run -q --no-project --with numpy --with scipy --with pillow --with imageio-ffmpeg \\
    python -I scripts/build_trailer.py [--master] [--assemble-only] \\
    [--shots 09_mc_coast_eve,14_ui_stats_basic] [--music /path/to/track.wav] [--music-offset 26.16]
"""

from __future__ import annotations

import argparse
import os
import shutil
import subprocess
import sys
import wave
from dataclasses import dataclass

import imageio_ffmpeg
import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont
from scipy import signal
from scipy.io import wavfile

UE_BIN = "/home/ue4/UnrealEngine/Engine/Binaries/Linux/UnrealEditor"
PROJECT = "/workspace/ue/Veloverse/Veloverse.uproject"
MAP = "/Game/World/L_World"
AUDIO_DIR = "/workspace/veloverse/Veloverse/Content/Audio"
FAB_AUDIO = "/workspace/ue/fab/audio"
FONT_DIR = "/workspace/ue/Veloverse/Content/Menu"
OUT_ROOT = "/workspace/ue/out/trailer"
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
CUTS = (0.0, 3.38, 6.90, 7 * BAR, 12.48, 13.48, 14.50, 15.51, 20.54, 25.13, 30.50)


def span(i: int) -> float:
    """The length of shot i, from cut i to cut i + 1."""
    return CUTS[i + 1] - CUTS[i]


SHOTS: list[Shot] = [
    Shot(
        "01_wheels_dark",
        span(0),
        [
            # The Big Sur coast road (Gemini, 6 Dec): clean tarmac and a guardrail. In the wood
            # before the bridge the verge's grass crossed the road edge and the tyres read as sunk
            # into the ground (the user, 6 Dec).
            "-RideStart=12600",
            "-RideWatts=200",
            "-RideView=2",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            # A low warm sun from behind-left keeps the sky gold over the sea stacks and throws
            # the bike's shadow forward along the road (ahead-left, the sky behind the stacks went
            # grey and the rider dark).
            "-RideSunYaw=300",
            "-RideSunPitch=8",
            # Three-quarter from behind on the landward side, at knee height, past the rider to the
            # guardrail, the sea and its stacks (the user, 6 Dec). Lower, the camera stood in the
            # verge's grass and its blades hid the tyres.
            "-RideCine=track,-2.3,2.7,0.95,0.5,40",
        ],
        settle_sec=5.0,
        fade_in=1.4,
        push=0.18,
        # Mirrored so the rider heads left, as on the bridge that follows (the user, 6 Dec: "more
        # continuity with the next scene"). The drivetrain then reads on the left side.
        mirror=True,
        # A light vignette, not the old darkening grade (the user, 5 Dec).
        vignette=0.5,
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
            "-RideWatts=200",
            "-RideView=2",
            # A warm evening (the user, 6 Dec: "I didn't want a morning shot"), the sun low
            # behind-left so it rakes the deck and throws the rider's shadow on the barrier, not
            # into the lens.
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSunYaw=-30",
            "-RideSunPitch=9",
            # Further back and more side-on than Gemini's rear-left quarter (the user, 6 Dec), so
            # the rider rides across the frame with the cables, the bay and Vael's peaks behind.
            "-RideCine=track,-8,-6,2.8,1.3,50",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "03_cockpit_green",
        span(2),
        [
            # Greenwood's meadow edge by day: knee-high grass and flowers under spreading trees, the
            # sea glimpsed left (the user, 6 Dec: "a grassy meadow/forest in the day").
            "-RideStart=23300",
            "-RideWatts=220",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    # The drop: one-bar cockpit cuts between places that look unlike each other (the user, 5 Dec:
    # interesting places matter more than straight roads), with no sway.
    Shot(
        "04_mc_lakefront",
        span(3),
        ["-RideStart=72675", "-RideWatts=230", "-RideView=1", "-RideTimeOfDay=2", "-RideWeather=1"],
        settle_sec=5.0,
    ),
    Shot(
        "05_mc_frostholm",
        span(4),
        ["-RideStart=40265", "-RideWatts=240", "-RideView=1", "-RideTimeOfDay=2", "-RideWeather=1"],
        settle_sec=5.0,
    ),
    Shot(
        "06_mc_harbor_eve",
        span(5),
        ["-RideStart=1030", "-RideWatts=230", "-RideView=1", "-RideTimeOfDay=3", "-RideWeather=1"],
        settle_sec=5.0,
    ),
    Shot(
        "08_mc_rain",
        span(6),
        [
            "-RideStart=10050",
            "-RideWatts=230",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=3",
            # The default rain shell, soft and grey (the user, 5 Dec: the 3D drops are WIP, "too
            # blue and thick vs hazy").
            "-RideRainShell",
        ],
        settle_sec=5.0,
    ),
    # Down a green coast road toward the sea by day, from the plain chase (the user, 5 Dec:
    # "3rd-person not cinematic"; the Big Sur descent's ground was broken).
    Shot(
        "10_coast_descent",
        span(7),
        [
            # Down through Greenwood's shore wood, trees on both sides, out into the bay and a right
            # bend (the user, 6 Dec: "trees on both sides, down a hill, and into a sharp turn on
            # the coast"; Gemini's pick). Haze hides the far shore's floating trees.
            "-RideStart=19500",
            "-RideWatts=200",
            "-RideFogMul=1.6",
            # Trees past 800 m hung over the far shore as ghosts in the haze (the user, 6 Dec:
            # "fix the floating trees"); the shore's own rock stacks stay.
            "-RideTreeCull=800",
            "-RideView=2",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSway",
            "-RideMotion=1",  # the handlebars' motion on Low (the user, 5 Dec)
        ],
        settle_sec=5.0,
    ),
    Shot(
        "13_workout_rain",
        span(8),
        [
            "-RideStart=110",
            "-RideWatts=225",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=3",
            "-RideWorkout=Sweet spot",
            "-RideWorkoutSkip=593",
            "-RideSway",
            "-RideMotion=1",  # the handlebars' motion on Low (the user, 5 Dec)
            "-RideRainShell",  # the default rain, not the WIP 3D drops (the user, 5 Dec)
        ],
        settle_sec=4.5,
        hud=True,
        fade_in=0.3,
        # The card lands once the countdown is on screen and clears before the cut (it covered
        # most of the old 2.5 s shot, which read as half a second).
        story_text="Structured workouts. Built in.",
        story_start=0.6,
        story_dur=3.5,
        story_pos="center",
    ),
    # The outro: over the harbour's rooftops, easing down toward the lighthouse on the bay's south
    # point with the skyscrapers across the water against the sunset (the user, 5 Dec: "the
    # outro should have the skyscrapers in the distance. Maybe around the lighthouse section of
    # the harbor?"). The sun is set behind the skyline.
    Shot(
        "15_finale_lighthouse",
        span(9),
        [
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSunYaw=343",
            "-RideDrone=3640,1975,42,2050,2650,70,3560,2040,32,2050,2650,60",
        ],
        settle_sec=4.5,
        fade_in=0.60,
        fade_out=1.3,
        title_overlay=True,
    ),
]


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
        "sudo",
        "-u",
        "ue4",
        "env",
        "UE-LocalDataCachePath=/workspace/ddc",
        "HOME=/home/ue4",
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
        ) and not s.name.endswith("lakefront"):
            add_bed("tire_asphalt.wav", t, s.seconds, 0.44, fi=0.06, fo=0.06)
        elif s.name == "08_mc_rain":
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
    pad_x, pad_y = round(90 * scale), round(38 * scale)
    x0 = cx - tw / 2
    sdraw.rounded_rectangle(
        [x0 - pad_x, y - pad_y, x0 + tw + pad_x, y + th + pad_y],
        radius=round(48 * scale),
        fill=(6, 8, 7, 190),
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
    args = ap.parse_args()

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
