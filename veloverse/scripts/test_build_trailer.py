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
    assert abs(total - 60.0) < 1e-6

    # Every cut lands on a half-bar boundary (1.25 s at 96 BPM).
    for cut in bt.STEAM_CUTS:
        half_bars = cut / (bt.STEAM_BAR / 2.0)
        assert abs(half_bars - round(half_bars)) < 1e-6, f"cut {cut} off half-bar"

    # Most shots show real gameplay with the HUD visible (10/13 = 79.2%).
    hud_sec = sum(s.seconds for s in shots if s.hud)
    assert hud_sec / total >= 0.75

    # Approved captions and end card subtitle.
    by_name = {s.name: s for s in shots}
    assert bt.STEAM_SUBTITLE == "Open-world indoor cycling"
    assert by_name["s01_harbor_open"].story_text == "Ride a whole world from home."
    assert by_name["s02_vael_bridge_pack"].story_text == "Five regions. One open road."
    assert by_name["s08_frostholm_snow"].story_text == "Sun, rain and snow."
    assert not re.search(r"\bnight\b", (ROOT / "steam-release/trailer/SHOTS.md").read_text(), re.I)
    assert not re.search(
        r"five islands", (ROOT / "steam-release/trailer/SHOTS.md").read_text(), re.I
    )
    assert "dusk" not in " ".join(s.name for s in shots)

    # All five named regions (plus the coast) are represented.
    regions = {s.island for s in shots}
    assert {"Harbor", "The Coast", "Greenwood", "Vael", "Frostholm", "The Moor"} <= regions


def test_steam_first_ten_seconds_work_muted():
    bt = _load_module()
    opening = [s for s in bt.STEAM_SHOTS if s.name in ("s01_harbor_open", "s02_vael_bridge_pack")]
    assert sum(s.seconds for s in opening) == 10.0
    assert opening[0].hud is True
    assert opening[1].hud is True
    assert opening[0].fade_in == 0.0
    assert all(s.story_text for s in opening)


def test_steam_shots_have_no_spaces_or_bad_spots():
    bt = _load_module()
    assert bt.validate_shots(bt.STEAM_SHOTS) == []
    for s in bt.STEAM_SHOTS:
        for arg in s.extra_args:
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
        [sys.executable, str(ROOT / "scripts/build_trailer.py"), "--steam", "--dry-run"],
        capture_output=True,
        text=True,
        check=True,
    )
    assert "OK (0 validation issues)" in proc.stdout
    assert "60.00s" in proc.stdout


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
