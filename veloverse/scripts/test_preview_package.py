"""Tests for Inner Sound (v2.1) preview packaging config and script options."""

from __future__ import annotations

import os
import pathlib
import re
import shlex
import subprocess
import sys

import pytest

SCRIPTS = pathlib.Path(__file__).resolve().parent
REPO = SCRIPTS.parent
REAL_DEFAULT_GAME_INI = REPO / "Veloverse" / "Config" / "DefaultGame.ini"
REAL_INNER_SOUND_HEADER = (
    REPO / "Veloverse" / "Source" / "Veloverse" / "Public" / "InnerSoundAudio.h"
)
REAL_MAP_DEF_HEADER = REPO / "Veloverse" / "Source" / "Veloverse" / "Public" / "MapDef.h"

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


def _inner_sound_audio_files() -> tuple[str, list[str]]:
    mapdef = REAL_MAP_DEF_HEADER.read_text(encoding="utf-8")
    entry = re.search(r'"inner_sound",(.*?)^\s*\},?$', mapdef, re.S | re.M)
    assert entry, "missing inner_sound entry in MapDef.h"
    field_match = re.search(r'"([^"]+\.bin)"', entry.group(1))
    assert field_match, "missing SoundField .bin in MapDef.h inner_sound entry"
    field = field_match.group(1)
    audio_dir = field.rsplit("/", 1)[0]

    hdr = REAL_INNER_SOUND_HEADER.read_text(encoding="utf-8")
    loops_block = re.search(r"Loops\{\{(.*?)\}\};", hdr, re.S)
    calls_block = re.search(r"CallNames\{(.*?)\};", hdr, re.S)
    assert loops_block and calls_block, "missing Loops or CallNames in InnerSoundAudio.h"
    loops = re.findall(r'\{"([A-Za-z0-9_]+)"', loops_block.group(1))
    calls = re.findall(r'"([A-Za-z0-9_]+)"', calls_block.group(1))
    stems = [*loops, *calls]
    assert stems and len(stems) == len(set(stems))
    return field, [f"{audio_dir}/{stem}.wav" for stem in stems]


def _add_inner_sound_files(proj: pathlib.Path) -> tuple[str, list[str]]:
    field, recordings = _inner_sound_audio_files()
    for rel in (
        "Content/World_v2/L_World_v2.umap",
        "Content/World_v2/Ride/DA_RideTrack.uasset",
        "Content/Menu/inner_sound.json",
        "Content/Menu/inner_sound.jpg",
        f"Content/{field}",
        *(f"Content/{rec}" for rec in recordings),
    ):
        fp = proj / rel
        fp.parent.mkdir(parents=True, exist_ok=True)
        fp.write_bytes(b"data")
    return field, recordings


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
    field, recordings = _add_inner_sound_files(proj)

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

    # Missing Inner Sound field or recording fails package.sh even on dry run.
    field_path = proj / "Content" / field
    field_path.unlink()
    miss_field = subprocess.run(
        ["bash", str(SCRIPTS / "package.sh")],
        env={**base_env, "OC_DRY_RUN": "1", "OC_PKG_INNER_SOUND": "1"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert miss_field.returncode != 0
    assert "inner_sound_field.bin" in miss_field.stderr

    # Normal dry run still succeeds without Inner Sound audio.
    dry_no_audio = subprocess.run(
        ["bash", str(SCRIPTS / "package.sh")],
        env={**base_env, "OC_DRY_RUN": "1"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert dry_no_audio.returncode == 0, dry_no_audio.stdout + dry_no_audio.stderr

    field_path.write_bytes(b"data")
    for missing_rel in (recordings[0], recordings[-1]):
        rec_path = proj / "Content" / missing_rel
        rec_path.unlink()
        miss_rec = subprocess.run(
            ["bash", str(SCRIPTS / "package.sh")],
            env={**base_env, "OC_DRY_RUN": "1", "OC_PKG_INNER_SOUND": "1"},
            capture_output=True,
            text=True,
            timeout=30,
        )
        assert miss_rec.returncode != 0
        assert pathlib.Path(missing_rel).name in miss_rec.stderr
        rec_path.write_bytes(b"data")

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
    field, recordings = _add_inner_sound_files(proj)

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
    field_path = proj / "Content" / field
    field_path.unlink()
    miss_field = subprocess.run(
        ["bash", str(SCRIPTS / "package_snapshot.sh")],
        env={**env, "OC_PKG_NAME": "preview_miss_field"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert miss_field.returncode != 0
    assert "inner_sound_field.bin" in miss_field.stderr
    assert REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8") == base_text
    field_path.write_bytes(b"data")

    rec_path = proj / "Content" / recordings[0]
    rec_path.unlink()
    miss_rec = subprocess.run(
        ["bash", str(SCRIPTS / "package_snapshot.sh")],
        env={**env, "OC_PKG_NAME": "preview_miss_rec"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert miss_rec.returncode != 0
    assert pathlib.Path(recordings[0]).name in miss_rec.stderr
    assert REAL_DEFAULT_GAME_INI.read_text(encoding="utf-8") == base_text

    # Normal snapshot still succeeds without Inner Sound audio.
    norm_no_audio = subprocess.run(
        ["bash", str(SCRIPTS / "package_snapshot.sh")],
        env={**env, "OC_PKG_NAME": "normal_no_audio", "OC_PKG_INNER_SOUND": "0"},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert norm_no_audio.returncode == 0, norm_no_audio.stdout + norm_no_audio.stderr
    rec_path.write_bytes(b"data")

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


def test_inner_sound_audio_helper_matches_headers():
    field, recordings = _inner_sound_audio_files()
    assert field == "Audio/inner_sound_field.bin"
    assert len(recordings) == 28
    out = subprocess.run(
        ["bash", str(SCRIPTS / "inner_sound_audio.sh"), "files"],
        capture_output=True,
        text=True,
        check=True,
        timeout=15,
    )
    assert out.stdout.splitlines() == [field, *recordings]
