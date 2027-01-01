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
FEEDER = 24.0  # plan metres from the pool where the river's ribbon hands over to the kit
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
    the cliff. The lip and pool samples themselves stay on the audio anchor.
    """
    cut = int(np.argmin(np.diff(river[:, 2]))) + 1
    up = river[:cut]
    t = np.clip((up[-1, 1] - up[:, 1]) / 105, 0, 1)
    up[:, 0] += 5 * np.sin(np.pi * t) ** 2
    up[:, 3] = np.minimum(up[:, 3], 9 - t)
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
    top = up[i, 2] + np.minimum(bank * 0.35, 3.5) + rough * 9 * np.minimum(bank / 12, 1)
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
    shoulder = up[i, 2] + 1 - np.maximum(0, bank - 4) * 0.8
    shoulder = np.minimum(shoulder, line[j, 2] - 0.16 + np.maximum(0, off - 12) * 0.6)
    raised = np.maximum(raised, np.where(rel[:, 1] < -200, shoulder, ground))
    bed = up[i, 2] - 2.5 + np.maximum(d - up[i, 3] / 2, 0) * 1.6
    channel = np.where(sheltered | (rel[:, 1] < -35), bed, np.inf)
    out = np.minimum(np.maximum(ground, raised), np.maximum(channel, ground))
    h[window] = out.reshape(x.shape)
    return h
