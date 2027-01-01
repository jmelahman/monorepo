"""The land the 92 m Vael fall comes off, and the cliff line its rock kit follows.

The river leaves the lip at 139 m, but grading and carve() leave the ground at 46-125 m for the
200 m behind it: the cliff had nothing at its back. headland() raises that ground to the river's
banks. Offsets here are plan metres from the plunge pool (the surveyed audio anchor), x east and
y south, so landmarks/jade_falls.py and the importer share one line.
"""

import numpy as np
import shapely
from scipy import ndimage as nd
from scipy.interpolate import PchipInterpolator
from scipy.spatial import cKDTree

LIP = 92.0  # the lip above the pool
REACH = 640.0  # metres round the pool that headland() may touch
SETBACK = 13.0  # plan metres from the pool back to the lip
FEEDER = 44.0  # plan metres from the pool where the river's ribbon hands over to the kit
RISE = 16.0  # the river comes down this much in an upper cascade just behind the lip
BACK = 4.0  # metres from the rim back to the full height of the land; the kit caps the gap
# The foot of the wall, from the western bank (above road FM) round the pool to the eastern hill,
# and how far the rim stands behind it. Negative at the fall: the lip overhangs its alcove.
FOOT = np.array(
    [
        (-50, -130, 7),
        (-50, -108, 7),
        (-47, -88, 7),
        (-42, -70, 6),
        (-36, -55, 5),
        (-30, -41, 3.5),
        (-24.5, -30, 2.5),
        (-19, -21, 1.5),
        (-14, -15.5, -0.5),
        (-6, -16.5, -3),
        (3, -14.5, -1),
        (12, -9, 3),
        (19, -1, 6),
        (26, 8, 7),
        (36, 15, 8),
        (50, 17, 8),
        (66, 12, 7),
        (84, 4, 6),
    ],
    float,
)
# East of the fall the valley wall carries on from the kit's cliff to the hill at (340, -30): where
# it stands, and the height at which the cliff (then a steep craggy slope) gives way to hillside.
SCARP = np.array(
    [
        (3, -14, 93),
        (12, -9, 97),
        (19, -1, 99),
        (26, 8, 97),
        (36, 15, 90),
        (50, 17, 83),
        (66, 12, 76),
        (84, 4, 70),
        (115, 0, 66),
        (160, 2, 62),
        (215, 0, 60),
        (280, -15, 62),
        (340, -45, 66),
    ],
    float,
)


def cliff(step=1.0):
    """Evenly spaced (x, y, batter, out_x, out_y) along the wall; out points at the viewer."""
    chord = np.r_[0, np.cumsum(np.hypot(*np.diff(FOOT[:, :2], axis=0).T))]
    fine = PchipInterpolator(chord, FOOT)(np.linspace(0, chord[-1], 4000))
    fine[:, :2] = nd.gaussian_filter1d(fine[:, :2], 50, axis=0, mode="nearest")
    length = np.r_[0, np.cumsum(np.hypot(*np.diff(fine[:, :2], axis=0).T))]
    at = np.linspace(0, length[-1], round(length[-1] / step) + 1)
    line = np.column_stack([np.interp(at, length, c) for c in fine.T])
    along = np.gradient(line[:, :2], axis=0)
    along /= np.linalg.norm(along, axis=1)[:, None]
    return np.column_stack([line, -along[:, 1], along[:, 0]])


def channel(river):
    """Narrow the river above the lip to 9 m and keep it off the western rim, in place.

    The source widens to the 17 m pool before the lip, and runs 20 m above road FM at the edge of
    the cliff. An upper cascade lifts it into view over the lip, and the gentler river above takes
    up the height again. The lip and pool samples themselves stay on the audio anchor.
    """
    cut = int(np.argmin(np.diff(river[:, 2]))) + 1
    up = river[:cut]
    t = np.clip((up[-1, 1] - up[:, 1]) / 105, 0, 1)
    up[:, 0] += 5 * np.sin(np.pi * t) ** 2
    # Higher up it swings east, clear of the steep bank above the climbing road.
    t2 = np.clip((up[-1, 1] - up[:, 1] - 55) / 190, 0, 1)
    up[:, 0] += 20 * np.sin(np.pi * t2) ** 2
    up[:, 3] = np.minimum(up[:, 3], 9 - t)
    step = np.hypot(*np.diff(river[: cut + 1, :2], axis=0).T)
    back = np.cumsum(step[::-1])[::-1]  # metres upstream of the pool
    climb = np.clip((back - SETBACK - 3) / 24, 0, 1)
    up[:, 2] += RISE * climb * climb * (3 - 2 * climb) * np.clip(1 - (back - 40) / 760, 0, 1)
    return river


def headland(h, river, roads, step):
    """Raise the ground behind the cliff to the river's banks and open the pool to its foot."""
    half = (len(h) - 1) // 2
    cut = int(np.argmin(np.diff(river[:, 2]))) + 1
    pool = river[cut, :3]
    lo = np.floor((pool[:2] - REACH) / step + half).astype(int)
    hi = np.ceil((pool[:2] + REACH) / step + half).astype(int)
    window = np.s_[lo[1] : hi[1], lo[0] : hi[0]]
    y, x = np.mgrid[window]
    xy = np.stack([x, y], -1).reshape(-1, 2)
    xy = (xy - half) * step
    ground = h[window].ravel()

    up = river[:cut]
    d, i = cKDTree(up[:, :2]).query(xy)
    bank = np.maximum(0, d - up[i, 3] / 2 - 1.5)
    # Low banks beside the water, then a hill that eases into the ground already there.
    rel = xy - pool[:2]
    rough = nd.gaussian_filter(np.random.default_rng(1483).standard_normal(x.shape), 5).ravel()
    top = up[i, 2] + np.minimum(bank * 0.9, 9) + rough * 9 * np.minimum(bank / 12, 1)
    top -= np.maximum(0, bank - 16) * 0.5
    # Nothing here reaches past the glacier's side of the valley, or 230 m up the river.
    top -= np.maximum(0, -rel[:, 1] - 225) * 0.9

    wall = cliff()
    _, k = cKDTree(wall[:, :2]).query(rel)
    behind = -np.sum((rel - wall[k, :2]) * wall[k, 3:], axis=1) - np.maximum(wall[k, 2], 0)
    # Only the block between road FM, the cliff and the eastern hill rises.
    line = np.vstack(roads)
    line = line[np.hypot(*(line[:, :2] - pool[:2]).T) < REACH + 100]
    off, j = cKDTree(line[:, :2]).query(xy)
    open_side = np.array([(84, 4), (100, -60), (135, -150), (110, -250), (-60, -300), (-190, -262)])
    fm = np.array([(-190, -262), (-126, -165), (-72, -88), (-36, -37), (-25, -24)], float)
    block = shapely.Polygon(np.vstack([wall[:, :2], open_side[1:], fm[1:-1]]))
    shapely.prepare(block)
    inside = shapely.contains_xy(block, *rel.T)
    edge = shapely.distance(shapely.LineString(open_side), shapely.points(rel))
    top = np.minimum(top, ground + edge * 1.05)
    # Past the kit's western end a craggy hillside climbs from the road instead of a cliff.
    hillside = line[j, 2] - 0.16 + np.maximum(0, off - 8) * (1.9 + np.clip(rough * 4, -0.3, 0.3))
    sheltered = (behind > BACK) & (k > 0) & (k < len(wall) - 1)
    # Each end of the cliff is buried in a spur that falls away along its foot.
    west = np.minimum(top, hillside - k * 0.9)
    east = top - (len(wall) - 1 - k) * 1.2 - np.maximum(-behind, 0) * 0.8
    first = k < len(wall) / 2
    spur = np.where(first & (rel[:, 1] < -35), west, ground)
    spur = np.where(~first & (rel[:, 0] > 30), np.where(behind > BACK, top, east), spur)
    raised = np.where(inside, np.where(sheltered, top, np.maximum(spur, ground)), ground)
    # The plunge pool reaches the foot of the wall; the bank below the road slopes so that a
    # rider can see down to it.
    near = np.hypot(*rel.T)
    basin = pool[2] - 3 + np.maximum(near - 10, 0) * 0.8
    basin = np.maximum(basin, line[j, 2] - 0.16 - np.maximum(0, off - 6.5) * 0.9)
    front = (near < 32) & (behind < 1) & (rel[:, 1] < 16)
    front &= (k > 110) & (off > 6.5)  # a strip along each road keeps its ground
    ground = np.where(front, np.minimum(ground, basin), ground)
    raised = np.where(front, ground, raised)
    # Farther up, where the valley floor dips under the river, give it gentle shoulders.
    shoulder = up[i, 2] + 1 - np.maximum(0, bank - 4) * 0.8 - np.maximum(0, bank - 20) * 1.4
    shoulder = np.minimum(shoulder, line[j, 2] - 0.16 + np.maximum(0, off - 12) * 1.7)
    raised = np.maximum(raised, np.where(rel[:, 1] < -100, shoulder, ground))
    bed = up[i, 2] - 2.5 + np.maximum(d - up[i, 3] / 2, 0) * 1.6
    channel = np.where(sheltered | (rel[:, 1] < -35), bed, np.inf)
    out = np.minimum(np.maximum(ground, raised), np.maximum(channel, ground))
    wild = nd.gaussian_filter(np.random.default_rng(92).standard_normal(x.shape), 8).ravel()
    lower = cKDTree(river[cut:, :2]).query(xy)[0]
    hills = shoulders(x.shape, rel, up[i, :3] - pool, bank, line[j, 2] - pool[2], off, rough, wild)
    # In front of the cliff only a spur, which buries its eastern end and falls away from there.
    buried = np.where(behind > BACK, 0, (len(wall) - 1 - k) * 2.0)
    hills = np.where((lower > 20) & ((behind > BACK) | (k > len(wall) * 0.6)), hills - buried, -999)
    # Their low banks start above the water: dip them under it from a metre inside its edge.
    dip = up[i, 2] + (d - up[i, 3] / 2 + 1) * 0.6
    hills = np.where(d < up[i, 3] / 2, np.minimum(hills + pool[2], dip), hills + pool[2])
    h[window] = np.maximum(out, hills).reshape(x.shape)
    raise_upstream_bed(h, river, roads, step)
    return h


def raise_upstream_bed(h, river, roads, step, min_back=1000.0):
    """Bring the far upstream river bed and banks (> min_back m above the pool) up to the water.

    Grading runs before falls.channel() lifts the upper reach, and terrain.carve() only uses
    np.minimum, leaving samples 1.09-1.81 km upstream floating 4-17 m above the land. This raises
    only ground below the carved bed/bank profile beyond min_back, keeping every road, the falls
    survey, and every river sample within 1 km of the lip untouched.
    """
    half = (len(h) - 1) // 2
    cut = int(np.argmin(np.diff(river[:, 2]))) + 1
    step_u = np.hypot(*np.diff(river[: cut + 1, :2], axis=0).T)
    back = np.cumsum(step_u[::-1])[::-1]  # plan metres upstream of the pool
    far_idx = np.flatnonzero(back > min_back)
    if not len(far_idx):
        return h
    up = river[far_idx]
    up_back = back[far_idx]
    reach_m = 125.0
    lo = np.maximum(0, np.floor((up[:, :2].min(0) - reach_m) / step + half).astype(int))
    hi = np.minimum(len(h), np.ceil((up[:, :2].max(0) + reach_m) / step + half).astype(int))
    window = np.s_[lo[1] : hi[1], lo[0] : hi[0]]
    y, x = np.mgrid[window]
    xy = np.stack([x, y], -1).reshape(-1, 2)
    xy = (xy - half) * step
    ground = h[window].ravel()

    d, i = cKDTree(up[:, :2]).query(xy)
    near = d < reach_m
    if not near.any():
        return h
    # Check distance to the locked <= 1 km reach so nothing inside 1 km is altered.
    locked = river[:cut][back <= min_back, :2]
    locked_d = cKDTree(locked).query(xy[near])[0]
    t_along = np.clip((up_back[i[near]] - min_back) / 80.0, 0.0, 1.0)
    t_along = t_along * t_along * (3.0 - 2.0 * t_along)
    t_locked = np.clip((locked_d - 20.0) / 60.0, 0.0, 1.0)
    t_locked = t_locked * t_locked * (3.0 - 2.0 * t_locked)

    # Protect every road (nearest road to the floating reach is > 166 m away).
    line = np.vstack(roads)
    line = line[
        (line[:, 0] >= xy[near, 0].min() - 120.0)
        & (line[:, 0] <= xy[near, 0].max() + 120.0)
        & (line[:, 1] >= xy[near, 1].min() - 120.0)
        & (line[:, 1] <= xy[near, 1].max() + 120.0)
    ]
    if len(line):
        rd = cKDTree(line[:, :2]).query(xy[near])[0]
        road_fade = np.clip((rd - 45.0) / 40.0, 0.0, 1.0)
        road_fade = road_fade * road_fade * (3.0 - 2.0 * road_fade)
    else:
        road_fade = 1.0

    dn = d[near]
    rz = up[i[near], 2]
    half_w = up[i[near], 3] * 0.5
    # Normal carved bed sits ~2.5 m below the water surface (matches terrain.py:434).
    bank = np.maximum(0.0, dn - half_w - 1.5)
    bed_target = rz - 2.5
    # Smooth banks rise gently off the water edge and taper back into the valley floor.
    bank_rise = np.minimum(bank * 0.45, 5.5) - np.maximum(bank - 18.0, 0.0) * 0.22
    desired = np.where(dn <= half_w + 1.5, bed_target, rz + 0.4 + bank_rise)
    # Taper laterally and upstream past the glacier portal (sample 0).
    t_lat = np.clip((reach_m - dn) / 85.0, 0.0, 1.0)
    t_lat = t_lat * t_lat * (3.0 - 2.0 * t_lat)
    # Inside the wetted channel itself keep full bed weight (never leave a floating hole).
    channel_weight = np.where(dn <= half_w + 1.5, 1.0, t_lat)
    weight = channel_weight * t_along * t_locked * road_fade
    # Raise only: never dig higher ground down or create a dry sample inside the channel.
    desired = np.where(dn <= half_w + 1.5, np.minimum(desired, rz - 2.4), desired)
    g_near = ground[near]
    raise_amt = np.maximum(desired - g_near, 0.0) * weight
    out = ground.copy()
    out[near] = g_near + raise_amt
    h[window] = out.reshape(x.shape)
    return h


def shoulders(shape, rel, water, bank, road, off, rough, wild):
    """Hillsides either side of the river, above the lip, so the fall is cut out of a valley wall.

    Heights are above the pool. They start at the river's banks and the verge of each road.
    """
    chord = np.r_[0, np.cumsum(np.hypot(*np.diff(SCARP[:, :2], axis=0).T))]
    edge = PchipInterpolator(chord, SCARP)(np.arange(0, chord[-1], 4))
    gap, k = cKDTree(edge[:, :2]).query(rel, k=len(edge))
    share = 1 / (gap + 3) ** 2
    crest = (share * edge[k, 2]).sum(1) / share.sum(1)  # no seam where the nearest point jumps
    steep = (share * np.interp(edge[k, 0], [70, 130], [0.8, 1.3])).sum(1) / share.sum(1)
    north = np.vstack([edge[:, :2], [(340, -900), (-300, -900), (-300, -14)]])
    shapely.prepare(land := shapely.Polygon(north))
    back = gap[:, 0] * np.where(shapely.contains_xy(land, *rel.T), 1, -1)
    craggy = np.clip(rough * 30, -5, 5) + np.clip(wild * 130, -12, 12)
    east = crest + np.where(back > 0, 62 * (1 - np.exp(-back * steep / 62)), back * steep)
    east += craggy * np.interp(back, [-60, -8, 0, 25], [1.3, 1.3, 0.3, 1])
    east -= np.maximum(back - 130, 0) * 0.7 + np.maximum(rel[:, 0] - 230, 0) * 0.4
    east = nd.gaussian_filter(east.reshape(shape), 2.5).ravel()
    # West of the river a hill stands over the climbing road.
    west = 158 - np.hypot((rel[:, 0] + 108) * 0.9, (rel[:, 1] + 345) * 0.62) * 0.75 + craggy
    west = np.minimum(west, road + np.maximum(off - 9, 0) * 1.45 + craggy * np.clip(off / 40, 0, 1))
    west = np.where(off > 9, west - np.maximum(rel[:, 1] + 120, 0) * 1.5, -np.inf)
    side = np.where(rel[:, 0] > water[:, 0], east, west)
    return np.minimum(side, water[:, 2] + 0.5 + bank * 0.8)
