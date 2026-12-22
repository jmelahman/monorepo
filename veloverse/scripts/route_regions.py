"""Pure helpers for route region boundaries snapped onto named road-graph nodes.

Shared by `climb_world.py` (when writing `DA_RideTrack` / `DA_Route_*` in Unreal) and
`oc.py route-regions` (which prints the real in-game boundaries without Unreal).
"""

import itertools
import json
import math
import os

import cache_dir

DEFAULT_SRC = "/workspace/ue/world_gen/ride_hub"
HOST_FALLBACK_SRC = os.path.join(cache_dir.ue_dir(), "world_gen/ride_hub")


def default_src():
    """The ride_hub directory to read: $OC_SRC, then /workspace/ue, then the host cache."""
    if os.environ.get("OC_SRC"):
        return os.environ["OC_SRC"]
    if os.path.isdir(DEFAULT_SRC):
        return DEFAULT_SRC
    if os.path.isdir(HOST_FALLBACK_SRC):
        return HOST_FALLBACK_SRC
    return DEFAULT_SRC


def _along(centre):
    """Cumulative XY metres along `centre`."""
    along = [0.0]
    for a, b in itertools.pairwise(centre):
        along.append(along[-1] + math.hypot(b[0] - a[0], b[1] - a[1]))
    return along


def snap_stretches_with_raw(centre, raw_stretches, network):
    """Return [(name, snapped_m, raw_m), ...] using the level build's junction-snapping rules.

    Each transition after index 0 snaps to the nearest named road-graph node hit along `centre`
    within 2500 m, staying at least 250 m clear of the previous boundary and the route end.
    """
    if not network or not raw_stretches or len(centre) < 2:
        runs, at = [], 0.0
        for name, metres in raw_stretches:
            runs.append((name, at, at))
            at += float(metres)
        return runs
    nodes = [n for n in network.get("nodes", ()) if n.get("named")]
    # Metres along the centre at each point: the stretches are in metres, whatever the spacing.
    along = _along(centre)
    hits = []
    for n in nodes:
        nx, ny = n["xyz"][0], n["xyz"][1]
        in_zone, best_d, best_m = False, 65.0**2, 0.0
        for i in range(0, len(centre), 10):
            d = (centre[i][0] - nx) ** 2 + (centre[i][1] - ny) ** 2
            if d <= 65.0**2:
                if not in_zone or d < best_d:
                    in_zone, best_d, best_m = True, d, along[i]
            elif in_zone:
                hits.append(best_m)
                in_zone, best_d = False, 65.0**2
        if in_zone:
            hits.append(best_m)
    hits.sort()
    runs, at, total = [], 0.0, along[-1]
    for idx, (name, metres) in enumerate(raw_stretches):
        if idx == 0:
            snapped = 0.0
        else:
            prev_m = runs[-1][1]
            cands = [h for h in hits if prev_m + 250.0 < h < total - 250.0]
            best = min(cands, key=lambda h: abs(h - at)) if cands else at
            snapped = best if abs(best - at) <= 2500.0 else at
            if snapped <= prev_m + 250.0 or snapped >= total - 250.0:
                # No junction to snap to: keep the region where it falls, unsnapped.
                snapped = at
                if not prev_m < at < total:
                    print(f"OC stretch {name} at {at:.0f} m, past the {total:.0f} m route: dropped")
                    at += float(metres)
                    continue
        if not runs or runs[-1][0] != name:
            runs.append((name, snapped, at))
        at += float(metres)
    return runs


def snap_stretches_to_nodes(centre, raw_stretches, network):
    """Snaps every region transition (after index 0) onto the nearest named road-graph node
    along `centre` so every route's region boundaries align cleanly with road junctions."""
    return [
        (name, snapped)
        for name, snapped, _raw in snap_stretches_with_raw(centre, raw_stretches, network)
    ]


def route_boundaries(info, routes, route_key=None):
    """Return [{key, title, total_m, boundaries: [(name, snapped_m, raw_m), ...]}, ...].

    Uses the same centreline selection as `climb_world.track()`: `routes["island"]` for the
    default ride (`rides[0]`), and `routes["routes"][key]` for every other ride.
    """
    rides = info.get("rides") or ([info["ride"]] if info.get("ride") else [])
    if route_key is not None:
        known = [r["key"] for r in rides]
        if route_key not in known:
            raise ValueError(f"unknown route {route_key!r}; expected one of: {', '.join(known)}")
    network = routes.get("network")
    out = []
    for idx, ride in enumerate(rides):
        key = ride["key"]
        if route_key is not None and key != route_key:
            continue
        centre = routes["island"] if idx == 0 else routes["routes"][key]
        total_m = _along(centre)[-1] if len(centre) >= 2 else 0.0
        boundaries = snap_stretches_with_raw(centre, ride["stretches"], network)
        out.append(
            {
                "key": key,
                "title": ride["title"],
                "total_m": total_m,
                "boundaries": boundaries,
            }
        )
    return out


def format_route_boundaries(entries):
    """Human-readable table of snapped region boundaries, showing info.json values when changed."""
    blocks = []
    for entry in entries:
        lines = [f"{entry['key']}: {entry['title']} ({entry['total_m']:,.0f} m)"]
        for name, snapped, raw in entry["boundaries"]:
            snapped_i, raw_i = round(snapped), round(raw)
            line = f"  {snapped_i:>7,} m  {name}"
            if snapped_i != raw_i:
                line += f"  (info.json: {raw_i:,} m, {snapped_i - raw_i:+,} m)"
            lines.append(line)
        blocks.append("\n".join(lines))
    return "\n\n".join(blocks)


def load_source(src):
    """Read `info.json` and `routes.json` from `src`."""
    with open(os.path.join(src, "info.json")) as f:
        info = json.load(f)
    with open(os.path.join(src, "routes.json")) as f:
        routes = json.load(f)
    return info, routes
