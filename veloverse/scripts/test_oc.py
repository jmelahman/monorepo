"""Tests for oc.py's pure parts: python3 -m pytest scripts/test_oc.py (or run it directly)."""

import importlib.util
import os
import pathlib
import tempfile
from unittest.mock import patch

import ue_config

spec = importlib.util.spec_from_file_location(
    "oc", os.path.join(os.path.dirname(__file__), "oc.py")
)
oc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(oc)


def test_parse_tint():
    assert oc.parse_tint("Dirt=0.58,0.6,0.63") == ("Dirt", [0.58, 0.6, 0.63])
    assert oc.parse_tint("Rock mix=1,1,1")[0] == "Rock mix"
    for bad in ("Dirt", "Dirt=1,2", "=1,2,3", "Dirt=a,b,c"):
        try:
            oc.parse_tint(bad)
        except ValueError:
            continue
        raise AssertionError(bad)


def test_clean_log_drops_nuls_and_false_crash_matches():
    raw = b"ok\0 line\nr.GPUCrashDebugging=1\nbad \xff byte\nFatal error: x\n"
    lines = oc.clean_log(raw)
    assert lines[0] == "ok line"
    assert not any("GPUCrash" in ln for ln in lines)
    assert oc.crash_lines(lines) == ["Fatal error: x"]


def test_job_status():
    names = {"1_a.json", "2_b.running", "3_c.done", "4_d.failed", "5_e.crashed"}
    got = [oc.job_status(names, f"{i}_{c}") for i, c in enumerate("abcde", 1)]
    assert got == ["queued", "running", "done", "failed", "crashed"]
    assert oc.job_status(names, "9_z") is None


def test_only_needs_the_dress_stage():
    # A full build with --only would start a fresh level and dress only part of it.
    for argv in (
        ["build-level", "--only", "trees"],
        ["build-level", "--stage", "ground", "--only", "x"],
    ):
        try:
            oc.main(argv)
        except SystemExit as e:
            assert e.code == 2
        else:
            raise AssertionError(argv)


def test_stale_maps():
    tmp_path = pathlib.Path(tempfile.mkdtemp())
    src, assets = tmp_path / "src", tmp_path / "assets"
    src.mkdir()
    assets.mkdir()
    for name in ("road_fine", "road_town", "canopy"):
        (assets / f"{name}.uasset").write_text("")
        (src / f"{name}.png").write_text("")
    os.utime(src / "road_fine.png", (2e9, 2e9))  # edited after its import
    os.utime(src / "road_town.png", (1e9, 1e9))
    os.utime(src / "canopy.png", (2e9, 2e9))  # no material reads it
    (src / "road_dist.png").write_text("")  # never imported
    assert oc.stale_maps(str(src), str(assets)) == ["road_dist", "road_fine"]


def test_test_level_targets():
    tmp = pathlib.Path(tempfile.mkdtemp())
    src, level, stills = oc.test_target("snow", root=str(tmp), stills=str(tmp / "out"))
    assert src == str(tmp / "snow")
    assert level == "/Game/World/L_Test_Snow"
    assert stills == str(tmp / "out")
    try:
        oc.test_target("lava")
    except ValueError as e:
        assert "unknown test level" in str(e)
    else:
        raise AssertionError("lava")
    saved = {k: os.environ.get(k) for k in (*oc.LEVEL_ENV, "OC_TEST_STILLS", "OC_TEST_ROOT")}
    try:
        os.environ["OC_TEST_ROOT"] = str(tmp)
        os.environ["OC_SRC"] = "x"
        os.environ["OC_LEVEL"] = "/Game/World/L_World"
        os.environ["OC_STILLS"] = "x"
        os.environ["OC_PATH"] = "road"
        (tmp / "snow").mkdir()
        try:
            oc.use_test_level("snow")
        except ValueError as e:
            assert "no test source" in str(e)
        else:
            raise AssertionError("missing info.json accepted")
        (tmp / "snow" / "info.json").write_text("{}")
        os.environ["OC_TEST_STILLS"] = ""
        got = oc.use_test_level("snow", out=str(tmp / "stills"))
        assert got == (str(tmp / "snow"), str(tmp / "stills"))
        assert os.environ["OC_SRC"] == str(tmp / "snow")
        assert os.environ["OC_LEVEL"] == "/Game/World/L_Test_Snow"
        assert os.environ["OC_STILLS"] == str(tmp / "stills")
        assert "OC_PATH" not in os.environ
    finally:
        for k, v in saved.items():
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v


def test_ground_backup_restores_a_deleted_ground():
    tmp = pathlib.Path(tempfile.mkdtemp())
    content, backup = tmp / "Content", tmp / "backup"
    files = oc.ground_files("/Game/World/L_World", str(content))
    assert files == [
        f"{content}/World/M_WorldGround.uasset",
        f"{content}/World/MI_WorldGround.uasset",
    ]
    assert oc.ground_files("/Game/Climb/L_Hero", "/C")[0] == "/C/Climb/M_ClimbGround.uasset"
    (content / "World").mkdir(parents=True)
    for f in files:
        pathlib.Path(f).write_text("old")
    oc.backup_ground(files, str(backup))
    os.remove(files[0])  # deleted, then the editor crashed
    pathlib.Path(files[1]).write_text("new")  # saved again
    assert oc.restore_ground(files, str(backup)) == ["M_WorldGround.uasset"]
    assert [pathlib.Path(f).read_text() for f in files] == ["old", "new"]


def test_biome_tables_are_tables():
    # biomes.apply lays each preset's tables over oc_climb's globals with .update(): a global
    # of the same name that isn't a dict failed every op on load (CANOPY, g7e).
    import ast

    here = os.path.dirname(__file__)
    spec = importlib.util.spec_from_file_location("biomes", os.path.join(here, "biomes.py"))
    biomes = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(biomes)
    with open(os.path.join(here, "oc_climb.py")) as f:
        tree = ast.parse(f.read())
    for node in tree.body:
        if isinstance(node, ast.Assign):
            for target in node.targets:
                if isinstance(target, ast.Name) and target.id in biomes.LAID_OVER:
                    assert isinstance(node.value, ast.Dict), target.id


def test_unreal_home_keeps_writable_or_creatable_epic_config():
    with tempfile.TemporaryDirectory() as tmp:
        home = pathlib.Path(tmp)
        cache = home / "cache"
        assert ue_config.prepare_unreal_home(home, cache) is None
        (home / ".config" / "Epic").mkdir(parents=True)
        assert ue_config.prepare_unreal_home(home, cache) is None
        assert not cache.exists()


def test_unreal_home_seeds_private_copy_without_caches_or_links():
    with tempfile.TemporaryDirectory() as tmp:
        home = pathlib.Path(tmp)
        epic = home / ".config" / "Epic"
        common = epic / "UnrealEngine" / "Common"
        common.mkdir(parents=True)
        original = common / "settings.ini"
        original.write_text("original")
        original.chmod(0o444)
        for cache_name in ("DerivedDataCache", "Zen"):
            (common / cache_name).mkdir()
            (common / cache_name / "payload").touch()
        (common / "linked.ini").symlink_to(original)

        cache = home / "cache"
        with patch.object(ue_config.os, "access", return_value=False) as access:
            first = ue_config.prepare_unreal_home(home, cache)
            second = ue_config.prepare_unreal_home(home, cache)
        access.assert_called_with(epic, os.W_OK | os.X_OK)
        assert first.parent == cache / "veloverse" / "unreal"
        assert first != second
        assert first.stat().st_mode & 0o777 == 0o700
        copied = first / ".config" / "Epic" / "UnrealEngine" / "Common"
        assert sorted(path.name for path in copied.iterdir()) == ["settings.ini"]
        assert (copied / "settings.ini").read_text() == "original"
        (copied / "settings.ini").write_text("changed")
        assert original.read_text() == "original"
        assert (second / ".config/Epic/UnrealEngine/Common/settings.ini").read_text() == "original"


def test_unreal_home_creates_epic_when_parent_is_read_only():
    with tempfile.TemporaryDirectory() as tmp:
        home = pathlib.Path(tmp)
        config = home / ".config"
        config.mkdir()
        with patch.object(ue_config.os, "access", return_value=False) as access:
            scratch = ue_config.prepare_unreal_home(home, home / "cache")
        access.assert_called_once_with(config, os.W_OK | os.X_OK)
        assert (scratch / ".config" / "Epic").is_dir()
        assert not (config / "Epic").exists()


if __name__ == "__main__":
    for name, fn in list(globals().items()):
        if name.startswith("test_"):
            fn()
    print("ok")
