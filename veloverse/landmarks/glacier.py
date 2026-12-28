"""Frostholm ablation tongue. Local +Y runs up the valley; metres from the buried pivot."""

import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]


def sat(a):
    return np.clip(a, 0, 1)


def channel(y):
    return -12 + 3.1 * np.sin((y + 17) * 0.14) + 0.059 * y


def tongue(out):
    from scipy.ndimage import gaussian_filter, map_coordinates  # ty: ignore[unresolved-import]
    from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]

    rng = np.random.default_rng(571)
    x, t = np.meshgrid(np.linspace(-69, 65, 501), np.linspace(-78, 123, 751))
    shape = x.shape

    def noise(a, b, scale, order=1, mode="wrap"):
        return map_coordinates(
            rng.standard_normal((256, 256)), [a / scale, b / scale], order=order, mode=mode
        )

    # A folded surface coordinate. Raise the middle strip into the cliff, then
    # roll the sheet over the brow. The tongue fans out below the icefall.
    u = x + 4 * np.sin(t * 0.046) + 0.08 * t
    margin = sat((64 - abs(u)) / 21)
    bow = 0.0041 * (x + 12) ** 2 + 3.2 * np.sin(x * 0.15) + 2.7 * np.sin(x * 0.072)
    q = t - bow
    ice = sat((q + 19) / 5)
    rise = sat((q + 15) / 36)
    y = t - 28 * rise
    fine = noise(x, t, 2)
    grain = noise(x, t, 1.25)
    roll = noise(x, t, 6, 3)

    # Divergent longitudinal joints at the nose, pulled obliquely
    # across the flow where the slope breaks above the terminus.
    def joints(a, b, spacing):
        seeds = rng.uniform(-180, 180, (int((360 / spacing) ** 2), 2))
        d, idx = cKDTree(seeds).query(np.stack((a, b), axis=-1), k=2)
        return d[:, :, 1] - d[:, :, 0], np.sin(idx[:, :, 0] * 27.73), d[:, :, 0]

    shear = x * (1 + 0.0017 * t) + 0.15 * t + 0.73 * roll + 0.105 * grain
    edge, block, radius = joints(shear, 0.42 * q + 0.12 * x, 9.6)
    split, slab, _ = joints(0.43 * x + 0.7 * roll, t + 5 * np.sin(0.055 * x) + 0.13 * grain, 13.2)
    fissure = sat(1 - edge / (1.45 + 0.41 * roll.clip(-1, 1)))
    transverse = sat(1 - split / 1.95) * sat((q - 8) / 30)
    depth = np.maximum(fissure * (0.68 + 0.23 * np.cos(0.34 * x + 0.081 * t)), transverse * 0.94)
    # Less open firn upstream; smaller inclined fissures branch off the
    # master joints at the free face, where the compression is lost.
    weather = sat((q - 35) / 62)
    minor = sat(1 - abs(np.sin(0.85 * shear + 0.087 * q + 0.5 * roll)) / 0.32) * sat(0.44 + roll)
    depth = (depth + 0.39 * minor) * (1 - 0.55 * weather)
    crown = (
        3.6 * gaussian_filter(block, 2.1)
        + 1.75 * gaussian_filter(slab, 2.3)
        - 0.33 * radius
        + 1.45 * roll
        + grain * 0.3
    )
    # Calving scars and tilted slabs. The central recess is the drainage portal.
    face = sat((q + 20) / 12) * sat((38 - q) / 15)
    portal = sat(1 - abs(x + 11 + 0.2 * q) / 8) * sat((8 - q) / 12)
    # Shear the nearly vertical free face back into the hill around
    # the portal, varying the rake and width of each pillar.
    cut = (
        1.7 * gaussian_filter(block, 2.8)
        + 0.65 * roll
        + 3.9 * depth
        + 5 * portal
        + 2.1 * np.sin(0.48 * x) * rise
    )
    y += face * cut
    z = (
        21
        + rise
        * (30 + 0.158 * t + 5.3 * np.sin(0.084 * x) + crown * (1 - 0.63 * weather) + 2.3 * minor)
        - depth * (2.5 + 10 * rise) * np.clip(1.2 - 0.007 * t, 0.39, 1)
    )
    z -= portal * 5
    # Hummocky till, ice-cored lateral ridges, incised meltwater bed.
    dist = abs(x - channel(y))
    bed = sat((8.2 + 0.44 * roll - dist) / 4.8)
    bank = 0.35 * np.exp(-(((dist - 6) / 3.6) ** 2))
    base = 15 + 0.128 * (t + 74) + 0.038 * x + bank + 0.54 * roll + 0.22 * grain - 0.58 * bed
    base += 3.1 * np.exp(-(((abs(x + 9) - 42) / 11) ** 2))
    # Planar cuts through irregular angular rubble, from grit mounds
    # to house-sized toppled seracs. Each has a root in the apron.
    height = np.zeros(shape)
    berg = np.zeros(shape)
    clast = np.zeros(shape)
    for count, lo, hi, low, high, frozen in [
        (2700, 0.27, 1.28, -72, -12, 0),
        (157, 0.92, 2.8, -59, -10, 0),
        (37, 1.75, 5.8, -35, -11, 1),
    ]:
        for _ in range(count):
            cx = rng.uniform(-60, 55)
            cy = rng.uniform(low, high) + 0.004 * (cx + 12) ** 2
            size = rng.uniform(lo, hi)
            if abs(cx - channel(cy)) < 5.4 + size * 0.94:
                continue
            j, i = np.searchsorted(t[:, 0], cy), np.searchsorted(x[0], cx)
            w = int(size * 6) + 2
            region = np.s_[max(0, j - w) : j + w, max(0, i - w) : i + w]
            a = (x[region] - cx) / size
            b = (t[region] - cy) / size
            angle = rng.uniform(0, 6.28)
            r = a * np.cos(angle) + b * np.sin(angle)
            s = (b * np.cos(angle) - a * np.sin(angle)) * rng.uniform(0.83, 1.8)
            plane = np.minimum.reduce(
                [1 - abs(r), 1 - abs(s), 1.24 - abs(r + 0.76 * s), 1.28 - abs(s - 0.56 * r)]
            )
            h = (
                size
                * rng.uniform(0.54, 1.21)
                * (1 + 0.55 * frozen)
                * np.minimum(plane * 4.1, 0.8 + rng.uniform(-0.52, 0.52) * r + 0.22 * s)
            )
            if not frozen:
                # Leave lanes of finer sediment between the larger stones.
                h *= 1.15 if size > 1.25 else 0.55
                if size > 1.25 and np.any(height[region][plane > 0.05] > 1.0):
                    continue
                clast[region] = np.where(
                    h > height[region], sat(h * 2) * (0.36 + 0.6 * (angle / 6.28)), clast[region]
                )
            berg[region] = np.where(h > height[region], frozen * sat(h / size * 2), berg[region])
            height[region] = np.maximum(h, height[region])
    # Boulders stranded along the two banks. Cut a bevel at the foot,
    # leaving a strip of lower, finer bed exposed between the banks.
    stones = np.zeros(shape)
    tumble = np.random.default_rng(314)
    for side in (-1, 1):
        for k in range(280):
            cy = tumble.uniform(-72, -25)
            radius = tumble.uniform(1.1, 2.65) if k < 35 else tumble.uniform(0.29, 1.06)
            cx = channel(cy) + side * (tumble.uniform(3.2, 15) + radius)
            j, i = np.searchsorted(t[:, 0], cy), np.searchsorted(x[0], cx)
            w = int(radius * 6) + 2
            region = np.s_[max(0, j - w) : j + w, i - w : i + w]
            a, b = (x[region] - cx) / radius, (t[region] - cy) / radius
            angle = tumble.uniform(0, 6.28)
            r = a * np.cos(angle) + b * np.sin(angle)
            s = (b * np.cos(angle) - a * np.sin(angle)) * tumble.uniform(0.84, 1.64)
            plane = np.minimum.reduce(
                [1 - abs(r), 1 - abs(s), 1.43 - abs(r + s), 1.22 - abs(r - s)]
            )
            if np.any(stones[region][plane > -0.1] > 0.15) or np.any(berg[region][plane > 0] > 0.1):
                continue
            top = 0.92 + tumble.uniform(-0.36, 0.36) * r + tumble.uniform(-0.41, 0.41) * s
            h = radius * tumble.uniform(0.7, 1.48) * np.minimum(plane * 4.7, top)
            stones[region] = np.maximum(stones[region], h)
            clast[region] = np.where(h > 0, tumble.uniform(0.3, 0.98), clast[region])
    base += height * (1 - 0.88 * bed)
    base += bed * (15.2 + 0.135 * (y + 74) + 0.11 * grain - base) * 0.91
    base += stones
    height += stones
    z = np.maximum(base, base * (1 - ice) + ice * z)
    exposed = ice * sat((z - base) / 1.7)
    # Feather all four edges under the mapped valley walls. No exposed
    # vertical closure, even where the snowfield crosses the rear saddle.
    rim = np.minimum.reduce([x + 69, 65 - x, t + 78])
    z = 3 + (z - 3) * sat(rim / 13) * (0.46 + 0.54 * margin)
    # Smooth the youngest fractures less than the old ice.
    oval = 1 - ((x + 5 + 0.087 * t) / 69) ** 2 - (np.minimum(t - 27, 0) / 110) ** 2
    z = 3 + (z - 3) * sat(oval * 3.1 + 0.065 * roll)
    z -= sat((z - 4) / 7) * sat((-y - 47) / 22) ** 2 * sat((y + 78) / 10) * 3.4
    x = x + 0.063 * grain + 0.052 * (z - 24) * np.sin(0.18 * x + 0.025 * t) * exposed
    # Preserve the planar tops and edges of freshly dropped clasts.
    z += (gaussian_filter(z, 0.81) - z) * (1 - 0.78 * sat(height * 2.6)) + 0.17 * fine * sat(
        rim / 12
    )
    # Gradual valley-side transition across the lateral debris.
    z += sat(1 - margin) * sat(rim / 11) * sat(oval * 5) * 1.3 * roll
    y = gaussian_filter(y, 1.27)
    y -= 0.17 * height * berg
    # The buried skirt must stay convex: the underside is a triangle fan.
    weight = sat(rim / 6)
    x = weight * x + (1 - weight) * np.linspace(-69, 65, 501)
    y = weight * y + (1 - weight) * (t - 28 * rise)
    # Continue the same skin past the icefall. In the carved plan a spur
    # splits the upper basin at y=130. The left trough runs to x=-50,
    # the narrower tributary to x=30. Both run under the snow saddle.
    extra = np.arange(95.5, 241, 0.5)
    xx, yy = np.meshgrid(x[0], extra)
    x = np.vstack([x, xx])
    y = np.vstack([y, yy])

    def extend(field):
        return np.vstack([field, np.zeros_like(xx)])

    z, depth, exposed, bed, berg, clast = map(extend, (z, depth, exposed, bed, berg, clast))
    # Widen the shoulders without moving the central pillars or apron.
    x += np.sign(x) * np.maximum(abs(x) - 29, 0) * 0.42
    # Keep the perimeter convex for the buried underside.
    x[:, 0], x[:, -1] = -85.8, 80.12
    blend = sat((y - 12) / 60)
    blend = blend**2 * (3 - 2 * blend)
    # Use periodic grid interpolation across the broad continuous sheet.
    drift = noise(x, y, 9, 3, "grid-wrap")
    flow = x + 9 + 14 * np.sin((y - 50) * 0.019)
    phase = y - 0.0055 * flow**2 + 3.5 * np.sin(0.075 * x + 0.041 * y) + drift * 1.32
    phase += 2.8 * np.sin(0.096 * y + 0.038 * x) + 2.4 * np.sin(phase * 0.066) + 0.001 * phase**2
    age = sat((y - 52) / 165)
    cuts = sat(1 - abs(np.sin(phase * 0.172)) / (0.57 - 0.28 * age)) ** 1.6
    cuts *= sat(0.8 + 0.48 * noise(x, y, 13, 3, "grid-wrap")) * (1 - 0.89 * age)
    crown = np.interp(
        y, [10, 42, 75, 110, 150, 186, 217, 240], [54, 61, 72, 84, 101, 117, 122, 124]
    )
    # The shoulder at the left of the basin is lower than the right.
    firn = crown + 1.1 * drift + 0.23 * noise(x, y, 2, mode="grid-wrap") - 7.3 * cuts + 0.042 * x
    firn -= 0.0032 * (x + 5) ** 2 * (1 - 0.76 * age)
    firn -= 23 * sat((y - 193) / 43) ** 2
    rim = np.minimum.reduce([x + 85.8, 80.12 - x, 240.5 - y])
    cuts *= sat((rim - 12) / 16)
    firn = 3 + (firn - 3) * sat(rim / 22)
    z += blend * (firn - z)
    depth += blend * (cuts - depth)
    exposed += blend * (1 - exposed)
    points = np.stack((x, y, z), axis=-1).reshape(-1, 3)
    masks = np.stack(
        [
            np.maximum(exposed, berg),
            depth * exposed + clast * (1 - exposed) * (1 - berg),
            bed * (1 - exposed),
            berg,
        ],
        axis=-1,
    )
    shape = x.shape
    ids = np.arange(x.size).reshape(shape)
    ring = np.concatenate([ids[0, :-1], ids[:-1, -1], ids[-1, :0:-1], ids[:0:-1, 0]])
    bottom = len(points) + np.arange(len(ring))
    points = np.vstack([points, points[ring] * [1, 1, 0], [[0, 0, 0]]])
    quads = np.stack([ids[:-1, :-1], ids[:-1, 1:], ids[1:, 1:], ids[1:, :-1]], axis=-1).reshape(
        -1, 4
    )
    walls = np.column_stack([ring, bottom, np.roll(bottom, -1), np.roll(ring, -1)])
    floor = np.column_stack([bottom, np.full_like(bottom, len(points) - 1), np.roll(bottom, -1)])
    np.savez(
        out / "tongue.npz",
        points=points,
        quads=np.vstack([quads, walls]),
        floor=floor,
        masks=masks.reshape(-1, 4),
    )


if __name__ == "__main__":
    tongue(Path(sys.argv[1]))
