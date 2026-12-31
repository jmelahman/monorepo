"""Saltwind Strand: one segmental masonry barrel, pivot at mid-deck."""

import sys
from itertools import pairwise
from math import asin, cos, sin
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from viaduct import beam, box, build, drum, mid, prism, solid

tiles = ["Ashlar", "Freestone", "Macadam", "Tide"]
STONE, CUT, ROAD, WET, IRON, BRASS, GLASS = range(7)


def barrel(lod):
    # 16 m chord, 3 m rise. Recess the continuous backing behind the joints.
    radius = (8**2 + 3**2) / 6
    angle = asin(8 / radius)
    count = (45, 31, 15)[lod]

    def point(a, offset):
        return (radius + offset) * sin(a), (radius + offset) * cos(a) - radius - 1

    angles = [angle * (2 * i / count - 1) for i in range(count + 1)]
    curve = [point(a, 0.035) for a in angles]
    prism([*curve, (8.03, -0.21), (-8.03, -0.21)], 0, 5.94, STONE)
    for i, (a, b) in enumerate(pairwise(angles)):
        key = i == count // 2
        gap = 0.0005 if lod < 2 else 0
        # Stagger transverse joints under the arch; project the crown stone.
        flare = (2 * i / (count - 1) - 1) ** 2
        edge = 3.21 if key else 3.075 + 0.26 * flare
        joints = [-edge, edge]
        if not lod:
            joints[1:1] = [j + 0.46 * (i % 2) for j in range(-2, 3)]
        for left, right in pairwise(joints):
            outer = 0.705 if key else 0.57 + 0.36 * flare
            inner = -0.075 if key else 0
            prism(
                [
                    point(a + gap, inner),
                    point(b - gap, inner),
                    point(b - gap, outer),
                    point(a + gap, outer),
                ],
                (left + right) / 2,
                right - left - (0.012 if not lod else 0),
                CUT,
            )


def coping(start, end, width, count):
    # Sweep a chamfered cap along the raking wing.
    def section(t):
        x, y, z = [a + t * (b - a) for a, b in zip(start, end, strict=True)]
        r = width / 2
        return [
            (x, y + dy, z + dz)
            for dy, dz in (
                (-r, 0),
                (r, 0),
                (r, 0.115),
                (r - 0.035, 0.15),
                (0.035 - r, 0.15),
                (-r, 0.115),
            )
        ]

    for i in range(count):
        joint = 0.004 if count > 1 else 0
        solid(section((i + joint) / count), section((i + 1 - joint) / count), CUT)


def bank(end, lod):
    x = 9 * end
    box(x, 0, -10, 2, 6.12, 5.65, WET)
    box(x, 0, -4.35, 2, 5.98, 4.14, STONE)
    box(8.92 * end, 0, -4.22, 2.16, 6.82, 0.24, CUT)
    # Skewback cut to the radial bed of the first voussoir on each face.
    for face in (-1, 1):
        prism(
            [
                (end * x, z)
                for x, z in (
                    (7.99, -4.01),
                    (8.96, -4.01),
                    (8.96, -3.29),
                    (8.61, -3.29),
                    (7.99, -3.995),
                )
            ],
            face * 3.125,
            0.48,
            CUT,
        )
    for side in (-1, 1):
        # Return into the bank, falling away from the deck.
        def section(t, bottom, top, side=side):
            x = end * (10 + 3 * t)
            y = side * (2.88 + 1.85 * t)
            return [
                (x, y + d, z)
                for d, z in (
                    (-0.32, bottom),
                    (0.32, bottom),
                    (0.32, top),
                    (-0.32, top),
                )
            ]

        solid(section(0, -10, -4.35), section(1, -10, -4.35), WET)
        solid(section(0, -4.35, -0.075), section(1, -4.35, -0.82), STONE)
        coping(
            (end * 10, side * 2.88, -0.085),
            (end * 13, side * 4.73, -0.83),
            0.74,
            5 if not lod else 1,
        )


def rail(side, lod):
    y = 2.68 * side
    box(0, y, 1.005, 19.9, 0.065, 0.035, IRON)
    for z in (0.24, 0.43, 0.62, 0.81):
        if lod:
            box(0, y, z - 0.004, 19.8, 0.008, 0.008, BRASS)
        else:
            beam((-9.9, y, z), (9.9, y, z), 0.008, BRASS, 8)
    for i in range(-4, 5):
        x = i * 2.475
        box(x, y, 0.06, 0.055, 0.052, 0.95, IRON)
        if lod < 2:
            box(x, y, 0.065, 0.14, 0.115, 0.024, IRON)
            if not lod:
                for dx in (-0.05, 0.05):
                    for dy in (-0.036, 0.036):
                        drum(x + dx, y + dy, 0.089, 0.01, 0.009, 0.009, IRON, 6)
            box(x, y, 0.96, 0.08, 0.058, 0.03, BRASS)
        if i % 2 == 0:
            # Shielded inboard marker; glass set back behind the hood.
            box(x, y - side * 0.036, 0.47, 0.102, 0.045, 0.075, IRON)
            box(x, y - side * 0.059, 0.486, 0.076, 0.006, 0.025, GLASS)
            if not lod:
                box(x, y - side * 0.063, 0.515, 0.102, 0.04, 0.012, IRON)


def generate(lod):
    assert mid == 10
    barrel(lod)
    box(0, 0, -0.24, 20, 6.1, 0.14, CUT)
    box(0, 0, -0.1, 20, 3.5, 0.1, ROAD)
    for side in (-1, 1):
        bank(side, lod)
        box(0, side * 2.125, -0.1, 20, 0.75, 0.09, STONE)
        count = (25, 12, 1)[lod]
        for i in range(count):
            box(
                -10 + (i + 0.5) * 20 / count,
                side * 2.125,
                -0.01,
                20 / count - (0.008 if count > 1 else 0),
                0.75,
                0.01,
                CUT,
            )
        box(0, side * 2.73, -0.1, 20, 0.46, 0.165, STONE)
        rail(side, lod)


build("StoneRiver", [*tiles, "Iron", "Brass", "Lantern"], tiles, generate, clearance=3)
