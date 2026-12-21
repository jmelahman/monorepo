"""Prepare a private, writable Unreal home when the real Epic config is read-only."""

import os
import shutil
import tempfile
from pathlib import Path

# These are regenerated and can be tens of gigabytes, not user settings.
EPIC_CACHES = {
    Path("UnrealEngine/Common/DerivedDataCache"),
    Path("UnrealEngine/Common/Zen"),
}


def seed_epic(source, target, relative=Path()):
    target.mkdir(mode=0o700)
    for entry in source.iterdir():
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


def prepare_unreal_home(home, cache):
    """Return a temporary home, or None if UE can already write its Epic directory."""
    epic = home / ".config" / "Epic"
    parent = epic
    while not parent.exists():
        parent = parent.parent
    if os.access(parent, os.W_OK | os.X_OK):
        return None

    cache = cache / "veloverse" / "unreal"
    cache.mkdir(parents=True, exist_ok=True)
    scratch = Path(tempfile.mkdtemp(prefix="home-", dir=cache))
    try:
        config = scratch / ".config"
        config.mkdir(mode=0o700)
        if epic.is_dir():
            seed_epic(epic, config / "Epic")
        else:
            (config / "Epic").mkdir(mode=0o700)
    except BaseException:
        shutil.rmtree(scratch)
        raise
    return scratch


if __name__ == "__main__":
    home = Path.home()
    cache = Path(os.environ.get("XDG_CACHE_HOME") or home / ".cache")
    # XDG paths must be absolute; otherwise use the default under the real home.
    scratch = prepare_unreal_home(home, cache if cache.is_absolute() else home / ".cache")
    if scratch is not None:
        print(scratch)
