"""NS fault springs, plan metres. The caldera seeps underground; no surface inlet."""

import gltf_writer
import numpy as np
from scipy.spatial import cKDTree
from v2_1.terrain import HALF, STEP, sample, smooth

# Broad bench below the broken south rim, Steam 7564 m. East-west vent line
# follows the local fracture, 17 m south of the asphalt centre.
CENTRE = np.array([-2609.0, -3156.0])
LEVEL = 28.32
RADII = np.array([16.0, 6.8])


def patch():
    x, y = np.rint(CENTRE / STEP + HALF).astype(int)
    rows, cols = np.mgrid[y - 10 : y + 11, x - 16 : x + 17]
    xy = (np.stack([cols, rows], axis=-1) - HALF) * STEP
    return (rows, cols), xy - CENTRE


def cut(h, ns):
    """Sink the coarse landscape under the detailed sinter shelf, not the road bench."""
    ij, delta = patch()
    r = np.linalg.norm(delta / RADII, axis=-1)
    weight = smooth((1.65 - r) / 0.55)
    distance = cKDTree(ns[:, :2]).query(delta[weight > 0] + CENTRE)[0]
    if distance.min() < 5 or distance.min() > 9:
        raise ValueError("Resurvey NS baths: bench moved")
    h[ij] -= weight * np.maximum(h[ij] - (LEVEL - 1.25), 0)


def clear_trees(trees):
    """Cull after RNG draws. Allow 15 m for the largest scaled crown at the two approaches."""
    return [
        row
        for row in trees
        if np.hypot(
            max(abs(row[1] / 100 - CENTRE[0]) - 33, 0),
            max(abs(row[2] / 100 - CENTRE[1] + 3.5) - 16.5, 0),
        )
        > 15
    ]


def surfaces(h):
    """A level, scalloped pool inside wet iron bands, dry silica lips and a basalt toe."""
    angle = np.arange(192) * (2 * np.pi / 192)
    radial = np.column_stack([np.cos(angle), np.sin(angle)]) * RADII
    wave = 0.08 * np.sin(3 * angle) + 0.06 * np.cos(5 * angle) + 0.035 * np.sin(11 * angle + 1)
    grit = 0.018 * np.cos(29 * angle) + 0.012 * np.sin(47 * angle)
    water, bank = gltf_writer.Mesh(), gltf_writer.Mesh()

    def ring(part, xy, z, colour):
        points = np.column_stack([xy, np.broadcast_to(z, len(xy))])
        first = len(part.positions)
        for p in points:
            part.vertex(p * 100, uv=(p[:2] - CENTRE) / 4, color=(*colour, 1))
        for j in range(len(points)):
            a, b = first + j, first + (j + 1) % len(points)
            if first == 1:
                part.triangle(0, a, b)
            elif first:
                part.quad(a - len(points), a, b, b - len(points))

    pool = water.part("Spring")
    deep = (0.018, 0.16, 0.18)
    pool.vertex([*(CENTRE * 100), LEVEL * 100], color=(*deep, 1))
    for r, colour in [(0.55, deep), (0.9, (0.055, 0.32, 0.31)), (1.01, (0.25, 0.49, 0.39))]:
        ring(pool, CENTRE + radial * (r * (1 + wave + grit))[:, None], LEVEL, colour)

    shelf = bank.part("Sinter")
    for r, rise, colour in [
        (0.94, -0.18, (0.09, 0.13, 0.10)),
        (1, 0.04, (0.34, 0.19, 0.065)),
        (1.04, 0.055, (0.53, 0.36, 0.15)),
        (1.09, 0.12, (0.74, 0.68, 0.50)),
        (1.15, 0.075, (0.45, 0.39, 0.28)),
        (1.21, 0.115, (0.62, 0.57, 0.45)),
        (1.35, 0.08, (0.19, 0.16, 0.13)),
        (1.53, 0.025, (0.075, 0.069, 0.06)),
        (1.8, 0, (0.05, 0.05, 0.05)),
    ]:
        xy = CENTRE + radial * (r + (wave + grit) * min(1, (1.8 - r) / 0.6))[:, None]
        ground = sample(h, xy)
        z = LEVEL + rise + grit * 0.6 + wave * 0.12
        if r >= 1.35:
            z = np.maximum(z, ground + 0.06) if r < 1.8 else ground - 0.35
        ring(shelf, xy, z, colour)
    # Average incident face normals so the low terrace steps catch grazing light.
    triangles = np.array(shelf.indices).reshape(-1, 3)
    a, b, c = np.array(shelf.positions)[triangles].transpose(1, 0, 2)
    normals = np.zeros_like(shelf.positions)
    np.add.at(normals, triangles, np.cross(b - a, c - a)[:, None, :])
    shelf.normals = normals  # gltf_writer normalizes on export.
    return water, bank


def steam():
    """Soft-edged, overlapping wisps. The material advects noise up through the envelopes."""
    mesh = gltf_writer.Mesh()
    part = mesh.part("Vapour")
    for x, y, height in [(-9, 1, 2.8), (-5, 0, 1.7), (4, 0, 4.2), (8, -0.6, 2.3)]:
        for theta in (0.4, 1.5, 2.6):
            axis = np.array([np.cos(theta), np.sin(theta)])
            for j, t in enumerate(np.linspace(0, 1, 13)):
                centre = CENTRE + np.array([x + t * t * 1.8, y + t * 0.5])
                for i, u in enumerate(np.linspace(-1, 1, 9)):
                    xy = centre + axis * u * (0.55 + 1.65 * t)
                    fade = (1 - u * u) ** 2 * (1 - t) ** 2 * min(1, 12 * t)
                    k = part.vertex(
                        [*(xy * 100), (LEVEL + t * height) * 100],
                        n=(axis[1], -axis[0], 0),
                        color=(fade, fade, fade, 1),
                    )
                    if i and j:
                        part.quad(k - 10, k - 9, k, k - 1)
    return mesh


def write(out, h):
    water, bank = surfaces(h)
    for name, mesh in [("Spring", water), ("Sinter", bank), ("Vapour", steam())]:
        mesh.write(out / f"{name}.gltf")
