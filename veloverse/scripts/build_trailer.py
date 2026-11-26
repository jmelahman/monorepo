"""Capture and assemble the Veloverse 36.08s cinema teaser v2 (1080p or 4K60 master).

Usage:
  uv run -q --no-project --with numpy --with scipy --with pillow --with imageio-ffmpeg \\
    python -I scripts/build_trailer.py [--master] [--assemble-only] \\
    [--shots 09_mc_bridge_eve,13_ui_stats_basic] [--music /path/to/track.wav] [--music-offset 26.16]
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
PROJECT = "/workspace/ue/VeloverseUE/VeloverseUE.uproject"
MAP = "/Game/World/L_World"
AUDIO_DIR = "/workspace/veloverse/VeloverseUE/Content/Audio"
FAB_AUDIO = "/workspace/ue/fab/audio"
FONT_DIR = "/workspace/ue/VeloverseUE/Content/Menu"
OUT_ROOT = "/workspace/ue/out/trailer"
DEFAULT_MUSIC = os.path.join(OUT_ROOT, "Nocturnal Tension - usesuno.com.wav")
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


# 36.08 s beat-locked cinema teaser v2 (22 bars total, ZERO face close-ups, ZERO UI zoompan):
#   Bars  0..6  ( 0.00 -  9.84 s): Hook & build (wheel-cam, epic bridge vista, cockpit carve)
#   Bars  6..9  ( 9.84 - 14.76 s): SUB-BASS DROP -> 6 half-bar (0.82 s) biome/weather match-cuts!
#   Bars  9..11 (14.76 - 18.04 s): Wide Moor silhouette + golden-hour Harbour fly-by
#   Bars 11..14 (18.04 - 22.96 s): Evening Rain Workout Cockpit (3..2..1 countdown + HUD)
#   Bars 14..16 (22.96 - 26.24 s): Basic Overview Stats UI (steady, crisp, zero tearing)
#   Bars 16..22 (26.24 - 36.08 s): Golden-hour Harbour pull-back & clean Veloverse title card
SHOTS: list[Shot] = [
    # Act 1 — The Hook (6 bars = 9.84 s)
    Shot(
        "01_wheel_bigsur",
        2 * BAR,
        [
            "-RideStart=20410",
            "-RideWatts=285",
            "-RideView=2",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSway",
            "-RideCine=track,1.55,0.85,0.38,0.48,58",
        ],
        settle_sec=5.0,
        fade_in=0.6,
        story_text="An immersive cycling experience.",
        story_start=0.5,
        story_dur=2.4,
        story_pos="upper",
    ),
    Shot(
        "02_bridge_epic",
        2 * BAR,
        [
            "-RideStart=3050",
            "-RideWatts=290",
            "-RideView=2",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideSway",
            "-RideCine=track,6.5,13.5,5.0,1.0,36",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "03_cockpit_carve",
        2 * BAR,
        [
            "-RideStart=40265",
            "-RideWatts=310",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSway",
        ],
        settle_sec=5.0,
    ),
    # Act 2A — THE DROP: 6 rapid half-bar (0.82 s) OVER-THE-BARS match-cuts on FLAT + STRAIGHT
    # sections (|grade| <= 0.6%, no -RideSway) so the bars & bike computer stay locked in X and Y!
    Shot(
        "04_mc_harbour_eve",
        HALF_BAR,
        [
            "-RideStart=80",
            "-RideWatts=265",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "05_mc_bigsur_mid",
        HALF_BAR,
        [
            "-RideStart=22460",
            "-RideWatts=270",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "06_mc_moor_morn",
        HALF_BAR,
        [
            "-RideStart=56300",
            "-RideWatts=265",
            "-RideView=1",
            "-RideTimeOfDay=1",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "07_mc_sands_mid",
        HALF_BAR,
        [
            "-RideStart=79800",
            "-RideWatts=265",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "08_mc_rain",
        HALF_BAR,
        [
            "-RideStart=24000",
            "-RideWatts=275",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=3",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "09_mc_bridge_eve",
        HALF_BAR,
        [
            "-RideStart=3190",
            "-RideWatts=290",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    # Act 2B — Release of Speed: mid-descent split on Greenwood's windiest paved S-bend (22080 m)
    # 1 bar Over-the-Bars leaning into bend 1, then 1 bar 3rd-Person Chase carving bend 2!
    Shot(
        "10a_greenwood_otb",
        BAR,
        [
            "-RideStart=22080",
            "-RideWatts=265",
            "-RideView=1",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSway",
        ],
        settle_sec=8.0,
    ),
    Shot(
        "10b_greenwood_chase",
        BAR,
        [
            "-RideStart=22080",
            "-RideWatts=265",
            "-RideView=2",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideSway",
        ],
        settle_sec=8.0 + BAR,
    ),
    # Act 3A — Pick a Workout: live cycling Workouts library UI (1.5 bars = 2.46 s, zero zoompan)
    Shot(
        "12_ui_workouts",
        1.5 * BAR,
        [
            "-RideStart=95",
            "-RideWatts=200",
            "-RideView=2",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideClipMenu=workouts",
        ],
        settle_sec=4.5,
        hud=True,
        fade_in=0.20,
        fade_out=0.20,
        story_text="Structured workouts. Built in.",
        story_start=0.15,
        story_dur=2.2,
        story_pos="top",
    ),
    # Act 3B — Ride It: Evening Rain Workout Countdown (3 bars = 4.92 s)
    Shot(
        "13_workout_rain",
        3 * BAR,
        [
            "-RideStart=110",
            "-RideWatts=225",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=3",
            "-RideWorkout=Sweet spot",
            "-RideWorkoutSkip=593",
            "-RideSway",
        ],
        settle_sec=4.5,
        hud=True,
        story_text="Train with structure.",
        story_start=0.5,
        story_dur=2.6,
        story_pos="upper",
    ),
    # Act 3C — Track Progress: Basic Overview Stats UI (1.5 bars = 2.46 s, steady, zero zoompan)
    Shot(
        "14_ui_stats_basic",
        1.5 * BAR,
        [
            "-RideStart=20430",
            "-RideWatts=200",
            "-RideView=2",
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideClipMenu=stats",
        ],
        settle_sec=4.5,
        hud=True,
        fade_in=0.20,
        fade_out=0.25,
    ),
    # Act 4 — Hold 1.8 s on golden sunset over the harbour ocean, then pull back into Veloverse.
    Shot(
        "15_finale_harbour",
        6 * BAR,
        [
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideDrone=-85,1610,24.0,1800,1780,14.0,-210,1560,56.0,1800,1780,12.0",
            "-RideDroneDelay=1.8",
        ],
        settle_sec=4.5,
        fade_in=0.25,
        fade_out=1.6,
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
    music_offset: float = 26.16,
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
        if s.name == "01_wheel_bigsur":
            add_bed("tire_asphalt.wav", t, s.seconds + 0.2, 0.55, fi=0.5, fo=0.25)
            add_bed("bed_coast_surf.wav", t, s.seconds + 0.3, 0.48, fi=0.6, fo=0.3)
        elif s.name == "02_bridge_epic":
            add_bed(wind_rush, t, s.seconds + 0.2, 0.45, fi=0.25, fo=0.25)
            add_bed("bed_coast_surf.wav", t, s.seconds + 0.2, 0.42, fi=0.25, fo=0.25)
        elif s.name == "03_cockpit_carve":
            add_bed(wind_rush, t, s.seconds + 0.2, 0.62, fi=0.2, fo=0.3)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.48, fi=0.15, fo=0.2)
            add_bed(freehub, t + 0.8, 2.0, 0.36, fi=0.2, fo=0.3)
        elif s.name.startswith("04_mc_") or s.name.startswith("05_mc_"):
            add_bed("tire_asphalt.wav", t, s.seconds, 0.44, fi=0.06, fo=0.06)
        elif s.name.startswith("06_mc_") or s.name.startswith("07_mc_"):
            add_bed("tire_gravel.wav", t, s.seconds, 0.44, fi=0.06, fo=0.06)
        elif s.name == "08_mc_rain":
            add_bed("bed_rain.wav", t, s.seconds + 0.1, 0.62, fi=0.06, fo=0.08)
        elif s.name == "09_mc_bridge_eve":
            add_bed(wind_rush, t, s.seconds + 0.1, 0.52, fi=0.06, fo=0.08)
        elif s.name in ("10a_greenwood_otb", "10b_greenwood_chase"):
            add_bed(wind_rush, t, s.seconds + 0.2, 0.72, fi=0.1, fo=0.2)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.50, fi=0.08, fo=0.15)
            if s.name == "10a_greenwood_otb":
                add_bed(freehub, t + 0.4, 2.0, 0.40, fi=0.15, fo=0.3)
        elif s.name == "12_ui_workouts":
            add_bed("bed_harbour_lake.wav", t - 0.1, s.seconds + 0.3, 0.28, fi=0.2, fo=0.3)
        elif s.name == "13_workout_rain":
            add_bed("bed_rain.wav", t - 0.1, s.seconds + 0.4, 0.68, fi=0.2, fo=0.5)
            add_bed("tire_asphalt.wav", t, s.seconds, 0.38, fi=0.15, fo=0.3)
        elif s.name == "14_ui_stats_basic":
            add_bed("bed_harbour_lake.wav", t - 0.1, s.seconds + 0.3, 0.30, fi=0.25, fo=0.35)
        elif s.name == "15_finale_harbour":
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
        mix = mix * 0.55 + m_seg * 0.78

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
    px = 60 if len(text) > 28 else 68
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
        fill=(6, 8, 7, 155),
    )
    scrim = scrim.filter(ImageFilter.GaussianBlur(radius=round(34 * scale)))

    draw = ImageDraw.Draw(scrim)
    off = max(2, round(3 * scale))
    draw.text((x0 + off, y + off), text, font=font, fill=(6, 8, 7, 220))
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
        if s.fade_in > 0:
            base_vf.append(f"fade=t=in:st=0:d={s.fade_in:.2f}")
        if s.fade_out > 0 and not s.title_overlay:
            fade_st = max(0.0, s.seconds - s.fade_out)
            base_vf.append(f"fade=t=out:st={fade_st:.2f}:d={s.fade_out:.2f}")

        if s.title_overlay:
            fade_st = max(0.0, s.seconds - s.fade_out)
            f_complex = (
                f"[0:v]scale={width}:{height}:flags=lanczos,fps=60[bg];"
                f"[1:v]format=rgba,fade=t=in:st=3.6:d=1.4:alpha=1[ov];"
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
            t_out = max(t_in + 0.6, s.story_start + s.story_dur - 0.45)
            f_complex = (
                f"[0:v]{','.join(base_vf)}[bg];"
                f"[1:v]format=rgba,"
                f"fade=t=in:st={t_in:.2f}:d=0.45:alpha=1,"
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
        help="Render 4K 60fps master (default: 1080p 30->60fps teaser v2)",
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
        default=26.16,
        help="Start offset (seconds) into the music track for beat-drop alignment",
    )
    args = ap.parse_args()

    width, height, cap_fps = (3840, 2160, 60) if args.master else (1920, 1080, 30)
    tag = "teaser_v2_4k60" if args.master else "teaser_v2_1080p60"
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
