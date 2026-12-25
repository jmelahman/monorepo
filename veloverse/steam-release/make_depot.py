#!/usr/bin/env python3
"""Turns a packaged build into the folder Steam uploads as one platform's depot.

Usage: make_depot.py PACKAGE [--out DIR]

PACKAGE is the packaged game's folder (the one holding Engine/ and Veloverse/), or the folder
above it holding Linux/ or Windows/. DIR defaults to steam-release/depots/<platform>, where the
SteamPipe scripts in steampipe/ read it; it must be missing or empty. The package is only read.

The depot holds the game alone. Left out: the start script and the bootstrap exe (Steam starts the
game's executable directly), the prerequisites installer, engine tools, Vulkan debug layers, debug
symbols, build manifests, the release README and anything a test run saved. Veloverse/SteamBuild.txt
is added: the game then leaves updates to Steam.
"""

import argparse
import shutil
import sys
from pathlib import Path

GAMES = {
    "linux": "Veloverse/Binaries/Linux/Veloverse",
    "windows": "Veloverse/Binaries/Win64/Veloverse.exe",
}
MARKER = "Veloverse/SteamBuild.txt"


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


def make_depot(package: Path, out: Path | None = None) -> tuple[Path, str]:
    root, platform = find_game(package)
    out = out or Path(__file__).resolve().parent / "depots" / platform
    if out.resolve().is_relative_to(root.resolve()):
        sys.exit(f"make_depot: {out} is inside the package")
    if out.exists() and (not out.is_dir() or any(out.iterdir())):
        sys.exit(f"make_depot: {out} is not empty; remove it first")
    if not any((root / "Veloverse/Content/Paks").glob("*.pak")):
        sys.exit(f"make_depot: {root} has no cooked content")
    for source in sorted(root.rglob("*")):
        relative = source.relative_to(root)
        if source.is_file() and shipped(relative):
            (out / relative).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, out / relative)
    (out / MARKER).write_text("Steam updates this build.\n")
    (out / GAMES[platform]).chmod(0o755)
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
