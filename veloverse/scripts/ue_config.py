"""Prepare a private, writable Unreal home when the real Epic config is read-only."""

import argparse
import fcntl
import json
import os
import shutil
import stat
import tempfile
import time
from pathlib import Path

# Only Unreal's own settings belong in the private home; ~/.config/Epic also holds unrelated
# games (e.g. Ruiner), backups and lock files. "Epic Games" holds KeyValueStore.ini (MachineId
# and Zen host auth).
EPIC_INCLUDE = frozenset({"UnrealEngine", "UnrealBuildTool", "Epic Games"})

# These are regenerated and can be tens of gigabytes, not user settings.
EPIC_CACHES = {
    Path("UnrealEngine/Common/DerivedDataCache"),
    Path("UnrealEngine/Common/Zen"),
}

LOCK_NAME = ".veloverse-lock"
PRUNE_LOCK_NAME = ".prune.lock"
LEGACY_MAX_AGE_S = 24 * 60 * 60
# Linux PROC_PID_INIT_INO: only the initial PID namespace sees every process on the host.
INIT_PID_NS = "pid:[4026531836]"

# Clean rider profile for unattended captures so a user's own ~/.config/Veloverse/profile.json
# (FPS counter, imperial units, custom HUD/sway settings, welcome screen) never leaks into frames.
CLEAN_PROFILE = {
    "theme": "Ember",
    "imperial": False,
    "set_up": True,
    "hud": True,
    "hud_scale": 100,
    "bike_computer": True,
    "graphs": False,
    "fps": False,
    "difficulty": 50,
}

# The game applies these after GameUserSettings.ini; seed a stable preset for demo homes.
CLEAN_DEVICE = {"graphics_quality": 1, "upscaling": 2, "tune_graphics": False}
DEVICE_KEYS = (*CLEAN_DEVICE, "grass_reach", "grass", "hud_scale", "fps")


def write_profile(config_dir, *, profile_file=None, profile_data=None, rides_dir=None):
    """Populate config_dir/Veloverse with a clean or custom profile (and optional rides)."""
    veloverse = config_dir / "Veloverse"
    veloverse.mkdir(mode=0o700, parents=True, exist_ok=True)
    target = veloverse / "profile.json"
    if profile_file is not None:
        src = Path(profile_file)
        raw = src.read_bytes()
        # Reject invalid JSON before launching Unreal.
        profile = json.loads(raw.decode("utf-8"))
        target.write_bytes(raw)
    else:
        profile = CLEAN_PROFILE if profile_data is None else profile_data
        target.write_text(json.dumps(profile, indent="\t") + "\n", encoding="utf-8")
    target.chmod(0o600)

    # Preserve explicit legacy profile overrides (e.g. the trailer's Epic preset).
    device = CLEAN_DEVICE | {key: profile[key] for key in DEVICE_KEYS if key in profile}
    settings = veloverse / "device.json"
    settings.write_text(json.dumps(device) + "\n", encoding="utf-8")
    settings.chmod(0o600)

    if rides_dir is not None:
        src_rides = Path(rides_dir)
        if not src_rides.is_dir():
            raise FileNotFoundError(f"rides directory not found: {src_rides}")
        dst_rides = veloverse / "Rides"
        dst_rides.mkdir(mode=0o700, exist_ok=True)
        for entry in sorted(src_rides.iterdir()):
            if entry.is_symlink() or not entry.is_file():
                continue
            dst = dst_rides / entry.name
            shutil.copyfile(entry, dst)
            dst.chmod(0o600)


def seed_epic(source, target, relative=Path()):
    target.mkdir(mode=0o700)
    top_level = not relative.parts
    for entry in source.iterdir():
        if top_level and entry.name not in EPIC_INCLUDE:
            continue
        path = relative / entry.name
        # Never leave links through which Unreal can write back to the real home.
        if entry.is_symlink() or path in EPIC_CACHES:
            continue
        destination = target / entry.name
        if entry.is_dir():
            seed_epic(entry, destination, path)
        elif entry.is_file():
            shutil.copyfile(entry, destination)
            destination.chmod(0o600)


def needs_private_home(home):
    """Return True if Unreal cannot write or create ~/.config/Epic."""
    epic = home / ".config" / "Epic"
    parent = epic
    while not parent.exists():
        parent = parent.parent
    return not os.access(parent, os.W_OK | os.X_OK)


def lock_home(scratch):
    """Open and hold an exclusive flock on a private home's lock marker."""
    fd = os.open(scratch / LOCK_NAME, os.O_RDONLY | os.O_NOFOLLOW)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BaseException:
        os.close(fd)
        raise
    return fd


def _proc_homes(proc=Path("/proc")):
    """Return normalized HOME values across same-UID processes, or None if incomplete."""
    # Inside another PID namespace, sibling sandboxes' processes are absent rather than unreadable.
    try:
        pid_ns = os.readlink(proc / "self" / "ns" / "pid")
    except OSError:
        return None
    if pid_ns != INIT_PID_NS:
        return None
    homes = set()
    uid = os.getuid()
    try:
        entries = os.listdir(proc)
    except OSError:
        return None
    for entry in entries:
        if not entry.isdigit():
            continue
        pid_dir = proc / entry
        try:
            st = os.stat(pid_dir)
        except (FileNotFoundError, ProcessLookupError):
            continue
        except OSError:
            return None
        if st.st_uid != uid:
            continue
        try:
            environ = (pid_dir / "environ").read_bytes()
        except (FileNotFoundError, ProcessLookupError):
            continue
        except OSError:
            return None
        for item in environ.split(b"\0"):
            if item.startswith(b"HOME="):
                raw = os.fsdecode(item[5:])
                if raw:
                    homes.add(os.path.normpath(raw))
    return homes


def _remove_tree(path):
    """Remove a directory tree without following symlinks out of it."""
    if path.is_symlink() or not path.is_dir(follow_symlinks=False):
        return False
    if not shutil.rmtree.avoids_symlink_attacks:
        raise RuntimeError("shutil.rmtree is not symlink-safe on this platform")
    shutil.rmtree(path)
    return True


def prune_unreal_homes(cache, keep=None, now=None, proc=Path("/proc")):
    """Remove unused home-* directories under cache (never ddc/, other entries, or symlinks)."""
    if cache.is_symlink() or not cache.is_dir(follow_symlinks=False):
        return []
    now = time.time() if now is None else now
    keep_name = Path(keep).name if keep is not None and Path(keep).parent == cache else None
    proc_homes = None
    proc_checked = False
    removed = []

    for entry in sorted(cache.iterdir()):
        if not entry.name.startswith("home-") or entry.name == keep_name:
            continue
        if entry.is_symlink() or not entry.is_dir(follow_symlinks=False):
            continue

        marker = entry / LOCK_NAME
        if os.path.lexists(marker):
            # New-style home: flock is inode-based and visible across vv PID namespaces.
            try:
                fd = os.open(marker, os.O_RDONLY | os.O_NOFOLLOW)
            except OSError:
                continue
            try:
                if not stat.S_ISREG(os.fstat(fd).st_mode):
                    continue
                try:
                    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                except OSError:
                    continue
                if _remove_tree(entry):
                    removed.append(entry)
            except OSError:
                continue
            finally:
                os.close(fd)
        else:
            # Legacy home without a marker: remove only when >24 h old and no same-UID process
            # has it as HOME; keep it when /proc cannot be read completely.
            try:
                age = now - os.lstat(entry).st_mtime
            except OSError:
                continue
            if age <= LEGACY_MAX_AGE_S:
                continue
            if not proc_checked:
                proc_homes = _proc_homes(proc)
                proc_checked = True
            if proc_homes is None:
                continue
            candidates = {
                os.path.normpath(str(entry)),
                os.path.normpath(os.path.realpath(entry)),
            }
            if candidates & proc_homes:
                continue
            try:
                if _remove_tree(entry):
                    removed.append(entry)
            except OSError:
                continue
    return removed


def prepare_unreal_home(
    home,
    cache,
    *,
    prune=True,
    now=None,
    proc=Path("/proc"),
    isolate=False,
    profile_file=None,
    profile_data=None,
    rides_dir=None,
):
    """Return a temporary home, or None if no isolation or private Epic config is needed."""
    need_profile = (
        isolate or profile_file is not None or profile_data is not None or rides_dir is not None
    )
    if not need_profile and not needs_private_home(home):
        return None

    epic = home / ".config" / "Epic"
    cache = cache / "veloverse" / "unreal"
    cache.mkdir(parents=True, exist_ok=True)
    if prune:
        prune_unreal_homes(cache, now=now, proc=proc)
    scratch = Path(tempfile.mkdtemp(prefix="home-", dir=cache))
    try:
        marker_fd = os.open(scratch / LOCK_NAME, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        os.close(marker_fd)
        config = scratch / ".config"
        config.mkdir(mode=0o700)
        if epic.is_dir():
            seed_epic(epic, config / "Epic")
        else:
            (config / "Epic").mkdir(mode=0o700)
        if need_profile:
            write_profile(
                config,
                profile_file=profile_file,
                profile_data=profile_data,
                rides_dir=rides_dir,
            )
    except BaseException:
        shutil.rmtree(scratch)
        raise
    return scratch


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--check",
        action="store_true",
        help="print 1 if a private home is needed, 0 otherwise",
    )
    parser.add_argument(
        "--prune-locked",
        action="store_true",
        help="caller already holds .prune.lock in the cache folder",
    )
    parser.add_argument(
        "--isolate",
        action="store_true",
        help="always create a private home with clean Veloverse profile and device settings",
    )
    parser.add_argument(
        "--profile",
        metavar="FILE",
        help="copy FILE to the private home's Veloverse/profile.json (implies --isolate)",
    )
    parser.add_argument(
        "--rides-dir",
        metavar="DIR",
        help="copy ride files from DIR into the private home's Veloverse/Rides (implies --isolate)",
    )
    parser.add_argument(
        "--default-profile",
        action="store_true",
        help="print the clean default capture profile JSON and exit",
    )
    args = parser.parse_args(argv)

    if args.default_profile:
        print(json.dumps(CLEAN_PROFILE, indent="\t"))
        return 0

    home = Path.home()
    if args.check:
        print("1" if needs_private_home(home) else "0")
        return 0

    cache_env = Path(os.environ.get("XDG_CACHE_HOME") or home / ".cache")
    # XDG paths must be absolute; otherwise use the default under the real home.
    cache = cache_env if cache_env.is_absolute() else home / ".cache"

    need_profile = args.isolate or args.profile is not None or args.rides_dir is not None
    kwargs = {
        "isolate": args.isolate,
        "profile_file": args.profile,
        "rides_dir": args.rides_dir,
    }
    if args.prune_locked or not (need_profile or needs_private_home(home)):
        scratch = prepare_unreal_home(home, cache, **kwargs)
    else:
        unreal_cache = cache / "veloverse" / "unreal"
        unreal_cache.mkdir(parents=True, exist_ok=True)
        lock_fd = os.open(unreal_cache / PRUNE_LOCK_NAME, os.O_WRONLY | os.O_CREAT, 0o600)
        try:
            fcntl.flock(lock_fd, fcntl.LOCK_EX)
            scratch = prepare_unreal_home(home, cache, **kwargs)
        finally:
            os.close(lock_fd)

    if scratch is not None:
        print(scratch)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
