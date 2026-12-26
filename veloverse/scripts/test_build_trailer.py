"""Engine-free checks for the v1.1 Steam gameplay trailer shot list and dry run."""

from __future__ import annotations

import importlib.util
import pathlib
import re
import subprocess
import sys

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
