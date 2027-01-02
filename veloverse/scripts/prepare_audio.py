"""Build seamless 44.1 kHz 16-bit stereo WAV loops for Veloverse/Content/Audio from the
curated Freesound downloads in /workspace/ue/fab/audio and the Suno tracks in
~/Music/veloverse-suno (fallback ~/.cache/veloverse-suno), plus CREDITS.txt (from
audio_credits.py).

With --suno-only (or when the Freesound folder is absent) it prepares only the Suno menu loop
and cues. With --only NAME.wav it builds that one bed or one-shot and writes nothing
else. OC_FAB_AUDIO and OC_AUDIO_OUT move the two folders. The WAVs in
Veloverse/Content/Audio are gitignored.

The world's recorded sounds (waterfall, animals, harbour, town, Inner Sound) are cut by
world_sounds.py.
"""

from __future__ import annotations

import os
import subprocess
import sys
import tempfile
import wave

import numpy as np
from scipy import ndimage, signal
from scipy.io import wavfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import audio_credits

REPO = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
SRC = os.environ.get("OC_FAB_AUDIO") or "/workspace/ue/fab/audio"
OUT = os.environ.get("OC_AUDIO_OUT") or os.path.join(REPO, "Veloverse", "Content", "Audio")
SUNO_DIRS = (
    os.path.expanduser("~/Music/veloverse-suno"),
    os.path.expanduser("~/.cache/veloverse-suno"),
)
TARGET_SR = 44100

# canopy_pause_take1, the start screen's loop: 26 bars (96 BPM, 2.5 s a bar), from the first beat
# to the bar line at the quiet break, before the loud closing tag. The break's held notes fade over
# the next bar, on top of the opening, which keeps its full level: no fade-in and no crossfade.
# Other joins, and the earlier songs' points, are in docs/audio/suno-tracks.md.
MENU_LOOP_TAKE = "canopy_pause_take1.wav"
MENU_LOOP_START_SEC = 0.11533
MENU_LOOP_END_SEC = 65.11533
MENU_LOOP_FADE_START_SEC = 65.11533
MENU_LOOP_FADE_END_SEC = 67.61533
MENU_LOOP_DUR_SEC = MENU_LOOP_END_SEC - MENU_LOOP_START_SEC
# -15.2 LUFS integrated, the loudness of the earlier start screen loops.
MENU_LOOP_TARGET_RMS = 0.1493


def suno_path(name: str) -> str:
    for folder in SUNO_DIRS:
        path = os.path.join(folder, name)
        if os.path.isfile(path):
            return path
    raise FileNotFoundError(f"{name} not in any of {', '.join(SUNO_DIRS)}")


def load_stereo_f32(rel_path: str) -> np.ndarray:
    return load_wav_f32(os.path.join(SRC, rel_path))


def load_wav_f32(path: str) -> np.ndarray:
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


def make_fade_loop(
    x: np.ndarray,
    start_sec: float,
    end_sec: float,
    fade_start_sec: float,
    fade_end_sec: float,
    hp_hz: float | None = 35.0,
    target_rms: float = 0.14,
) -> np.ndarray:
    """A loop whose ending fades out (cos^2) and rings on over the start of the next pass.

    Times are in seconds of x. What is left of the fade after end_sec is added to the loop's start.
    """
    if hp_hz:
        # The whole take, so that the filter settles outside the loop.
        sos = signal.butter(2, hp_hz, btype="highpass", fs=TARGET_SR, output="sos")
        x = signal.sosfiltfilt(sos, x, axis=0)
    n_out = int((end_sec - start_sec) * TARGET_SR)
    n_all = int((fade_end_sec - start_sec) * TARGET_SR) + 1
    start = int(start_sec * TARGET_SR)
    seg = x[start : start + n_all].copy()
    t = start_sec + np.arange(len(seg)) / TARGET_SR
    fade = np.clip((t - fade_start_sec) / (fade_end_sec - fade_start_sec), 0.0, 1.0)
    seg *= (np.cos(0.5 * np.pi * fade) ** 2)[:, None]
    body = seg[:n_out].copy()
    tail = seg[n_out:]
    body[: len(tail)] += tail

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
        wf.setnchannels(audio.shape[1])
        wf.setsampwidth(2)
        wf.setframerate(TARGET_SR)
        wf.writeframes(pcm.tobytes())
    kb = os.path.getsize(path) / 1024.0
    print(f"wrote {name:22s} {len(pcm) / TARGET_SR:5.1f}s  {kb:6.0f} KB")


def measure_loop_seam(loop: np.ndarray, label: str) -> None:
    """Print the level and waveform jump across the loop's last-to-first sample join."""
    win = min(int(0.05 * TARGET_SR), len(loop) // 2)
    rms_first = float(np.sqrt(np.mean(loop[:win] ** 2) + 1e-12))
    rms_last = float(np.sqrt(np.mean(loop[-win:] ** 2) + 1e-12))
    level_db = 20.0 * np.log10(rms_first / rms_last)
    jump = float(np.max(np.abs(loop[0] - loop[-1])))
    steps = np.abs(np.diff(loop, axis=0))
    step_rms = float(np.sqrt(np.mean(steps**2)))
    step_p999 = float(np.percentile(steps, 99.9))
    print(
        f"seam {label}: level first/last 50 ms {rms_first:.4f}/{rms_last:.4f} "
        f"({level_db:+.2f} dB); waveform jump {jump:.4f} "
        f"(normal sample step rms {step_rms:.4f}, p99.9 {step_p999:.4f})"
    )


def write_suno_cues() -> None:
    cues = [
        ("ride_complete_take1.wav", "ride_complete.wav", 0.005, 0.05),
        ("workout_complete_take1.wav", "workout_complete.wav", 0.005, 0.03),
        ("pr_chime_take1.wav", "pr_chime.wav", 0.005, 0.05),
    ]
    for src_name, out_name, fade_in, fade_out in cues:
        x = load_wav_f32(suno_path(src_name)).copy()
        n_in = min(int(fade_in * TARGET_SR), len(x) // 4)
        n_out = min(int(fade_out * TARGET_SR), len(x) // 4)
        if n_in > 1:
            x[:n_in] *= np.sin(np.linspace(0.0, 0.5 * np.pi, n_in, dtype=np.float32))[:, None]
        if n_out > 1:
            x[-n_out:] *= np.cos(np.linspace(0.0, 0.5 * np.pi, n_out, dtype=np.float32))[:, None]
        peak = float(np.max(np.abs(x)))
        if peak > 1e-6:
            x *= 0.85 / peak
        write_wav(out_name, x)


def write_menu_loop() -> None:
    raw = load_wav_f32(suno_path(MENU_LOOP_TAKE))
    loop = make_fade_loop(
        raw,
        MENU_LOOP_START_SEC,
        MENU_LOOP_END_SEC,
        MENU_LOOP_FADE_START_SEC,
        MENU_LOOP_FADE_END_SEC,
        target_rms=MENU_LOOP_TARGET_RMS,
    )
    print(
        f"menu_alt loop points: {MENU_LOOP_START_SEC:.3f} s .. {MENU_LOOP_END_SEC:.3f} s "
        f"({MENU_LOOP_DUR_SEC:.3f} s), fade {MENU_LOOP_FADE_START_SEC:.1f} s .. "
        f"{MENU_LOOP_FADE_END_SEC:.1f} s, over the opening"
    )
    measure_loop_seam(loop, "menu_alt.wav")
    write_wav("menu_alt.wav", loop)


def write_suno_tracks() -> None:
    write_menu_loop()
    write_suno_cues()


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


def write_bed(name: str, layers: list, dur: float, rms: float, start: float = 3.0) -> None:
    """Mix the layers into one seamless loop."""
    mix = np.zeros((int(dur * TARGET_SR), 2), dtype=np.float32)
    for rel, gain, hp, lp in layers:
        raw = load_stereo_f32(rel)
        loop = make_seamless_loop(
            raw, dur, start_sec=start, xfade_sec=1.5, hp_hz=hp, lp_hz=lp, target_rms=rms
        )
        mix += loop * gain
    # Final normalize mix
    m_rms = float(np.sqrt(np.mean(mix * mix) + 1e-12))
    if m_rms > 1e-6:
        mix *= rms / m_rms
    peak = float(np.max(np.abs(mix)))
    if peak > 0.92:
        mix *= 0.92 / peak
    write_wav(name, mix)


def limit_rain_drops(loop: np.ndarray) -> np.ndarray:
    """Tame drops above +17 dB RMS with one gain for both channels, even across the seam."""
    peak = np.abs(loop).max(axis=1)
    threshold = np.sqrt((loop * loop).mean()) * 10 ** (17 / 20)
    # Centred 6 ms windows at 44.1 kHz: anticipate the drop, then smooth the gain.
    envelope = ndimage.maximum_filter1d(peak, 265, mode="wrap")
    gain = np.minimum(1, threshold / np.maximum(envelope, 1e-9))
    gain = ndimage.uniform_filter1d(gain, 265, mode="wrap")
    return loop * gain[:, None]


def write_rain() -> None:
    name = "584268__samsterbirdies__rain-on-grass-and-leaves.flac"
    source = os.path.join(SRC, "ambience/weather/rain_on_leaves", name)
    if not os.path.isfile(source):
        source = os.path.expanduser(f"~/Downloads/{name}")
    with tempfile.TemporaryDirectory() as folder:
        wav = os.path.join(folder, "rain.wav")
        subprocess.run(
            ["ffmpeg", "-v", "error", "-i", source, "-c:a", "pcm_s24le", wav], check=True
        )
        take = load_wav_f32(wav)
    loop = make_seamless_loop(
        take, 60.0, start_sec=48.0, xfade_sec=2.5, hp_hz=60.0, lp_hz=12000.0, target_rms=0.05
    )
    loop = limit_rain_drops(loop)
    # This cut measures -29.3 LUFS after limiting; match the previous bed at -20.2 LUFS.
    loop *= 10 ** (9.1 / 20)
    write_wav("bed_rain.wav", loop)


def write_car_roll() -> None:
    # Before the Peugeot crosses the mic (~6.5 s), not the pass or retreat.
    # Remove the approaching level ramp; position and Doppler come from the sim.
    x = load_stereo_f32(
        "oneshots/car_pass/car_pass_medium_mono/"
        "522222__nox_sound__vehicle_car_passby_exterior_mono.wav"
    )[:, :1]
    x = signal.sosfiltfilt(signal.butter(2, 65, "highpass", fs=TARGET_SR, output="sos"), x, axis=0)
    power = ndimage.uniform_filter1d(x * x, TARGET_SR // 5, axis=0)
    x /= np.sqrt(np.maximum(power, 1e-9))
    loop = make_seamless_loop(x, 1.1, start_sec=4.9, xfade_sec=0.3, hp_hz=None, target_rms=0.12)
    measure_loop_seam(loop, "car_roll.wav")
    write_wav("car_roll.wav", loop)


def main() -> None:
    only = sys.argv[sys.argv.index("--only") + 1] if "--only" in sys.argv[1:] else None
    if only == "car_roll.wav":
        write_car_roll()
        return
    if only == "bed_rain.wav":
        write_rain()
        return
    suno_only = "--suno-only" in sys.argv[1:]
    built_beds = False
    if suno_only:
        print("skipping Freesound beds (--suno-only)")
    elif not os.path.isdir(SRC):
        print(f"skipping Freesound beds: {SRC} is not here (use --suno-only to skip quietly)")
    else:
        built_beds = True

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
            # A short recording: from its first sample, to make the longest loop it can.
            "bed_bridge.wav",
            [
                (
                    "ambience/open/bridge_storm_wind/81187__juskiddink__storm-wind-on-bridge.wav",
                    1.0,
                    80.0,
                    None,
                ),
            ],
            39.0,
            0.13,
            0.0,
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
            "bird_wood_4.wav",
            "ambience/forest/dawn_chorus_forest_edge/593690__klankbeeld__edge-forest-726am-210221_0257.wav",
            46.0,
            2.4,
            1600.0,
            9500.0,
        ),
        (
            "bird_wood_5.wav",
            "ambience/forest/dawn_chorus_forest_edge/593690__klankbeeld__edge-forest-726am-210221_0257.wav",
            29.1,
            2.3,
            1600.0,
            9500.0,
        ),
        (
            "bird_wood_6.wav",
            "ambience/forest/dawn_chorus_forest_edge/593690__klankbeeld__edge-forest-726am-210221_0257.wav",
            19.4,
            2.4,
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

    if only:
        for bed in sources:
            if bed[0] == only:
                write_bed(*bed)
                return
        for out_name, rel, start_s, dur_s, hp, lp in oneshots:
            if out_name == only:
                write_mono_oneshot(out_name, rel, start_s, dur_s, hp_hz=hp, lp_hz=lp)
                return
        sys.exit(f"no bed or one-shot called {only}")

    if built_beds:
        write_car_roll()
        write_rain()
        for bed in sources:
            write_bed(*bed)

        for out_name, rel, start_s, dur_s, hp, lp in oneshots:
            write_mono_oneshot(out_name, rel, start_s, dur_s, hp_hz=hp, lp_hz=lp)

    write_suno_tracks()

    with open(os.path.join(OUT, "CREDITS.txt"), "w", encoding="utf-8") as f:
        f.write(audio_credits.text())
    print("wrote CREDITS.txt")


if __name__ == "__main__":
    main()
