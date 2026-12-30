"""West Sound: metre-scale suspended cycleway. Local zero is tour sample 27144."""

import sys
from math import cos, pi, sin
from pathlib import Path

from mathutils import Vector  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parent))
from viaduct import box, build, drum, grade, mid, solid

tiles = ["Vermilion", "Marine", "Ivory", "Concrete", "Macadam"]
RED, BLUE, WHITE, STONE, ROAD, GOLD, LIGHT, BEACON = range(8)


def beam(a, b, width, m, n=4):
    axis = (Vector(b) - Vector(a)).normalized()
    u = axis.orthogonal().normalized()
    if n == 4:
        # Keep a flat face parallel to the truss plane.
        u = axis.cross(Vector((0, 0, 1))).normalized()
    v = axis.cross(u)
    offsets = (
        [width / 2 * (i * u + j * v) for i, j in ((1, 1), (-1, 1), (-1, -1), (1, -1))]
        if n == 4
        else [width / 2 * (cos(i * 2 * pi / n) * u + sin(i * 2 * pi / n) * v) for i in range(n)]
    )
    solid(*[[tuple(Vector(p) + d) for d in offsets] for p in (a, b)], m)


def tower(x, lod):
    # Concrete caisson and transom below the stiffening truss.
    for z, w, d, h, m in [
        (-26, 15, 23, 8, STONE),
        (-18, 13, 21, 2, STONE),
        (-16, 9, 17, 10, RED),
        (-7, 10, 18, 1.8, BLUE),
    ]:
        box(x, 0, z, w, d, h, m)
    for s in (-1, 1):
        y = 6 * s
        for z, w, d, h in [(-6, 8, 4.6, 21), (15, 7, 4, 38), (53, 6, 3.7, 31), (84, 4, 3, 3)]:
            box(x, y, z, w, d, h, RED)
            if lod < 2:
                for t in (-1, 1):
                    for dy in (-0.35, 0.35):
                        box(x + t * w / 2, y + d * dy, z, 0.32, 0.36, h, RED)
                    box(x + t * (w / 2 + 0.02), y, z, 0.16, 0.16, h, LIGHT)
        for z, w, d in [
            (0, 8.6, 5),
            (14, 8.5, 4.9),
            (52, 7.5, 4.5),
            (83, 6.6, 4.4),
            (86.8, 4.4, 3.4),
        ]:
            box(x, y, z, w, d, 0.58, BLUE)
            box(x, y, z + 0.58, w - 0.12, d - 0.12, 0.2, GOLD)
        if not lod:
            # Portal splice plates and hexagonal bolt heads seen at rider height.
            for dx in (-3, 0, 3):
                box(x + dx, s * 3.68, -5.2, 0.42, 0.12, 12.2, RED)
                for z in range(-4, 7):
                    for offset in (-0.12, 0.12):
                        beam(
                            (x + dx + offset, s * 3.63, z),
                            (x + dx + offset, s * 3.55, z),
                            0.095,
                            BLUE,
                            6,
                        )
        drum(x, y, 87.58, 0.6, 0.6, 0.4, BLUE)
        drum(x, y, 88.18, 0.85, 0.34, 0.34, BEACON)
        # Saddle over the inner edge of each shaft.
        box(x, 4.45 * s, 80, 5, 1.4, 2.4, RED)
    # Deep portal with a stepped, contrasting archivolt on each elevation.
    n = [32, 16, 8][lod]

    def curve(r):
        return [(r * cos(i * pi / n), 7 + r * sin(i * pi / n)) for i in range(n + 1)]

    def across(points, offset, d, m):
        solid(*[[(x + t, y, z) for y, z in points] for t in (offset - d / 2, offset + d / 2)], m)

    across([*reversed(curve(4)), (4, 15), (-4, 15)], 0, 7.95, RED)
    for s in (-1, 1):
        across(curve(4) + list(reversed(curve(4.38))), 4 * s, 0.24, WHITE)
        box(x + 4 * s, 0, 11, 0.4, 0.72, 1.3, GOLD)
    for z in (14, 30, 46, 62, 78):
        box(x, 0, z, 5, 10, 1.5, RED)
        for s in (-1, 1):
            box(x + s * 2.5, 0, z + 0.6, 0.18, 10, 0.26, WHITE)
            if z < 78:
                for t in (-1, 1):
                    beam(
                        (x + 1.9 * s, 4.6 * t, z + 1), (x + 1.9 * s, -4.6 * t, z + 16.5), 0.81, RED
                    )


def cable(x):
    t = abs(x)
    if t <= 330:
        return 5 + 77 * (t / 330) ** 2
    u = (t - 330) / 300
    return 82 * (1 - u) - 4 * u - 40 * u * (1 - u)


def suspension(s, lod):
    y = 4.4 * s
    step = [3, 6, 15][lod]
    # Common vertical sections keep the cable joints flush on the bends.
    n = [12, 8, 6][lod]

    def ring(x):
        return [
            (x, y + 0.37 * cos(i * 2 * pi / n), cable(x) + 0.37 * sin(i * 2 * pi / n))
            for i in range(n)
        ]

    for x in range(-630, 630, step):
        solid(ring(x), ring(x + step), WHITE)
    for x in range(-620, 621, 10):
        if abs(x) == 330:
            continue
        z = cable(x)
        base = grade(x) - 0.7
        drum(x, y, base, z - base, 0.083, 0.083, BLUE, [8, 6, 4][lod])
        box(x, s * 3.8, base - 0.12, 0.5, 1.8, 0.45, RED)
        if lod < 2:
            box(x, y, z - 0.54, 0.48, 0.89, 1.0, RED)
            drum(x, y, base, 1.15, 0.2, 0.15, RED)
            drum(x, y, base + 1.15, 0.15, 0.19, 0.19, GOLD)
        if x % 30 == 0:
            # Cantilevered shielded downlights, set inboard of each hanger.
            h = grade(x) + 3.55
            box(x, 3.45 * s, h, 0.16, 2.05, 0.16, BLUE)
            box(x, 2.54 * s, h - 0.13, 0.78, 0.48, 0.17, BLUE)
            box(x, 2.54 * s, h - 0.18, 0.64, 0.36, 0.06, LIGHT)
    for t in (-1, 1):
        x = 630 * t
        box(x, 5.9 * s, -26, 19, 5.4, 20, STONE)
        box(x, 5.9 * s, -6, 17, 5, 3, RED)
        box(x, 5.9 * s, -3, 17.5, 5.3, 0.42, BLUE)
        if s == 1:
            box(641 * t, 0, -26, 20, 6, grade(641 * t) + 25.45, STONE)


def deck(lod):
    # Every joint shares an identical four-corner section, including at LOD changes.
    for x in range(-651, 651):
        box(x + 0.5, 0, -0.44, 1, 3.5, 0.44, ROAD, True)
    for s in (-1, 1):
        for x in range(-651, 651, 3):
            for y, z, d, h, m in [
                (2.58, -0.5, 1.66, 0.5, STONE),
                (2.52, 0, 0.32, 0.19, BLUE),
                (2.52, 1.29, 0.16, 0.12, RED),
                (2.52, 0.39, 0.08, 0.07, BLUE),
                (3.18, -0.92, 0.55, 0.55, BLUE),
                (3.18, -4.1, 0.49, 0.38, BLUE),
            ]:
                box(x + 1.5, y * s, z, 3, d, h, m, True)
            box(max(x, -650.94), 2.52 * s, 0.18, 0.12, 0.13, 1.14, BLUE, True)
            if lod < 2:
                box(max(x, -650.93), 2.52 * s, 1.18, 0.14, 0.15, 0.08, GOLD, True)
                for i in range(1, 7 if not lod else 4):
                    box(
                        x + 1.5,
                        2.52 * s,
                        0.42 + i * (0.126 if not lod else 0.23),
                        3,
                        0.033,
                        0.033,
                        WHITE,
                        True,
                    )
        box(650.94, 2.52 * s, 0.18, 0.12, 0.13, 1.14, BLUE, True)
        for x in range(-651, 651, 6):
            a, b = (-3.92, -0.7) if (x + 651) % 12 else (-0.7, -3.92)
            beam((x, s * 3.18, grade(x) + a), (x + 6, s * 3.18, grade(x + 6) + b), 0.29, BLUE)
            if lod < 2:
                box(x, s * 3.18, grade(x) - 3.94, 0.24, 0.26, 3.2, BLUE)
                box(x, s * 3.18, grade(x) + a - 0.28, 0.68, 0.6, 0.56, RED)
            if s == 1:
                box(x, 0, grade(x) - 1, 0.4, 6.4, 0.58, BLUE)
                box(x, 0, grade(x) - 4.07, 0.36, 6.4, 0.3, BLUE)
            if lod < 2:
                beam(
                    (x, s * 3.18, grade(x) - 3.92),
                    (x + 6, -s * 3.18, grade(x + 6) - 3.92),
                    0.18,
                    BLUE,
                )
    for x in range(-651, 651, 3):
        box(x + 1.5, 0, -0.61, 3, 6.5, 0.18, BLUE, True)


def generate(lod):
    assert mid == 651
    for s in (-1, 1):
        tower(330 * s, lod)
        suspension(s, lod)
    deck(lod)


build("WestSound", [*tiles, "Brass", "Lantern", "Beacon"], tiles, generate)
