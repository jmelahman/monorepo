"""Pure run planner for the Big Sur coastal guardrails (kept import-light for unit tests)."""

RAIL_DZ = -0.12  # m: beam origin below the road centreline height (road z + RAIL_DZ)
MIN_RAIL_PANELS = 4
GAP_BRIDGE_K = 2  # consecutive soft (clearance-only) holes that get bridged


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
