"""The harbour's foam map: SRC/harbour_foam.png and .json, read by climb_world's sea material.

shore_dist.png has a texel every 7 m and its foam reaches 8-16 m from land, so the channel between
the lakefront's steps and the islets was all foam, in grid-shaped blocks. Round the lakefront
(only there: the Coast keeps shore_dist's surf) this fine map replaces that foam with a thin line:
R = metres from a smoothed waterline (NEAR_M..FAR_M as 0..255; negative is on land),
G = how much the map counts (1 by the lakefront, fading to 0), B = 0 in a channel, 255 open water.

make_features writes it; `python3 scripts/harbour_foam.py SRC [OUT]` (in `nix develop`) does so
alone, from height.r16, info.json and routes.json.
"""

import json
import sys

import numpy as np
from PIL import Image
from scipy import ndimage
from scipy.spatial import cKDTree

SIZE = 2048  # texels a side
NEAR_M, FAR_M = -8.0, 24.0  # R's range
STEPS_OUT = 12.2  # m from the road's centre: the steps' face (make_features.REVETMENT)
FULL_M, FADE_M = 130.0, 230.0  # from the lakefront: the map counts in full, then not at all
CHANNEL_M, OPEN_M = 40.0, 65.0  # steps-to-islet width: a channel, then open water
SMOOTH_M = 4.0  # takes the 7 m grid's teeth off the waterline


def smoothstep(a, b, x):
    t = np.clip((x - a) / (b - a), 0.0, 1.0)
    return t * t * (3 - 2 * t)


def terrain(h, spacing, x, y):
    """The landscape's height at (x, y) m, as Unreal draws it: each quad split along its
    (0,0)-(1,1) diagonal (make_features.Ground.surface)."""
    n = h.shape[0]
    c = np.clip(x / spacing + (n - 1) / 2, 0, n - 1.001)
    r = np.clip(y / spacing + (n - 1) / 2, 0, n - 1.001)
    c0, r0 = c.astype(int), r.astype(int)
    u, v = c - c0, r - r0
    a, b = h[r0, c0], h[r0, c0 + 1]
    cc, d = h[r0 + 1, c0], h[r0 + 1, c0 + 1]
    return np.where(u >= v, a + (b - a) * u + (d - b) * v, a + (d - cc) * u + (cc - a) * v)


def foam_map(h, spacing, runs, size=SIZE):
    """(RGB uint8 array, (x, y) m of its first texel's corner, its side in m) for the lakefront
    `runs` ([(n, 2+) xy m]) on ground `h` (m, centred on the origin, `spacing` m a sample)."""
    fine = []
    for run in runs:
        xy = np.asarray(run, float)[:, :2]
        length = np.r_[0.0, np.cumsum(np.hypot(*np.diff(xy, axis=0).T))]
        at = np.arange(0.0, length[-1], 0.5)
        fine.append(np.column_stack([np.interp(at, length, xy[:, i]) for i in (0, 1)]))
    fine = np.vstack(fine)
    lo, hi = fine.min(0) - FADE_M - 16.0, fine.max(0) + FADE_M + 16.0
    side = float(max(hi - lo))
    origin = (lo + hi - side) / 2
    texel = side / size
    centre = (np.arange(size) + 0.5) * texel
    x, y = np.meshgrid(origin[0] + centre, origin[1] + centre)
    road = cKDTree(fine).query(
        np.column_stack([x.ravel(), y.ravel()]), distance_upper_bound=FADE_M + 1.0, workers=-1
    )[0]
    road = np.minimum(road, FADE_M + 1.0).reshape(x.shape).astype(np.float32)
    weight = 1.0 - smoothstep(FULL_M, FADE_M, road)
    land = (terrain(h, spacing, x, y) > 0.0) | (road < STEPS_OUT)
    out_m = ndimage.distance_transform_edt(~land, sampling=texel)
    in_m = ndimage.distance_transform_edt(land, sampling=texel)
    signed = np.where(land, texel / 2 - in_m, out_m - texel / 2).astype(np.float32)
    signed = ndimage.gaussian_filter(signed, SMOOTH_M / texel)
    # Land that doesn't reach the steps: the islets. Narrow water has both close.
    pieces, _ = ndimage.label(land)
    main = np.unique(pieces[(road < STEPS_OUT) & land])
    islet = land & ~np.isin(pieces, main)
    to_islet = ndimage.distance_transform_edt(~islet, sampling=texel) if islet.any() else np.inf
    width = np.maximum(road - STEPS_OUT, 0.0) + to_islet
    open_water = ndimage.gaussian_filter(
        smoothstep(CHANNEL_M, OPEN_M, width).astype(np.float32), 6.0 / texel
    )
    channels = ((signed - NEAR_M) / (FAR_M - NEAR_M), weight, open_water)
    rgb = np.stack([np.round(np.clip(c, 0, 1) * 255) for c in channels], -1).astype(np.uint8)
    return rgb, origin, side


def write(src, out=None):
    """Writes the map for the world source folder `src` into `out` (else `src`). A source with
    no lakefront gets none."""
    out = out or src
    with open(f"{src}/routes.json") as f:
        runs = [run["xyz"] for run in json.load(f).get("lakefront", [])]
    if not runs:
        return
    with open(f"{src}/info.json") as f:
        info = json.load(f)
    n = info["size"]
    q = np.fromfile(f"{src}/height.r16", dtype="<u2").reshape(n, n)
    h = (q.astype(np.float32) - 32768) * info["z_scale"] / 128 / 100
    rgb, origin, side = foam_map(h, info["spacing"] / 100.0, runs)
    Image.fromarray(rgb).save(f"{out}/harbour_foam.png")
    meta = {"origin_m": origin.tolist(), "side_m": side, "near_m": NEAR_M, "far_m": FAR_M}
    with open(f"{out}/harbour_foam.json", "w") as f:
        json.dump(meta, f)
    print(f"{out}/harbour_foam.png written ({side:.0f} m square)", flush=True)


if __name__ == "__main__":
    write(*sys.argv[1:3])
