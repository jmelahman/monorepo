"""Capture and assemble the Veloverse release trailer (1080p animatic or 4K60 master).

Usage:
  uv run -q --no-project --with numpy --with scipy --with pillow --with imageio-ffmpeg \
    python -I scripts/build_trailer.py [--master] [--assemble-only] [--shots 01_moor_dawn,...]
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
from PIL import Image, ImageDraw, ImageFont
from scipy import signal
from scipy.io import wavfile

UE_BIN = "/home/ue4/UnrealEngine/Engine/Binaries/Linux/UnrealEditor"
PROJECT = "/workspace/ue/VeloverseUE/VeloverseUE.uproject"
MAP = "/Game/World/L_World"
AUDIO_DIR = "/workspace/veloverse/VeloverseUE/Content/Audio"
FAB_AUDIO = "/workspace/ue/fab/audio"
FONT_DIR = "/workspace/ue/VeloverseUE/Content/Menu"
OUT_ROOT = "/workspace/ue/out/trailer"
TARGET_SR = 48000


@dataclass
class Shot:
    name: str
    seconds: float
    extra_args: list[str]
    settle_sec: float = 4.0
    hud: bool = False
    fade_in: float = 0.0
    fade_out: float = 0.0
    title_overlay: bool = False
    caption: str = ""


SHOTS: list[Shot] = [
    Shot(
        "01_moor_dawn",
        6.5,
        [
            "-RideTimeOfDay=1",
            "-RideWeather=1",
            "-RideDrone=7530,-5122,262.0,7549,-5090,260.8,7543,-5100,261.5,7560,-5070,260.4",
        ],
        settle_sec=4.5,
        fade_in=1.0,
    ),
    Shot(
        "02_harbour_skyline",
        7.5,
        [
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideDrone=490,2430,17.0,140,1140,68.0,330,2230,24.0,140,1140,66.0",
        ],
        settle_sec=4.5,
    ),
    Shot(
        "03_big_sur_ride",
        8.5,
        [
            "-RideFrom=Coast",
            "-RideWatts=265",
            "-RideView=2",
            "-RideTimeOfDay=2",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "04_bridge_sweep",
        5.5,
        [
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideDrone=-2890,2430,48.0,-2605,2796,19.5,-2740,2570,35.0,-2605,2796,21.0",
        ],
        settle_sec=4.0,
    ),
    Shot(
        "05_greenwood_ride",
        5.5,
        [
            "-RideFrom=Greenwood",
            "-RideWatts=280",
            "-RideView=2",
            "-RideTimeOfDay=1",
            "-RideWeather=1",
        ],
        settle_sec=5.0,
    ),
    Shot(
        "06_vael_tower",
        5.5,
        [
            "-RideTimeOfDay=2",
            "-RideWeather=1",
            "-RideDrone=-335,-4528,11.5,-526,-4526,41.0,-405,-4515,24.0,-526,-4526,41.0",
        ],
        settle_sec=4.0,
    ),
    Shot(
        "07_red_sands_evening",
        5.5,
        [
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideDrone=5068,6790,70.8,5031,6788,68.8,5038,6788,69.6,5000,6786,68.2",
        ],
        settle_sec=4.0,
    ),
    Shot(
        "08_workout_cockpit",
        9.5,
        [
            "-RideFrom=Harbour",
            "-RideWatts=225",
            "-RideView=1",
            "-RideTimeOfDay=3",
            "-RideWeather=3",
            "-RideWorkout=Sweet spot",
            "-RideWorkoutSkip=590",
        ],
        settle_sec=4.5,
        hud=True,
    ),
    Shot(
        "09_title_finale",
        9.0,
        [
            "-RideTimeOfDay=3",
            "-RideWeather=1",
            "-RideDrone=-85,1610,23.0,1630,2335,8.0,-190,1520,52.0,1630,2335,10.0",
        ],
        settle_sec=4.5,
        fade_out=1.5,
        title_overlay=True,
    ),
]


def capture_shot(shot: Shot, width: int, height: int, fps: int, clips_dir: str) -> str:
    shot_dir = os.path.join(clips_dir, shot.name)
    if os.path.exists(shot_dir):
        shutil.rmtree(shot_dir)
    os.makedirs(shot_dir, exist_ok=True)
    os.chmod(shot_dir, 0o777)

    frames = round(shot.seconds * fps)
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
        f"-RideClipStart={shot.settle_sec}",
        f"-RideClipFrames={frames}",
        f"-RideClipHud={1 if shot.hud else 0}",
        *shot.extra_args,
    ]
    log_path = os.path.join(clips_dir, f"{shot.name}.log")
    print(f"[capture] {shot.name}: {frames} frames @ {width}x{height} {fps}fps ...", flush=True)
    with open(log_path, "wb") as lf:
        proc = subprocess.run(cmd, stdout=lf, stderr=subprocess.STDOUT, timeout=900)
    pngs = sorted(f for f in os.listdir(shot_dir) if f.endswith(".png"))
    print(f"[capture] {shot.name}: exit={proc.returncode}, {len(pngs)}/{frames} PNGs", flush=True)
    if len(pngs) < max(10, frames // 2):
        raise RuntimeError(f"Shot {shot.name} captured only {len(pngs)} frames (see {log_path})")
    return shot_dir


def load_wav_48k(path: str) -> np.ndarray:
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
    x -= np.mean(x, axis=0, keepdims=True)
    rms = float(np.sqrt(np.mean(x * x) + 1e-12))
    if rms > 1e-6:
        x *= 0.16 / rms
    return x


def loop_slice(x: np.ndarray, n: int) -> np.ndarray:
    reps = (n // max(len(x), 1)) + 2
    return np.tile(x, (reps, 1))[:n].copy()


def build_soundtrack(shots: list[Shot], out_wav: str, music_path: str | None = None) -> None:
    total_sec = sum(s.seconds for s in shots)
    n_total = round(total_sec * TARGET_SR)
    mix = np.zeros((n_total, 2), dtype=np.float32)

    def add_bed(
        rel_or_abs: str, t0: float, dur: float, gain: float, fi: float = 0.6, fo: float = 0.8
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
    t = 0.0
    for s in shots:
        if s.name == "01_moor_dawn":
            add_bed("bed_moor.wav", t, s.seconds + 0.6, 0.55, fi=1.2, fo=0.6)
            add_bed(freehub, t + 2.4, s.seconds - 2.0, 0.35, fi=0.8, fo=0.5)
        elif s.name == "02_harbour_skyline":
            add_bed("bed_harbour_lake.wav", t - 0.3, s.seconds + 0.8, 0.65, fi=0.6, fo=0.6)
        elif s.name == "03_big_sur_ride":
            add_bed("bed_coast_surf.wav", t - 0.3, s.seconds + 0.8, 0.72, fi=0.6, fo=0.6)
            add_bed("tire_asphalt.wav", t, s.seconds + 0.4, 0.42, fi=0.4, fo=0.4)
        elif s.name == "04_bridge_sweep":
            add_bed("bed_coast_surf.wav", t - 0.3, s.seconds + 0.6, 0.60, fi=0.4, fo=0.5)
            add_bed("bed_harbour_lake.wav", t, s.seconds + 0.5, 0.35, fi=0.5, fo=0.5)
        elif s.name == "05_greenwood_ride":
            add_bed("bed_forest.wav", t - 0.2, s.seconds + 0.6, 0.75, fi=0.4, fo=0.5)
            add_bed("tire_asphalt.wav", t, s.seconds + 0.2, 0.36, fi=0.3, fo=0.3)
        elif s.name == "06_vael_tower":
            add_bed("bed_moor.wav", t - 0.2, s.seconds + 0.6, 0.68, fi=0.4, fo=0.5)
            add_bed("tire_gravel.wav", t, s.seconds + 0.2, 0.32, fi=0.3, fo=0.4)
        elif s.name == "07_red_sands_evening":
            add_bed("bed_desert.wav", t - 0.2, s.seconds + 0.6, 0.72, fi=0.4, fo=0.5)
            add_bed("tire_gravel.wav", t, s.seconds + 0.2, 0.28, fi=0.3, fo=0.4)
        elif s.name == "08_workout_cockpit":
            add_bed("bed_rain.wav", t - 0.2, s.seconds + 0.6, 0.72, fi=0.5, fo=0.8)
            add_bed("tire_asphalt.wav", t, s.seconds + 0.2, 0.45, fi=0.3, fo=0.6)
        elif s.name == "09_title_finale":
            add_bed("bed_harbour_lake.wav", t - 0.4, s.seconds + 0.4, 0.60, fi=0.8, fo=2.0)
            add_bed("bed_coast_surf.wav", t, s.seconds, 0.42, fi=0.8, fo=2.2)
            add_bed(freehub, t + 1.0, 4.0, 0.22, fi=0.6, fo=1.6)
        t += s.seconds

    if music_path and os.path.exists(music_path):
        add_bed(music_path, 0.0, total_sec, 0.75, fi=1.5, fo=2.5)

    mix = np.tanh(mix * 1.15) * 0.92
    pcm = np.clip(mix * 32767.0, -32768.0, 32767.0).astype(np.int16)
    with wave.open(out_wav, "wb") as wf:
        wf.setnchannels(2)
        wf.setsampwidth(2)
        wf.setframerate(TARGET_SR)
        wf.writeframes(pcm.tobytes())
    print(f"[audio] wrote {out_wav} ({total_sec:.1f}s @ 48 kHz stereo)", flush=True)


def make_title_card(width: int, height: int, out_png: str) -> None:
    img = Image.new("RGBA", (width, height), (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)
    # Soft cinematic vignette backdrop behind the title text.
    overlay = Image.new("RGBA", (width, height), (8, 10, 9, 138))
    img = Image.alpha_composite(img, overlay)
    draw = ImageDraw.Draw(img)

    scale = height / 1080.0
    serif = ImageFont.truetype(os.path.join(FONT_DIR, "Fraunces-SemiBold.ttf"), round(128 * scale))
    kicker_f = ImageFont.truetype(os.path.join(FONT_DIR, "Inter-Bold.ttf"), round(20 * scale))
    sub_f = ImageFont.truetype(os.path.join(FONT_DIR, "Inter-Medium.ttf"), round(24 * scale))

    cx, cy = width // 2, int(height * 0.47)
    kicker = "R I D E   T H E   I S L E S"
    kw = draw.textlength(kicker, font=kicker_f)
    draw.text((cx - kw / 2, cy - int(105 * scale)), kicker, font=kicker_f, fill=(255, 173, 80, 255))

    title = "Veloverse"
    tw = draw.textlength(title, font=serif)
    draw.text((cx - tw / 2, cy - int(62 * scale)), title, font=serif, fill=(243, 238, 228, 255))

    sub = "Open-world indoor cycling  ·  Structured workouts  ·  Real training data"
    sw = draw.textlength(sub, font=sub_f)
    draw.text((cx - sw / 2, cy + int(98 * scale)), sub, font=sub_f, fill=(214, 208, 196, 225))
    img.save(out_png)


def assemble(
    shots: list[Shot],
    clips_dir: str,
    width: int,
    height: int,
    cap_fps: int,
    out_mp4: str,
    music: str | None,
) -> None:
    ffmpeg = imageio_ffmpeg.get_ffmpeg_exe()
    wav_path = os.path.join(clips_dir, "soundtrack.wav")
    build_soundtrack(shots, wav_path, music)

    title_png = os.path.join(clips_dir, "title_card.png")
    make_title_card(width, height, title_png)

    seg_mp4s: list[str] = []
    for s in shots:
        shot_dir = os.path.join(clips_dir, s.name)
        seg_out = os.path.join(clips_dir, f"{s.name}.mp4")
        vf_parts = [f"scale={width}:{height}:flags=lanczos", "fps=60"]
        if s.fade_in > 0:
            vf_parts.append(f"fade=t=in:st=0:d={s.fade_in:.2f}")
        if s.fade_out > 0:
            vf_parts.append(
                f"fade=t=out:st={max(0.0, s.seconds - s.fade_out):.2f}:d={s.fade_out:.2f}"
            )
        if s.title_overlay:
            # Fade in the Veloverse serif title card at t=2.2s over the Harbour pull-back.
            fade_st = max(0.0, s.seconds - s.fade_out)
            f_complex = (
                f"[0:v]scale={width}:{height}:flags=lanczos,fps=60[bg];"
                f"[1:v]format=rgba,fade=t=in:st=2.2:d=1.1:alpha=1[ov];"
                f"[bg][ov]overlay=0:0:shortest=1,"
                f"fade=t=out:st={fade_st:.2f}:d={s.fade_out:.2f}[v]"
            )
            cmd = [
                ffmpeg,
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
                f"{s.seconds:.2f}",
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
                "-y",
                "-framerate",
                str(cap_fps),
                "-i",
                os.path.join(shot_dir, "f_%05d.png"),
                "-t",
                f"{s.seconds:.2f}",
                "-vf",
                ",".join(vf_parts),
                "-c:v",
                "libx264",
                "-crf",
                "17",
                "-pix_fmt",
                "yuv420p",
                seg_out,
            ]
        subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        seg_mp4s.append(seg_out)
        print(f"[encode] {s.name} -> {seg_out}", flush=True)

    concat_txt = os.path.join(clips_dir, "concat.txt")
    with open(concat_txt, "w") as f:
        for seg in seg_mp4s:
            f.write(f"file '{seg}'\n")

    cmd_final = [
        ffmpeg,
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
    subprocess.run(cmd_final, check=True)
    mb = os.path.getsize(out_mp4) / (1024 * 1024)
    print(f"[done] {out_mp4} ({mb:.1f} MB)", flush=True)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument(
        "--master",
        action="store_true",
        help="Render 4K 60fps master (default: 1080p 30->60fps animatic)",
    )
    ap.add_argument(
        "--assemble-only", action="store_true", help="Skip UE capture and re-assemble existing PNGs"
    )
    ap.add_argument("--shots", default="", help="Comma-separated subset of shot names to capture")
    ap.add_argument(
        "--music", default=None, help="Optional WAV music track to layer under the sound design"
    )
    args = ap.parse_args()

    width, height, cap_fps = (3840, 2160, 60) if args.master else (1920, 1080, 30)
    tag = "master_4k60" if args.master else "animatic_1080p60"
    clips_dir = os.path.join(OUT_ROOT, tag)
    os.makedirs(clips_dir, exist_ok=True)

    want = {s.strip() for s in args.shots.split(",") if s.strip()} if args.shots else None
    if not args.assemble_only:
        for s in SHOTS:
            if want and s.name not in want:
                continue
            capture_shot(s, width, height, cap_fps, clips_dir)

    out_mp4 = os.path.join(OUT_ROOT, f"veloverse_trailer_{tag}.mp4")
    assemble(SHOTS, clips_dir, width, height, cap_fps, out_mp4, args.music)


if __name__ == "__main__":
    sys.exit(main())
