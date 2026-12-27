"""Engine-free checks for the v1.1 Steam gameplay trailer shot list and dry run."""

from __future__ import annotations

import importlib.util
import os
import pathlib
import re
import subprocess
import sys
import time

import pytest

ROOT = pathlib.Path(__file__).resolve().parent.parent


def _load_module():
    path = ROOT / "scripts/build_trailer.py"
    spec = importlib.util.spec_from_file_location("build_trailer", path)
    mod = importlib.util.module_from_spec(spec)
    sys.modules["build_trailer"] = mod
    spec.loader.exec_module(mod)
    return mod


def test_steam_shots_duration_bar_locked_and_balanced():
    bt = _load_module()
    shots = bt.STEAM_SHOTS
    assert len(shots) == 13
    total = sum(s.seconds for s in shots)
    # 22.0 bars @ 105.87 BPM (Open-Quest.wav, 2.2669 s/bar) = 49.87 s.
    assert abs(bt.STEAM_BPM - 105.87) < 1e-6
    assert abs(bt.STEAM_MUSIC_OFFSET - 0.130) < 1e-6
    assert abs(total - 22.0 * bt.STEAM_BAR) < 1e-6
    assert 49.5 < total < 50.2

    # Every cut lands on a whole-bar boundary (1.0 * STEAM_BAR) matching Open Quest phrases.
    for cut in bt.STEAM_CUTS:
        bars = cut / bt.STEAM_BAR
        assert abs(bars - round(bars)) < 1e-6, f"cut {cut} off whole bar"

    # Key Open Quest musical cues (every 2-bar showcase sits on an even bar):
    # - Bar 4.0 bass drop lands on s03_coast_turnout_hud
    # - Bar 8.0 starts s06_vael_valley_wide at full 2.0 bars (user choice)
    # - Bar 12.0 starts s08_frostholm_snow (2.0 bars)
    # - Bar 16.0 starts s11_harbor_workout (2.0 bars)
    # - Bar 18.0 starts 2-rider s12_harbor_peloton_eve (2.0 bars) into Bar 20.0 final drop
    # - Bar 20.0 final drop lands on s13_finale_lighthouse (2.0 bars outro)
    starts_by_name = {s.name: bt.STEAM_CUT_BARS[i] for i, s in enumerate(shots)}
    bars_by_name = {
        s.name: bt.STEAM_CUT_BARS[i + 1] - bt.STEAM_CUT_BARS[i] for i, s in enumerate(shots)
    }
    assert starts_by_name["s03_coast_turnout_hud"] == 4.0
    assert starts_by_name["s06_vael_valley_wide"] == 8.0
    assert bars_by_name["s06_vael_valley_wide"] == 2.0
    assert starts_by_name["s08_frostholm_snow"] == 12.0
    assert starts_by_name["s11_harbor_workout"] == 16.0
    assert starts_by_name["s12_harbor_peloton_eve"] == 18.0
    assert bars_by_name["s12_harbor_peloton_eve"] == 2.0
    assert starts_by_name["s13_finale_lighthouse"] == 20.0
    assert bars_by_name["s13_finale_lighthouse"] == 2.0

    # Most shots show real gameplay with the HUD visible (10/13 = 16.0/22.0 bars = 72.7%).
    hud_sec = sum(s.seconds for s in shots if s.hud)
    assert hud_sec / total >= 0.70 - 1e-6

    # Story captions fit cleanly inside each shot's duration.
    for s in shots:
        if s.story_text:
            assert s.story_start + s.story_dur < s.seconds, f"{s.name}: caption overruns shot"

    # Approved captions and end card subtitle.
    by_name = {s.name: s for s in shots}
    assert bt.STEAM_SUBTITLE == "Open-world indoor cycling"
    assert by_name["s01_harbor_open"].story_text == "Ride a whole world from home."
    assert by_name["s02_vael_bridge_pack"].story_text == "Five regions. One open road."
    assert by_name["s05_greenwood_cockpit"].story_text == "Connect your smart trainer."
    assert by_name["s08_frostholm_snow"].story_text == "Sun, rain and snow."
    assert by_name["s11_harbor_workout"].story_text == "Structured workouts. Built in."
    shots_md = (ROOT / "steam-release/trailer/SHOTS.md").read_text()
    assert not re.search(r"\bnight\b", shots_md, re.I)
    assert not re.search(r"five islands", shots_md, re.I)
    assert "dusk" not in " ".join(s.name for s in shots)

    # All five named regions (plus the coast) are represented.
    regions = {s.island for s in shots}
    assert {"Harbor", "The Coast", "Greenwood", "Vael", "Frostholm", "The Moor"} <= regions


def test_steam_first_opening_shots_work_muted():
    bt = _load_module()
    opening = [s for s in bt.STEAM_SHOTS if s.name in ("s01_harbor_open", "s02_vael_bridge_pack")]
    # Opening spans Bars 0..4 (4.0 bars = 9.07 s) right up to the Bar 4 bass drop.
    assert abs(sum(s.seconds for s in opening) - 4.0 * bt.STEAM_BAR) < 1e-6
    assert opening[0].hud is True
    assert opening[1].hud is True
    assert opening[0].fade_in == 0.0
    assert all(s.story_text for s in opening)


def test_steam_step2_user_visual_and_pack_choices():
    bt = _load_module()
    by_name = {s.name: s for s in bt.STEAM_SHOTS}

    # Bridge pack stays at most 2 abreast (-RidePacer=2, never -RidePacer=3);
    # s12 Harbor lakefront is a 2-rider scene (-RidePacer=1: player + solo lead pacer).
    assert "-RidePacer=2" in by_name["s02_vael_bridge_pack"].extra_args
    assert not any(a == "-RidePacer=3" for s in bt.STEAM_SHOTS for a in s.extra_args)

    # s06 Vael uses high bird's-eye camera above canopy + alpine midday sun (not backlit 144).
    s06_args = by_name["s06_vael_valley_wide"].extra_args
    assert "-RideTimeOfDay=2" in s06_args
    assert "-RideSunYaw=-35" in s06_args
    assert "-RideSunPitch=54" in s06_args
    assert "-RideSunYaw=144" not in s06_args
    cine = next(a for a in s06_args if a.startswith("-RideCine=track,"))
    z_m = float(cine.split(",")[3])
    assert z_m >= 8.0, f"s06 camera height {z_m} m too low to clear pines"

    # s11 workout is bright midday clear (not evening rain), with dry asphalt sound profile.
    s11_args = by_name["s11_harbor_workout"].extra_args
    assert "-RideTimeOfDay=2" in s11_args
    assert "-RideWeather=1" in s11_args
    assert "-RideWorkout=Sweet" in s11_args
    assert bt.STEAM_BIKE_PROFILES["s11_harbor_workout"]["surface"] == "asphalt"

    # s12 Harbor lakefront is a 2-rider scene from the cockpit with the HUD, the pacer ahead and
    # to one side, with warm afternoon sun and NO headlight.
    s12_args = by_name["s12_harbor_peloton_eve"].extra_args
    assert "-RidePacer=1" in s12_args
    assert "-RideTimeOfDay=2" in s12_args
    assert "-RideSunPitch=16" in s12_args
    assert by_name["s12_harbor_peloton_eve"].hud is True
    assert "-RideView=1" in s12_args
    assert "-RidePacerOut=-80" in s12_args

    # s13 finale uses bright TimeOfDay=2 blue-to-gold sky and targets the relocated lighthouse.
    s13_args = by_name["s13_finale_lighthouse"].extra_args
    assert "-RideTimeOfDay=2" in s13_args
    assert f"-RideDrone={bt.STEAM_FINALE_DRONE}" in s13_args

    # Most shots (9/13) use the real in-game chase or cockpit camera rather than cinematic rails.
    ingame_cams = [
        s.name
        for s in bt.STEAM_SHOTS
        if not any(a.startswith(("-RideCine=", "-RideDrone=")) for a in s.extra_args)
    ]
    assert len(ingame_cams) >= 9, f"too many cinematic shots: only {len(ingame_cams)} in-game"


def test_steam_start_metres_table_and_overrides():
    bt = _load_module()
    ride_shots = [s for s in bt.STEAM_SHOTS if s.name != "s13_finale_lighthouse"]
    assert set(bt.STEAM_START_METRES) == {s.name for s in ride_shots}
    for s in ride_shots:
        expected = f"-RideStart={bt.STEAM_START_METRES[s.name]}"
        assert expected in s.extra_args

    parsed = bt.parse_start_overrides("s01_harbor_open=72710, s03_coast_turnout_hud=14500")
    assert parsed == {"s01_harbor_open": 72710, "s03_coast_turnout_hud": 14500}
    updated = bt.apply_start_overrides(bt.STEAM_SHOTS, parsed)
    by_name = {s.name: s for s in updated}
    assert "-RideStart=72710" in by_name["s01_harbor_open"].extra_args
    assert "-RideStart=14500" in by_name["s03_coast_turnout_hud"].extra_args
    # Original STEAM_SHOTS table is not mutated.
    assert "-RideStart=72680" in bt.STEAM_SHOTS[0].extra_args

    with pytest.raises(ValueError, match="Unknown shot"):
        bt.apply_start_overrides(bt.STEAM_SHOTS, {"no_such_shot": 1000})
    with pytest.raises(ValueError, match="drone shot"):
        bt.apply_start_overrides(bt.STEAM_SHOTS, {"s13_finale_lighthouse": 1000})


def test_open_quest_is_credited_and_not_in_git():
    # Open Quest is a Suno paid-plan track kept outside git (like Canopy Pause) and credited.
    assert not list(ROOT.rglob("*Open-Quest*"))
    assert not list(ROOT.rglob("*open_quest*"))
    sys.path.insert(0, str(ROOT / "scripts"))
    import audio_credits

    suno_entries = dict(audio_credits.SUNO)
    assert "trailer_open_quest" in suno_entries
    assert "Open Quest" in suno_entries["trailer_open_quest"]
    assert "paid plan" in suno_entries["trailer_open_quest"]

    credits_txt = (ROOT / "Veloverse/Content/Audio/CREDITS.txt").read_text(encoding="utf-8")
    assert "[trailer_open_quest]" in credits_txt and "Open Quest" in credits_txt
    suno_doc = (ROOT / "docs/audio/suno-tracks.md").read_text(encoding="utf-8")
    assert "Open Quest" in suno_doc and "Open-Quest.wav" in suno_doc
    store_facts = (ROOT / "steam-release/STORE-FACTS.md").read_text(encoding="utf-8")
    assert "trailer music" in store_facts.lower()


def test_steam_shots_have_no_spaces_or_bad_spots():
    bt = _load_module()
    assert bt.validate_shots(bt.STEAM_SHOTS) == []
    for s in bt.STEAM_SHOTS:
        for arg in s.extra_args:
            # A console command: one argv item to the game, never split by a shell.
            if not arg.startswith("-RideExec="):
                assert not any(ch.isspace() for ch in arg), f"{s.name}: {arg!r}"
            if arg.startswith("-RideStart="):
                m = float(arg.split("=", 1)[1])
                # Avoid the coast bend near tour metre 6190 reported on 25 Dec.
                assert abs(m - 6190.0) > 500.0, f"{s.name} too close to 6190 m: {m}"
            # Keep every shot away from face close-ups / front-facing views.
            assert not arg.startswith("-RideLookYaw="), f"{s.name} sets RideLookYaw"


def test_steam_shots_use_known_flag_pairs_and_batches():
    bt = _load_module()
    game = (ROOT / "Veloverse/Source/Veloverse/Private/RidePawn.cpp").read_text()
    table = re.search(r"Needs\[\]\[2\] = \{\n(.*?)\n\t\};", game, re.S).group(1)
    pairs = re.findall(r'\{TEXT\("([^"]+)"\), TEXT\("([^"]+)"\)\}', table)
    for s in bt.STEAM_SHOTS:
        flags = " ".join(s.extra_args)
        clip_children = (
            "RideClipStart=",
            "RideClipFrames=",
            "RideClipHud=",
            "RideCine=",
            "RideDrone=",
        )
        for child, parent in pairs:
            if child in clip_children:
                continue
            if child in flags:
                assert parent in flags, f"{s.name}: {child} requires {parent}"
    assert {s.batch for s in bt.STEAM_SHOTS} == {1, 2, 3, 4}


def test_steam_dry_run_exits_zero():
    proc = subprocess.run(
        [
            sys.executable,
            str(ROOT / "scripts/build_trailer.py"),
            "--steam",
            "--starts",
            "s03_coast_turnout_hud=14500",
            "--dry-run",
        ],
        capture_output=True,
        text=True,
        check=True,
    )
    assert "OK (0 validation issues)" in proc.stdout
    assert "49.87s" in proc.stdout
    assert "-RideStart=14500" in proc.stdout
    assert "Open-Quest.wav" in proc.stdout


def test_steam_4k_refilms_the_same_cut():
    def plan(*extra):
        cmd = [sys.executable, str(ROOT / "scripts/build_trailer.py"), "--steam", "--dry-run"]
        return subprocess.run([*cmd, *extra], capture_output=True, text=True, check=True).stdout

    hd, uhd = plan(), plan("--4k")
    assert "3840x2160, capture 30fps -> output 30fps" in uhd
    assert "veloverse_youtube_4k.mp4" in uhd
    assert "52000 kbps" in uhd
    assert "OK (0 validation issues)" in uhd

    def takes(out):
        return [line.split(" -game ")[1] for line in out.splitlines() if "cmd:" in line]

    def as_1080p(cmd):
        for old, new in (
            ("-resx=3840 -resy=2160", "-resx=1920 -resy=1080"),
            ("steam_4k", "steam_1080p"),
            (" -RideLakefrontLife=0", ""),
            (" -RideTraffic=0", ""),
        ):
            assert old in cmd
            cmd = cmd.replace(old, new)
        return cmd

    assert len(takes(uhd)) == 13
    assert [as_1080p(c) for c in takes(uhd)] == takes(hd)


def test_hero_dry_run_exits_zero():
    proc = subprocess.run(
        [sys.executable, str(ROOT / "scripts/build_trailer.py"), "--hero", "--dry-run"],
        capture_output=True,
        text=True,
        check=True,
    )
    assert "OK (0 validation issues)" in proc.stdout
    assert "20.40s" in proc.stdout


def test_build_capture_cmd_isolates_profile():
    bt = _load_module()
    shot = bt.hero_shots()[0]
    default_cmd = bt.build_capture_cmd(shot, 1920, 1080, 30, "/tmp/shot")
    assert default_cmd[0] == "bash"
    assert default_cmd[1].endswith("scripts/ue_env.sh")
    assert default_cmd[2:4] == ["--isolate", "--"]
    assert "--profile" not in default_cmd

    custom_cmd = bt.build_capture_cmd(shot, 1920, 1080, 30, "/tmp/shot", profile="/tmp/p.json")
    assert custom_cmd[2:6] == ["--isolate", "--profile", "/tmp/p.json", "--"]


def _pid_alive(pid: int) -> bool:
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    return True


def test_capture_timeout_stops_process_group_and_cleans_home(tmp_path, monkeypatch):
    bt = _load_module()
    home = tmp_path / "home"
    cache = tmp_path / "cache"
    ddc = tmp_path / "ddc"
    ue_dir = tmp_path / "ue"
    (home / ".config" / "Epic").mkdir(parents=True)
    cache.mkdir()
    ddc.mkdir()
    ue_dir.mkdir()
    pid_file = tmp_path / "pids"
    ready_file = tmp_path / "ready"
    stub = tmp_path / "stub.sh"
    stub.write_text(
        f"""#!/usr/bin/env bash
echo $$ >>{pid_file}
sleep 60 &
echo $! >>{pid_file}
echo ready >{ready_file}
wait
"""
    )
    stub.chmod(0o755)
    log_path = tmp_path / "capture.log"
    monkeypatch.setenv("HOME", str(home))
    monkeypatch.setenv("XDG_CACHE_HOME", str(cache))
    monkeypatch.setenv("UE_LocalDataCachePath", str(ddc))
    monkeypatch.setenv("OC_DDC_MIN_MB", "0")
    monkeypatch.setenv("OC_UE_DIR", str(ue_dir))

    cmd = ["bash", str(ROOT / "scripts/ue_env.sh"), "--isolate", "--", str(stub)]
    with pytest.raises(subprocess.TimeoutExpired):
        bt.run_capture_process(cmd, str(log_path), timeout=1.5, term_wait=3.0)

    assert ready_file.exists(), "stub never started"
    pids = [int(line) for line in pid_file.read_text().splitlines() if line.strip()]
    assert len(pids) == 2
    deadline = time.monotonic() + 2.0
    while any(_pid_alive(p) for p in pids) and time.monotonic() < deadline:
        time.sleep(0.05)
    assert not any(_pid_alive(p) for p in pids), f"leftover processes: {pids}"
    leftovers = list((cache / "veloverse" / "unreal").glob("home-*"))
    assert leftovers == [], f"leftover private homes: {leftovers}"


def test_steam_sound_assets_are_credited_and_no_coasting_while_pedalling():
    bt = _load_module()
    sys.path.insert(0, str(ROOT / "scripts"))
    import audio_credits

    credited = {name for src in audio_credits.FREESOUND for name, _ in src.cuts}
    credits_txt = (ROOT / "Veloverse/Content/Audio/CREDITS.txt").read_text(encoding="utf-8")
    for asset in bt.STEAM_SOUND_ASSETS:
        assert asset in credited, f"{asset} missing from audio_credits.FREESOUND"
        assert f"[{asset}]" in credits_txt, f"{asset} missing from CREDITS.txt"
    assert "bike_coast_loop.wav" not in bt.STEAM_SOUND_ASSETS

    # Every Steam shot has a surface/speed/pedalling profile, and only the drone has no bike.
    shot_names = [s.name for s in bt.STEAM_SHOTS]
    assert set(shot_names) == set(bt.STEAM_BIKE_PROFILES.keys())
    for name, prof in bt.STEAM_BIKE_PROFILES.items():
        if name == "s13_finale_lighthouse":
            assert prof["surface"] == "none"
            assert prof["pedaling"] is False
        else:
            assert prof["pedaling"] is True
            assert prof["speed_kmh"] > 0.0


def test_equal_power_fade_and_ducking_and_loudness_helpers():
    np = pytest.importorskip("numpy")
    pytest.importorskip("scipy")
    bt = _load_module()

    # Equal-power crossfade between two uncorrelated noise beds holds RMS constant (~0 dB dip).
    rng = np.random.default_rng(42)
    n = bt.TARGET_SR
    a = rng.standard_normal((n, 2)).astype(np.float32) * 0.1
    b = rng.standard_normal((n, 2)).astype(np.float32) * 0.1
    bt.equal_power_fade(a, fo_sec=1.0)
    bt.equal_power_fade(b, fi_sec=1.0)
    summed = a + b
    rms_mid = float(np.sqrt(np.mean(summed[n // 4 : 3 * n // 4] ** 2)))
    rms_ref = 0.1
    assert abs(20.0 * np.log10(rms_mid / rms_ref)) < 0.35

    # Loudness & true peak ceiling helper on a 2 s 1 kHz stereo tone.
    t = np.arange(2 * bt.TARGET_SR, dtype=np.float32) / bt.TARGET_SR
    tone = np.stack([np.sin(2.0 * np.pi * 1000.0 * t)] * 2, axis=1) * 0.98
    lufs, tp = bt.measure_lufs_and_true_peak(tone)
    assert -5.0 < lufs < 5.0
    assert tp > -1.0
    limited = bt.apply_true_peak_ceiling(tone, ceiling_dbfs=-1.8)
    _, tp_lim = bt.measure_lufs_and_true_peak(limited)
    assert tp_lim <= -1.75

    # Music ducking reduces gain more during loud music than during quiet music.
    quiet = tone[: bt.TARGET_SR] * 0.05
    loud = tone[: bt.TARGET_SR] * 0.50
    mus = np.concatenate([quiet, loud], axis=0)
    duck = bt.compute_music_duck_gain(mus, max_duck_db=4.5)
    loud_gain = float(np.mean(duck[bt.TARGET_SR + 12000 :]))
    quiet_gain = float(np.mean(duck[: bt.TARGET_SR - 12000]))
    assert loud_gain < quiet_gain


def test_steam_soundtrack_mastering_and_remux_sound(tmp_path, monkeypatch):
    np = pytest.importorskip("numpy")
    pytest.importorskip("scipy")
    import wave

    bt = _load_module()

    # Build synthetic stereo WAVs for every Steam audio asset + a 12 s test music track.
    aud_dir = tmp_path / "Audio"
    aud_dir.mkdir()
    rng = np.random.default_rng(7)
    sr = 44100

    def write_wav(path, x, rate=sr):
        pcm = np.clip(x * 32767.0, -32768.0, 32767.0).astype(np.int16)
        with wave.open(str(path), "wb") as wf:
            wf.setnchannels(2)
            wf.setsampwidth(2)
            wf.setframerate(rate)
            wf.writeframes(pcm.tobytes())

    for asset in bt.STEAM_SOUND_ASSETS:
        noise = rng.standard_normal((sr * 8, 2)).astype(np.float32) * 0.14
        write_wav(aud_dir / asset, noise)

    t = np.arange(bt.TARGET_SR * 14, dtype=np.float32) / bt.TARGET_SR
    mus = (
        0.18 * np.sin(2.0 * np.pi * 220.0 * t)
        + 0.12 * np.sin(2.0 * np.pi * 440.0 * t)
        + 0.05 * np.sin(2.0 * np.pi * 880.0 * t)
    )
    mus_path = tmp_path / "music.wav"
    write_wav(mus_path, np.stack([mus, mus], axis=1), rate=bt.TARGET_SR)

    monkeypatch.setattr(bt, "AUDIO_DIRS", (str(aud_dir),))
    # Use 3 representative Steam shots (12 s total) to keep the unit test fast.
    mini_shots = [
        bt.Shot("s01_harbor_open", 4.0, []),
        bt.Shot("s07_vael_tower_hud", 4.0, []),
        bt.Shot("s13_finale_lighthouse", 4.0, []),
    ]
    out_wav = tmp_path / "out.wav"
    sfx_wav = tmp_path / "sfx.wav"
    stats = bt.build_soundtrack(
        mini_shots,
        str(out_wav),
        music_path=str(mus_path),
        music_offset=0.1,
        sfx_out_wav=str(sfx_wav),
    )
    assert out_wav.exists() and sfx_wav.exists()
    assert stats is not None
    assert abs(stats["integrated_lufs"] - bt.STEAM_TARGET_LUFS) < 0.35
    assert stats["true_peak_dbfs"] < -1.5

    # Verify remux_sound invokes ffmpeg with -c:v copy and maps 0:v:0 + 1:a:0.
    in_mp4 = tmp_path / "in.mp4"
    out_mp4 = tmp_path / "out.mp4"
    in_mp4.write_bytes(b"fake-mp4")
    seen_cmds = []

    def fake_run(cmd, **kwargs):
        seen_cmds.append(cmd)
        out_mp4.write_bytes(b"remuxed-mp4")

    monkeypatch.setattr(bt.subprocess, "run", fake_run)
    fake_ff = tmp_path / "ffmpeg"
    fake_ff.write_text("#!/bin/sh\n")
    bt.remux_sound(
        mini_shots,
        str(in_mp4),
        str(out_mp4),
        str(mus_path),
        0.1,
        ffmpeg_bin=str(fake_ff),
    )
    assert len(seen_cmds) == 1
    cmd = seen_cmds[0]
    assert "-c:v" in cmd and cmd[cmd.index("-c:v") + 1] == "copy"
    assert "-map" in cmd and "0:v:0" in cmd and "1:a:0" in cmd
    assert str(out_mp4) == cmd[-1]


def test_sound_only_dry_run_exits_zero(tmp_path):
    dummy = tmp_path / "existing.mp4"
    dummy.write_bytes(b"")
    proc = subprocess.run(
        [
            sys.executable,
            str(ROOT / "scripts/build_trailer.py"),
            "--steam",
            "--sound-only",
            str(dummy),
            "--out-mp4",
            str(tmp_path / "v2.mp4"),
            "--dry-run",
        ],
        capture_output=True,
        text=True,
        check=True,
    )
    assert "Sound-only remux" in proc.stdout
    assert "OK (0 validation issues)" in proc.stdout


def test_story_and_title_cards_keep_lower_frame_clear(tmp_path):
    np = pytest.importorskip("numpy")
    pil = pytest.importorskip("PIL.Image")
    bt = _load_module()

    card_png = tmp_path / "story.png"
    bt.make_story_card("Sun, rain and snow.", "upper", 1920, 1080, str(card_png))
    card = np.asarray(pil.open(card_png))
    assert card.shape == (1080, 1920, 4)
    # Upper caption renders opaque text near y=0.24 while leaving the bottom half clear.
    assert card[220:360, :, 3].max() == 255
    assert card[600:, :, 3].max() == 0

    title_png = tmp_path / "title.png"
    bt.make_title_card(1920, 1080, str(title_png))
    title = np.asarray(pil.open(title_png))
    assert title.shape == (1080, 1920, 4)
    # Title card sits in the upper sky and leaves the lower horizon/lighthouse 100% transparent.
    assert title[100:380, :, 3].max() == 255
    assert title[540:, :, 3].max() == 0
