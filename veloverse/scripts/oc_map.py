"""Shared map/level selection helper for Veloverse scripts.

Resolves a map id (e.g. ``harbour_isle``) or UE level path (e.g. ``/Game/World/L_World``) from an
explicit argument or ``OC_MAP`` / ``OC_LEVEL``, defaulting to ``/Game/World/L_World``.
Standard library only so it runs inside ``vv`` and ``nix develop``.
"""

from __future__ import annotations

import os
import sys

DEFAULT_MAP_ID = "harbour_isle"
DEFAULT_LEVEL = "/Game/World/L_World"

# Matches Veloverse/Source/Veloverse/Public/MapDef.h.
MAP_LEVELS: dict[str, str] = {
    "harbour_isle": "/Game/World/L_World",
    "coast_test": "/Game/Coast/L_Coast",
}

DEFAULT_MENU_OUT: dict[str, str] = {
    "harbour_isle": "/workspace/ue/Veloverse/Content/Menu",
}


def resolve_level(value: str | None = None) -> str:
    """Return the UE level package path for a map id, level path, or default world."""
    raw = value if value is not None else (os.environ.get("OC_MAP") or os.environ.get("OC_LEVEL"))
    if not raw:
        return DEFAULT_LEVEL
    raw = raw.strip()
    if not raw:
        return DEFAULT_LEVEL
    if raw.startswith("/Game/"):
        return raw.split(".", 1)[0]
    key = raw.lower()
    if key in MAP_LEVELS:
        return MAP_LEVELS[key]
    raise ValueError(
        f"unknown map '{raw}'; pass a /Game/... level path or one of {sorted(MAP_LEVELS)}"
    )


def default_menu_out(map_id: str | None = None) -> str:
    """Return the default Content/Menu output folder for a map id."""
    key = (map_id or os.environ.get("OC_MAP_ID") or DEFAULT_MAP_ID).strip().lower()
    return DEFAULT_MENU_OUT.get(key, f"/workspace/ue/Veloverse/Content/Menu/maps/{key}")


def main(argv: list[str]) -> int:
    value = argv[1] if len(argv) > 1 else None
    print(resolve_level(value))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
