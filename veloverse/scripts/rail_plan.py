"""Pure run planner for the Big Sur coastal guardrails (kept import-light for unit tests)."""

import math

RAIL_DZ = -0.12  # m: beam origin below the road centreline height (road z + RAIL_DZ)
MIN_RAIL_PANELS = 4
GAP_BRIDGE_K = 2  # consecutive soft (clearance-only) holes that get bridged
RAIL_PANEL_LEN = 3.4925  # m: the xb1icckdw W-beam panel's local +X extent
RAIL_POST_X = 3.445  # m: local +X of the baked post in xb1icckdw guardrail panels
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
    at a run edge are not filled. Stations with a sea_side split the run whenever the shoulder
    changes; that split happens before the `min_panels` filter. Runs shorter than `min_panels`
    are then dropped. Returns a list of runs (each a list of station mappings, in input order).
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
            # A shoulder change is a hard physical break: the opposite side's panels face
            # back along the road, so never let them share a run (or bridge across the swap).
            if cur and not _same_sea_side(cur[-1], s):
                runs.append(cur)
                cur = []
            cur.append(s)
        elif cur:
            runs.append(cur)
            cur = []
    if cur:
        runs.append(cur)
    # Apply the minimum run length after every side split, so a short opposite-shoulder stub
    # cannot ride on a long run and a real run keeps its own endpoints.
    return [run for run in runs if len(run) >= min_panels]


def _same_sea_side(a, b):
    """True when two stations sit on the same shoulder (legacy side-less stations match)."""
    sa, sb = a.get("sea_side"), b.get("sea_side")
    if sa is None or sb is None:
        return True
    return (sa > 0.0) == (sb > 0.0)


def rail_yaw(road_yaw, sea_side):
    """Rail panel yaw: the panel's local +X runs along the road tangent on the seaward side."""
    return road_yaw + (0.0 if sea_side > 0 else 180.0)


def rail_pitch(road_pitch, sea_side):
    """Panel pitch matching rail_yaw's direction along the road grade."""
    return road_pitch if sea_side > 0 else -road_pitch


def _station_xy(station):
    """Plan point of a station (the shoulder rail point when present, else its road point)."""
    if "gx" in station and "gy" in station:
        return float(station["gx"]), float(station["gy"])
    return float(station.get("px", 0.0)), float(station.get("py", 0.0))


def _panel_forward_dot(station, other, yaw_of):
    """Dot product of a station panel's local +X with the step to its in-run neighbour."""
    yaw = yaw_of(station)
    ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    sx, sy = _station_xy(station)
    ox, oy = _station_xy(other)
    return ux * (ox - sx) + uy * (oy - sy)


def exposed_tip(run, yaw_of):
    """The boundary station whose panel has its free beam tip (local x=0) exposed.

    Panels carry their baked post at local +X = RAIL_POST_X. Each panel extends along its own
    local +X from its station, so the free tip is the run start when the first panel's +X points
    toward the next station (into the run), otherwise the run end. Using the local neighbour
    step rather than the endpoint chord keeps curved runs correct."""
    if len(run) == 1:
        return run[0]
    return run[0] if _panel_forward_dot(run[0], run[1], yaw_of) >= 0.0 else run[-1]


def terminal_placements(run, yaw_of, pitch_of):
    """Both exposed-end receptor transforms of a run, in world metres and degrees.

    Returns ``{"tip": ..., "far": ...}`` placements. ``tip`` is the free beam end (local x=0)
    and carries the final post + turned-down nose mesh at the boundary station. ``far`` is the
    other end of the run's last panel (local x=RAIL_PANEL_LEN), where the panel's baked post at
    local x=RAIL_POST_X already stands; its nose-only mesh is anchored to that baked post and
    points back into the run. Every transform is built from the boundary panel's own local
    yaw/pitch, never from the run endpoint chord.
    """
    free = exposed_tip(run, yaw_of)
    far = run[-1] if free is run[0] else run[0]
    fx, fy = _station_xy(free)
    fyaw = yaw_of(free)
    fpitch = pitch_of(free)
    tip = {
        "end": "tip",
        "station": free,
        "x": fx,
        "y": fy,
        "z": rail_beam_z(float(free.get("pz", 0.0))),
        "yaw": fyaw % 360.0,
        "pitch": fpitch,
        "has_post": True,
    }
    bx, by = _station_xy(far)
    byaw = yaw_of(far)
    bpitch = pitch_of(far)
    ux, uy = math.cos(math.radians(byaw)), math.sin(math.radians(byaw))
    post_z = rail_beam_z(float(far.get("pz", 0.0))) + math.sin(math.radians(bpitch)) * RAIL_POST_X
    far_end = {
        "end": "far",
        "station": far,
        "x": bx + ux * RAIL_POST_X,
        "y": by + uy * RAIL_POST_X,
        "z": post_z,
        "yaw": (byaw + 180.0) % 360.0,
        "pitch": -bpitch,
        "has_post": False,
    }
    return {"tip": tip, "far": far_end}
