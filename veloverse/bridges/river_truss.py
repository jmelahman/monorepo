"""Saltwind Strand: six timber panels over a single unobstructed river opening."""

import sys
from math import cos, pi, sin
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from viaduct import beam, box, build, drum, mid, prism

tiles = ["Cedar", "Ashlar", "Macadam"]
WOOD, STONE, ROAD, IRON, BRASS, LIGHT = range(6)
nodes = [3.2 * i for i in range(-3, 4)]


def lantern(x, s, lod):
    # Short bracket on the inside of the kingpost; keep the carriageway clear.
    y = 2.33 * s
    box(x, 2.56 * s, 1.73, 0.12, 0.6, 0.12, IRON)
    for z, h, a, b, m in [
        (1.8, 0.12, 0.09, 0.19, IRON),
        (1.92, 0.04, 0.2, 0.2, BRASS),
        (1.96, 0.35, 0.15, 0.18, LIGHT),
        (2.31, 0.055, 0.23, 0.23, IRON),
        (2.365, 0.15, 0.24, 0.05, IRON),
        (2.515, 0.068, 0.055, 0.028, BRASS),
    ]:
        drum(x, y, z, h, a, b, m)
    if lod < 2:
        for i in range(8):
            a = i * pi / 4
            drum(x + 0.166 * cos(a), y + 0.166 * sin(a), 1.94, 0.39, 0.014, 0.014, IRON, 5)


def joint(x, s, z, d, lod):
    # Fish-tail plate straps both faces of the post and chord.
    for face in (-1, 1):
        y = 2.91 * s + 0.19 * face
        prism(
            [
                (x + u, z + v * d)
                for u, v in [
                    (-0.39, -0.15),
                    (0.39, -0.15),
                    (0.39, 0.15),
                    (0.14, 0.45),
                    (-0.14, 0.45),
                    (-0.39, 0.15),
                ]
            ],
            y,
            0.055,
            IRON,
        )
        if lod == 2:
            continue
        for dx, dz in [(-0.28, 0), (0.28, 0), (0, 0.32), (0, 0.08)]:
            if lod == 1 and dx == 0:
                continue
            for start, end, w, n in [(0.025, 0.042, 0.094, 10), (0.041, 0.075, 0.063, 6)]:
                if lod and n == 10:
                    continue
                beam(
                    (x + dx, y + face * (0 if lod else start), z + dz * d),
                    (x + dx, y + face * end, z + dz * d),
                    w,
                    IRON if n == 10 else BRASS,
                    n,
                )


def truss(s, lod):
    y = 2.91 * s
    box(0, y, -0.53, 20, 0.38, 0.55, WOOD)
    box(0, y, 3.76, 20, 0.38, 0.4, WOOD)
    box(0, y, 4.16, 20, 0.42, 0.054, IRON)
    for i, x in enumerate(nodes):
        box(x, y, -0.27, 0.35, 0.36, 4.28, WOOD)
        joint(x, s, -0.23, 1, lod)
        joint(x, s, 3.95, -1, lod)
        if i % 2 == 0:
            lantern(x, s, lod)
        if i < 6:
            a, b = (-0.19, 3.91) if i >= 3 else (3.91, -0.19)
            beam((x, y, a), (nodes[i + 1], y, b), 0.295, WOOD)
        # Portal knee braces and post shoes.
        beam((x, y, 2.78), (x, 1.88 * s, 3.88), 0.19, WOOD)
        if lod < 2:
            for z in (0.29, 2.67):
                box(x, y, z, 0.39, 0.4, 0.095, IRON)
    for z, w, h, m in [
        (0, 0.17, 0.19, WOOD),
        (0.49, 0.066, 0.068, IRON),
        (0.87, 0.066, 0.068, IRON),
        (1.19, 0.17, 0.125, WOOD),
    ]:
        box(0, 2.59 * s, z, 20, w, h, m)
    for i in range(-6, 7):
        x = i * 1.6
        box(x, 2.61 * s, -0.12, 0.14, 0.18, 1.32, WOOD)
        box(x, 2.67 * s, 1.12, 0.15, 0.35, 0.08, IRON)
        if not lod:
            for dx in (-0.6, -0.3, 0.3, 0.6):
                if abs(x + dx) < 9.6:
                    box(x + dx, 2.59 * s, 0.18, 0.032, 0.032, 1.02, IRON)


def generate(lod):
    assert mid == 10
    box(0, 0, -0.12, 20, 3.5, 0.12, ROAD)
    box(0, 0, -0.26, 20, 5.8, 0.14, WOOD)
    for s in (-1, 1):
        box(9.35 * s, 0, -10, 1.3, 6.65, 8.87, STONE)
        box(9.2 * s, 0, -1.13, 1.6, 6.96, 0.32, STONE)
        box(9.55 * s, 0, -0.81, 0.72, 6.38, 0.28, IRON)
        for y in (0.75, 2.17):
            box(0, y * s, -0.55, 20, 0.21, 0.29, WOOD)
        count = (100, 40, 1)[lod]
        for i in range(count):
            x = 20 * ((i + 0.5) / count - 0.5)
            box(x, s * 2.125, -0.12, 20 / count - 0.005, 0.75, 0.12, WOOD)
            if not lod:
                for y in (1.82, 2.43):
                    drum(x, y * s, 0, 0.003, 0.013, 0.013, IRON)
        truss(s, lod)
    for i, x in enumerate(nodes):
        box(x, 0, -0.97, 0.41, 6.39, 0.43, WOOD)
        box(x, 0, 3.79, 0.27, 6.24, 0.3, WOOD)
        if i < 6 and lod < 2:
            for s in (-1, 1):
                beam((x, s * 2.9, 4.06), (nodes[i + 1], -s * 2.9, 4.06), 0.092, IRON)


build("RiverTruss", [*tiles, "Iron", "Brass", "Lantern"], tiles, generate, clearance=3)
