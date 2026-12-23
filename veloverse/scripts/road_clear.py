"""Nothing stands on the road: finds every placed solid thing that reaches into a rideable lane,
and moves it off or drops it (#1266). Plain Python, numpy and scipy, no Unreal.

The rideable surface is the paved width of every road mesh (road_*.gltf), plus every route point
off those meshes (junctions and roundabouts), MARGIN wider on each side, from LOW to HIGH over
it. A thing's shape is its own triangles where make_features made it (feat_*.gltf), and for a
library mesh the convex hull of its solid part in road_shapes.json: a tree's trunk, not its crown.

  road_clear.py check SRC                 list what overlaps (exit 1 if anything does)
  road_clear.py shapes PROBE_DIR SRC      write road_shapes.json from road_probe.py's dump

Items are make_features' rows: [group, key, x, y, z (cm), yaw, scale (number or [x, y, z]),
pitch, roll].
"""

import base64
import collections
import glob
import itertools
import json
import math
import re
import sys
from pathlib import Path

import numpy as np
from rock_seat import axes
from scipy.spatial import ConvexHull, QhullError, cKDTree

SHAPES_FILE = Path(__file__).with_name("road_shapes.json")
MARGIN = 0.2  # m beyond the paved edge
LOW, HIGH = 0.12, 2.3  # m over the road: under LOW is paint and kerb, over HIGH is overhead
STEP = 0.25  # m between sample points on a shape, and along the road
HALF = {"asphalt": 1.75, "bridge": 1.75, "trail": 1.75, "path": 1.2}  # m, make_world_level's
ROUTE_HALF = 1.2  # m each side of a route where no road mesh paves it
MOST_PUSHED = 3.0  # m a thing may move off the road before it is dropped instead
BURIED = 1.5  # m under the road: a post from down there poking through it is dropped
TRUNK = 0.45  # m, the radius of a trees.json stem at scale 1
SUPPORTS = 48  # directions a library mesh's hull is sampled in

# Meant to be there: group or mesh key -> why.
ALLOWED = {
    "RoadMarkings": "lane paint and the SLOW lettering, flat on the road",
    "JunctionMarks": "junction paint, flat on the road",
}
# Not solid, and not checked: ground cover a wheel goes through, by part of its path.
SOFT = {
    "/Climb/Blades/": "grass blades",
    "/PN_MeadowFlowers/": "meadow flowers",
    "beach_grass": "beach grass",
    "ground_patch_root": "root mat lying flat",
    "fern": "fern fronds",
}


def soft(path):
    return any(part in path for part in SOFT)


# ---------------------------------------------------------------------------------------------
# The road.


def gltf_parts(path):
    """[(material, positions (m, the level's x, y, z), uv or None, triangles)] of a .gltf."""
    with open(path) as f:
        j = json.load(f)
    raws = []
    for b in j["buffers"]:
        uri = b["uri"]
        raws.append(
            base64.b64decode(uri.split(",", 1)[1])
            if uri.startswith("data:")
            else (Path(path).parent / uri).read_bytes()
        )

    def read(i):
        a = j["accessors"][i]
        v = j["bufferViews"][a["bufferView"]]
        n = {"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a["type"]]
        kind = {5121: "<u1", 5123: "<u2", 5125: "<u4", 5126: "<f4"}[a["componentType"]]
        size = np.dtype(kind).itemsize
        stride = v.get("byteStride", n * size)
        at = v.get("byteOffset", 0) + a.get("byteOffset", 0)
        raw = np.frombuffer(raws[v.get("buffer", 0)], np.uint8)
        rows = at + stride * np.arange(a["count"])[:, None] + np.arange(n * size)[None, :]
        return raw[rows].view(kind).reshape(a["count"], n)

    def local(node):
        if "matrix" in node:
            return np.array(node["matrix"], float).reshape(4, 4).T
        x, y, z, w = node.get("rotation", [0, 0, 0, 1])
        m = np.eye(4)
        m[:3, :3] = np.array(
            [
                [1 - 2 * (y * y + z * z), 2 * (x * y - z * w), 2 * (x * z + y * w)],
                [2 * (x * y + z * w), 1 - 2 * (x * x + z * z), 2 * (y * z - x * w)],
                [2 * (x * z - y * w), 2 * (y * z + x * w), 1 - 2 * (x * x + y * y)],
            ]
        ) * np.array(node.get("scale", [1, 1, 1]), float)
        m[:3, 3] = node.get("translation", [0, 0, 0])
        return m

    out = []

    def walk(i, parent):
        node = j["nodes"][i]
        m = parent @ local(node)
        if "mesh" in node:
            for pr in j["meshes"][node["mesh"]]["primitives"]:
                pos = read(pr["attributes"]["POSITION"]).astype(float) @ m[:3, :3].T + m[:3, 3]
                uv = pr["attributes"].get("TEXCOORD_0")
                index = (
                    read(pr["indices"]).ravel() if "indices" in pr else np.arange(len(pos))
                ).astype(int)
                name = j["materials"][pr["material"]]["name"] if "material" in pr else ""
                out.append(
                    (
                        name,
                        pos[:, [0, 2, 1]],  # glTF's up is y
                        None if uv is None else read(uv).astype(float),
                        index.reshape(-1, 3),
                    )
                )
        for child in node.get("children", []):
            walk(child, m)

    children = {c for n in j["nodes"] for c in n.get("children", [])}
    for i in range(len(j["nodes"])):
        if i not in children:
            walk(i, np.eye(4))
    return out


def mesh_centre(path, half):
    """[(points (n, 3), half width)] along a road mesh: its u is metres across, v the row."""
    _, pos, uv, _ = gltf_parts(path)[0]
    rows = collections.defaultdict(lambda: ([], []))
    for q, (u, v) in zip(pos, uv, strict=True):
        if abs(abs(u) - half) < 0.005:
            rows[round(float(v))][int(u > 0)].append(q)
    keys = sorted(k for k, r in rows.items() if r[0] and r[1])
    mid = {k: (np.mean(rows[k][0], 0) + np.mean(rows[k][1], 0)) / 2 for k in keys}
    return [
        densify(np.array([mid[a], mid[b]]), half)
        for a, b in itertools.pairwise(keys)
        if b - a == 1 and np.linalg.norm(mid[b] - mid[a]) <= 12
    ]


def densify(line, half):
    """(points every STEP or closer along `line`, half)."""
    out = [line[:1]]
    for a, b in itertools.pairwise(line):
        n = max(1, math.ceil(np.linalg.norm(b - a) / STEP))
        out.append(a + (b - a) * np.arange(1, n + 1)[:, None] / n)
    return np.vstack(out), half


class Surface:
    """The rideable surface as centre samples, each with a height and a half width."""

    def __init__(self, pieces):
        self.xyz = np.vstack([p for p, _ in pieces])
        self.half = np.concatenate([np.full(len(p), h) for p, h in pieces])
        self.tree = cKDTree(self.xyz[:, :2])
        self.reach = float(self.half.max()) + MARGIN

    @classmethod
    def load(cls, src):
        pieces = []
        for path in sorted(glob.glob(f"{src}/road_*.gltf")):
            kind = re.match(r"road_([a-z]+)_", Path(path).name)[1]
            pieces += mesh_centre(path, HALF[kind])
        if not pieces:
            raise FileNotFoundError(f"no road_*.gltf in {src}")
        paved = cKDTree(np.vstack([p for p, _ in pieces])[:, :2])
        with open(f"{src}/routes.json") as f:
            routes = json.load(f)
        for line in [routes["island"], *routes.get("routes", {}).values()]:
            line = np.array(line, float)
            if len(line) < 2 or line.shape[1] < 3:
                continue
            pts = densify(line[:, :3], ROUTE_HALF)[0]
            off = pts[paved.query(pts[:, :2])[0] > 0.6]
            if len(off):
                pieces.append((off, ROUTE_HALF))
        return cls(pieces)

    def depth(self, points):
        """How far (m) each point is inside the lane's volume; 0 outside it."""
        out = np.zeros(len(points))
        near = np.flatnonzero(self.tree.query(points[:, :2])[0] < self.reach)
        if not len(near):
            return out
        p = points[near]
        d, i = self.tree.query(p[:, :2], k=48, distance_upper_bound=self.reach)
        ok = np.isfinite(d)
        i = np.where(ok, i, 0)
        into = self.half[i] + MARGIN - d
        dz = p[:, 2:3] - self.xyz[i, 2]
        out[near] = np.where(ok & (into > 0) & (dz > LOW) & (dz < HIGH), into, 0).max(1)
        return out


# ---------------------------------------------------------------------------------------------
# The things.


def surface_points(pos, tris):
    """Points on the triangles, STEP apart or closer."""
    a, b, c = pos[tris[:, 0]], pos[tris[:, 1]], pos[tris[:, 2]]
    longest = np.max([np.linalg.norm(e, axis=1) for e in (b - a, c - b, a - c)], axis=0)
    n = np.clip(np.ceil(longest / STEP).astype(int), 1, 160)
    out = [pos[np.unique(tris)]]
    for k in np.unique(n[n > 1]):
        u, v = np.meshgrid(np.arange(k + 1), np.arange(k + 1))
        keep = u + v <= k
        u, v = u[keep] / k, v[keep] / k
        m = n == k
        q = a[m, None] + (b - a)[m, None] * u[None, :, None] + (c - a)[m, None] * v[None, :, None]
        out.append(q.reshape(-1, 3))
    q = np.vstack(out)
    _, first = np.unique(np.round(q / (STEP / 2)).astype(np.int64), axis=0, return_index=True)
    return q[first]


def hull_triangles(points):
    """(vertices, triangles) of the points' convex hull; a flat set gets a little thickness."""
    p = np.asarray(points, float)
    try:
        hull = ConvexHull(p)
    except QhullError:
        p = np.vstack([p, p + 0.01, [*p, 0.01, -0.01, 0]])
        hull = ConvexHull(p)
    return p, hull.simplices


class Shapes:
    """Each mesh key's local shape as (vertices (m), triangles)."""

    def __init__(self, src, meshes, library=None):
        self.src, self.meshes, self.cache = src, meshes, {}
        if library is None:
            with open(SHAPES_FILE) as f:
                library = json.load(f)
        self.library = library
        self.unknown = set()

    def mesh(self, key):
        """The key's shape, or None for what isn't checked (soft, or no shape: `unknown`)."""
        if key not in self.cache:
            self.cache[key] = self._load(key)
        return self.cache[key]

    def _load(self, key):
        path = self.meshes.get(key, key)
        if path.startswith("gltf:"):
            parts = gltf_parts(f"{self.src}/feat_{path[5:]}.gltf")
            at = np.cumsum([0] + [len(p) for _, p, _, _ in parts])
            return (
                np.vstack([p for _, p, _, _ in parts]),
                np.vstack([t + n for (_, _, _, t), n in zip(parts, at, strict=False)]),
            )
        if soft(path):
            return None
        if path.startswith("/Engine/BasicShapes/"):
            n = np.array([-0.5, 0.5])
            return hull_triangles(np.array([[x, y, z] for x in n for y in n for z in n]))
        shape = self.library.get(path)
        if shape is None:
            self.unknown.add(path)
            return None
        return hull_triangles(shape) if shape else None


def posed(points, item):
    """The local points where the item puts them, in the world (m)."""
    _, _, x, y, z, yaw, scale, pitch, roll = item[:9]
    return (points * scale) @ axes(yaw, pitch, roll) + np.array([x, y, z]) / 100


class Check:
    def __init__(self, surface, shapes):
        self.surface, self.shapes = surface, shapes
        self.radius = {}

    def depth(self, item):
        """How far (m) the item reaches into the lane; 0 if clear, allowed or soft."""
        group, key = item[0], item[1]
        if group in ALLOWED or key in ALLOWED:
            return 0.0
        mesh = self.shapes.mesh(key)
        if mesh is None:
            return 0.0
        verts, tris = mesh
        if key not in self.radius:
            self.radius[key] = float(np.linalg.norm(verts, axis=1).max())
        surface = self.surface
        reach = self.radius[key] * float(np.abs(item[6]).max()) + surface.reach
        if surface.tree.query([item[2] / 100, item[3] / 100])[0] > reach:
            return 0.0
        world = posed(verts, item)
        # Only the triangles that come near a lane are worth sampling.
        corners = world[tris]
        mid = corners.mean(1)
        round_ = np.linalg.norm(corners[:, :, :2] - mid[:, None, :2], axis=2).max(1)
        near = surface.tree.query(mid[:, :2])[0] < round_ + surface.reach
        if not near.any():
            return 0.0
        return float(surface.depth(surface_points(world, tris[near])).max())

    def overlaps(self, items):
        """[(index, depth)] of the items in the lane."""
        by_key = collections.defaultdict(list)
        for i, item in enumerate(items):
            by_key[item[1]].append(i)
        near = []
        for key, members in by_key.items():
            mesh = self.shapes.mesh(key)
            if mesh is None:
                continue
            # Most things are nowhere near a road: rule those out all at once.
            scale = np.array([np.max(np.abs(items[i][6])) for i in members])
            at = np.array([items[i][2:4] for i in members], float) / 100
            reach = np.linalg.norm(mesh[0], axis=1).max() * scale + self.surface.reach
            near += [members[n] for n in np.flatnonzero(self.surface.tree.query(at)[0] <= reach)]
        return [(i, d) for i in sorted(near) if (d := self.depth(items[i])) > 0]

    def clear(self, items, ground=None):
        """`items` with every one in the lane moved straight off it, or dropped where that takes
        more than MOST_PUSHED or it stands under the road, and [(old row, new row or None)].
        Parts at one spot (a lamp and its glass) move as one. `ground(x, y)` m keeps a moved
        thing at its height over the land; things on the raised trail keep their own."""
        spots = collections.defaultdict(list)
        for i, item in enumerate(items):
            spots[(item[0], *item[2:6])].append(i)
        bad = {i for i, _ in self.overlaps(items)}
        new, changes = list(items), []
        for members in spots.values():
            if not bad.intersection(members):
                continue
            rows = self._moved([items[i] for i in members], ground)
            for n, i in enumerate(members):
                new[i] = None if rows is None else rows[n]
                changes.append((items[i], new[i]))
        return [r for r in new if r is not None], changes

    def _moved(self, rows, ground):
        x, y, z = (v / 100 for v in rows[0][2:5])
        _, i = self.surface.tree.query([x, y])
        rx, ry, rz = self.surface.xyz[i]
        if z < rz - BURIED:
            return None
        away = np.array([x - rx, y - ry])
        if np.linalg.norm(away) < 0.05:
            return None
        away /= np.linalg.norm(away)
        pushed = 0.0
        moved = rows
        while True:
            worst = max(self.depth(r) for r in moved)
            if worst == 0:
                return moved
            pushed += worst + 0.05
            if pushed > MOST_PUSHED:
                return None
            nx, ny = x + away[0] * pushed, y + away[1] * pushed
            rise = 0.0
            if ground and not rows[0][0].startswith("Deck"):
                rise = float(ground(nx, ny)) - float(ground(x, y))
            to = [round(float(v) * 100, 1) for v in (nx, ny, z + rise)]
            moved = [[*r[:2], *to, *r[5:]] for r in rows]

    def stems(self, trees):
        """The trees.json stems [name, x, y, z (cm), yaw, scale] whose trunk is in the lane."""
        if not trees:
            return []
        at = np.array([t[1:4] for t in trees], float) / 100
        radius = TRUNK * np.array([t[5] for t in trees], float)
        d, i = self.surface.tree.query(at[:, :2])
        level = np.abs(at[:, 2] - self.surface.xyz[i, 2]) < HIGH + 1.0
        return [
            trees[n] for n in np.flatnonzero((d < self.surface.half[i] + MARGIN + radius) & level)
        ]


def load(src):
    """(features dict, Check) for a world's generated files."""
    with open(f"{src}/features.json") as f:
        features = json.load(f)
    return features, Check(Surface.load(src), Shapes(src, features["meshes"]))


def summary(items, hits):
    by = collections.defaultdict(list)
    for i, depth in hits:
        by[(items[i][0], items[i][1].split("/")[-1])].append((depth, items[i]))
    lines = []
    for (group, mesh), found in sorted(by.items(), key=lambda kv: -len(kv[1])):
        depth, row = max(found, key=lambda f: f[0])
        where = [round(v / 100, 1) for v in row[2:5]]
        lines.append(f"  {group} {mesh}: {len(found)}, deepest {depth:.2f} m at {where}")
    return "\n".join(lines)


# ---------------------------------------------------------------------------------------------
# road_shapes.json.

CROWN = re.compile(r"leaf|leaves|needle|twig", re.I)
TRUNKS = re.compile(r"trunk|bark", re.I)


def shape_of(sections):
    """Up to SUPPORTS extreme points (m) of a mesh's solid part, from [(material, vertices (m),
    triangles)]; for a tree (bark and leaves), of its trunk alone."""
    tree = any(CROWN.search(m) for m, _, _ in sections) and any(
        TRUNKS.search(m) for m, _, _ in sections
    )
    if tree:
        sections = [s for s in sections if TRUNKS.search(s[0])]
    parts = [v[np.unique(t)] for _, v, t in sections if len(t)]  # a hull needs corners only
    if not parts:
        return []
    q = np.vstack(parts)
    if tree:
        low = q[q[:, 2] < q[:, 2].min() + 1.0]
        foot = np.median(low[:, :2], 0)
        radius = np.percentile(np.linalg.norm(low[:, :2] - foot, axis=1), 75)
        q = q[np.linalg.norm(q[:, :2] - foot, axis=1) < radius + 0.35]
    k = np.arange(SUPPORTS) + 0.5
    up = 1 - 2 * k / SUPPORTS
    turn = k * math.pi * (3 - math.sqrt(5))
    ways = np.column_stack(
        [np.sqrt(1 - up**2) * np.cos(turn), np.sqrt(1 - up**2) * np.sin(turn), up]
    )
    return np.round(q[np.unique(np.argmax(q @ ways.T, axis=0))], 2).tolist()


def probe_shapes(probe, keys):
    """{path: shape_of} for the library meshes `keys` found in road_probe.py's dump."""
    with open(f"{probe}/index.json") as f:
        meshes = {p.split(".")[0]: m for p, m in json.load(f)["meshes"].items()}
    out = {}
    for key in sorted(keys):
        if key not in meshes or soft(key):
            continue
        m = meshes[key]
        raw = Path(probe, m["file"]).read_bytes()
        at, sections = 0, []
        for s in m["sections"]:
            v = np.frombuffer(raw, "<f4", s["nv"] * 5, at).reshape(-1, 5)[:, :3] / 100
            at += s["nv"] * 20
            t = np.frombuffer(raw, "<i4", s["nt"], at).reshape(-1, 3)
            at += s["nt"] * 4
            sections.append((s["material"], v.astype(float), t))
        out[key] = shape_of(sections)
    return out


def main(argv):
    if argv[0] == "shapes":
        with open(f"{argv[2]}/features.json") as f:
            meshes = json.load(f)["meshes"]
        shapes = probe_shapes(argv[1], {v for v in meshes.values() if not v.startswith("gltf:")})
        lines = [
            f"{json.dumps(k)}:{json.dumps(v, separators=(',', ':'))}" for k, v in shapes.items()
        ]
        SHAPES_FILE.write_text("{\n" + ",\n".join(lines) + "\n}\n")
        print(f"{SHAPES_FILE}: {len(shapes)} meshes")
        return 0
    features, check = load(argv[1])
    hits = check.overlaps(features["items"])
    with open(f"{argv[1]}/trees.json") as f:
        stems = check.stems(json.load(f))
    print(f"{len(hits)} of {len(features['items'])} items and {len(stems)} tree trunks in the lane")
    print(summary(features["items"], hits))
    for path in sorted(check.shapes.unknown):
        print(f"  not checked, no shape: {path}")
    return 1 if hits or stems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
