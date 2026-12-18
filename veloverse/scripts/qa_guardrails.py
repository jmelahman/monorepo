"""Offline QA for the Big Sur coastal guardrails.

Reads features.json and routes.json only, projects every rail panel to the nearest station
on the default route (routes.json["island"]), groups panels into runs and prints the
continuity/height metrics. No Unreal or generator run is needed:

    python scripts/qa_guardrails.py [FEATURES.json] [ROUTES.json]

Without arguments it reads $OC_SRC (default /workspace/ue/world_gen/ride_hub).
"""

import itertools
import json
import math
import os
import statistics
import sys

RAIL_GROUP = "PCHCoast"
RAIL_MESH = "xb1icckdw"  # the two Megascans modular guardrail panel meshes
RUN_GAP_M = 4.5  # panels on a 3 m pitch; more than this starts a new run
GAP_BINS = (0.0, 3.0, 10.0, 30.0, 100.0, 300.0, float("inf"))


GRID_CELL = 16.0  # m; wider than a rail's 3.65 m offset, so the nearest station is within
# the 3x3 block of cells around the panel.


def _nearest_station(line, x, y):
    """Nearest line point to (x, y) using a uniform grid (all coordinates in m)."""
    gx, gy = math.floor(x / GRID_CELL), math.floor(y / GRID_CELL)
    best_i, best_d2 = None, float("inf")
    for ring in (1, 2, 3):
        lo_x, hi_x = gx - ring, gx + ring
        lo_y, hi_y = gy - ring, gy + ring
        for ix in range(lo_x, hi_x + 1):
            for iy in range(lo_y, hi_y + 1):
                if (
                    ring > 1
                    and gx - (ring - 1) <= ix <= gx + (ring - 1)
                    and gy - (ring - 1) <= iy <= gy + (ring - 1)
                ):
                    continue  # already searched in an earlier ring
                for i in _GRID.get((ix, iy), ()):
                    px, py = line[i][0], line[i][1]
                    d2 = (px - x) ** 2 + (py - y) ** 2
                    if d2 < best_d2:
                        best_i, best_d2 = i, d2
        if best_i is not None and best_d2 <= (ring * GRID_CELL) ** 2:
            return best_i
    # Fallback (should be unreachable on the current route): exhaustive scan.
    for i, p in enumerate(line):
        d2 = (p[0] - x) ** 2 + (p[1] - y) ** 2
        if d2 < best_d2:
            best_i, best_d2 = i, d2
    return best_i


_GRID = {}


def _build_grid(line):
    _GRID.clear()
    for i, p in enumerate(line):
        key = (math.floor(p[0] / GRID_CELL), math.floor(p[1] / GRID_CELL))
        _GRID.setdefault(key, []).append(i)


def analyze(features_path, routes_path):
    with open(features_path) as f:
        features = json.load(f)
    with open(routes_path) as f:
        routes = json.load(f)
    line = routes["island"]
    _build_grid(line)

    panels, terminals = [], []
    mirrored = 0
    for item in features["items"]:
        if item[0] != RAIL_GROUP:
            continue
        key = str(item[1])
        x, y, z = item[2] / 100.0, item[3] / 100.0, item[4] / 100.0
        if "pch_rail_terminal" in key:
            terminals.append(_nearest_station(line, x, y))
            continue
        if RAIL_MESH not in key:
            continue
        scale = item[6]
        if isinstance(scale, list) and len(scale) > 1 and scale[1] < 0:
            mirrored += 1
        station = _nearest_station(line, x, y)
        panels.append((station, z))
    panels.sort()

    runs = []
    for station, z in panels:
        if not runs or station - runs[-1][-1][0] > RUN_GAP_M:
            runs.append([(station, z)])
        else:
            runs[-1].append((station, z))

    lengths = [len(r) for r in runs]
    # Centre-to-centre distance along the road between the last panel of one run and the
    # first panel of the next.
    gaps = [runs[i + 1][0][0] - runs[i][-1][0] for i in range(len(runs) - 1)]

    jumps = []
    beam_err = []
    for run in runs:
        for (_, z0), (_, z1) in itertools.pairwise(run):
            jumps.append(abs(z1 - z0))
    for station, z in panels:
        beam_err.append(abs(z - line[station][2]))

    hist = [0] * (len(GAP_BINS) - 1)
    for gap in gaps:
        for b in range(len(hist)):
            if GAP_BINS[b] <= gap < GAP_BINS[b + 1]:
                hist[b] += 1
                break
    labels = ("0-3", "3-10", "10-30", "30-100", "100-300", "300+")
    terminal_runs = sum(
        1
        for run in runs
        if any(abs(ts - run[0][0]) <= 1 or abs(ts - run[-1][0]) <= 1 for ts in terminals)
    )

    return {
        "panels": len(panels),
        "runs": len(runs),
        "min_run": min(lengths) if lengths else 0,
        "median_run": statistics.median(lengths) if lengths else 0,
        "max_run": max(lengths) if lengths else 0,
        "orphan_runs": sum(1 for n in lengths if n < 4),
        "orphan_panels": sum(n for n in lengths if n < 4),
        "gaps": len(gaps),
        "gap_bins": {label: hist[i] for i, label in enumerate(labels)},
        "max_adjacent_z_jump": max(jumps) if jumps else 0.0,
        "max_beam_vs_road_error": max(beam_err) if beam_err else 0.0,
        "mirrored_panels": mirrored,
        "terminals": len(terminals),
        "terminal_runs": terminal_runs,
    }


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if len(argv) > 2:
        raise SystemExit("usage: qa_guardrails.py [FEATURES.json] [ROUTES.json]")
    src = os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub")
    features = argv[0] if len(argv) >= 1 else os.path.join(src, "features.json")
    routes = argv[1] if len(argv) >= 2 else os.path.join(src, "routes.json")
    stats = analyze(features, routes)
    print(json.dumps(stats, indent=2))
    # Compact human-readable summary too.
    print(
        f"panels {stats['panels']}, runs {stats['runs']} "
        f"(min/median/max {stats['min_run']:g}/{stats['median_run']:g}/{stats['max_run']:g}), "
        f"orphans {stats['orphan_runs']} runs / {stats['orphan_panels']} panels, "
        f"gaps {stats['gaps']} {stats['gap_bins']}, "
        f"max adjacent dz {stats['max_adjacent_z_jump']:.2f} m, "
        f"max beam-road error {stats['max_beam_vs_road_error']:.2f} m, "
        f"mirrored {stats['mirrored_panels']}, end terminals {stats['terminals']} "
        f"covering {stats['terminal_runs']} runs"
    )


if __name__ == "__main__":
    main()
