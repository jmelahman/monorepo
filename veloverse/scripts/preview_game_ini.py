#!/usr/bin/env python3
"""Apply or inspect the Inner Sound (v2.1) preview additions for a snapshot DefaultGame.ini.

Normal release packages leave DefaultGame.ini untouched. When OC_PKG_INNER_SOUND=1 is set,
package_snapshot.sh runs this on its isolated snapshot copy so the tracked repo config is never
edited in place or left dirty if a job dies.
"""

from __future__ import annotations

import argparse
import contextlib
import difflib
import os
import sys
import tempfile
from pathlib import Path

INNER_SOUND_LEVEL = "/Game/World_v2/L_World_v2"
INNER_SOUND_RIDE_DIR = "/Game/World_v2/Ride"
INNER_SOUND_WORLD_DIR = "/Game/World_v2"
INNER_SOUND_CHUNK_ID = 11

PACKAGING_SECTION = "[/Script/UnrealEd.ProjectPackagingSettings]"
ASSET_MANAGER_SECTION = "[/Script/Engine.AssetManagerSettings]"
PREVIEW_SECTION = "[Veloverse.Preview]"

RIDE_DIR_LINE = f'+DirectoriesToAlwaysCook=(Path="{INNER_SOUND_RIDE_DIR}")'
MAP_COOK_LINE = f'+MapsToCook=(FilePath="{INNER_SOUND_LEVEL}")'
CHUNK_RULE_LINE = (
    f'+PrimaryAssetRules=(PrimaryAssetId="Map:{INNER_SOUND_LEVEL}",'
    f"Rules=(Priority=-1,ChunkId={INNER_SOUND_CHUNK_ID},bApplyRecursively=True,CookRule=Unknown))"
)
PREVIEW_ENABLED_LINE = "bInnerSound=True"
SCAN_DIR_ENTRY = f'(Path="{INNER_SOUND_WORLD_DIR}")'

_MAP_SCAN_PREFIX = '+PrimaryAssetTypesToScan=(PrimaryAssetType="Map",'
_DIRS_MARKER = "Directories=("


def _find_directories_span(line: str) -> tuple[int, int] | None:
    """Return (start, end) slice indices of the inner contents of Directories=(...)."""
    if not line.startswith(_MAP_SCAN_PREFIX):
        return None
    marker = line.find(_DIRS_MARKER)
    if marker < 0:
        return None
    inner_start = marker + len(_DIRS_MARKER)
    depth = 1
    for i in range(inner_start, len(line)):
        ch = line[i]
        if ch == "(":
            depth += 1
        elif ch == ")":
            depth -= 1
            if depth == 0:
                return inner_start, i
    return None


def _find_section(lines: list[str], header: str) -> tuple[int, int] | None:
    start = None
    for i, line in enumerate(lines):
        stripped = line.strip()
        if stripped == header:
            start = i
        elif start is not None and stripped.startswith("[") and stripped.endswith("]"):
            return start, i
    if start is not None:
        return start, len(lines)
    return None


def _insert_in_section(
    lines: list[str], header: str, new_lines: list[str], *, after: str | None = None
) -> list[str]:
    bounds = _find_section(lines, header)
    if bounds is None:
        raise ValueError(f"DefaultGame.ini is missing required section {header}")
    start, end = bounds
    existing = {line.strip() for line in lines[start:end]}
    missing = [line for line in new_lines if line not in existing]
    if not missing:
        return lines
    insert_at = end
    if after is not None:
        for i in range(start, end):
            if lines[i].strip() == after:
                insert_at = i + 1
                break
    else:
        while insert_at > start + 1 and not lines[insert_at - 1].strip():
            insert_at -= 1
    return [*lines[:insert_at], *missing, *lines[insert_at:]]


def _add_map_scan_dir(lines: list[str]) -> list[str]:
    bounds = _find_section(lines, ASSET_MANAGER_SECTION)
    if bounds is None:
        raise ValueError(f"DefaultGame.ini is missing required section {ASSET_MANAGER_SECTION}")
    start, end = bounds
    for i in range(start, end):
        span = _find_directories_span(lines[i])
        if span is not None:
            inner_start, inner_end = span
            dirs = lines[i][inner_start:inner_end]
            if SCAN_DIR_ENTRY in dirs:
                return lines
            updated_dirs = f"{dirs},{SCAN_DIR_ENTRY}" if dirs else SCAN_DIR_ENTRY
            updated_line = f"{lines[i][:inner_start]}{updated_dirs}{lines[i][inner_end:]}"
            return [*lines[:i], updated_line, *lines[i + 1 :]]
    raise ValueError(
        'DefaultGame.ini is missing PrimaryAssetTypesToScan for PrimaryAssetType="Map" '
        f"in {ASSET_MANAGER_SECTION}"
    )


def _set_preview_section(lines: list[str]) -> list[str]:
    bounds = _find_section(lines, PREVIEW_SECTION)
    if bounds is None:
        out = list(lines)
        if out and out[-1].strip():
            out.append("")
        out.extend(
            [
                PREVIEW_SECTION,
                "; Preview-only package flag (OC_PKG_INNER_SOUND=1); absent in normal releases.",
                PREVIEW_ENABLED_LINE,
            ]
        )
        return out
    start, end = bounds
    for i in range(start + 1, end):
        if lines[i].strip().startswith("bInnerSound="):
            return [*lines[:i], PREVIEW_ENABLED_LINE, *lines[i + 1 :]]
    insert_at = end
    while insert_at > start + 1 and not lines[insert_at - 1].strip():
        insert_at -= 1
    return [*lines[:insert_at], PREVIEW_ENABLED_LINE, *lines[insert_at:]]


def apply_preview_ini(text: str) -> str:
    """Return DefaultGame.ini text with Inner Sound preview cook, chunk and runtime flag added."""
    trailing_newline = text.endswith("\n") or not text
    lines = text.splitlines()
    lines = _insert_in_section(
        lines,
        PACKAGING_SECTION,
        [
            "; Inner Sound (v2.1) preview cook (OC_PKG_INNER_SOUND=1).",
            RIDE_DIR_LINE,
            MAP_COOK_LINE,
        ],
        after='+MapsToCook=(FilePath="/Game/CentralPark/L_CentralPark")',
    )
    lines = _add_map_scan_dir(lines)
    lines = _insert_in_section(
        lines,
        ASSET_MANAGER_SECTION,
        [CHUNK_RULE_LINE],
        after='+PrimaryAssetRules=(PrimaryAssetId="Map:/Game/CentralPark/L_CentralPark",Rules=(Priority=-1,ChunkId=10,bApplyRecursively=True,CookRule=Unknown))',
    )
    lines = _set_preview_section(lines)
    result = "\n".join(lines)
    if trailing_newline:
        result += "\n"
    return result


def is_preview_ini(text: str) -> tuple[bool, list[str]]:
    """Return (ok, missing_items) for whether text carries all Inner Sound preview settings."""
    lines = text.splitlines()
    missing: list[str] = []

    pkg_bounds = _find_section(lines, PACKAGING_SECTION)
    if pkg_bounds is None:
        missing.append(PACKAGING_SECTION)
    else:
        pkg_lines = {line.strip() for line in lines[pkg_bounds[0] : pkg_bounds[1]]}
        for need in (RIDE_DIR_LINE, MAP_COOK_LINE):
            if need not in pkg_lines:
                missing.append(need)

    am_bounds = _find_section(lines, ASSET_MANAGER_SECTION)
    if am_bounds is None:
        missing.append(ASSET_MANAGER_SECTION)
    else:
        am_slice = lines[am_bounds[0] : am_bounds[1]]
        am_set = {line.strip() for line in am_slice}
        scan_ok = any(
            (span := _find_directories_span(line)) is not None
            and SCAN_DIR_ENTRY in line[span[0] : span[1]]
            for line in am_slice
        )
        if not scan_ok:
            missing.append(f"Map scan directory {SCAN_DIR_ENTRY}")
        if CHUNK_RULE_LINE not in am_set:
            missing.append(CHUNK_RULE_LINE)

    prev_bounds = _find_section(lines, PREVIEW_SECTION)
    if prev_bounds is None:
        missing.append(PREVIEW_SECTION)
    else:
        prev_lines = {line.strip() for line in lines[prev_bounds[0] : prev_bounds[1]]}
        if PREVIEW_ENABLED_LINE not in prev_lines:
            missing.append(PREVIEW_ENABLED_LINE)

    return not missing, missing


def _write_atomic(path: Path, content: str) -> None:
    fd, tmp_name = tempfile.mkstemp(prefix=f".{path.name}.", dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as handle:
            handle.write(content)
        os.chmod(tmp_name, 0o644)
        os.replace(tmp_name, path)
    except BaseException:
        with contextlib.suppress(OSError):
            os.unlink(tmp_name)
        raise


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true", help="exit 0 if preview settings are present")
    mode.add_argument("--diff", action="store_true", help="print unified diff without editing")
    mode.add_argument("--stdout", action="store_true", help="print updated ini to stdout")
    mode.add_argument("--write", action="store_true", help="atomically update an isolated copy")
    parser.add_argument("path", type=Path, help="path to DefaultGame.ini")
    args = parser.parse_args(argv)

    path: Path = args.path
    if not path.is_file():
        print(f"preview_game_ini: missing {path}", file=sys.stderr)
        return 1
    original = path.read_text(encoding="utf-8")

    if args.check:
        ok, missing = is_preview_ini(original)
        if not ok:
            print(
                f"preview_game_ini: {path} is missing preview settings: " + ", ".join(missing),
                file=sys.stderr,
            )
            return 1
        return 0

    updated = apply_preview_ini(original)
    if args.diff:
        diff = difflib.unified_diff(
            original.splitlines(keepends=True),
            updated.splitlines(keepends=True),
            fromfile=str(path),
            tofile=f"{path} (OC_PKG_INNER_SOUND=1)",
        )
        sys.stdout.writelines(diff)
        return 0
    if args.stdout:
        sys.stdout.write(updated)
        return 0

    if path.is_symlink():
        print(
            f"preview_game_ini: refusing to edit symlink {path} in place; use package_snapshot.sh",
            file=sys.stderr,
        )
        return 1
    _write_atomic(path, updated)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
