"""Harbour headland in metres. The shore is west; X points out to sea."""

import json
import sys
from collections import Counter
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from scipy.spatial import Voronoi  # ty: ignore[unresolved-import]

SEA = 6.0
ORIGIN = np.array([704.0, 5365.0, -SEA])


def cells(rng):
    # Partial Lloyd relaxation: favour six-sided cooling fronts but keep
    # dislocations and the change to finer columns at the flow margin.
    seeds = rng.uniform([-62, -45], [62, 45], (1580, 2))
    for _ in range(5):
        diagram = Voronoi(seeds)
        for i, region in enumerate(diagram.point_region):
            ids = diagram.regions[region]
            if -1 not in ids and max(abs(seeds[i]) / [54, 37]) < 1:
                seeds[i] = 0.2 * seeds[i] + 0.8 * diagram.vertices[ids].mean(0)
    x, y = seeds.T
    seeds[:, 0] += 2.6 * np.sin((x + 7) / 10)
    seeds[:, 1] += 1.7 * np.cos(x / 9) + 1.6 * np.sin(y / 7)
    diagram = Voronoi(seeds)
    for i, (x, y) in enumerate(seeds):
        bank = y - 3 * np.sin(x * 0.14) - 0.09 * x
        edge = (x / 46) ** 2 + (bank / (21 + 3 * np.sin(0.24 * x))) ** 2
        if edge > 1 + 0.08 * np.cos(0.48 * y):
            continue
        ids = diagram.regions[diagram.point_region[i]]
        poly = diagram.vertices[ids]
        if np.linalg.det(poly[1:3] - poly[0]) < 0:
            ids = ids[::-1]
        # A scalloped high wall, a cleft, a smaller sea stack, then
        # wave-cut benches and two low fingers of pavement to the east.
        r = np.hypot((x + 16) / 20, (bank - 2) / 15)
        high = np.clip(3.8 * (1 - r) + 0.20 * np.sin(y * 0.53 + x * 0.25), 0, 1)
        cleft = np.exp(-(((x + 8 - 0.4 * y) / 3.3) ** 2)) * np.clip((4 - y) / 8, 0, 1)
        stack = np.clip(3.3 * (1 - np.hypot((x - 9) / 8, (y - 7) / 8)), 0, 1)
        bench = (
            3.9 - 0.099 * x + 1.6 * np.sin(0.25 * y + 0.09 * x) + 1.2 * np.cos(0.38 * x - 0.18 * y)
        )
        z = (
            bench
            + high * (26 - 0.21 * x + 3 * np.sin(0.3 * x + 0.18 * y) - 16 * cleft)
            + stack * 18
        )
        z += rng.normal() * (0.65 + high * 1.65 + stack)
        yield ids, diagram.vertices, max(-1.25, z) + SEA


def generate(out):
    rng = np.random.default_rng(1368)
    tiles = list(cells(rng))
    counts = Counter(len(ids) for ids, _, _ in tiles)
    print("column sides", counts)
    borders = Counter()
    levels = {}
    for ids, _, top in tiles:
        for a, b in zip(ids, ids[1:] + ids[:1], strict=True):
            borders[tuple(sorted((a, b)))] += 1
            levels[a] = min(levels.get(a, top), top) - rng.uniform(0.26, 0.46)
    boundary = {v for pair, n in borders.items() if n == 1 for v in pair}
    points = []
    faces = []
    owners = []

    def point(xy, z):
        # A single perspective fan keeps straight column axes and shared
        # contacts. Vary lean continuously across the cooling front.
        x, y = xy
        spread = 0.0029 * z
        points.append((x + (x + 13) * spread, y + (y - 4) * spread, z))
        return len(points) - 1

    def join(lo, hi):
        for i in range(len(lo)):
            faces.extend([(lo[i - 1], lo[i], hi[i]), (lo[i - 1], hi[i], hi[i - 1])])

    xy = tiles[0][1]
    for v in boundary:
        levels[v] = rng.uniform(2.0, 3.35)
    # Carry seams down the exposed scarp, but not through the whole
    # plateau: limit the change of joint depth to 2 m per shared edge.
    for _ in range(24):
        for a, b in borders:
            levels[a] = min(levels[a], levels[b] + 2)
            levels[b] = min(levels[b], levels[a] + 2)
    rim = {i: point(xy[i], z) for i, z in levels.items()}
    floor = {i: point(xy[i], 0) for i in levels}
    for column, (ids, _, top) in enumerate(tiles):
        poly = xy[ids]
        centre = poly.mean(0)
        n = len(ids)
        foot = [floor[i] for i in ids]
        for i in range(2, n):
            faces.append((foot[0], foot[i], foot[i - 1]))
        prev = [rim[i] for i in ids]
        for k in range(n):
            if borders[tuple(sorted((ids[k - 1], ids[k])))] == 1:
                faces.extend([(foot[k - 1], foot[k], prev[k]), (foot[k - 1], prev[k], prev[k - 1])])
        base = np.array([levels[i] for i in ids])
        delta = poly - centre
        cap = top + delta @ rng.uniform(-0.18, 0.18, 2)
        chip = rng.integers(n)
        cap[chip] -= rng.uniform(0.13, 0.65)
        cap = np.maximum(cap, base + 0.26)

        def ring(scale, height, prev, centre=centre, delta=delta, n=n):
            row = [
                point(centre + d * s, h)
                for d, s, h in zip(delta, np.broadcast_to(scale, n), height, strict=True)
            ]
            join(prev, row)
            return row

        # Recesses widen and narrow between adjacent shafts. The lowest
        # contact is shared; there are no internal backs or hidden caps.
        span = max(cap - base)
        for f in np.linspace(0, 1, max(3, int(span / 2.9) + 2)):
            size = 0.966 - 0.044 * f + rng.uniform(-0.0009, 0.0009, n)
            if f == 0:
                size = 0.982
            prev = ring(size, base + (0.035 + 0.91 * f) * (cap - base), prev)
        prev = ring(
            0.905 + rng.uniform(-0.009, 0.009, n),
            cap - np.minimum(0.13, 0.035 * (cap - base)),
            prev,
        )
        bevel = rng.uniform(0.76, 0.87, n)
        bevel[chip] *= 0.71
        prev = ring(bevel, cap, prev)
        inner = top + rng.uniform(-0.17, 0.06)
        split = rng.choice([-1, 1]) * (delta[:, 0] > 0.1) * rng.uniform(0.03, 0.30)
        prev = ring(0.45, inner + 0.32 * (cap - top) + split, prev)
        mid = point(centre, inner - rng.uniform(0.04, 0.26))
        for k in range(n):
            faces.append((prev[k - 1], prev[k], mid))
        owners.extend([column] * (len(faces) - len(owners)))
    print(len(points), len(faces), np.ptp(points, axis=0))
    np.savez(out / "source.npz", points=points, faces=faces, columns=owners)
    (out / "columns.json").write_text(json.dumps(counts))


if __name__ == "__main__":
    generate(Path(sys.argv[1]))
