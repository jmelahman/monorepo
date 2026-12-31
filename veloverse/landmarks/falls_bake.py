"""Vael granite relief and flow-aligned spray. No scan required to regenerate."""

import hashlib
import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from grain import DIV, SIZE, dot, mineral_patch, pixels, unit
from PIL import Image  # ty: ignore[unresolved-import]
from scipy import ndimage as ndi  # ty: ignore[unresolved-import]
from waterfall import sat, stream

volume = np.random.default_rng(1987).standard_normal((128, 128, 128), dtype="f")


def noise(x, y, z, k):
    return ndi.map_coordinates(volume, [x * k, y * k, z * k], mode="grid-wrap", order=1)


def granite(points, normals, patch):
    x, y, z = points.T
    n = noise(x, y, z, 0.36)
    chip = noise(x, y, z, 2.37)
    grit = noise(x, y, z, 9.7)
    bed = z + 0.165 * x - 0.075 * y + 0.44 * np.sin(0.26 * x) + 0.13 * n + 0.037 * chip
    layer = 0.32 * bed + 0.12 * np.sin(bed * 1.17)
    strike = x + 0.078 * z + 0.011 * (y + 0.45 * z) + 1.25 * np.sin(0.115 * z + 0.047 * x)
    joint = (
        0.31 * strike
        + 0.14 * y
        + 0.127 * n
        + 0.049 * chip
        + 0.16 * np.sin(np.floor(layer) * 4.6)
        + 0.22 * np.sin(0.87 * strike)
    )

    def fissure(q, width):
        return sat(1 - abs(q - np.round(q)) / width)

    crack = fissure(joint, 0.045) * sat(0.71 + 0.67 * noise(x, y, z, 0.25))
    seam = fissure(layer, 0.028) * sat(0.26 + 0.6 * np.sin(bed * 0.56) + 0.38 * n)
    block = np.sin(37 * np.floor(joint) + np.floor(layer) * 5.4)
    mineral = np.zeros((len(x), 3), "f")
    weights = normals**4
    weights /= np.maximum(1e-7, weights.sum(axis=1, keepdims=True))
    for axis, (a, b) in enumerate(((y, z), (x, z), (x, y))):
        u = (a + 0.18 * b + 0.25 * n) * 41 + axis * 639
        v = (-b + 0.21 * a + 0.21 * n) * 39 + axis * 225
        for channel in range(3):
            mineral[:, channel] += weights[:, axis] * ndi.map_coordinates(
                patch[:, :, channel], [v, u], order=1, mode="mirror"
            )
    colour = mineral * 0.91 + [12, 12, 12] + (block * 9 + 13 * grit + 7 * chip + 6 * n)[:, None]
    # Spray attenuates across the face; dampness streaks down vertical joints.
    dx = abs(x - stream(np.maximum(y, 18)))
    streak = noise(x, y * 0.7, z * 0.16, 1.3)
    damp = sat((13 - dx + 2.25 * n + streak * 2) / 6) * sat((y + 27) / 12)
    pool = sat((26 - z + chip * 0.68) / 3) * sat((20 - np.hypot(x + 3, y + 21)) / 6)
    wet = np.maximum(damp, pool)
    moss = (
        sat((17 - dx) / 7)
        * sat((dx - 4) / 4)
        * sat(0.22 + 0.76 * n + 0.39 * chip + 0.18 * grit + 0.47 * normals[:, 2])
    )
    moss *= sat((y + 33) / 12)
    colour += moss[:, None] * (np.array([67, 81, 34]) + grit[:, None] * 17 - colour)
    colour *= 1 - (0.56 * wet + 0.19 * crack + 0.16 * seam)[:, None]
    relief = (
        0.017 * block
        - 0.062 * crack
        - 0.048 * seam
        + 0.039 * chip
        + 0.014 * grit
        + 0.00065 * (mineral[:, 0] - 112)
        + 0.043 * moss
    )
    return relief, colour, 0.84 - 0.68 * wet + 0.12 * moss, crack + 0.76 * seam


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


def spray(out):
    size = 2048
    rng = np.random.default_rng(116)
    v, u = np.mgrid[:size, :size].astype("f") / size

    def foam(w, h):
        return ndi.map_coordinates(
            rng.standard_normal((h, w), dtype="f"), [v * h, u * w], order=1, mode="grid-wrap"
        )

    fine = foam(617, 433)
    strands = foam(184, 12) + 0.64 * foam(431, 44) + 0.34 * fine
    f = sat(0.59 + 0.21 * strands + 0.21 * foam(28, 6) + 0.21 * fine)
    white = np.array([245, 249, 247], "f")
    colour = np.array([95, 149, 157], "f") + f[:, :, None] * (white - [95, 149, 157])
    alpha = sat(0.87 + 0.11 * strands + 0.10 * foam(48, 13) + 0.07 * fine)
    alpha *= sat(np.minimum(u - 0.012, 0.51 - u) * 10 + 0.12 * strands + 0.09 * fine)
    alpha *= sat(np.minimum(u - 0.01, 0.51 - u) * 42)
    # Feather each spray fan across its own strip, including at low mips.
    mist = (u > 0.515) & (u < 0.605)
    alpha[mist] = sat(0.25 + 0.12 * strands[mist] + 0.10 * fine[mist])
    alpha[mist] *= sat(1 - abs(u[mist] - 0.56) / 0.039)
    colour[mist] = white * 0.97
    feeder = (u > 0.605) & (u < 0.71)
    colour[feeder] = (
        np.array([46, 90, 92]) + sat(0.19 * strands[feeder] + 0.36 * fine[feeder])[:, None] * 157
    )
    alpha[feeder] = 1
    # Planar pool UVs: aerated water at the foot of the last free jet.
    d = np.hypot((u - 0.796) / 0.193 * 30 - 14, (1 - v - 0.01) / 0.98 * 23 - 16.5)
    wave = foam(99, 71)
    foamline = sat(1.1 - d / 7 + 0.21 * wave + 0.18 * fine + 0.12 * np.cos(d * 5 + wave))
    # Stationary, fully feathered spray envelope in the non-scrolling atlas.
    plume = (u > 0.71) & (u < 0.786)
    cloud = foam(215, 16) + 0.55 * foam(658, 49) + 0.25 * foam(1440, 117)
    radius = ((u - 0.748) / 0.032) ** 2 + ((v - 0.5) / 0.47) ** 2
    alpha[plume] = (sat(1 - radius) ** 2 * sat(0.16 + 0.09 * cloud))[plume]
    colour[plume] = white * 0.96
    pool = u >= 0.786
    colour[pool] = (
        np.array([35, 78, 79])
        + (white - [35, 78, 79]) * foamline[pool, None]
        + wave[pool, None] * 7
    )
    alpha[pool] = 1
    h = np.where(
        pool, 0.35 * wave + 0.13 * fine + 0.34 * np.cos(d * 4 + wave), strands + 0.28 * fine
    )
    h[plume] *= 0.05
    dy, dx = np.gradient(h)
    n = np.stack([-dx, -dy, np.ones_like(h) * 1.45], axis=-1)
    n /= np.linalg.norm(n, axis=2, keepdims=True)
    rgba = np.dstack([colour, alpha * 255])
    for name, data in [("Cascade", rgba), ("Cascade_N", (n + 1) * 127.5)]:
        Image.fromarray(data.clip(0, 255).astype("uint8")).save(
            out / (name + ".png"), compress_level=2
        )
    return ["Cascade.png", "Cascade_N.png"]


def bake(out, scan):
    target = dict(np.load(out / "target.npz"))
    if scan:
        img = Image.open(scan / "D.png").convert("RGB").resize((2048, 2048))
        patch = np.array(img, dtype="f")[210:1510, 160:1880]
    else:
        patch = mineral_patch()[:, :, :3] + [6, 12, 21]
    n = len(target["points"])
    files, coverage = atlas(out, patch, target)
    finish(out, files, n, coverage)


def finish(out, files, n, coverage):
    files += spray(out)
    stats = json.loads((out / "geometry.json").read_text())
    stats["source_triangles"] = n * DIV**2
    stats["atlas_texels"] = coverage
    stats["texture_bytes"] = sum((out / f).stat().st_size for f in files)
    files.extend(stem + ".fbx" for stem in stats if stem.startswith("Falls"))
    stats["sha256"] = {f: hashlib.sha256((out / f).read_bytes()).hexdigest() for f in files}
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    out = Path(sys.argv[1])
    if "--water-only" in sys.argv:
        old = json.loads((out / "stats.json").read_text())
        files = [name for name in old["sha256"] if name.startswith("Granite")]
        for name, digest in old["sha256"].items():
            if not name.startswith(("Granite", "FallsRock")):
                continue
            if hashlib.sha256((out / name).read_bytes()).hexdigest() != digest:
                raise ValueError(f"Changed rock asset: {name}")
        finish(out, files, old["source_triangles"] // DIV**2, old["atlas_texels"])
    else:
        bake(out, Path(sys.argv[2]) if len(sys.argv) > 2 else None)
