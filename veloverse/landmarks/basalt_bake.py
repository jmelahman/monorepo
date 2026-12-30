"""Bake coastal basalt relief, salt, oxide and the wet tidal zone in metres."""

import hashlib
import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from basalt import SEA
from grain import DIV, SIZE, dot, pixels, unit
from grain import saturate as sat
from PIL import Image  # ty: ignore[unresolved-import]
from scipy import ndimage as ndi  # ty: ignore[unresolved-import]

FIELD = np.random.default_rng(1368).normal(size=(96, 96, 96)).astype("f")


def noise(x, y, z, f):
    return ndi.map_coordinates(FIELD, [x * f, y * f, z * f], order=1, mode="grid-wrap")


def basalt(points, normals, stone, column):
    x, y, z = points.T
    up = sat(normals[:, 2])
    level = z - SEA
    broad = noise(x, y, z * 0.35, 0.34)
    spall = noise(x, y, z, 2.6)
    grit = noise(x, y, z, 13)
    streak = noise(x, y, z * 0.09, 1.85)
    # Cup-and-ball partings at intervals along each cooling front. A
    # second fracture set cuts across them, dying away in massive rock.
    phase = (
        z + 1.25 * column[:, 0] + 0.37 * broad + 0.06 * spall + 0.16 * np.sin(x * 0.57 + y * 0.42)
    )
    cross = sat(1 - abs(np.sin(phase * 1.21 + 0.48 * np.sin(phase * 0.75))) * 9) * sat(
        0.76 + 0.55 * streak
    )
    crack = sat(
        1 - abs(np.sin(2.1 * x - 0.62 * y + 0.31 * z + 0.28 * broad + 0.058 * spall)) * 13
    ) * sat(0.44 + spall)
    joint = np.maximum(cross, crack)
    water = level + 0.32 * spall + 0.42 * broad + 0.15 * grit
    wet = sat(1.65 - 0.78 * water)
    salt = sat(1 - abs(water - 2.1) * 1.45) * sat(0.6 + 0.46 * grit)
    oxide = sat(0.3 + 0.57 * broad + 0.3 * streak)
    life = (
        sat((level - 2.8) * 0.33)
        * sat(0.3 + up * 0.77 + 0.24 * streak)
        * sat(0.72 * spall + 0.38 * grit + 0.3 * broad - 0.24)
    )
    # High-pass the same Huge Nordic Coastal Cliff used in STACKS and
    # SEA_FACES. Project in three planes so caps get real mineral scale too.
    weights = normals**4
    weights /= np.maximum(1e-7, weights.sum(1, keepdims=True))
    grain = np.zeros_like(z)
    for k, (a, b) in enumerate(((y, z), (x, z), (x, y))):
        grain += weights[:, k] * ndi.map_coordinates(
            stone, [(a + 0.12 * b) * 56 + 410 * k, (b - 0.14 * a) * 57], order=1, mode="mirror"
        )
    light = column[:, 1] * 16 + grain * 16 + spall * 9 + grit * 9 + streak * 5 + up * 10 + broad * 6
    rgb = np.array([74, 77, 83]) + light[:, None] + oxide[:, None] * [31, 17, 5]
    rgb += salt[:, None] * [55, 52, 41]
    rgb += life[:, None] * ([133, 127, 73] + light[:, None] - rgb)
    rgb *= (1 - 0.44 * wet - 0.39 * joint)[:, None]
    relief = 0.022 * spall + 0.009 * grit + 0.012 * grain - 0.064 * joint + 0.017 * life
    return relief, rgb, 0.81 - 0.57 * wet + 0.085 * spall + 0.035 * grain, joint


def bake(out, scan):
    image = np.array(Image.open(scan / "D.png").convert("L"), dtype="f")
    image[image < 36] = np.median(image[image >= 36])
    grain = image - ndi.gaussian_filter(image, 10)
    stone = np.clip(grain / max(grain.std(), 1), -2.6, 2.6)
    target = dict(np.load(out / "target.npz"))
    # LOD0 preserves triangle order: one fracture phase and mineral value
    # per Voronoi cell, independent of atlas islands and mesh normals.
    source = np.load(out / "source.npz")
    assert np.allclose(source["points"][source["faces"]], target["points"], atol=1e-5)
    owners = source["columns"]
    variation = np.random.default_rng(627).uniform(-1, 1, (owners.max() + 1, 2))[owners]
    faces, weights = pixels(target["uv"])
    valid = faces >= 0
    rows, cols = np.nonzero(valid)
    if len(rows) < 6_000_000:
        raise ValueError(f"Basalt: only {len(rows)} occupied texels; check UV packing")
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
        height, _, _, joint = basalt(
            points, base, stone, variation[start:stop].repeat(len(grid), axis=0)
        )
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
        _, rgb, rough, _ = basalt(interp("points"), n, stone, variation[start:stop][idx])
        colour = rgb * np.sqrt(ao[:, None])
        gloss = rough + 0.16 * (1 - ao)
        result[r, c] = np.column_stack(
            (colour, (normal + 1) * 127.5, ao * 255, gloss * 255, np.zeros(len(r)))
        ).clip(0, 255)
    print("Padding atlas")
    indices = ndi.distance_transform_edt(~valid, return_distances=False, return_indices=True)
    result = result[tuple(indices)]
    files = []
    for index, name in enumerate(("Basalt", "Basalt_N", "Basalt_ORM")):
        file = name + ".png"
        Image.fromarray(result[:, :, index * 3 : index * 3 + 3]).save(out / file, compress_level=2)
        files.append(file)
    stats = json.loads((out / "geometry.json").read_text())
    stats["source_triangles"] = len(target["points"]) * DIV**2
    stats["atlas_texels"] = len(rows)
    stats["texture_bytes"] = sum((out / name).stat().st_size for name in files)
    files.extend(stem + ".fbx" for stem in stats if stem.startswith("BasaltHeadland"))
    stats["sha256"] = {
        name: hashlib.sha256((out / name).read_bytes()).hexdigest() for name in files
    }
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    bake(Path(sys.argv[1]), Path(sys.argv[2]))
