"""The rocky hill beside the Moor road (#1251): one outcrop of bedded rock grown out of the mound's
own surface. Plain Python and numpy, no Unreal.

The landscape has a height every 7 m, so ledges cut into it only turned the mound's smooth cone
into a faceted one. This is a shell over the mound at STEP: each point of the ground pushed out
along the slope's own normal by beds of harder and softer rock, broken by joints and cut by
gullies. It carries the ground's Rock material (oc_climb.outcrop_material) and its whole edge runs
in under the ground, so it has no outline of its own. It has no collision; the landscape and the
road are as they were."""

import numpy as np

BOX = (5932.0, 6040.0, -4522.0, -4432.0)  # m: x from, x to, y from, y to
STEP = 0.3  # m between the shell's points
EDGE = 14.0  # m over which it goes under at BOX's sides
ROAD_CLEAR, ROAD_FULL = 12.0, 19.0  # m from the road's middle: none nearer, whole from here
STEEP = (0.4, 0.8)  # rise over run: no rock below the first, whole from the second
UNDER = 0.8  # m the edge runs under the ground
# m of height each bed runs (from, to) and how far out it stands: thick hard beds, thin soft ones
# worn back between them, no two alike. They come round again only past the hill's own height.
BEDS = (
    (0.0, 3.1, 1.7),
    (3.1, 3.7, 0.2),
    (3.7, 5.0, 1.0),
    (5.0, 9.2, 2.3),
    (9.2, 9.9, 0.4),
    (9.9, 11.4, 1.5),
    (11.4, 12.0, 0.3),
    (12.0, 17.2, 1.9),
    (17.2, 18.4, 0.7),
    (18.4, 20.4, 1.6),
    (20.4, 21.0, 0.1),
)
BED_CYCLE = 21.0
DIP = (0.16, -0.10)  # the beds' own tilt: rise per metre along x and y
SEED = 1251


def _smooth(t):
    t = np.clip(t, 0.0, 1.0)
    return t * t * (3 - 2 * t)


def _hash(i, j, k, salt):
    """A steady 0..1 for whole numbers (arrays)."""
    n = (i * 374761393 + j * 668265263 + k * 1440662683 + (SEED + salt) * 1274126177) & 0xFFFFFFFF
    n = ((n ^ (n >> 13)) * 1103515245) & 0xFFFFFFFF
    return ((n ^ (n >> 16)) & 0xFFFFFF) / float(0xFFFFFF)


def noise(x, y, z, size, salt):
    """Value noise in space, 0..1, over `size` metres."""
    parts = [np.asarray(a, float) / size for a in (x, y, z)]
    cell = [np.floor(a).astype(np.int64) for a in parts]
    f = [_smooth(a - c) for a, c in zip(parts, cell, strict=True)]
    out = 0.0
    for corner in range(8):
        d = [(corner >> n) & 1 for n in range(3)]
        w = np.prod([a if on else 1 - a for a, on in zip(f, d, strict=True)], axis=0)
        out = out + w * _hash(*(c + on for c, on in zip(cell, d, strict=True)), salt)
    return out


def _blur(a, sigma):
    """A gaussian blur by `sigma` cells, the edges held."""
    r = int(3 * sigma) + 1
    k = np.exp(-0.5 * (np.arange(-r, r + 1) / sigma) ** 2)
    k /= k.sum()
    for axis in (0, 1):
        pad = [(r, r) if n == axis else (0, 0) for n in (0, 1)]
        a = np.apply_along_axis(np.convolve, axis, np.pad(a, pad, mode="edge"), k, mode="valid")
    return a


def _beds(z):
    """How far out (m) the bed at height z stands, its lips a little rounded."""
    at = np.mod(z, BED_CYCLE)
    out = np.zeros_like(at)
    for low, high, far in BEDS:
        lip = 0.09
        out += far * _smooth((at - low + lip) / (2 * lip)) * _smooth((high + lip - at) / (2 * lip))
        if low == 0.0:  # and where the cycle comes round
            out += far * _smooth((at - BED_CYCLE + lip) / (2 * lip))
    return out


def build(surface, road_dist):
    """(points n x 3 m, normals n x 3, triangles m x 3, share n): the shell in the world. `surface`
    and `road_dist` take arrays of x and y (m). `share` is 1 on whole rock and 0 at its edge."""
    x0, x1, y0, y1 = BOX
    xs, ys = np.arange(x0, x1 + STEP / 2, STEP), np.arange(y0, y1 + STEP / 2, STEP)
    x, y = np.meshgrid(xs, ys)
    ground = surface(x, y)
    base = _blur(ground, 1.6 / STEP)  # the 7 m facets' creases taken off
    dy, dx = np.gradient(base, STEP)
    slope = np.hypot(dx, dy)
    share = _smooth((_blur(slope, 1.5 / STEP) - STEEP[0]) / (STEEP[1] - STEEP[0]))
    inside = np.minimum.reduce([x - x0, x1 - x, y - y0, y1 - y])
    share = share * _smooth(inside / EDGE)
    share = share * _smooth((road_dist(x, y) - ROAD_CLEAR) / (ROAD_FULL - ROAD_CLEAR))
    # A ragged edge, so the rock comes out of the turf in tongues.
    ragged = noise(x, y, base, 5.0, 1) * 0.6 + noise(x, y, base, 1.7, 2) * 0.4
    share = _smooth((share - 0.55 * ragged) / 0.45)

    # Beds, wandering a little along the face, each one set in or out from block to block.
    warp = 3.0 * (noise(x, y, base, 17.0, 3) - 0.5) + 1.1 * (noise(x, y, base, 4.0, 4) - 0.5)
    height = base + DIP[0] * (x - x0) + DIP[1] * (y - y0) + warp
    tops = np.array([high for _low, high, _far in BEDS])
    bed = np.searchsorted(tops, np.mod(height, BED_CYCLE)).clip(0, len(BEDS) - 1)
    wide = 4.0 + 3.5 * _hash(bed, bed, bed, 14)  # each bed's own joint spacing
    u = (x + 0.45 * y + 5.0 * noise(x, y, base, 9.0, 5)) / wide + _hash(bed, bed, bed, 6)
    v = (y - 0.45 * x + 5.0 * noise(x, y, base, 9.0, 7)) / wide + _hash(bed, bed, bed, 8)
    iu, iv = np.floor(u).astype(np.int64), np.floor(v).astype(np.int64)
    block = _hash(iu, iv, bed, 9)
    near = np.minimum.reduce([u - iu, iu + 1 - u, v - iv, iv + 1 - v]) * wide
    joint = 1 - _smooth(near / 0.45)
    # Where the rock is massive the beds hardly show; elsewhere they're cut deep.
    cut = _smooth((noise(x, y, base, 9.0, 15) - 0.25) / 0.3)
    ledge = _beds(height) * (0.45 + 0.75 * cut) + 0.6 * (1 - cut)
    out = ledge * (0.5 + 0.7 * block) + 1.3 * (block - 0.45) - 0.5 * joint * (0.4 + cut)
    # Buttresses between gullies that run down the face.
    line = noise(x + 2.5 * warp, y, 0 * x, 13.0, 10)
    gully = 1 - _smooth(np.abs(line - 0.5) / 0.16)
    out = out * (1 - 0.85 * gully) + 3.2 * noise(x, y, 0 * x, 15.0, 11) * (1 - gully)
    out += 0.8 * (noise(x, y, base, 2.2, 12) - 0.5) + 0.35 * (noise(x, y, base, 0.8, 13) - 0.5)
    out = np.maximum(out, 0.12) + np.maximum(ground - base, 0)

    size = np.sqrt(1 + slope**2)
    # More out than up: on a face the beds stand out of it, and the hill gets no taller.
    away = np.stack([-dx / size, -dy / size, 0.45 / size], axis=-1)
    points = np.stack([x, y, base], axis=-1) + away * (out * share)[..., None]
    points[..., 2] -= (1 - share) ** 2 * (UNDER + np.maximum(base - ground, 0))
    # Its outermost points under the ground where they ended up, whatever the slope did.
    rim = share <= 0.02
    below = surface(points[..., 0], points[..., 1]) - UNDER
    points[..., 2] = np.where(rim, np.minimum(points[..., 2], below), points[..., 2])

    rows, cols = x.shape
    at = np.arange(rows * cols).reshape(rows, cols)
    a, b, c, d = at[:-1, :-1], at[:-1, 1:], at[1:, 1:], at[1:, :-1]
    some = np.maximum.reduce([share[:-1, :-1], share[:-1, 1:], share[1:, 1:], share[1:, :-1]]) > 0
    tris = np.concatenate(
        [np.stack([a, b, c], -1)[some], np.stack([a, c, d], -1)[some]]
    )  # normals up: x to y is towards +z
    used, index = np.unique(tris, return_inverse=True)
    tris = index.reshape(-1, 3)
    p = points.reshape(-1, 3)[used]
    face = np.cross(p[tris[:, 1]] - p[tris[:, 0]], p[tris[:, 2]] - p[tris[:, 0]])
    normals = np.zeros_like(p)
    for corner in range(3):
        np.add.at(normals, tris[:, corner], face)
    normals /= np.maximum(np.linalg.norm(normals, axis=1, keepdims=True), 1e-9)
    return p, normals, tris, share.reshape(-1)[used]


def rim_points(points, tris):
    """The shell's open edge: every point on a side only one triangle has."""
    sides = np.sort(np.concatenate([tris[:, [0, 1]], tris[:, [1, 2]], tris[:, [2, 0]]]), axis=1)
    side, count = np.unique(sides, axis=0, return_counts=True)
    return points[np.unique(side[count == 1])]


def fill(part, points, normals, tris, origin):
    """The shell into a gltf_writer Part, about `origin` (m). Its UVs are the world's x and y in
    metres, so its tangents lie as the landscape's do and the ground's normals read the same."""
    ox, oy, oz = origin
    for (x, y, z), n in zip(points.tolist(), normals.tolist(), strict=True):
        part.vertex(((x - ox) * 100, (y - oy) * 100, (z - oz) * 100), n, (x - ox, y - oy))
    part.indices.extend(tris.reshape(-1).tolist())
