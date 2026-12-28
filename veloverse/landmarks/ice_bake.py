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
    snow = sat((nz - 0.42) * 2.45 + 0.23 * chips + 0.25 * broad - 0.58 * depth) * sat(
        0.52 + 0.021 * (z - 29) + 0.3 * broad
    )
    snow = np.maximum(snow, sat((y - 29) / 32) * sat(1.3 * nz - 0.34 * depth))
    snow *= 1 - 0.68 * berg
    colour = (
        np.array([198, 214, 221], "f")
        + blue[:, None] * [-147, -73, -42]
        + (veins * 12 + chips * 10 + grit * 13 + facet * 10 + flutes * 12)[:, None]
    )
    colour += (np.array([243, 246, 249]) - colour) * snow[:, None]
    # Medial and lateral debris trails, with folded dirty annual layers
    # outcropping on steep faces and fine dust retained at the toe.
    medial = abs(flow - 13 - 3.8 * np.sin(y * 0.063))
    stripe = sat(1.3 - medial / 4.2) + sat((abs(flow) - 39) / 9)
    dirt = sat(
        stripe * (0.78 + 0.34 * chips + 0.26 * grit)
        + band * 0.43
        + sat((ribbon - 1.03) * 2) * 0.46
        + sat((33 - z) / 12) * (0.58 + 0.3 * broad + 0.18 * chips)
    )
    dirt *= 1 - 0.53 * snow
    dirt *= 1 - sat((y - 28) / 38) * snow * 0.91
    till = stone * 0.86 + (grit * 30 + grain * 21 + facet * 21 + chips * 16 + broad * 11)[:, None]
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
    till *= 1 - 0.46 * bed[:, None]
    frost = sat((nz - 0.56) * 3) * sat(broad + 0.26 * chips - 0.37 * grit - 0.31) * (1 - bed)
    till += (np.array([197, 206, 214]) - till) * frost[:, None] * 0.83
    colour += (till - colour) * dirt[:, None]
    colour = till + (colour - till) * ice[:, None]
    rough = 0.83 - 0.24 * ice + 0.2 * snow + 0.052 * grit - 0.18 * bed
    h = (
        0.063 * facet - 0.104 * crack - 0.062 * band + 0.038 * chips + 0.019 * grit + 0.028 * flutes
    ) * (1 - 0.68 * snow)
    h += (1 - ice) * (
        0.018 * grain + 0.015 * facet - 0.045 * joint + 0.013 * grit + gravel
    ) + 0.008 * grain
    return h, colour, rough, crack * 0.8 + depth * 0.39 + (1 - ice) * (0.34 * joint + 0.83 * edges)


def atlas(out, stone, label, target, facies):
    faces, weights = pixels(target["uv"])
    valid = faces >= 0
    rows, cols = np.nonzero(valid)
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
        height, rgb, rough, joint = surface(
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
        a, b, d = dense[corners].transpose(1, 0, 2)
        high = unit(np.cross(b - a, d - a))
        n = unit(interp("normals"))
        tangent = unit(interp("tangent"))
        bitangent = np.cross(n, tangent) * interp("sign")
        # Guard against inverted microfaces at the steepest recesses.
        high = unit(high + n * np.maximum(0.22 - dot(high, n), 0)[:, None])
        # Attenuate near-grazing microfacets in compact ice to avoid
        # isolated black flecks on the sunlit faces.
        high = unit(high + n * (0.54 * facies[start:stop, :, 0].mean(axis=1)[idx, None]))
        normal = np.stack([dot(high, tangent), dot(high, bitangent), dot(high, n)], axis=1)
        blend = np.column_stack((1 - f.sum(axis=1), f))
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
        colour = (blend[:, :, None] * rgb[corners]).sum(axis=1) * np.sqrt(ao[:, None])
        gloss = sample(rough) + 0.16 * (1 - ao)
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
