"""Seats placed rocks: every rock's base rim goes under the ground on its lowest side, or the rock
is dropped where it would have to sink too far (#1251). Plain Python and numpy, no Unreal.

The rules before this looked at the ground under a rock's middle, or its slope, so on a crest or a
steep face the far side of the base hung in the air over a hard shadow. Here the rim itself is
posed as Unreal poses the mesh (scale, then pitch, yaw and roll) and each point of it is compared
with the landscape's own triangles.

rock_shapes.json holds each mesh's rim and top as points (m, its own frame), taken from its
vertices by shape_of(). A cliff scan with an open back also has "open": points along that edge,
which must be in the ground too, or the sheet stands off the hillside.
Items are make_features' rows:
[group, key, x, y, z (cm), yaw, scale (number or [x, y, z]), pitch, roll].
"""

import json
import math
from pathlib import Path

import numpy as np

SHAPES_FILE = Path(__file__).with_name("rock_shapes.json")
GROUPS = ("Rocks", "Cliffs", "Roadside", "MoorTors", "Stacks", "PassBanks")
BED = 0.15  # m the rim goes under the ground at its shallowest
SLACK = 0.05  # m a rim point may stand clear before the rock counts as hanging
MOST_SUNK = 0.6  # of the rock's own height: a rock that must sink further is dropped
LEAST_SHOWN = 0.25  # of its own height that must still stand out of the ground somewhere
FLAT = 0.5  # height over width: a rock flatter than this may lie along the slope
LEAN_MOST = 1.0  # the steepest ground (rise over run) it may lie on
THIN_BED = 0.3  # of a thin rock's height: BED alone would bury it
BAND = 0.25  # of the mesh's height: what counts as its base
SECTORS = 24
TOP_CELLS = 8


def shape_of(verts):
    """{"rim": points, "top": points} (m) of a mesh from its vertices (m, n x 3).

    The rim is the outermost base vertex in each of SECTORS directions, at the lowest height the
    base has near it. An open scan has no underside, so points inside the rim aren't used: they'd
    be its top. The top is the highest vertex in each cell of a coarse grid."""
    v = np.asarray(verts, float)
    low, high = v.min(0), v.max(0)
    base = v[v[:, 2] <= low[2] + BAND * (high[2] - low[2])]
    mid = (base[:, :2].min(0) + base[:, :2].max(0)) / 2
    half = np.maximum((base[:, :2].max(0) - base[:, :2].min(0)) / 2, 1e-6)
    flat = (base[:, :2] - mid) / half
    sector = ((np.arctan2(flat[:, 1], flat[:, 0]) / (2 * math.pi)) % 1.0 * SECTORS).astype(int)
    out = np.hypot(flat[:, 0], flat[:, 1])
    rim = []
    for s in range(SECTORS):
        here = np.flatnonzero(sector == s)
        if not len(here):
            continue
        far = base[here[np.argmax(out[here])]]
        close = np.hypot(base[:, 0] - far[0], base[:, 1] - far[1]) < 0.15 * half.max()
        rim.append([far[0], far[1], base[close, 2].min()])
    cell = np.floor((v[:, :2] - low[:2]) / np.maximum(high[:2] - low[:2], 1e-6) * TOP_CELLS)
    cell = np.minimum(cell, TOP_CELLS - 1).astype(int)
    index = cell[:, 0] * TOP_CELLS + cell[:, 1]
    order = np.lexsort((v[:, 2], index))
    last = np.flatnonzero(np.r_[np.diff(index[order]) > 0, True])
    return {
        "rim": np.round(np.array(rim), 3).tolist(),
        "top": np.round(v[order[last]], 3).tolist(),
    }


def load_shapes(path=SHAPES_FILE):
    with open(path) as f:
        return json.load(f)


def axes(yaw, pitch, roll):
    """The rows of Unreal's FRotator matrix: the mesh's X, Y and Z axes in the world."""
    y, p, r = (math.radians(a) for a in (yaw, pitch, roll))
    cy, sy, cp, sp, cr, sr = (f(a) for a in (y, p, r) for f in (math.cos, math.sin))
    return np.array(
        [
            [cp * cy, cp * sy, sp],
            [sr * sp * cy - cr * sy, sr * sp * sy + cr * cy, -sr * cp],
            [-(cr * sp * cy + sr * sy), cy * sr - cr * sp * sy, cr * cp],
        ]
    )


def posed(points, item):
    """A mesh's points (m) where `item` stands them in the world (m)."""
    x, y, z, yaw, scale, pitch, roll = item[2:9]
    size = np.array(scale if isinstance(scale, (list, tuple)) else (scale,) * 3, float)
    return np.asarray(points, float) * size @ axes(yaw, pitch, roll) + np.array([x, y, z]) / 100


def surface(heights, spacing, x, y):
    """The landscape's own height (m) at points (m): each quad is two triangles, split along its
    (0,0)-(1,1) diagonal, as make_features.Ground.surface has it for one point."""
    rows, cols = heights.shape
    c = np.asarray(x, float) / spacing + (cols - 1) / 2
    r = np.asarray(y, float) / spacing + (rows - 1) / 2
    c0 = np.clip(np.floor(c).astype(int), 0, cols - 2)
    r0 = np.clip(np.floor(r).astype(int), 0, rows - 2)
    u, v = c - c0, r - r0
    a, b = heights[r0, c0].astype(float), heights[r0, c0 + 1].astype(float)
    d, e = heights[r0 + 1, c0].astype(float), heights[r0 + 1, c0 + 1].astype(float)
    return np.where(u >= v, a + (b - a) * u + (e - b) * v, a + (e - d) * u + (d - a) * v)


def gap(item, shape, ground):
    """The most any point of a rock's rim stands clear of the ground (m); below 0, how deep its
    shallowest point is. `ground(x, y)` gives heights (m) for arrays."""
    rim = posed(shape["rim"], item)
    return float((rim[:, 2] - ground(rim[:, 0], rim[:, 1])).max())


def thickness(item, shape):
    """How tall the rock is on its own base (m), whatever its tilt."""
    scale = item[6][2] if isinstance(item[6], (list, tuple)) else item[6]
    return float(np.ptp(np.array(shape["top"] + shape["rim"])[:, 2]) * scale)


def lean(item, shape, ground):
    """A flat rock's row laid along the slope under it, as a slab beds; None if the rock is too
    tall to lie down or the ground too steep. Its heading stays."""
    rim = posed(shape["rim"], item)
    size = np.asarray(item[6], float) * np.ones(3)
    span = np.ptp(np.array(shape["rim"]) * size, axis=0)[:2].max()
    if thickness(item, shape) > FLAT * span:
        return None
    x, y = rim[:, 0] - rim[:, 0].mean(), rim[:, 1] - rim[:, 1].mean()
    plane = np.column_stack([x, y, np.ones(len(x))])
    dx, dy, _ = np.linalg.lstsq(plane, ground(rim[:, 0], rim[:, 1]), rcond=None)[0]
    if math.hypot(dx, dy) > LEAN_MOST:
        return None
    yaw = math.radians(item[5])
    cy, sy = math.cos(yaw), math.sin(yaw)
    pitch = math.atan(dx * cy + dy * sy)
    across = dx * sy - dy * cy  # how far the slope falls away to the rock's own right
    roll = math.atan(across * math.cos(pitch))
    return [*item[:7], round(math.degrees(pitch), 2), round(math.degrees(roll), 2)]


def seat(item, shape, ground, bed=BED):
    """`item` with its rim bedded on its lowest side: itself if it already is, else sunk, else
    (a flat one) leant with the slope and sunk. None where there is no seat for it."""
    got = sink(item, shape, ground, bed)
    if got is None:
        leant = lean(item, shape, ground)
        got = leant and sink(leant, shape, ground, bed)
    return got


def seat_hung(item, shape, ground):
    """`item` as it stands unless it hangs; then seated by its rim and its open back, a thin one
    less deep. None where there is no seat for it."""
    if shape.get("open"):
        shape = {"rim": shape["rim"] + shape["open"], "top": shape["top"]}
    if gap(item, shape, ground) <= SLACK:
        return item
    return seat(item, shape, ground, min(BED, THIN_BED * thickness(item, shape)))


def sink(item, shape, ground, bed=BED):
    """`item` lowered until its rim is bedded, or None if it would sink too far or hardly show."""
    need = gap(item, shape, ground) + bed
    if need <= 0:
        return item
    top = posed(shape["top"], item)
    tall = thickness(item, shape)
    shown = float((top[:, 2] - ground(top[:, 0], top[:, 1])).max()) - need
    if need > MOST_SUNK * tall or shown < LEAST_SHOWN * tall:
        return None
    return [*item[:4], round(item[4] - need * 100 - 0.05, 1), *item[5:]]


def seat_all(items, shapes, ground, where, rule=seat):
    """(items with every rock `where` seated or dropped, counts by group and mesh). `where(x, y)`
    takes arrays (m) and says which of them to seat; `rule` is seat or seat_hung.
    Everything else, and the order, stays as it was. A rock in GROUPS without a shape is an
    error: it would go unchecked."""
    kept, counts = [], {}
    ours = [n for n, item in enumerate(items) if item[0] in GROUPS]
    at = np.array([items[n][2:4] for n in ours], float).reshape(-1, 2) / 100
    here = {n for n, yes in zip(ours, where(at[:, 0], at[:, 1]), strict=True) if yes}
    for n, item in enumerate(items):
        if n not in here:
            kept.append(item)
            continue
        name = item[1].rsplit("/", 1)[-1]
        if name not in shapes:
            raise KeyError(f"no shape for {item[1]} in rock_shapes.json ({item[0]})")
        row = counts.setdefault(
            (item[0], name),
            {"placed": 0, "hung": 0, "sunk": 0, "leant": 0, "dropped": 0, "hang": 0},
        )
        row["placed"] += 1
        row["hung"] += gap(item, shapes[name], ground) > SLACK
        got = rule(item, shapes[name], ground)
        if got is None:
            row["dropped"] += 1
            continue
        row["leant"] += got[7:9] != item[7:9]
        row["sunk"] += got is not item and got[7:9] == item[7:9]
        row["hang"] += gap(got, shapes[name], ground) > SLACK
        kept.append(got)
    return kept, counts


def clear_of(items, shapes, points, reach):
    """`items` without the rocks (GROUPS) that have any of their rim within `reach` m of `points`
    (m, n x 2) in plan: they'd stick out of whatever is built there."""
    points = np.asarray(points, float)
    low, high = points.min(0) - 20, points.max(0) + 20
    kept = []
    for item in items:
        x, y = item[2] / 100, item[3] / 100
        if item[0] in GROUPS and low[0] < x < high[0] and low[1] < y < high[1]:
            rim = posed(shapes[item[1].rsplit("/", 1)[-1]]["rim"], item)[:, :2]
            if any(np.hypot(*(points - at).T).min() < reach for at in rim):
                continue
        kept.append(item)
    return kept
