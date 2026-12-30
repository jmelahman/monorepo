"""Displace joint planes in bed coordinates; bake weather and heath in world space."""

import hashlib
import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from grain import DIV, SIZE, dot, mineral_patch, pixels, unit
from grain import saturate as sat
from PIL import Image  # ty: ignore[unresolved-import]
from scipy import ndimage as ndi  # ty: ignore[unresolved-import]
from tors import bedding

VOLUME = np.random.default_rng(411).standard_normal((96, 96, 96), dtype="f")


def noise(x, y, z, freq):
    return ndi.map_coordinates(VOLUME, [x * freq, y * freq, z * freq], mode="grid-wrap", order=1)


def granite(points, normals, stone):
    x, y, z = points.T
    up = normals[:, 2]
    bed = z + bedding(x, y)
    broad = noise(x, y, z, 0.26)
    flake = noise(x, y, z, 2.7)
    fine = noise(x, y, z, 12)
    shear = x - 0.21 * y + 0.1 * z + 0.11 * broad + 0.028 * flake
    layer = bed + 0.25 * np.sin(x * 0.32) + 0.09 * broad + 0.019 * flake
    # Cross joints die out against mineral veins; a finer set of parallel
    # partings is exposed by exfoliation at the upper edge of each ledge.
    seam = sat(1 - abs(np.sin(2.06 * layer + 0.36 * np.sin(0.84 * layer))) * 8) * sat(0.5 + broad)
    split = sat(1 - abs(np.sin(shear * 1.18 + 0.37 * np.sin(layer * 0.65))) * 10) * sat(
        0.33 - flake * 0.35 + 0.4 * broad
    )
    crack = np.maximum(split, seam)
    stain = noise(x, y, z * 0.13, 1.2)
    wet = sat(0.23 - 0.39 * stain + 0.18 * broad - 0.27 * up)
    moss = sat(0.33 + 0.62 * broad + 0.34 * flake + 0.19 * fine) * sat(
        0.27 + 0.54 * up + 0.29 * wet
    )
    heath = sat((up - 0.73) * 5 + 0.39 * flake + 0.17 * fine) * sat(
        0.75 + 0.73 * broad - 0.24 * stain + 0.1 * fine
    )
    lichen = sat((noise(x, y, z, 4.8) + 0.54 * fine - 0.55) * 3) * sat(0.27 + 0.47 * broad)
    veins = sat(1 - abs(np.sin(layer * 1.47 + 0.65 * np.sin(0.37 * shear) + 0.2 * flake)) * 11)
    weight = normals**4
    weight /= np.maximum(weight.sum(1, keepdims=True), 1e-8)
    grit = np.zeros_like(x)
    for i, (a, b) in enumerate(((y, z), (x, z), (x, y))):
        grit += weight[:, i] * ndi.map_coordinates(
            stone, [(a + 0.21 * b) * 79 + 274 * i, (b - 0.15 * a) * 82], order=1, mode="mirror"
        )
    tone = grit * 17 + fine * 10 + flake * 8 + broad * 9 + veins * 26
    colour = np.array([124, 116, 104]) + tone[:, None]
    colour += stain[:, None] * [6, 2, -2]
    colour *= 1 - (0.24 * wet + 0.45 * crack)[:, None]
    for cover, dye in [(moss, [81, 82, 51]), (lichen, [166, 158, 112]), (heath, [101, 89, 46])]:
        colour += cover[:, None] * (dye + (fine * 13 + grit * 9 + flake * 12)[:, None] - colour)
    relief = (
        0.028 * flake
        + 0.012 * fine
        + 0.013 * grit
        - 0.079 * crack
        + 0.015 * veins
        + 0.029 * moss
        + 0.059 * heath
    )
    return relief, colour, 0.85 - 0.30 * wet + 0.09 * heath, crack + 0.13 * wet


def bake(out, scan):
    if scan:
        # The existing outcrop shares the ground's granite scan. Use only its
        # mineral contrast, not black UV gutters or shadows under pebbles.
        image = np.array(Image.open(scan / "D.png").convert("L"), dtype="f")
        image[image < 55] = np.median(image[image > 55])
    else:
        image = mineral_patch()[:, :, 0].astype("f")
    grain = image - ndi.gaussian_filter(image, 13)
    grain = np.clip(grain / max(1, grain.std()), -2.7, 2.7)
    target = dict(np.load(out / "target.npz"))
    files, coverage = atlas(out, grain, target)
    stats = json.loads((out / "geometry.json").read_text())
    stats["source_triangles"] = len(target["points"]) * DIV**2
    stats["atlas_texels"] = coverage
    stats["texture_bytes"] = sum((out / f).stat().st_size for f in files)
    files.extend(stem + ".fbx" for stem in stats if stem.startswith("MoorTors"))
    stats["sha256"] = {f: hashlib.sha256((out / f).read_bytes()).hexdigest() for f in files}
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")


def atlas(out, stone, target):
    faces, weights = pixels(target["uv"])
    valid = faces >= 0
    rows, cols = np.nonzero(valid)
    if len(rows) < 7_000_000:
        raise ValueError(f"Granite: only {len(rows)} occupied texels; check UV packing")
    # Process adjacent face ranges together. No ray cage: a projected point
    # and its exact microtriangle share barycentric coordinates by construction.
    order = np.argsort(faces[valid], kind="stable")
    rows, cols = rows[order], cols[order]
    ids = faces[rows, cols]
    result = np.zeros((SIZE, SIZE, 9), np.uint8)
    i, j = np.triu_indices(DIV + 1)
    grid = np.column_stack((DIV - j, j - i, i)).astype("f") / DIV
    lookup = np.zeros((DIV + 1, DIV + 1), int)
    lookup[j - i, i] = np.arange(len(i))
    print("Covered pixels", len(rows), "source triangles", len(target["points"]) * DIV**2)
    for start in range(0, len(target["points"]), 512):
        stop = start + 512
        span = slice(*np.searchsorted(ids, [start, stop]))
        r, c = rows[span], cols[span]
        idx = ids[span] - start
        w = weights[r, c]

        def interp(key, start=start, stop=stop, idx=idx, w=w):
            return (target[key][start:stop][idx] * w[:, :, None]).sum(axis=1)

        points = (grid @ target["points"][start:stop]).reshape(-1, 3)
        base = unit(grid @ target["normals"][start:stop]).reshape(-1, 3)
        height, _, _, joint = granite(points, base, stone)
        dense = points + base * height[:, None]
        # Split each lattice parallelogram along the diagonal. Sample the
        # actual displaced triangle, not a derivative of the colour image.
        uv = np.minimum(w[:, 1:] * DIV, DIV - 1e-5)
        cell = uv.astype(int)
        f = uv - cell
        reverse = (f.sum(axis=1) > 1) & (cell.sum(axis=1) < DIV - 1)
        cell[reverse] += 1
        f[reverse] = 1 - f[reverse]
        du = np.where(reverse, -1, 1)
        u, v = cell.T
        corners = np.stack([lookup[u, v], lookup[u + du, v], lookup[u, v + du]], axis=1) + idx[
            :, None
        ] * len(grid)
        blend = np.column_stack((1 - f.sum(axis=1), f))
        n = unit(interp("normals"))
        tangent = unit(interp("tangent"))
        bitangent = np.cross(n, tangent) * interp("sign")
        # A single microface can cover many texels on long triangles.
        # Average incident displaced face normals before interpolation,
        # limiting slopes where displacement folds a thin triangle.
        lattice = dense.reshape(-1, len(grid), 3)
        smooth = np.zeros_like(lattice)
        for step in (1, -1):
            keep = (i + step >= 0) & (j - i + step >= 0) & (j + step <= DIV)
            a = lookup[j[keep] - i[keep], i[keep]]
            b = lookup[j[keep] - i[keep] + step, i[keep]]
            d = lookup[j[keep] - i[keep], i[keep] + step]
            cross = unit(np.cross(lattice[:, b] - lattice[:, a], lattice[:, d] - lattice[:, a]))
            for k in (a, b, d):
                smooth[:, k] += cross
        high = unit((unit(smooth.reshape(-1, 3))[corners] * blend[:, :, None]).sum(axis=1))
        # Bound extreme slopes continuously rather than clipping dark pixels.
        high = unit(high + n * np.maximum(0.68 - dot(high, n), 0.20)[:, None])
        normal = np.stack([dot(high, tangent), dot(high, bitangent), dot(high, n)], axis=1)
        # Multi-ring cavity from the relief of surrounding high mesh vertices.
        heights = height.reshape(-1, len(grid))
        cavity = np.zeros_like(heights)
        for radius in (1, 3):
            for dx, dy in (
                (radius, 0),
                (-radius, 0),
                (0, radius),
                (0, -radius),
                (-radius, radius),
                (radius, -radius),
            ):
                x, y = j - i + dx, i + dy
                keep = (x >= 0) & (y >= 0) & (x + y <= DIV)
                cavity[:, keep] += (
                    np.maximum(0, heights[:, lookup[x[keep], y[keep]]] - heights[:, keep]) / radius
                )
        shadow = sat(cavity.ravel() * 0.99 + joint * 0.33)

        def sample(data, blend=blend, corners=corners):
            return (blend * data[corners]).sum(axis=1)

        ao = 1 - 0.72 * sample(shadow)
        # Evaluate colour and fine grit at the actual texel, not at
        # the fixed 16 samples per edge of the displacement lattice.
        _, rgb, rough, _ = granite(interp("points"), n, stone)
        colour = rgb * np.sqrt(ao[:, None])
        gloss = rough + 0.16 * (1 - ao)
        result[r, c] = np.column_stack(
            (colour, (normal + 1) * 127.5, ao * 255, gloss * 255, np.zeros(len(r)))
        ).clip(0, 255)
    print("Padding atlas")
    indices = ndi.distance_transform_edt(~valid, return_distances=False, return_indices=True)
    result = result[tuple(indices)]
    files = []
    for index, name in enumerate(("Granite", "Granite_N", "Granite_ORM")):
        file = name + ".png"
        Image.fromarray(result[:, :, index * 3 : index * 3 + 3]).save(out / file, compress_level=2)
        files.append(file)
    return files, len(rows)


if __name__ == "__main__":
    bake(Path(sys.argv[1]), Path(sys.argv[2]) if len(sys.argv) > 2 else None)
