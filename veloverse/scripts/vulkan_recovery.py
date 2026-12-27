#!/usr/bin/env python3
"""Shared Vulkan crash detection and output completeness checks for editor and game runs.

Used by oc.py, ue_run.sh and ride_test.sh so every runner recognises Vulkan device lost
(`vkQueueSubmit ... VkResult=-4` / `VK_ERROR_DEVICE_LOST`) and verifies PNG outputs the same way.
Only explicitly repeat-safe ops may retry on Vulkan device lost; content-writing steps fail loudly.
"""

from __future__ import annotations

import argparse
import os
import re
import sys

# Ops safe to retry once on Vulkan device lost (no shared content authored).
RETRYABLE_OPS = frozenset({"look", "stills", "fps"})

# VkResult=-4 is VK_ERROR_DEVICE_LOST in the Vulkan spec.
DEVICE_LOST_RE = re.compile(
    r"VK_ERROR_DEVICE_LOST|VkResult\s*=\s*-4(?![0-9])|Vulkan device lost|GPU has been lost",
    re.IGNORECASE,
)

PNG_SIG = b"\x89PNG\r\n\x1a\n"
PNG_IEND = b"\x00\x00\x00\x00IEND\xaeB`\x82"
LOG_READ_CAP = 2 * 1024 * 1024  # cap fallback tail reads from huge editor logs


def is_retryable_op(op: str) -> bool:
    """Whether `op` is safe to retry once after a Vulkan device lost crash."""
    return op in RETRYABLE_OPS


def clean_lines(text_or_lines: str | bytes | list[str]) -> list[str]:
    """Return log lines with NUL bytes removed and config lines that false-match dropped."""
    if isinstance(text_or_lines, bytes):
        text = text_or_lines.replace(b"\0", b"").decode("utf-8", errors="replace")
        lines = text.splitlines()
    elif isinstance(text_or_lines, str):
        lines = text_or_lines.replace("\0", "").splitlines()
    else:
        lines = [line.replace("\0", "") for line in text_or_lines]
    return [line for line in lines if "r.GPUCrash" not in line]


def device_lost_lines(text_or_lines: str | bytes | list[str]) -> list[str]:
    """Return lines matching a Vulkan device lost error, ignoring LogPython echoes."""
    return [
        line
        for line in clean_lines(text_or_lines)
        if "LogPython:" not in line and DEVICE_LOST_RE.search(line)
    ]


def is_vulkan_device_lost(text_or_lines: str | bytes | list[str]) -> bool:
    """Whether `text_or_lines` contains a Vulkan device lost crash signature."""
    return bool(device_lost_lines(text_or_lines))


def file_device_lost_lines(path: str, start_offset: int = 0) -> list[str]:
    """Return Vulkan device lost lines from `path` starting at `start_offset` bytes."""
    try:
        size = os.path.getsize(path)
        offset = start_offset if 0 <= start_offset <= size else 0
        if size - offset > LOG_READ_CAP:
            offset = size - LOG_READ_CAP
        with open(path, "rb") as f:
            f.seek(offset)
            raw = f.read()
    except OSError:
        return []
    return device_lost_lines(raw)


def file_has_vulkan_device_lost(path: str, start_offset: int = 0) -> bool:
    """Whether log file `path` (from `start_offset` bytes) shows Vulkan device lost."""
    return bool(file_device_lost_lines(path, start_offset=start_offset))


def is_vulkan_syncpoint_assert(text_or_lines: str | bytes | list[str]) -> bool:
    """Whether a log shows the VulkanQuery SyncPoint assert (same line or within 8 lines)."""
    vq = None
    sp = None
    for idx, line in enumerate(clean_lines(text_or_lines), 1):
        has_vq = "VulkanQuery" in line
        has_sp = "SyncPoint" in line
        if has_vq and has_sp:
            return True
        if has_vq:
            vq = idx
        if has_sp:
            sp = idx
        if vq is not None and sp is not None and abs(idx - vq) <= 8 and abs(idx - sp) <= 8:
            return True
    return False


def file_has_vulkan_syncpoint_assert(path: str) -> bool:
    """Whether log file `path` contains the VulkanQuery SyncPoint assert."""
    try:
        with open(path, "rb") as f:
            raw = f.read()
    except OSError:
        return False
    return is_vulkan_syncpoint_assert(raw)


def snapshot_files(paths: list[str] | tuple[str, ...]) -> dict[str, tuple[int, int, int]]:
    """Record `(st_ino, st_mtime_ns, st_size)` for existing files so freshness can be checked."""
    snap: dict[str, tuple[int, int, int]] = {}
    for path in paths:
        try:
            st = os.stat(path)
        except OSError:
            continue
        snap[path] = (st.st_ino, st.st_mtime_ns, st.st_size)
    return snap


def check_png_files(
    paths: list[str] | tuple[str, ...],
    baseline: dict[str, tuple[int, int, int]] | None = None,
) -> tuple[bool, str]:
    """Verify every path in `paths` exists, is a complete PNG (signature + IEND), and — when
    `baseline` is given — was created or replaced since the snapshot was taken.

    Returns `(True, str(len(paths)))` on success, or `(False, short_reason)` on failure.
    """
    if not paths:
        return False, "no expected PNGs"
    bad: list[str] = []
    for path in paths:
        name = os.path.basename(path)
        try:
            st = os.stat(path)
        except OSError:
            bad.append(f"missing {name}")
            continue
        if not os.path.isfile(path):
            bad.append(f"missing {name}")
            continue
        if baseline is not None and path in baseline:
            old_ino, old_mtime_ns, _old_size = baseline[path]
            if st.st_ino == old_ino and st.st_mtime_ns == old_mtime_ns:
                bad.append(f"stale {name}")
                continue
        if st.st_size < 20:
            bad.append(f"incomplete {name} ({st.st_size} bytes)")
            continue
        try:
            with open(path, "rb") as f:
                head = f.read(8)
                f.seek(-12, os.SEEK_END)
                tail = f.read(12)
        except OSError:
            bad.append(f"unreadable {name}")
            continue
        if head != PNG_SIG or tail != PNG_IEND:
            bad.append(f"incomplete {name} (bad PNG header/IEND)")
    if bad:
        extra = f" (+{len(bad) - 5} more)" if len(bad) > 5 else ""
        return False, ", ".join(bad[:5]) + extra
    return True, str(len(paths))


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_png = sub.add_parser("check-png", help="check PNG signature and IEND trailer on each file")
    p_png.add_argument("files", nargs="+")

    p_lost = sub.add_parser("is-device-lost", help="exit 0 if LOG shows Vulkan device lost")
    p_lost.add_argument("log")
    p_lost.add_argument("--offset", type=int, default=0)
    p_lost.add_argument("--print", dest="show", action="store_true", help="print matching lines")

    p_assert = sub.add_parser(
        "is-vulkan-assert", help="exit 0 if LOG shows VulkanQuery SyncPoint assert"
    )
    p_assert.add_argument("log")

    ns = parser.parse_args(argv)
    if ns.cmd == "check-png":
        ok, info = check_png_files(ns.files)
        print(info)
        return 0 if ok else 1
    if ns.cmd == "is-device-lost":
        lines = file_device_lost_lines(ns.log, start_offset=ns.offset)
        if ns.show:
            for line in lines[:5]:
                print(line)
        return 0 if lines else 1
    if ns.cmd == "is-vulkan-assert":
        return 0 if file_has_vulkan_syncpoint_assert(ns.log) else 1
    return 2


if __name__ == "__main__":
    sys.exit(main())
