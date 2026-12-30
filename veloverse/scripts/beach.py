"""The low strand between West Lakefront and the first Big Sur climb.

Keep the full road and its collision. Only the finish changes; the banks are
non-colliding ribbons bedded into the existing skirts, outside the paved width.
"""

import math
import random

import gltf_writer

# Metres in the hub frame; see RideBeach.h. No chainage or mesh ordinal dependency.
START, END, FADE = 4480, 4720, 24


def strand(network):
    road = next(r for r in network["roads"] if (r["a"], r["b"]) == ("URB_W", "BIGSUR"))
    xyz = [p for p in road["xyz"] if 820 < p[0] < 1000 and START <= p[1] <= END]
    if not xyz or xyz[0][1] > START + 1 or xyz[-1][1] < END - 1:
        raise ValueError("West Lakefront no longer crosses the beach")
    return xyz


def banks(xyz, half):
    """Drifts in lee-side pockets, with clumped marram rooted on the same grid."""
    rng = random.Random(1439)
    mesh = gltf_writer.Mesh()
    part = mesh.part("Sand")
    tufts = []
    for side in (-1, 1):
        previous = None
        for i, (x, y, z) in enumerate(xyz):
            a, b = xyz[max(0, i - 1)], xyz[min(len(xyz) - 1, i + 1)]
            angle = math.atan2(b[1] - a[1], b[0] - a[0])
            nx, ny = -math.sin(angle) * side, math.cos(angle) * side
            run = min(y - START, END - y)
            swell = 0.5 + 0.29 * math.sin(i / 7 + side) + 0.2 * math.sin(i / 3.1 - side)
            width = 3.6 + 2.5 * swell + 0.5 * math.sin(i / 13)
            height = 0.13 + 0.62 * swell
            row = []
            for j in range(21):
                t = j / 20
                off = half + width * t
                # A low, scalloped apron, asymmetric crest and buried outer toe.
                wave = math.sin(math.pi * t) ** 2
                h = -0.055 + height * wave - 1.65 * t**6 - max(0, 1 - run / FADE)
                slope = (height * math.pi * math.sin(2 * math.pi * t) - 9.9 * t**5) / width
                norm = math.hypot(1, slope)
                p = ((x + nx * off) * 100, (y + ny * off) * 100, (z + h) * 100)
                normal = (-nx * slope / norm, -ny * slope / norm, 1 / norm)
                row.append(part.vertex(p, normal, (off, i)))
                if run > FADE and 0.2 <= t <= 0.65 and rng.random() < 0.56 * swell:
                    tufts.append(
                        (
                            (p[0], p[1], p[2] - 5),
                            rng.randrange(8),
                            rng.randrange(360),
                            rng.uniform(0.62, 1.26),
                        )
                    )
            if previous:
                left, right = (previous, row) if side == 1 else (row, previous)
                for k in range(20):
                    part.quad(left[k], right[k], right[k + 1], left[k + 1])
            previous = row
    return mesh, tufts
