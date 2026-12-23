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
STEP = 0.25  # m between the shell's points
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
FRONT = 0.24  # m further out per metre up a bed's front
DIP = (0.34, -0.20)  # the beds' own tilt: rise per metre along x and y
CREASE = 0.88  # cosine: faces that turn more than about 28 degrees meet in a hard edge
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


def _broken(u, v, salt):
    """The plane (u, v) (in blocks) broken into uneven straight-sided blocks, a different pattern
    for each value of `salt` (an array): each point's block number, the way from its block's middle
    to it, and how far it is from the crack to the next block."""
    iu, iv = np.floor(u).astype(np.int64), np.floor(v).astype(np.int64)
    best, second = np.full(np.shape(u), np.inf), np.full(np.shape(u), np.inf)
    number, away_u, away_v = np.zeros_like(iu), np.zeros_like(u), np.zeros_like(u)
    for du in (-1, 0, 1):
        for dv in (-1, 0, 1):
            cu, cv = iu + du, iv + dv
            to_u = u - cu - 0.1 - 0.8 * _hash(cu, cv, salt, 20)
            to_v = v - cv - 0.1 - 0.8 * _hash(cu, cv, salt, 21)
            far = np.hypot(to_u, to_v)
            first = far < best
            second = np.where(first, best, np.minimum(second, far))
            best = np.where(first, far, best)
            number = np.where(first, cu * 7919 + cv, number)
            away_u, away_v = np.where(first, to_u, away_u), np.where(first, to_v, away_v)
    return number, away_u, away_v, second - best


def _facets(u, v, salt, size, tilt, offset, turn):
    """Flat facets `size` m across, each set in or out by up to `offset` m and tipped by up to
    `tilt` (rise over run): broken rock has planes and edges, and no curves."""
    number, au, av, _crack = _broken(u / size, v / size, salt)
    out = offset * (2 * _hash(number, salt, salt, turn) - 1)
    out = out + 2 * tilt * size * au * (_hash(number, salt, salt, turn + 1) - 0.5)
    return out + 2 * tilt * size * av * (_hash(number, salt, salt, turn + 2) - 0.5)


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

    # Beds, wandering a little along the face; each has its own pattern of straight joints, and
    # what varies over the face is taken at a block's middle, so a block moves as one.
    height = base + DIP[0] * (x - x0) + DIP[1] * (y - y0) + 2.4 * (noise(x, y, base, 19.0, 3) - 0.5)
    lows = np.array([low for low, _high, _far in BEDS])
    fars = np.array([far for _low, _high, far in BEDS])
    turn = np.floor(height / BED_CYCLE).astype(np.int64)
    within = height - turn * BED_CYCLE
    bed = np.searchsorted(lows, within, side="right") - 1
    layer = turn * len(BEDS) + bed
    wide = 3.2 + 5.0 * _hash(layer, layer, layer, 14)
    number, au, av, crack = _broken((x + 0.5 * base) / wide, (y - 0.3 * base) / wide, layer)
    mx, my = x - au * wide, y - av * wide
    block = _hash(number, layer, layer, 9)
    worn = _smooth((noise(mx, my, 0 * x, 9.0, 15) - 0.38) / 0.3)  # 0 where the rock is massive
    out = fars[bed] * (0.35 + 0.75 * worn) * (0.55 + 0.6 * block) + 0.9 * (block - 0.4)
    # A bed's front stands steeper than the hill, so its top is a tread.
    out += FRONT * (within - lows[bed])
    # Buttresses between gullies that run down the face.
    line = noise(mx, my, 0 * x, 13.0, 10)
    gully = 1 - _smooth(np.abs(line - 0.5) / 0.16)
    out = out * (1 - 0.8 * gully) + 3.0 * noise(mx, my, 0 * x, 15.0, 11) * (1 - gully)
    # Each block broken again into facets on its face, seen along whichever way it runs.
    side = np.where(np.abs(dx) > np.abs(dy), y, x)
    whole = np.zeros_like(layer)  # these run on through the beds, or it reads as brickwork
    rough = _facets(side + 0.6 * base, base - 0.4 * side, whole, 3.4, 0.42, 0.45, 30)
    rough += _facets(side - 0.3 * base, base + 0.5 * side, whole + 1, 1.3, 0.38, 0.14, 40)
    out -= 0.45 * (1 - _smooth(crack * wide / 0.5)) * (0.3 + worn)
    out = np.maximum(out, 0.12) * share + rough * np.clip(3 * share, 0, 1)
    out = np.maximum(out, 0.05 * share) + np.maximum(ground - base, 0) * share

    size = np.sqrt(1 + slope**2)
    # More out than up: on a face the beds stand out of it, and the hill gets no taller.
    away = np.stack([-dx / size, -dy / size, 0.45 / size], axis=-1)
    points = np.stack([x, y, base], axis=-1) + away * out[..., None]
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
    p, normals, tris, share = _edged(p, tris, share.reshape(-1)[used])
    return p, normals, tris, share


def _edged(p, tris, share):
    """The mesh with its edges kept hard: at each corner of a triangle the normal is the mean of
    only those faces round that point that turn less than CREASE from it, and a point is doubled
    where those differ. Meaned over every face, broken rock shaded like melted wax."""
    face = np.cross(p[tris[:, 1]] - p[tris[:, 0]], p[tris[:, 2]] - p[tris[:, 0]])
    unit = face / np.maximum(np.linalg.norm(face, axis=1, keepdims=True), 1e-12)
    corner, of = tris.reshape(-1), np.repeat(np.arange(len(tris)), 3)
    order = np.argsort(corner, kind="stable")
    start = np.searchsorted(corner[order], np.arange(len(p) + 1))
    count = np.diff(start)
    normals = np.zeros((len(corner), 3))
    for n in range(count.max()):  # the n-th face round each corner's point
        has = count[corner] > n
        other = of[order[start[corner[has]] + n]]
        alike = np.einsum("ij,ij->i", unit[of[has]], unit[other]) > CREASE
        normals[has] += face[other] * alike[:, None]
    normals /= np.maximum(np.linalg.norm(normals, axis=1, keepdims=True), 1e-12)
    keys = np.column_stack([corner, np.round(normals * 200).astype(np.int64)])
    _rows, first, index = np.unique(keys, axis=0, return_index=True, return_inverse=True)
    return p[corner[first]], normals[first], index.reshape(-1, 3), share[corner[first]]


def rim_points(points, tris):
    """The shell's open edge: every point on a side only one triangle has (points at the same
    place are one: _edged doubles them)."""
    points, index = np.unique(np.round(points, 6), axis=0, return_inverse=True)
    tris = index.reshape(-1)[tris]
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
