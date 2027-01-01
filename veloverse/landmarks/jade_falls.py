"""The 92 m Inner Sound waterfall at true scale: rock, water and talus. See jade_falls.md.

python3 landmarks/jade_falls.py OUT WORLD_GEN

Coordinates are plan metres from the plunge pool: x east, y south, z up from the pool surface.
Meshes are written as Unreal expects them, so they place at the pool with no turn and no scale.
"""

import json
import struct
import sys
from itertools import pairwise
from pathlib import Path

import numpy as np
from scipy import ndimage as nd
from scipy.interpolate import RegularGridInterpolator
from scipy.spatial import cKDTree

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from v2_1 import falls

LIP = falls.LIP
ROAD_CLEAR = 6.0  # metres from a road's centre line to the nearest rock
CELL = 0.5  # metres, the grid that finds the outermost rock
Z0, Z1 = -14.0, 104.0
GRANITE, BOULDER = "granite_cliff_rivav", "nordic_beach_boulder_venjcjyqx"
FLOW = np.array([0.443, 0.896])  # the river's heading at the lip
ACROSS = np.array([0.896, -0.443])


def smooth(t):
    t = np.clip(t, 0, 1)
    return t * t * (3 - 2 * t)


def unit(v):
    return v / np.maximum(np.linalg.norm(v, axis=-1, keepdims=True), 1e-9)


class Noise:
    """Smooth periodic noise in any number of dimensions, about -1..1."""

    def __init__(self, seed):
        cube = np.random.default_rng(seed).standard_normal((48, 48, 48))
        self.cube = nd.gaussian_filter(cube, 0.8, mode="wrap")
        self.cube /= self.cube.std() * 2

    def __call__(self, x, y, z=0.0, size=10.0):
        p = np.broadcast_arrays(x, y, z)
        at = [np.asarray(q, float) / size * 2 for q in p]
        return nd.map_coordinates(self.cube, at, order=1, mode="grid-wrap")


class Site:
    def __init__(self, source):
        size = json.loads((source / "info.json").read_text())
        n, step = size["size"], size["spacing"] / 100
        height = np.fromfile(source / "height.r16", "<u2").reshape(n, n)
        jade = json.loads((source / "jade.json").read_text())["samples"]
        river = np.array(jade)
        self.pool = river[np.argmin(np.diff(river[:, 2])) + 1, :3]
        axis = (np.arange(n) - (n - 1) / 2) * step
        i, j = (np.flatnonzero(abs(axis - c) < 420) for c in self.pool[:2])
        land = (height[np.ix_(j, i)].astype(float) - 32768) * 0.04 - self.pool[2]
        self.land = RegularGridInterpolator(
            (axis[j] - self.pool[1], axis[i] - self.pool[0]), land, bounds_error=False
        )
        routes = json.loads((source / "ride_routes.json").read_text())["network"]
        roads = np.vstack([np.array(r["xyz"])[:, :3] for r in routes["roads"] + routes["turns"]])
        roads = roads - self.pool
        self.roads = roads[np.hypot(*roads[:, :2].T) < 400]
        self.wall = falls.cliff()
        self.tree = cKDTree(self.wall[:, :2])
        self.lip = -FLOW * falls.SETBACK
        self.lip_u = float(self.tree.query(self.lip)[1])
        foot, out = self.wall[:, :2], self.wall[:, 3:]
        behind = foot - out * (np.maximum(self.wall[:, 2], 0) + 6)[:, None]
        rim = nd.gaussian_filter1d(self.ground(behind), 2.0) + 0.5
        u = np.arange(len(rim))
        bank = abs(u - self.lip_u)
        notch = LIP - 0.7 + np.maximum(bank - 4.2, 0) * 0.9
        rim = np.where(bank < 16, np.maximum(rim, np.minimum(notch, LIP + 2.2)), rim)
        self.rim = np.minimum(rim, notch + np.maximum(bank - 9, 0) * 2)
        self.reach = cKDTree(self.roads[:, :2]).query(foot)[0] - ROAD_CLEAR
        self.toe = self.ground(foot + out * 2)

    def ground(self, xy):
        return self.land(np.asarray(xy)[..., ::-1])

    def at(self, u, d):
        """Plan point d metres out from the foot line at u metres along it."""
        u = np.clip(u, 0, len(self.wall) - 1.001)
        k = u.astype(int)
        t = (u - k)[..., None]
        row = self.wall[k] * (1 - t) + self.wall[k + 1] * t
        return row[..., :2] + unit(row[..., 3:]) * d[..., None]

    def along(self, values, u):
        return np.interp(u, np.arange(len(values)), values)

    def local(self, xy):
        """Inverse of at(): u and d of plan points near the wall."""
        _, k = self.tree.query(xy)
        off = xy - self.wall[k, :2]
        out = self.wall[k, 3:]
        side = off[:, 0] * out[:, 1] - off[:, 1] * out[:, 0]
        return k + np.clip(side, -0.5, 0.5), (off * out).sum(axis=1)


class Scan:
    def __init__(self, path):
        data = np.load(path)
        self.v, self.f = data["v"].astype(float), data["f"]
        corner = np.column_stack([self.f.ravel(), np.rint(data["uv"].reshape(-1, 2) * 16384)])
        _, first, back = np.unique(corner, axis=0, return_index=True, return_inverse=True)
        self.src = self.f.ravel()[first]  # the scan vertex behind each output vertex
        self.uv = data["uv"].reshape(-1, 2)[first].astype(float)
        self.uv[:, 1] = 1 - self.uv[:, 1]
        self.tri = back.reshape(-1, 3)
        edge = np.sort(self.f[:, [0, 1, 1, 2, 2, 0]].reshape(-1, 2), axis=1)
        edges, count = np.unique(edge, axis=0, return_counts=True)
        self.border = np.unique(edges[count == 1])


def normals(points, faces):
    a, b, c = (points[faces[:, i]] for i in range(3))
    cross = np.cross(b - a, c - a)
    out = np.zeros_like(points)
    for i in range(3):
        np.add.at(out, faces[:, i], cross)
    return unit(out)


class Soup:
    """Vertices and triangles of one material, gathered from many pieces."""

    def __init__(self):
        self.parts = []

    def add(self, points, normal, uv, colour, faces):
        self.parts.append((points, normal, uv, colour, faces))

    def merged(self):
        base = np.cumsum([0] + [len(p[0]) for p in self.parts])
        arrays = [np.vstack([p[k] for p in self.parts]) for k in range(4)]
        faces = np.vstack([p[4] + b for p, b in zip(self.parts, base, strict=False)])
        return [*arrays, faces]


def keep(mesh, mask):
    points, normal, uv, colour, faces = mesh
    faces = faces[mask]
    used, index = np.unique(faces, return_inverse=True)
    return [points[used], normal[used], uv[used], colour[used], index.reshape(-1, 3)]


def write(path, parts):
    """A binary glTF. parts: {material: (points m, normals, uv, rgba, faces wound outward)}."""
    blob, views, accessors, prims = bytearray(), [], [], []

    def add(data, kind, component, target, bounds=False):
        raw = data.tobytes()
        views.append(
            dict(buffer=0, byteOffset=len(blob), byteLength=len(raw), target=target),
        )
        blob.extend(raw + b"\0" * (-len(raw) % 4))
        item = dict(bufferView=len(views) - 1, componentType=component, count=len(data), type=kind)
        if kind == "SCALAR":
            item["count"] = data.size
        if bounds:
            item["min"], item["max"] = data.min(0).tolist(), data.max(0).tolist()
        accessors.append(item)
        return len(accessors) - 1

    for k, (points, normal, uv, colour, faces) in enumerate(parts.values()):
        swap = [0, 2, 1]  # Unreal (x, y, z) is glTF (x, z, y)
        prims.append(
            dict(
                attributes=dict(
                    POSITION=add(points[:, swap].astype("<f4"), "VEC3", 5126, 34962, True),
                    NORMAL=add(unit(normal)[:, swap].astype("<f4"), "VEC3", 5126, 34962),
                    TEXCOORD_0=add(uv.astype("<f4"), "VEC2", 5126, 34962),
                    COLOR_0=add(np.clip(colour, 0, 1).astype("<f4"), "VEC4", 5126, 34962),
                ),
                indices=add(faces[:, ::-1].astype("<u4"), "SCALAR", 5125, 34963),
                material=k,
            )
        )
    doc = dict(
        asset=dict(version="2.0", generator="veloverse jade_falls"),
        scene=0,
        scenes=[dict(nodes=[0])],
        nodes=[dict(mesh=0, name=path.stem)],
        meshes=[dict(name=path.stem, primitives=prims)],
        materials=[dict(name=n, doubleSided=True) for n in parts],
        buffers=[dict(byteLength=len(blob))],
        bufferViews=views,
        accessors=accessors,
    )
    head = json.dumps(doc, separators=(",", ":")).encode()
    head += b" " * (-len(head) % 4)
    total = 28 + len(head) + len(blob)
    path.write_bytes(
        struct.pack("<4sII", b"glTF", 2, total)
        + struct.pack("<I4s", len(head), b"JSON")
        + head
        + struct.pack("<I4s", len(blob), b"BIN\0")
        + blob
    )


class Rock:
    def __init__(self, site, scans, seed=1483):
        self.site, self.rng, self.noise = site, np.random.default_rng(seed), Noise(seed)
        self.granite, self.boulder = (Scan(scans / f"{n}.npz") for n in (GRANITE, BOULDER))
        self.length = len(site.wall) - 1

    def face(self, u, z):
        """How far out the cliff's own mass stands, before the scans' relief."""
        s = self.site
        batter = np.maximum(s.along(s.wall[:, 2], u), 0)
        rim = np.maximum(s.along(s.rim, u), 12)
        wander = self.noise(u, 0, 3.0, size=60) * 7
        t = np.clip(z / rim, 0, 1)
        # Three benches step back toward the rim; the risers between them stand near vertical.
        steps = np.array([0.17, 0.42, 0.68])
        stair = sum(smooth((t * rim - wander - c * rim) / 3.5) for c in steps) / 3
        d = -batter * (0.25 * t + 0.75 * stair) - 1.2
        d = d + self.noise(u, z * 0.3, 11.0, size=34) * 2.3 + self.noise(u, z, 5.0, size=15) * 0.9
        # Behind the fall: a hollow under the lip, and the two ledges that break the water.
        v = u - s.lip_u
        d -= 2.2 * smooth((15 - abs(v)) / 8) * smooth((z - 40) / 10) * smooth((LIP - 8 - z) / 9)
        d += 1.2 * smooth((7 - abs(v)) / 4) * smooth((z - LIP + 9) / 6)
        for at, width, top, out, deep in LEDGES:
            under = smooth((top - z) / 1.6) * np.exp(-np.maximum(top - z, 0) / deep)
            d += out * under * np.exp(-(((v - at) / width) ** 2))
        # Both ends turn back into the hill.
        for end in (u, self.length - u):
            d -= 9 * smooth((14 - end) / 14) ** 1.5
        return d

    def place(self, u0, z0, size, mirror, roll, depth=0.0):
        """One scan panel, bent round the wall and rolled back over the rim."""
        s, scan = self.site, self.granite
        v = scan.v - [1.85, 1.0, 6.2]
        flat = scan.v[:, [0, 2]]
        edge = cKDTree(flat[scan.border]).query(flat)[0] * size
        c, sn = np.cos(roll), np.sin(roll)
        x = (v[:, 0] * c - v[:, 2] * sn) * size * mirror
        z = (v[:, 0] * sn + v[:, 2] * c) * size + z0
        relief = -v[:, 1] * size
        u = u0 + x
        d = self.face(u, z) + relief * 0.85 + depth
        d -= 5.5 * (1 - smooth(edge / 3.2)) ** 1.5  # the sheet's border sinks into the mass
        # Never closer to a road than its verge.
        room = s.along(s.reach, np.clip(u, 0, self.length)) - 0.5
        d = room - np.logaddexp(0, (room - d) / 0.6) * 0.6
        # Over the rim the sheet lies down on the land behind.
        rim = s.along(s.rim, u) + self.noise(u, 9.0, 0.0, size=9) * 0.5
        over = z - rim
        t = smooth(over / 2.5)
        lid = rim + (relief * 0.25 - 0.3) * smooth((abs(u - s.lip_u) - 3) / 5) + 0.25
        z = np.where(over > 0, rim * (1 - t) + lid * t + np.minimum(over, 1.0) * (1 - t), z)
        d = np.where(over > 0, d - over * (0.35 + 0.65 * t), d)
        xy = s.at(u, d)
        points = np.column_stack([xy, z])
        faces = scan.f if mirror > 0 else scan.f[:, ::-1]
        tri = scan.tri if mirror > 0 else scan.tri[:, ::-1]
        # The scan faces -Y and plan y runs south, so the winding is outward as it stands.
        ok = (u[faces] > -1).all(1) & (u[faces] < self.length + 1).all(1)
        ok &= (over[faces] < 11).all(1)
        ok &= (z[faces] > s.ground(xy)[faces] - 1.5).any(1) | ~np.isfinite(xy[faces]).all((1, 2))
        return dict(points=points, faces=faces, tri=tri, ok=ok, u=u, d=d, z=z, over=over, scan=scan)

    def panels(self):
        """Rows of overlapping panels from the toe to the rim."""
        rng, s, out = self.rng, self.site, []
        row, z = 0, -2.0
        while z < LIP + 12:
            u = rng.uniform(-4, 12) + (row % 2) * 9
            while u < self.length + 6:
                size = rng.uniform(1.0, 1.5)
                k = np.clip(u, 0, self.length)
                toe, rim = s.along(s.toe, k), s.along(s.rim, k)
                if z > toe - 10 and z < rim + 9:
                    jitter = rng.uniform(-3, 3)
                    roll = np.radians(rng.uniform(-5, 5))
                    out.append(
                        self.place(
                            u, z + jitter, size, rng.choice([-1, 1]), roll, rng.uniform(-1.2, 0.8)
                        )
                    )
                u += rng.uniform(13, 17) * size
            z += 12.5
            row += 1
        return out

    def outermost(self, panels):
        """Grid of the outermost rock: metres out from the foot line, by u and z."""
        shape = (round(self.length / CELL) + 1, round((Z1 - Z0) / CELL) + 1)
        grid = np.full(shape, -40.0)
        for p in panels:
            tri = p["faces"][p["ok"]]
            for w in (
                (1, 0, 0),
                (0, 1, 0),
                (0, 0, 1),
                (0.34, 0.33, 0.33),
                (0.5, 0.5, 0),
                (0, 0.5, 0.5),
            ):
                u, d, z = (sum(a * p[k][tri[:, i]] for i, a in enumerate(w)) for k in "udz")
                i = np.rint(u / CELL).astype(int)
                j = np.rint((z - Z0) / CELL).astype(int)
                good = (i >= 0) & (i < shape[0]) & (j >= 0) & (j < shape[1])
                np.maximum.at(grid, (i[good], j[good]), d[good])
        self.holes = grid < -39
        return np.where(self.holes, nd.grey_dilation(grid, 5), grid)

    def colour(self, points, normal, u, d, z):
        """Red wet, green moss, blue the light that reaches a hollow, alpha a slow tone."""
        s, noise = self.site, self.noise
        v = u - s.lip_u
        i = np.clip(u / CELL, 0, self.grid.shape[0] - 1)
        j = np.clip((z - Z0) / CELL, 0, self.grid.shape[1] - 1)
        light = np.zeros(len(u))
        for radius, share in ((3, 0.45), (9, 0.55)):
            level = nd.map_coordinates(self.blur[radius], [i, j], order=1)
            light += share * smooth(1 - (level - d - 0.3) / (radius * 0.55))
        streak = noise(u * 5, z * 0.22, 2.0, size=10) + 0.6 * noise(u * 13, z * 0.4, 4.0, size=10)
        fall = smooth((z + 4) / LIP)
        spray = 1 - smooth((abs(v) - 5 - 12 * (1 - fall) + streak * 4) / 7)
        seep = smooth((noise(u, 0.0, 21.0, size=26) + 0.55 * streak - 0.42) / 0.22)
        seep = seep * smooth((s.along(s.rim, u) - z + 2) / 8)
        pool = smooth((9 - z + streak * 3) / 6) * smooth((34 - np.hypot(*points[:, :2].T)) / 9)
        wet = np.maximum(np.maximum(spray, pool), seep * 0.85)
        damp = np.maximum(smooth((34 - abs(v)) / 22), wet * 0.6)
        moss = smooth((normal[:, 2] * 1.3 + 0.55 * noise(*points.T, size=5) - 0.35) / 0.5) * (
            0.35 + 0.65 * damp
        )
        moss = np.maximum(moss, 0.55 * damp * smooth(noise(*points.T, size=7) * 2 - 0.5))
        moss *= smooth((abs(v) - 3) / 4) * 0.5 + 0.5
        tone = 0.5 + 0.5 * noise(u, z * 1.8, 30.0, size=42)
        return np.column_stack([wet, moss, 0.25 + 0.75 * np.clip(light, 0, 1), tone])

    def build(self):
        panels = self.panels()
        self.grid = self.outermost(panels)
        self.blur = {r: nd.gaussian_filter(self.grid, r / CELL / 2) for r in (3, 9)}
        soup, where = Soup(), []
        for p in panels:
            scan, tri = p["scan"], p["faces"]
            i = np.clip(np.rint(p["u"] / CELL).astype(int), 0, self.grid.shape[0] - 1)
            j = np.clip(np.rint((p["z"] - Z0) / CELL).astype(int), 0, self.grid.shape[1] - 1)
            front = nd.grey_erosion(self.grid, 5)[i, j]
            buried = (p["d"] < front - 1.2)[tri].all(1) & (p["over"] < 0)[tri].all(1)
            ok = p["ok"] & ~buried
            normal = normals(p["points"], tri)
            src = scan.src
            colour = self.colour(p["points"], normal, p["u"], p["d"], p["z"])
            mesh = [p["points"][src], normal[src], scan.uv, colour[src], p["tri"]]
            mesh = keep(mesh, ok)
            if len(mesh[4]):
                soup.add(*mesh)
                where.append(np.full(len(mesh[4]), 0))
        return soup.merged()

    def stones(self):
        """Talus on the toe, blocks round the pool and broken rock on the ledges."""
        s, rng, scan = self.site, self.rng, self.boulder
        spots = []
        for _ in range(520):  # talus, biggest at the bottom of the heap
            u = rng.uniform(4, self.length - 4)
            d = abs(rng.normal(0, 3.4)) - 0.5
            spots.append((*s.at(np.array([u]), np.array([d]))[0], rng.lognormal(-0.45, 0.5), 0.3))
        for a in rng.uniform(0, 2 * np.pi, 70):  # the pool's rim
            r = rng.uniform(8.5, 13)
            spots.append((r * np.cos(a), r * np.sin(a), rng.lognormal(-0.35, 0.45), 0.4))
        for _ in range(26):  # blocks that stand in the pool and its outflow
            a = rng.uniform(0, 2 * np.pi)
            r = rng.uniform(4, 9)
            spots.append((r * np.cos(a), r * np.sin(a), rng.lognormal(-0.5, 0.3), 0.5))
        for y in rng.uniform(12, 75, 90):  # both banks of the outflow
            side = rng.choice([-1, 1]) * rng.uniform(6.5, 10.5)
            spots.append((y * 0.56 + side, y, rng.lognormal(-0.55, 0.45), 0.35))
        soup = Soup()
        gap = cKDTree(s.roads[:, :2])
        for x, y, size, sink in spots:
            size = min(size, 2.1)
            if gap.query([x, y])[0] < ROAD_CLEAR + 2.6 * size:
                continue
            down = FLOW @ [x, y]
            if down > 0 and abs(ACROSS @ [x, y]) < 2.5 and size > 0.5:
                continue  # leave the outflow's middle open
            ground = float(s.ground([[x, y]])[0])
            if not np.isfinite(ground) or ground > 24:
                continue
            soup.add(*self.stone(scan, (x, y, ground), size, sink))
        for at, width, top, out, _ in LEDGES:
            for _ in range(7):
                u = s.lip_u + at + rng.uniform(-1, 1) * width * 0.9
                i = int(np.clip(u / CELL, 0, self.grid.shape[0] - 1))
                j = int((top - 1.5 - Z0) / CELL)
                d = self.grid[i, j] - rng.uniform(0.3, out * 0.55)
                x, y = s.at(np.array([u]), np.array([d]))[0]
                soup.add(*self.stone(scan, (x, y, top - 1.0), rng.uniform(0.45, 0.9), 0.35, wet=1))
        return soup.merged()

    def stone(self, scan, at, size, sink, wet=None):
        rng = self.rng
        yaw, pitch, roll = rng.uniform(0, 2 * np.pi), rng.uniform(-0.3, 0.3), rng.uniform(-0.3, 0.3)
        v = scan.v * size * [rng.choice([-1, 1]), 1, 1]
        flip = np.sign(v[0, 0]) != np.sign(scan.v[0, 0])
        c, sn = np.cos(roll), np.sin(roll)
        v = v @ np.array([[1, 0, 0], [0, c, sn], [0, -sn, c]])
        c, sn = np.cos(pitch), np.sin(pitch)
        v = v @ np.array([[c, 0, -sn], [0, 1, 0], [sn, 0, c]])
        c, sn = np.cos(yaw), np.sin(yaw)
        v = v @ np.array([[c, sn, 0], [-sn, c, 0], [0, 0, 1]])
        v[:, 2] -= v[:, 2].min() + np.ptp(v[:, 2]) * sink
        height = v[:, 2] / max(np.ptp(v[:, 2]), 1e-6)
        v += at
        faces = scan.f[:, ::-1] if flip else scan.f
        tri = scan.tri[:, ::-1] if flip else scan.tri
        n = normals(v, faces)
        near = np.hypot(*v[:, :2].T)
        damp = smooth((26 - near) / 14) if wet is None else np.full(len(v), float(wet))
        splash = np.maximum(damp, smooth((1.0 - v[:, 2]) / 0.8))
        moss = smooth((n[:, 2] + self.noise(*v.T, size=2.5) * 0.7 - 0.45) / 0.4) * (
            0.3 + damp * 0.5
        )
        tone = np.full(len(v), rng.uniform(0.2, 0.8))
        light = 0.45 + 0.55 * smooth(height * 2.5)
        colour = np.column_stack([splash, moss, light, tone])
        src = scan.src
        return v[src], n[src], scan.uv, colour[src], tri


# Ledges that break the fall: metres across from the lip, half-width, top, reach, depth below.
LEDGES = (
    (-5.5, 4.5, 60.0, 5.2, 13.0),
    (5.0, 5.5, 31.0, 5.0, 12.0),
    (-9.0, 4.0, 22.0, 4.0, 12.0),
)


class Water:
    G = 9.81

    def __init__(self, site, rock, seed=92):
        self.site, self.rock = site, rock
        self.rng, self.noise = np.random.default_rng(seed), Noise(seed)
        self.hard = nd.gaussian_filter(nd.grey_dilation(rock.grid, 3), 0.8)

    def drop(self, across, speed, lift=0.35, z=LIP, start=None, dt=0.05):
        """One thread of water: ballistic, slowed and thrown outward wherever it meets rock."""
        s = self.site
        p = np.zeros((1, 3))
        p[0, :2] = s.lip + ACROSS * across if start is None else start
        p[0, 2] = z
        v = np.array([*(FLOW * speed), 0.0])
        path, hits, age = [(*p[0], 0.0, 0.0)], 0.0, 0.0
        while p[0, 2] > -0.3 and age < 12:
            drag = 1 - 0.012 * dt * np.linalg.norm(v)
            v = v * drag
            v[2] -= self.G * dt
            p[0] += v * dt
            u, d = s.local(p[:, :2])
            i, j = u / CELL, (p[:, 2] - Z0) / CELL
            rock = nd.map_coordinates(self.hard, [i, j], order=1, mode="nearest")[0] + lift
            if d[0] < rock:
                k = int(np.clip(u[0], 0, len(s.wall) - 1))
                out = s.wall[k, 3:]
                push = min(rock - d[0], 0.9)
                p[0, :2] += out * push
                inward = v[:2] @ out
                v[:2] += out * max(-inward, 0)
                if push > 0.25:  # a ledge, not a graze
                    v[2] *= 0.35
                    v[:2] += out * 1.6 + ACROSS * self.rng.normal(0, 0.5)
                    hits = 1.0
                else:
                    v[2] *= 0.93
            hits *= 0.985
            age += dt
            path.append((*p[0], age, hits))
        return np.array(path)

    def sheet(self, threads, density, flow=1.0, u0=0.0):
        """A ribbon through neighbouring threads, torn where they part."""
        steps = max(len(t) for t in threads)
        pick = np.linspace(0, 1, min(110, steps))
        rows = []
        for t in threads:
            at = pick * (len(t) - 1)
            rows.append(np.column_stack([np.interp(at, np.arange(len(t)), c) for c in t.T]))
        grid = np.array(rows)  # thread, step, (x y z age hits)
        grid[..., :3] = nd.gaussian_filter1d(grid[..., :3], 0.7, axis=0, mode="nearest")
        n, m = grid.shape[:2]
        points = grid[..., :3].reshape(-1, 3)
        gap = np.linalg.norm(np.diff(grid[..., :3], axis=0), axis=-1)
        torn = np.pad(gap, ((1, 0), (0, 0)), "edge") + np.pad(gap, ((0, 1), (0, 0)), "edge")
        start = np.maximum(gap[:, :4].mean(), 0.1) * 2
        age = grid[..., 3]
        side = np.linspace(0, 1, n)[:, None]
        edge = smooth(np.minimum(side, 1 - side) * 5)
        thick = density * (0.18 + 0.82 * edge)
        thick = thick * np.clip(start / torn, 0.35, 1.0) ** 0.5 * (1 - 0.055 * age)
        thick = thick + 0.16 * grid[..., 4]  # impact whips the water white
        ids = np.arange(n * m).reshape(n, m)
        a, b, c, d = ids[:-1, :-1], ids[1:, :-1], ids[1:, 1:], ids[:-1, 1:]
        faces = np.stack([a, d, c, a, c, b], -1).reshape(-1, 3)
        wide = np.maximum(gap[:, :-1], gap[:, 1:]).reshape(-1) < 2.6
        faces = faces[np.repeat(wide, 2)]
        normal = normals(points, faces)
        normal = np.where((normal[:, :2] @ FLOW)[:, None] < 0, -normal, normal)
        across = np.cumsum(np.pad(gap[:, :6].mean(1), (1, 0)))[:, None]
        uv = np.stack([np.broadcast_to(u0 + across / 6.0, age.shape), age * flow / 1.5], -1)
        colour = np.stack([thick, grid[..., 4], edge * np.ones_like(age), np.ones_like(age)], -1)
        return points, normal, uv.reshape(-1, 2), colour.reshape(-1, 4), faces

    def build(self):
        rng, s, soup = self.rng, self.site, Soup()

        def swell(x, k):
            return self.noise(x, k * 7.0, 1.0, size=3.0)

        for layer, (half, mean, density, lift) in enumerate(
            [(4.2, 2.3, 0.86, 0.45), (3.9, 2.7, 0.62, 0.8), (4.6, 1.5, 0.52, 0.3)]
        ):
            across = np.linspace(-half, half, 34)
            edge = 1 - (abs(across) / half) ** 3
            speed = mean * (0.55 + 0.45 * edge) + 0.35 * swell(across, layer)
            threads = [self.drop(a, v, lift) for a, v in zip(across, speed, strict=True)]
            soup.add(*self.sheet(threads, density, u0=layer * 0.37))
        # Side trickles slide down the wet wall on either hand.
        for at, width, density in [
            (-13, 1.1, 0.42),
            (-8.5, 1.5, 0.5),
            (8.5, 1.3, 0.5),
            (12.5, 0.9, 0.4),
            (17, 0.8, 0.34),
        ]:
            u = s.lip_u + at
            top = float(s.along(s.rim, u)) - 0.2
            us = np.linspace(u - width, u + width, 7)
            j = int((top - 1.5 - Z0) / CELL)
            ds = np.array([self.hard[int(k / CELL), j] + 0.2 for k in us])
            starts = s.at(us, ds)
            threads = [self.drop(0, 0.15, 0.22, top, xy) for xy in starts]
            soup.add(*self.sheet(threads, density, flow=0.8, u0=rng.uniform(0, 1)))
        return soup.merged()

    def feeder(self):
        """The river's last metres, over the lip's own channel to the edge."""
        n = 26
        back = np.linspace(falls.FEEDER + 3, falls.SETBACK - 0.5, n)
        side = np.linspace(-4.5, 4.5, 13)
        centre = -FLOW[None] * back[:, None]
        points = centre[:, None] + ACROSS[None, None] * side[None, :, None]
        z = LIP + 0.03 + 0.0047 * (back - falls.SETBACK)
        z = z - 0.25 * smooth((falls.SETBACK + 2.5 - back) / 3)
        z = z[:, None] + 0.05 * self.noise(points[..., 0], points[..., 1], 0, size=2.0)
        points = np.concatenate([points, z[..., None]], -1).reshape(-1, 3)
        ids = np.arange(n * 13).reshape(n, 13)
        a, b, c, d = ids[:-1, :-1], ids[1:, :-1], ids[1:, 1:], ids[:-1, 1:]
        faces = np.stack([a, d, c, a, c, b], -1).reshape(-1, 3)
        normal = normals(points, faces)
        if normal[:, 2].mean() < 0:
            normal, faces = -normal, faces[:, ::-1]
        run = (falls.FEEDER + 3 - back)[:, None]
        foam = smooth((run - 5) / 8) * 0.55 + 0.15
        uv = np.stack(np.broadcast_arrays(points.reshape(n, 13, 3)[..., 0] / 6, run / 4), -1)
        colour = np.stack(np.broadcast_arrays(foam, 1.0, 1.0, 1.0 + run * 0), -1)
        colour = np.broadcast_to(colour, (n, 13, 4)).reshape(-1, 4)
        return points, normal, uv.reshape(-1, 2), colour, faces

    def pool(self, landings):
        """Churned water: opaque at the plunge, thinning onto the river ribbon downstream."""
        r = np.linspace(0, 1, 22) ** 0.9
        a = np.linspace(0, 2 * np.pi, 72, endpoint=False)
        x = FLOW[None, None] * (np.cos(a) * r[:, None] * np.where(np.cos(a) > 0, 30, 15))[..., None]
        wide = np.where(np.cos(a) > 0, 11.5 - 2.5 * np.cos(a), 12.5)
        xy = x + ACROSS[None, None] * (np.sin(a) * r[:, None] * wide)[..., None]
        flat = xy.reshape(-1, 2)
        hit = cKDTree(landings).query(flat, k=min(8, len(landings)))[0].mean(1)
        down = flat @ FLOW
        churn = smooth(1.15 - hit / 9)
        rough = self.noise(flat[:, 0], flat[:, 1], 0, size=2.2)
        z = 0.06 + churn * (0.22 + 0.16 * rough) - 0.004 * np.maximum(down, 0)
        foam = np.maximum(
            churn, 0.55 * smooth((26 - down) / 20) * smooth((9 - abs(flat @ ACROSS)) / 5)
        )
        cover = np.clip(1.15 - smooth((down - 6) / 22) * 1.15, 0, 1)
        cover = cover * smooth((1 - np.repeat(r, 72)) * 9 + (down < 4) * 1.0)
        points = np.column_stack([flat, z])
        ids = np.arange(len(flat)).reshape(22, 72)
        nxt = np.roll(ids, -1, axis=1)
        faces = np.stack([ids[:-1], ids[1:], nxt[1:], ids[:-1], nxt[1:], nxt[:-1]], -1).reshape(
            -1, 3
        )
        normal = normals(points, faces)
        if normal[:, 2].mean() < 0:
            normal, faces = -normal, faces[:, ::-1]
        uv = np.column_stack([flat @ ACROSS, -down]) / 9
        colour = np.column_stack([foam, churn, np.ones(len(flat)), cover])
        return points, normal, uv, colour, faces

    def mist(self, landings):
        """Soft cards: a bank of spray at the plunge, thinner ones on the ledges."""
        rng, s, soup = self.rng, self.site, Soup()
        centre = landings.mean(0)
        cards = [
            (*(centre + FLOW * 1.5), 5.5, 17, 13, 0.55),
            (*(centre + FLOW * 5), 4.5, 24, 11, 0.4),
        ]
        cards += [(*(centre - FLOW * 2.5), 11, 19, 24, 0.4)]
        for a in rng.uniform(-1, 1, 4):
            cards.append((*(centre + ACROSS * a * 8 + FLOW * rng.uniform(-2, 6)), 3.5, 12, 8, 0.36))
        for at, _, top, out, _ in LEDGES:
            xy = s.at(np.array([s.lip_u + at]), np.array([out + 1.0]))[0]
            cards.append((*xy, top + 1.5, 11, 10, 0.36))
        for x, y, z, w, h, strength in cards:
            for turn in (-0.5, 0.5):
                angle = np.arctan2(ACROSS[1], ACROSS[0]) + turn + rng.uniform(-0.15, 0.15)
                side = np.array([np.cos(angle), np.sin(angle), 0]) * w / 2
                mid = np.array([x, y, z])
                up = np.array([0, 0, h / 2])
                points = np.array(
                    [mid - side - up, mid + side - up, mid + side + up, mid - side + up]
                )
                n = np.tile([*FLOW, 0.6], (4, 1))
                shift = rng.uniform(0, 1)
                uv = np.array([[0, 1], [1, 1], [1, 0], [0, 0]], float)
                colour = np.tile([strength, shift, 1, 1], (4, 1))
                soup.add(points, n, uv, colour, np.array([[0, 1, 2], [0, 2, 3]]))
        return soup.merged()


def split(mesh, edges, site):
    """Cut a mesh into stretches of the wall, for culling and distance fields."""
    u = site.local(mesh[0][mesh[4]].mean(1)[:, :2])[0]
    return [keep(mesh, (u >= a) & (u < b)) for a, b in pairwise(edges)]


def check(site, granite, stones, water, pool):
    """What the placement and the ride rely on."""
    solid = np.vstack([granite[0], stones[0]])
    low = solid[solid[:, 2] < 30]
    gap = cKDTree(site.roads[:, :2]).query(low[:, :2])[0].min()
    landing = water[0][water[0][:, 2] < 1]
    return dict(
        nearest_rock_to_road_centre_m=round(float(gap), 2),
        top_m=round(float(granite[0][:, 2].max()), 2),
        drop_m=round(float(water[0][:, 2].max() - 0), 2),
        landing_centre_from_anchor_m=round(float(np.hypot(*landing[:, :2].mean(0))), 2),
        pool_level_m=round(float(np.median(pool[0][:, 2])), 3),
    )


def main(out, source):
    site = Site(source)
    rock = Rock(site, out / "scans")
    granite = rock.build()
    stones = rock.stones()
    water = Water(site, rock)
    cascade = water.build()
    ends = cascade[0][cascade[0][:, 2] < 0.6][:, :2]
    ends = ends[np.hypot(*ends.T) < 16]
    near = ends[abs(ends @ ACROSS) < 7]
    pool, mist, feeder = water.pool(near), water.mist(near), water.feeder()
    edges = [-1, 52, 92, 128, 172, 400]
    files = {}
    for k, (g, b) in enumerate(
        zip(split(granite, edges, site), split(stones, edges, site), strict=True)
    ):
        files[f"JadeRock{k + 1}"] = dict(JadeGranite=g, JadeBoulder=b)
    files["JadeWater"] = dict(JadeCascade=cascade)
    files["JadePool"] = dict(JadePool=pool, JadeRiver=feeder)
    files["JadeMist"] = dict(JadeMist=mist)
    stats = dict(checks=check(site, granite, stones, cascade, pool), meshes={})
    for name, parts in files.items():
        parts = {k: m for k, m in parts.items() if len(m[4])}
        write(out / f"{name}.glb", parts)
        points = np.vstack([m[0] for m in parts.values()])
        stats["meshes"][name] = dict(
            triangles={k: len(m[4]) for k, m in parts.items()},
            low=points.min(0).round(2).tolist(),
            high=points.max(0).round(2).tolist(),
        )
    stats["triangles"] = sum(sum(m["triangles"].values()) for m in stats["meshes"].values())
    above = rock.holes & (np.arange(rock.grid.shape[1]) * CELL + Z0 > 0)
    u = np.arange(rock.grid.shape[0]) * CELL
    z = np.arange(rock.grid.shape[1]) * CELL + Z0
    face = (z[None] > site.along(site.toe, u)[:, None]) & (
        z[None] < site.along(site.rim, u)[:, None]
    )
    stats["checks"]["uncovered_face_cells"] = int((above & face).sum())
    stats["checks"]["face_cells"] = int(face.sum())
    (out / "jade_stats.json").write_text(json.dumps(stats, indent=1) + "\n")
    print(json.dumps(stats, indent=1))


if __name__ == "__main__":
    main(Path(sys.argv[1]), Path(sys.argv[2]))
