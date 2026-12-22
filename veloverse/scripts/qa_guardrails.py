"""Offline QA for the Big Sur coastal guardrails.

Reads features.json and routes.json only, projects every rail panel to the nearest station
on the default route (routes.json["island"]), groups panels into runs and prints the
continuity/height/scale/terminal metrics. Real W-beam start/end bounds are read from the local
Megascans FBX when available (otherwise the measured constants from xb1icckdw_00/02_LOD0 are
used). Exits non-zero if any hard check fails.

    python scripts/qa_guardrails.py [FEATURES.json] [ROUTES.json]

Without arguments it reads $OC_SRC (default /workspace/ue/world_gen/ride_hub).
"""

import json
import math
import os
import statistics
import struct
import sys
import zlib

import cache_dir

RAIL_GROUP = "PCHCoast"
RAIL_MESH = "xb1icckdw"  # the two Megascans modular guardrail panel meshes
BENT_MESH_PREFIX = "pch_rail_bent_"  # quantized curved guardrail panels
# Measured W-beam X bounds from Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx (40<y_up<56,
# z_front>0.5 cm, excluding the baked post). _000 runs 7.36..348.97 cm, _002 runs 7.36..348.29 cm.
FALLBACK_BEAM_START_X_M = 0.0736
FALLBACK_BEAM_END_X_M = 3.4829
RAIL_BEAM_LAP_M = 0.06  # target shingle overlap between neighbouring W-beams
RAIL_POST_OFFSET_M = 3.445  # baked post local +X offset on a straight panel mesh
RAIL_BEAM_TOP_Z_M = 0.657  # W-beam top height above panel origin (measured from _000 FBX)

# The QA groups runs from panel geometry alone (never the planner): consecutive joint-fitted
# panels share an anchor (0 m apart) while older station-placed panels sit ~3 m apart; swapping
# shoulders jumps ~8 m across the road and flips panel yaw ~180 deg.
PANEL_GAP_M = 4.0  # physical origin/endpoint gap that starts a new run
PANEL_YAW_FLIP_DEG = 120.0  # yaw jump between consecutive panels that starts a new run

# Hard pass/fail thresholds (ticket done-when criteria).
MIN_RUN_PANELS = 4
MAX_BEAM_GAP_M = 0.01  # +1 cm daylight slit between real beam ends fails
MAX_BEAM_OVERLAP_M = 0.15  # > 15 cm smashed overlap fails (normal W-beam lap is ~6 cm)
MAX_ANCHOR_SEP_M = 0.01  # 1 cm separation between shared anchor joints fails
MAX_TOP_STEP_M = 0.01  # 1 cm vertical step between adjacent W-beam tops fails
MAX_KINK_DEG = 3.0  # 3 deg 3D tangent kink between adjacent panels fails
SCALE_MIN = 0.97  # -3% panel length scale floor
SCALE_MAX = 1.03  # +3% panel length scale ceiling

TERMINAL_POS_M = 0.45  # expected terminal placement tolerance (mesh origin to item point)
TERMINAL_ANGLE_DEG = 6.0  # yaw/pitch orientation tolerance for each terminal end
GAP_BINS = (0.0, 3.0, 10.0, 30.0, 100.0, 300.0, float("inf"))

GRID_CELL = 16.0  # m; wider than a rail's 3.65 m offset, so the nearest station is near.
_GRID = {}
_FBX_BOUNDS_CACHE = {}


def _measure_fbx_beam_bounds(features_path):
    """Measure conservative W-beam start/end X (m) from the local Megascans FBX if present.

    Checks both xb1icckdw_00_LOD0 and xb1icckdw_02_LOD0 in the mid-beam band (40<y_up<56 cm,
    z_front>0.5 cm) so the baked post is excluded. Returns (start_m, end_m, source).
    """
    src_dir = os.path.dirname(os.path.abspath(features_path))
    candidates = [
        os.path.join(
            os.environ.get("OC_FAB_PREP", ""),
            "coast/modular_metal_guardrail_kit/mesh/Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx",
        ),
        os.path.join(
            os.path.dirname(os.path.dirname(src_dir)),
            "fab_prep/coast/modular_metal_guardrail_kit/mesh/"
            "Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx",
        ),
        os.path.join(
            cache_dir.ue_dir(),
            "fab_prep/coast/modular_metal_guardrail_kit/mesh/"
            "Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx",
        ),
    ]
    fbx_path = next((p for p in candidates if p and os.path.isfile(p)), None)
    if fbx_path is None:
        return FALLBACK_BEAM_START_X_M, FALLBACK_BEAM_END_X_M, "fallback"
    if fbx_path in _FBX_BOUNDS_CACHE:
        return _FBX_BOUNDS_CACHE[fbx_path]

    with open(fbx_path, "rb") as f:
        data = f.read()
    if data[:20] != b"Kaydara FBX Binary  ":
        return FALLBACK_BEAM_START_X_M, FALLBACK_BEAM_END_X_M, "fallback"
    ver = struct.unpack_from("<I", data, 23)[0]

    def read_node(pos):
        if ver >= 7500:
            end_off, num_props, _ = struct.unpack_from("<QQQ", data, pos)
            pos += 24
        else:
            end_off, num_props, _ = struct.unpack_from("<III", data, pos)
            pos += 12
        if end_off == 0:
            return None, pos
        nl = data[pos]
        pos += 1
        name = data[pos : pos + nl].decode("utf-8", errors="replace")
        pos += nl
        props = []
        for _ in range(num_props):
            t = chr(data[pos])
            pos += 1
            if t == "Y":
                v = struct.unpack_from("<h", data, pos)[0]
                pos += 2
            elif t == "C":
                v = data[pos] != 0
                pos += 1
            elif t == "I":
                v = struct.unpack_from("<i", data, pos)[0]
                pos += 4
            elif t == "F":
                v = struct.unpack_from("<f", data, pos)[0]
                pos += 4
            elif t == "D":
                v = struct.unpack_from("<d", data, pos)[0]
                pos += 8
            elif t == "L":
                v = struct.unpack_from("<q", data, pos)[0]
                pos += 8
            elif t in ("S", "R"):
                n = struct.unpack_from("<I", data, pos)[0]
                pos += 4
                v = data[pos : pos + n]
                if t == "S":
                    v = v.decode("utf-8", errors="replace")
                pos += n
            elif t in ("f", "d", "l", "i", "b"):
                arr_len, enc, comp_len = struct.unpack_from("<III", data, pos)
                pos += 12
                raw = data[pos : pos + comp_len]
                pos += comp_len
                if enc == 1:
                    raw = zlib.decompress(raw)
                v = (t, arr_len, raw)
            else:
                raise ValueError(f"unsupported FBX property type {t!r}")
            props.append(v)
        children = []
        while pos < end_off:
            child, pos = read_node(pos)
            if child is None:
                break
            children.append(child)
        return (name, props, children), end_off

    pos = 27
    starts, ends = [], []
    while pos < len(data):
        node, pos = read_node(pos)
        if node is None:
            break
        if node[0] != "Objects":
            continue
        for c in node[2]:
            gname = str(c[1][1]) if len(c[1]) > 1 else ""
            if c[0] != "Geometry" or ("00_LOD0" not in gname and "02_LOD0" not in gname):
                continue
            gp = {x[0]: x for x in c[2]}
            vt, vc, vb = gp["Vertices"][1][0]
            vs = struct.unpack(f"<{vc}{vt}", vb)
            xs, ys, zs = vs[0::3], vs[1::3], vs[2::3]
            mid_l = [
                xs[i]
                for i in range(len(xs))
                if 40.0 < ys[i] < 56.0 and zs[i] > 0.5 and xs[i] < 20.0
            ]
            mid_r = [
                xs[i]
                for i in range(len(xs))
                if 40.0 < ys[i] < 56.0 and zs[i] > 0.5 and xs[i] > 335.0
            ]
            if mid_l and mid_r:
                starts.append(min(mid_l) / 100.0)
                ends.append(max(mid_r) / 100.0)
    if not starts or not ends:
        return FALLBACK_BEAM_START_X_M, FALLBACK_BEAM_END_X_M, "fallback"
    # Conservative: latest start and earliest end guarantee no daylight on either scan variant.
    res = (max(starts), min(ends), "fbx")
    _FBX_BOUNDS_CACHE[fbx_path] = res
    return res


def _build_grid(line):
    _GRID.clear()
    for i, p in enumerate(line):
        key = (math.floor(p[0] / GRID_CELL), math.floor(p[1] / GRID_CELL))
        _GRID.setdefault(key, []).append(i)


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
                    continue
                for i in _GRID.get((ix, iy), ()):
                    px, py = line[i][0], line[i][1]
                    d2 = (px - x) ** 2 + (py - y) ** 2
                    if d2 < best_d2:
                        best_i, best_d2 = i, d2
        if best_i is not None and best_d2 <= (ring * GRID_CELL) ** 2:
            return best_i
    for i, p in enumerate(line):
        d2 = (p[0] - x) ** 2 + (p[1] - y) ** 2
        if d2 < best_d2:
            best_i, best_d2 = i, d2
    return best_i


def _parse_bent_angle(key):
    """Signed local bend angle (degrees) encoded in a bent mesh key, else None."""
    if BENT_MESH_PREFIX not in key:
        return None
    tag = key[key.index(BENT_MESH_PREFIX) + len(BENT_MESH_PREFIX) :]
    if len(tag) < 4 or tag[0] not in "pm":
        return None
    try:
        tenths = int(tag[1:4])
    except ValueError:
        return None
    return (tenths if tag[0] == "p" else -tenths) / 10.0


def _span_chord(theta_deg, span_m):
    rad = abs(math.radians(theta_deg))
    if rad < 1e-9:
        return span_m
    return span_m * math.sin(rad / 2.0) / (rad / 2.0)


def _axes(panel):
    yaw = math.radians(panel["yaw"])
    pitch = math.radians(panel["pitch"])
    cy, sy = math.cos(yaw), math.sin(yaw)
    cp, sp = math.cos(pitch), math.sin(pitch)
    ax = (cp * cy, cp * sy, sp)
    ay = (-sy, cy, 0.0)
    az = (-sp * cy, -sp * sy, cp)
    return ax, ay, az


def _local_point(panel, lx, ly=0.0, lz=0.0):
    ax, ay, az = _axes(panel)
    sx, sy, sz = panel["sx"], panel["sy"], panel["sz"]
    origin = (panel["x"], panel["y"], panel["z"])
    return tuple(
        origin[i] + ax[i] * (sx * lx) + ay[i] * (sy * ly) + az[i] * (sz * lz) for i in range(3)
    )


def _panel_tangent_yaw(panel, at_end=False):
    rad = math.radians(panel["theta_local"]) / 2.0
    sy = panel["sy"]
    sign_y = sy if at_end else -sy
    offset = math.degrees(math.atan2(sign_y * math.sin(rad), math.cos(rad)))
    return (panel["yaw"] + offset) % 360.0


def _tangent_vec(panel, at_end=False):
    yr = math.radians(_panel_tangent_yaw(panel, at_end=at_end))
    pr = math.radians(panel["pitch"])
    return (math.cos(pr) * math.cos(yr), math.cos(pr) * math.sin(yr), math.sin(pr))


def _beam_point(panel, at_end, anchor_start_x, span_m, half_lap, lz=0.0):
    """Real world point of a panel's beam start/end (including bent tangent lap extension)."""
    if at_end:
        base = _local_point(panel, anchor_start_x + panel["base_chord"], 0.0, lz)
        t = _tangent_vec(panel, at_end=True)
        sign = 1.0
    else:
        base = _local_point(panel, anchor_start_x, 0.0, lz)
        t = _tangent_vec(panel, at_end=False)
        sign = -1.0
    ext = panel["sx"] * half_lap
    return tuple(base[i] + sign * t[i] * ext for i in range(3))


def _wrap180(deg):
    return (deg + 180.0) % 360.0 - 180.0


def _bent_post_local_xy(theta_deg, anchor_start_x, span_m):
    rad = math.radians(theta_deg)
    if abs(rad) < 1e-9:
        return RAIL_POST_OFFSET_M, 0.0
    base_chord = _span_chord(theta_deg, span_m)
    radius = span_m / rad
    cx = anchor_start_x + base_chord * 0.5
    cy = radius * math.cos(rad * 0.5)
    u = (RAIL_POST_OFFSET_M - anchor_start_x) / span_m
    ang = -math.pi * 0.5 - rad * 0.5 + rad * u
    return cx + radius * math.cos(ang), cy + radius * math.sin(ang)


def _expected_terminals(run, anchor_start_x, span_m):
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
        "yaw": _panel_tangent_yaw(tip_panel, at_end=False),
        "pitch": tip_panel["pitch"],
    }
    px, py = _bent_post_local_xy(far_panel["theta_local"], anchor_start_x, span_m)
    post_pt = _local_point(far_panel, px, py, 0.0)
    far = {
        "x": post_pt[0],
        "y": post_pt[1],
        "z": post_pt[2],
        "yaw": (_panel_tangent_yaw(far_panel, at_end=True) + 180.0) % 360.0,
        "pitch": -far_panel["pitch"],
    }
    return {"tip": tip, "far": far}


def _check_failures(stats):
    """Return a list of human-readable failure messages for any violated guardrail threshold."""
    fails = []
    if stats["orphan_runs"] > 0:
        fails.append(
            f"orphan runs < {MIN_RUN_PANELS} panels: "
            f"{stats['orphan_runs']} runs / {stats['orphan_panels']} panels"
        )
    if stats["joints_over_gap_1cm"] > 0:
        fails.append(
            f"real beam-end gap > {MAX_BEAM_GAP_M * 100:.0f} cm: "
            f"{stats['joints_over_gap_1cm']} joints "
            f"(max gap {stats['max_beam_gap_m'] * 100:.2f} cm)"
        )
    if stats["joints_over_overlap"] > 0:
        fails.append(
            f"real beam-end overlap > {MAX_BEAM_OVERLAP_M * 100:.0f} cm: "
            f"{stats['joints_over_overlap']} joints "
            f"(min gap {stats['min_beam_gap_m'] * 100:.2f} cm)"
        )
    if stats["joints_over_anchor_1cm"] > 0:
        fails.append(
            f"shared anchor separation > {MAX_ANCHOR_SEP_M * 100:.0f} cm: "
            f"{stats['joints_over_anchor_1cm']} joints "
            f"(max {stats['max_gap_3d_m'] * 100:.2f} cm)"
        )
    if stats["joints_over_top_step_1cm"] > 0:
        fails.append(
            f"beam-top step > {MAX_TOP_STEP_M * 100:.0f} cm: "
            f"{stats['joints_over_top_step_1cm']} joints "
            f"(max {stats['max_top_step_m'] * 100:.2f} cm)"
        )
    if stats["joints_over_kink_3deg"] > 0:
        fails.append(
            f"joint kink > {MAX_KINK_DEG:.1f} deg: "
            f"{stats['joints_over_kink_3deg']} joints "
            f"(max {stats['max_kink_deg']:.2f} deg)"
        )
    if stats["negative_scale_panels"] > 0:
        fails.append(
            f"negative-determinant panel scale (renders black in -game): "
            f"{stats['negative_scale_panels']} panels"
        )
    if stats["scale_out_of_band"] > 0:
        fails.append(
            f"panel scale outside [{SCALE_MIN:.2f}, {SCALE_MAX:.2f}]: "
            f"{stats['scale_out_of_band']} panels "
            f"(range {stats['min_scale_x']:.4f}..{stats['max_scale_x']:.4f})"
        )
    if stats["missing_terminal_ends"] > 0:
        fails.append(f"missing terminal ends: {stats['missing_terminal_ends']}")
    if stats["misoriented_terminals"] > 0:
        fails.append(f"misoriented terminals: {stats['misoriented_terminals']}")
    if stats["extra_terminals"] > 0:
        fails.append(f"extra terminals: {stats['extra_terminals']}")
    return fails


def analyze(features_path, routes_path):
    beam_start_x, beam_end_x, bounds_src = _measure_fbx_beam_bounds(features_path)
    half_lap = RAIL_BEAM_LAP_M * 0.5
    anchor_start_x = beam_start_x + half_lap
    span_m = beam_end_x - beam_start_x - RAIL_BEAM_LAP_M

    with open(features_path) as f:
        features = json.load(f)
    with open(routes_path) as f:
        routes = json.load(f)
    line = routes["island"]
    _build_grid(line)

    panels, terminals = [], []
    mirrored = 0
    negative_det = 0
    bent_panels = 0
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
        theta_local = _parse_bent_angle(key)
        is_bent = theta_local is not None
        if not is_bent and RAIL_MESH not in key:
            continue
        if is_bent:
            bent_panels += 1
        else:
            theta_local = 0.0
        raw_scale = item[6]
        if isinstance(raw_scale, list):
            sx = float(raw_scale[0])
            sy = float(raw_scale[1]) if len(raw_scale) > 1 else sx
            sz = float(raw_scale[2]) if len(raw_scale) > 2 else sx
        else:
            sx = sy = sz = float(raw_scale)
        if sy < 0:
            mirrored += 1
        if sx * sy * sz <= 0:
            negative_det += 1
        station = _nearest_station(line, x, y)
        panels.append(
            {
                "station": station,
                "z": z,
                "x": x,
                "y": y,
                "yaw": float(item[5]),
                "pitch": float(item[7]) if len(item) > 7 else 0.0,
                "sx": sx,
                "sy": sy,
                "sz": sz,
                "theta_local": theta_local,
                "is_bent": is_bent,
                "base_chord": _span_chord(theta_local, span_m),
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
        yaw_flip = abs(_wrap180(panel["yaw"] - prev["yaw"]))
        if gap > PANEL_GAP_M or yaw_flip > PANEL_YAW_FLIP_DEG:
            runs.append([panel])
        else:
            runs[-1].append(panel)

    lengths = [len(r) for r in runs]
    gaps = [runs[i + 1][0]["station"] - runs[i][-1]["station"] for i in range(len(runs) - 1)]

    jumps = []
    beam_err = []
    beam_gaps = []
    anchor_seps = []
    top_steps = []
    kinks_deg = []
    chord_kinks_deg = []
    straight_bent_switches = 0
    for run in runs:
        if len(run) >= 2:
            ax0, _, _ = _axes(run[0])
            step0 = (
                run[1]["x"] - run[0]["x"],
                run[1]["y"] - run[0]["y"],
                run[1]["z"] - run[0]["z"],
            )
            fwd = sum(ax0[i] * step0[i] for i in range(3)) >= 0.0
            for j in range(len(run) - 1):
                p0, p1 = (run[j], run[j + 1]) if fwd else (run[j + 1], run[j])
                if p0["is_bent"] != p1["is_bent"]:
                    straight_bent_switches += 1
                jumps.append(abs(p1["z"] - p0["z"]))
                ax0, _, _ = _axes(p0)
                ax1, _, _ = _axes(p1)
                t0 = _tangent_vec(p0, at_end=True)
                t1 = _tangent_vec(p1, at_end=False)
                # Shared anchor separation (0 cm when fitted exactly between shared joints).
                a_end0 = _local_point(p0, anchor_start_x + p0["base_chord"], 0.0, 0.0)
                a_start1 = _local_point(p1, anchor_start_x, 0.0, 0.0)
                anchor_seps.append(math.dist(a_end0, a_start1))
                # Real W-beam end -> next W-beam start gap (>0 = daylight slit, <0 = lap).
                b_end0 = _beam_point(p0, True, anchor_start_x, span_m, half_lap)
                b_start1 = _beam_point(p1, False, anchor_start_x, span_m, half_lap)
                diff = tuple(b_start1[m] - b_end0[m] for m in range(3))
                beam_gaps.append(sum(diff[m] * t0[m] for m in range(3)))
                # Beam-top step measured at the shared anchor.
                top0 = _local_point(p0, anchor_start_x + p0["base_chord"], 0.0, RAIL_BEAM_TOP_Z_M)
                top1 = _local_point(p1, anchor_start_x, 0.0, RAIL_BEAM_TOP_Z_M)
                top_steps.append(abs(top1[2] - top0[2]))
                dot = max(-1.0, min(1.0, sum(t0[m] * t1[m] for m in range(3))))
                cdot = max(-1.0, min(1.0, sum(ax0[m] * ax1[m] for m in range(3))))
                kinks_deg.append(math.degrees(math.acos(dot)))
                chord_kinks_deg.append(math.degrees(math.acos(cdot)))
    for panel in panels:
        beam_err.append(abs(panel["z"] - line[panel["station"]][2]))

    scales_x = [p["sx"] for p in panels]
    scale_out = sum(1 for sx in scales_x if sx < SCALE_MIN or sx > SCALE_MAX)

    hist = [0] * (len(GAP_BINS) - 1)
    for gap in gaps:
        for b in range(len(hist)):
            if GAP_BINS[b] <= gap < GAP_BINS[b + 1]:
                hist[b] += 1
                break
    labels = ("0-3", "3-10", "10-30", "30-100", "100-300", "300+")

    matched = [False] * len(terminals)
    missing_ends = 0
    misoriented_ends = 0
    matched_ends = 0
    terminal_runs = 0
    for run in runs:
        expected = _expected_terminals(run, anchor_start_x, span_m)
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
            yaw_err = abs(_wrap180(term["yaw"] - exp["yaw"]))
            pitch_err = abs(_wrap180(term["pitch"] - exp["pitch"]))
            if yaw_err > TERMINAL_ANGLE_DEG or pitch_err > TERMINAL_ANGLE_DEG:
                misoriented_ends += 1
                run_ok = False
            else:
                matched_ends += 1
        if run_ok:
            terminal_runs += 1
    extra_terminals = sum(not m for m in matched)

    joints_over_gap = sum(1 for bg in beam_gaps if bg > MAX_BEAM_GAP_M)
    joints_over_overlap = sum(1 for bg in beam_gaps if bg < -MAX_BEAM_OVERLAP_M)
    joints_over_anchor = sum(1 for sep in anchor_seps if sep > MAX_ANCHOR_SEP_M)
    joints_over_top = sum(1 for ts in top_steps if ts > MAX_TOP_STEP_M)
    joints_over_kink = sum(1 for kk in kinks_deg if kk > MAX_KINK_DEG)

    stats = {
        "beam_bounds_source": bounds_src,
        "beam_start_x_m": round(beam_start_x, 4),
        "beam_end_x_m": round(beam_end_x, 4),
        "panels": len(panels),
        "bent_panels": bent_panels,
        "straight_bent_switches": straight_bent_switches,
        "runs": len(runs),
        "min_run": min(lengths) if lengths else 0,
        "median_run": statistics.median(lengths) if lengths else 0,
        "max_run": max(lengths) if lengths else 0,
        "orphan_runs": sum(1 for n in lengths if n < MIN_RUN_PANELS),
        "orphan_panels": sum(n for n in lengths if n < MIN_RUN_PANELS),
        "gaps": len(gaps),
        "gap_bins": {label: hist[i] for i, label in enumerate(labels)},
        "joints": len(beam_gaps),
        "min_beam_gap_m": min(beam_gaps) if beam_gaps else 0.0,
        "max_beam_gap_m": max(beam_gaps) if beam_gaps else 0.0,
        "max_abs_gap_along_m": max(abs(bg) for bg in beam_gaps) if beam_gaps else 0.0,
        "max_gap_3d_m": max(anchor_seps) if anchor_seps else 0.0,
        "max_top_step_m": max(top_steps) if top_steps else 0.0,
        "max_kink_deg": max(kinks_deg) if kinks_deg else 0.0,
        "max_chord_kink_deg": max(chord_kinks_deg) if chord_kinks_deg else 0.0,
        "joints_over_gap_1cm": joints_over_gap,
        "joints_over_overlap": joints_over_overlap,
        "joints_over_anchor_1cm": joints_over_anchor,
        "joints_over_top_step_1cm": joints_over_top,
        "joints_over_kink_3deg": joints_over_kink,
        "min_scale_x": min(scales_x) if scales_x else 0.0,
        "max_scale_x": max(scales_x) if scales_x else 0.0,
        "scale_out_of_band": scale_out,
        "max_adjacent_z_jump": max(jumps) if jumps else 0.0,
        "max_beam_vs_road_error": max(beam_err) if beam_err else 0.0,
        "mirrored_panels": mirrored,
        "negative_scale_panels": negative_det,
        "terminals": len(terminals),
        "terminal_tips": sum(1 for t in terminals if t["kind"] == "tip"),
        "terminal_fars": sum(1 for t in terminals if t["kind"] == "far"),
        "terminal_ends": matched_ends,
        "terminal_runs": terminal_runs,
        "missing_terminal_ends": missing_ends,
        "misoriented_terminals": misoriented_ends,
        "extra_terminals": extra_terminals,
    }
    stats["failures"] = _check_failures(stats)
    return stats


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if len(argv) > 2:
        raise SystemExit("usage: qa_guardrails.py [FEATURES.json] [ROUTES.json]")
    src = os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub")
    features = argv[0] if len(argv) >= 1 else os.path.join(src, "features.json")
    routes = argv[1] if len(argv) >= 2 else os.path.join(src, "routes.json")
    stats = analyze(features, routes)
    print(json.dumps(stats, indent=2))
    print(
        f"bounds {stats['beam_bounds_source']} "
        f"[{stats['beam_start_x_m']:.4f}, {stats['beam_end_x_m']:.4f}] m, "
        f"panels {stats['panels']} ({stats['bent_panels']} bent, "
        f"{stats['straight_bent_switches']} straight/bent switches), runs {stats['runs']} "
        f"(min/median/max {stats['min_run']:g}/{stats['median_run']:g}/{stats['max_run']:g}), "
        f"orphans {stats['orphan_runs']} runs / {stats['orphan_panels']} panels, "
        f"joints {stats['joints']}: "
        f"beam gap {stats['min_beam_gap_m'] * 100:+.2f}..{stats['max_beam_gap_m'] * 100:+.2f} cm "
        f"(>1cm: {stats['joints_over_gap_1cm']}, <-15cm: {stats['joints_over_overlap']}), "
        f"max anchor sep {stats['max_gap_3d_m'] * 100:.2f} cm "
        f"(>1cm: {stats['joints_over_anchor_1cm']}), "
        f"max top step {stats['max_top_step_m'] * 100:.2f} cm "
        f"(>1cm: {stats['joints_over_top_step_1cm']}), "
        f"max kink {stats['max_kink_deg']:.2f} deg (>3deg: {stats['joints_over_kink_3deg']}), "
        f"scale {stats['min_scale_x']:.4f}..{stats['max_scale_x']:.4f} "
        f"(out: {stats['scale_out_of_band']}), "
        f"gaps {stats['gaps']} {stats['gap_bins']}, "
        f"mirrored {stats['mirrored_panels']}, "
        f"end terminals {stats['terminals']} ({stats['terminal_tips']} tips + "
        f"{stats['terminal_fars']} far noses), "
        f"{stats['terminal_ends']} oriented ends covering {stats['terminal_runs']} runs, "
        f"missing {stats['missing_terminal_ends']}, "
        f"misoriented {stats['misoriented_terminals']}, extra {stats['extra_terminals']}"
    )
    if stats["failures"]:
        print("FAIL:")
        for msg in stats["failures"]:
            print(f"  - {msg}")
        raise SystemExit(1)
    print("PASS")


if __name__ == "__main__":
    main()
