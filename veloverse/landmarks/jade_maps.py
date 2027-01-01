"""Tiling water maps for the Jade falls kit: streaks, foam and mist. python3 jade_maps.py OUT"""

import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from PIL import Image  # ty: ignore[unresolved-import]
from scipy import ndimage as nd  # ty: ignore[unresolved-import]

RNG = np.random.default_rng(92)


def noise(h, w, size=1024):
    """Periodic noise, h cells down and w across, about unit deviation."""
    v, u = np.mgrid[:size, :size] / size
    cells = RNG.standard_normal((h, w))
    out = nd.map_coordinates(cells, [v * h, u * w], order=3, mode="grid-wrap")
    return out / out.std()


def warp(image, du, dv):
    size = len(image)
    v, u = np.mgrid[:size, :size].astype(float)
    return nd.map_coordinates(image, [v + dv, u + du], order=1, mode="grid-wrap")


def level(image):
    """Flatten the histogram to 0..1, so a threshold of t always leaves 1 - t of the area."""
    order = np.argsort(image, axis=None)
    out = np.empty(image.size)
    out[order] = np.linspace(0, 1, image.size)
    return out.reshape(image.shape)


def normal(height, depth):
    dx = (np.roll(height, -1, 1) - np.roll(height, 1, 1)) * depth
    dy = (np.roll(height, -1, 0) - np.roll(height, 1, 0)) * depth
    n = np.dstack([-dx, -dy, np.ones_like(height)])
    return n / np.linalg.norm(n, axis=2, keepdims=True) * 0.5 + 0.5


def save(path, data):
    Image.fromarray((np.clip(data, 0, 1) * 255).round().astype("u1")).save(path)


def streaks(out):
    # Falling water bunches into arrowheads: a soft trailing veil behind each dense head.
    ropes = noise(5, 15) + 0.8 * noise(9, 34) + 0.5 * noise(17, 77)
    threads = noise(14, 120) + 0.7 * noise(40, 240) + 0.5 * noise(150, 300)
    heads = noise(7, 9) + 0.6 * noise(19, 23)
    sway = nd.gaussian_filter(noise(6, 8), 6, mode="wrap") * 9
    body = warp(ropes + 0.55 * threads + 0.5 * heads, sway, heads * 14)
    fine = warp(threads + 0.6 * ropes + 0.4 * noise(90, 200), sway * 0.6, heads * 9)
    a, b = level(body), level(fine)
    save(out / "JadeStreaks.png", np.dstack([a, b, level(heads + 0.4 * ropes)]))
    save(out / "JadeStreaks_N.png", normal(nd.gaussian_filter(a + 0.4 * b, 1.2, mode="wrap"), 5))


def foam(out):
    cells = RNG.uniform(0, 1024, (420, 2))
    v, u = np.mgrid[:1024, :1024].astype(float)
    bend = [nd.gaussian_filter(noise(12, 12), 4, mode="wrap") * 16 for _ in range(2)]
    first = np.full((1024, 1024), 1e9)
    second = first.copy()
    for y, x in cells:
        dy = abs(v + bend[0] - y) % 1024
        dx = abs(u + bend[1] - x) % 1024
        d = np.hypot(np.minimum(dy, 1024 - dy), np.minimum(dx, 1024 - dx))
        second = np.minimum(second, np.maximum(d, first))
        first = np.minimum(first, d)
    lace = (
        -(second - first) / 9 + 0.5 * noise(30, 30) + 0.5 * noise(90, 90) + 0.25 * noise(300, 300)
    )
    lace = level(lace + 0.7 * noise(7, 7))
    save(out / "JadeFoam.png", np.dstack([lace, level(noise(40, 40)), level(noise(160, 160))]))
    swell = noise(16, 16) + 0.5 * noise(37, 37) + 0.3 * noise(90, 90) + 0.8 * lace
    save(out / "JadeFoam_N.png", normal(nd.gaussian_filter(swell, 2, mode="wrap"), 3))


def mist(out):
    size = 512
    v, u = np.mgrid[:size, :size] / (size - 1) * 2 - 1
    puff = sum(noise(k, k, size) * s for k, s in ((4, 1), (9, 0.6), (21, 0.35), (47, 0.2)))
    r = np.hypot(u, v) + puff * 0.09
    body = np.clip(1 - r, 0, 1) ** 1.5 * (0.75 + 0.3 * puff)
    border = np.clip(np.minimum(1 - abs(u), 1 - abs(v)) * 6, 0, 1)
    save(out / "JadeMist.png", np.repeat((body * border)[..., None], 3, axis=2))


if __name__ == "__main__":
    folder = Path(sys.argv[1])
    streaks(folder)
    foam(folder)
    mist(folder)
