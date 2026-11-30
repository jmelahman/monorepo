"""Build seamless 44.1 kHz 16-bit stereo WAV loops for VeloverseUE/Content/Audio from the
curated Freesound downloads in /workspace/ue/fab/audio, plus a compiled CREDITS.txt."""

from __future__ import annotations

import os
import wave

import numpy as np
from scipy import signal
from scipy.io import wavfile

SRC = "/workspace/ue/fab/audio"
OUT = "/workspace/.claude/worktrees/verge/veloverse/VeloverseUE/Content/Audio"
TARGET_SR = 44100


def load_stereo_f32(rel_path: str) -> np.ndarray:
    path = os.path.join(SRC, rel_path)
    sr, data = wavfile.read(path)
    if data.dtype == np.int16:
        x = data.astype(np.float32) / 32768.0
    elif data.dtype == np.int32:
        x = data.astype(np.float32) / 2147483648.0
    elif data.dtype == np.uint8:
        x = (data.astype(np.float32) - 128.0) / 128.0
    else:
        x = data.astype(np.float32)
    if x.ndim == 1:
        x = np.stack([x, x], axis=1)
    elif x.shape[1] > 2:
        x = x[:, :2]
    if sr != TARGET_SR:
        g = int(np.gcd(sr, TARGET_SR))
        x = signal.resample_poly(x, TARGET_SR // g, sr // g, axis=0).astype(np.float32)
    # Remove DC offset
    x -= np.mean(x, axis=0, keepdims=True)
    return x


def make_seamless_loop(
    x: np.ndarray,
    dur_sec: float,
    start_sec: float = 2.0,
    xfade_sec: float = 1.5,
    hp_hz: float | None = 35.0,
    lp_hz: float | None = None,
    target_rms: float = 0.14,
) -> np.ndarray:
    n_out = int(dur_sec * TARGET_SR)
    n_xf = min(int(xfade_sec * TARGET_SR), n_out // 3)
    n_need = n_out + n_xf
    start = int(start_sec * TARGET_SR)
    if start + n_need > len(x):
        start = max(0, (len(x) - n_need) // 2)
    if len(x) < n_need:
        reps = (n_need // max(len(x), 1)) + 2
        x = np.tile(x, (reps, 1))
        start = 0
    seg = x[start : start + n_need].copy()
    if hp_hz:
        sos = signal.butter(2, hp_hz, btype="highpass", fs=TARGET_SR, output="sos")
        seg = signal.sosfiltfilt(sos, seg, axis=0).astype(np.float32)
    if lp_hz:
        sos = signal.butter(2, lp_hz, btype="lowpass", fs=TARGET_SR, output="sos")
        seg = signal.sosfiltfilt(sos, seg, axis=0).astype(np.float32)

    body = seg[:n_out].copy()
    tail = seg[n_out : n_out + n_xf]
    # Equal-power crossfade tail into head so loop boundary is completely inaudible.
    t = np.linspace(0.0, 0.5 * np.pi, n_xf, dtype=np.float32)[:, None]
    body[:n_xf] = body[:n_xf] * np.sin(t) + tail * np.cos(t)

    rms = float(np.sqrt(np.mean(body * body) + 1e-12))
    if rms > 1e-6:
        body *= target_rms / rms
    peak = float(np.max(np.abs(body)))
    if peak > 0.92:
        body *= 0.92 / peak
    return body


def write_wav(name: str, audio: np.ndarray) -> None:
    os.makedirs(OUT, exist_ok=True)
    pcm = np.clip(audio * 32767.0, -32768.0, 32767.0).astype(np.int16)
    path = os.path.join(OUT, name)
    with wave.open(path, "wb") as wf:
        wf.setnchannels(2)
        wf.setsampwidth(2)
        wf.setframerate(TARGET_SR)
        wf.writeframes(pcm.tobytes())
    kb = os.path.getsize(path) / 1024.0
    print(f"wrote {name:22s} {len(pcm) / TARGET_SR:5.1f}s  {kb:6.0f} KB")


def collect_credit(rel_path: str) -> str | None:
    cred = os.path.join(SRC, os.path.dirname(rel_path), "CREDIT.txt")
    if os.path.isfile(cred):
        with open(cred, encoding="utf-8", errors="replace") as f:
            return f.read().strip()
    return f"Freesound: {os.path.basename(rel_path)}"


def write_mono_oneshot(
    name: str,
    rel_path: str,
    start_sec: float,
    dur_sec: float,
    hp_hz: float = 1500.0,
    lp_hz: float = 9500.0,
) -> None:
    os.makedirs(OUT, exist_ok=True)
    x = load_stereo_f32(rel_path)
    mono = np.mean(x, axis=1)
    i0 = int(start_sec * TARGET_SR)
    i1 = min(len(mono), int((start_sec + dur_sec) * TARGET_SR))
    seg = mono[i0:i1].copy()
    if hp_hz:
        sos = signal.butter(3, hp_hz, btype="highpass", fs=TARGET_SR, output="sos")
        seg = signal.sosfiltfilt(sos, seg).astype(np.float32)
    if lp_hz:
        sos = signal.butter(2, lp_hz, btype="lowpass", fs=TARGET_SR, output="sos")
        seg = signal.sosfiltfilt(sos, seg).astype(np.float32)
    fi = min(int(0.12 * TARGET_SR), len(seg) // 4)
    fo = min(int(0.20 * TARGET_SR), len(seg) // 4)
    if fi > 1:
        seg[:fi] *= np.sin(np.linspace(0.0, 0.5 * np.pi, fi, dtype=np.float32))
    if fo > 1:
        seg[-fo:] *= np.cos(np.linspace(0.0, 0.5 * np.pi, fo, dtype=np.float32))
    peak = float(np.max(np.abs(seg)) + 1e-6)
    seg *= 0.65 / peak
    pcm = np.clip(seg * 32767.0, -32768.0, 32767.0).astype(np.int16)
    path = os.path.join(OUT, name)
    with wave.open(path, "wb") as wf:
        wf.setnchannels(1)
        wf.setsampwidth(2)
        wf.setframerate(TARGET_SR)
        wf.writeframes(pcm.tobytes())
    kb = os.path.getsize(path) / 1024.0
    print(f"wrote {name:22s} {len(pcm) / TARGET_SR:5.2f}s  {kb:6.0f} KB (mono)")


def main() -> None:
    sources = [
        (
            "bed_harbour_lake.wav",
            [
                (
                    "ambience/city/lakefront/sand_point_lapping_waves/743342__ambient-x__gentle-lapping-waves-sand-point-beach-6-20-24.wav",
                    1.0,
                    35.0,
                    9000.0,
                ),
            ],
            14.0,
            0.13,
        ),
        (
            "bed_coast_surf.wav",
            [
                (
                    "ambience/coast/cliffside_ocean_waves/711903__black_trillium__cliffside-ocean-waves.wav",
                    1.0,
                    30.0,
                    10000.0,
                ),
            ],
            14.0,
            0.14,
        ),
        (
            "bed_forest.wav",
            [
                (
                    "ambience/forest/wind_pine_soft_rustle/849627__hear_it_use_it__wind-in-pine-trees-soft-rustle-slaley-forest-ortf-stereo.wav",
                    1.0,
                    45.0,
                    10000.0,
                ),
            ],
            14.0,
            0.13,
        ),
        (
            "bed_moor.wav",
            [
                (
                    "ambience/coast/wind_marram_grass/768388__klankbeeld__wind-blows-through-marram-grass-1229-pm-240726_0842.wav",
                    1.0,
                    45.0,
                    9000.0,
                ),
            ],
            14.0,
            0.13,
        ),
        (
            "bed_desert.wav",
            [
                (
                    "ambience/open/desert_wind_kalgoorlie/180235__kangaroovindaloo__kalgoorlie-wind-4.wav",
                    1.0,
                    40.0,
                    7000.0,
                ),
            ],
            12.0,
            0.13,
        ),
        (
            "bed_rain.wav",
            [
                (
                    "ambience/weather/rain_on_leaves/719747__madamdata__rain-on-leaves-in-admiralty-park-em273-omni-with-bike-helmet-baffle.wav",
                    1.0,
                    60.0,
                    12000.0,
                ),
            ],
            12.0,
            0.14,
        ),
        (
            "tire_asphalt.wav",
            [
                (
                    "bike/tyres/road_ride_clean/191427__klankbeeld__bicycle-ride-clean.wav",
                    1.0,
                    75.0,
                    2600.0,
                ),
            ],
            7.0,
            0.14,
        ),
        (
            "tire_gravel.wav",
            [
                (
                    "bike/tyres/fine_gravel_closeup/715789__newlocknew__vehbike_bicycle-wheel-rides-on-fine-gravel.wav",
                    1.0,
                    90.0,
                    6500.0,
                ),
            ],
            7.0,
            0.14,
        ),
    ]

    oneshots = [
        (
            "bird_wood_1.wav",
            "ambience/forest/dawn_chorus_forest_edge/593690__klankbeeld__edge-forest-726am-210221_0257.wav",
            4.0,
            2.4,
            1600.0,
            9500.0,
        ),
        (
            "bird_wood_2.wav",
            "ambience/forest/dawn_chorus_forest_edge/593690__klankbeeld__edge-forest-726am-210221_0257.wav",
            12.0,
            2.2,
            1600.0,
            9500.0,
        ),
        (
            "bird_wood_3.wav",
            "ambience/forest/dawn_chorus_forest_edge/593690__klankbeeld__edge-forest-726am-210221_0257.wav",
            24.0,
            2.5,
            1600.0,
            9500.0,
        ),
        (
            "bird_gull_1.wav",
            "oneshots/coast/seagulls_short/510917__lydmakeren__seagulls_short.wav",
            0.3,
            2.6,
            600.0,
            7000.0,
        ),
        (
            "bird_gull_2.wav",
            "oneshots/coast/herring_gull_over_roof/744592__genghisattenborough__herring-gull-passing-over-roof.wav",
            1.5,
            3.0,
            600.0,
            7000.0,
        ),
    ]

    credits: list[str] = ["Veloverse Audio Credits (Freesound.org)", "=" * 40, ""]
    for out_name, layers, dur, rms in sources:
        mix = np.zeros((int(dur * TARGET_SR), 2), dtype=np.float32)
        for rel, gain, hp, lp in layers:
            raw = load_stereo_f32(rel)
            loop = make_seamless_loop(
                raw, dur, start_sec=3.0, xfade_sec=1.5, hp_hz=hp, lp_hz=lp, target_rms=rms
            )
            mix += loop * gain
            c = collect_credit(rel)
            if c:
                credits.append(f"[{out_name}] {c}")
        # Final normalize mix
        m_rms = float(np.sqrt(np.mean(mix * mix) + 1e-12))
        if m_rms > 1e-6:
            mix *= rms / m_rms
        peak = float(np.max(np.abs(mix)))
        if peak > 0.92:
            mix *= 0.92 / peak
        write_wav(out_name, mix)

    for out_name, rel, start_s, dur_s, hp, lp in oneshots:
        write_mono_oneshot(out_name, rel, start_s, dur_s, hp_hz=hp, lp_hz=lp)
        c = collect_credit(rel)
        if c:
            credits.append(f"[{out_name}] {c}")

    with open(os.path.join(OUT, "CREDITS.txt"), "w", encoding="utf-8") as f:
        f.write("\n".join(credits) + "\n")
    print(f"wrote CREDITS.txt ({len(credits)} lines)")


if __name__ == "__main__":
    main()
