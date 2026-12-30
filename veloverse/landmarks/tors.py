"""Solid Moor granite, in metres. +X and +Y follow the plan axes."""

import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from moor_outcrop import BED_CYCLE, BEDS, DIP, FRONT  # ty: ignore[unresolved-import]

ORIGIN = np.array([5264.0, -574.0, 131.0])
STEP = 0.225
LOW = np.array([-51.0, -32.0, -2.0])
DIMS = (455, 285, 230)


def bedding(x, y):
    """Broad changes of strike between crowns; retain the Moor dip on the west shoulder."""
    return DIP[0] * (0.2 * x + 4.4 * np.sin((x + 22) / 5.8)) + DIP[1] * (
        0.28 * y + 3.2 * np.sin((y - 0.32 * x) / 4.6)
    )


def field():
    """Positive inside the tor. Work locally around each joint-bounded
    stack so even the small detached-looking clitter joins its parent bed."""
    from scipy import ndimage as ndi  # ty: ignore[unresolved-import]

    rng = np.random.default_rng(1419)
    axes = [np.arange(n, dtype="f") * STEP + float(low) for n, low in zip(DIMS, LOW, strict=True)]
    x, y, z = np.ix_(*axes)
    volume = rng.standard_normal((80, 80, 80), dtype="f")

    def noise(x, y, z, scale):
        return ndi.map_coordinates(
            volume, np.broadcast_arrays(x / scale, y / scale, z / scale), order=1, mode="grid-wrap"
        )

    # Buried continuous root, eroded down to isolated shelves at either end.
    top = 13.7 - 6.8 * ((x / 43) ** 2 + ((y - 1) / 22) ** 2)
    top += 1.9 * noise(x, y, 0, 6) + 0.48 * noise(x, y, 0, 1.6)
    root = np.minimum(44 - abs(x), 24 - abs(y))
    rock = np.minimum(root, top - z).astype("f")
    # x,y, half widths, summit in local metres, joint strike (radians).
    stacks = [
        (-34, 6, 6, 7, 18, 0.18),
        (-27, 5, 7, 8, 24, 0.24),
        (-23, -2, 5, 6, 20, 0.11),
        (-17, 7, 5, 7, 22, 0.12),
        (-9, 4, 7, 8, 35, -0.17),
        (-2, 6, 6, 9, 41, -0.08),
        (6, 5, 5, 7, 32, 0.16),
        (-7, -4, 6, 5, 26, -0.21),
        (1, -5, 4, 5, 21, -0.13),
        (13, 9, 6, 7, 21, 0.25),
        (22, 2, 7, 7, 28, 0.17),
        (28, 6, 6, 6, 24, 0.23),
        (32, -1, 5, 5, 18, 0.19),
        (17, -5, 5, 4, 17, 0.06),
        (-15, -8, 4, 4, 16, 0.18),
    ]
    for _ in range(145):
        a, b = rng.uniform([-40, -18], [40, 18])
        if (a / 42) ** 2 + (b / 20) ** 2 > 1:
            continue
        w = rng.uniform(0.9, 3.8)
        stacks.append(
            (
                a,
                b,
                w,
                w * rng.uniform(0.65, 1.3),
                rng.uniform(10, 13) + w * 0.86,
                rng.uniform(-1, 1),
            )
        )
    for a, b, w, d, summit, angle in stacks:
        reach = max(w, d) * 1.85 + 2
        region = tuple(
            slice(*np.searchsorted(axis, limits))
            for axis, limits in zip(
                axes, ((a - reach, a + reach), (b - reach, b + reach), (0, summit + 8)), strict=True
            )
        )
        x, y, z = np.ix_(*(axis[r] for axis, r in zip(axes, region, strict=True)))
        # Common bedding runs through neighbouring blocks. End the tall
        # buttresses on different contacts; not every bed survives intact.
        h = z + bedding(x, y)
        q = h + 0.34 * np.sin(0.45 * x + 0.24 * y) + 0.23 * np.sin(0.72 * y + 0.15 * z)
        u = (
            (x - a) * np.cos(angle)
            + (y - b) * np.sin(angle)
            + rng.uniform(-0.066, 0.066) * (z - 10)
        )
        v = (y - b) * np.cos(angle) - (x - a) * np.sin(angle) + rng.uniform(-0.07, 0.07) * (z - 10)
        ceiling = (
            summit
            - bedding(x, y)
            + bedding(a, b)
            + rng.uniform(-0.18, 0.18) * u
            + 0.23 * np.sin(0.8 * v)
        )
        hard = np.minimum(1, w / 4)
        cycle = np.array([lo for lo, _, _ in BEDS])
        ends = np.concatenate([cycle + BED_CYCLE * i for i in range(-2, 5)])
        k = np.searchsorted(ends, q) - 1
        proud = np.tile([p for _, _, p in BEDS], 7)
        relief = (proud[k] - 1.35 + FRONT * (q - ends[k])) * hard
        # Resistant treads, joints opening on alternating sides, chamfered
        # corners and spheroidal exfoliation. The narrow beds recess deepest.
        lean = np.maximum(0, z - 12) * 0.079
        cut = rng.uniform(0.3, 0.8)
        r = relief * 0.76 - lean
        left = w + u + r + rng.uniform(-1.1, 1.2, len(ends))[k] * hard
        right = w - u + r + rng.uniform(-1.3, 0.95, len(ends))[k] * hard
        fore = d + v + r + rng.uniform(-1.5, 1.4, len(ends))[k] * hard
        rear = d - v + r + rng.uniform(-1, 1, len(ends))[k] * hard
        side = np.minimum(np.minimum(left, right), np.minimum(fore, rear))
        side = np.minimum(
            side, (w + d) * cut * 0.45 + 0.55 * (w + d) - abs(0.77 * u + 0.69 * v) + 0.43 * r
        )
        side = np.minimum(side, 0.76 * (w + d) - abs(0.79 * u - 0.65 * v) + 0.51 * r)
        if w > 4:
            fault = (
                u
                + 0.14 * v
                + rng.uniform(-0.17, 0.17) * (z - 15)
                + rng.uniform(-2.4, 2.4)
                + 0.2 * np.sin(0.68 * z)
            )
            split = np.clip(1 - abs(fault) / 0.84, 0, 1)
            side -= split * (2.6 + 0.9 * np.sin(q * 0.42))
            ceiling = ceiling - split * 3.6
        stone = np.minimum(side, ceiling - z)
        np.maximum(rock[region], stone, out=rock[region])
    # Weather the union, not each layer separately. Angular small-scale
    # spalling should interrupt rather than trace the bedding.
    rock = ndi.gaussian_filter(rock, 1.04)
    i, j, k = np.where(abs(rock) < 2)
    x, y, z = [axis[idx] for axis, idx in zip(axes, (i, j, k), strict=True)]
    rock[i, j, k] += (
        0.21 * noise(x, y, z, 2.5) + 0.096 * noise(x, y, z, 0.95) + 0.037 * noise(x, y, z, 0.36)
    )
    rock = ndi.gaussian_filter(rock, 0.94)
    # Solid vertical cores. Round the outer edge under the heath; the toe
    # must not leave a second surface under a detached upper shelf.
    x, y, z = np.ix_(*axes)
    rim = 22 * (1 - ((x / 43) ** 4 + (y / 23) ** 4) ** 0.25)
    rock = np.minimum(rock, rim)
    rock = np.maximum(rock, np.minimum(rim, 2.1 + 0.22 * rim - z))
    rock = np.maximum.accumulate(rock[:, :, ::-1], axis=2)[:, :, ::-1]
    rock = ndi.gaussian_filter(rock, (1.0, 1.0, 0.65))
    return np.minimum(rock, z)


def surface(f):
    """Dual grid: one point per cut cell, one quad around each sign change."""
    # At a diagonal saddle join the two columns on the high side.
    # Only horizontal slices can be ambiguous: every core reaches z=0.
    for _ in range(20):
        s = f > 0
        p, q, r, t = s[:-1, :-1], s[1:, :-1], s[1:, 1:], s[:-1, 1:]
        i, j, k = np.where((p == r) & (q == t) & (p != q))
        if not len(i):
            break
        f[i, j, k] = 0.02
        f[i + 1, j, k] = 0.02
        core = f[:, :, int(np.ceil(-LOW[2] / STEP)) :]
        core[:] = np.maximum.accumulate(core[:, :, ::-1], axis=2)[:, :, ::-1]
    else:
        raise ValueError("Ambiguous saddle")
    corners = []
    crossings = []
    for axis in range(3):
        step = np.eye(3, dtype=int)[axis]
        ids = np.array(np.where(np.diff(f > 0, axis=axis))).T
        p = f[tuple(ids.T)]
        q = f[tuple((ids + step).T)]
        crossings.append(ids + step * (p / (p - q))[:, None])
        a, b = np.roll(step, 1), np.roll(step, 2)
        ring = ids[:, None, :] - np.array([a + b, b, 0 * a, a])
        ring[p < 0] = ring[p < 0, ::-1]
        corners.append(np.ravel_multi_index(tuple(ring.transpose(2, 0, 1)), f.shape))
    cells, ix = np.unique(np.vstack(corners), return_inverse=True)
    ix = ix.reshape(-1, 4)
    xyz = np.vstack(crossings)
    verts = np.zeros((len(cells), 3))
    for col in ix.T:
        np.add.at(verts, col, xyz)
    verts /= np.bincount(ix.ravel())[:, None]
    verts = LOW + STEP * verts
    verts[verts[:, 2] < 0.001, 2] = 0
    assert len(verts) == len(ix) + 2
    return verts, ix


def weather(verts):
    """Erode each sloping contact laterally after joining the cores. Shear
    along the bed, retaining its height coordinate even at an undercut."""
    from scipy.ndimage import map_coordinates  # ty: ignore[unresolved-import]

    x, y, z = verts.T
    rng = np.random.default_rng(643)
    grid = rng.uniform(-1, 1, (64, 64, 64))
    h = z + bedding(x, y)

    def facet(a, b, c, size):
        return map_coordinates(grid, [a / size, b / size, c / size], mode="grid-wrap", order=1)

    # Resistant bands run out at faults instead of ringing the whole tor.
    phase = h + 0.22 * facet(x, y, z, 3.7) + 0.2 * np.sin(0.31 * y)
    breaks = np.array([i * BED_CYCLE + low for i in range(-2, 5) for low, _, _ in BEDS])
    lift = np.tile([r for _, _, r in BEDS], 7)
    idx = np.searchsorted(breaks, phase) - 1
    t = phase - breaks[idx]
    strength = np.clip(0.5 + t / 0.45, 0, 1)
    relief = lift[idx - 1] * (1 - strength) + lift[idx] * strength + FRONT * t - 1.5
    fade = np.clip((z - 3) / 6, 0, 1)
    dx = fade * (
        0.75 * relief * np.sin(x * 0.22 + y * 0.08)
        + 1.9 * facet(x, y, 1.6 * h, 6.4)
        + 0.46 * facet(x, y, h, 1.9)
    )
    dy = fade * (
        0.87 * relief * np.tanh(y * 0.3)
        + 1.67 * facet(y, h * 1.8, x, 5.4)
        + 0.39 * facet(y, h, x, 1.65)
    )
    dz = fade * (0.66 * facet(x, y, h, 3.1) + 0.18 * facet(x, y, h, 1.04))
    # A shallow convex underside keeps huge coplanar collapse fans from
    # dragging the rim inwards during simplification.
    dz += 0.69 * ((x / 43) ** 2 + (y / 23) ** 2) * np.clip(1 - z / 3, 0, 1)
    return np.stack([x + dx, y + dy, h + dz - bedding(x + dx, y + dy)], axis=1)


if __name__ == "__main__":
    v, f = surface(field())
    v = weather(v)
    print(len(v), len(f), v.min(0), v.max(0), flush=True)
    np.savez(Path(sys.argv[1]) / "source.npz", points=v, faces=f)
