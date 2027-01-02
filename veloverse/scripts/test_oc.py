"""Tests for oc.py's pure parts: python3 -m pytest scripts/test_oc.py (or run it directly)."""

import contextlib
import importlib.util
import io
import json
import os
import pathlib
import re
import shlex
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid
from types import SimpleNamespace
from unittest.mock import MagicMock, patch

import bike_paint
import library_stamp
import make_sound_field
import pytest
import route_regions
import ue_config
import vulkan_recovery

spec = importlib.util.spec_from_file_location(
    "oc", os.path.join(os.path.dirname(__file__), "oc.py")
)
oc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(oc)


def test_rider_shapes_paint_matches_the_colorways():
    header = (
        pathlib.Path(__file__).parent.parent / "Veloverse/Source/Veloverse/Public/RiderShapes.h"
    ).read_text()
    bikes = re.findall(
        r'\{"(\w+)", "[^"]+", "(/Game/Rider/[\w/]+)", \{[^}]*\},\s*\{([^}]*)\}', header
    )
    assert len(bikes) == 8
    for key, folder, paint in bikes:
        shape, name = key.split("_")
        frame = tuple(float(v) for v in paint.split(","))
        assert frame == bike_paint.colorways()[shape][name][0], key
        assert bike_paint.paint_of(folder) == bike_paint.colorways()[shape][name], key


def test_bike_paint_maps_variant_folders():
    names = "Road_Coral Endurance_Jade Endurance_Pearl Gravel_Ochre Gravel_Sage TT_Ion TT_Orchid"
    table = bike_paint.colorways()
    pairs = {bike_paint.paint_of(f"/Game/Rider/Bikes/{n}") for n in names.split()}
    every = {pair for shape in table.values() for pair in shape.values()}
    assert pairs == every - {table["road"]["midnight"]}
    assert len(pairs) == 7
    for bad in ("Bikes/Road_Gold", "Bikes/Road_Midnight", "Bikes/Coral", "Other/Road_Coral"):
        try:
            bike_paint.paint_of(f"/Game/Rider/{bad}")
        except RuntimeError:
            continue
        raise AssertionError(bad)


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
    with (
        tempfile.TemporaryDirectory() as scratch_root,
        patch.dict(os.environ, {"OC_SCRATCH_ROOT": scratch_root}),
    ):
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


def test_scratch_root_falls_back_to_the_host_cache():
    with tempfile.TemporaryDirectory() as tmp:
        base = pathlib.Path(tmp)
        workspace = base / "workspace" / "ue"
        home = base / "home"
        env = {"HOME": str(home)}
        with patch.object(oc.scratch, "WORKSPACE_UE", str(workspace)):
            assert oc.scratch_root(env) == str(home / ".cache" / "veloverse" / "scratch")
            legacy = home / ".cache" / "opencycle"
            legacy.mkdir(parents=True)
            assert oc.scratch_root(env) == str(legacy / "scratch")
            workspace.mkdir(parents=True)
            assert oc.scratch_root(env) == str(workspace / "scratch")
            assert oc.scratch_root({**env, "OC_SCRATCH_ROOT": tmp}) == tmp


def test_scratch_paths_are_keyed_by_ticket_and_respect_overrides():
    with tempfile.TemporaryDirectory() as tmp:
        base = pathlib.Path(tmp)
        env = {"OC_SCRATCH_ROOT": str(base / "shared"), "OC_SCRATCH_TICKET": "Ticket #1086"}
        assert oc.scratch_root(env) == str(base / "shared")
        assert oc.scratch_ticket(env) == "Ticket-1086"
        assert oc.scratch_path("stills", environ=env) == str(
            base / "shared" / "Ticket-1086" / "stills"
        )
        assert oc.scratch_path("test_stills", "snow", environ=env) == str(
            base / "shared" / "Ticket-1086" / "test_stills" / "snow"
        )
        try:
            oc.scratch_path("..", "outside", environ=env)
        except ValueError:
            pass
        else:
            raise AssertionError("scratch path escaped its ticket directory")
        # The default is outside the checkout, and OC_STILLS/explicit paths still win.
        repo = pathlib.Path(__file__).resolve().parents[1]
        assert not oc.scratch_root({}).startswith(str(repo))
        assert oc.stills_dir(environ=env) == str(base / "shared" / "Ticket-1086" / "stills")
        explicit_env = {**env, "OC_STILLS": str(base / "review" / "v1")}
        assert oc.stills_dir(environ=explicit_env) == str(base / "review" / "v1")
        assert oc.stills_dir("relative", environ=env) == os.path.abspath("relative")
        # build-test / render-test default stills resolve under the shared scratch ticket.
        saved = {
            k: os.environ.get(k)
            for k in ("OC_SCRATCH_ROOT", "OC_SCRATCH_TICKET", "OC_TEST_STILLS", "OC_TEST_ROOT")
        }
        try:
            os.environ["OC_SCRATCH_ROOT"] = str(base / "shared")
            os.environ["OC_SCRATCH_TICKET"] = "1086"
            os.environ["OC_TEST_STILLS"] = ""
            os.environ["OC_TEST_ROOT"] = str(base / "src")
            _src, level, stills = oc.test_target("snow")
            assert level == "/Game/World/L_Test_Snow"
            assert stills == str(base / "shared" / "1086" / "test_stills" / "snow")
            _src, _level, stills = oc.test_target("snow", stills=str(base / "out"))
            assert stills == str(base / "out")
            os.environ["OC_TEST_STILLS"] = str(base / "override")
            _src, _level, stills = oc.test_target("snow")
            assert stills == str(base / "override")
        finally:
            for k, v in saved.items():
                if v is None:
                    os.environ.pop(k, None)
                else:
                    os.environ[k] = v


def test_scratch_pruning_respects_age_cap_root_and_committed_files():
    with tempfile.TemporaryDirectory() as tmp:
        base = pathlib.Path(tmp)
        root = base / "shared"
        now = 2_000_000_000.0
        day = 86400.0

        def put(rel, size, age_days):
            path = base / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"x" * size)
            stamp = now - age_days * day
            os.utime(path, (stamp, stamp))
            return path

        old = put("shared/t1/stills/old.png", 50, 10)
        oldest = put("shared/t1/a.png", 100, 3)
        middle = put("shared/t2/b.png", 100, 2)
        newest = put("shared/t2/c.png", 100, 1.5)
        outside = put("outside.png", 100, 30)
        link = base / "shared" / "t1" / "link.png"
        link.symlink_to(outside)

        removed = oc.prune_scratch(root=str(root), max_bytes=250, max_age_days=7, now=now)
        assert set(removed) == {str(old), str(oldest)}
        assert not old.exists() and not oldest.exists()
        assert middle.exists() and newest.exists()
        assert outside.exists() and link.is_symlink()

        # Missing roots are a no-op; dry-run reports without deleting.
        assert oc.prune_scratch(root=str(base / "missing"), now=now) == []
        gone = oc.prune_scratch(
            root=str(root), max_bytes=0, max_age_days=100, now=now, dry_run=True
        )
        assert set(gone) == {str(middle), str(newest)}
        assert middle.exists() and newest.exists()
        assert oc.prune_scratch(root=str(root), max_bytes=0, max_age_days=100, now=now)

        # A git-tracked file is never pruned, even when old and over the cap.
        repo = base / "repo"
        (repo / "sub").mkdir(parents=True)
        tracked = repo / "sub" / "keep.png"
        tracked.write_bytes(b"k" * 100)
        untracked = repo / "sub" / "scratch.png"
        untracked.write_bytes(b"s" * 100)
        os.utime(tracked, (now - 30 * day, now - 30 * day))
        os.utime(untracked, (now - 30 * day, now - 30 * day))
        # Pre-commit hooks may point GIT_DIR at the outer repo; isolate git for the temp repo.
        git_env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        subprocess.run(["git", "init", "-q", str(repo)], check=True, env=git_env)
        subprocess.run(["git", "-C", str(repo), "add", "sub/keep.png"], check=True, env=git_env)
        removed = oc.prune_scratch(root=str(repo), max_bytes=1, max_age_days=1, now=now)
        assert removed == [str(untracked)]
        assert tracked.exists() and not untracked.exists()


def test_scratch_pruning_uses_arrival_time_for_age_and_cap_order():
    with tempfile.TemporaryDirectory() as tmp:
        base = pathlib.Path(tmp)
        root = base / "shared"
        day = 86400.0
        now = time.time()

        # Created first (earlier ctime), normal fresh mtime.
        fresh = base / "shared" / "t1" / "fresh.png"
        fresh.parent.mkdir(parents=True)
        fresh.write_bytes(b"f" * 100)
        time.sleep(0.05)
        # Copied in later with an old mtime, like cp -a; ctime is now, so it just arrived.
        backup = base / "shared" / "t1" / "backup.png"
        backup.write_bytes(b"b" * 100)
        old_stamp = now - 30 * day
        os.utime(backup, (old_stamp, old_stamp))

        # The old-mtime copy survives the age limit.
        assert oc.prune_scratch(root=str(root), max_bytes=10**9, max_age_days=7) == []
        assert fresh.exists() and backup.exists()

        # Over the cap two days on, the later-arriving backup is not the first to go.
        removed = oc.prune_scratch(
            root=str(root), max_bytes=100, max_age_days=7, now=time.time() + 2 * day
        )
        assert removed == [str(fresh)]
        assert backup.exists() and not fresh.exists()


def test_scratch_pruning_spares_fresh_and_kept_files_and_reports_over_cap():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp) / "shared"
        now = 2_000_000_000.0
        hour = 3600.0

        def put(rel, size, age_hours):
            path = root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(b"x" * size)
            stamp = now - age_hours * hour
            os.utime(path, (stamp, stamp))
            return path

        def prune(**limits):
            err = io.StringIO()
            with contextlib.redirect_stderr(err):
                removed = oc.prune_scratch(root=str(root), now=now, **limits)
            return removed, err.getvalue()

        fresh = put("big/frames/f.raw", 3000, 23)
        script = put("small/clips.sh", 10, 1)
        older = put("small/older.png", 100, 30)
        oldest = put("big/oldest.png", 100, 48)
        kept = put("held/before.png", 500, 24 * 30)
        marker = put("held/.keep", 0, 24 * 30)

        # Old files over the cap go oldest first, only until it fits, and nothing is said.
        removed, said = prune(max_bytes=3650, max_age_days=100)
        assert removed == [str(oldest)] and said == ""

        # Neither a zero cap nor a zero age limit takes fresh or kept files; both are reported.
        removed, said = prune(max_bytes=0, max_age_days=0)
        assert removed == [str(older)]
        assert all(p.exists() for p in (fresh, script, kept, marker))
        assert "WARNING" in said and "over its" in said
        assert said.index(" big\n") < said.index(" held (.keep)\n") < said.index(" small\n")
        assert "GiB" in said

        # Without its marker the folder is ordinary again.
        marker.unlink()
        removed, _said = prune(max_bytes=0, max_age_days=100)
        assert removed == [str(kept)]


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
        (epic / "UnrealBuildTool").mkdir()
        (epic / "UnrealBuildTool" / "BuildConfiguration.xml").write_text("<ubt/>")
        (epic / "Epic Games").mkdir()
        (epic / "Epic Games" / "KeyValueStore.ini").write_text("MachineId=abc")
        # Unrelated game, old backup, and stray lock files must not be copied.
        ruiner = epic / "Ruiner"
        ruiner.mkdir()
        (ruiner / "save.bin").write_bytes(b"game-data")
        backup = epic / "UnrealEngine.pre-vv"
        backup.mkdir()
        (backup / "old.ini").write_text("old")
        (epic / "ZenServerInstall").write_text("")
        (epic / "UE4_SessionSummary_Lock").write_text("")

        cache = home / "cache"
        with patch.object(ue_config.os, "access", return_value=False) as access:
            first = ue_config.prepare_unreal_home(home, cache)
            fd = ue_config.lock_home(first)
            try:
                second = ue_config.prepare_unreal_home(home, cache)
            finally:
                os.close(fd)
        access.assert_called_with(epic, os.W_OK | os.X_OK)
        assert first.parent == cache / "veloverse" / "unreal"
        assert first != second
        assert first.stat().st_mode & 0o777 == 0o700
        assert sorted(p.name for p in (first / ".config" / "Epic").iterdir()) == [
            "Epic Games",
            "UnrealBuildTool",
            "UnrealEngine",
        ]
        copied = first / ".config" / "Epic" / "UnrealEngine" / "Common"
        assert sorted(path.name for path in copied.iterdir()) == ["settings.ini"]
        assert (copied / "settings.ini").read_text() == "original"
        assert (
            first / ".config" / "Epic" / "UnrealBuildTool" / "BuildConfiguration.xml"
        ).read_text() == "<ubt/>"
        assert (
            first / ".config" / "Epic" / "Epic Games" / "KeyValueStore.ini"
        ).read_text() == "MachineId=abc"
        (copied / "settings.ini").write_text("changed")
        assert original.read_text() == "original"
        assert (second / ".config/Epic/UnrealEngine/Common/settings.ini").read_text() == "original"


def test_seed_epic_only_copies_unreal_dirs_for_unlock_stills():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        src = root / "src"
        dst = root / "dst"
        (src / "UnrealEngine").mkdir(parents=True)
        (src / "UnrealEngine" / "Install.ini").write_text("seeded")
        (src / "UnrealBuildTool").mkdir()
        (src / "UnrealBuildTool" / "Log.txt").write_text("ubt")
        (src / "Epic Games").mkdir()
        (src / "Epic Games" / "KeyValueStore.ini").write_text("key")
        (src / "Ruiner").mkdir()
        (src / "Ruiner" / "pak").write_text("big")
        (src / "UnrealEngine" / "link.ini").symlink_to(src / "UnrealEngine" / "Install.ini")

        ue_config.seed_epic(src, dst)
        assert sorted(p.name for p in dst.iterdir()) == [
            "Epic Games",
            "UnrealBuildTool",
            "UnrealEngine",
        ]
        assert sorted(p.name for p in (dst / "UnrealEngine").iterdir()) == ["Install.ini"]


def test_unreal_home_prunes_unlocked_and_preserves_locked_ddc_and_symlinks():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        cache = root / "veloverse" / "unreal"
        cache.mkdir(parents=True)
        ddc = cache / "ddc"
        ddc.mkdir()
        (ddc / "blob").write_text("keep")
        other = cache / "notes.txt"
        other.write_text("keep")

        # Locked marked home (even backdated > 24 h) must stay.
        in_use = cache / "home-inuse"
        in_use.mkdir()
        (in_use / ue_config.LOCK_NAME).write_text("")
        old_ts = 1_000_000
        os.utime(in_use, (old_ts, old_ts))

        # Unlocked marked leftover (even brand new) is removed; internal symlink target stays.
        outside = root / "outside"
        outside.mkdir()
        victim = outside / "keep.txt"
        victim.write_text("safe")
        stale = cache / "home-stale"
        stale.mkdir()
        (stale / ue_config.LOCK_NAME).write_text("")
        (stale / "escape").symlink_to(outside)

        # Symlink named home-* must never be followed or removed.
        link_home = cache / "home-link"
        link_home.symlink_to(outside)

        # Marker that is itself a symlink must keep the home safe.
        link_marker = cache / "home-linkmarker"
        link_marker.mkdir()
        (link_marker / ue_config.LOCK_NAME).symlink_to(victim)

        fd = ue_config.lock_home(in_use)
        try:
            removed = ue_config.prune_unreal_homes(
                cache, now=old_ts + 2 * ue_config.LEGACY_MAX_AGE_S
            )
        finally:
            os.close(fd)

        assert removed == [stale]
        assert not stale.exists()
        assert in_use.exists()
        assert ddc.exists() and (ddc / "blob").read_text() == "keep"
        assert other.exists()
        assert link_home.is_symlink()
        assert link_marker.exists()
        assert victim.read_text() == "safe"


def test_unreal_home_legacy_pruning_checks_age_and_proc():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        cache = root / "veloverse" / "unreal"
        cache.mkdir(parents=True)
        now = 2_000_000.0
        old_ts = now - ue_config.LEGACY_MAX_AGE_S - 10
        fresh_ts = now - ue_config.LEGACY_MAX_AGE_S + 10

        fresh = cache / "home-fresh"
        fresh.mkdir()
        os.utime(fresh, (fresh_ts, fresh_ts))

        active = cache / "home-active"
        active.mkdir()
        os.utime(active, (old_ts, old_ts))

        unused = cache / "home-unused"
        unused.mkdir()
        os.utime(unused, (old_ts, old_ts))

        proc = root / "proc"
        (proc / "101").mkdir(parents=True)
        (proc / "101" / "environ").write_bytes(f"HOME={active}/\0FOO=bar\0".encode())

        # Unreadable /proc keeps all legacy homes.
        assert ue_config.prune_unreal_homes(cache, now=now, proc=root / "no-proc") == []
        assert unused.exists()

        # Missing self/ns/pid link keeps all legacy homes.
        assert ue_config.prune_unreal_homes(cache, now=now, proc=proc) == []
        assert unused.exists()

        # Non-initial PID namespace keeps all legacy homes (sibling processes are invisible).
        ns_link = proc / "self" / "ns" / "pid"
        ns_link.parent.mkdir(parents=True)
        ns_link.symlink_to("pid:[4026532222]")
        assert ue_config.prune_unreal_homes(cache, now=now, proc=proc) == []
        assert unused.exists()

        # Switch to the initial PID namespace for the remaining checks.
        ns_link.unlink()
        ns_link.symlink_to(ue_config.INIT_PID_NS)

        # Unreadable self/ns/pid keeps all legacy homes.
        with patch.object(ue_config.os, "readlink", side_effect=PermissionError):
            assert ue_config.prune_unreal_homes(cache, now=now, proc=proc) == []
            assert unused.exists()

        # Unreadable same-UID environ keeps all legacy homes.
        bad_env = proc / "202" / "environ"
        bad_env.parent.mkdir(parents=True)
        bad_env.write_bytes(b"HOME=/elsewhere\0")
        bad_env.chmod(0o000)
        try:
            if not os.access(bad_env, os.R_OK):
                assert ue_config.prune_unreal_homes(cache, now=now, proc=proc) == []
                assert unused.exists()
        finally:
            bad_env.chmod(0o600)

        # Initial PID namespace with readable /proc removes only the >24 h unused legacy home.
        removed = ue_config.prune_unreal_homes(cache, now=now, proc=proc)
        assert removed == [unused]
        assert not unused.exists()
        assert fresh.exists()
        assert active.exists()


def test_unreal_home_cli_check_and_prune_locked():
    with tempfile.TemporaryDirectory() as tmp:
        home = pathlib.Path(tmp) / "home"
        cache = pathlib.Path(tmp) / "cache"
        (home / ".config" / "Epic" / "UnrealEngine").mkdir(parents=True)
        (home / ".config" / "Epic" / "UnrealEngine" / "Install.ini").write_text("ok")
        env = {**os.environ, "HOME": str(home), "XDG_CACHE_HOME": str(cache)}
        check = subprocess.run(
            ["python3", f"{SCRIPTS}/ue_config.py", "--check"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
        )
        assert check.returncode == 0
        assert check.stdout.strip() == "0"
        assert not cache.exists()

        (home / ".config" / "Epic").chmod(0o555)
        (home / ".config").chmod(0o555)
        try:
            if os.access(home / ".config" / "Epic", os.W_OK):
                return
            check = subprocess.run(
                ["python3", f"{SCRIPTS}/ue_config.py", "--check"],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            assert check.returncode == 0 and check.stdout.strip() == "1"
            created = subprocess.run(
                ["python3", f"{SCRIPTS}/ue_config.py"],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            assert created.returncode == 0, created.stderr
            created_path = pathlib.Path(created.stdout.strip())
            assert (created_path / ue_config.LOCK_NAME).is_file()
            assert (created_path / ".config" / "Epic" / "UnrealEngine" / "Install.ini").exists()
        finally:
            (home / ".config").chmod(0o755)
            (home / ".config" / "Epic").chmod(0o755)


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


def test_ue_config_isolate_uses_clean_profile_and_ignores_user_settings():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        home = root / "home"
        epic = home / ".config" / "Epic" / "UnrealEngine"
        epic.mkdir(parents=True)
        (epic / "Install.ini").write_text("seeded")
        user_veloverse = home / ".config" / "Veloverse"
        user_rides = user_veloverse / "Rides"
        user_rides.mkdir(parents=True)
        user_profile = '{"fps": true, "imperial": true, "xp": 99999}\n'
        (user_veloverse / "profile.json").write_text(user_profile)
        (user_rides / "user_ride.json").write_text('{"route": "Secret"}\n')
        cache = root / "cache"

        # Writable Epic config still isolates when --isolate is requested.
        scratch = ue_config.prepare_unreal_home(home, cache, isolate=True)
        assert scratch is not None
        assert (scratch / ue_config.LOCK_NAME).is_file()
        assert not (scratch / ".config" / "Epic").is_symlink()
        assert (scratch / ".config" / "Epic" / "UnrealEngine" / "Install.ini").read_text() == (
            "seeded"
        )
        got = json.loads((scratch / ".config" / "Veloverse" / "profile.json").read_text())
        assert got == ue_config.CLEAN_PROFILE
        assert json.loads((scratch / ".config" / "Veloverse" / "device.json").read_text()) == {
            "graphics_quality": 1,
            "upscaling": 2,
            "tune_graphics": False,
            "hud_scale": 100,
            "fps": False,
        }
        assert not (user_veloverse / "device.json").exists()
        assert got["fps"] is False
        assert got["imperial"] is False
        assert got["set_up"] is True
        assert not (scratch / ".config" / "Veloverse" / "Rides").exists()
        assert (user_veloverse / "profile.json").read_text() == user_profile
        assert (user_rides / "user_ride.json").exists()

        # CLI --default-profile and --isolate match CLEAN_PROFILE.
        env = {**os.environ, "HOME": str(home), "XDG_CACHE_HOME": str(cache)}
        default = subprocess.run(
            ["python3", f"{SCRIPTS}/ue_config.py", "--default-profile"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
            check=True,
        )
        assert json.loads(default.stdout) == ue_config.CLEAN_PROFILE

        cli = subprocess.run(
            ["python3", f"{SCRIPTS}/ue_config.py", "--isolate"],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
            check=True,
        )
        cli_home = pathlib.Path(cli.stdout.strip())
        assert json.loads((cli_home / ".config" / "Veloverse" / "profile.json").read_text()) == (
            ue_config.CLEAN_PROFILE
        )


def test_ue_config_profile_file_and_rides_dir_and_validation():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        home = root / "home"
        (home / ".config" / "Epic").mkdir(parents=True)
        cache = root / "cache"
        custom_profile = root / "custom.json"
        custom_profile.write_text(
            '{"xp": 42, "set_up": true, "fps": false, "graphics_quality": 3}\n'
        )
        rides = root / "rides"
        rides.mkdir()
        (rides / "r1.json").write_text('{"route": "Harbor"}\n')
        (rides / "link.json").symlink_to(custom_profile)

        env = {**os.environ, "HOME": str(home), "XDG_CACHE_HOME": str(cache)}
        cli = subprocess.run(
            [
                "python3",
                f"{SCRIPTS}/ue_config.py",
                "--profile",
                str(custom_profile),
                "--rides-dir",
                str(rides),
            ],
            env=env,
            capture_output=True,
            text=True,
            timeout=10,
            check=True,
        )
        cli_home = pathlib.Path(cli.stdout.strip())
        assert (cli_home / ".config" / "Veloverse" / "profile.json").read_text() == (
            custom_profile.read_text()
        )
        device = json.loads((cli_home / ".config" / "Veloverse" / "device.json").read_text())
        assert device == {
            "graphics_quality": 3,
            "upscaling": 2,
            "tune_graphics": False,
            "fps": False,
        }
        rides_dst = cli_home / ".config" / "Veloverse" / "Rides"
        assert sorted(p.name for p in rides_dst.iterdir()) == ["r1.json"]

        # Invalid JSON fails cleanly without leaving a scratch home behind.
        bad = root / "bad.json"
        bad.write_text("{not json")
        fd = ue_config.lock_home(cli_home)
        try:
            before = set((cache / "veloverse" / "unreal").glob("home-*"))
            failed = subprocess.run(
                ["python3", f"{SCRIPTS}/ue_config.py", "--profile", str(bad)],
                env=env,
                capture_output=True,
                text=True,
                timeout=10,
            )
            assert failed.returncode != 0
            after = set((cache / "veloverse" / "unreal").glob("home-*"))
            assert after == before
        finally:
            os.close(fd)


def test_vm_exec_documents_pipe_and_vm_lib_has_start_detached():
    win = pathlib.Path(SCRIPTS) / "windows"
    vm_exec = (win / "vm_exec.py").read_text()
    assert "pipe" in vm_exec and "ps_start_detached" in vm_exec
    vm_lib = (win / "vm_lib.sh").read_text()
    assert "ps_start_detached=" in vm_lib and "Win32_Process" in vm_lib
    vm_smoke = (win / "vm_smoke.sh").read_text()
    assert "$ps_start_detached" in vm_smoke and "Start-Detached" in vm_smoke
    assert "Invoke-CimMethod" not in vm_smoke


def _patch_oc_paths(tmp):
    base = pathlib.Path(tmp)
    oc_dir = base / "oc"
    jobs = oc_dir / "jobs"
    jobs.mkdir(parents=True)
    saved = {name: getattr(oc, name) for name in ("DIR", "JOBS", "STATE", "OWNER", "LOG")}
    oc.DIR = str(oc_dir)
    oc.JOBS = str(jobs)
    oc.STATE = str(oc_dir / "state.json")
    oc.OWNER = str(oc_dir / "supervisor.owner")
    oc.LOG = str(oc_dir / "editor.log")
    return oc_dir, jobs, saved


def _restore_oc_paths(saved):
    for name, value in saved.items():
        setattr(oc, name, value)


def test_namespace_mismatch_stops_foreign_supervisor_and_starts_own():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            (oc_dir / "supervisor.owner").write_text("/worktrees/other\n")
            (jobs / "stale_look.json").write_text("{}")
            (jobs / "half.tmp").write_text("")
            (jobs / "old_look.done").write_text("{}")
            foreign = {"pid": 100, "boot": "old", "map": "", "time": 0, "job": None}
            own = {"pid": 200, "boot": "new", "map": "", "time": 0, "job": None}
            world = {"pids": [100], "up": True}
            started = []

            def editor_pids():
                return list(world["pids"])

            def our_server(pids):
                if 100 in pids:
                    return foreign
                if 200 in pids:
                    return own
                return None

            def supervisor_running():
                return world["up"]

            def fake_wait(jid, _timeout):
                assert jid == "stop_job"
                world["pids"] = []
                world["up"] = False
                return oc.OK

            def fake_start():
                started.append(True)
                oc.clear_stale_jobs()
                oc.write_supervisor_owner()
                world["pids"] = [200]
                world["up"] = True

            with (
                patch.object(oc, "editor_pids", side_effect=editor_pids),
                patch.object(oc, "our_server", side_effect=our_server),
                patch.object(oc, "supervisor_running", side_effect=supervisor_running),
                patch.object(oc, "wait", side_effect=fake_wait),
                patch.object(oc, "submit", side_effect=lambda op, args=None: f"{op}_job"),
                patch.object(oc, "start_supervisor", side_effect=fake_start),
                patch.object(oc.time, "sleep"),
                patch.dict(os.environ, {"VV_WORKSPACE": "/worktrees/mine"}),
            ):
                got = oc.ensure_editor(5)
            assert got == own
            assert started == [True]
            assert (oc_dir / "stop").exists()
            assert not (jobs / "stale_look.json").exists()
            assert not (jobs / "half.tmp").exists()
            assert (jobs / "old_look.done").exists()
            assert (oc_dir / "supervisor.owner").read_text().strip() == "/worktrees/mine"
        finally:
            _restore_oc_paths(saved)


def test_same_worktree_reuses_warm_editor_and_keeps_pending_jobs():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            (oc_dir / "supervisor.owner").write_text("/worktrees/mine\n")
            (jobs / "pending.json").write_text("{}")
            (jobs / "live_look.running").write_text("{}")
            warm = {"pid": 300, "boot": "warm", "map": "", "time": 0, "job": None}
            with (
                patch.object(oc, "editor_pids", return_value=[300]),
                patch.object(oc, "our_server", return_value=warm),
                patch.object(oc, "supervisor_running", return_value=True),
                patch.object(oc, "start_supervisor") as start,
                patch.object(oc, "wait") as wait,
                patch.dict(os.environ, {"VV_WORKSPACE": "/worktrees/mine"}),
            ):
                got = oc.ensure_editor(5)
            assert got == warm
            start.assert_not_called()
            wait.assert_not_called()
            assert (jobs / "pending.json").exists()
            assert (jobs / "live_look.running").exists()
        finally:
            _restore_oc_paths(saved)


def test_stop_handles_supervisor_without_an_editor():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, _jobs, saved = _patch_oc_paths(tmp)
        try:
            up = [True]

            def supervisor_running():
                if (oc_dir / "stop").exists():
                    up[0] = False
                return up[0]

            with (
                patch.object(oc, "editor_pids", return_value=[]),
                patch.object(oc, "our_server", return_value=None),
                patch.object(oc, "supervisor_running", side_effect=supervisor_running),
                patch.object(oc, "submit", side_effect=AssertionError("must not queue a job")),
                patch.object(oc.time, "sleep"),
            ):
                code = oc.cmd_stop(SimpleNamespace(boot_timeout=5))
            assert code == oc.OK
            assert (oc_dir / "stop").exists()
            assert not up[0]
        finally:
            _restore_oc_paths(saved)


def test_clear_stale_jobs_drops_only_queued_and_temp_files():
    with tempfile.TemporaryDirectory() as tmp:
        _oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            for name in ("a.json", "b.tmp", "c.done", "d.failed", "e.crashed", "f.running"):
                (jobs / name).write_text("{}")
            removed = oc.clear_stale_jobs()
            assert sorted(removed) == ["a.json", "b.tmp"]
            assert sorted(p.name for p in jobs.iterdir()) == [
                "c.done",
                "d.failed",
                "e.crashed",
                "f.running",
            ]
        finally:
            _restore_oc_paths(saved)


def test_start_supervisor_records_owner_and_clears_stale_jobs():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            (jobs / "stale.json").write_text("{}")
            with (
                patch.object(oc, "write_level_env"),
                patch.object(oc.subprocess, "Popen") as popen,
                patch.dict(os.environ, {"VV_WORKSPACE": "/worktrees/mine"}),
            ):
                oc.start_supervisor()
            popen.assert_called_once()
            assert (oc_dir / "supervisor.owner").read_text().strip() == "/worktrees/mine"
            assert not (jobs / "stale.json").exists()
        finally:
            _restore_oc_paths(saved)


def test_stop_kills_a_frozen_editor_that_never_reads_the_stop_job():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            (jobs / "stop_job.json").write_text("{}")
            (jobs / "old.running").write_text("{}")
            (oc_dir / "editor.log").write_text("Fatal error: frozen\n")
            frozen = {
                "pid": 400,
                "boot": "b1",
                "map": "",
                "time": oc.time.time() - 700,
                "job": "old",
            }
            world = {"pids": [400], "up": True}
            kills = []

            def editor_pids():
                return list(world["pids"])

            def our_server(pids):
                return frozen if 400 in pids else None

            def supervisor_running():
                if (oc_dir / "stop").exists():
                    world["up"] = False
                return world["up"]

            def kill(pid, sig):
                kills.append((pid, sig))
                if sig == signal.SIGKILL:
                    world["pids"] = []
                    world["up"] = False

            with (
                patch.object(oc, "editor_pids", side_effect=editor_pids),
                patch.object(oc, "our_server", side_effect=our_server),
                patch.object(oc, "supervisor_running", side_effect=supervisor_running),
                patch.object(oc, "wait", return_value=oc.TIMEOUT),
                patch.object(oc, "submit", return_value="stop_job"),
                patch.object(oc.os, "kill", side_effect=kill),
                patch.object(oc.time, "sleep"),
            ):
                code = oc.stop_pipeline(5)
            assert code == oc.OK
            assert kills == [(400, signal.SIGTERM), (400, signal.SIGKILL)]
            assert (oc_dir / "stop").exists()
            assert not (jobs / "old.running").exists()
            assert (jobs / "old.crashed").exists()
            assert "Fatal error" in (jobs / "old.crashed").read_text()
        finally:
            _restore_oc_paths(saved)


def test_stop_does_not_kill_a_healthy_editor():
    with tempfile.TemporaryDirectory() as tmp:
        _oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            (jobs / "stop_job.json").write_text("{}")
            fresh = {"pid": 500, "boot": "b2", "map": "", "time": oc.time.time(), "job": None}
            with (
                patch.object(oc, "editor_pids", return_value=[500]),
                patch.object(oc, "our_server", return_value=fresh),
                patch.object(oc, "supervisor_running", return_value=True),
                patch.object(oc, "wait", return_value=oc.TIMEOUT),
                patch.object(oc, "submit", return_value="stop_job"),
                patch.object(oc.os, "kill") as kill,
                patch.object(oc.time, "sleep"),
            ):
                code = oc.stop_pipeline(5)
            assert code == oc.TIMEOUT
            kill.assert_not_called()
        finally:
            _restore_oc_paths(saved)


def test_stop_does_not_kill_a_busy_editor_with_a_300s_heartbeat():
    with tempfile.TemporaryDirectory() as tmp:
        _oc_dir, jobs, saved = _patch_oc_paths(tmp)
        try:
            (jobs / "stop_job.json").write_text("{}")
            busy = {
                "pid": 510,
                "boot": "b3",
                "map": "",
                "time": oc.time.time() - 300,
                "job": "build",
            }
            with (
                patch.object(oc, "editor_pids", return_value=[510]),
                patch.object(oc, "our_server", return_value=busy),
                patch.object(oc, "supervisor_running", return_value=True),
                patch.object(oc, "wait", return_value=oc.TIMEOUT),
                patch.object(oc, "submit", return_value="stop_job"),
                patch.object(oc.os, "kill") as kill,
                patch.object(oc.time, "sleep"),
            ):
                code = oc.stop_pipeline(5)
            assert code == oc.TIMEOUT
            kill.assert_not_called()
        finally:
            _restore_oc_paths(saved)


def test_ensure_editor_waits_out_a_busy_editor_with_a_300s_heartbeat():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, _jobs, saved = _patch_oc_paths(tmp)
        try:
            (oc_dir / "supervisor.owner").write_text("/worktrees/mine\n")
            busy = {
                "pid": 600,
                "boot": "busy",
                "map": "",
                "time": oc.time.time() - 300,
                "job": "build",
            }
            fresh = dict(busy, time=oc.time.time())
            world = {"polls": 0}

            def our_server(pids):
                if 600 in pids:
                    world["polls"] += 1
                    return busy if world["polls"] == 1 else fresh
                return None

            with (
                patch.object(oc, "editor_pids", return_value=[600]),
                patch.object(oc, "our_server", side_effect=our_server),
                patch.object(oc, "supervisor_running", return_value=True),
                patch.object(oc.os, "kill") as kill,
                patch.object(oc.time, "sleep"),
                patch.dict(os.environ, {"VV_WORKSPACE": "/worktrees/mine"}),
            ):
                got = oc.ensure_editor(5)
            assert got == fresh
            assert world["polls"] == 2
            kill.assert_not_called()
        finally:
            _restore_oc_paths(saved)


def test_ensure_editor_recovers_frozen_editor_and_starts_fresh():
    with tempfile.TemporaryDirectory() as tmp:
        oc_dir, _jobs, saved = _patch_oc_paths(tmp)
        try:
            (oc_dir / "supervisor.owner").write_text("/worktrees/mine\n")
            stale = {
                "pid": 700,
                "boot": "old",
                "map": "",
                "time": oc.time.time() - 700,
                "job": "build",
            }
            fresh = {"pid": 701, "boot": "new", "map": "", "time": oc.time.time(), "job": None}
            world = {"pids": [700], "up": True, "started": 0}

            def editor_pids():
                return list(world["pids"])

            def our_server(pids):
                for state in (stale, fresh):
                    if state["pid"] in pids:
                        return state
                return None

            def supervisor_running():
                if (oc_dir / "stop").exists():
                    world["up"] = False
                return world["up"]

            def kill(pid, sig):
                if sig == signal.SIGTERM:
                    world["pids"] = []
                    world["up"] = False

            def fake_start():
                world["started"] += 1
                world["pids"] = [701]
                world["up"] = True

            with (
                patch.object(oc, "editor_pids", side_effect=editor_pids),
                patch.object(oc, "our_server", side_effect=our_server),
                patch.object(oc, "supervisor_running", side_effect=supervisor_running),
                patch.object(oc, "start_supervisor", side_effect=fake_start),
                patch.object(oc.os, "kill", side_effect=kill) as kill_mock,
                patch.object(oc.time, "sleep"),
                patch.dict(os.environ, {"VV_WORKSPACE": "/worktrees/mine"}),
            ):
                got = oc.ensure_editor(5)
            assert got == fresh
            assert world["started"] == 1
            assert [c.args for c in kill_mock.call_args_list] == [(700, signal.SIGTERM)]
        finally:
            _restore_oc_paths(saved)


# --- the editor slot and a job's end, with a fake editor under its own process name -------------

SCRIPTS = os.path.dirname(os.path.abspath(__file__))
# job-end finds processes by their job's marker across the whole machine, so job ids are this run's
# own: pytest and `python3 scripts/test_oc.py` can then run side by side.
JOB, OTHER_JOB = (f"{n}-{uuid.uuid4().hex}" for n in (7, 8))


def _slot_env(**extra):
    tmp = tempfile.mkdtemp()
    name = f"FakeEditor-{os.path.basename(tmp)}"  # no real editor, or other test, matches it
    env = {**os.environ, "OC_DIR": tmp, "OC_EDITOR_NAMES": name, "OC_SCRATCH_ROOT": tmp}
    env.pop("KANBAN_JOB_ID", None)
    env.pop("VV_JOB_RUN", None)
    return pathlib.Path(tmp), {**env, **extra}


def _fake_editor(env, seconds):
    """A process whose argv[0] is the fake editor's name, that exits after `seconds`."""
    proc = subprocess.Popen(
        [env["OC_EDITOR_NAMES"], "-c", f"echo up; read -r -t {seconds}; true"],
        executable=shutil.which("bash"),
        env=env,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
    )
    assert proc.stdout.readline() == b"up\n"
    return proc


def _slot(env, *args):
    return subprocess.run(
        [sys.executable, f"{SCRIPTS}/editor_slot.py", *args],
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )


def test_slot_check_waits_for_a_closing_editor_then_continues():
    _tmp, env = _slot_env()
    with _fake_editor(env, 1.5) as editor:
        got = _slot(env, "--wait", "20")
        assert got.returncode == 0, got.stderr
        assert editor.poll() == 0  # it exited by itself: nothing signalled it
        assert f"pid {editor.pid}" in got.stdout


def test_slot_check_fails_clearly_and_leaves_the_editor_running():
    _tmp, env = _slot_env(OC_SLOT_WAIT="0.5", KANBAN_JOB_ID=JOB)
    with _fake_editor(env, 30) as editor:
        try:
            got = _slot(env)
            assert got.returncode == 1
            assert "An editor is running" in got.stderr
            assert f"pid {editor.pid} (kanban job {JOB}" in got.stderr
            assert env["OC_EDITOR_NAMES"] in got.stderr
            assert editor.poll() is None
        finally:
            editor.kill()


FAKE_SUPERVISOR = """exec 9>"$OC_DIR/supervisor.lock"
flock -n 9 || exit 0
(exec -a "$OC_EDITOR_NAMES" bash -c "$FAKE_EDITOR") 9>&-
"""
# Takes a second to close once asked, as a real editor's teardown takes a while.
CLOSING = 'while [ ! -e "$OC_DIR/stop" ]; do sleep 0.1; done; sleep 1; : >"$OC_DIR/closed"'
HUNG = 'trap "" TERM; while :; do sleep 0.1; done'


def _start_editor_command(tmp):
    """A job's command that starts a (fake) supervised editor and returns, leaving it warm."""
    (tmp / "supervisor.sh").write_text(FAKE_SUPERVISOR)
    code = f"""
import sys, time
sys.path.insert(0, {SCRIPTS!r})
import oc
oc.SUPERVISOR = {str(tmp / "supervisor.sh")!r}
oc.start_supervisor()
while not oc.editor_pids():
    time.sleep(0.05)
"""
    return [sys.executable, "-c", code]


def _editors(env):
    with patch.object(oc.editor_slot, "NAMES", (env["OC_EDITOR_NAMES"],)):
        return oc.editor_slot.editor_pids()


def _kill_fakes(env):
    for pid in _editors(env):
        os.kill(pid, signal.SIGKILL)


def test_job_waits_for_the_editor_it_started_to_exit():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, FAKE_EDITOR=CLOSING)
    try:
        got = subprocess.run(
            ["bash", f"{SCRIPTS}/job_run.sh", *_start_editor_command(tmp)],
            env=env,
            capture_output=True,
            text=True,
            timeout=60,
        )
        assert got.returncode == 0, got.stdout + got.stderr
        assert (tmp / "closed").exists()
        assert not _editors(env)
        assert "the editor this job started has exited" in got.stdout
    finally:
        _kill_fakes(env)


def test_canceled_job_still_closes_the_editor_it_started():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, FAKE_EDITOR=CLOSING)
    start = shlex.join(_start_editor_command(tmp))
    command = ["bash", "-c", f"{start}; : >{tmp}/started; sleep 60"]
    job = subprocess.Popen(
        ["bash", f"{SCRIPTS}/job_run.sh", *command], env=env, start_new_session=True
    )

    def wait_for(done):
        deadline = time.monotonic() + 30
        while not done():
            assert time.monotonic() < deadline
            time.sleep(0.1)

    try:
        wait_for((tmp / "started").exists)
        # The harshest end the job queue gives: KILL to the job's whole process group.
        os.killpg(job.pid, signal.SIGKILL)
        job.wait(timeout=30)
        wait_for(lambda: not _editors(env))
        assert (tmp / "closed").exists()  # asked to stop and given time, not just signalled
    finally:
        _kill_fakes(env)


def test_job_end_leaves_another_jobs_editor_and_kills_its_own_hung_one():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, FAKE_EDITOR=HUNG, OC_KILL_WAIT="0.5")

    def job_end(job):
        return subprocess.run(
            [sys.executable, f"{SCRIPTS}/oc.py", "job-end", "--wait", "0.5"],
            env={**env, "KANBAN_JOB_ID": job},
            capture_output=True,
            text=True,
            timeout=60,
        )

    try:
        subprocess.run(_start_editor_command(tmp), env=env, check=True, timeout=60)
        other = job_end(OTHER_JOB)
        assert other.returncode == 0 and not other.stdout, other.stdout + other.stderr
        assert _editors(env) and not (tmp / "stop").exists()
        own = job_end(JOB)
        assert own.returncode == 0, own.stdout + own.stderr
        assert "sending SIGKILL" in own.stdout
        assert not _editors(env)
    finally:
        _kill_fakes(env)


HUNG_STAND_IN = 'trap "" TERM; while :; do sleep 0.1; done'


def _stand_in(env):
    """A detached process ignoring TERM, named like an editor, to tell marker from name."""
    return subprocess.Popen(
        [env["OC_EDITOR_NAMES"], "-c", HUNG_STAND_IN],
        executable=shutil.which("bash"),
        env=env,
        start_new_session=True,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )


def _running(pid):
    try:
        fields = pathlib.Path(f"/proc/{pid}/stat").read_text().rpartition(")")[2].split()
    except OSError:
        return False
    return bool(fields) and fields[0] != "Z"


def _gone(pid, seconds=15):
    deadline = time.monotonic() + seconds
    while _running(pid):
        if time.monotonic() >= deadline:
            return False
        time.sleep(0.1)
    return True


def _launch_hung(pidfile):
    """Shell that starts a detached process ignoring TERM and records its pid, then returns."""
    return (
        f"setsid bash -c {shlex.quote(HUNG_STAND_IN)} </dev/null >/dev/null 2>&1 &\n"
        f"echo $! > {shlex.quote(str(pidfile))}"
    )


def _stop_pid(pid):
    with contextlib.suppress(ProcessLookupError):
        os.kill(pid, signal.SIGKILL)


def test_job_end_stops_a_process_the_job_started_and_spares_other_and_user_games():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, OC_JOB_KILL_WAIT="0.3")
    other_env = {**env, "KANBAN_JOB_ID": OTHER_JOB}
    user_env = {k: v for k, v in env.items() if k not in ("KANBAN_JOB_ID", "VV_JOB_RUN")}
    pidfile = tmp / "own.pid"
    other = user = None
    own_pid = None
    try:
        other = _stand_in(other_env)
        user = _stand_in(user_env)
        got = subprocess.run(
            ["bash", f"{SCRIPTS}/job_run.sh", "bash", "-c", _launch_hung(pidfile)],
            env={k: v for k, v in env.items() if k != "VV_JOB_RUN"},
            capture_output=True,
            text=True,
            timeout=30,
        )
        assert got.returncode == 0, got.stdout + got.stderr
        own_pid = int(pidfile.read_text())
        assert "sending SIGKILL" in got.stdout  # the stand-in ignored TERM
        assert _gone(own_pid), "the job's own stand-in is still running"
        assert other.poll() is None, "another job's process was stopped"
        assert user.poll() is None, "the user's own game was stopped"
    finally:
        if own_pid:
            _stop_pid(own_pid)
        for proc in (other, user):
            if proc and proc.poll() is None:
                proc.kill()
                proc.wait()


def test_canceled_job_stops_an_escaped_game_and_spares_others():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, OC_JOB_KILL_WAIT="0.3")
    other_env = {**env, "KANBAN_JOB_ID": OTHER_JOB}
    other = user = None
    try:
        other = _stand_in(other_env)
        user = _stand_in({k: v for k, v in env.items() if k not in ("KANBAN_JOB_ID", "VV_JOB_RUN")})
        pidfile, started = tmp / "own.pid", tmp / "started"
        # The game sits in its own session (as timeout puts the ride in), so the old runner's
        # kill of the job's process group never reaches it; only the job marker identifies it.
        launch = (
            f"setsid bash -c {shlex.quote(HUNG_STAND_IN)} </dev/null >/dev/null 2>&1 &\n"
            f"echo $! > {shlex.quote(str(pidfile))}\n"
            f": > {shlex.quote(str(started))}\n"
            "sleep 60"
        )
        job = subprocess.Popen(
            ["bash", f"{SCRIPTS}/job_run.sh", "bash", "-c", launch],
            env=env,
            start_new_session=True,
        )
        deadline = time.monotonic() + 30
        while not started.exists():
            assert time.monotonic() < deadline
            time.sleep(0.1)
        own_pid = int(pidfile.read_text())
        assert _running(own_pid)
        os.killpg(job.pid, signal.SIGKILL)
        job.wait(timeout=30)
        assert _gone(own_pid), "the canceled job's game is still running"
        assert other.poll() is None, "another job's process was stopped"
        assert user.poll() is None, "the user's own game was stopped"
    finally:
        for proc in (other, user):
            if proc and proc.poll() is None:
                proc.kill()
                proc.wait()


def test_ensure_editor_waits_out_a_closing_editor_it_does_not_control():
    world = {"pids": [700], "up": False, "state": None}

    def closed(**kwargs):
        assert kwargs["probe"]() == [700]
        world["pids"] = []
        return []

    def start():
        world.update(pids=[900], up=True, state={"pid": 900, "boot": "b", "time": time.time()})

    with (
        patch.object(oc, "JOBS", tempfile.mkdtemp()),
        patch.object(oc, "editor_pids", lambda: list(world["pids"])),
        patch.object(oc, "supervisor_running", lambda: world["up"]),
        patch.object(oc, "our_server", lambda pids: world["state"]),
        patch.object(oc, "read_supervisor_owner", lambda: oc.current_namespace()),
        patch.object(oc, "mark_crashed", lambda: None),
        patch.object(oc, "start_supervisor", start),
        patch.object(oc.editor_slot, "wait_free", closed),
        patch.object(oc.time, "sleep", lambda _: None),
        patch.object(oc, "require_runtime", lambda: None),  # no engine or cache here
        patch.object(oc, "require_library", lambda: None),
    ):
        assert oc.ensure_editor(5)["pid"] == 900


def test_job_end_spares_a_sibling_with_the_same_job_id_outside_the_invocation():
    _tmp, env = _slot_env(KANBAN_JOB_ID=JOB, OC_JOB_KILL_WAIT="0.3")
    base = {k: v for k, v in env.items() if k != "VV_JOB_RUN"}
    sibling = None
    try:
        # Same KANBAN_JOB_ID and the same argv[0] as an editor, but no marker of this invocation.
        sibling = _stand_in(base)
        got = subprocess.run(
            ["bash", f"{SCRIPTS}/job_run.sh", "true"],
            env=base,
            capture_output=True,
            text=True,
            timeout=30,
        )
        assert got.returncode == 0, got.stdout + got.stderr
        assert sibling.poll() is None, "a sibling in the same job was stopped"
    finally:
        if sibling and sibling.poll() is None:
            sibling.kill()
            sibling.wait()


def test_a_job_step_leaves_the_jobs_tee_and_later_lines_alone():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, OC_JOB_KILL_WAIT="0.3")
    script, log = tmp / "x.sh", tmp / "log"
    script.write_text(
        "#!/usr/bin/env bash\n"
        "set -e\n"
        f"bash {shlex.quote(f'{SCRIPTS}/job_run.sh')} true\n"
        "echo last\n"
    )
    pipeline = f"bash {shlex.quote(str(script))} | tee {shlex.quote(str(log))}"
    got = subprocess.run(
        ["bash", f"{SCRIPTS}/job_run.sh", "bash", "-c", pipeline],
        env={k: v for k, v in env.items() if k != "VV_JOB_RUN"},
        capture_output=True,
        text=True,
        timeout=60,
    )
    assert got.returncode == 0, got.stdout + got.stderr
    assert log.read_text().strip().splitlines() == ["last"]


def test_outer_cancel_stops_a_nested_runs_hung_process():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, OC_JOB_KILL_WAIT="0.3")
    pidfile, started = tmp / "inner.pid", tmp / "started"
    inner = tmp / "inner.sh"
    inner.write_text(
        f"#!/usr/bin/env bash\n{_launch_hung(pidfile)}\n: > {shlex.quote(str(started))}\nsleep 60\n"
    )
    clean = {k: v for k, v in env.items() if k != "VV_JOB_RUN"}
    nested = f"bash {shlex.quote(f'{SCRIPTS}/job_run.sh')} bash {shlex.quote(str(inner))}"
    job = subprocess.Popen(
        ["bash", f"{SCRIPTS}/job_run.sh", "bash", "-c", nested],
        env=clean,
        start_new_session=True,
    )
    inner_pid = None
    try:
        deadline = time.monotonic() + 30
        while not started.exists():
            assert time.monotonic() < deadline
            time.sleep(0.1)
        inner_pid = int(pidfile.read_text())
        os.killpg(job.pid, signal.SIGKILL)
        job.wait(timeout=30)
        assert _gone(inner_pid), "the nested run's hung process is still running"
    finally:
        if inner_pid:
            _stop_pid(inner_pid)
        if job.poll() is None:
            job.kill()
            job.wait()


def test_job_end_closes_a_marker_editor_gracefully_without_a_started_by_session():
    tmp, env = _slot_env(KANBAN_JOB_ID=JOB, FAKE_EDITOR=CLOSING)
    marker = f"{JOB}.marker-test"
    try:
        subprocess.run(
            _start_editor_command(tmp),
            env={**env, "VV_JOB_RUN": marker},
            check=True,
            timeout=60,
        )
        got = subprocess.run(
            [
                sys.executable,
                f"{SCRIPTS}/oc.py",
                "job-end",
                "--run",
                marker,
                "--wait",
                "5",
            ],
            env={**env, "KANBAN_JOB_ID": OTHER_JOB},  # started_by() finds no session for it
            capture_output=True,
            text=True,
            timeout=60,
        )
        assert got.returncode == 0, got.stdout + got.stderr
        assert (tmp / "closed").exists(), "the warm editor was killed instead of asked to stop"
        assert not _editors(env)
    finally:
        _kill_fakes(env)


# Stands in for the game: checks what unlock_stills.sh set up, then takes the "stills".
FAKE_GAME = """#!/usr/bin/env bash
set -eu
[ "$(ulimit -c)" = 0 ]
[ "$(cat "$XDG_CONFIG_HOME/Epic/UnrealEngine/Install.ini")" = seeded ]
cp "$XDG_CONFIG_HOME/Veloverse/profile.json" "$SEEN/"
ls "$XDG_CONFIG_HOME/Veloverse/Rides" >"$SEEN/rides"
echo "$UE_LocalDataCachePath" >"$SEEN/ddc"
for arg; do case $arg in -RideTour=*) out=${arg#-RideTour=} ;; esac; done
for shot in $FAKE_SHOTS; do echo png >"$out/$shot.png"; done
exit "$FAKE_STATUS"
"""


def test_unlock_stills_sets_up_a_private_home_and_fails_with_its_still_run():
    every = "menu_0_start menu_10_summary menu_11_kit"
    with tempfile.TemporaryDirectory() as name:
        tmp = pathlib.Path(name)
        epic = tmp / "home/.config/Epic/UnrealEngine"
        epic.mkdir(parents=True)
        (epic / "Install.ini").write_text("seeded")
        game = tmp / "ue/Engine/Binaries/Linux/UnrealEditor"
        game.parent.mkdir(parents=True)
        game.write_text(FAKE_GAME)
        game.chmod(0o755)
        # A library built from the project's source, so the launch doesn't rebuild it.
        project = tmp / "ue/Veloverse"
        for folder in ("Source", "Binaries/Linux"):
            (project / folder).mkdir(parents=True)
        (project / "Veloverse.uproject").touch()
        (project / "Binaries/Linux/libUnrealEditor-Veloverse.so").touch()
        library_stamp.record(project, library_stamp.source_hash(project))
        env = {
            **os.environ,
            "HOME": str(tmp / "home"),
            "UE_ROOT": str(tmp / "ue"),
            "OC_UE_DIR": str(tmp / "ue"),
            "UE_LocalDataCachePath": str(tmp),
            "OC_OUT": str(tmp / "out"),
            "OC_SCRATCH_ROOT": str(tmp / "scratch"),
            "UNLOCK_GUS": str(tmp / "GameUserSettings.ini"),
            "UNLOCK_XP": "123",
            "OC_DDC_MIN_MB": "0",
            "SEEN": str(tmp),
        }
        for shots, status, want in ((every, 0, 0), (every, 3, 3), ("menu_0_start", 0, 1)):
            got = subprocess.run(
                ["bash", f"{SCRIPTS}/unlock_stills.sh"],
                env={**env, "FAKE_SHOTS": shots, "FAKE_STATUS": str(status)},
                capture_output=True,
                text=True,
                timeout=60,
            )
            assert got.returncode == want, got.stdout + got.stderr
        assert (tmp / "profile.json").read_text() == '{"xp": 123, "set_up": true}\n'
        assert len((tmp / "rides").read_text().split()) == 7

        # A cold cache fails before anything runs or the last stills are wiped.
        (tmp / "rides").unlink()
        cold = subprocess.run(
            ["bash", f"{SCRIPTS}/unlock_stills.sh"],
            env={**env, "OC_DDC_MIN_MB": "1000000000"},
            capture_output=True,
            text=True,
            timeout=60,
        )
        assert cold.returncode == 1 and "no writable warm derived data cache" in cold.stderr, (
            cold.stderr
        )
        assert not (tmp / "rides").exists() and (tmp / "out/menu_0_start.png").exists()

        # With no cache named, the private home still reuses the real home's (vv has its own).
        for name in ("UE_LocalDataCachePath", "UE-LocalDataCachePath", "XDG_CACHE_HOME"):
            env.pop(name, None)
        shared = tmp / "home/.cache/veloverse/unreal/ddc"
        shared.mkdir(parents=True)
        subprocess.run(
            ["bash", f"{SCRIPTS}/unlock_stills.sh"],
            env={**env, "FAKE_SHOTS": every, "FAKE_STATUS": "0"},
            check=True,
            capture_output=True,
            timeout=60,
        )
        assert (tmp / "ddc").read_text().strip() == str(shared)


def test_route_regions_snapping():
    # Straight route along x: 0 .. 12000 m at 1 m spacing.
    centre = [[float(x), 0.0, 0.0] for x in range(12001)]
    network = {
        "nodes": [
            # Named node 100 m before raw 1900 -> snaps SnapMe to 1800 m.
            {"id": "A", "named": True, "xyz": [1800.0, 10.0, 0.0]},
            # Only 240 m past 1800 (<= 1800 + 250): too close to the previous snapped boundary.
            {"id": "CLOSE", "named": True, "xyz": [2040.0, 0.0, 0.0]},
            # Unnamed node right at raw 6000 -> ignored.
            {"id": "UNNAMED", "named": False, "xyz": [6000.0, 0.0, 0.0]},
            # Named node 3000 m away from raw 6000 -> too far (> 2500 m) to snap.
            {"id": "FAR", "named": True, "xyz": [9000.0, 0.0, 0.0]},
        ]
    }
    raw_stretches = [
        ["Start", 1900],  # raw 0 -> 0 (unchanged)
        ["SnapMe", 130],  # raw 1900 -> snaps to 1800 (closer than CLOSE at 2040)
        ["TooClose", 3970],  # raw 2030 -> CLOSE at 2040 skipped (<= 1800+250), FAR too far
        ["TooFar", 6000],  # raw 6000 -> UNNAMED ignored, FAR at 9000 (> 2500 m), stays 6000
    ]
    got = route_regions.snap_stretches_with_raw(centre, raw_stretches, network)
    assert got == [
        ("Start", 0.0, 0.0),
        ("SnapMe", 1800.0, 1900.0),
        ("TooClose", 2030.0, 2030.0),
        ("TooFar", 6000.0, 6000.0),
    ]
    assert route_regions.snap_stretches_to_nodes(centre, raw_stretches, network) == [
        ("Start", 0.0),
        ("SnapMe", 1800.0),
        ("TooClose", 2030.0),
        ("TooFar", 6000.0),
    ]

    # When a too-close node is skipped, a valid node further along within 2500 m still snaps.
    network_with_later = {
        "nodes": [
            {"id": "A", "named": True, "xyz": [1800.0, 0.0, 0.0]},
            {"id": "CLOSE", "named": True, "xyz": [2040.0, 0.0, 0.0]},
            {"id": "LATER", "named": True, "xyz": [2600.0, 0.0, 0.0]},
        ]
    }
    got_later = route_regions.snap_stretches_to_nodes(
        centre, [["Start", 1900], ["Mid", 130], ["End", 9970]], network_with_later
    )
    assert got_later == [("Start", 0.0), ("Mid", 1800.0), ("End", 2600.0)]

    # End-to-end CLI check via temporary info.json + routes.json.
    with tempfile.TemporaryDirectory() as tmp:
        src = pathlib.Path(tmp)
        info = {
            "rides": [
                {"key": "demo", "title": "Demo Loop", "stretches": raw_stretches},
            ]
        }
        routes = {"island": centre, "routes": {"demo": centre}, "network": network}
        (src / "info.json").write_text(json.dumps(info))
        (src / "routes.json").write_text(json.dumps(routes))

        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            try:
                oc.main(["route-regions", "demo", "--src", str(src)])
            except SystemExit as e:
                assert e.code == oc.OK
        text = buf.getvalue()
        assert "demo: Demo Loop (12,000 m)" in text
        assert "1,800 m  SnapMe  (info.json: 1,900 m, -100 m)" in text
        assert "2,030 m  TooClose" in text and "TooClose  (info.json:" not in text
        assert "6,000 m  TooFar" in text and "TooFar  (info.json:" not in text

        err = io.StringIO()
        with contextlib.redirect_stdout(err):
            try:
                oc.main(["route-regions", "missing", "--src", str(src)])
            except SystemExit as e:
                assert e.code == oc.FAILED
        assert "unknown route 'missing'" in err.getvalue()


def test_instances_refuse_a_material_without_the_instancing_flag():
    path = os.path.join(os.path.dirname(__file__), "ue_lib.py")
    spec = importlib.util.spec_from_file_location("ue_lib_flags", path)
    lib = importlib.util.module_from_spec(spec)
    with patch.dict(sys.modules, {"unreal": MagicMock()}):
        spec.loader.exec_module(lib)

    def material(path, flagged):
        made = MagicMock()
        base = made.get_base_material.return_value
        base.get_editor_property.return_value = flagged
        base.get_path_name.return_value = path
        return made

    mesh = MagicMock()
    slot = mesh.get_editor_property.return_value = [MagicMock()]
    slot[0].get_editor_property.return_value = material("/Game/Bare", False)
    assert lib.unflagged(mesh) == ["/Game/Bare"]
    assert lib.unflagged(mesh, {0: material("/Game/Ok", True)}) == []

    settings = MagicMock()
    props = {"nanite_settings": settings, "static_materials": slot}
    solid = MagicMock()
    solid.get_editor_property.side_effect = props.__getitem__
    settings.get_editor_property.return_value = False
    assert lib.nanite_unflagged(solid) == []
    settings.get_editor_property.return_value = True
    assert lib.nanite_unflagged(solid) == ["/Game/Bare"]
    base = slot[0].get_editor_property.return_value.get_base_material.return_value
    base.get_editor_property.assert_called_with("used_with_nanite")

    parts = lib.Instances("Rail")
    parts.pending["/Game/Cube"] = (mesh, [object()])
    with pytest.raises(RuntimeError, match="/Game/Bare"):
        parts.commit()


def test_editor_subsystem_requires_oc_editor():
    path = os.path.join(os.path.dirname(__file__), "ue_lib.py")
    spec = importlib.util.spec_from_file_location("ue_lib_sub", path)
    lib = importlib.util.module_from_spec(spec)
    fake_unreal = MagicMock()
    with patch.dict(sys.modules, {"unreal": fake_unreal}):
        spec.loader.exec_module(lib)

    class StaticMeshEditorSubsystem:
        pass

    fake_unreal.get_editor_subsystem.return_value = None
    with pytest.raises(RuntimeError, match="OC_EDITOR=1"):
        lib.editor_subsystem(StaticMeshEditorSubsystem)

    sub = object()
    fake_unreal.get_editor_subsystem.return_value = sub
    assert lib.editor_subsystem(StaticMeshEditorSubsystem) is sub


def _valid_png_bytes():
    return vulkan_recovery.PNG_SIG + b"\x00" * 8 + vulkan_recovery.PNG_IEND


def _run_fake_editor_job(op, args, behaviors, src=None, extra_env=None, log_text=""):
    """Run `oc.run(op, args, ns)` against a fake editor executing `behaviors` in order.

    Each behavior is a callable `(jid, jobs_dir, log_path)` that writes `.done`/`.crashed` and
    optionally creates PNGs or appends to `log_path`. Returns `(code, attempts, output)`.
    """
    with tempfile.TemporaryDirectory() as tmp:
        _oc_dir, jobs, saved = _patch_oc_paths(tmp)
        log_path = pathlib.Path(oc.LOG)
        if log_text:
            log_path.write_text(log_text)
        attempts = []

        def fake_wait_job(jid, _timeout):
            idx = len(attempts)
            attempts.append(jid)
            behaviors[idx](jid, jobs, log_path)
            return oc.job_status(set(os.listdir(jobs)), jid)

        env = {"OC_SRC": str(src)} if src is not None else {}
        if extra_env:
            env.update(extra_env)
        buf = io.StringIO()
        ns = SimpleNamespace(timeout=10.0, boot_timeout=10.0)
        try:
            with (
                patch.object(oc, "ensure_editor"),
                patch.object(oc, "_wait_job", side_effect=fake_wait_job),
                patch.dict(os.environ, env, clear=False),
                contextlib.redirect_stdout(buf),
            ):
                if src is None:
                    os.environ.pop("OC_SRC", None)
                code = oc.run(op, args, ns)
        finally:
            _restore_oc_paths(saved)
        return code, attempts, buf.getvalue()


def test_vulkan_recovery_helpers_match_device_lost_and_png_checks():
    assert vulkan_recovery.is_vulkan_device_lost(
        "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4"
    )
    assert vulkan_recovery.is_vulkan_device_lost("Fatal error: VK_ERROR_DEVICE_LOST")
    assert not vulkan_recovery.is_vulkan_device_lost("r.GPUCrashDebugging=1")
    assert not vulkan_recovery.is_vulkan_device_lost(
        "LogPython: Warning: earlier VkResult=-4 was retried"
    )
    assert not vulkan_recovery.is_vulkan_device_lost("vkQueueSubmit failed, VkResult=-42")
    assert not vulkan_recovery.is_vulkan_device_lost("Signal 11 caught in unrelated renderer code")
    assert vulkan_recovery.is_vulkan_syncpoint_assert(
        "Assertion failed: VulkanQuery\nline1\nline2\nSyncPoint"
    )
    assert not vulkan_recovery.is_vulkan_syncpoint_assert(
        "VulkanQuery\n" + "x\n" * 10 + "SyncPoint"
    )
    assert vulkan_recovery.is_retryable_op("look")
    assert vulkan_recovery.is_retryable_op("stills")
    assert vulkan_recovery.is_retryable_op("fps")
    for op in ("build-level", "rebuild-ground", "reimport-plants", "static-trees", "probe"):
        assert not vulkan_recovery.is_retryable_op(op)

    with tempfile.TemporaryDirectory() as tmp:
        good = pathlib.Path(tmp) / "good.png"
        bad = pathlib.Path(tmp) / "bad.png"
        missing = pathlib.Path(tmp) / "missing.png"
        good.write_bytes(_valid_png_bytes())
        snap = vulkan_recovery.snapshot_files([str(good)])
        ok, info = vulkan_recovery.check_png_files([str(good)])
        assert ok and info == "1"
        ok, info = vulkan_recovery.check_png_files([str(good)], baseline=snap)
        assert not ok and "stale good.png" in info
        bad.write_bytes(vulkan_recovery.PNG_SIG + b"partial")
        ok, info = vulkan_recovery.check_png_files([str(bad)])
        assert not ok and "incomplete bad.png" in info
        ok, info = vulkan_recovery.check_png_files([str(missing)])
        assert not ok and "missing missing.png" in info


def test_vulkan_recovery_editor_exit_state_and_python_errors():
    assert vulkan_recovery.has_python_error(
        "LogPython: Error: AttributeError: 'NoneType' object has no attribute 'foo'"
    )
    assert vulkan_recovery.has_python_error("Traceback (most recent call last):")
    assert not vulkan_recovery.has_python_error(
        "LogPython: Warning: Traceback (most recent call last): ignored"
    )
    assert not vulkan_recovery.has_python_error(
        "LogPython: Display: Traceback (most recent call last): echoed"
    )
    with tempfile.TemporaryDirectory() as tmp:
        log = pathlib.Path(tmp) / "editor.log"
        log.write_bytes(
            b"reason: CrashReportClientApp RequestExit\n"
            b"LogExit: Exiting.\n"
            b"LogSavePackage: Saving /Game/A\n"
            b"LogPython: Display: JADE done\x00\n"
            b"LogExit: Exiting.\n"
            b"LogInit: Tearing down SDL.\n"
            b"Signal 11 caught.\n"
        )
        st = vulkan_recovery.file_editor_exit_state(str(log), marker="JADE done")
        assert st == {
            "exits": 2,
            "reports": 1,
            "marker": 1,
            "pyerr": 0,
            "saves": 1,
            "teardown": 1,
            "sdl_crash": 1,
        }
        err_log = pathlib.Path(tmp) / "err.log"
        err_log.write_text("LogPython: Error: JADE done\nLogExit: Exiting.\n")
        st_err = vulkan_recovery.file_editor_exit_state(str(err_log), marker="JADE done")
        assert st_err["pyerr"] == 1
        assert st_err["marker"] == 0
    before_exit = vulkan_recovery.editor_exit_state(
        "Signal 11 caught.\nLogExit: Exiting.\nLogInit: Tearing down SDL.\n"
    )
    assert before_exit["sdl_crash"] == 0
    reporter_only = vulkan_recovery.editor_exit_state(
        "reason: CrashReportClientApp RequestExit\nLogExit: Exiting.\n"
        "LogInit: Tearing down SDL.\nSignal 11 caught.\n"
    )
    assert reporter_only["sdl_crash"] == 0
    with tempfile.TemporaryDirectory() as tmp:
        d = pathlib.Path(tmp)
        frame = d / "f_00000.png"
        frame.write_bytes(
            vulkan_recovery.PNG_SIG + b"OLD\x00\x00\x00\x00" + vulkan_recovery.PNG_IEND
        )
        snap = d / "snap.json"
        vr = f"{SCRIPTS}/vulkan_recovery.py"
        subprocess.run(
            [sys.executable, vr, "snapshot-files", "--out", str(snap), str(frame)],
            check=True,
        )
        stale = subprocess.run(
            [sys.executable, vr, "check-png", "--baseline", str(snap), str(frame)],
            capture_output=True,
            text=True,
        )
        assert stale.returncode == 1 and "stale f_00000.png" in stale.stdout
        time.sleep(0.05)
        frame.write_bytes(
            vulkan_recovery.PNG_SIG + b"NEW\x00\x00\x00\x00" + vulkan_recovery.PNG_IEND
        )
        fresh = subprocess.run(
            [sys.executable, vr, "check-png", "--baseline", str(snap), str(frame)],
            capture_output=True,
            text=True,
        )
        assert fresh.returncode == 0 and fresh.stdout.strip() == "1"


def test_oc_run_retries_once_on_vulkan_device_lost_then_succeeds():
    device_lost = "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4\n"

    def crash_then_ok():
        def fail(jid, jobs, _log):
            (jobs / f"{jid}.crashed").write_text(device_lost)
            (jobs / f"{jid}.json").unlink()

        def ok(jid, jobs, _log):
            (jobs / f"{jid}.done").write_text(json.dumps({"notes": ["road_08: 45.2 fps"]}))
            (jobs / f"{jid}.json").unlink()

        return [fail, ok]

    with tempfile.TemporaryDirectory() as out:
        code, attempts, said = _run_fake_editor_job(
            "look", {"stills": True, "shots": ["road_08"], "out": out}, crash_then_ok()
        )
        assert code == oc.OK
        assert len(attempts) == 2
        assert "retrying once" in said
        assert "DONE:" in said

    # fps path has no stills; retrying once recovers its frame-time notes.
    code, attempts, said = _run_fake_editor_job(
        "fps", {"quality": 3, "frames": 240, "shots": ["road_08"]}, crash_then_ok()
    )
    assert code == oc.OK
    assert len(attempts) == 2
    assert "retrying once" in said
    assert "road_08: 45.2 fps" in said

    # Detection still works when CrashReportClient pushes VkResult=-4 out of the 80-line .crashed.
    def crash_in_log_only(jid, jobs, log_path):
        with open(log_path, "a") as f:
            f.write(device_lost + "trailing line\n" * 100)
        (jobs / f"{jid}.crashed").write_text("trailing line\n" * 80)
        (jobs / f"{jid}.json").unlink()

    def succeed(jid, jobs, _log):
        (jobs / f"{jid}.done").write_text(json.dumps({"notes": ["recovered"]}))
        (jobs / f"{jid}.json").unlink()

    code, attempts, said = _run_fake_editor_job(
        "fps", {"quality": 3, "frames": 240}, [crash_in_log_only, succeed]
    )
    assert code == oc.OK and len(attempts) == 2 and "recovered" in said


def test_oc_run_fails_when_vulkan_device_lost_crashes_twice():
    device_lost = "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4\n"

    def crash(jid, jobs, _log):
        (jobs / f"{jid}.crashed").write_text(device_lost)
        (jobs / f"{jid}.json").unlink()

    with tempfile.TemporaryDirectory() as out:
        code, attempts, said = _run_fake_editor_job(
            "look", {"stills": True, "shots": ["road_08"], "out": out}, [crash, crash]
        )
        assert code == oc.CRASHED
        assert len(attempts) == 2
        assert "retrying once" in said
        assert "not retrying again" in said


def test_oc_run_passes_with_warning_when_all_stills_already_written():
    device_lost = "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4\n"
    with tempfile.TemporaryDirectory() as tmp:
        out = pathlib.Path(tmp) / "stills"
        src = pathlib.Path(tmp) / "src"
        out.mkdir()
        src.mkdir()
        (src / "info.json").write_text(json.dumps({"views": [["road_08", [0, 0, 0], [1, 0, 0]]]}))

        def write_all_then_crash(jid, jobs, _log):
            (out / "road_08.png").write_bytes(_valid_png_bytes())
            (jobs / f"{jid}.crashed").write_text(device_lost)
            (jobs / f"{jid}.json").unlink()

        code, attempts, said = _run_fake_editor_job(
            "look", {"stills": True, "out": str(out)}, [write_all_then_crash], src=src
        )
        assert code == oc.OK
        assert len(attempts) == 1
        assert "WARNING:" in said and "DONE:" in said
        assert "CRASHED:" not in said
        assert f"still {out / 'road_08.png'}" in said

        # Variant stills count too: missing variant still triggers a retry.
        (out / "road_08.png").unlink()

        def write_base_only_then_crash(jid, jobs, _log):
            (out / "road_08.png").write_bytes(_valid_png_bytes())
            (jobs / f"{jid}.crashed").write_text(device_lost)
            (jobs / f"{jid}.json").unlink()

        def finish_ok(jid, jobs, _log):
            (out / "v1").mkdir(exist_ok=True)
            (out / "v1" / "road_08.png").write_bytes(_valid_png_bytes())
            (jobs / f"{jid}.done").write_text(json.dumps({"files": [str(out / "v1/road_08.png")]}))
            (jobs / f"{jid}.json").unlink()

        code, attempts, said = _run_fake_editor_job(
            "look",
            {"stills": True, "shots": ["road_08"], "out": str(out), "variants": {"v1": {}}},
            [write_base_only_then_crash, finish_ok],
            src=src,
        )
        assert code == oc.OK and len(attempts) == 2 and "retrying once" in said

        # Pre-existing stale stills from an earlier run must not suppress a retry.
        stale = out / "road_08.png"
        stale.write_bytes(_valid_png_bytes())

        def crash_immediately(jid, jobs, _log):
            (jobs / f"{jid}.crashed").write_text(device_lost)
            (jobs / f"{jid}.json").unlink()

        code, attempts, said = _run_fake_editor_job(
            "stills",
            {"shots": ["road_08"], "out": str(out)},
            [crash_immediately, finish_ok],
            src=src,
        )
        assert code == oc.OK and len(attempts) == 2 and "stale road_08.png" in said


def test_oc_run_never_retries_content_writing_or_non_vulkan_crashes():
    device_lost = "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4\n"

    def crash_device_lost(jid, jobs, _log):
        (jobs / f"{jid}.crashed").write_text(device_lost)
        (jobs / f"{jid}.json").unlink()

    for op in ("build-level", "rebuild-ground", "reimport-plants", "static-trees", "probe"):
        code, attempts, said = _run_fake_editor_job(op, {}, [crash_device_lost])
        assert code == oc.CRASHED, op
        assert len(attempts) == 1, op
        assert "not safe to repeat" in said, op

    def crash_sigsegv(jid, jobs, _log):
        (jobs / f"{jid}.crashed").write_text("Signal 11 caught in unrelated renderer code\n")
        (jobs / f"{jid}.json").unlink()

    # Non-Vulkan crashes are never retried even for safe ops.
    code, attempts, said = _run_fake_editor_job("look", {"stills": True}, [crash_sigsegv])
    assert code == oc.CRASHED
    assert len(attempts) == 1
    assert "retrying" not in said

    # Stale device lost in editor.log before this job started must not cause a retry.
    code, attempts, said = _run_fake_editor_job(
        "look", {"stills": True}, [crash_sigsegv], log_text=device_lost
    )
    assert code == oc.CRASHED
    assert len(attempts) == 1
    assert "retrying" not in said


def _make_world_fixture(
    root,
    *,
    name="ride_hub",
    biome="world",
    size=16,
    spacing=700.0,
    asset_root=None,
    with_sound_field=False,
    stamp=False,
):
    """Small stdlib-only world_gen fixture (+ optional VSF1 sound_field.bin) for tests."""
    src = root / "world_gen" / name
    src.mkdir(parents=True, exist_ok=True)
    info = {"size": size, "spacing": spacing, "biome": biome}
    if asset_root is not None:
        info["asset_root"] = asset_root
    (src / "info.json").write_text(json.dumps(info), encoding="utf-8")
    (src / "height.r16").write_bytes(b"\x01\x80" * (size * size))
    (src / "canopy.png").write_bytes(
        vulkan_recovery.PNG_SIG + b"\x00" * 8 + vulkan_recovery.PNG_IEND
    )
    field = root / "Veloverse" / "Content" / "Audio" / "sound_field.bin"
    if with_sound_field:
        field.parent.mkdir(parents=True, exist_ok=True)
        field.write_bytes(b"VSF1" + b"\x00" * 64)
        if stamp:
            make_sound_field.record_stamp(src, field)
    return src, field


def test_sound_field_freshness_uses_content_hashes_not_file_times():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        src, field = _make_world_fixture(root, with_sound_field=True, stamp=False)

        # Missing stamp is refused with the plain stale message and fix command.
        why = make_sound_field.check_fresh(src, field)
        assert why is not None
        assert "sound_field.bin is older than the world data" in why
        assert "nix develop -c python3 scripts/make_sound_field.py" in why

        # Recording the stamp makes the field pass.
        stamp = pathlib.Path(make_sound_field.record_stamp(src, field))
        assert stamp.is_file()
        assert make_sound_field.check_fresh(src, field) is None

        # Copies change mtimes: backdating sound_field.bin and forward-dating inputs still passes!
        os.utime(field, (1_000_000_000, 1_000_000_000))
        os.utime(stamp, (1_000_000_000, 1_000_000_000))
        for name in make_sound_field.INPUT_FILES:
            os.utime(src / name, (2_000_000_000, 2_000_000_000))
        assert make_sound_field.check_fresh(src, field) is None

        # Modifying height.r16 and backdating it older than sound_field.bin is STILL refused.
        (src / "height.r16").write_bytes(b"\x02\x80" * (16 * 16))
        os.utime(src / "height.r16", (900_000_000, 900_000_000))
        os.utime(field, (2_000_000_000, 2_000_000_000))
        why = make_sound_field.check_fresh(src, field)
        assert why is not None and "height.r16 changed" in why
        assert "nix develop -c python3 scripts/make_sound_field.py" in why

        # Re-stamp, then tamper with sound_field.bin bytes: refused.
        make_sound_field.record_stamp(src, field)
        assert make_sound_field.check_fresh(src, field) is None
        field.write_bytes(b"VSF1" + b"\xff" * 64)
        why = make_sound_field.check_fresh(src, field)
        assert why is not None and "does not match its stamp" in why

        # CLI --check returns 1 on stale and 0 on fresh.
        cli_stale = subprocess.run(
            [
                sys.executable,
                f"{SCRIPTS}/make_sound_field.py",
                "--check",
                "--src",
                str(src),
                "--out",
                str(field),
            ],
            capture_output=True,
            text=True,
            timeout=10,
        )
        assert cli_stale.returncode == 1
        assert "sound_field.bin is older than the world data" in cli_stale.stderr

        cli_stamp = subprocess.run(
            [
                sys.executable,
                f"{SCRIPTS}/make_sound_field.py",
                "--record-stamp",
                "--src",
                str(src),
                "--out",
                str(field),
            ],
            capture_output=True,
            text=True,
            timeout=10,
        )
        assert cli_stamp.returncode == 0, cli_stamp.stderr

        cli_ok = subprocess.run(
            [
                sys.executable,
                f"{SCRIPTS}/make_sound_field.py",
                "--check",
                "--src",
                str(src),
                "--out",
                str(field),
            ],
            capture_output=True,
            text=True,
            timeout=10,
        )
        assert cli_ok.returncode == 0, cli_ok.stderr


def test_oc_derives_src_from_level_and_refuses_mismatches_before_any_job_starts():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        hub, _field = _make_world_fixture(
            root, name="ride_hub", biome="world", with_sound_field=True, stamp=True
        )
        climb, _ = _make_world_fixture(root, name="climb", biome="alpine")
        snow = root / "world_gen" / "ride_test_levels" / "snow"
        snow.mkdir(parents=True)
        (snow / "info.json").write_text(
            json.dumps({"size": 16, "spacing": 700.0, "biome": "world"})
        )
        cp = root / "cp_src"
        cp.mkdir()
        (cp / "info.json").write_text(
            json.dumps({"size": 16, "spacing": 700.0, "asset_root": "/Game/CentralPark"})
        )

        base_env = {"OC_UE_DIR": str(root), "OC_SCRATCH_ROOT": str(root / "scratch")}
        # Unset OC_LEVEL defaults to L_World and derives world_gen/ride_hub.
        assert oc.resolve_build_target(base_env) == ("/Game/World/L_World", str(hub))
        assert oc.resolve_build_target({**base_env, "OC_LEVEL": "/Game/World/L_World"}) == (
            "/Game/World/L_World",
            str(hub),
        )
        assert oc.resolve_build_target({**base_env, "OC_LEVEL": "/Game/Climb/L_Hero"}) == (
            "/Game/Climb/L_Hero",
            str(climb),
        )
        assert oc.resolve_build_target({**base_env, "OC_LEVEL": "/Game/World/L_Test_Snow"}) == (
            "/Game/World/L_Test_Snow",
            str(snow),
        )
        assert oc.resolve_build_target(
            {**base_env, "OC_LEVEL": "/Game/CentralPark/L_CentralPark", "OC_SRC": str(cp)}
        ) == ("/Game/CentralPark/L_CentralPark", str(cp))

        # Every mismatched pair is refused, naming both level and source, before any job starts.
        mismatches = [
            ("/Game/World/L_World", str(climb)),
            ("/Game/Climb/L_Hero", str(hub)),
            ("/Game/World/L_World", str(snow)),
            ("/Game/World/L_Test_Snow", str(hub)),
            ("/Game/World/L_World", str(cp)),
            ("/Game/CentralPark/L_CentralPark", str(hub)),
            ("", str(climb)),  # defaults to L_World, mismatched with climb
        ]
        for level, src in mismatches:
            env = {**base_env, "OC_SRC": src}
            if level:
                env["OC_LEVEL"] = level
            want_level = level or "/Game/World/L_World"
            for argv in (["build-level"], ["patch-ground"], ["rebuild-ground"]):
                buf = io.StringIO()
                with (
                    patch.dict(os.environ, env, clear=False),
                    patch.object(oc, "restart_clean", side_effect=AssertionError("started editor")),
                    patch.object(oc, "ensure_editor", side_effect=AssertionError("started editor")),
                    patch.object(oc, "submit", side_effect=AssertionError("submitted job")),
                    contextlib.redirect_stdout(buf),
                ):
                    if not level:
                        os.environ.pop("OC_LEVEL", None)
                        os.environ.pop("OC_MAP", None)
                    try:
                        oc.main(argv)
                    except SystemExit as e:
                        assert e.code == oc.FAILED, (argv, level, src, buf.getvalue())
                    else:
                        raise AssertionError(f"accepted mismatch {(argv, level, src)}")
                out = buf.getvalue()
                assert want_level in out and src in out, (want_level, src, out)


def test_oc_world_commands_dry_run_regeneration_and_stale_refusal():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        hub, field = _make_world_fixture(root, with_sound_field=True, stamp=False)
        env = {
            "OC_UE_DIR": str(root),
            "OC_SCRATCH_ROOT": str(root / "scratch"),
            "OC_LEVEL": "/Game/World/L_World",
            "OC_SRC": str(hub),
            "OC_SOUND_FIELD": str(field),
            "OC_MAP_ASSETS": str(root / "assets"),
        }

        # 1. Dry run on build-level, rebuild-ground, and OC_DRY_RUN=1 patch-ground shows the
        # regeneration step without starting Unreal or modifying sound_field.bin.
        stamp = pathlib.Path(make_sound_field.stamp_path(field))
        for argv, extra in (
            (["build-level", "--dry-run"], {}),
            (["rebuild-ground", "--dry-run"], {}),
            (["patch-ground"], {"OC_DRY_RUN": "1"}),
        ):
            buf = io.StringIO()
            with (
                patch.dict(os.environ, {**env, **extra}, clear=False),
                patch.object(oc, "restart_clean", side_effect=AssertionError("started editor")),
                patch.object(oc, "submit", side_effect=AssertionError("submitted job")),
                contextlib.redirect_stdout(buf),
            ):
                try:
                    oc.main(argv)
                except SystemExit as e:
                    assert e.code == oc.OK, buf.getvalue()
            said = buf.getvalue()
            assert "dry run: regenerate sound_field.bin" in said, said
            assert "nix develop -c python3 scripts/make_sound_field.py" in said, said
            assert not stamp.exists()

        # 2. Stale field when regeneration is unavailable fails before any job starts, with the
        # exact plain message.
        for argv in (["build-level"], ["patch-ground"], ["rebuild-ground"]):
            buf = io.StringIO()
            with (
                patch.dict(os.environ, env, clear=False),
                patch.object(oc, "sound_field_regen_command", return_value=None),
                patch.object(oc, "restart_clean", side_effect=AssertionError("started editor")),
                patch.object(oc, "submit", side_effect=AssertionError("submitted job")),
                contextlib.redirect_stdout(buf),
            ):
                try:
                    oc.main(argv)
                except SystemExit as e:
                    assert e.code == oc.FAILED, buf.getvalue()
            said = buf.getvalue()
            assert "sound_field.bin is older than the world data" in said, said
            assert "nix develop -c python3 scripts/make_sound_field.py" in said, said

        # 3. When regeneration runs and succeeds, the field is stamped and the job proceeds.
        def fake_regen(_cmd, **_kw):
            make_sound_field.record_stamp(hub, field)
            return SimpleNamespace(returncode=0, stdout="wrote sound_field.bin\n", stderr="")

        buf = io.StringIO()
        with (
            patch.dict(os.environ, env, clear=False),
            patch.object(oc, "sound_field_regen_command", return_value=["fake-regen"]),
            patch.object(oc.subprocess, "run", side_effect=fake_regen) as run_mock,
            patch.object(oc, "restart_clean") as restart_mock,
            patch.object(oc, "submit", return_value="1_patch") as submit_mock,
            patch.object(oc, "wait", return_value=oc.OK),
            contextlib.redirect_stdout(buf),
        ):
            try:
                oc.main(["patch-ground"])
            except SystemExit as e:
                assert e.code == oc.OK, buf.getvalue()
        run_mock.assert_called_once()
        restart_mock.assert_called_once()
        submit_mock.assert_called_once()
        assert make_sound_field.check_fresh(hub, field) is None

        # 4. Now that the field is fresh, no regeneration runs and build-level proceeds cleanly.
        buf = io.StringIO()
        with (
            patch.dict(os.environ, env, clear=False),
            patch.object(
                oc, "sound_field_regen_command", side_effect=AssertionError("regenerated")
            ),
            patch.object(oc, "restart_clean"),
            patch.object(oc, "submit", return_value="2_build"),
            patch.object(oc, "wait", return_value=oc.OK),
            contextlib.redirect_stdout(buf),
        ):
            try:
                oc.main(["build-level", "--stage", "ground"])
            except SystemExit as e:
                assert e.code == oc.OK, buf.getvalue()
        assert "sound_field.bin is current" in buf.getvalue()

        # 5. Non-ground/coast/tree dress builds (--only roads) do not require sound_field.bin,
        # while --only trees does.
        assert not oc.touches_l_world_sound_field(
            "/Game/World/L_World", "build-level", stage="dress", only=["roads"]
        )
        assert oc.touches_l_world_sound_field(
            "/Game/World/L_World", "build-level", stage="dress", only=["trees"]
        )
        assert not oc.touches_l_world_sound_field("/Game/Climb/L_Hero", "build-level")


def test_probe_echoes_log_lines_into_job_log_and_captures_log_and_print():
    # 1. oc.py run("probe", ...) echoes new LogPython lines from editor.log without duplicating
    # lines already returned in notes, and also echoes lines before FAILED on failure.
    def probe_done(jid, jobs, log_path):
        with open(log_path, "a", encoding="utf-8") as f:
            f.write(
                f"[2026.12.28]LogPython: OC run {jid}\n"
                "[2026.12.28]LogPython: OC from note and log\n"
                "[2026.12.28]LogPython: OC extra log line\n"
                "[2026.12.28]LogPython: Warning: direct unreal warning\n"
                "[2026.12.28]LogStreaming: Display: unrelated engine noise\n"
                f"[2026.12.28]LogPython: OC done {jid}\n"
            )
        (jobs / f"{jid}.done").write_text(json.dumps({"notes": ["from note and log"]}))
        (jobs / f"{jid}.json").unlink()

    code, _attempts, said = _run_fake_editor_job(
        "probe",
        {"path": "/tmp/p.py"},
        [probe_done],
        log_text="[2026.12.28]LogPython: OC old line before probe\n",
    )
    assert code == oc.OK, said
    lines = said.splitlines()
    assert lines.count("from note and log") == 1, lines
    assert "extra log line" in lines, lines
    assert "Warning: direct unreal warning" in lines, lines
    assert not any("old line before probe" in ln for ln in lines), lines
    assert not any("unrelated engine noise" in ln for ln in lines), lines
    assert lines[-1].startswith("DONE:"), lines

    def probe_failed(jid, jobs, log_path):
        with open(log_path, "a", encoding="utf-8") as f:
            f.write(
                f"[2026.12.28]LogPython: OC run {jid}\n"
                "[2026.12.28]LogPython: OC logged before boom\n"
                f"[2026.12.28]LogPython: OC FAILED {jid}\n"
            )
        (jobs / f"{jid}.failed").write_text(json.dumps({"error": "RuntimeError: boom"}))
        (jobs / f"{jid}.json").unlink()

    code, _attempts, said = _run_fake_editor_job("probe", {"path": "/tmp/p.py"}, [probe_failed])
    assert code == oc.FAILED, said
    assert "logged before boom" in said and "RuntimeError: boom" in said

    # 2. oc_climb.op_probe captures both log() and print() into returned notes.
    with tempfile.TemporaryDirectory() as tmp:
        probe_file = pathlib.Path(tmp) / "probe.py"
        probe_file.write_text('log("via log")\nprint("via print")\nnotes.append("via notes")\n')
        fake_unreal = MagicMock()
        oc_climb_path = os.path.join(SCRIPTS, "oc_climb.py")
        c_spec = importlib.util.spec_from_file_location("oc_climb_probe_test", oc_climb_path)
        oc_climb_mod = importlib.util.module_from_spec(c_spec)
        with patch.dict(sys.modules, {"unreal": fake_unreal}):
            c_spec.loader.exec_module(oc_climb_mod)
            gen = oc_climb_mod.op_probe(str(probe_file))
            next(gen)
            try:
                next(gen)
            except StopIteration as stop:
                result = stop.value
        assert result == {"notes": ["via log", "via print", "via notes"]}
        fake_unreal.log.assert_any_call("OC via log")


def test_package_sh_and_windows_build_ps1_enforce_sound_field_freshness():
    with tempfile.TemporaryDirectory() as tmp:
        root = pathlib.Path(tmp)
        ue = root / "ue"
        engine = root / "engine"
        uat = engine / "Engine" / "Build" / "BatchFiles" / "RunUAT.sh"
        uat.parent.mkdir(parents=True)
        marker = root / "uat_ran"
        uat.write_text(
            "#!/usr/bin/env bash\n"
            f": > {shlex.quote(str(marker))}\n"
            f"mkdir -p {shlex.quote(str(ue / 'out' / 'package' / 'Linux'))}\n"
            "echo BUILD SUCCESSFUL\n"
        )
        uat.chmod(0o755)

        src, field = _make_world_fixture(ue, with_sound_field=True, stamp=False)
        (ue / "Veloverse" / "Source").mkdir(parents=True, exist_ok=True)
        (ue / "Veloverse" / "Veloverse.uproject").write_text("{}")
        out_dir = ue / "out" / "package"
        out_dir.mkdir(parents=True)
        (out_dir / "keep").write_text("existing")
        ddc = root / "ddc"
        ddc.mkdir()
        home = root / "home"
        (home / ".config" / "Epic").mkdir(parents=True)

        env = {
            **os.environ,
            "HOME": str(home),
            "UE_ROOT": str(engine),
            "OC_UE_DIR": str(ue),
            "OC_SRC": str(src),
            "OC_PKG_OUT": str(out_dir),
            "OC_PKG_LOG": str(root / "package.log"),
            "UE_LocalDataCachePath": str(ddc),
            "OC_DDC_MIN_MB": "0",
        }

        # Stale/unstamped sound_field.bin is refused before RunUAT.sh runs or $out is wiped.
        stale = subprocess.run(
            ["bash", f"{SCRIPTS}/package.sh"],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        assert stale.returncode != 0
        assert "sound_field.bin is older than the world data" in stale.stderr
        assert "nix develop -c python3 scripts/make_sound_field.py" in stale.stderr
        assert not marker.exists()
        assert (out_dir / "keep").exists()

        # Fresh stamped sound_field.bin (even with backdated mtime) is accepted and reaches RunUAT.
        make_sound_field.record_stamp(src, field)
        os.utime(field, (1_000_000_000, 1_000_000_000))
        fresh = subprocess.run(
            ["bash", f"{SCRIPTS}/package.sh"],
            env=env,
            capture_output=True,
            text=True,
            timeout=30,
        )
        assert fresh.returncode == 0, fresh.stdout + fresh.stderr
        assert marker.exists()

    # Windows build.ps1 checks sound_field.bin + sound_field.stamp.json with the same message.
    ps1 = (pathlib.Path(SCRIPTS) / "windows" / "build.ps1").read_text(encoding="utf-8")
    assert "sound_field.stamp.json" in ps1
    assert "sound_field.bin is older than the world data" in ps1
    assert "nix develop -c python3 scripts/make_sound_field.py" in ps1


if __name__ == "__main__":
    for name, fn in list(globals().items()):
        if name.startswith("test_"):
            fn()
    print("ok")
