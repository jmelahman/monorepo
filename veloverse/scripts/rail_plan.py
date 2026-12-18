"""Pure run planner for the Big Sur coastal guardrails (kept import-light for unit tests)."""

import math

RAIL_DZ = -0.12  # m: beam origin below the road centreline height (road z + RAIL_DZ)
MIN_RAIL_PANELS = 4
GAP_BRIDGE_K = 2  # consecutive soft (clearance-only) holes that get bridged
RAIL_PANEL_LEN = 3.4925  # m: the xb1icckdw W-beam panel's local +X extent
PANEL_Y_SCALE = -1.0  # mirror the scan across local X so its posts sit behind the beam (seaward)


def rail_beam_z(pz):
    """The beam's z follows the road profile, never the shoulder's ground height."""
    return pz + RAIL_DZ


def plan_rail_runs(stations, min_panels=MIN_RAIL_PANELS, bridge_k=GAP_BRIDGE_K):
    """Group stations into contiguous runs, bridging only short soft holes.

    Each station is a mapping with:
      - "hard": None or a reason (biome, low, inland, ground, turnout, harbour, ...)
      - "soft": bool, True for a clearance-only failure

    A hole made only of soft failures is bridged when it is at most `bridge_k` stations long
    and lies strictly between two valid stations. Hard failures are never bridged, soft holes
    at a run edge are not filled, and runs shorter than `min_panels` are dropped.
    Returns a list of runs (each a list of station mappings, in input order).
    """
    kinds = []
    for s in stations:
        if s.get("hard"):
            kinds.append("hard")
        elif s.get("soft"):
            kinds.append("soft")
        else:
            kinds.append("ok")

    keep = [kind == "ok" for kind in kinds]
    i, n = 0, len(kinds)
    while i < n:
        if kinds[i] != "soft":
            i += 1
            continue
        j = i
        while j < n and kinds[j] == "soft":
            j += 1
        if i > 0 and j < n and kinds[i - 1] == "ok" and kinds[j] == "ok" and j - i <= bridge_k:
            for t in range(i, j):
                keep[t] = True
        i = j

    runs, cur = [], []
    for k, s in zip(keep, stations, strict=True):
        if k:
            cur.append(s)
        elif cur:
            runs.append(cur)
            cur = []
    if cur:
        runs.append(cur)
    return [run for run in runs if len(run) >= min_panels]


def rail_yaw(road_yaw, sea_side):
    """Rail panel yaw: the panel's local +X runs along the road tangent on the seaward side."""
    return road_yaw + (0.0 if sea_side > 0 else 180.0)


def rail_pitch(road_pitch, sea_side):
    """Panel pitch matching rail_yaw's direction along the road grade."""
    return road_pitch if sea_side > 0 else -road_pitch


def exposed_tip(run, yaw_of):
    """The boundary station whose panel has its free beam tip (local x=0) exposed.

    Panels carry their baked post at local +X ~3.445 m. A run's panels extend along local +X
    from each station, so the exposed tip is the run start when +X points along the run and
    the run end when it points back along it."""
    first, last = run[0], run[-1]
    dx = float(last.get("px", 0.0)) - float(first.get("px", 0.0))
    dy = float(last.get("py", 0.0)) - float(first.get("py", 0.0))
    yaw = yaw_of(first)
    ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    return first if ux * dx + uy * dy >= 0.0 else last
