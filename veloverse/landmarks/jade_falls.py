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

import numpy as np  # ty: ignore[unresolved-import]
from scipy import ndimage as nd  # ty: ignore[unresolved-import]
from scipy.interpolate import RegularGridInterpolator  # ty: ignore[unresolved-import]
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from v2_1 import falls  # ty: ignore[unresolved-import]

LIP = falls.LIP
ROAD_CLEAR = 6.0  # metres from a road's centre line to the nearest rock
CELL = 0.5  # metres, the grid that finds the outermost rock
Z0, Z1 = -14.0, 104.0
GRANITE, BOULDER = "granite_cliff_rivav", "tundra_boulder"
FLOW = np.array([0.443, 0.896])  # the river's heading at the lip
ACROSS = np.array([0.896, -0.443])


SPEED = 2.0  # m/s over the lip
# Ledges that break the fall: metres along the wall from the stream's middle, half-width, top,
# reach past the stream's middle, and how deep the buttress below each one is.
LEDGES = (
    (-4.6, 3.6, 61.0, 0.9, 16.0),
    (3.9, 3.8, 35.0, 1.0, 14.0),
    (-3.6, 3.6, 19.0, 0.7, 12.0),
)


DIP = 0.11  # slope of the bedding along the wall
BEDS = (24.0, 52.0, 74.0)  # the beds' ledges, metres up at the fall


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
        above = river[river[:, 2] > self.pool[2] + 80, :3] - self.pool
        above = np.vstack([above, [*(-FLOW * (falls.SETBACK - 3)), LIP]])
        self.river, self.level = cKDTree(above[:, :2]), above[:, 2]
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
        # A rib of rock holds the river in where it runs close behind the western rim.
        close = self.river.query(behind)[0] < 14
        rim = np.where(close & (bank > 7), np.maximum(rim, self.surface(behind) + 2.2), rim)
        rim = nd.gaussian_filter1d(rim, 1.5)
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

    def stream(self, z):
        """Where the middle of the free-falling water is at height z: u and metres out."""
        t = np.sqrt(2 * (LIP - z) / 9.81)
        u, d = self.local((self.lip + FLOW * SPEED * t)[None])
        return float(u[0]), float(d[0])

    def course(self, back):
        """The river's middle, back metres upstream of the pool."""
        mid = -FLOW * np.asarray(back)[..., None]
        nearest = self.river.data[self.river.query(mid)[1]]
        bend = ((nearest - mid) @ ACROSS) * smooth((np.asarray(back) - 15) / 7)
        return mid + ACROSS * bend[..., None]

    def surface(self, xy):
        """The river's own level at the nearest point of its course."""
        gap, k = self.river.query(xy, k=2)
        share = gap[..., ::-1] / np.maximum(gap.sum(-1, keepdims=True), 1e-6)
        return (self.level[k] * share).sum(-1)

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
        self.slabs = []  # for each bed: where a face starts, its offset, its turn, its cleft
        for _ in range(len(BEDS) + 1):
            at = np.cumsum(np.r_[self.rng.uniform(-12, 0), self.rng.uniform(13, 34, 30)])
            at = at[at < self.length + 40]
            n = len(at)
            deep = self.rng.choice([0.8, 2.4, 3.9], n)
            turn = self.rng.uniform(-0.16, 0.16, n)
            self.slabs.append(np.column_stack([at, self.rng.uniform(-2, 1.8, n), turn, deep]))

    def face(self, u, z):
        """How far out the cliff's own mass stands, before the scans' relief."""
        s = self.site
        batter = np.maximum(s.along(s.wall[:, 2], u), 0)
        rim = np.maximum(s.along(s.rim, u), 12)
        # One bedding runs through the whole cliff, dipping to the east; the ledges follow it.
        v = u - s.lip_u
        bed = z + DIP * v + self.noise(u, 0, 3.0, size=90) * 2.5
        t = np.clip(z / rim, 0, 1)
        level = np.array([bed - q for q in BEDS])
        stair = sum(smooth(q / 1.6) * w for q, w in zip(level, (0.3, 0.42, 0.28), strict=True))
        d = -batter * (0.3 * t + 0.7 * stair) - 1.2
        # Joints cut each bed into a few broad faces, every one at its own depth and angle.
        step = sum(
            self.joints(u + du, z, bed + dz)
            for du, dz in ((-1.1, -0.8), (-0.4, 0.3), (0.4, 0.8), (1.1, -0.3))
        )
        clear = smooth((abs(v) - 7) / 5)  # the water keeps the rock it breaks on
        d = d + step / 4 * clear
        # A shaded undercut beneath each ledge.
        d -= sum(1.7 * np.exp(-(((q + 2.2) / 1.5) ** 2)) for q in level) * clear
        d = d + self.noise(u, z * 0.3, 11.0, size=34) * 1.3 + self.noise(u, z, 5.0, size=15) * 0.5
        # Behind the fall: a hollow under the lip, and the two ledges that break the water.
        d -= 2.2 * smooth((15 - abs(v)) / 8) * smooth((z - 40) / 10) * smooth((LIP - 8 - z) / 9)
        d += 1.2 * smooth((7 - abs(v)) / 4) * smooth((z - LIP + 9) / 6)
        for at, width, top, out, deep in LEDGES:
            mid, reach = s.stream(top)
            under = smooth((top - z) / 1.6) * np.exp(-np.maximum(top - z, 0) / deep)
            shape = under * np.exp(-(((u - mid - at) / width) ** 4))
            d += np.maximum(reach + out - d, 0) * shape
        # A broken footing carries the wall down into the pool.
        d += 2.8 * smooth((16 - z) / 9) * smooth((26 - abs(v)) / 10)
        # Both ends turn back into the hill.
        for end in (u, self.length - u):
            d -= 9 * smooth((14 - end) / 14) ** 1.5
        return d

    def joints(self, u, z, bed):
        """How far the broad faces between joints stand out, less the clefts at their edges."""
        tier, out = sum((bed > q).astype(int) for q in BEDS), np.zeros(np.broadcast(u, z).shape)
        for k, slabs in enumerate(self.slabs):
            i = np.clip(np.searchsorted(slabs[:, 0], u, side="right") - 1, 0, len(slabs) - 2)
            left, right = slabs[i, 0], slabs[i + 1, 0]
            lean = self.noise(z * 0.5, k * 9.0, 2.0, size=20) * 1.2
            gap = np.minimum(abs(u - left + lean), abs(right - u - lean))
            face = slabs[i, 1] + (u - (left + right) / 2) * slabs[i, 2]
            out = np.where(tier == k, face - slabs[i, 3] * np.exp(-((gap / 1.9) ** 2)), out)
        return out

    def place(self, u0, z0, size, mirror, roll, depth=0.0, rough=0.85):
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
        d = self.face(u, z) + relief * rough + depth
        d -= 4.5 * (1 - smooth(edge / 1.9)) ** 1.5  # the sheet's border sinks into the mass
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
        bed = s.surface(xy) - 0.9 + np.maximum(s.river.query(xy)[0] - 4.4, 0) * 1.1
        z = np.where(z > LIP - 4, np.minimum(z, bed), z)  # the river keeps its channel
        points = np.column_stack([xy, z])
        # The scan faces -Y and the wall faces +d: that alone mirrors the sheet, so an unmirrored
        # panel is the one to turn. The game culls back faces; Blender hides the mistake.
        faces = scan.f[:, ::-1] if mirror > 0 else scan.f
        tri = scan.tri[:, ::-1] if mirror > 0 else scan.tri
        ok = (u[faces] > -1).all(1) & (u[faces] < self.length + 1).all(1)
        ok &= (over[faces] < 11).all(1)
        ok &= (z[faces] > s.ground(xy)[faces] - 1.5).any(1) | ~np.isfinite(xy[faces]).all((1, 2))
        return dict(points=points, faces=faces, tri=tri, ok=ok, u=u, d=d, z=z, over=over, scan=scan)

    def panels(self):
        """Broad sheets carry the big faces; smaller broken rock fills in between them."""
        rng, s, out = self.rng, self.site, []
        tilt = np.arctan(DIP)
        for low, size, step, rough, depth in (
            (4.0, 2.3, 17.0, 0.42, 0.5),
            (-2.0, 1.15, 12.5, 0.8, -1.5),
        ):
            row, z = 0, low
            while z < LIP + 12:
                u = rng.uniform(-4, 12) + (row % 2) * 9
                while u < self.length + 6:
                    big = size * np.exp(rng.normal(0, 0.24))
                    k = np.clip(u, 0, self.length)
                    toe, rim = s.along(s.toe, k), s.along(s.rim, k)
                    if z > toe - 10 and z < rim + 9:
                        roll = -tilt + np.radians(rng.normal(0, 4 if size > 2 else 9))
                        mirror = rng.choice([-1, 1])
                        shift = z + rng.uniform(-4, 4)
                        sink = depth + rng.uniform(-0.9, 0.7)
                        out.append(self.place(u, shift, big, mirror, roll, sink, rough))
                    u += rng.uniform(8, 11) * big
                z += step
                row += 1
        return out

    def exposed(self):
        """Grid cells of the face that stand clear of the ground in front and below the rim."""
        s = self.site
        u = np.arange(round(self.length / CELL) + 1) * CELL
        z = np.arange(round((Z1 - Z0) / CELL) + 1) * CELL + Z0
        uu, zz = np.meshgrid(u, z, indexing="ij")
        ground = s.ground(s.at(uu, self.face(uu, zz) + 1.0))
        return (zz > ground - 0.5) & (zz < s.along(s.rim, uu) - 0.5) & (uu > 12) & (uu < 228)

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
            light += share * smooth(1 - (level - d - 0.3) / (radius * 0.42))
        streak = noise(u * 5, z * 0.22, 2.0, size=10) + 0.6 * noise(u * 13, z * 0.4, 4.0, size=10)
        # Wet where the traced water runs, and wider below each place where it breaks.
        near = cKDTree(self.water[:, :3]).query(points)[0]
        fall = np.clip(1 - z / LIP, 0, 1)
        spray = smooth((3.5 + 6 * fall - near + streak * 2.5) / 3.5)
        seep = smooth((noise(u, 0.0, 21.0, size=26) + 0.55 * streak - 0.42) / 0.22)
        seep = seep * smooth((s.along(s.rim, u) - z + 2) / 8)
        pool = smooth((9 - z + streak * 3) / 6) * smooth((34 - np.hypot(*points[:, :2].T)) / 9)
        wet = np.maximum(np.maximum(spray, pool), seep * 0.85)
        damp = np.maximum(smooth((26 + 8 * fall - near) / 20), wet * 0.6)
        moss = smooth((normal[:, 2] * 1.3 + 0.55 * noise(*points.T, size=5) - 0.35) / 0.5) * (
            0.35 + 0.65 * damp
        )
        moss = np.maximum(moss, 0.55 * damp * smooth(noise(*points.T, size=7) * 2 - 0.5))
        moss *= smooth((abs(v) - 3) / 4) * 0.5 + 0.5
        tone = 0.5 + 0.5 * noise(u, z * 1.8, 30.0, size=42)
        return np.column_stack([wet, moss, 0.25 + 0.75 * np.clip(light, 0, 1), tone])

    def shape(self):
        """Lay the panels; the water is traced over them before mesh() paints them wet."""
        panels = self.panels()
        for _ in range(60):  # one more panel over the deepest gap, until none is left
            self.grid = self.outermost(panels)
            depth = nd.distance_transform_edt(self.holes & self.exposed())
            i, j = np.unravel_index(depth.argmax(), depth.shape)
            if depth.max() < 2.5:
                break
            size = self.rng.uniform(0.85, 1.25)
            mirror = self.rng.choice([-1, 1])
            panels.append(self.place(i * CELL, Z0 + j * CELL, size, mirror, 0.0, -0.6))
        self.blur = {r: nd.gaussian_filter(self.grid, r / CELL / 2) for r in (3, 9)}
        self.laid = panels

    def mesh(self, water):
        self.water = water
        soup = Soup()
        for p in self.laid:
            scan, tri = p["scan"], p["faces"]
            i = np.clip(np.rint(p["u"] / CELL).astype(int), 0, self.grid.shape[0] - 1)
            j = np.clip(np.rint((p["z"] - Z0) / CELL).astype(int), 0, self.grid.shape[1] - 1)
            front = nd.grey_erosion(self.grid, 5)[i, j]
            buried = (p["d"] < front - 1.2)[tri].all(1) & (p["over"] < 0)[tri].all(1)
            ok = p["ok"] & ~buried
            normal = normals(p["points"], tri)
            src = scan.src
            low = p["over"] < 0
            if low.mean() > 0.5:
                out = self.site.at(p["u"][low], p["d"][low] + 1) - p["points"][low, :2]
                if (normal[low, :2] * out).sum(1).mean() < 0:
                    raise RuntimeError("A cliff panel is inside out; the game would cull it")
            colour = self.colour(p["points"], normal, p["u"], p["d"], p["z"])
            mesh = [p["points"][src], normal[src], scan.uv, colour[src], p["tri"]]
            mesh = keep(mesh, ok)
            if len(mesh[4]):
                soup.add(*mesh)
        soup.add(*self.bed())
        self.outcrops(soup)
        return soup.merged()

    def bed(self):
        """The river's rock channel behind the lip, under the kit's own stretch of water."""
        back, side = np.meshgrid(
            np.arange(falls.SETBACK + 0.3, falls.FEEDER + 10, 0.7),
            np.arange(-11, 11.1, 0.7),
            indexing="ij",
        )
        xy = self.site.course(back) + ACROSS * side[..., None]
        level = self.site.surface(self.site.course(back))
        z = level - 1.0 + np.maximum(abs(side) - 3.9, 0) * 0.62
        z += 0.35 * self.noise(*np.moveaxis(xy, -1, 0), size=4) - 0.5 * smooth((16 - back) / 3)
        # It dives into the cliff before it could stand out past the rim.
        out = self.site.local(xy.reshape(-1, 2))[1].reshape(z.shape)
        z = np.minimum(z, level + 1.9) - 5 * smooth((out + 6.5) / 3) * smooth((abs(side) - 4) / 2)
        points = np.column_stack([xy.reshape(-1, 2), z.ravel()])
        n, m = back.shape
        ids = np.arange(n * m).reshape(n, m)
        a, b, c, d = ids[:-1, :-1], ids[1:, :-1], ids[1:, 1:], ids[:-1, 1:]
        faces = np.stack([a, d, c, a, c, b], -1).reshape(-1, 3)
        normal = normals(points, faces)
        if normal[:, 2].mean() < 0:
            normal, faces = -normal, faces[:, ::-1]
        proud = ((out > -5) & (abs(side) > 4.3)).ravel()
        faces = faces[~proud[faces].any(1)]
        # A mirrored walk over the clean middle of the granite atlas.
        fold = [abs((q / 17) % 2 - 1) for q in (back.ravel(), side.ravel())]
        uv = np.column_stack([0.12 + 0.72 * fold[0], 0.12 + 0.6 * fold[1]])
        wet = smooth((6.5 - abs(side.ravel())) / 2)
        moss = smooth((abs(side.ravel()) - 5) / 3) * 0.8
        colour = np.column_stack([wet, moss, np.full(n * m, 0.85), np.full(n * m, 0.45)])
        return points, normal, uv, colour, faces

    def outcrops(self, soup):
        """Bedrock showing through the steep land on both flanks, so the cliff belongs to a hill.

        Each sheet follows the ground, its border sunk, and dives under it near any road.
        """
        s, rng, scan = self.site, self.rng, self.granite
        roads = cKDTree(s.roads[:, :2])
        v = scan.v - [1.85, 1.0, 6.2]
        flat = scan.v[:, [0, 2]]
        rim = cKDTree(flat[scan.border]).query(flat)[0]
        taken = []
        for x, y in rng.uniform((-170, -250), (290, 55), (9000, 2)):
            here = np.array([x, y])
            (u,), (d,) = s.local(here[None])
            if 8 < u < self.length - 8 and -16 < d < 3:
                continue  # the cliff itself
            if np.hypot(x, y) < 15 or s.river.query(here)[0] < 11 or roads.query(here)[0] < 13:
                continue
            if y > 0 and abs(here @ ACROSS) < 11:
                continue  # the outflow
            far = max((x - 85) / 190, (-x - 90) / 90, 0)
            if self.noise(np.array([x]), y, 40.0, size=45)[0] * 0.8 < far - 0.25:
                continue  # ribs of rock with turf between them, fewer farther out
            step = np.array([[2, 0], [-2, 0], [0, 2], [0, -2]])
            e, w, so, n = s.ground(here + step)
            fall = -np.array([e - w, so - n]) / 4
            slope = np.hypot(*fall)
            size = rng.choice([0.8, 1.5, 2.6], p=[0.2, 0.35, 0.45]) * rng.uniform(0.8, 1.25)
            size *= min(slope, 1.15)
            clear = roads.query(here)[0] > 7 + 6 * size
            # Only where the ground is near enough a plane for the sheet to lie down on it.
            ring = np.arange(8) * np.pi / 4
            ring = np.column_stack([np.cos(ring), np.sin(ring)]) * 5 * size
            bend = abs(s.ground(here + ring) - s.ground(here[None]) + ring @ fall).max()
            clear &= bend < 3 + 2 * size
            if not (clear and 0.72 < slope < 1.9) or any(
                np.hypot(*(here - q)) < 2.9 * (size + z) for *q, z in taken
            ):
                continue
            taken.append((x, y, size))
            down = fall / slope
            tilt = np.hypot(1, slope)
            normal = np.array([*(down * slope), 1]) / tilt
            side = np.array([-down[1], down[0]])
            roll, mirror = rng.uniform(-0.15, 0.15), rng.choice([-1, 1])
            c, sn = np.cos(roll), np.sin(roll)
            a = (v[:, 0] * c - v[:, 2] * sn) * size * mirror
            b = (v[:, 0] * sn + v[:, 2] * c) * size / tilt
            # Facing the viewer with up the hill above, +x of the scan is to the right.
            xy = here + side * a[:, None] - down * b[:, None]
            relief = 0.9 * min(size, 1.0 + 0.3 * size)
            out = -v[:, 1] * relief - 3 * (1 - smooth(rim * size / 1.8)) ** 1.5 + 0.3
            out -= 6 * smooth((9 - roads.query(xy)[0]) / 2)
            points = np.column_stack([xy, s.ground(xy)]) + normal * out[:, None]
            # The ground may bend away under the sheet: hold its border below the real surface.
            above = points[:, 2] - s.ground(points[:, :2])
            border = 1 - smooth(rim * size / 2.6)
            points[:, 2] -= border * np.maximum(above + 1.5, 0)
            above = points[:, 2] - s.ground(points[:, :2])
            flip = mirror < 0
            faces = scan.f[:, ::-1] if flip else scan.f
            tri = scan.tri[:, ::-1] if flip else scan.tri
            n = normals(points, faces)
            if (n @ normal).mean() < 0:
                n, faces, tri = -n, faces[:, ::-1], tri[:, ::-1]
            seen = (above > -1.2)[faces].any(1)
            moss = smooth((n[:, 2] * 1.1 + 0.6 * self.noise(*points.T, size=5) - 0.55) / 0.5) * 0.6
            seep = 0.5 * smooth((self.noise(a * 3, b * 0.3, x, size=10) - 0.5) / 0.3)
            light = 0.4 + 0.6 * smooth((out + 0.5) / 1.6)
            tone = 0.5 + 0.5 * self.noise(*points.T, size=42)
            colour = np.column_stack([seep, moss, light, tone])
            src = scan.src
            soup.add(*keep([points[src], n[src], scan.uv, colour[src], tri], seen))
        self.outcropped = len(taken)

    def stones(self):
        """Talus on the toe, blocks round the pool and broken rock on the ledges."""
        s, rng, scan = self.site, self.rng, self.boulder
        spots = []
        for _ in range(300):  # talus, biggest at the bottom of the heap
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
            ring = np.array([[0, 0], [1, 0], [-1, 0], [0, 1], [0, -1]]) * size * 1.3 + [x, y]
            ring = s.ground(ring)
            ground = (ring[0] + ring.min()) / 2
            if not np.isfinite(ground) or ground > 34 or np.ptp(ring) > 2.4 * size:
                continue  # too steep for a stone to rest
            soup.add(*self.stone(scan, (x, y, ground), size, sink))
        for back in rng.uniform(17, falls.FEEDER - 2, 46):  # the upper cascade breaks over blocks
            lane = rng.choice([-1, 1]) * rng.uniform(1.2, 5.6)
            x, y = s.course(np.array([back]))[0] + ACROSS * lane
            size = rng.uniform(0.4, 0.75) * (1 + 0.5 * (abs(lane) > 3.6))
            base = float(s.surface(np.array([[x, y]]))[0]) - 0.9
            soup.add(*self.stone(scan, (x, y, base), size, 0.2, wet=0.9))
        for at, width, top, _, _ in LEDGES:
            for _ in range(7):
                u = s.stream(top)[0] + at + rng.uniform(-1, 1) * width * 0.9
                i = int(np.clip(u / CELL, 0, self.grid.shape[0] - 1))
                j = int((top - 1.5 - Z0) / CELL)
                d = self.grid[i, j] - rng.uniform(0.3, 2.2)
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


class Water:
    G = 9.81

    def __init__(self, site, rock, seed=92):
        self.site, self.rock = site, rock
        self.rng, self.noise = np.random.default_rng(seed), Noise(seed)
        self.hard = nd.gaussian_filter(nd.grey_dilation(rock.grid, 3), 0.8)

    def drop(self, across, speed, lift=0.35, spread=0.0, dt=0.05):
        """One thread of the main fall: ballistic, slowed and thrown outward where it meets rock."""
        s, rng = self.site, self.rng
        p = np.zeros((1, 3))
        p[0] = *(s.lip + ACROSS * across), LIP
        v = np.array([*(FLOW * speed + ACROSS * spread), 0.0])
        path, white, age = [(*p[0], 0.0, 0.0)], 0.0, 0.0
        while p[0, 2] > -0.3 and age < 12:
            v *= 1 - 0.012 * dt * np.linalg.norm(v)  # air slows a broken stream
            v[2] -= self.G * dt
            p[0] += v * dt
            (u,), (d,) = s.local(p[:, :2])
            rock = self.surface(u, p[0, 2])[0] + lift
            if d < rock:
                out = s.wall[int(u), 3:]
                push = min(rock - d, 0.9)
                p[0, :2] += out * push
                v[:2] += out * max(-(v[:2] @ out), 0)
                if push > 0.25:  # a ledge, not a graze
                    v[2] *= rng.uniform(0.3, 0.6)
                    v[:2] += out * rng.uniform(0.05, 0.6) + ACROSS * rng.normal(0, 0.45)
                    white = 1.0
                else:
                    v[2] *= 0.93
            white *= 0.985
            age += dt
            path.append((*p[0], age, white))
        return np.array(path)

    def surface(self, u, z):
        at = np.broadcast_arrays(np.atleast_1d(u) / CELL, (np.atleast_1d(z) - Z0) / CELL)
        return nd.map_coordinates(self.hard, at, order=1, mode="nearest")

    def trickle(self, u, top, bottom):
        """One thread that runs down the face itself, wandering as the rock leads it."""
        z = np.arange(top, bottom, -0.4)
        wander = u + np.cumsum(self.noise(z, 0.0, 3.0, size=9) * 0.09)
        d = nd.gaussian_filter1d(self.surface(wander, z), 1.5, mode="nearest") + 0.12
        xy = self.site.at(wander, d)
        return np.column_stack([xy, z, (top - z) / 5.0, 0 * z])

    def sheet(self, threads, density, flow=1.0, u0=0.0):
        """A ribbon through neighbouring threads, torn where they part."""
        steps = max(len(t) for t in threads)
        pick = np.linspace(0, 1, min(90, steps))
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
        thick = thick * np.clip(start / torn, 0.3, 1.0) ** 0.4 * (1 - 0.03 * age)
        thick = thick + 0.16 * grid[..., 4]  # impact whips the water white
        ids = np.arange(n * m).reshape(n, m)
        a, b, c, d = ids[:-1, :-1], ids[1:, :-1], ids[1:, 1:], ids[:-1, 1:]
        faces = np.stack([a, d, c, a, c, b], -1).reshape(-1, 3)
        wide = np.maximum(gap[:, :-1], gap[:, 1:]).reshape(-1) < 2.6
        faces = faces[np.repeat(wide, 2)]
        normal = normals(points, faces)
        if (normal[:, :2] @ FLOW).mean() < 0:
            normal, faces = -normal, faces[:, ::-1]
        across = np.cumsum(np.pad(gap[:, :6].mean(1), (1, 0)))[:, None]
        uv = np.stack([np.broadcast_to(u0 + across / 6.0, age.shape), age * flow / 1.5], -1)
        colour = np.stack([thick, grid[..., 4], edge * np.ones_like(age), np.ones_like(age)], -1)
        return points, normal, uv.reshape(-1, 2), colour.reshape(-1, 4), faces

    def build(self):
        rng, s, soup = self.rng, self.site, Soup()

        def swell(x, k):
            return self.noise(x, k * 7.0, 1.0, size=3.0)

        # half-width, speed, density, distance off the rock, sideways spread in m/s per metre
        for layer, (half, mean, density, lift, fan) in enumerate(
            [
                (4.4, SPEED, 1.0, 0.45, 0.06),
                (4.1, SPEED + 0.45, 0.85, 0.9, 0.13),
                (4.4, SPEED - 0.6, 0.8, 0.3, 0.1),
                (3.2, SPEED + 0.9, 0.6, 1.4, 0.22),
            ]
        ):
            across = np.linspace(-half, half, 44)
            edge = 1 - (abs(across) / half) ** 3
            speed = mean * (0.6 + 0.4 * edge) + 0.3 * swell(across, layer)
            threads = [
                self.drop(a, v, lift, a * fan + 0.25 * w)
                for a, v, w in zip(across, speed, swell(across, layer + 9), strict=True)
            ]
            soup.add(*self.sheet(threads, density, u0=layer * 0.37))
        # Side trickles slide down the wet wall on either hand.
        for at, width, density in [
            (-15, 0.9, 0.5),
            (-9.5, 1.5, 0.62),
            (10, 1.5, 0.62),
            (15, 0.9, 0.5),
            (24, 0.8, 0.46),
        ]:
            u = s.lip_u + at
            us = np.linspace(u - width, u + width, 7)
            top = min(float(s.along(s.rim, u)) - 0.3, LIP + 3)
            threads = [self.trickle(k, top, float(s.along(s.toe, u)) - 1) for k in us]
            soup.add(*self.sheet(threads, density, flow=0.8, u0=rng.uniform(0, 1)))
        return soup.merged()

    @staticmethod
    def half(back):
        """Half the river's width: squeezed through the upper cascade, full at the ribbon."""
        squeeze = smooth((back - 15) / 5) * smooth((falls.FEEDER - back) / 7)
        return 5.0 + 1.5 * smooth((back - falls.FEEDER) / 5) - 1.5 * squeeze

    def feeder(self):
        """The river's last metres, over the lip's own channel to the edge."""
        n = 64
        back = np.linspace(falls.FEEDER + 6, falls.SETBACK - 0.5, n)
        side = np.linspace(-1, 1, 13) * self.half(back)[:, None]
        points = self.site.course(back)[:, None] + ACROSS * side[..., None]
        # Down from the ribbon's own level and slope, in a short rapid to the lip.
        level = self.site.surface(self.site.course(back))
        # The upper cascade drops in short steps.
        drop = (level - LIP) / 2.6
        stepped = np.floor(drop) + smooth((drop % 1 - 0.45) / 0.5)
        steep = smooth(abs(np.gradient(level, back)) / 0.3 - 0.3)
        z = level + (stepped - drop) * 2.6 * 0.55 * steep + 0.03
        z = z - 0.25 * smooth((falls.SETBACK + 2.5 - back) / 3)
        z = z[:, None] + (0.05 + 0.3 * steep[:, None]) * self.noise(
            points[..., 0], points[..., 1], 0, size=2.0
        )
        points = np.concatenate([points, z[..., None]], -1).reshape(-1, 3)
        ids = np.arange(n * 13).reshape(n, 13)
        a, b, c, d = ids[:-1, :-1], ids[1:, :-1], ids[1:, 1:], ids[:-1, 1:]
        faces = np.stack([a, d, c, a, c, b], -1).reshape(-1, 3)
        normal = normals(points, faces)
        if normal[:, 2].mean() < 0:
            normal, faces = -normal, faces[:, ::-1]
        run = (falls.FEEDER + 6 - back)[:, None]
        foam = np.maximum(
            smooth((run - 30) / 6) * 0.62 + 0.15,
            (0.72 + 0.2 * (drop % 1))[:, None] * steep[:, None],
        )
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
        churn = smooth(1.3 - hit / 11)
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
            mid, reach = s.stream(top)
            xy = s.at(np.array([mid + at]), np.array([reach + out + 1.0]))[0]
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
    rock.shape()
    water = Water(site, rock)
    cascade = water.build()
    granite = rock.mesh(cascade[0])
    stones = rock.stones()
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
    face = rock.exposed()
    stats["checks"]["uncovered_face_share"] = round(
        float((rock.holes & face).sum() / face.sum()), 4
    )
    (out / "jade_stats.json").write_text(json.dumps(stats, indent=1) + "\n")
    print(json.dumps(stats, indent=1))


if __name__ == "__main__":
    main(Path(sys.argv[1]), Path(sys.argv[2]))
