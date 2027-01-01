"""Shared excavation and quay survey, metres from H, positive along HW and out to sea."""

import numpy as np
from scipy.spatial import cKDTree
from v2_1.roads import metres

YAW = -39
_c, _s = np.cos(np.radians(YAW)), np.sin(np.radians(YAW))
FRAME = np.array([[-_c, -_s], [-_s, _c]])
HEAD, END = 1, 551
QUAY, PARK = 21, 166
WEST, EAST = 368, 254
# Each edge has a ten metre solid cap. Cut under its middle; even a diagonal
# through a landscape cell (~4.1 m) then falls wholly inside the wall.
OVERLAP = 5
WALLS = [
    (HEAD, END, QUAY - 10, QUAY),
    (HEAD - 10, HEAD, QUAY - 10, PARK + 10),
    (END, END + 10, QUAY - 10, PARK + 10),
    (HEAD, EAST, PARK, PARK + 10),
    (WEST, END, PARK, PARK + 10),
    (EAST - 10, EAST, PARK, 345),
    (WEST, WEST + 10, PARK, 346),
]


def quay(s, t):
    return np.array([s, t]) @ FRAME


def cut(h, lines, step, half):
    # Restrict the cut to the city. Never reshape a road sample's four
    # neighbours, including the full width of the asphalt and the H pad.
    origin = metres([270, 477])
    axis = (np.arange(len(h)) - half) * step
    x = np.flatnonzero(abs(axis - origin[0] + 275) < 450)
    y = np.flatnonzero(abs(axis - origin[1] - 225) < 425)
    i, j = (a.ravel() for a in np.meshgrid(x, y))
    xy = np.c_[axis[i], axis[j]]
    s, t = (xy - origin).T
    s, t = FRAME @ [s, t]
    inside = (s > HEAD - OVERLAP) & (s < END + OVERLAP) & (t > QUAY - OVERLAP)
    channel = (s > EAST - OVERLAP) & (s < WEST + OVERLAP) & (t < 345)
    basin = inside & ((t < PARK + OVERLAP) | channel)
    dist = cKDTree(np.vstack(list(lines.values()))[:, :2]).query(xy)[0]
    safe = (dist > 6.6) & (np.linalg.norm(xy - origin, axis=1) > 12)
    if (basin & ~safe).any():
        raise ValueError("Harbour excavation reaches a road")
    h[j[basin], i[basin]] = np.minimum(h[j[basin], i[basin]], -5)

    # Expose the rail trail stem on both sides. Keep a narrow level terrace
    # for the south frontage, then fade back to the original city bench.
    wh = lines["WH"][::-1]
    d, k = cKDTree(wh[:, :2]).query(xy)
    reach = np.clip(np.minimum(k - 54, 544 - k) / 38, 0, 1)
    depth = 3.2 * np.clip((18 - d) / 6, 0, 1) * reach
    cut = safe & (depth > 0)
    h[j[cut], i[cut]] -= depth[cut]

    # Low shop terraces follow the south bank of WH and the approach from R.
    # Blend beyond the lots, not under them. Leave the river valley untouched.
    for line, start, stop, side in [(wh, 62, 523, -1), (lines["RH"][::-1], 45, 188, 1)]:
        d, k = cKDTree(line[:, :2]).query(xy)
        normal = np.gradient(line[:, :2], axis=0)[k, ::-1] * [-1, 1]
        south = (normal * (xy - line[k, :2])).sum(axis=1) * side
        weight = np.clip(np.minimum.reduce([k - start, stop - k, south - 12, 56 - south]) / 9, 0, 1)
        mask = safe & ~basin & (weight > 0)
        h[j[mask], i[mask]] += (4.8 - h[j[mask], i[mask]]) * weight[mask]

    # Bring the west end of the shop terrace up to the promenade. A shallow
    # transition behind the street wall joins it to the city bench.
    hw = lines["HW"]
    _, k = cKDTree(hw[:, :2]).query(xy)
    inland = np.gradient(hw[:, :2], axis=0)[k, ::-1] * [-1, 1]
    d = (inland * (xy - hw[k, :2])).sum(axis=1)
    weight = np.clip(np.minimum.reduce([k - 24, 624 - k, d - 6, 45 - d]) / 6, 0, 1)
    mask = safe & (weight > 0)
    h[j[mask], i[mask]] += (hw[k[mask], 2] - 0.22 - h[j[mask], i[mask]]) * weight[mask]
