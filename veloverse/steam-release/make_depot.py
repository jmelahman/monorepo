#!/usr/bin/env python3
"""Turns a packaged build into the folder Steam uploads as one platform's depot.

Usage: make_depot.py PACKAGE [--out DIR]

PACKAGE is the packaged game's folder (the one holding Engine/ and Veloverse/), or the folder
above it holding Linux/ or Windows/. DIR defaults to steam-release/depots/<platform>, where the
SteamPipe scripts in steampipe/ read it; it must be missing or empty. Files are hard-linked so the
depot takes no extra disk space, falling back to copying when the package is on another filesystem.
If the game's executable isn't already executable, that one file is copied and made executable
instead of linked, so the package is never modified.

The depot holds the game alone. Left out: the start script and the bootstrap exe (Steam starts the
game's executable directly), the prerequisites installer, engine tools, Vulkan debug layers, debug
symbols, build manifests, the release README and anything a test run saved.
"""

import argparse
import errno
import os
import shutil
import sys
from pathlib import Path

GAMES = {
    "linux": "Veloverse/Binaries/Linux/Veloverse",
    "windows": "Veloverse/Binaries/Win64/Veloverse.exe",
}


def find_game(package: Path) -> tuple[Path, str]:
    """The folder holding the game, and its platform."""
    found = [
        (root, platform)
        for root in (package, package / "Linux", package / "Windows")
        for platform, game in GAMES.items()
        if (root / game).is_file()
    ]
    if len(found) != 1:
        sys.exit(f"make_depot: want one packaged game under {package}, found {len(found)}")
    return found[0]


def shipped(path: Path) -> bool:
    """Whether the depot gets this file, a path relative to the game's folder."""
    parts, name = path.parts, path.name
    # The start script, Windows' bootstrap exe, the release README and UAT's manifests.
    launchers = ("Veloverse.sh", "Veloverse.exe", "README.md")
    if len(parts) == 1 and (name in launchers or name.startswith("Manifest_")):
        return False
    if "Saved" in parts or parts[:2] == ("Engine", "Extras"):
        return False
    if path.suffix.lower() in (".debug", ".sym", ".pdb"):
        return False
    return not ("Vulkan" in parts and name.startswith(("VkLayer_", "libVkLayer_")))


def _place(source: Path, dest: Path, *, copy: bool = False) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    if not copy:
        try:
            os.link(source, dest)
            return
        except OSError as exc:
            if exc.errno != errno.EXDEV:
                raise
    shutil.copy2(source, dest)


def make_depot(package: Path, out: Path | None = None) -> tuple[Path, str]:
    root, platform = find_game(package)
    out = out or Path(__file__).resolve().parent / "depots" / platform
    if out.resolve().is_relative_to(root.resolve()):
        sys.exit(f"make_depot: {out} is inside the package")
    if out.exists() and (not out.is_dir() or any(out.iterdir())):
        sys.exit(f"make_depot: {out} is not empty; remove it first")
    if not any((root / "Veloverse/Content/Paks").glob("*.pak")):
        sys.exit(f"make_depot: {root} has no cooked content")
    game = Path(GAMES[platform])
    for source in sorted(root.rglob("*")):
        relative = source.relative_to(root)
        if source.is_file() and shipped(relative):
            needs_chmod = relative == game and not (source.stat().st_mode & 0o100)
            _place(source, out / relative, copy=needs_chmod)
            if needs_chmod:
                (out / relative).chmod(0o755)
    return out, platform


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__.partition("\n")[0])
    parser.add_argument("package", type=Path)
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    out, platform = make_depot(args.package, args.out)
    files = [path for path in out.rglob("*") if path.is_file()]
    print(f"{platform} depot: {out}")
    print(f"{len(files)} files, {sum(path.stat().st_size for path in files)} bytes")


if __name__ == "__main__":
    main()
