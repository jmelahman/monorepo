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
# The QA groups runs from panel geometry alone (never the planner): a normal panel pitch is
# about 3 m, while swapping shoulders jumps ~8 m across the road and flips panel yaw ~180 deg.
PANEL_GAP_M = 4.0  # physical gap between consecutive panel origins that starts a new run
PANEL_YAW_FLIP_DEG = 120.0  # yaw jump between consecutive panels that starts a new run
RAIL_POST_OFFSET_M = 3.445  # baked post local +X offset on a guardrail panel mesh
TERMINAL_POS_M = 0.45  # expected terminal placement tolerance (mesh origin to item point)
TERMINAL_ANGLE_DEG = 6.0  # yaw/pitch orientation tolerance for each terminal end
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


def _expected_terminals(run):
    """Expected tip/far placements (metres/degrees) from a run's boundary panel geometry."""
    first = run[0]
    if len(run) > 1:
        ux, uy = math.cos(math.radians(first["yaw"])), math.sin(math.radians(first["yaw"]))
        nxt = run[1]
        dot = ux * (nxt["x"] - first["x"]) + uy * (nxt["y"] - first["y"])
    else:
        dot = 0.0
    if dot >= 0.0:
        tip_panel, far_panel = first, run[-1]
    else:
        tip_panel, far_panel = run[-1], first

    tip = {
        "x": tip_panel["x"],
        "y": tip_panel["y"],
        "z": tip_panel["z"],
        "yaw": tip_panel["yaw"] % 360.0,
        "pitch": tip_panel["pitch"],
    }
    ux = math.cos(math.radians(far_panel["yaw"]))
    uy = math.sin(math.radians(far_panel["yaw"]))
    far = {
        "x": far_panel["x"] + ux * RAIL_POST_OFFSET_M,
        "y": far_panel["y"] + uy * RAIL_POST_OFFSET_M,
        "z": far_panel["z"] + math.sin(math.radians(far_panel["pitch"])) * RAIL_POST_OFFSET_M,
        "yaw": (far_panel["yaw"] + 180.0) % 360.0,
        "pitch": -far_panel["pitch"],
    }
    return {"tip": tip, "far": far}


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
        if "pch_rail_terminal_nose" in key:
            terminals.append(
                {
                    "kind": "far",
                    "x": x,
                    "y": y,
                    "z": z,
                    "yaw": float(item[5]),
                    "pitch": float(item[7]) if len(item) > 7 else 0.0,
                }
            )
            continue
        if "pch_rail_terminal" in key:
            terminals.append(
                {
                    "kind": "tip",
                    "x": x,
                    "y": y,
                    "z": z,
                    "yaw": float(item[5]),
                    "pitch": float(item[7]) if len(item) > 7 else 0.0,
                }
            )
            continue
        if RAIL_MESH not in key:
            continue
        scale = item[6]
        if isinstance(scale, list) and len(scale) > 1 and scale[1] < 0:
            mirrored += 1
        station = _nearest_station(line, x, y)
        panels.append(
            {
                "station": station,
                "z": z,
                "x": x,
                "y": y,
                "yaw": float(item[5]),
                "pitch": float(item[7]) if len(item) > 7 else 0.0,
            }
        )
    panels.sort(key=lambda p: p["station"])

    runs = []
    for panel in panels:
        if not runs:
            runs.append([panel])
            continue
        prev = runs[-1][-1]
        gap = math.hypot(panel["x"] - prev["x"], panel["y"] - prev["y"])
        yaw_flip = abs((panel["yaw"] - prev["yaw"] + 180.0) % 360.0 - 180.0)
        if gap > PANEL_GAP_M or yaw_flip > PANEL_YAW_FLIP_DEG:
            runs.append([panel])
        else:
            runs[-1].append(panel)

    lengths = [len(r) for r in runs]
    # Centre-to-centre distance along the road between the last panel of one run and the
    # first panel of the next.
    gaps = [runs[i + 1][0]["station"] - runs[i][-1]["station"] for i in range(len(runs) - 1)]

    jumps = []
    beam_err = []
    for run in runs:
        for p0, p1 in itertools.pairwise(run):
            jumps.append(abs(p1["z"] - p0["z"]))
    for panel in panels:
        beam_err.append(abs(panel["z"] - line[panel["station"]][2]))

    hist = [0] * (len(GAP_BINS) - 1)
    for gap in gaps:
        for b in range(len(hist)):
            if GAP_BINS[b] <= gap < GAP_BINS[b + 1]:
                hist[b] += 1
                break
    labels = ("0-3", "3-10", "10-30", "30-100", "100-300", "300+")

    # Every independent physical run must have both exposed ends terminated in the correct
    # local orientation. Compute the expected placements here from the boundary panels' own
    # transforms and the panel's baked post offset, without reusing the planner.
    matched = [False] * len(terminals)
    missing_ends = 0
    misoriented_ends = 0
    matched_ends = 0
    terminal_runs = 0
    for run in runs:
        expected = _expected_terminals(run)
        run_ok = True
        for end in ("tip", "far"):
            exp = expected[end]
            best_i, best_d = None, float("inf")
            for i, term in enumerate(terminals):
                if matched[i] or term["kind"] != end:
                    continue
                d = math.sqrt(
                    (term["x"] - exp["x"]) ** 2
                    + (term["y"] - exp["y"]) ** 2
                    + (term["z"] - exp["z"]) ** 2
                )
                if d < best_d:
                    best_i, best_d = i, d
            if best_i is None or best_d > TERMINAL_POS_M:
                missing_ends += 1
                run_ok = False
                continue
            matched[best_i] = True
            term = terminals[best_i]
            yaw_err = abs((term["yaw"] - exp["yaw"] + 180.0) % 360.0 - 180.0)
            pitch_err = abs((term["pitch"] - exp["pitch"] + 180.0) % 360.0 - 180.0)
            if yaw_err > TERMINAL_ANGLE_DEG or pitch_err > TERMINAL_ANGLE_DEG:
                misoriented_ends += 1
                run_ok = False
            else:
                matched_ends += 1
        if run_ok:
            terminal_runs += 1
    extra_terminals = sum(not m for m in matched)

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
        "terminal_tips": sum(1 for t in terminals if t["kind"] == "tip"),
        "terminal_fars": sum(1 for t in terminals if t["kind"] == "far"),
        "terminal_ends": matched_ends,
        "terminal_runs": terminal_runs,
        "missing_terminal_ends": missing_ends,
        "misoriented_terminals": misoriented_ends,
        "extra_terminals": extra_terminals,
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
        f"({stats['terminal_tips']} tips + {stats['terminal_fars']} far noses), "
        f"{stats['terminal_ends']} oriented ends covering {stats['terminal_runs']} runs, "
        f"missing {stats['missing_terminal_ends']}, "
        f"misoriented {stats['misoriented_terminals']}, extra {stats['extra_terminals']}"
    )


if __name__ == "__main__":
    main()
