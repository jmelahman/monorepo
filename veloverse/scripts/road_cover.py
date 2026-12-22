"""Finds stretches of the built rides with no road surface: every metre of every route must lie
on a road piece (road_*.gltf), except where a dirt path runs over sand ashore, which the ground
draws (routes.json "ground_drawn"). make_world_level fails on a gap; test_road_cover.py checks a
built world, as does this by itself:

    python road_cover.py [ride folder, default OC_SRC or /workspace/ue/world_gen/ride_hub]

The East bridge lost 378 m of its road to the sand on the seabed under it (22 Dec).
"""

import base64
import json
import os
import sys
from pathlib import Path

import numpy as np
from scipy.spatial import cKDTree

SHORT = 2  # points (1 m apart): a shorter miss is a seam between a mesh and the ground's track
EDGE = 1e-6


def triangles(path):
    """(n, 3, 2): a road piece's triangles seen from above, x and y in m as the routes have them."""
    with open(path) as f:
        doc = json.load(f)
    blob = base64.b64decode(doc["buffers"][0]["uri"].split(",", 1)[1])

    def read(index, dtype, width):
        a = doc["accessors"][index]
        offset = doc["bufferViews"][a["bufferView"]]["byteOffset"]
        return np.frombuffer(blob, dtype, a["count"] * width, offset).reshape(-1, width)

    out = []
    for p in doc["meshes"][0]["primitives"]:
        pos = read(p["attributes"]["POSITION"], "<f4", 3)[:, [0, 2]]  # glTF is Y up
        out.append(pos[read(p["indices"], "<u4", 1).reshape(-1, 3)])
    return np.concatenate(out).astype(float)


def covered(points, tris):
    """Per point (n, 2), whether any triangle lies under or over it."""
    out = np.zeros(len(points), bool)
    if not len(tris):
        return out
    centres = tris.mean(1)
    reach = np.linalg.norm(tris - centres[:, None], axis=2).max()
    a, b, c = tris[:, 0], tris[:, 1], tris[:, 2]

    def cross(u, v):
        return u[..., 0] * v[..., 1] - u[..., 1] * v[..., 0]

    real = np.abs(cross(b - a, c - a)) > EDGE
    for i, near in enumerate(cKDTree(centres).query_ball_point(points, reach)):
        near = np.array(near, int)
        near = near[real[near]]
        p = points[i]
        s = np.stack([cross(t[near] - p, u[near] - p) for t, u in ((a, b), (b, c), (c, a))], 1)
        out[i] = bool(((s >= -EDGE).all(1) | (s <= EDGE).all(1)).any())
    return out


def runs(mask):
    """[(first, last)] of each run of True."""
    edges = np.flatnonzero(np.diff(np.r_[False, mask, False].astype(np.int8)))
    return [(int(a), int(b) - 1) for a, b in zip(edges[::2], edges[1::2], strict=True)]


def gaps(routes, pieces, ground_drawn=None):
    """{route: [(from m, to m along it)]} where `routes` ({key: [(x, y, z), ...]}, m) have no road:
    none of `pieces` (paths) there, and not in `ground_drawn` ({key: [(first, last) point]})."""
    tris = [triangles(p) for p in pieces]
    tris = np.concatenate(tris) if tris else np.zeros((0, 3, 2))
    out = {}
    for key, line in routes.items():
        xy = np.asarray(line, float)[:, :2]
        bare = ~covered(xy, tris)
        for a, b in (ground_drawn or {}).get(key, []):
            bare[a : b + 1] = False
        along = np.r_[0.0, np.cumsum(np.hypot(*np.diff(xy, axis=0).T))]
        found = [(int(along[a]), int(along[b])) for a, b in runs(bare) if b - a >= SHORT]
        if found:
            out[key] = found
    return out


def describe(found):
    return "; ".join(f"{key} {a}-{b} m" for key, spans in found.items() for a, b in spans)


def built_gaps(folder):
    """gaps() of a ride folder as make_world_level wrote it."""
    folder = Path(folder)
    with open(folder / "routes.json") as f:
        spec = json.load(f)
    pieces = sorted(folder.glob("road_*.gltf"))
    return gaps(spec["routes"], pieces, spec.get("ground_drawn"))


if __name__ == "__main__":
    src = sys.argv[1] if len(sys.argv) > 1 else os.environ.get("OC_SRC")
    found = built_gaps(src or "/workspace/ue/world_gen/ride_hub")
    if found:
        sys.exit(f"no road surface: {describe(found)}")
    print("every route has its road surface")
