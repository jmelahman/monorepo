"""Tests for Inner Sound (v2.1) preview packaging config and script options."""

from __future__ import annotations

import os
import pathlib
import shlex
import subprocess
import sys

import pytest

SCRIPTS = pathlib.Path(__file__).resolve().parent
REPO = SCRIPTS.parent
REAL_DEFAULT_GAME_INI = REPO / "Veloverse" / "Config" / "DefaultGame.ini"

sys.path.insert(0, str(SCRIPTS))
import make_sound_field  # noqa: E402
import preview_game_ini  # noqa: E402


def _make_world_fixture(ue: pathlib.Path) -> tuple[pathlib.Path, pathlib.Path]:
    src = ue / "world_gen" / "ride_hub"
    src.mkdir(parents=True)
    (src / "height.r16").write_bytes(b"\x00\x00" * 4)
    (src / "canopy.png").write_bytes(b"png")
    (src / "info.json").write_text("{}", encoding="utf-8")
    field = ue / "Veloverse" / "Content" / "Audio" / "sound_field.bin"
    field.parent.mkdir(parents=True)
    field.write_bytes(make_sound_field.MAGIC + b"\x00" * 16)
    make_sound_field.record_stamp(src, field)
    return src, field


def _add_inner_sound_files(proj: pathlib.Path) -> None:
    for rel in (
        "Content/World_v2/L_World_v2.umap",
        "Content/World_v2/Ride/DA_RideTrack.uasset",
        "Content/Menu/inner_sound.json",
        "Content/Menu/inner_sound.jpg",
    ):
        fp = proj / rel
        fp.parent.mkdir(parents=True, exist_ok=True)
        fp.write_bytes(b"data")


def _make_stub_engine(
    root: pathlib.Path, marker: pathlib.Path, captured_ini: pathlib.Path
) -> pathlib.Path:
    engine = root / "engine"
    uat = engine / "Engine" / "Build" / "BatchFiles" / "RunUAT.sh"
    uat.parent.mkdir(parents=True)
    uat.write_text(
        "#!/usr/bin/env bash\n"
        f": > {shlex.quote(str(marker))}\n"
        'for arg in "$@"; do\n'
        '  case "$arg" in\n'
        "    -project=*) proj=${arg#-project=}; proj=${proj%/Veloverse.uproject}; "
        f'cp "$proj/Config/DefaultGame.ini" {shlex.quote(str(captured_ini))} ;;\n'
        "  esac\n"
        "done\n"
        "echo BUILD SUCCESSFUL\n",
        encoding="utf-8",
    )
    uat.chmod(0o755)
    return engine


def test_preview_game_ini_real_config_roundtrip():
    base = REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8")
    ok, missing = preview_game_ini.is_preview_ini(base)
    assert not ok
    assert missing

    updated = preview_game_ini.apply_preview_ini(base)
    ok_after, missing_after = preview_game_ini.is_preview_ini(updated)
    assert ok_after, missing_after

    # Preserves normal release entries unchanged.
    assert '+MapsToCook=(FilePath="/Game/World/L_World")' in updated
    assert '+MapsToCook=(FilePath="/Game/CentralPark/L_CentralPark")' in updated
    assert 'PrimaryAssetId="Map:/Game/World/L_World",Rules=(Priority=-1,ChunkId=1,' in updated
    assert (
        'PrimaryAssetId="Map:/Game/CentralPark/L_CentralPark",Rules=(Priority=-1,ChunkId=10,'
        in updated
    )
    assert "[Veloverse.InnerSound]" in updated

    # Adds only Inner Sound cook, chunk 11, scan dir and preview flag.
    assert '+DirectoriesToAlwaysCook=(Path="/Game/World_v2/Ride")' in updated
    assert '+MapsToCook=(FilePath="/Game/World_v2/L_World_v2")' in updated
    expected_dirs = (
        'Directories=((Path="/Game/World"),(Path="/Game/CentralPark"),(Path="/Game/World_v2"))'
    )
    assert expected_dirs in updated
    expected_chunk = (
        'PrimaryAssetId="Map:/Game/World_v2/L_World_v2",'
        "Rules=(Priority=-1,ChunkId=11,bApplyRecursively=True,CookRule=Unknown)"
    )
    assert expected_chunk in updated
    assert "[Veloverse.Preview]\n" in updated
    assert "bInnerSound=True" in updated

    # Idempotent.
    assert preview_game_ini.apply_preview_ini(updated) == updated


def test_preview_game_ini_refuses_symlinks_and_missing_sections(tmp_path):
    target = tmp_path / "real.ini"
    target.write_text(REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8"), encoding="utf-8")
    link = tmp_path / "DefaultGame.ini"
    link.symlink_to(target)

    res = subprocess.run(
        [sys.executable, str(SCRIPTS / "preview_game_ini.py"), "--write", str(link)],
        capture_output=True,
        text=True,
    )
    assert res.returncode != 0
    assert "symlink" in res.stderr
    assert not preview_game_ini.is_preview_ini(target.read_text(encoding="utf-8"))[0]

    with pytest.raises(ValueError, match="missing required section"):
        preview_game_ini.apply_preview_ini("[Other]\nFoo=1\n")


def test_package_sh_dry_run_and_normal_vs_preview(tmp_path):
    ue = tmp_path / "ue"
    proj = ue / "Veloverse"
    src, _ = _make_world_fixture(ue)
    (proj / "Source").mkdir(parents=True, exist_ok=True)
    (proj / "Veloverse.uproject").write_text("{}", encoding="utf-8")
    (proj / "Config").mkdir(parents=True, exist_ok=True)
    tracked_ini = tmp_path / "tracked_DefaultGame.ini"
    base_text = REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8")
    tracked_ini.write_text(base_text, encoding="utf-8")
    (proj / "Config" / "DefaultGame.ini").symlink_to(tracked_ini)
    _add_inner_sound_files(proj)

    marker = tmp_path / "uat_ran"
    captured_ini = tmp_path / "captured.ini"
    engine = _make_stub_engine(tmp_path, marker, captured_ini)
    ddc = tmp_path / "ddc"
    ddc.mkdir()
    home = tmp_path / "home"
    (home / ".config" / "Epic").mkdir(parents=True)
    out_dir = ue / "out" / "package"
    out_dir.mkdir(parents=True)
    (out_dir / "keep").write_text("existing", encoding="utf-8")

    base_env = {
        **os.environ,
        "HOME": str(home),
        "UE_ROOT": str(engine),
        "OC_UE_DIR": str(ue),
        "OC_SRC": str(src),
        "OC_PKG_OUT": str(out_dir),
        "OC_PKG_LOG": str(tmp_path / "package.log"),
        "UE_LocalDataCachePath": str(ddc),
        "OC_DDC_MIN_MB": "0",
    }

    # Normal dry run prints full command and no preview diff.
    dry_normal = subprocess.run(
        ["bash", str(SCRIPTS / "package.sh")],
        env={**base_env, "OC_DRY_RUN": "1"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert dry_normal.returncode == 0, dry_normal.stdout + dry_normal.stderr
    assert "OC_PKG_INNER_SOUND=0" in dry_normal.stdout
    assert "RunUAT.sh BuildCookRun" in dry_normal.stdout
    assert "L_World_v2" not in dry_normal.stdout
    assert not marker.exists()
    assert (out_dir / "keep").exists()

    # Preview dry run prints command and DefaultGame.ini diff without touching tracked file.
    dry_preview = subprocess.run(
        ["bash", str(SCRIPTS / "package.sh")],
        env={**base_env, "OC_DRY_RUN": "1", "OC_PKG_INNER_SOUND": "1"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert dry_preview.returncode == 0, dry_preview.stdout + dry_preview.stderr
    assert "OC_PKG_INNER_SOUND=1" in dry_preview.stdout
    assert "RunUAT.sh BuildCookRun" in dry_preview.stdout
    assert "/Game/World_v2/L_World_v2" in dry_preview.stdout
    assert "ChunkId=11" in dry_preview.stdout
    assert "bInnerSound=True" in dry_preview.stdout
    assert tracked_ini.read_text(encoding="utf-8") == base_text
    assert not marker.exists()

    # Direct package.sh with OC_PKG_INNER_SOUND=1 refuses unpatched DefaultGame.ini.
    refused = subprocess.run(
        ["bash", str(SCRIPTS / "package.sh")],
        env={**base_env, "OC_PKG_INNER_SOUND": "1"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert refused.returncode != 0
    assert "package_snapshot.sh" in refused.stderr
    assert tracked_ini.read_text(encoding="utf-8") == base_text
    assert not marker.exists()
    assert (out_dir / "keep").exists()

    # Invalid value rejected.
    bad = subprocess.run(
        ["bash", str(SCRIPTS / "package.sh")],
        env={**base_env, "OC_PKG_INNER_SOUND": "maybe"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert bad.returncode == 2


def test_package_snapshot_patches_only_snapshot_copy(tmp_path):
    ue = tmp_path / "ue"
    proj = ue / "Veloverse"
    src, _ = _make_world_fixture(ue)
    (proj / "Source").mkdir(parents=True, exist_ok=True)
    (proj / "Veloverse.uproject").write_text("{}", encoding="utf-8")
    (proj / "Config").mkdir(parents=True, exist_ok=True)
    (proj / "Config" / "DefaultGame.ini").symlink_to(REAL_DEFAULT_GAME_INI)
    _add_inner_sound_files(proj)

    marker = tmp_path / "uat_ran"
    captured_ini = tmp_path / "captured.ini"
    engine = _make_stub_engine(tmp_path, marker, captured_ini)
    ddc = tmp_path / "ddc"
    ddc.mkdir()
    home = tmp_path / "home"
    (home / ".config" / "Epic").mkdir(parents=True)

    env = {
        **os.environ,
        "HOME": str(home),
        "UE_ROOT": str(engine),
        "OC_UE_DIR": str(ue),
        "OC_SRC": str(src),
        "OC_PKG_NAME": "preview_test",
        "OC_SNAP_LINK": "1",
        "OC_SNAP_ONLY": "1",
        "OC_PKG_INNER_SOUND": "1",
        "UE_LocalDataCachePath": str(ddc),
        "OC_DDC_MIN_MB": "0",
    }
    base_text = REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8")

    # Missing required Inner Sound asset fails before building.
    missing_jpg = proj / "Content" / "Menu" / "inner_sound.jpg"
    missing_jpg.unlink()
    miss = subprocess.run(
        ["bash", str(SCRIPTS / "package_snapshot.sh")],
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert miss.returncode != 0
    assert "inner_sound.jpg" in miss.stderr
    assert REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8") == base_text

    # Restore and run snapshot-only preview; snapshot copy gets preview ini, repo stays untouched.
    missing_jpg.write_bytes(b"data")
    ok = subprocess.run(
        ["bash", str(SCRIPTS / "package_snapshot.sh")],
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert ok.returncode == 0, ok.stdout + ok.stderr
    snap_ini = ue / "snap" / "preview_test" / "Veloverse" / "Config" / "DefaultGame.ini"
    assert not snap_ini.is_symlink()
    assert preview_game_ini.is_preview_ini(snap_ini.read_text(encoding="utf-8"))[0]
    assert REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8") == base_text

    # Normal snapshot leaves DefaultGame.ini unchanged.
    normal_env = {**env, "OC_PKG_NAME": "normal_test", "OC_PKG_INNER_SOUND": "0"}
    ok_norm = subprocess.run(
        ["bash", str(SCRIPTS / "package_snapshot.sh")],
        env=normal_env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert ok_norm.returncode == 0, ok_norm.stdout + ok_norm.stderr
    norm_ini = ue / "snap" / "normal_test" / "Veloverse" / "Config" / "DefaultGame.ini"
    assert norm_ini.read_text(encoding="utf-8") == base_text
    assert not preview_game_ini.is_preview_ini(norm_ini.read_text(encoding="utf-8"))[0]
