"""Opaque blue ice, firn and till from a displaced micro-mesh. No runtime tiling."""

import hashlib
import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from grain import DIV, SIZE, dot, pixels, unit
from grain import saturate as sat
from PIL import Image  # ty: ignore[unresolved-import]
from scipy import ndimage as ndi  # ty: ignore[unresolved-import]
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]

rng = np.random.default_rng(1987)
volume = rng.standard_normal((128, 128, 128), dtype=np.float32)
seeds = cKDTree(rng.uniform([-157, -106, -20], [157, 106, 79], (385000, 3)))


# Small angular clasts have their own dark contacts and flat, broken tops.
scree = cKDTree(rng.uniform([-65, -80, -4], [66, 92, 34], (720000, 3)))


def noise(x, y, z, k):
    return ndi.map_coordinates(volume, [x * k, y * k, z * k], mode="grid-wrap", order=1)


def surface(points, normals, masks, stone):
    x, y, z = points.T
    ice, depth, bed, berg = masks.T
    clast = depth * (1 - ice)
    depth = depth * ice
    nz = normals[:, 2]
    broad = noise(x, y, z, 0.19)
    chips = noise(x, y, z, 1.55)
    grit = noise(x, y, z, 6.1)
    grain = noise(x * 0.9, y * 0.73, z, 11.4)
    flow = x + 4 * np.sin(0.046 * y) + 0.076 * y + 0.12 * z + 1.25 * broad + 0.2 * chips
    # Stress cracks taper into the firn; old layers bend around the nose.
    layer = (
        z - 0.18 * y + 0.076 * x + 1.65 * np.sin(0.14 * x + 0.028 * y) + 0.51 * broad + 0.08 * chips
    )
    veins = noise(flow * 0.17, y * 0.18, layer, 1.7)
    band = sat((veins - 1.06) * 2)
    lookup = np.column_stack(
        [
            x + 0.32 * y - 0.26 * z + 0.18 * broad,
            0.86 * y + 0.19 * x + 0.22 * z,
            z * 0.28 + 0.13 * y,
        ]
    )
    d, ids = seeds.query(lookup, k=2)
    joint = sat(1 - (d[:, 1] - d[:, 0]) / 0.14).astype("f")
    facet = np.cos(ids[:, 0] * 4.21).astype("f")
    crack = joint * sat(0.22 + 0.63 * broad + 0.26 * chips)
    # Foliation trapped in flowing ice, and vertical melt flutes. Vary
    # the oxide content independently of the blue depth of the fracture.
    ribbon = noise(x * 0.053, y * 0.068, layer * 0.56, 1)
    flutes = noise(x + 0.17 * z, y + 0.05 * z, z * 0.16, 2.5)
    blue = sat(
        depth * 1.2
        + 0.24 * (1 - nz)
        + 0.17 * broad
        + 0.17 * facet
        + 0.11 * chips
        + 0.31 * crack
        + 0.12 * ribbon
    )
    blue *= 0.72 + 0.28 * sat(depth * 2.5)
    snow = sat((nz - 0.42) * 2.45 + 0.23 * chips + 0.25 * broad - 0.58 * depth) * sat(
        0.52 + 0.021 * (z - 29) + 0.3 * broad
    )
    snow = np.maximum(snow, sat((y - 29) / 32) * sat(1.3 * nz - 0.34 * depth))
    snow *= (1 - 0.53 * berg) * (1 - sat((y - 24) / 35) * sat(depth * 1.32))
    # Snow bridges thin at the lips; carry a subdued blue trace up
    # each transverse joint even as its vertical relief diminishes.
    lip = sat((y - 29) / 32) * sat(depth * 2.8) * sat((212 - y) / 72)
    snow *= 1 - 0.72 * lip
    blue = np.maximum(blue, 0.81 * lip)
    colour = (
        np.array([198, 214, 221], "f")
        + blue[:, None] * [-147, -73, -42]
        + (veins * 12 + chips * 10 + grit * 13 + facet * 10 + flutes * 12)[:, None]
    )
    colour += (np.array([243, 246, 249]) - colour) * snow[:, None]
    # Medial and lateral debris trails, with folded dirty annual layers
    # outcropping on steep faces and fine dust retained at the toe.
    medial = abs(flow - 13 - 3.8 * np.sin(y * 0.063))
    streaks = noise(flow * 0.45, y * 0.04, z * 0.08, 1)
    stripe = sat(1.12 - medial / 4.8) + sat((abs(flow) - 37) / 9) * sat(
        0.46 + 0.48 * streaks + 0.22 * ribbon
    )
    dirt = sat(
        stripe * (0.63 + 0.21 * chips + 0.13 * grit)
        + band * 0.43
        + sat((ribbon - 1.03) * 2) * 0.46
        + sat((33 - z) / 12) * (0.35 + 0.24 * broad + 0.16 * chips)
    )
    dirt = np.minimum(0.71, dirt) * (1 - 0.57 * snow)
    dirt *= 1 - sat((y - 28) / 38) * snow * 0.91
    till = stone * 0.87 + (grit * 25 + grain * 18 + facet * 9 + chips * 12 + broad * 9)[:, None]
    # The depth channel carries a lithology per individual rock on the apron.
    till += (sat(clast * 4) * (clast - 0.65) * 119)[:, None]
    # Sample clasts in warped 3-D coordinates rather than laying a
    # repeating photograph over the apron.
    gravel = np.zeros(len(x), "f")
    edges = np.zeros_like(gravel)
    select = ice < 0.99
    if np.any(select):
        xyz = points[select] * [0.86, 0.93, 0.41]
        xyz += 0.17 * broad[select, None]
        dist, seed = scree.query(xyz, k=2)
        separation = dist[:, 1] - dist[:, 0]
        contact = sat(1 - separation / 0.084)
        size = np.sin(seed[:, 0] * 4.513)
        gravel[select] = (0.05 + 0.068 * size - 0.17 * dist[:, 0]) * (1 - contact) - 0.07 * contact
        edges[select] = contact
        till[select] += (32 * size - 37 * contact)[:, None]
    gravel *= (1 - 0.93 * sat(clast * 3)) * 0.43
    till *= 1 - 0.14 * bed[:, None]
    frost = (
        sat((nz - 0.31) * 2.5)
        * sat(0.56 + 0.88 * broad + 0.34 * chips - 0.24 * grit - 0.23 * clast)
        * (1 - bed)
    )
    till += (np.array([197, 206, 214]) - till) * frost[:, None] * 0.96
    colour += (till - colour) * dirt[:, None]
    colour = till + (colour - till) * ice[:, None]
    rough = 0.83 - 0.24 * ice + 0.2 * snow + 0.052 * grit - 0.18 * bed
    h = (
        0.015 * facet - 0.048 * crack - 0.023 * band + 0.026 * chips + 0.012 * grit + 0.013 * flutes
    ) * (1 - 0.68 * snow)
    h += (1 - ice) * (
        0.012 * grain + 0.011 * facet - 0.018 * joint + 0.009 * grit + gravel
    ) + 0.008 * grain
    return h, colour, rough, crack * 0.8 + depth * 0.39 + (1 - ice) * (0.34 * joint + 0.83 * edges)


def atlas(out, stone, label, target, facies):
    faces, weights = pixels(target["uv"])
    valid = faces >= 0
    rows, cols = np.nonzero(valid)
    # Headless packing can include both materials despite face selection.
    # Reject a half-density bake even when all UVs are within bounds.
    if len(rows) < 7_000_000:
        raise ValueError(f"{label}: only {len(rows)} occupied texels; check slot isolation")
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
        height, _, _, joint = surface(
            points, base, (grid @ facies[start:stop]).reshape(-1, 4), stone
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
        masks = (facies[start:stop][idx] * w[:, :, None]).sum(axis=1)
        _, rgb, rough, _ = surface(interp("points"), n, masks, stone)
        colour = rgb * np.sqrt(ao[:, None])
        gloss = rough + 0.16 * (1 - ao)
        result[r, c] = np.column_stack(
            (colour, (normal + 1) * 127.5, ao * 255, gloss * 255, np.zeros(len(r)))
        ).clip(0, 255)
    print("Padding atlas")
    indices = ndi.distance_transform_edt(~valid, return_distances=False, return_indices=True)
    result = result[tuple(indices)]
    files = []
    for index, name in enumerate((label, label + "_N", label + "_ORM")):
        file = name + ".png"
        Image.fromarray(result[:, :, index * 3 : index * 3 + 3]).save(out / file, compress_level=2)
        files.append(file)
    return files, len(rows)


def bake(out, stone):
    facies = np.load(out / "facies.npy")
    slots = np.load(out / "slots.npy")
    target = dict(np.load(out / "target.npz"))
    files = []
    coverage = {}
    for slot, label in enumerate(("Firn", "Terminus")):
        keep = slots == slot
        maps, coverage[label] = atlas(
            out, stone, label, {k: v[keep] for k, v in target.items()}, facies[keep]
        )
        files.extend(maps)
    stats = json.loads((out / "geometry.json").read_text())
    stats["source_triangles"] = len(target["points"]) * DIV**2
    stats["atlas_texels"] = coverage
    stats["texture_bytes"] = sum((out / name).stat().st_size for name in files)
    files.extend(["Glacier.fbx", "Glacier_LOD1.fbx", "Glacier_LOD2.fbx"])
    stats["sha256"] = {
        name: hashlib.sha256((out / name).read_bytes()).hexdigest() for name in files
    }
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    stone = np.array([129, 117, 104], "f")
    if len(sys.argv) > 2:
        scan = np.asarray(
            Image.open(Path(sys.argv[2]) / "huge_icelandic_volcanic_cliff" / "D.png")
            .convert("RGB")
            .resize((512, 512))
        )
        stone = np.median(scan[scan[:, :, 0] > 20], axis=0).astype("f")
    bake(Path(sys.argv[1]), stone)
