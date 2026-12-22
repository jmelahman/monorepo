"""Pure run and joint planner for the Big Sur coastal guardrails (kept import-light)."""

import itertools
import math

RAIL_DZ = -0.12  # m: beam origin below the road centreline height (road z + RAIL_DZ)
MIN_RAIL_PANELS = 4
GAP_BRIDGE_K = 2  # consecutive soft (clearance-only) holes that get bridged
# Measured real W-beam X bounds from Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx (40<y_up<56,
# z_front>0.5 cm, excluding the baked post). _000 runs 7.36..348.97 cm, _002 runs 7.36..348.29 cm.
RAIL_BEAM_START_X = 0.0736  # m: local +X where the W-beam itself begins (with splice bolts)
RAIL_BEAM_END_X = 3.4829  # m: conservative shorter beam far end across _000 and _002
RAIL_BEAM_LAP_M = 0.06  # m: shingle overlap between neighbouring W-beams (scan tapers 8-10 mm)
RAIL_PANEL_LEN = (
    RAIL_BEAM_END_X - RAIL_BEAM_START_X - RAIL_BEAM_LAP_M
)  # m: effective joint-to-joint span (3.3493 m)
RAIL_ANCHOR_START_X = RAIL_BEAM_START_X + RAIL_BEAM_LAP_M * 0.5  # m: shared start joint in local X
RAIL_ANCHOR_END_X = RAIL_BEAM_END_X - RAIL_BEAM_LAP_M * 0.5  # m: shared end joint in local X
RAIL_POST_X = 3.445  # m: local +X of the baked post in xb1icckdw guardrail panels
PANEL_Y_SCALE = 1.0  # keep positive scale (det > 0); yaw+180/pitch-flip puts beam roadward
RAIL_BEAM_TOP_Z = 0.657  # m: W-beam top above the panel origin (measured from _000 FBX)

# Panels are fitted between shared joints within +/-3% of nominal panel length.  For runs
# under ~59 m (n < 17) whose natural length falls in a gap between integer panel counts,
# plan_panel_run extends into allowed margin (never across turnouts, junctions or shoulder
# flips) or trims symmetrically to the nearest valid count >= min_panels.
PANEL_SCALE_MIN = 0.97
PANEL_SCALE_MAX = 1.03

BENT_ANGLE_STEP_DEG = 2.0  # quantized bend-angle buckets for curved panel meshes
BENT_MESH_PREFIX = "pch_rail_bent_"
SPINE_SMOOTH_PASSES = 2  # Laplacian passes on interior shoulder XY (max shift ~0.38 m on real data)
SOLVER_LAM = 0.005  # damping for the tridiagonal tangent-continuity bend solver
MAX_JOINT_KINK_DEG = 3.0  # straight panels stay wherever all touching joints are <= this limit
BENT_SOLVE_LIMIT_DEG = 2.98  # slight float safety margin inside MAX_JOINT_KINK_DEG
BENT_MERGE_GAP_PANELS = 3  # merge bend clusters separated by <= this many straight panels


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


def quantize_bent_angle(angle_deg):
    """Round a signed local bend angle to the mesh bucket step (0 stays straight)."""
    steps = round(float(angle_deg) / BENT_ANGLE_STEP_DEG)
    if steps == 0:
        return 0.0
    return steps * BENT_ANGLE_STEP_DEG


def bent_mesh_key(angle_deg):
    """Mesh key for a bent guardrail panel curved by `angle_deg` (signed local turn)."""
    angle = quantize_bent_angle(angle_deg)
    if angle == 0.0:
        return None
    tag = "p" if angle > 0.0 else "m"
    return f"{BENT_MESH_PREFIX}{tag}{round(abs(angle) * 10):03d}"


def parse_bent_mesh_key(key):
    """Signed local bend angle encoded in a bent mesh key, or None for another mesh."""
    key = str(key)
    if BENT_MESH_PREFIX not in key:
        return None
    key = key[key.index(BENT_MESH_PREFIX) :]
    tag = key[len(BENT_MESH_PREFIX) :]
    if len(tag) < 4 or tag[0] not in "pm":
        return None
    try:
        tenths = int(tag[1:4])
    except ValueError:
        return None
    return (tenths if tag[0] == "p" else -tenths) / 10.0


def bent_base_chord(angle_deg):
    """Endpoint chord (m) of the joint-to-joint anchor arc (length RAIL_PANEL_LEN)."""
    rad = abs(math.radians(angle_deg))
    if rad < 1e-9:
        return RAIL_PANEL_LEN
    return RAIL_PANEL_LEN * math.sin(rad / 2.0) / (rad / 2.0)


def bent_post_local_xy(angle_deg):
    """Local (x, y) (m, unmirrored) of the baked post center inside a bent panel mesh.

    Matches the exact arc mapping in make_features._rail_bent_panel_mesh:
    u = (x_m - RAIL_ANCHOR_START_X) / RAIL_PANEL_LEN.
    """
    rad = math.radians(angle_deg)
    if abs(rad) < 1e-9:
        return RAIL_POST_X, 0.0
    base_chord = bent_base_chord(angle_deg)
    radius = RAIL_PANEL_LEN / rad
    cx = RAIL_ANCHOR_START_X + base_chord * 0.5
    cy = radius * math.cos(rad * 0.5)
    u = (RAIL_POST_X - RAIL_ANCHOR_START_X) / RAIL_PANEL_LEN
    ang = -math.pi * 0.5 - rad * 0.5 + rad * u
    return cx + radius * math.cos(ang), cy + radius * math.sin(ang)


def bent_post_local_x(angle_deg):
    """Local +X (m) of the baked post inside a bent panel mesh (chord coordinates)."""
    return bent_post_local_xy(angle_deg)[0]


def _station_xy(station):
    """Plan point of a station (the shoulder rail point when present, else its road point)."""
    if "gx" in station and "gy" in station:
        return float(station["gx"]), float(station["gy"])
    return float(station.get("px", 0.0)), float(station.get("py", 0.0))


def _centripetal_cr(p0, p1, p2, p3, u):
    """Centripetal Catmull-Rom point on p1 -> p2 at u in [0, 1] (2D tuples)."""

    def dist(a, b):
        return max(math.hypot(a[0] - b[0], a[1] - b[1]), 1e-6) ** 0.5

    t0 = 0.0
    t1 = t0 + dist(p0, p1)
    t2 = t1 + dist(p1, p2)
    t3 = t2 + dist(p2, p3)
    t = t1 + u * (t2 - t1)

    def lerp(a, b, ta, tb):
        f = (t - ta) / (tb - ta)
        return (a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f)

    a1 = lerp(p0, p1, t0, t1)
    a2 = lerp(p1, p2, t1, t2)
    a3 = lerp(p2, p3, t2, t3)
    b1 = lerp(a1, a2, t0, t2)
    b2 = lerp(a2, a3, t1, t3)
    return lerp(b1, b2, t1, t2)


def _smooth_xy(run, passes=SPINE_SMOOTH_PASSES):
    """Light Laplacian smoothing on interior shoulder XY points (endpoints stay pinned)."""
    xy = [_station_xy(s) for s in run]
    if len(xy) < 3 or passes <= 0:
        return xy
    cur = list(xy)
    for _ in range(int(passes)):
        nxt = [cur[0]]
        for i in range(1, len(cur) - 1):
            x = 0.25 * cur[i - 1][0] + 0.5 * cur[i][0] + 0.25 * cur[i + 1][0]
            y = 0.25 * cur[i - 1][1] + 0.5 * cur[i][1] + 0.25 * cur[i + 1][1]
            nxt.append((x, y))
        nxt.append(cur[-1])
        cur = nxt
    return cur


def _dense_spine(run, per_segment=12, smooth_passes=SPINE_SMOOTH_PASSES):
    """Smooth 3D rail spine through a run's shoulder stations, height from the road profile."""
    xy = _smooth_xy(run, passes=smooth_passes)
    z = [float(s.get("pz", 0.0)) + RAIL_DZ for s in run]
    if len(xy) == 1:
        return [(xy[0][0], xy[0][1], z[0])]
    out = []
    for i in range(len(xy) - 1):
        p1 = xy[i]
        p2 = xy[i + 1]
        p0 = xy[i - 1] if i > 0 else (2.0 * p1[0] - p2[0], 2.0 * p1[1] - p2[1])
        p3 = xy[i + 2] if i + 2 < len(xy) else (2.0 * p2[0] - p1[0], 2.0 * p2[1] - p1[1])
        steps = max(
            int(per_segment),
            math.ceil(math.hypot(p2[0] - p1[0], p2[1] - p1[1]) / 0.25),
        )
        for k in range(steps):
            u = k / steps
            x, y = _centripetal_cr(p0, p1, p2, p3, u)
            out.append((x, y, z[i] + (z[i + 1] - z[i]) * u))
    out.append((xy[-1][0], xy[-1][1], z[-1]))
    return out


def _cumulative(dense):
    cum = [0.0]
    for a, b in itertools.pairwise(dense):
        cum.append(cum[-1] + math.dist(a, b))
    return cum


def _point_at(dense, cum, s):
    """Interpolate a point at arc length s on the dense spine."""
    if s <= 0.0:
        return dense[0]
    if s >= cum[-1]:
        return dense[-1]
    lo, hi = 0, len(cum) - 1
    while hi - lo > 1:
        mid = (lo + hi) // 2
        if cum[mid] <= s:
            lo = mid
        else:
            hi = mid
    span = cum[hi] - cum[lo]
    t = 0.0 if span <= 1e-12 else (s - cum[lo]) / span
    a, b = dense[lo], dense[hi]
    return tuple(a[i] + (b[i] - a[i]) * t for i in range(3))


def _wrap_deg(a):
    return (a + 180.0) % 360.0 - 180.0


def _solve_tridiag(lower, diag, upper, rhs):
    """Pure-Python Thomas algorithm for a strictly diagonally dominant tridiagonal system."""
    n = len(diag)
    if n == 0:
        return []
    c = list(upper)
    d = list(diag)
    b = list(rhs)
    for i in range(1, n):
        w = lower[i - 1] / d[i - 1]
        d[i] -= w * c[i - 1]
        b[i] -= w * b[i - 1]
    x = [0.0] * n
    x[-1] = b[-1] / d[-1]
    for i in range(n - 2, -1, -1):
        x[i] = (b[i] - c[i] * x[i + 1]) / d[i]
    return x


def _solve_cluster(deltas, p_lo, p_hi, lam=SOLVER_LAM):
    """Solve bend angles for panels [p_lo..p_hi] with neighbours outside pinned straight (0)."""
    m = p_hi - p_lo + 1
    if m <= 0:
        return []
    n = len(deltas)
    diag = [lam] * m
    lower = [0.0] * (m - 1)
    upper = [0.0] * (m - 1)
    rhs = [0.0] * m
    for j in range(max(1, p_lo), min(n - 1, p_hi + 1) + 1):
        in_l = p_lo <= j - 1 <= p_hi
        in_r = p_lo <= j <= p_hi
        if in_l and in_r:
            a, b = j - 1 - p_lo, j - p_lo
            diag[a] += 0.25
            diag[b] += 0.25
            lower[a] += 0.25
            upper[a] += 0.25
            rhs[a] += 0.5 * deltas[j]
            rhs[b] += 0.5 * deltas[j]
        elif in_l:
            a = j - 1 - p_lo
            diag[a] += 0.25
            rhs[a] += 0.5 * deltas[j]
        elif in_r:
            b = j - p_lo
            diag[b] += 0.25
            rhs[b] += 0.5 * deltas[j]
    mu = lam * 0.5
    for i in range(m - 1):
        diag[i] += mu
        diag[i + 1] += mu
        lower[i] -= mu
        upper[i] -= mu
    return _solve_tridiag(lower, diag, upper, rhs)


def _panel_turn_angles(joints, limit_deg=BENT_SOLVE_LIMIT_DEG, merge_gap=BENT_MERGE_GAP_PANELS):
    """Per-panel route-forward bend angles (quantized degrees), bending only tight corners.

    Straight scanned panels (0 deg) are kept everywhere their joints stay within ``limit_deg``.
    Only joints exceeding ``limit_deg`` (grouped into contiguous clusters, merging gaps up to
    ``merge_gap`` straight panels) are solved with the damped tridiagonal tangent-continuity
    solver; clusters expand one panel at a time if a straight/bent boundary joint exceeds
    ``limit_deg``.
    """
    n = len(joints) - 1
    if n <= 1:
        return [0.0] * max(n, 0)
    raw_psi = [
        math.atan2(joints[i + 1][1] - joints[i][1], joints[i + 1][0] - joints[i][0])
        for i in range(n)
    ]
    psi = []
    for ang in raw_psi:
        if psi:
            while ang - psi[-1] > math.pi:
                ang -= 2.0 * math.pi
            while ang - psi[-1] < -math.pi:
                ang += 2.0 * math.pi
        psi.append(ang)
    deltas = [0.0] + [math.degrees(psi[j] - psi[j - 1]) for j in range(1, n)]
    pitches = [
        math.degrees(
            math.atan2(
                joints[i + 1][2] - joints[i][2],
                math.hypot(joints[i + 1][0] - joints[i][0], joints[i + 1][1] - joints[i][1]),
            )
        )
        for i in range(n)
    ]
    pkinks = [0.0] + [abs(pitches[j] - pitches[j - 1]) for j in range(1, n)]
    bad = [j for j in range(1, n) if math.hypot(deltas[j], pkinks[j]) > limit_deg]
    if not bad:
        return [0.0] * n

    ranges = []
    for j in bad:
        lo, hi = j - 1, j
        if ranges and lo - ranges[-1][1] <= merge_gap + 1:
            ranges[-1][1] = max(ranges[-1][1], hi)
        else:
            ranges.append([lo, hi])

    thetas = [0.0] * n
    for _ in range(n + 1):
        changed = False
        merged = []
        for lo, hi in sorted(ranges):
            if merged and lo - merged[-1][1] <= merge_gap + 1:
                merged[-1][1] = max(merged[-1][1], hi)
                changed = True
            else:
                merged.append([lo, hi])
        ranges = merged
        thetas = [0.0] * n
        for idx, (lo, hi) in enumerate(ranges):
            sol = _solve_cluster(deltas, lo, hi, lam=SOLVER_LAM)
            for k, val in enumerate(sol):
                thetas[lo + k] = quantize_bent_angle(val)
            # Expand boundary panels if a straight-to-bent transition still exceeds the limit.
            if lo >= 1:
                kj = math.hypot(deltas[lo] - 0.5 * (thetas[lo - 1] + thetas[lo]), pkinks[lo])
                if kj > limit_deg:
                    ranges[idx][0] = lo - 1
                    changed = True
            if hi + 1 < n:
                kj = math.hypot(
                    deltas[hi + 1] - 0.5 * (thetas[hi] + thetas[hi + 1]), pkinks[hi + 1]
                )
                if kj > limit_deg:
                    ranges[idx][1] = hi + 1
                    changed = True
            for j in range(max(1, lo + 1), min(n - 1, hi) + 1):
                kj = math.hypot(deltas[j] - 0.5 * (thetas[j - 1] + thetas[j]), pkinks[j])
                if kj > limit_deg:
                    if lo > 0:
                        ranges[idx][0] = lo - 1
                        changed = True
                    if hi < n - 1:
                        ranges[idx][1] = hi + 1
                        changed = True
                    break
        if not changed:
            break

    # Remove tiny 1-panel straight holes strictly inside a bent cluster when replacing with the
    # smallest bend bucket keeps both touching joints within limit_deg (prevents alternation).
    for i in range(1, n - 1):
        if thetas[i] == 0.0 and thetas[i - 1] != 0.0 and thetas[i + 1] != 0.0:
            sign = 1.0 if deltas[i] + deltas[i + 1] >= 0.0 else -1.0
            cand = sign * BENT_ANGLE_STEP_DEG
            k_prev = math.hypot(deltas[i] - 0.5 * (thetas[i - 1] + cand), pkinks[i])
            k_next = math.hypot(deltas[i + 1] - 0.5 * (cand + thetas[i + 1]), pkinks[i + 1])
            if k_prev <= limit_deg and k_next <= limit_deg:
                thetas[i] = cand
    return thetas


def _extend_dense(dense, extend_start_m, extend_end_m):
    """Extend a dense 3D spine along its end tangents by the requested metres."""
    out = list(dense)
    if extend_start_m > 1e-6 and len(out) >= 2:
        p0, p1 = out[0], out[1]
        d = math.dist(p0, p1)
        if d > 1e-9:
            ux, uy, uz = ((p0[k] - p1[k]) / d for k in range(3))
            out.insert(
                0,
                (
                    p0[0] + ux * extend_start_m,
                    p0[1] + uy * extend_start_m,
                    p0[2] + uz * extend_start_m,
                ),
            )
    if extend_end_m > 1e-6 and len(out) >= 2:
        p0, p1 = out[-2], out[-1]
        d = math.dist(p0, p1)
        if d > 1e-9:
            ux, uy, uz = ((p1[k] - p0[k]) / d for k in range(3))
            out.append(
                (p1[0] + ux * extend_end_m, p1[1] + uy * extend_end_m, p1[2] + uz * extend_end_m)
            )
    return out


def _trim_dense(dense, trim_start_m, trim_end_m):
    """Trim a dense 3D spine from both ends by the requested arc lengths (m)."""
    cum = _cumulative(dense)
    total = cum[-1]
    s0 = max(0.0, trim_start_m)
    s1 = min(total, total - max(0.0, trim_end_m))
    if s1 <= s0:
        return []
    out = [_point_at(dense, cum, s0)]
    for pt, s in zip(dense, cum, strict=True):
        if s0 < s < s1:
            out.append(pt)
    out.append(_point_at(dense, cum, s1))
    return out


def _fit_run(run, n, dense):
    """Place n panels between equal-arc joints and return the planned panel mappings."""
    cum = _cumulative(dense)
    total = cum[-1]
    joints = [_point_at(dense, cum, total * i / n) for i in range(n + 1)]
    thetas = _panel_turn_angles(joints)
    side = float(run[0].get("sea_side", 1.0) or 1.0)
    sign = 1.0 if side > 0 else -1.0
    panels = []
    for i in range(n):
        a, b = joints[i], joints[i + 1]
        dx, dy, dz = (b[k] - a[k] for k in range(3))
        chord_h = math.hypot(dx, dy)
        chord = math.sqrt(dx * dx + dy * dy + dz * dz)
        if chord_h <= 1e-9:
            return None
        theta_route = quantize_bent_angle(thetas[i])
        base_chord = bent_base_chord(theta_route)
        sx = chord / base_chord
        # Keep positive scale (sy=+1): Unreal normalizes negative-determinant HISM instances
        # to scale.x < 0 with reverse_culling=False, rendering them near-black in -game/packaged
        # builds. Rotating by yaw+180 and flipping pitch keeps local +Y roadward and +Z up while
        # traversing the panel in reverse along X; theta_local = -sign * theta_route matches both.
        theta_local = -sign * theta_route
        if sign < 0:
            ax_pt, ay_pt, az_pt = a
            vx, vy, vz = dx, dy, dz
        else:
            ax_pt, ay_pt, az_pt = b
            vx, vy, vz = -dx, -dy, -dz
        yaw = math.degrees(math.atan2(vy, vx)) % 360.0
        pitch = math.degrees(math.atan2(vz, math.hypot(vx, vy)))
        # Shift mesh origin backward along the panel's +X axis by sx * RAIL_ANCHOR_START_X so the
        # panel's anchor start sits exactly on the shared joint (leaving half a lap past it).
        yr, pr = math.radians(yaw), math.radians(pitch)
        cp, sp = math.cos(pr), math.sin(pr)
        off = sx * RAIL_ANCHOR_START_X
        ox = ax_pt - cp * math.cos(yr) * off
        oy = ay_pt - cp * math.sin(yr) * off
        oz = az_pt - sp * off
        post_local_x = bent_post_local_x(theta_local)
        panels.append(
            {
                "x": ox,
                "y": oy,
                "z": oz,
                "yaw": yaw,
                "pitch": pitch,
                "sx": sx,
                "sy": PANEL_Y_SCALE,
                "sz": 1.0,
                "chord": chord,
                "chord_h": chord_h,
                "theta_route": theta_route,
                "theta_local": theta_local,
                "base_chord": base_chord,
                "mesh": bent_mesh_key(theta_local),
                "post_local_x": post_local_x,
                "sign": sign,
                "run_index": i,
                "anchor_start": (ax_pt, ay_pt, az_pt),
            }
        )
    return panels, joints


def _in_scale_band(panels):
    return all(PANEL_SCALE_MIN <= p["sx"] <= PANEL_SCALE_MAX for p in panels)


def plan_panel_run(
    run,
    min_panels=MIN_RAIL_PANELS,
    allow_extend_start_m=0.0,
    allow_extend_end_m=0.0,
    allow_trim=True,
    smooth_passes=SPINE_SMOOTH_PASSES,
):
    """Fit panels between shared joints along one station run, or return None if unplaceable.

    Every emitted panel satisfies PANEL_SCALE_MIN <= sx <= PANEL_SCALE_MAX (+/-3%). If a short
    run's natural length falls between valid panel counts, first try extending within
    ``allow_extend_start_m`` / ``allow_extend_end_m`` (to reach the next count up), and then try
    trimming symmetrically to the next valid count down (if still >= ``min_panels``).
    """
    if len(run) < 2:
        return None
    dense = _dense_spine(run, smooth_passes=smooth_passes)
    cum = _cumulative(dense)
    total = cum[-1]
    if total <= 0.0:
        return None
    n = max(min_panels, round(total / RAIL_PANEL_LEN))
    candidates = []
    for cand in (n, n + 1, n - 1):
        if cand < min_panels:
            continue
        fitted = _fit_run(run, cand, dense)
        if fitted is None:
            continue
        panels, joints = fitted
        if _in_scale_band(panels):
            spread = max(abs(p["sx"] - 1.0) for p in panels)
            candidates.append((spread, cand, panels, joints, "fit", total))
    if candidates:
        _, cand, panels, joints, mode, used_total = min(
            candidates, key=lambda c: (c[0], abs(c[1] - total / RAIL_PANEL_LEN))
        )
        return {
            "run": run,
            "panels": panels,
            "joints": joints,
            "spacing": used_total / cand,
            "total": used_total,
            "mode": mode,
        }

    # Try extending the run up to the next valid panel count >= min_panels.
    max_ext = max(0.0, float(allow_extend_start_m)) + max(0.0, float(allow_extend_end_m))
    if max_ext > 0.0:
        for cand in range(
            max(min_panels, math.ceil(total / (RAIL_PANEL_LEN * PANEL_SCALE_MAX))), n + 3
        ):
            target = max(
                cand * RAIL_PANEL_LEN * PANEL_SCALE_MIN,
                min(cand * RAIL_PANEL_LEN, cand * RAIL_PANEL_LEN * PANEL_SCALE_MAX),
            )
            need = max(0.0, target - total)
            if need <= 0.0:
                need = max(0.0, cand * RAIL_PANEL_LEN * PANEL_SCALE_MIN - total)
            if need > max_ext + 1e-6:
                continue
            # Prefer centering the extension while respecting each end's budget.
            half = need * 0.5
            ext_s = min(float(allow_extend_start_m), half)
            ext_e = min(float(allow_extend_end_m), need - ext_s)
            if ext_s + ext_e < need - 1e-6:
                ext_s = min(float(allow_extend_start_m), need - ext_e)
            # Nudge slightly above the minimum scale boundary for safety on curved chords.
            for bump in (0.0, 0.05, 0.15, 0.30):
                bs = min(float(allow_extend_start_m), ext_s + bump * 0.5)
                be = min(float(allow_extend_end_m), ext_e + bump * 0.5)
                ext_dense = _extend_dense(dense, bs, be)
                ext_total = _cumulative(ext_dense)[-1]
                fitted = _fit_run(run, cand, ext_dense)
                if fitted is not None and _in_scale_band(fitted[0]):
                    panels, joints = fitted
                    return {
                        "run": run,
                        "panels": panels,
                        "joints": joints,
                        "spacing": ext_total / cand,
                        "total": ext_total,
                        "mode": "extended",
                        "extend_start_m": bs,
                        "extend_end_m": be,
                    }

    # Try trimming symmetrically down to the nearest valid panel count >= min_panels.
    if allow_trim:
        for cand in range(n, min_panels - 1, -1):
            max_len = cand * RAIL_PANEL_LEN * PANEL_SCALE_MAX
            if total <= max_len:
                continue
            target = min(
                max_len, max(cand * RAIL_PANEL_LEN, cand * RAIL_PANEL_LEN * PANEL_SCALE_MIN)
            )
            for shrink in (total - target, total - max_len + 0.02):
                if shrink <= 0.0 or shrink >= total:
                    continue
                trim_dense = _trim_dense(dense, shrink * 0.5, shrink * 0.5)
                if len(trim_dense) < 2:
                    continue
                trim_total = _cumulative(trim_dense)[-1]
                fitted = _fit_run(run, cand, trim_dense)
                if fitted is not None and _in_scale_band(fitted[0]):
                    panels, joints = fitted
                    return {
                        "run": run,
                        "panels": panels,
                        "joints": joints,
                        "spacing": trim_total / cand,
                        "total": trim_total,
                        "mode": "trimmed",
                        "trim_start_m": shrink * 0.5,
                        "trim_end_m": shrink * 0.5,
                    }
    return None


def plan_panel_runs(runs, min_panels=MIN_RAIL_PANELS):
    """Plan geometry for every run, dropping runs that cannot hold the minimum panel count."""
    out = []
    for run in runs:
        planned = plan_panel_run(run, min_panels=min_panels)
        if planned is not None:
            out.append(planned)
    return out


def panel_axes(panel):
    """World unit axes (local +X, +Y, +Z) of a planned panel."""
    yaw = math.radians(panel["yaw"])
    pitch = math.radians(panel["pitch"])
    cy, syaw = math.cos(yaw), math.sin(yaw)
    cp, sp = math.cos(pitch), math.sin(pitch)
    ax = (cp * cy, cp * syaw, sp)
    ay = (-syaw, cy, 0.0)
    az = (-sp * cy, -sp * syaw, cp)
    return ax, ay, az


def panel_local_point(panel, lx, ly=0.0, lz=0.0):
    """World point of a local mesh coordinate (metres, before placement scale)."""
    ax, ay, az = panel_axes(panel)
    origin = (panel["x"], panel["y"], panel["z"])
    sx = panel.get("sx", 1.0)
    sy = panel.get("sy", PANEL_Y_SCALE)
    sz = panel.get("sz", 1.0)
    return tuple(
        origin[i] + ax[i] * (sx * lx) + ay[i] * (sy * ly) + az[i] * (sz * lz) for i in range(3)
    )


def panel_post_world(panel):
    """World base of the panel's baked post (matches bent arc mapping on curved panels)."""
    px, py = bent_post_local_xy(panel.get("theta_local", 0.0))
    return panel_local_point(panel, px, py, 0.0)


def panel_beam_start_world(panel):
    """World point where the panel's W-beam itself begins (local x = RAIL_BEAM_START_X)."""
    ax_pt = panel_anchor_start_world(panel)
    sy_rad = math.radians(panel_start_yaw(panel))
    pr = math.radians(panel["pitch"])
    half_lap = panel.get("sx", 1.0) * (RAIL_BEAM_LAP_M * 0.5)
    return (
        ax_pt[0] - math.cos(pr) * math.cos(sy_rad) * half_lap,
        ax_pt[1] - math.cos(pr) * math.sin(sy_rad) * half_lap,
        ax_pt[2] - math.sin(pr) * half_lap,
    )


def panel_beam_end_world(panel):
    """World point where the panel's W-beam itself ends (local x = RAIL_BEAM_END_X)."""
    bx_pt = panel_anchor_end_world(panel)
    ey_rad = math.radians(panel_end_yaw(panel))
    pr = math.radians(panel["pitch"])
    half_lap = panel.get("sx", 1.0) * (RAIL_BEAM_LAP_M * 0.5)
    return (
        bx_pt[0] + math.cos(pr) * math.cos(ey_rad) * half_lap,
        bx_pt[1] + math.cos(pr) * math.sin(ey_rad) * half_lap,
        bx_pt[2] + math.sin(pr) * half_lap,
    )


def panel_anchor_start_world(panel):
    """World position of the panel's start anchor (local x = RAIL_ANCHOR_START_X)."""
    return panel_local_point(panel, RAIL_ANCHOR_START_X, 0.0, 0.0)


def panel_anchor_end_world(panel):
    """World position of the panel's end anchor (local x = RAIL_ANCHOR_START_X + base_chord)."""
    return panel_local_point(panel, RAIL_ANCHOR_START_X + panel["base_chord"], 0.0, 0.0)


def panel_start_yaw(panel):
    """World yaw of the beam tangent at the panel's local +X origin (after mirroring Y)."""
    theta = math.radians(panel["theta_local"])
    rad = theta / 2.0
    sy = panel.get("sy", PANEL_Y_SCALE)
    offset = math.degrees(math.atan2(-sy * math.sin(rad), math.cos(rad)))
    return (panel["yaw"] + offset) % 360.0


def panel_end_yaw(panel):
    """World yaw of the beam tangent at the panel's far end (local +X = base_chord)."""
    theta = math.radians(panel["theta_local"])
    rad = theta / 2.0
    sy = panel.get("sy", PANEL_Y_SCALE)
    offset = math.degrees(math.atan2(sy * math.sin(rad), math.cos(rad)))
    return (panel["yaw"] + offset) % 360.0


def planned_terminal_placements(planned):
    """Both exposed-end transforms of a planned panel run.

    Returns ``{"tip": ..., "far": ...}``. ``tip`` is the free local-x=0 end of the route-start
    boundary panel and carries the final post/nose; ``far`` is the nose-only shoe anchored at
    the opposite boundary panel's baked post. The transforms follow each boundary panel's own
    local yaw/pitch and bend, matching the old terminal contract on straight panels.
    """
    panels = planned["panels"]
    first, last = panels[0], panels[-1]
    sign = first["sign"]
    if sign < 0:
        tip_panel, far_panel = first, last
        tip_station, far_station = planned["run"][0], planned["run"][-1]
    else:
        tip_panel, far_panel = last, first
        tip_station, far_station = planned["run"][-1], planned["run"][0]
    tip_yaw = panel_start_yaw(tip_panel)
    tip = {
        "end": "tip",
        "station": tip_station,
        "x": tip_panel["x"],
        "y": tip_panel["y"],
        "z": tip_panel["z"],
        "yaw": tip_yaw,
        "pitch": tip_panel["pitch"],
        "has_post": True,
    }
    sx = far_panel["sx"]
    post_pt = panel_post_world(far_panel)
    far_yaw = (panel_end_yaw(far_panel) + 180.0) % 360.0
    far = {
        "end": "far",
        "station": far_station,
        "x": post_pt[0],
        "y": post_pt[1],
        "z": post_pt[2],
        "yaw": far_yaw,
        "pitch": -far_panel["pitch"],
        "has_post": False,
    }
    # Keep the post-local axis scale available for extensions (x scale of the panel's baked
    # post position in the post-extension mesh, whose box sits at RAIL_POST_X).
    far["post_scale_x"] = sx * far_panel["base_chord"] / RAIL_PANEL_LEN
    return {"tip": tip, "far": far}


# --- older station-based helpers kept for compatibility with callers/tests -------------


def _panel_forward_dot(station, other, yaw_of):
    """Dot product of a station panel's local +X with the step to its in-run neighbour."""
    yaw = yaw_of(station)
    ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    sx, sy = _station_xy(station)
    ox, oy = _station_xy(other)
    return ux * (ox - sx) + uy * (oy - sy)


def exposed_tip(run, yaw_of):
    """The boundary station whose panel has its free beam tip (local x=0) exposed."""
    if len(run) == 1:
        return run[0]
    return run[0] if _panel_forward_dot(run[0], run[1], yaw_of) >= 0.0 else run[-1]


def terminal_placements(run, yaw_of, pitch_of):
    """Old station-based receptor transforms (kept for callers that still use stations)."""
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
