"""Atlas bake from displaced triangular micro-meshes, in the LOD0 tangent frame."""

import hashlib
import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from PIL import Image  # ty: ignore[unresolved-import]
from scipy import ndimage as ndi  # ty: ignore[unresolved-import]
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]

# Preferentially vertical fractures in the steeply jointed strata.
rng = np.random.default_rng(8934)
JOINTS = cKDTree(rng.uniform([-51, -39, -8], [51, 39, 21], (57000, 3)))
SIZE = 4096
DIV = 16


def mineral_patch():
    """Scan-free input for a checkout without the local Megascans library."""
    rng = np.random.default_rng(510)

    def layer(scale):
        values = ndi.gaussian_filter(rng.standard_normal((510, 900), dtype=np.float32), scale)
        return values / values.std()

    quartz = layer(0.6)
    flecks = layer(2)
    oxide = layer((11, 4))
    colour = (
        np.array([110, 94, 76], "f")
        + (12 * quartz + 9 * flecks)[:, :, None]
        + oxide[:, :, None] * np.array([15, 8, 5], "f")
    )
    relief = 0.013 * quartz + 0.031 * flecks + 0.016 * np.sign(oxide)
    return np.dstack((colour, relief))


def scan_patch(out, folder):
    """Remove the stack's silhouette and large forms; keep a field of chips and mineral colour."""
    samples = np.load(out / "samples.npz")
    x, y, z = samples["points"].T
    u, v = samples["uv"].T
    albedo = np.asarray(Image.open(folder / "D.png").convert("RGB"))
    rgb = albedo[
        ((1 - v) * len(albedo)).astype(int) % len(albedo),
        (u * albedo.shape[1]).astype(int) % albedo.shape[1],
    ]
    i = ((z - z.min()) * 30).astype(int)
    j = ((x - x.min()) * 30).astype(int)
    # Depth-sort before filling sparse samples on nearly vertical planes.
    depth = np.zeros((i.max() + 1, j.max() + 1, 4), "f")
    order = np.argsort(-y)
    depth[i[order], j[order]] = np.column_stack((rgb, y))[order]
    front = ndi.minimum_filter(np.where(depth[:, :, 0] > 0, depth[:, :, 3], np.inf), 7)
    depth[depth[:, :, 3] > front + 0.55] = 0
    missing = depth[:, :, 0] == 0
    depth = depth[
        tuple(ndi.distance_transform_edt(missing, return_distances=False, return_indices=True))
    ]
    depth = depth[130:640, 240:1140]
    relief = -ndi.median_filter(depth[:, :, 3], 3)
    # Reject depth cliffs where one pillar hides another.
    depth[:, :, 3] = np.clip(relief - ndi.gaussian_filter(relief, 4), -0.105, 0.105)
    return depth


def unit(v):
    return v / np.maximum(np.linalg.norm(v, axis=-1, keepdims=True), 1e-9)


def dot(a, b):
    return (a * b).sum(axis=-1)


def pixels(uv):
    """Rasterise the atlas once, retaining the parent triangle and barycentrics."""
    uv = uv * [SIZE, -SIZE] + [-0.5, SIZE - 0.5]
    faces = np.full((SIZE, SIZE), -1, "i")
    weights = np.zeros((SIZE, SIZE, 3), "f")
    for index, (a, b, c) in enumerate(uv):
        x, y = np.ceil(np.minimum(np.minimum(a, b), c)).astype(int)
        r, t = np.floor(np.maximum(np.maximum(a, b), c)).astype(int)
        if x > r or y > t:
            continue
        dy, dx = np.ogrid[y : t + 1, x : r + 1]
        dx = dx - a[0]
        dy = dy - a[1]
        (p, q), (s, h) = b - a, c - a
        det = p * h - s * q
        if abs(det) < 1e-9:
            continue
        f = (h * dx - s * dy) / det
        g = (p * dy - q * dx) / det
        row, col = np.nonzero((f >= 0) & (g >= 0) & (f + g <= 1))
        u, v = f[row, col], g[row, col]
        faces[y + row, x + col] = index
        weights[y + row, x + col] = np.column_stack((1 - u - v, u, v))
    return faces, weights


def saturate(a):
    return np.clip(a, 0, 1)


def rock(points, normals, patch):
    """Shared 3D fracture coordinates on both sides of every UV cut."""
    x, y, z = points.T
    z = z - 3
    nz = normals[:, 2]
    bed = (
        z
        - 0.19 * x
        + 0.09 * y
        + 0.37 * np.sin(0.31 * x + 0.15 * y)
        + 0.11 * np.sin(0.68 * y - 0.39 * x)
    )
    # Unequal bed thickness; throw and dip vary across packages.
    beds = bed * 0.35 + 0.13 * np.sin(bed * 1.25) + 0.036 * np.sin(x * 2.8 + y)
    k = np.floor(beds)
    strike = x + 0.19 * y + 0.095 * z + 0.18 * np.sin(1.4 * k)
    across = y - 0.29 * x + 0.12 * z + 0.14 * np.sin(k * 0.78)
    distances, ids = JOINTS.query(np.column_stack((strike * 1.04, across, z * 0.42)), k=3)
    nearest, second, third = distances.T.astype("f")
    seed = ids[:, 0] % 477
    hard = 0.5 + 0.5 * np.sin(k * 8.4)
    face = np.sin(seed) * 0.63 + np.sin(seed * 4.27) * 0.37

    # Cut bevels and chips where two or three fracture planes meet.
    def edge(t):
        return abs(t - np.rint(t))

    seam = edge(beds) * 2
    crack = saturate(1 - (second - nearest) / 0.083) * saturate(
        0.4 + 0.48 * np.cos(x * 1.7 + z * 0.58 + y)
    )
    shelf = saturate(1 - seam / 0.055) * (0.65 - 0.48 * hard)
    chip = saturate(1 - (third - nearest) / 0.21)
    # Sample the scan in three projections with continuous, mirrored edges.
    # Offset each projection to keep one feature from crossing both ends.
    weight = normals**4
    weight /= weight.sum(axis=1, keepdims=True)
    source = np.zeros((len(points), 4), "f")
    for axis, (u, v) in enumerate(((y, z), (x, z), (x, y))):
        coords = [(v + 0.07 * u) * 31 + axis * 137, (u - 0.09 * v) * 30 + 437 + axis * 177]
        for channel in range(4):
            source[:, channel] += weight[:, axis] * ndi.map_coordinates(
                patch[:, :, channel], coords, order=1, mode="mirror"
            )
    grit = source[:, 3]
    # Plane offsets, weathering steps and a short, steep lip at each joint.
    h = (
        0.055 * face
        + 0.021 * hard
        + 0.022 * nearest * np.cos(seed)
        - 0.087 * crack
        - 0.042 * shelf
        - 0.055 * chip
        + 0.63 * grit
    )
    # A paler, less oxidised new break next to old pink and slate faces.
    colour = source[:, :3] * 0.91 + np.array([11, 9, 8], "f")
    colour += face[:, None] * [9, 12, 15] + (hard[:, None] - 0.5) * [8, 7, 6]
    colour += (np.sin(seed * 2.3)[:, None]) * [5, -1, -5]
    rust = saturate(1 - edge(strike + 0.12 * np.sin(k * 1.4)) / 0.15) * saturate(
        np.sin(x * 2.2 + z * 0.72) + 0.22
    )
    colour += rust[:, None] * [7, -13, -18]
    wet = saturate((1.64 - z + 0.22 * np.sin(x * 2 + y) + 0.15 * np.sin(y * 4) + 3 * grit) * 4)
    weed = saturate((0.75 - z + grit * 4 + 0.15 * np.sin(x * 3)) * 5)
    colour *= 1 - 0.48 * wet[:, None]
    colour += weed[:, None] * [-26, -10, -19]
    moss = (
        saturate((nz - 0.41) * 3)
        * saturate((z - 3) * 0.4)
        * saturate(np.sin(x * 1.5 + y * 0.86) + np.cos(2.25 * y - z) + grit * 8 - 0.12)
    )
    colour += (np.array([65, 72, 27], "f") - colour) * moss[:, None]
    rough = 0.74 - 0.26 * wet + 0.12 * moss + 0.045 * face
    return h, colour, rough, crack + 0.7 * shelf


def bake(out, patch):
    target = dict(np.load(out / "target.npz"))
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
        height, rgb, rough, joint = rock(points, base, patch)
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
        shadow = saturate(cavity.ravel() * 0.99 + joint * 0.33)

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
    for index, name in enumerate(("Stone", "Stone_N", "Stone_ORM")):
        file = name + ".png"
        Image.fromarray(result[:, :, index * 3 : index * 3 + 3]).save(out / file, compress_level=2)
        files.append(file)
    stats = json.loads((out / "geometry.json").read_text())
    stats["source_triangles"] = len(target["points"]) * DIV**2
    stats["atlas_texels"] = len(rows)
    stats["texture_bytes"] = sum((out / name).stat().st_size for name in files)
    files.extend(["SeaArch.fbx", "SeaArch_LOD1.fbx", "SeaArch_LOD2.fbx"])
    stats["sha256"] = {
        name: hashlib.sha256((out / name).read_bytes()).hexdigest() for name in files
    }
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    out = Path(sys.argv[1])
    bake(out, scan_patch(out, Path(sys.argv[2])) if len(sys.argv) > 2 else mineral_patch())
