"""Vael cascade. Local +Y is upstream, Z is height above the buried foot."""

from itertools import pairwise

import numpy as np  # ty: ignore[unresolved-import]

ORIGIN = np.array([-6532.0, -3160.0, 332.0])
C, S = np.cos(np.deg2rad(40)), np.sin(np.deg2rad(40))
AXES = np.array([[S, C, 0], [-C, S, 0], [0, 0, 1]])
POOL = 23.5


def sat(x):
    return np.clip(x, 0, 1)


def stream(y):
    return -4 + 2.4 * np.sin((y - 19) * 0.115) - 0.079 * (y - 19)


def granite():
    """Work in an oblique section so that recessed joints can undercut a shelf.
    t = y + 0.45 z is strictly ordered, even where the face doubles back.
    """
    x, t = np.meshgrid(np.linspace(-48, 48, 481), np.linspace(-43, 143, 931))
    levels = np.array(
        [
            [-34, 24],
            [-12, 24],
            [-10, 28],
            [-5, 41],
            [1, 42],
            [3, 46],
            [7, 64],
            [13, 65],
            [14, 70],
            [18, 90],
            [104, 95.55],
        ]
    )
    z = np.interp(t, levels[:, 0] + 0.45 * levels[:, 1], levels[:, 1])
    y = t - 0.45 * z
    dx = x - stream(np.maximum(y, 18))
    # Intersection of tall inclined joints and shallower cross fractures.
    # Different offsets across bedding contacts produce shelves of unequal depth.
    rng = np.random.default_rng(543)

    def splits(u, boundaries):
        k = np.searchsorted(boundaries, u)
        lo, hi = boundaries[k - 1], boundaries[k]
        return k, np.minimum(u - lo, hi - u), u - lo

    strike = x + 0.078 * z + 0.011 * t + 1.25 * np.sin(0.115 * z + 0.047 * x)
    bed = z + 0.165 * x - 0.075 * y + 0.44 * np.sin(x * 0.26)
    j, edge, r = splits(
        strike,
        np.array([-90, -39, -35, -27, -21, -18, -11, -7, -1, 2, 11, 14, 21, 25, 33, 39, 44, 90]),
    )
    b, seam, h = splits(
        bed, np.array([-20, 18, 24, 30, 32, 39, 48, 53, 55, 62, 67, 76, 79, 83, 95, 120])
    )
    planes = rng.uniform(-4, 5, (20, 20))[j, b] + rng.uniform(-0.66, 0.66, (20, 20))[j, b] * r
    blocks = rng.uniform(-5, 5, 20)[j] + planes + 0.25 * h
    blocks -= 3.8 * sat(1 - edge * 1.45) + 2.9 * sat(1 - seam * 2)
    from scipy.ndimage import gaussian_filter, map_coordinates  # ty: ignore[unresolved-import]

    grid = rng.normal(size=(150, 150))

    def rough(scale):
        return map_coordinates(grid, [t / scale, x / scale], order=1, mode="grid-wrap")

    # A broken amphitheatre around three resistant beds.
    banks = sat((abs(dx) - 2.35 + 0.35 * rough(3)) / 2.65)
    outer = sat((abs(dx) - 6) / 12)
    relief = 1.65 * rough(6) + 0.54 * rough(1.56) + 0.18 * rough(0.49)
    escarpment = 9 * outer + gaussian_filter(blocks, (1.2, 2.5)) * sat((abs(dx) - 4) / 6) + relief
    escarpment += 0.94 * np.tanh(3 * rough(3) + 0.35 * rough(0.82)) * outer
    escarpment -= 0.9 + sat(1 - abs(dx) / 6) * 1.2
    shelf = sat((y + 12) / 7)
    high = sat((y - 11) / 9)
    channel = -0.52 + (0.59 * relief + 2.8 + sat(gaussian_filter(blocks, 2) * 0.1) * 4.5) * banks
    face = escarpment * (1 - high) + channel * high
    face -= high * sat((abs(dx) - 5) / 16) * (5 + 0.45 * gaussian_filter(blocks, 3))
    face -= sat((abs(x) - 9) / 21) * sat((t - 57) / 7) * sat((89 - t) / 14) * 5
    # Round off narrow needles along the exposed crest. Retain the
    # strong bedding breaks below, where the fault blocks are wider.
    crest = sat((t - 39) / 13) * outer
    face += crest * (gaussian_filter(face, (1.3, 5.2)) - face)
    face = np.minimum(face, 98 - z + 1.28 * rough(4) + 0.31 * rough(1.2))
    # Pool, eroded outlet and loose, bevel-cut granite at the foot.
    radius = np.hypot((x + 3) / 13, (y + 21) / 10)
    shore = sat((radius - 0.68) * 2.75)
    rubble = np.zeros_like(x)
    for count, lo, hi in [(95, 1.15, 4.4), (660, 0.38, 1.6), (1400, 0.16, 0.58)]:
        for _ in range(count):
            a = rng.uniform(-31, 30)
            d = rng.uniform(-42, -8)
            size = rng.uniform(lo, hi)
            if np.hypot((a + 3) / 13, (d + 21) / 10) < 0.93:
                continue
            i, k = int((a + 48) * 5), int((d + 10.8 + 43) * 5)
            n = int(size * 10) + 2
            region = np.s_[max(0, k - n) : k + n, max(0, i - n) : i + n]
            u, v = (x[region] - a) / size, (y[region] - d) / size
            p = rng.uniform(-3.14, 3.14)
            m = u * np.cos(p) + v * np.sin(p)
            cross = (v * np.cos(p) - u * np.sin(p)) * rng.uniform(0.77, 1.64)
            lip = np.minimum.reduce(
                [1 - abs(m), 1 - abs(cross), 1.36 - abs(m + cross), 1.54 - abs(m - cross)]
            )
            top = (
                rng.uniform(0.55, 1.25)
                + rng.uniform(-0.47, 0.47) * m
                + rng.uniform(-0.44, 0.44) * cross
            )
            rubble[region] = np.maximum(rubble[region], size * np.minimum(top, lip * 3.3))
    apron = POOL - 3.7 + shore * (4.6 + 0.37 * relief) + rubble
    apron -= sat((-y - 27) / 14) * (4 + rough(3))
    apron -= sat(1 - abs(x + 1) / 5) * sat((-y - 27) / 5) * 1.1
    apron += sat((abs(x) - 12) / 16) * sat((y + 33) / 22) * (9 + gaussian_filter(blocks, 1.5) * 0.5)
    z = apron * (1 - shelf) + (z + face) * shelf
    # Roll the back and both flanks into the measured valley walls.
    rim = np.minimum.reduce([48 - abs(x), t + 43, 143 - t])
    fade = np.minimum.reduce([sat((48 - abs(x)) / 17), sat((t + 43) / 17), sat((143 - t) / 7)])
    z = 2 + np.maximum(0, z - 2) * sat(
        fade + 0.041 * rough(3) * sat(4 * fade) * sat(4 - 4 * fade) * sat((-t - 12) / 7)
    )
    z[rim < 0.01] = 2
    # Pull the buried toe of the back wall in from the adjacent ravine.
    y = t - 0.45 * z - 0.69 * np.maximum(0, t - 60) * (1 - sat(z / 89))
    x = x - 0.70 * np.maximum(0, x - 9) * sat((y - 43) / 29)
    return np.stack([x, y, z], axis=-1)


if __name__ == "__main__":
    import sys
    from pathlib import Path

    np.save(Path(sys.argv[1]) / "rock.npy", granite())


def water(level):
    """Ruled ribbons over three lips, with free jets between contacts.
    UV0: left 70% is moving water, right 28% is mist and basin.
    """
    verts, faces, uv = [], [], []

    def sheet(x, y, z, u, v):
        ids = np.arange(x.size).reshape(x.shape) + len(verts)
        verts.extend(np.stack([x, y, z], axis=-1).reshape(-1, 3).tolist())
        uv.extend(np.stack([u, v], axis=-1).reshape(-1, 2).tolist())
        for row, nextrow in pairwise(ids):
            for i in range(len(row) - 1):
                a, b, c, d = int(row[i]), int(nextrow[i]), int(nextrow[i + 1]), int(row[i + 1])
                faces.extend([(a, b, c), (a, c, d)])

    # Constant stations at impacts preserve the silhouette across reductions.
    n = [32, 15, 8][level]
    q = np.linspace(0, 1, n + 1)[:-1]
    upstream = np.linspace(95, 18, n * 2 + 1)[:-1]
    yy = [upstream]
    zz = [90.28 + (upstream - 18) * 0.0645]
    for y, z, landing, base, lip in [
        (18, 90.28, 10, 65.44, 6),
        (6, 65.44, -1, 42.64, -5),
        (-5, 42.64, -16, 22.8, -17),
    ]:
        yy.append(y + (landing - y) * q)
        zz.append(z + (base - z) * q**2)
        if base > 23:
            run = np.linspace(0, 1, n // 4 + 1)[:-1]
            yy.append(landing + (lip - landing) * run)
            zz.append(base + 0.19 * np.sin(np.pi * run))
    y = np.r_[np.concatenate(yy), -16]
    z = np.r_[np.concatenate(zz), 22.8]
    length = np.r_[0, np.cumsum(np.hypot(np.diff(y), np.diff(z)))]

    # Round both shelf turns in metres (not rows; stations bunch at the lips).
    # Carry the jet out over the shelf rather than laying a flat sunlit cap on it.
    def round_turn(values):
        return np.mean(
            [np.interp(length + d, length, values) for d in np.linspace(-5, 5, 21)], axis=0
        )

    blend = sat((90 - z) / 9) * sat((z - 23) / 8)
    y += blend * (round_turn(y) - y)
    z += blend * (round_turn(z) - z)
    turns = sum(np.exp(-(((z - b) / 5) ** 2)) for b in (65, 42))
    impact = sum(np.exp(-(((z - b) / 1.95) ** 2)) for b in (65, 42, 24))
    fall = sat((90 - z) / 8)
    width = 3.4 + fall * (0.66 + 0.53 * np.sin(z * 0.29)) + 0.38 * impact + 1.2 * sat((y - 18) / 3)
    drift = 1.55 * sat((68 - z) / 13) - 2.7 * sat((46 - z) / 9)
    spread = np.random.default_rng(349)
    # Main veil and thinner, laterally separating strands. Stagger their
    # forward throw and release so the edges do not trace parallel cards.
    for k in range([11, 8, 6][level]):
        cols = [19, 9, 5][level] if not k else [3, 2, 1][level]
        start = 0 if not k else n * 2 - 1
        across = np.linspace(-1, 1, cols + 1)[None, :]
        phase = k * 4.37
        strand = (1 if k % 2 else -1) * (0.48 + 0.046 * k)
        lateral = across if not k else strand + across * (0.36 + 0.065 * np.cos(phase))
        offset = width[:, None] * lateral * (1 if k else 1 + 0.22 * fall[:, None])
        ripple = np.sin(17.51 * lateral + length[:, None] * 0.25 + phase) * 0.086
        ripple = ripple + spread.standard_normal((len(y), len(across[0]))) * (
            0.052 + 0.07 * impact[:, None]
        )
        x = stream(np.maximum(y, 18))[:, None] + offset + drift[:, None]
        x += (fall[:, None] * 0.085 + 0.04) * np.sin(length[:, None] * 0.44 + phase + lateral * 3)
        if k:
            x += fall[:, None] * np.sin(z[:, None] * 0.16 + phase) * 0.40
            x += spread.normal(size=x.shape) * (0.055 + 0.22 * fall[:, None])
        else:
            x += spread.normal(size=x.shape) * (0.035 + 0.078 * fall[:, None])
        forward = (0.12 + (0.12 + 0.075 * k if k else 0)) * fall
        py = y[:, None] - forward[:, None] + ripple + 0.25 * lateral**2
        pz = (
            z[:, None]
            + ripple * 0.62
            + impact[:, None] * (0.3 + 0.49 * np.sin(phase + across * 12))
            + turns[:, None] * (1.12 * np.sin(lateral * 3.8 + z[:, None] * 0.12) + 0.52 * lateral)
        )
        u = np.broadcast_to(
            0.26 + 0.25 * across if not k else 0.56 + 0.041 * across, x.shape
        ).copy()
        # Deform both copies of the shared sill before splitting UVs.
        pz += (
            (0.38 * np.sin(x * 1.73) - 0.51 * lateral**2)
            * sat((z[:, None] - 85) / 5)
            * sat((22 - y[:, None]) / 4)
        )
        if not k:
            # Split UVs at the sill without spanning the mist strip.
            end = 2 * n
            feeder = np.broadcast_to(0.655 + 0.045 * across, x[: end + 1].shape)
            sheet(
                x[: end + 1],
                py[: end + 1],
                pz[: end + 1],
                feeder,
                np.broadcast_to(1 - length[: end + 1, None] / 32, feeder.shape),
            )
            start = end
        v = np.broadcast_to(1 - length[:, None] / 32 + phase, x.shape)
        sheet(*(a[start:] for a in (x, py, pz, u, v)))
    # Stagger billows across the splash zone, not a row of bright ballistic arcs.
    for cx, cy, cz in [(-4, 10, 65.44), (-2.7, -1, 42.64), (-5, -16, 23.5)]:
        count = [12, 6, 3][level]
        a, q = np.meshgrid(
            np.linspace(-1, 1, [5, 3, 3][level]), np.linspace(-1, 1, [6, 4, 3][level])
        )
        for k in range(count):
            offset = (k + 0.5) / count * 2 - 1
            x = cx + offset * (5.2 + q) + a * (3.7 + 0.8 * np.sin(k))
            y = (
                cy
                - (4.1 if cz == POOL else 3.1)
                - 1.5 * np.cos(4 * k + cz)
                + 1.6 * a**2
                + 0.8 * q
                + offset * a
            )
            z = cz + 1.4 + 2.4 * np.sin(5 * k + cz) + q * (5 + np.cos(k)) + 1.6 * a * offset
            if cz == POOL:
                z = np.maximum(z, POOL - 1 + 0.5 * q)
            sheet(x, y, z, 0.748 + (-1) ** k * 0.033 * a, 0.5 + 0.48 * q)
    # Extend the water surface through the raised rim; its perimeter is buried.
    n = [27, 13, 7][level]
    u, v = np.meshgrid(np.linspace(0, 1, n + 1), np.linspace(1, 0, n + 1))
    x = -3 + (u - 0.5) * 30
    y = -21 + (v - 0.5) * 23
    d = np.hypot(x + 4, y + 16)
    z = POOL + 0.075 * np.sin(d * 3.2) + 0.21 * np.exp(-0.11 * d * d)
    sheet(x, y, z, 0.796 + 0.193 * u, 0.01 + 0.98 * v)
    return verts, faces, uv
