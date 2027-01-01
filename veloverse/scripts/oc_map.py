"""Shared map/level selection helper for Veloverse scripts.

Resolves a map id (e.g. ``harbour_isle``) or UE level path (e.g. ``/Game/World/L_World``) from an
explicit argument or ``OC_MAP`` / ``OC_LEVEL``, defaulting to ``/Game/World/L_World``.
Standard library only so it runs inside ``vv`` and ``nix develop``.
"""

from __future__ import annotations

import json
import os
import sys

DEFAULT_MAP_ID = "harbour_isle"
DEFAULT_LEVEL = "/Game/World/L_World"

# Matches Veloverse/Source/Veloverse/Public/MapDef.h.
MAP_LEVELS: dict[str, str] = {
    "harbour_isle": "/Game/World/L_World",
    "coast_test": "/Game/Coast/L_Coast",
    "central_park": "/Game/CentralPark/L_CentralPark",
    "inner_sound": "/Game/World_v2/L_World_v2",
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


def has_asset_root(src: str) -> str | None:
    """info.json's "asset_root" in the source folder, or None."""
    try:
        with open(os.path.join(src, "info.json")) as f:
            return json.load(f).get("asset_root")
    except (OSError, ValueError):
        return None


def asset_root(src: str, level: str) -> str | None:
    """info.json's "asset_root" in the source folder, or None: a source that keeps every asset it
    generates under its own folder. Such a source must only be built into a level under it, so
    that it can't overwrite another level's roads, maps or materials."""
    root = has_asset_root(src)
    if root and not level.lower().startswith(f"{root.lower()}/"):
        raise ValueError(f"{src} builds only under {root}, not {level}: set OC_LEVEL")
    return root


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
