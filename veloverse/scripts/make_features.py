"""The islands' landmarks, from make_world_level.py's output: rock formations by biome, wind
turbines on The Moor, power lines, the harbour (piers, boats, a quay and a lighthouse) and the
bridges. Writes, into the ride folder (OC_SRC, default /workspace/ue/world_gen/ride_hub):

- feat_<name>.gltf: the meshes made here. Kit pieces (a turbine, a pylon, a boat) sit at their
  own origin and are placed many times; the bridges and the cables are built where they stand,
  relative to an origin given with them.
- features.json, which climb_world.py's features step places:
    {"paints": {slot: [r, g, b, roughness, metallic]},   the glTF slots' colours
     "meshes": {key: "gltf:<name>" | "/Game/...asset"},
     "groups": {group: {"cull": cm or 0, "shadows": bool}},
     "items": [[group, key, x, y, z, yaw, scale, pitch, roll]],   cm and degrees; the scale a
                                                                   number or [x, y, z]
     "spin": [[key, x, y, z, yaw, degrees a second, phase]]}       the turbines' rotors

Run after make_world_level.py (it reads height.r16, info.json and routes.json there, and the plan's
weights.npz and world.json):
    uv run --no-project --with numpy --with scipy --with pillow python -I scripts/make_features.py
It also draws features.png, the placements over the ground, to check by eye.
"""

import base64
import collections
import io
import json
import math
import os
import shutil
import sys

import numpy as np
import shapely
import shapely.ops
from PIL import Image, ImageDraw
from scipy import ndimage
from scipy.spatial import cKDTree

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import itertools

import gltf_writer
import harbour_foam
import moor_outcrop
import rail_plan
import road_clear
import road_network
import rock_seat

PLAN = os.environ.get("OC_PLAN", "/workspace/ue/world_gen/hub")
SRC = os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub")
SEED = 23
MS = "/Game/Megascans"
ROAD_HALF = 3.2  # m, make_island.ROAD_HALF: the bridge deck's road
PAINTS = {
    "concrete": [0.42, 0.41, 0.38, 0.85, 0.0],
    "promenade": [0.145, 0.142, 0.134, 0.85, 0.0],  # climb_world._feature_promenade
    "moor_rock": [0.1, 0.1, 0.1, 0.9, 0.0],  # the ground's own rock: oc_climb.outcrop_material
    "joint": [0.16, 0.155, 0.145, 0.95, 0.0],  # the sidewalk's tooled joints
    "gravel": [0.055, 0.048, 0.042, 0.95, 0.0],
    "white": [0.78, 0.79, 0.78, 0.45, 0.0],
    "line": [0.72, 0.72, 0.7, 0.7, 0.0],  # climb_world.LINE_FRESH
    "line_old": [0.62, 0.61, 0.57, 0.7, 0.0],  # climb_world.LINE_WHITE
    "steel": [0.36, 0.37, 0.38, 0.5, 0.8],
    "railsteel": [0.18, 0.20, 0.22, 0.68, 0.55],  # weathered galvanized guardrail fittings
    "cable": [0.06, 0.06, 0.06, 0.6, 0.3],
    "wood": [0.2, 0.14, 0.09, 0.9, 0.0],
    "red": [0.45, 0.04, 0.03, 0.55, 0.0],
    "navy": [0.03, 0.06, 0.16, 0.5, 0.0],
    "green": [0.04, 0.16, 0.08, 0.55, 0.0],
    "glass": [0.05, 0.07, 0.08, 0.1, 0.0],
    "warm_glass": [0.09, 0.11, 0.13, 0.12, 0.12],
    "copper": [0.18, 0.34, 0.28, 0.42, 0.72],
    "deck": [0.32, 0.25, 0.17, 0.85, 0.0],
    "asphalt": [0.045, 0.045, 0.047, 0.92, 0.0],  # the city's streets
}


def ms(biome, slug):
    return f"{MS}/{biome}/{slug}/SM_{slug}"


WINTER_ROCKS = "/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Rocks"
# Nominal unscaled half-spans. The cliff planner's smaller scree spacing for Rock_12
# is not its mesh size; Rock_18 uses the existing roadside clearance estimate.
WINTER_BOULDER_RADIUS = {
    f"{WINTER_ROCKS}/{name}": radius
    for name, radius in {
        "SM_Rock_01": 5.45,
        "SM_Rock_11": 2.75,
        "SM_Rock_12": 2.6,
        "SM_Rock_18": 2.6,
        "SM_Rock_Group_01": 2.2,
    }.items()
}
WINTER_PROPS = "/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Props"
WINTER_TREES = "/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Trees"
COAST_CLIFFS = "/Game/Coast_Dunes_Environment_Set/Cliffs/Meshes"
COAST_FENCES = "/Game/Coast_Dunes_Environment_Set/Fences/Meshes"
COAST_DETAILS = "/Game/Coast_Dunes_Environment_Set/Details/Meshes"
ROCK_PACK = "/Game/Rock_Pack/Mesh/Low"
DZ_TREES = "/Game/DZ_Assets/DZ_Trees/Meshes"
EURO_PROPS = "/Game/European_Col_Traffic_Props_vol2/Meshes"
DEKO_PROPS = "/Game/Deko_MatrixDemo/City/Meshes"
CITY_PROPS = "/Game/ModernCityEnvironment01/Meshes"
MEADOW_FLOWERS = "/Game/PN_MeadowFlowers/Meshes/flowerMesh"
COAST_FOLIAGE = "/Game/Coast_Dunes_Environment_Set/Foliage/Meshes"


# Rocks by biome: (mesh path, its size m, scale range, nearest to the
# road m, how many per km of road, wants steep ground, wants high ground).
ROCKS = {
    "mountain": [
        # Closed 360-degree rock & boulder meshes only (no 1-sided cliff shells with open backs).
        (f"{ROCK_PACK}/SM_Rock_A", 14.7, (0.55, 1.15), 55, 2.2, 1, 1),
        (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.55, 1.15), 20, 3.5, 0, 0),
        (ms("mountain", "tundra_boulder"), 2.9, (0.8, 1.8), 12, 5.5, 0, 0),
        (ms("mountain", "limestone_rocks"), 2.3, (1.0, 2.4), 10, 5.0, 0, 0),
    ],
    "heath": [  # Moor tors & boulders: closed 360-degree rocks only (no open backs/undersides)
        (f"{ROCK_PACK}/SM_Rock_A", 14.7, (0.35, 0.75), 45, 2.5, 0, 1),
        (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.4, 0.9), 22, 3.5, 0, 1),
        (ms("mountain", "tundra_boulder"), 2.9, (0.7, 1.5), 12, 7.0, 0, 1),
        (ms("mountain", "limestone_rocks"), 2.3, (0.8, 1.8), 16, 4.0, 0, 0),
    ],
    "forest": [
        (ms("forest", "mossy_rocks"), 3.0, (1.0, 2.2), 10, 5.0, 0, 0),
        (ms("forest", "nordic_forest_cluster_rock_medium"), 2.6, (1.0, 2.0), 10, 4.0, 0, 0),
        (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.45, 0.85), 40, 1.0, 1, 0),
    ],
    "snow": [
        # Frostholm: closed 360-degree ANGRY_MESH snow-capped boulders (no 1-sided cliff shells).
        (f"{WINTER_ROCKS}/SM_Rock_01", 10.9, (0.8, 1.6), 35, 3.0, 0, 0),
        (f"{WINTER_ROCKS}/SM_Rock_11", 5.5, (0.9, 1.8), 14, 4.0, 0, 0),
        (f"{WINTER_ROCKS}/SM_Rock_12", 5.2, (0.9, 1.8), 14, 4.0, 0, 0),
        (f"{WINTER_ROCKS}/SM_Rock_Group_01", 4.4, (1.0, 2.0), 12, 3.5, 0, 0),
    ],
    "meadow": [
        (ms("forest", "mossy_rocks"), 3.0, (0.8, 1.6), 15, 1.0, 0, 0),
    ],
    "coast": [  # every island's shore (closed 360-degree boulders only; no 1-sided cliff shells)
        (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.6, 1.2), 24, 2.2, 0, 0),
        (f"{ROCK_PACK}/SM_Rock_A", 14.7, (0.45, 0.9), 30, 1.4, 0, 0),
        (ms("coast", "nordic_beach_boulder_venjcjyqx"), 5.15, (0.9, 2.0), 14, 3.0, 0, 0),
        (ms("coast", "nordic_beach_rocks"), 3.6, (0.8, 1.8), 12, 2.5, 0, 0),
    ],
}


# --- the ground -------------------------------------------------------------------------


class Ground:
    """The carved heights (height.r16), sampled in world metres."""

    def __init__(self):
        with open(f"{SRC}/info.json") as f:
            info = json.load(f)
        n = info["size"]
        self.spacing = info["spacing"] / 100.0
        q = np.fromfile(f"{SRC}/height.r16", dtype="<u2").reshape(n, n)
        self.h = ((q.astype(np.float32) - 32768) * info["z_scale"] / 128 / 100).astype(np.float32)
        self.n = n
        # The lakefront's beaches (make_world_level's shore_lift.npy, m) are taken off: things
        # are placed as on a plain step, so a beach neither grows park trees nor redraws every
        # scatter after it. seat_beach() then lifts what stands on one.
        lift = f"{SRC}/shore_lift.npy"
        self.lift = np.load(lift) if os.path.exists(lift) else np.zeros_like(self.h)
        self.h -= self.lift
        # Shore distance on land, and the slope.
        land = self.h > 0.3
        self.inland = (ndimage.distance_transform_edt(land) * self.spacing).astype(np.float32)
        self.sea = (ndimage.distance_transform_edt(~land) * self.spacing).astype(np.float32)
        gy, gx = np.gradient(self.h, self.spacing)
        self.slope = np.hypot(gx, gy).astype(np.float32)
        # How far a point stands above the ground 500 m round it: knolls and ridges.
        self.prominence = self.h - ndimage.uniform_filter(self.h, int(500 / self.spacing))

    def at(self, a, x, y, order=1):
        """`a` at (x, y) m: an array for arrays, a float for numbers."""
        x, y = np.asarray(x, float), np.asarray(y, float)
        col = np.atleast_1d(x / self.spacing + (self.n - 1) / 2)
        row = np.atleast_1d(y / self.spacing + (self.n - 1) / 2)
        v = ndimage.map_coordinates(a, [row, col], order=order, mode="nearest")
        return v.reshape(x.shape) if x.ndim else float(v[0])

    def z(self, x, y):
        return self.at(self.h, x, y)

    def surface(self, x, y):
        """The landscape's own height at (x, y) m, a float: Unreal splits each 7 m quad into two
        triangles along its (0,0)-(1,1) diagonal, which differs from `z`'s bilinear blend by up
        to 0.55 m on rough ground (g6q: 40 points, all within 8 mm of the editor's trace).
        Seat anything shallow on this: the deadfall's logs, at most 0.8 m tall, went under it."""
        c = x / self.spacing + (self.n - 1) / 2
        r = y / self.spacing + (self.n - 1) / 2
        c0 = min(max(math.floor(c), 0), self.n - 2)
        r0 = min(max(math.floor(r), 0), self.n - 2)
        u, v = c - c0, r - r0
        a, b = float(self.h[r0, c0]), float(self.h[r0, c0 + 1])
        cc, d = float(self.h[r0 + 1, c0]), float(self.h[r0 + 1, c0 + 1])
        if u >= v:
            return a + (b - a) * u + (d - b) * v
        return a + (d - cc) * u + (cc - a) * v


class Biomes:
    def __init__(self):
        with open(f"{PLAN}/world.json") as f:
            self.world = json.load(f)
        with np.load(f"{PLAN}/weights.npz") as f:
            self.w = {k: f[k].astype(np.float32) for k in f.files}
        self.n = next(iter(self.w.values())).shape[0]
        self.spacing = self.world["extent_m"] / (self.n - 1)

    def best(self, x, y):
        scalar = np.ndim(x) == 0
        col = np.atleast_1d(np.asarray(x) / self.spacing + (self.n - 1) / 2)
        row = np.atleast_1d(np.asarray(y) / self.spacing + (self.n - 1) / 2)
        keys = list(self.w)
        stack = np.stack(
            [ndimage.map_coordinates(self.w[k], [row, col], order=1, mode="nearest") for k in keys]
        )
        best = np.array(keys)[np.argmax(stack, axis=0)]
        return str(best[0]) if scalar else best

    def share(self, name, x, y):
        if name not in self.w:
            return 0.0
        col = float(x) / self.spacing + (self.n - 1) / 2
        row = float(y) / self.spacing + (self.n - 1) / 2
        return float(
            ndimage.map_coordinates(self.w[name], [[row], [col]], order=1, mode="nearest")[0]
        )


# --- geometry ---------------------------------------------------------------------------


def _sub(a, b):
    return (a[0] - b[0], a[1] - b[1], a[2] - b[2])


def _cross(a, b):
    return (a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0])


def _dot(a, b):
    return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]


def face(part, corners, outward):
    """A flat quad (or triangle) facing `outward`, its own vertices so it shades flat."""
    a, b, c = corners[:3]
    n = _cross(_sub(b, a), _sub(c, a))
    if _dot(n, outward) < 0:
        corners = corners[::-1]
        n = (-n[0], -n[1], -n[2])
    ids = [part.vertex(p, n, (p[0] / 200 + p[2] / 200, p[1] / 200 + p[2] / 200)) for p in corners]
    if len(ids) == 4:
        part.quad(*ids)
    else:
        part.triangle(*ids)


def tube(part, path, radius, sides=6, cap=True):
    """A tube (cm) along `path`, `radius` a number or one per point."""
    radii = radius if isinstance(radius, (list, tuple)) else [radius] * len(path)
    rings = []
    for i, p in enumerate(path):
        a = path[max(i - 1, 0)]
        b = path[min(i + 1, len(path) - 1)]
        t = np.subtract(b, a).astype(float)
        t /= np.linalg.norm(t) or 1.0
        up = np.array([0.0, 0.0, 1.0]) if abs(t[2]) < 0.9 else np.array([1.0, 0.0, 0.0])
        u = np.cross(t, up)
        u /= np.linalg.norm(u)
        v = np.cross(t, u)
        rings.append(
            [
                tuple(
                    np.add(p, radii[i] * (math.cos(k * 2 * math.pi / sides) * u))
                    + radii[i] * math.sin(k * 2 * math.pi / sides) * v
                )
                for k in range(sides)
            ]
        )
    for i in range(len(path) - 1):
        centre = np.add(path[i], path[i + 1]) / 2
        for k in range(sides):
            k2 = (k + 1) % sides
            quad = [rings[i][k], rings[i][k2], rings[i + 1][k2], rings[i + 1][k]]
            mid = np.mean(quad, axis=0)
            face(part, quad, tuple(mid - centre))
    if cap:
        for i, sign in ((0, -1), (len(path) - 1, 1)):  # sign: the neighbour is i - sign
            out = tuple(
                np.subtract(path[i], path[i - sign]) if i else np.subtract(path[0], path[1])
            )
            ring = rings[i]
            for k in range(1, sides - 1):
                face(part, [ring[0], ring[k], ring[k + 1]], out)


def beam(part, a, b, width):
    """A square-ish bar from a to b (cm)."""
    tube(part, [a, b], width / 2 * math.sqrt(2), sides=4)


def sweep(part, path, profile, closed=False):
    """A cross-section swept along a path (cm), kept upright: `profile` is [(across, up)] in cm,
    across to the path's right. Faces point away from the profile's middle."""
    mid = np.mean(profile, axis=0)
    frames = []
    for i, p in enumerate(path):
        a = path[max(i - 1, 0)]
        b = path[min(i + 1, len(path) - 1)]
        dx, dy = b[0] - a[0], b[1] - a[1]
        length = math.hypot(dx, dy) or 1.0
        right = (-dy / length, dx / length)
        frames.append(
            [(p[0] + right[0] * s, p[1] + right[1] * s, p[2] + u) for s, u in profile]
            + [(p[0] + right[0] * mid[0], p[1] + right[1] * mid[0], p[2] + mid[1])]
        )
    m = len(profile)
    edges = range(m) if closed else range(m - 1)
    for i in range(len(path) - 1):
        for k in edges:
            k2 = (k + 1) % m
            quad = [frames[i][k], frames[i][k2], frames[i + 1][k2], frames[i + 1][k]]
            centre = np.add(frames[i][m], frames[i + 1][m]) / 2
            face(part, quad, tuple(np.mean(quad, axis=0) - centre))


def box(part, centre, size, yaw=0.0):
    """A box (cm), yawed about its centre."""
    cx, cy, cz = centre
    hx, hy, hz = (s / 2 for s in size)
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))

    def at(x, y, z):
        return (cx + x * c - y * s, cy + x * s + y * c, cz + z)

    corners = [at(x, y, z) for z in (-hz, hz) for y in (-hy, hy) for x in (-hx, hx)]
    for axis, sign in ((0, -1), (0, 1), (1, -1), (1, 1), (2, -1), (2, 1)):
        pick = [p for i, p in enumerate(corners) if ((i >> axis) & 1) == (sign > 0)]
        quad = [pick[0], pick[1], pick[3], pick[2]]
        face(part, quad, tuple(np.mean(quad, axis=0) - np.array(centre)))


# --- the kit ----------------------------------------------------------------------------

HUB = 7400.0  # cm: the turbine's hub height
BLADE = 3800.0  # cm


def turbine_tower():
    mesh = gltf_writer.Mesh()
    white = mesh.part("white")
    steps = [i / 8 for i in range(9)]
    tube(white, [(0, 0, HUB * t - 50) for t in steps], [210 - 70 * t for t in steps], sides=16)
    box(white, (150, 0, HUB + 50), (1000, 360, 360))  # the nacelle, its rotor end at +X
    box(white, (-300, 0, HUB + 50), (300, 320, 330))
    return mesh


def turbine_rotor():
    """Three blades about +X, the hub at the origin; spun about X (roll) in the game."""
    mesh = gltf_writer.Mesh()
    white = mesh.part("white")
    tube(white, [(-120, 0, 0), (60, 0, 0), (200, 0, 0)], [150, 150, 20], sides=12, cap=True)
    for k in range(3):
        a = math.radians(k * 120)
        d = (0.0, math.cos(a), math.sin(a))
        side = (0.0, -math.sin(a), math.cos(a))
        # A flat, tapering blade: wide near the root, its leading edge along `side`.
        rows = [(r, w) for r, w in ((150, 160), (700, 260), (2000, 170), (BLADE, 30))]
        top, bottom = [], []
        for r, w in rows:
            base = np.multiply(d, r)
            lead = np.multiply(side, w * 0.35)
            trail = np.multiply(side, -w * 0.65)
            tilt = np.array([18.0 * (1 - r / BLADE) + 6, 0, 0])
            top.append((tuple(base + lead + tilt), tuple(base + trail - tilt * 0.3)))
            bottom.append((tuple(base + lead - tilt * 0.2), tuple(base + trail - tilt)))
        for i in range(len(rows) - 1):
            (a1, b1), (a2, b2) = top[i], top[i + 1]
            face(white, [a1, b1, b2, a2], (1, 0, 0))
            (c1, e1), (c2, e2) = bottom[i], bottom[i + 1]
            face(white, [c1, e1, e2, c2], (-1, 0, 0))
            face(white, [a1, a2, c2, c1], tuple(side))
            face(white, [b1, b2, e2, e1], tuple(-np.array(side)))
    return mesh


# The pylon's conductor points: (across m, up m), on both sides; and the earth wire on top.
PYLON_ARMS = [(-7.0, 25.0), (-5.5, 30.0), (5.5, 30.0), (7.0, 25.0)]
PYLON_TOP = (0.0, 36.0)


def pylon():
    """A lattice tower, the line along local X: four legs leaning in, cross bracing, two arms."""
    mesh = gltf_writer.Mesh()
    steel = mesh.part("steel")

    def half(z):  # the legs' half spread at height z m
        return 3.2 - 2.4 * min(z, 30.0) / 30.0 if z < 30 else 0.8

    levels = [0, 5, 10, 15, 20, 25, 30, 34]
    for sx in (-1, 1):
        for sy in (-1, 1):
            beam(
                steel,
                *[(sx * half(z) * 100, sy * half(z) * 100, z * 100) for z in (0, 30)],
                22,
            )
            beam(steel, (sx * 80, sy * 80, 3000), (sx * 40, sy * 40, 3600), 16)
    for z0, z1 in itertools.pairwise(levels):
        h0, h1 = half(z0) * 100, half(z1) * 100
        for sx, sy, ex, ey in ((-1, -1, 1, -1), (1, -1, 1, 1), (1, 1, -1, 1), (-1, 1, -1, -1)):
            beam(steel, (sx * h0, sy * h0, z0 * 100), (ex * h1, ey * h1, z1 * 100), 9)
            beam(steel, (ex * h0, ey * h0, z0 * 100), (sx * h1, sy * h1, z1 * 100), 9)
        beam(steel, (-h1, -h1, z1 * 100), (h1, -h1, z1 * 100), 9)
        beam(steel, (-h1, h1, z1 * 100), (h1, h1, z1 * 100), 9)
    for across, up in PYLON_ARMS:
        root = half(up) * 100 * (1 if across > 0 else -1)
        for sx in (-1, 1):
            beam(steel, (sx * 70, root, up * 100), (sx * 20, across * 100, up * 100), 14)
            beam(steel, (sx * 60, root, up * 100 + 260), (sx * 10, across * 100, up * 100), 9)
        tube(steel, [(0, across * 100, up * 100), (0, across * 100, up * 100 - 220)], 9, 6)
    return mesh


BOATS = {
    # name: (length m, beam m, hull paint, cabin, mast m)
    "sloop": (11.0, 3.6, "white", (3.5, 2.4, 1.1), 15.0),
    "launch": (8.0, 2.8, "navy", (2.6, 2.0, 1.6), 0.0),
    "trawler": (17.0, 5.4, "red", (5.0, 3.8, 2.6), 7.0),
    "dinghy": (4.5, 1.8, "green", None, 0.0),
}


def boat(length, beam_m, paint, cabin, mast):
    """A hull pointing along +X: lofted from a few sections, its waterline at z 0."""
    mesh = gltf_writer.Mesh()
    hull, white, wood = mesh.part(paint), mesh.part("white"), mesh.part("deck")
    length, half = length * 100, beam_m * 50
    freeboard, draft = 0.12 * length**0.75 + 40, 0.07 * length**0.8 + 20
    stations = []
    for t in np.linspace(0, 1, 9):
        x = (t - 0.5) * length
        width = half * (1 - (2 * t - 1) ** 2 * 0.15 - max(0.0, t - 0.6) ** 2 * 5.5) if t < 1 else 6
        width = max(width, 6)
        rise = 25 * (t - 0.5) ** 2 * 4 + (40 if t > 0.7 else 0) * (t - 0.7) / 0.3
        depth = draft * (1 - (2 * t - 1) ** 4 * 0.5)
        stations.append(
            [
                (x, -width, freeboard + rise),
                (x, -width * 0.92, 0),
                (x, -width * 0.5, -depth * 0.85),
                (x, 0, -depth),
                (x, width * 0.5, -depth * 0.85),
                (x, width * 0.92, 0),
                (x, width, freeboard + rise),
            ]
        )
    for i in range(len(stations) - 1):
        a, b = stations[i], stations[i + 1]
        for k in range(len(a) - 1):
            quad = [a[k], a[k + 1], b[k + 1], b[k]]
            mid = np.mean(quad, axis=0)
            face(hull, quad, (0, mid[1], mid[2] + 10 if k in (2, 3) else 0))
        face(wood, [a[0], b[0], b[-1], a[-1]], (0, 0, 1))
    stern = stations[0]
    for k in range(1, len(stern) - 1):
        face(hull, [stern[0], stern[k], stern[k + 1]], (-1, 0, 0))
    deck_z = freeboard
    if cabin:
        cl, cw, ch = (v * 100 for v in cabin)
        box(white, (-length * 0.08, 0, deck_z + ch / 2), (cl, cw, ch))
        box(
            mesh.part("glass"),
            (-length * 0.08 + cl / 2 + 1, 0, deck_z + ch * 0.7),
            (4, cw * 0.8, ch * 0.3),
        )
    if mast:
        tube(white, [(length * 0.08, 0, deck_z), (length * 0.08, 0, deck_z + mast * 100)], 9, 6)
        tube(white, [(length * 0.08, 0, deck_z + 200), (-length * 0.35, 0, deck_z + 220)], 6, 6)
    return mesh


def pier(length):
    """A timber pier along +X from its shore end at the origin: deck at z 0, piles to -6 m."""
    mesh = gltf_writer.Mesh()
    deck, wood = mesh.part("deck"), mesh.part("wood")
    box(deck, (length * 50, 0, -10), (length * 100, 400, 20))
    for x in np.arange(150, length * 100, 400):
        for y in (-180, 180):
            tube(wood, [(x, y, -600), (x, y, 30)], 16, 6)
    for y in (-190, 190):
        box(wood, (length * 50, y, 90), (length * 100, 8, 8))
        for x in np.arange(0, length * 100, 250):
            box(wood, (x, y, 45), (10, 10, 100))
    return mesh


def lighthouse():
    mesh = gltf_writer.Mesh()
    white, red, glass = mesh.part("white"), mesh.part("red"), mesh.part("glass")
    box(white, (0, 0, 60), (900, 900, 120))
    bands = [
        (0, 400, white),
        (400, 700, red),
        (700, 1100, white),
        (1100, 1400, red),
        (1400, 1700, white),
    ]
    for z0, z1, part in bands:
        r0, r1 = 300 - z0 * 0.07, 300 - z1 * 0.07
        tube(part, [(0, 0, z0 + 120), (0, 0, z1 + 120)], [r0, r1], 16, cap=False)
    tube(white, [(0, 0, 1820), (0, 0, 1840)], 230, 16)
    tube(glass, [(0, 0, 1840), (0, 0, 2100)], 140, 12)
    tube(red, [(0, 0, 2100), (0, 0, 2160), (0, 0, 2300)], [170, 150, 10], 12)
    return mesh


# --- placing ----------------------------------------------------------------------------


class Out:
    def __init__(self):
        self.meshes, self.items, self.spin, self.groups = {}, [], [], {}
        self.marks = []  # (x, y, colour) for features.png
        self.views = []  # [name, eye, target] m: stills of the landmarks
        self.clear = []  # [x, y, radius] m: ground the level's trees keep off

    def gltf(self, name, mesh):
        mesh.write(f"{SRC}/feat_{name}.gltf")
        self.meshes[name] = f"gltf:{name}"

    def group(self, name, cull=0, shadows=True):
        self.groups[name] = {"cull": cull, "shadows": shadows}

    def add(self, group, key, x, y, z, yaw=0.0, scale=1.0, pitch=0.0, roll=0.0, mark=None):
        self.meshes.setdefault(key, key)
        if key in MESH_OFF_PIVOT:  # stand the mesh's tree, not its pivot, at (x, y)
            ox, oy = MESH_OFF_PIVOT[key]
            sx, sy = (scale[0], scale[1]) if isinstance(scale, tuple) else (scale, scale)
            c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
            x -= (ox * sx * c - oy * sy * s) / 100
            y -= (ox * sx * s + oy * sy * c) / 100
        if key in MESH_PIVOT_Z:  # lift centered-pivot meshes (e.g. Rock_Pack) so z is their base
            sz = scale[2] if isinstance(scale, tuple) else scale
            z += MESH_PIVOT_Z[key] * sz
        self.items.append(
            [
                group,
                key,
                *(round(float(v) * 100, 1) for v in (x, y, z)),
                round(float(yaw), 2),
                [round(float(v), 3) for v in scale]
                if isinstance(scale, tuple)
                else round(float(scale), 3),
                round(float(pitch), 2),
                round(float(roll), 2),
            ]
        )
        if mark:
            self.marks.append((x, y, mark))


class Road:
    def __init__(self):
        with open(f"{SRC}/routes.json") as f:
            r = json.load(f)
        # The default route, which crosses every bridge; the hub's coast road, if there is one;
        # and every metre of road, for distances to it.
        self.line = np.array(r["island"], dtype=float)
        self.spans = r.get("bridges", [])
        # The raised trail's runs, [(n, 4): x, y, road z, m over the ground] (make_world_level).
        self.decks = [np.array(d, dtype=float) for d in r.get("decks", [])]
        self.city_streets = (r.get("city") or {}).get("streets", [])
        self.city_blocks = (r.get("city") or {}).get("blocks", [])
        self.lakefront = r.get("lakefront", [])
        shore = [np.array(run["xyz"], float)[:, :2] for run in self.lakefront]
        self.shore = cKDTree(np.vstack(shore)) if shore else None
        self.cliffs = r.get("cliffs", [])
        # Each junction's pad, as (x, y, reach) m: its middle and its furthest curb point.
        self.pads = [
            (
                *j["xyz"][:2],
                max(math.dist(j["xyz"][:2], p[:2]) for p in j["curb"]),
            )
            for j in r.get("junctions", {}).values()
            if j.get("curb")
        ]
        hub = r.get("routes", {}).get("harbour")
        self.hub = np.array(hub, dtype=float) if hub else None
        ha = r.get("hub_asphalt")
        self.hub_asphalt = np.array(ha, dtype=bool) if ha else None
        self.roundabouts = []
        with open(os.path.join(SRC, "roundabouts.json")) as f:
            self.roundabouts = [
                (
                    float(rb["x"]) / 100.0,
                    float(rb["y"]) / 100.0,
                    float(rb.get("island", 1200.0)) / 100.0,
                )
                for rb in json.load(f)
            ]
        # Route-lines-only KD-tree: the built/ridden road polylines, without the raw graph edges
        # or extra edge duplicates that sit off-register in plan and z. Used by pch_coast's
        # rail clearance test so a nearby raw graph edge cannot punch a hole in a guardrail run.
        route_parts = [self.line[::2, :3]] + [
            np.array(rv, dtype=float)[::2, :3]
            for rv in r.get("routes", {}).values()
            if len(rv) and np.array(rv, dtype=float).shape[1] >= 3
        ]
        self.route_tree = cKDTree(np.vstack(route_parts)[:, :2])
        # Build a dense (<= 2 m) road KD-tree covering every route AND every edge in hub/graph.json
        # so roadside rocks/walls and deck trees never intrude onto switchbacks or branch roads.
        parts = [self.line[::2, :3]] + [
            np.array(e, dtype=float)[::2, :3] for e in r.get("extra", []) if len(e)
        ]
        for rv in r.get("routes", {}).values():
            arr = np.array(rv, dtype=float)
            if len(arr) and arr.shape[1] >= 3:
                parts.append(arr[::2, :3])
        with open(f"{PLAN}/graph.json") as f:
            g_data = json.load(f)
        for ge in g_data.get("edges", []):
            arr = np.asarray(ge.get("xyz", []), dtype=float)
            if len(arr) >= 2 and arr.shape[1] >= 3:
                # Densify graph edges to <= 2 m so road.dist() never misses a chord midpoint.
                seg = np.hypot(np.diff(arr[:, 0]), np.diff(arr[:, 1]))
                s = np.concatenate([[0.0], np.cumsum(seg)])
                n_sub = max(2, math.ceil(s[-1] / 2.0) + 1)
                st = np.linspace(0.0, s[-1], n_sub)
                dense = np.column_stack([np.interp(st, s, arr[:, k]) for k in range(3)])
                parts.append(dense)
        every = np.vstack(parts)
        self.tree = cKDTree(every[:, :2])
        self.z = every[:, 2]  # the deck's height at each point, above the ground where raised
        self.all_xy = every[:, :2]
        self.rail_tree = None  # coastal guardrail centreline, built once pch_coast plans runs

    def in_roundabout(self, x, y, pad=18.0):
        return any(math.hypot(x - rx, y - ry) < isl + pad for rx, ry, isl in self.roundabouts)

    def dist(self, x, y):
        d, _ = self.tree.query(np.column_stack([np.ravel(x), np.ravel(y)]))
        return d.reshape(np.shape(x))

    def dist_route(self, x, y):
        """Distance to the built/ridden route lines only (no raw graph/extra edges)."""
        d, _ = self.route_tree.query(np.column_stack([np.ravel(x), np.ravel(y)]))
        return d.reshape(np.shape(x))

    def rail_dist(self, x, y):
        """Distance to the coastal guardrail centreline, or inf before the rails are planned."""
        if self.rail_tree is None:
            return np.full(np.shape(x), np.inf)
        d, _ = self.rail_tree.query(np.column_stack([np.ravel(x), np.ravel(y)]))
        return d.reshape(np.shape(x))


_STEMS = None  # (cKDTree of trees.json's stems in m, their crown tops m), loaded once


def _stems():
    global _STEMS
    if _STEMS is None:
        with open(f"{SRC}/trees.json") as f:
            t = np.array([row[1:6] for row in json.load(f)], dtype=float)
        # A crown 6 m round times the stem's scale, from 1 m up to about 18 m times it: at 4 m
        # from 2 m up, a beech's drooping branch filled feat_deadfall_pine's eye (v127).
        _STEMS = (
            cKDTree(t[:, :2] / 100),
            t[:, 2] / 100,
            t[:, 2] / 100 + 18 * t[:, 4],
            6.0 * t[:, 4],
            t[:, :2] / 100,
        )
    return _STEMS


def _mesh_size(mesh):
    """A rock mesh's size in m (its longest side) from the ROCKS, CLIFFS and sea tables; 6 m for
    one not in them."""
    if not _MESH_SIZE:
        rows = [r for kinds in ROCKS.values() for r in kinds]
        for _share, _most, faces, foot in CLIFFS.values():
            rows += faces + foot
        rows += STACKS + STACK_FOOT + SEA_FACES
        _MESH_SIZE.update({r[0]: float(r[1]) for r in rows})
    return _MESH_SIZE.get(mesh, 6.0)


_MESH_SIZE = {}


def road_view(
    out, g, road, target, reach, want, lifts=(1.7, 6.0, 15.0, 40.0), strict=False, own=12.0
):
    """[eye, target] for a landmark's still, from the road point with a clear sight of `target`
    (x, y, z m) between reach[0] and reach[1] m off, nearest `want` m, at the lowest eye height
    in `lifts` that sees it. The nearest road point looked into a cliff (feat_tower,
    feat_turbines) or a wood (feat_hamlet_vael) (G8): this one checks the ground, the trees and
    the cliff faces along the line. A tower on a knoll 400 m above every road is seen from no
    rider's eye, so the view rises like a drone's until it clears. strict: None rather than the
    least blocked view, so a caller with other targets tries the next. own: the last metres
    before the target that aren't checked, a landmark's own ground (12 m left a deadfall view
    15 m off with 3 m of its line checked, and a beech in feat_deadfall_pine's eye, v128)."""
    tx, ty, tz = (float(v) for v in target)
    ids = road.tree.query_ball_point([tx, ty], reach[1])
    pts = road.tree.data[ids] if ids else np.zeros((0, 2))
    deck = road.z[ids] if ids else np.zeros(0)
    d = np.hypot(pts[:, 0] - tx, pts[:, 1] - ty)
    pts, deck, d = pts[d >= reach[0]], deck[d >= reach[0]], d[d >= reach[0]]
    if len(pts) > 300:  # its own generator, so the world's dressing draws stay as they were
        keep = np.random.default_rng(len(pts)).choice(len(pts), 300, replace=False)
        pts, deck, d = pts[keep], deck[keep], d[keep]
    tree, low, top, crown, stem = _stems()
    # Each rock as a column of its mesh's own size times its scale, as wide as half that and as
    # tall as all of it. 6 + 12 * scale (a67de560) left a 1.5-scale granite cliff 44 m tall at
    # 24 m, and feat_tower's eye rose to 150 m into a wall of them (g3d_trace, v99).
    rock = np.array(
        [
            [it[2] / 100, it[3] / 100, it[4] / 100, it[6] * _mesh_size(it[1])]
            for it in out.items
            if it[0] in ("Cliffs", "Stacks", "Rocks")
        ],
        dtype=float,
    ).reshape(-1, 4)
    rock_r = rock[:, 3] / 2
    rock_top = rock[:, 2] + rock[:, 3]
    cliffs = cKDTree(rock[:, :2]) if len(rock) else None
    reach_r = float(rock_r.max()) if len(rock) else 0.0
    best = None
    for (ex, ey), dz, dist in zip(pts, deck, d, strict=True):
        # The last `own` m are the landmark's own ground, garden or stones.
        # From 2 m out, every ~5 m: at 40 samples from 4% the first was 24 m away, past the
        # rock beside the eye.
        t = np.linspace(
            min(0.5, 1 / dist), max(0.05, 1 - own / dist), int(np.clip(dist / 5, 40, 200))
        )
        sx, sy = ex + (tx - ex) * t, ey + (ty - ey) * t
        ground = g.z(sx, sy)
        near_trees = [
            [j for j in h if np.hypot(*(stem[j] - (sx[k], sy[k]))) < crown[j]]
            for k, h in enumerate(tree.query_ball_point(np.column_stack([sx, sy]), 9.0))
        ]
        near_cliffs = None
        if cliffs is not None:
            near_cliffs = cliffs.query_ball_point(np.column_stack([sx, sy]), reach_r)
            near_cliffs = [
                [j for j in h if np.hypot(rock[j, 0] - sx[k], rock[j, 1] - sy[k]) < rock_r[j]]
                for k, h in enumerate(near_cliffs)
            ]
        for rung, lift in enumerate(lifts):
            # From the deck where the road is raised: from the ground, feat_deadfall's eye
            # stood under a causeway 2 m up (g6h3).
            ez = max(float(g.z(ex, ey)), float(dz)) + lift
            sz = ez + (tz - ez) * t
            blocked = int(np.sum(ground > sz - 0.6))
            for k, near in enumerate(near_trees):
                blocked += any(low[j] + 1 < sz[k] < top[j] for j in near)
            if near_cliffs is not None:
                blocked += sum(
                    1 for k, h in enumerate(near_cliffs) if any(sz[k] < rock_top[j] for j in h)
                )
            score = (blocked, rung, abs(dist - want))
            if best is None or score < best[0]:
                best = (score, [float(ex), float(ey), float(ez)])
            if not blocked:
                break
    if best is None or (strict and best[0][0]):
        return None
    if best[0][0]:
        print(f"view: no clear sight of ({tx:.0f}, {ty:.0f}), {best[0][0]} blocked", flush=True)
    return [best[1], [tx, ty, tz]]


def seated_boulder_z(g, x, y, z, radius, yaw, pitch, roll):
    """Lower a winter rock's nominal base until its posed footprint meets the landscape.

    Radius is half the known mesh span (not measured per-vertex contact). Check the centre,
    corners and edge midpoints. Don't turn a rock over a large drop into a buried sliver.
    """
    yaw, pitch, roll = map(math.radians, (yaw, pitch, roll))
    cy, sy = math.cos(yaw), math.sin(yaw)
    cp, sp = math.cos(pitch), math.sin(pitch)
    cr, sr = math.cos(roll), math.sin(roll)
    # Unreal rotator's local X and Y axes in world space.
    forward = (cp * cy, cp * sy, sp)
    right = (sr * sp * cy - cr * sy, sr * sp * sy + cr * cy, -sr * cp)
    limit = z
    for u in (-radius, 0.0, radius):
        for v in (-radius, 0.0, radius):
            dx, dy, dz = (u * a + v * b for a, b in zip(forward, right, strict=True))
            limit = min(limit, g.surface(x + dx, y + dy) - dz - 0.06)
    return limit if z - limit <= 0.5 * radius else None


def rocks(out, g, bio, road, rng):
    """Scatter each biome's rocks near the road: tried in proportion to its share of the road,
    kept where the ground suits them and nothing else stands."""
    out.group("Rocks", cull=180000)
    line = road.line[::25]
    kinds = bio.best(line[:, 0], line[:, 1])
    shore = g.at(g.inland, line[:, 0], line[:, 1])
    kinds = np.where(shore < 250, "coast_" + kinds, kinds)
    taken = []  # (x, y, radius)
    placed = {}
    for key in sorted(set(kinds)):
        biome = key.removeprefix("coast_")
        km = (kinds == key).sum() * 25 / 1000
        sets = ROCKS.get(biome, []) + (ROCKS["coast"] if key.startswith("coast_") else [])
        for mesh, size, (s0, s1), near, per_km, steep, high in sets:
            want = int(per_km * km)
            tries, got, emitted = want * 40, 0, 0
            at = line[kinds == key]
            for _ in range(tries):
                if got >= want:
                    break
                p = at[rng.integers(len(at))]
                far = near + rng.exponential(120 if size > 10 else 60)
                a = rng.uniform(0, 2 * math.pi)
                x, y = p[0] + far * math.cos(a), p[1] + far * math.sin(a)
                scale = rng.uniform(s0, s1)
                r = size * scale * 0.5
                z = float(g.z(x, y))
                if z < (0.0 if mesh.endswith("beach_rocks") or "beach_rock" in mesh else 1.5):
                    continue
                if (
                    road.dist(x, y) < r + 8
                    or float(road.rail_dist(x, y)) < r + RAIL_CLEAR_PAD
                    or (bio.best(x, y) != biome and biome != "coast")
                ):
                    continue
                if biome == "coast" and g.at(g.inland, x, y) > 60:
                    continue
                slope = float(g.at(g.slope, x, y))
                if steep and slope < 0.35:
                    continue
                if high and float(g.at(g.prominence, x, y)) < 4:
                    continue
                if any(math.hypot(x - tx, y - ty) < r + tr for tx, ty, tr in taken):
                    continue
                taken.append((x, y, r))
                # Sink deeper on steep cliff slopes (sampling 8 rim points) so no boulder floats
                # proud of Vael's steep mountain walls.
                rim = [(-r, -r), (-r, 0), (-r, r), (0, -r), (0, r), (r, -r), (r, 0), (r, r)]
                z = float(min(g.z(x + dx, y + dy) for dx, dy in rim))
                sink_frac = 0.24 if slope > 0.35 else 0.14
                yaw = rng.uniform(0, 360)
                pitch, roll = rng.uniform(-4, 4), rng.uniform(-4, 4)
                base = z - size * scale * sink_frac
                got += 1  # Consume the original placement slot even if the footprint fails.
                if biome == "snow" and mesh in WINTER_BOULDER_RADIUS:
                    radius = WINTER_BOULDER_RADIUS[mesh] * scale
                    base = seated_boulder_z(g, x, y, base, radius, yaw, pitch, roll)
                    if base is None:
                        continue
                out.add(
                    "Rocks",
                    mesh,
                    x,
                    y,
                    base,
                    yaw,
                    scale,
                    pitch,
                    roll,
                    mark=(150, 140, 130) if size > 10 else (90, 85, 80),
                )
                emitted += 1
            name = mesh.rsplit("/", 1)[1]
            placed[name] = placed.get(name, 0) + emitted
    print(f"rocks: {sum(placed.values())} {placed}", flush=True)
    return taken


# Cliffs on the steep ground (13 Nov, the AAA review: "place Nanite cliff meshes along slope
# contours, sunk 30% and yawed to the aspect, and scree on the talus below"): per biome, the
# slope they need, how many at most, the faces (key, size m, scale range) and the scree.
CLIFFS = {
    "mountain": (
        0.34,
        5400,
        [
            (ms("mountain", "sharp_cliff"), 18.9, (1.0, 2.2)),
            (ms("mountain", "huge_icelandic_volcanic_cliff"), 15.6, (1.1, 2.5)),
            (ms("coast", "granite_cliff_rivav"), 29.6, (0.8, 1.5)),
            (ms("mountain", "massive_tundra_rock_formation"), 26.4, (0.7, 1.4)),
        ],
        [
            (ms("mountain", "volcanic_scree"), 2.2, (2.0, 4.2)),
            (ms("mountain", "limestone_rocks"), 2.9, (1.5, 3.2)),
        ],
    ),
    "snow": (
        0.34,
        4800,
        [
            (ms("mountain", "huge_icelandic_volcanic_cliff"), 29.0, (0.9, 1.8)),
            (f"{WINTER_ROCKS}/SM_Rock_01", 10.9, (1.1, 2.2)),
            (ms("coast", "granite_cliff_rivav"), 29.6, (0.8, 1.5)),
        ],
        [
            (f"{WINTER_ROCKS}/SM_Rock_12", 2.6, (0.8, 1.5)),
        ],
    ),
    "heath": (
        0.22,
        7500,
        [
            # Closed 360-degree rock outcrops only so Moor hillsides never expose hollow backs
            # or pale undersides of 1-sided Megascans plates/cliffs.
            (f"{ROCK_PACK}/SM_Rock_A", 14.7, (0.45, 1.0)),
            (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.55, 1.2)),
            (ms("coast", "huge_nordic_coastal_cliff"), 13.7, (0.5, 1.0)),
        ],
        [(ms("mountain", "tundra_boulder"), 2.9, (0.8, 1.8))],
    ),
    "forest": (
        0.55,
        450,
        [(ms("forest", "nordic_forest_cliff_large"), 13.3, (0.9, 1.6))],
        [(ms("forest", "mossy_rocks"), 3.0, (1.0, 2.0))],
    ),
}
CLIFF_REACH = 1800.0  # m from the road: past it, no one sees a face's detail
# Sea stacks off the cliffed shores (make_chain's SEA_CLIFF on the hub, the Moor's and Vael's
# cliffs): (mesh, size m, scale range); how far out (m); how high the shore must stand within
# STACK_TOP[1] m; most of them; and rocks heaped at the cliff's foot.
# (mesh, size m, height m, scale range): heights from the FBX bounds (out/qa/probe/fbx_bounds.py),
# as v45 sank each by a share of its length and buried the flat beach slabs it stood (13 Nov).
# Freestanding sea stacks need closed 360-degree monoliths (1-sided cliff slabs show open backs).
STACKS = [
    (ms("coast", "huge_nordic_coastal_cliff"), 13.7, 8.9, (2.5, 4.0)),
]
STACK_FOOT = [
    (ms("coast", "nordic_beach_rock_formation"), 7.1, 3.0, (1.0, 2.0)),
    (ms("coast", "nordic_beach_boulder_venjcjyqx"), 5.15, 1.9, (1.2, 2.6)),
]
# Rock on the sea cliffs' faces: coastal cliffs scaled to the face's height, base in the
# water, facing the sea, packed along the shore. volcanic_dolerite_cliff is one-sided and read
# as floating shards from the road above (feat_pch_coast, v141), so only closed cliff scans go here.
# granite_cliff_rivav is also one-sided; its two open-back faces in the Big Sur turnout window
# are repaired below (#980), the rest stay for the other coasts.
# Not large_nordic_coastal_cliff: it's a low one-sided slab, 6.5 m wide, 2.9 deep and only 2.2 m
# tall (its Fab metadata; this list had 4.5). Scaled up to fill a 25 m face, it lay along the
# foot 30 m long, jutting 14 m out over the drop with its pale open back showing (the user, 1 Dec:
# floating rocks "parallel to the cliff edge and only extended outwards"; v215 sea_cliffs).
SEA_FACES = [
    (ms("coast", "granite_cliff_rivav"), 29.6, 16.7),
    (ms("coast", "huge_nordic_coastal_cliff"), 13.7, 8.9),
]
# Big Sur turnout sea window (#980): the two granite_cliff_rivav faces visible from
# feat_coast_rails_turnout and its 20 m-ahead reverse view show their hollow backs as floating
# shards in the gap. Swap just those placements to the closed huge_nordic_coastal_cliff (same
# warm coast limestone as the surrounding walls), scaled by its real 8.9 m height. Packing and
# rng draws stay as the original slot, so only these two placements change.
SEA_FACE_REPAIR = {
    (854.0, 4830.0): ms("coast", "huge_nordic_coastal_cliff"),
    (854.0, 4858.0): ms("coast", "huge_nordic_coastal_cliff"),
}
SEA_FACE_REPAIR_TALL = 8.9  # m, huge_nordic_coastal_cliff's real height
SEA_FACES_MOST = 3600
STACK_OUT = (30.0, 250.0)
STACK_TOP = (12.0, 150.0)
STACK_MOST = 90
RING = [i * math.pi / 4 for i in range(8)]  # bearings a rock's footprint is sampled at
STACK_BIOMES = ("meadow", "heath", "mountain")  # not "town": the harbour stays clear
CLIFF_STEP = 3  # ground samples (7 m) between candidates


def cliffs(out, g, bio, road, rng, taken):
    """Rock faces where the ground is steep, packed along the slope so they read as one wall,
    each with scree spilled below it; none within reach of the road's edge."""
    out.group("Cliffs", cull=0)
    s = CLIFF_STEP
    h, slope = g.h[::s, ::s], g.slope[::s, ::s]
    gy, gx = np.gradient(g.h, g.spacing)
    gx, gy = gx[::s, ::s], gy[::s, ::s]
    idx = (np.arange(h.shape[0]) * s - (g.n - 1) / 2) * g.spacing
    y, x = np.meshgrid(idx, idx, indexing="ij")
    pick = (slope > 0.38) & (h > 6) & (g.inland[::s, ::s] > 35)
    x, y, h, slope, gx, gy = (a[pick] for a in (x, y, h, slope, gx, gy))
    near = road.dist(x, y)
    keep = near < CLIFF_REACH
    x, y, slope, gx, gy, near = (a[keep] for a in (x, y, slope, gx, gy, near))
    kinds = bio.best(x, y)
    cell = 12.0  # m: the spatial hash's cell for the spacing test
    grid = {}

    def free(px, py, r):
        cx, cy = int(px // cell), int(py // cell)
        span = int(r // cell) + 3
        for i in range(cx - span, cx + span + 1):
            for j in range(cy - span, cy + span + 1):
                for qx, qy, qr in grid.get((i, j), ()):
                    if math.hypot(px - qx, py - qy) < 0.50 * (r + qr):
                        return False
        return True

    def claim(px, py, r):
        grid.setdefault((int(px // cell), int(py // cell)), []).append((px, py, r))

    for tx, ty, tr in taken:
        claim(tx, ty, tr)
    counts = {}
    # Prioritize steep canyon walls (slope > 0.65) and slopes closest to the road so dramatic
    # faces like feat_turbines' canyon get rock meshes before the biome budget runs out (G5).
    steep_bonus = np.where(slope > 0.65, -220.0, 0.0)
    order = np.argsort(near + steep_bonus + rng.uniform(0.0, 140.0, len(near)))
    for k in order:
        biome = str(kinds[k])
        if biome not in CLIFFS:
            continue
        need, most, faces, scree = CLIFFS[biome]
        if slope[k] < need or counts.get(biome, 0) >= most:
            continue
        mesh, size, (s0, s1) = faces[rng.integers(len(faces))]
        # Flat horizontal rock plates read as protruding shelves on vertical canyon walls
        # (feat_turbines, v144): swap to a vertical cliff face when slope > 1.0.
        if slope[k] > 1.0 and "icelandic_rock_plates" in mesh and len(faces) > 1:
            vert = [f for f in faces if "icelandic_rock_plates" not in f[0]]
            mesh, size, (s0, s1) = vert[rng.integers(len(vert))]
        scale = rng.uniform(s0, s1) * (1 + 0.4 * min(slope[k] - need, 1))
        r = size * scale * 0.5
        if near[k] < r + 7 or not free(x[k], y[k], r):
            continue
        if float(road.rail_dist(x[k], y[k])) < r + RAIL_CLEAR_PAD:
            continue
        claim(x[k], y[k], r)
        counts[biome] = counts.get(biome, 0) + 1
        # Facing downhill (the aspect), give or take; sunk by about a third into the slope.
        # Clamp `base` to within 0.25 * size * scale of the center height: on steep canyon walls
        # (slope 2..4 in feat_turbines), min(g.z(x±r, y±r)) dropped 40-60 m below the center and
        # buried every cliff face completely underground (G5).
        down = math.degrees(math.atan2(-gy[k], -gx[k]))
        cz = float(g.z(x[k], y[k]))
        low = float(min(g.z(x[k] + dx, y[k] + dy) for dx in (-r, r) for dy in (-r, r)))
        base = max(low, cz - size * scale * 0.25)
        yaw = down + rng.uniform(-30, 30)
        pitch, roll = rng.uniform(-6, 6), rng.uniform(-6, 6)
        z = base - size * scale * 0.3
        if biome == "snow" and mesh in WINTER_BOULDER_RADIUS:
            radius = WINTER_BOULDER_RADIUS[mesh] * scale
            z = seated_boulder_z(g, x[k], y[k], z, radius, yaw, pitch, roll)
        # Vael's mountain walls are carried by the landscape Rock's bedding planes now: the
        # mountain cliff-face props read as pasted-on shells and slabs against that wall
        # (art-direction row 8), so leave the faces out and keep only the scree below. The claim,
        # count and rng draws still run, so the scree heaps stay exactly where they were.
        if z is not None and biome != "mountain":
            out.add("Cliffs", mesh, x[k], y[k], z, yaw, scale, pitch, roll, mark=(170, 160, 150))
        # Scree: two to four heaps down the fall line from the face's foot, laid on the slope:
        # facing downhill (within 20 degrees) and pitched down it. Laid level and sunk by 15%,
        # a 4 m slab on a 45 degree slope stood out of it as a shelf (Vael, v91-v95, G8).
        fall = np.array([-gx[k], -gy[k]]) / max(math.hypot(gx[k], gy[k]), 1e-6)
        lie = math.degrees(math.atan(math.hypot(gx[k], gy[k])))
        for _ in range(rng.integers(2, 5)):
            smesh, ssize, (t0, t1) = scree[rng.integers(len(scree))]
            d = r * rng.uniform(0.7, 1.6)
            side = rng.uniform(-0.8, 0.8) * r
            sx = x[k] + fall[0] * d - fall[1] * side
            sy = y[k] + fall[1] * d + fall[0] * side
            if road.dist(sx, sy) < 10:
                continue
            ss = rng.uniform(t0, t1)
            # One draw, as the old random yaw was, so the rest of the dressing is unchanged.
            turn = rng.uniform(-20, 20)
            yaw, pitch = down + turn, -lie * math.cos(math.radians(turn))
            base = g.z(sx, sy) - ssize * ss * 0.25
            if biome == "snow" and smesh in WINTER_BOULDER_RADIUS:
                radius = WINTER_BOULDER_RADIUS[smesh] * ss
                base = seated_boulder_z(g, sx, sy, base, radius, yaw, pitch, 0.0)
                if base is None:
                    continue
            out.add(
                "Cliffs",
                smesh,
                sx,
                sy,
                base,
                yaw,
                ss,
                pitch,
                0.0,
                mark=(120, 115, 110),
            )
    print(f"cliffs: {counts}", flush=True)


# The Moor's tors (art-direction fix 10): weathered rock breaking its smooth painted hillsides.
TOR_BOX = (3000.0, 10000.0, -6400.0, -200.0)  # m: x from, x to, y from, y to
TOR_SLOPE, TOR_LOW = 0.55, 40.0  # on slopes past this, above this height (m)
TOR_STEEPEST = 0.7  # and no steeper (35°): past it a rock hangs off the face with a shadow under it
TOR_SPACING, TOR_REACH, TOR_MOST = 36.0, (14.0, 120.0), 3500
TOR_NEAR, TOR_NEAR_SPACING = 90.0, 18.0  # m from the road: closer set, where it's seen
# Into the slope, so a rock breaks out of it rather than sitting on it: a centre-pivoted mesh
# keeps its centre TOR_PROUD half-heights out, a base-pivoted one sinks TOR_SINK of its size.
TOR_PROUD, TOR_SINK = 0.1, 0.25
TOR_WIDE, TOR_FLAT = 1.5, 0.7  # along the contour and out of the slope: a ledge, not a ball
# (mesh, size m, scale range); a tor is one of the first and two to five of the rest.
TOR_CROWNS = [
    (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.5, 0.9)),
    (f"{ROCK_PACK}/SM_Rock_A", 14.7, (0.3, 0.55)),
]
TOR_STONES = [
    (ms("mountain", "tundra_boulder"), 2.9, (0.8, 1.9)),
    (f"{ROCK_PACK}/SM_Rock_C", 9.6, (0.2, 0.35)),
]


def moor_tors(out, g, road, rng):
    """Clusters of rock standing out of the Moor's slopes within sight of the road: a crown
    and stones run out down the slope, leant with it and half bedded in it like broken ledges
    (cliffs' faces there were wholly under the hillside). The steep faces stay bare. It draws
    from its own stream and reads nothing placed before it, so it can be placed on its own."""
    out.group("MoorTors", cull=0)
    idx = (np.arange(g.n) - (g.n - 1) / 2) * g.spacing
    y, x = np.meshgrid(idx, idx, indexing="ij")
    x0, x1, y0, y1 = TOR_BOX
    pick = (x > x0) & (x < x1) & (y > y0) & (y < y1)
    pick &= (g.slope > TOR_SLOPE) & (g.slope <= TOR_STEEPEST) & (g.h > TOR_LOW)
    x, y = x[pick], y[pick]
    near = road.dist(x, y)
    keep = (near > TOR_REACH[0]) & (near < TOR_REACH[1])
    x, y, near = x[keep], y[keep], near[keep]
    taken, tors = {}, 0
    gy, gx = np.gradient(g.h, g.spacing)

    def seat(px, py, mesh, size, scale):
        # Its whole footprint, not just its middle: a rock mustn't overhang a steeper face.
        r = 0.5 * size * scale * TOR_WIDE
        ring = ((0, 0), (r, 0), (-r, 0), (0, r), (0, -r))
        if any(g.at(g.slope, px + u, py + v) > TOR_STEEPEST for u, v in ring):
            return False
        dx, dy = g.at(gx, px, py), g.at(gy, px, py)
        lie = math.degrees(math.atan(math.hypot(dx, dy)))
        down = math.degrees(math.atan2(-dy, -dx))
        turn = rng.uniform(-20, 20)
        flat, steep = scale * TOR_FLAT, 1.0 / math.cos(math.radians(lie))
        if mesh in MESH_PIVOT_Z:  # add() lifts it by its half height
            z = g.surface(px, py) + (TOR_PROUD * steep - 1.0) * MESH_PIVOT_Z[mesh] * flat
        else:
            z = g.surface(px, py) - size * flat * TOR_SINK * steep
        pitch = -0.9 * lie * math.cos(math.radians(turn))
        roll = rng.uniform(-8, 8)
        scales = (scale, scale * TOR_WIDE, flat)
        out.add("MoorTors", mesh, px, py, z, down + turn, scales, pitch, roll, mark=(150, 140, 130))
        return True

    for k in np.argsort(near + rng.uniform(0.0, 120.0, len(near))):
        px, py = float(x[k]), float(y[k])
        cx, cy = int(px // TOR_SPACING), int(py // TOR_SPACING)
        spacing = TOR_SPACING
        if near[k] < TOR_NEAR:
            spacing = TOR_NEAR_SPACING
        pz = float(g.surface(px, py))
        if any(
            math.hypot(px - qx, py - qy, pz - qz) < spacing
            for i in (cx - 1, cx, cx + 1)
            for j in (cy - 1, cy, cy + 1)
            for qx, qy, qz in taken.get((i, j), ())
        ):
            continue
        if float(road.rail_dist(px, py)) < 10.0 + RAIL_CLEAR_PAD:
            continue
        mesh, size, scales = TOR_CROWNS[rng.integers(len(TOR_CROWNS))]
        scale = rng.uniform(*scales)
        if not seat(px, py, mesh, size, scale):
            continue
        taken.setdefault((cx, cy), []).append((px, py, pz))
        for _ in range(rng.integers(2, 6)):
            mesh, size2, scales = TOR_STONES[rng.integers(len(TOR_STONES))]
            a, d = rng.uniform(0, 2 * math.pi), rng.uniform(0.3, 0.9) * size * scale
            sx, sy = px + math.cos(a) * d, py + math.sin(a) * d
            if road.dist(sx, sy) > TOR_REACH[0]:
                seat(sx, sy, mesh, size2, rng.uniform(*scales))
        tors += 1
        if tors >= TOR_MOST:
            break
    rocks = sum(1 for i in out.items if i[0] == "MoorTors")
    print(f"moor_tors: {rocks} rocks in {tors} tors of {len(near)} sites", flush=True)


OUTCROP_AT = (5960.0, -4462.0, 120.0)  # m: the outcrop mesh's origin, inside the mound


def moor_hill(out, g, road):
    """The outcrop that makes the mound beside the Moor road a rocky hill (moor_outcrop)."""
    out.group("MoorOutcrop", cull=0)
    points, normals, tris, share = moor_outcrop.build(
        lambda x, y: rock_seat.surface(g.h, g.spacing, x, y),
        lambda x, y: np.reshape(road.dist(np.ravel(x), np.ravel(y)), np.shape(x)),
    )
    mesh = gltf_writer.Mesh()
    moor_outcrop.fill(mesh.part("moor_rock"), points, normals, tris, OUTCROP_AT)
    out.gltf("moor_outcrop", mesh)
    out.add("MoorOutcrop", "moor_outcrop", *OUTCROP_AT)
    before = len(out.items)
    # The rocks that stood on the bare mound would stick out of the outcrop in slivers.
    out.items = rock_seat.clear_of(
        out.items, rock_seat.load_shapes(), points[share > 0.15][:, :2], 0.6
    )
    print(
        f"moor_hill: {len(points)} points, {len(tris)} triangles, "
        f"{before - len(out.items)} rocks in its way dropped",
        flush=True,
    )


def closed_banks(items, meshes):
    """`items` with every snow_embankment as a rocky_snow_pile of the bank's length and height.
    The bank is a scanned slope: its back edge is open 0.9 m up, and beside a road the ground
    never rises enough to bury it, so it stood there as a tilted slab. The pile is whole."""
    pile = ms("mountain", "rocky_snow_pile")
    out, count = [], 0
    for r in items:
        if not meshes.get(r[1], r[1]).endswith("/SM_snow_embankment"):
            out.append(r)
            continue
        # From the spot, not a random stream, so no two neighbours match and nothing else moves.
        a, b, c = np.random.default_rng([SEED, 42, *(int(v) & 0xFFFFFF for v in r[2:4])]).random(3)
        s = float(np.max(r[6]))
        size = [round(s * v, 3) for v in (0.75 + 0.35 * a, 0.5 + 0.15 * b, 0.36 + 0.2 * c)]
        out.append([r[0], pile, *r[2:5], r[5], size, *r[7:]])
        meshes[pile] = pile
        count += 1
    print(f"closed_banks: {count} snow banks", flush=True)
    return out


def seat_rest(items, g, bio):
    """`items` with every rock that hangs off the Moor (seat_moor has that) bedded or dropped.
    Not the sea cliffs' Rock_A and Rock_C, which stand on one another (_cliff_stack), nor the
    open back of a sea stack, which faces away from every road."""
    shapes = rock_seat.load_shapes()
    stacked = [r[0] == "Cliffs" and r[1] in (CLIFF_SMALL[0], CLIFF_TALL[0]) for r in items]
    rest = [r for r, s in zip(items, stacked, strict=True) if not s]

    def ground(x, y):
        return np.maximum(rock_seat.surface(g.h, g.spacing, x, y), 0.0)

    def rule(item, shape, land):
        if item[0] == "Stacks":
            shape = {"rim": shape["rim"], "top": shape["top"]}
        return rock_seat.seat_hung(item, shape, land)

    kept, counts = rock_seat.seat_all(
        rest, shapes, ground, lambda x, y: bio.best(x, y) != "heath", rule
    )
    for (group, mesh), row in sorted(counts.items()):
        if row["hung"] or row["dropped"]:
            print(f"seat_rest: {group} {mesh}: {row}", flush=True)
    return kept + [r for r, s in zip(items, stacked, strict=True) if s]


def seat_moor(items, g, bio, shapes=None):
    """`items` with every Moor rock (rock_seat.GROUPS on the heath) bedded on its lowest side or
    dropped, and the counts. It runs last, on what was placed, so no other stream moves."""
    kept, counts = rock_seat.seat_all(
        items,
        shapes or rock_seat.load_shapes(),
        lambda x, y: np.maximum(rock_seat.surface(g.h, g.spacing, x, y), 0.0),  # the sea's top
        lambda x, y: bio.best(x, y) == "heath",
    )
    for (group, mesh), row in sorted(counts.items()):
        print(f"seat_moor: {group} {mesh}: {row}", flush=True)
    return kept, counts


def sea_stacks(out, g, bio, road, rng):
    """Stacks standing in the sea off the cliffed shores, within sight of the road, and rocks
    heaped at those cliffs' feet."""
    out.group("Stacks", cull=0)
    top = ndimage.maximum_filter(g.h, int(2 * STACK_TOP[1] / g.spacing) + 1)
    s = 4
    idx = (np.arange(0, g.n, s) - (g.n - 1) / 2) * g.spacing
    y, x = np.meshgrid(idx, idx, indexing="ij")
    sea, high = g.sea[::s, ::s], top[::s, ::s]
    pick = (sea > STACK_OUT[0]) & (sea < STACK_OUT[1]) & (high > STACK_TOP[0])
    foot = (g.inland[::s, ::s] > 0) & (g.inland[::s, ::s] < 12) & (high > STACK_TOP[0])
    placed = []
    counts = {"stacks": 0, "foot": 0}
    for kind, mask, meshes, most, sink in (
        ("stacks", pick, STACKS, STACK_MOST, 0.05),
        ("foot", foot, STACK_FOOT, STACK_MOST * 3, 0.2),
    ):
        px, py = x[mask], y[mask]
        keep = road.dist(px, py) < CLIFF_REACH
        keep &= np.isin(bio.best(px, py), STACK_BIOMES)
        px, py = px[keep], py[keep]
        # Nearest the road first, jittered by a hash of the spot, and each stack's draws seeded
        # by where it stands: a road moved on one island no longer reshuffles every coast's stacks
        # (v214's new Vael climb emptied the sea_cliffs view, 1 Dec).
        jitter = np.modf(np.abs(np.sin(px * 12.9898 + py * 78.233)) * 43758.5453)[0]
        for k in np.argsort(road.dist(px, py) + 120.0 * jitter, kind="stable"):
            if counts[kind] >= most:
                break
            own = np.random.default_rng([SEED, 41, int(px[k]) & 0xFFFFFF, int(py[k]) & 0xFFFFFF])
            mesh, size, tall, (s0, s1) = meshes[own.integers(len(meshes))]
            scale = own.uniform(s0, s1)
            r = size * scale * 0.5
            if road.dist(px[k : k + 1], py[k : k + 1])[0] < r + 15:
                continue
            if any(math.hypot(px[k] - qx, py[k] - qy) < 1.2 * (r + qr) for qx, qy, qr in placed):
                continue
            base = float(g.z(px[k], py[k])) - tall * scale * sink
            if kind == "foot":
                # On the lowest ground under it, so no side hangs over the drop to the sea; and
                # none where that ground falls away by over half its height, as it's on the face
                # rather than at its foot (v215: 35 of 85 foot rocks hung over a 2 m+ gap).
                ring = [g.z(px[k] + r * math.cos(a), py[k] + r * math.sin(a)) for a in RING]
                low = min(float(z) for z in ring)
                if base - low > 0.5 * tall * scale:
                    continue
                base = min(base, low - tall * scale * sink)
            placed.append((px[k], py[k], r))
            counts[kind] += 1
            out.add(
                "Stacks",
                mesh,
                px[k],
                py[k],
                base,
                own.uniform(0, 360),
                scale,
                own.uniform(-4, 4),
                own.uniform(-4, 4),
                mark=(150, 145, 140),
            )
    print(f"sea stacks: {counts}", flush=True)
    return placed + sea_faces(out, g, bio, road, rng, placed)


def sea_faces(out, g, bio, road, rng, taken):
    """Rock along the sea cliffs: where the ground within 40 m of the water is steep and stands
    over 10 m, a coastal cliff scaled to that height, its base below the waterline, facing the
    sea, each overlapping the last so they read as one wall."""
    s = 2
    h = g.h[::s, ::s]
    top = ndimage.maximum_filter(h, int(2 * 40 / (g.spacing * s)) + 1)
    gy, gx = np.gradient(g.h, g.spacing)
    gx, gy = gx[::s, ::s], gy[::s, ::s]
    idx = (np.arange(h.shape[0]) * s - (g.n - 1) / 2) * g.spacing
    y, x = np.meshgrid(idx, idx, indexing="ij")
    inland = g.inland[::s, ::s]
    pick = (inland > 0) & (inland < 25) & (top > 10) & (g.slope[::s, ::s] > 0.4)
    x, y, top, gx, gy = (a[pick] for a in (x, y, top, gx, gy))
    keep = (road.dist(x, y) < CLIFF_REACH) & np.isin(bio.best(x, y), STACK_BIOMES)
    x, y, top, gx, gy = (a[keep] for a in (x, y, top, gx, gy))
    cell = 12.0
    grid = {}
    for tx, ty, tr in taken:
        grid.setdefault((int(tx // cell), int(ty // cell)), []).append((tx, ty, tr))
    placed = []
    for k in rng.permutation(len(x)):
        if len(placed) >= SEA_FACES_MOST:
            break
        mesh, size, tall = SEA_FACES[int(rng.integers(len(SEA_FACES)))]
        grow = rng.uniform(1.12, 1.42)
        scale = float(np.clip(top[k] / tall * grow, 0.95, 4.8))
        r = size * scale * 0.5
        if road.dist(x[k : k + 1], y[k : k + 1])[0] < r + 6:
            continue
        cx, cy = int(x[k] // cell), int(y[k] // cell)
        span = int(r // cell) + 3
        if any(
            math.hypot(x[k] - qx, y[k] - qy) < 0.46 * (r + qr)
            for i in range(cx - span, cx + span + 1)
            for j in range(cy - span, cy + span + 1)
            for qx, qy, qr in grid.get((i, j), ())
        ):
            continue
        grid.setdefault((cx, cy), []).append((x[k], y[k], r))
        placed.append((x[k], y[k], r))
        down = math.degrees(math.atan2(-gy[k], -gx[k]))
        out_mesh, out_scale = mesh, scale
        if mesh.endswith("/SM_granite_cliff_rivav"):
            for (rx, ry), repair_mesh in SEA_FACE_REPAIR.items():
                if math.hypot(x[k] - rx, y[k] - ry) < 0.5:
                    out_mesh = repair_mesh
                    out_scale = float(np.clip(top[k] / SEA_FACE_REPAIR_TALL * grow, 0.95, 4.8))
                    break
        out.add(
            "Stacks",
            out_mesh,
            x[k],
            y[k],
            min(float(g.z(x[k], y[k])), 0.0) - 2.0,
            down + rng.uniform(-25, 25),
            out_scale,
            rng.uniform(-4, 4),
            rng.uniform(-4, 4),
            mark=(160, 150, 140),
        )
    print(f"sea faces: {len(placed)}", flush=True)
    return placed


def turbines(out, g, bio, road, rng, taken):
    """A wind farm on The Moor's high ground, a few hundred metres off the road, all facing the
    westerly."""
    out.group("Turbines", cull=0)
    out.gltf("turbine_tower", turbine_tower())
    out.gltf("turbine_rotor", turbine_rotor())
    line = road.line[::20]
    moor = line[bio.best(line[:, 0], line[:, 1]) == "heath"]
    spots = []
    for _ in range(6000):
        p = moor[rng.integers(len(moor))]
        a, d = rng.uniform(0, 2 * math.pi), rng.uniform(180, 900)
        x, y = p[0] + d * math.cos(a), p[1] + d * math.sin(a)
        if bio.best(x, y) != "heath" or g.at(g.inland, x, y) < 150 or road.dist(x, y) < 160:
            continue
        if float(g.at(g.slope, x, y)) > 0.2 or any(
            math.hypot(x - sx, y - sy) < 380 for sx, sy, _ in spots
        ):
            continue
        if any(math.hypot(x - tx, y - ty) < tr + 25 for tx, ty, tr in taken):
            continue
        spots.append((x, y, float(g.at(g.prominence, x, y))))
    spots.sort(key=lambda s: -s[2])
    spots = spots[:14]
    for x, y, _ in spots:
        z = float(g.z(x, y))
        yaw = 180 + rng.uniform(-6, 6)  # the rotor (+X) into the wind from the west
        out.add("Turbines", "turbine_tower", x, y, z - 0.5, yaw, mark=(255, 255, 255))
        c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
        hx, hy = x + c * 6.6, y + s * 6.6
        out.spin.append(
            [
                "turbine_rotor",
                round(hx * 100, 1),
                round(hy * 100, 1),
                round(z * 100 + HUB + 50, 1),
                round(yaw, 2),
                round(rng.uniform(70, 95), 1),
                round(rng.uniform(0, 120), 1),
            ]
        )
        taken.append((x, y, 45))
    print(f"turbines: {len(spots)}", flush=True)
    if spots:  # from the road nearest a turbine, looking up at its hub
        x, y, _ = spots[0]
        view = road_view(out, g, road, (x, y, float(g.z(x, y)) + 60), (80.0, 1500.0), 300.0)
        if view:
            out.views.append(["feat_turbines", *view])
    return [(x, y) for x, y, _ in spots]


def power_line(out, g, road, rng, taken, name, a, b, side, line=None):
    """Pylons ~280 m apart, set off the road by `side` m (left of the riding direction) along its
    points a..b (metres along `line`, the default route if None), and the cables between them as
    one mesh built where it stands."""
    line = road.line if line is None else line
    n = len(line)
    idx = np.arange(a, b) % n
    smooth = np.column_stack(
        [ndimage.uniform_filter1d(line[:, k], 1500, mode="wrap")[idx] for k in range(2)]
    )
    d = np.gradient(smooth, axis=0)
    d /= np.linalg.norm(d, axis=1, keepdims=True)
    off = smooth + np.column_stack([-d[:, 1], d[:, 0]]) * side
    seg = np.r_[0, np.cumsum(np.linalg.norm(np.diff(off, axis=0), axis=1))]
    towers = []
    for s in np.arange(0, seg[-1], 280):
        x, y = (np.interp(s, seg, off[:, k]) for k in range(2))
        # Clear of the road and above the sea: slide along a little, or leave a gap.
        for nudge in (0, 40, -40, 80, -80):
            xx = x + nudge * d[min(np.searchsorted(seg, s), len(d) - 1), 0]
            yy = y + nudge * d[min(np.searchsorted(seg, s), len(d) - 1), 1]
            if (
                road.dist(xx, yy) > 30
                and float(g.z(xx, yy)) > 2
                and not any(math.hypot(xx - tx, yy - ty) < tr + 10 for tx, ty, tr in taken)
            ):
                towers.append((xx, yy, float(g.z(xx, yy))))
                break
    if len(towers) < 3:
        return
    mesh = gltf_writer.Mesh()
    cable = mesh.part("cable")
    ox, oy, oz = towers[0]
    yaws = []
    for i, (x, y, _z) in enumerate(towers):
        p = towers[max(i - 1, 0)]
        q = towers[min(i + 1, len(towers) - 1)]
        yaws.append(math.degrees(math.atan2(q[1] - p[1], q[0] - p[0])))
        out.add("Pylons", "pylon", x, y, towers[i][2] - 0.3, yaws[-1], mark=(230, 200, 60))
        taken.append((x, y, 12))

    def attach(i, across, up):
        x, y, z = towers[i]
        r = math.radians(yaws[i])
        return (
            (x - ox - math.sin(r) * across) * 100,
            (y - oy + math.cos(r) * across) * 100,
            (z - 0.3 - oz + up - 2.2) * 100,
        )

    for i in range(len(towers) - 1):
        span = math.dist(towers[i][:2], towers[i + 1][:2])
        if span > 420:  # a gap where a tower couldn't stand: no cable
            continue
        for across, up in [*PYLON_ARMS, PYLON_TOP]:
            p0, p1 = attach(i, across, up), attach(i + 1, across, up)
            sag = span * 100 * (0.03 if (across, up) == PYLON_TOP else 0.045)
            pts = [
                tuple(
                    np.add(p0, np.multiply(np.subtract(p1, p0), t)) - (0, 0, 4 * sag * t * (1 - t))
                )
                for t in np.linspace(0, 1, 14)
            ]
            tube(cable, pts, 3.5, sides=4, cap=False)
    out.gltf(f"cables_{name}", mesh)
    out.add("Cables", f"cables_{name}", ox, oy, oz, mark=None)
    print(f"power line {name}: {len(towers)} pylons", flush=True)


def _copy_kit_dir(out, subdir, name, albedo=None):
    """Copies a self-contained Blender PBR glTF kit asset from SRC/<subdir>/feat_<name>.gltf.
    `albedo` ({material name prefix: factor}) scales those materials' embedded base colour
    textures in linear light (see CITY_KIT_ALBEDO)."""
    kit_file = f"{SRC}/{subdir}/feat_{name}.gltf"
    if not os.path.isfile(kit_file):
        return False
    dest = f"{SRC}/feat_{name}.gltf"
    shutil.copyfile(kit_file, dest)
    if albedo:
        _scale_kit_albedo(dest, albedo)
    _lobby_glass(dest)
    out.meshes[name] = f"gltf:{name}"
    return True


# Brick variants of the walk-up kits, so a street isn't one red building cloned (v203
# feat_harbour, Gemini 2/10: "an endless row of identical blocks"). Chicago's two- and
# three-flats are red, buff (common) or dark brick, or greystone. Each is linear RGB times the
# bricks' mean linear colour (_rebrick); the plain copy is the kit's red at 0.28, about
# (0.041, 0.017, 0.012).
KIT_BRICKS = {
    "buff": (0.075, 0.058, 0.036),
    "dark": (0.026, 0.015, 0.012),
    "grey": (0.05, 0.049, 0.046),
}


def _rebrick(lin, colour):
    """A brick texture (linear RGB) with its bricks recoloured to `colour` (their mean, linear)
    and its grey mortar left as the red copy's (times CITY_KIT_ALBEDO["brick_"]). Bricks are
    told from mortar by their warmth: a per-channel tint turned the mortar mint (offline, v204)."""
    lum = lin @ np.array([0.2126, 0.7152, 0.0722])
    warm = np.clip((lin[..., 0] - lin[..., 2]) / (lin[..., 0] + 1e-4) * 2.5 - 0.5, 0.0, 1.0)
    mean = float((lum * warm).sum() / max(float(warm.sum()), 1e-6))
    brick = lum[..., None] / mean * np.asarray(colour)
    return lin * CITY_KIT_ALBEDO["brick_"] * (1 - warm[..., None]) + brick * warm[..., None]


def _kit_variants(out, subdir, name):
    """[name, then its brick variants' names] for a kit with brick_ materials, each copied as
    feat_<name>_<variant>.gltf; just [name] for the others."""
    names = [name]
    if not name.startswith("chicago_walkup_"):
        return names
    for tag, rgb in KIT_BRICKS.items():
        albedo = {**CITY_KIT_ALBEDO, "brick_": rgb}
        src = f"{SRC}/{subdir}/feat_{name}.gltf"
        dest = f"{SRC}/feat_{name}_{tag}.gltf"
        if not os.path.isfile(src):
            continue
        shutil.copyfile(src, dest)
        _scale_kit_albedo(dest, albedo)
        _lobby_glass(dest)
        out.meshes[f"{name}_{tag}"] = f"gltf:{name}_{tag}"
        names.append(f"{name}_{tag}")
    return names


# The shop-window shader ("warm_glass") cuts glass into 1.5 m by 3.5 m rooms with pale blinds.
# On the skyline towers' 6-8 m lobby panes that read as a black-and-white checkerboard, a
# placeholder texture to Gemini (v203 feat_harbour, 2/10). Panes taller than this take the
# tower's plain "glass" instead.
LOBBY_PANE = 5.0  # m


def _lobby_glass(path):
    """Moves the warm_glass triangles taller than LOBBY_PANE in the glTF at `path` to a new
    primitive on its "glass" material, when it has one."""
    with open(path) as f:
        doc = json.load(f)
    names = [m.get("name") for m in doc.get("materials", [])]
    if "warm_glass" not in names or "glass" not in names:
        return
    warm, glass = names.index("warm_glass"), names.index("glass")
    blobs = [
        base64.b64decode(b["uri"].split(",", 1)[1])
        if b.get("uri", "").startswith("data:")
        else None
        for b in doc["buffers"]
    ]

    def read(i):
        a = doc["accessors"][i]
        v = doc["bufferViews"][a["bufferView"]]
        n = {"SCALAR": 1, "VEC3": 3}[a["type"]]
        dt = {5126: np.float32, 5125: np.uint32, 5123: np.uint16}[a["componentType"]]
        at = v.get("byteOffset", 0) + a.get("byteOffset", 0)
        return np.frombuffer(blobs[v["buffer"]], dt, a["count"] * n, at).reshape(-1, n)

    extra, moved = bytearray(), 0

    def add_indices(tris):
        start = len(extra)
        extra.extend(tris.astype(np.uint32).tobytes())
        doc["bufferViews"].append(
            {"buffer": len(doc["buffers"]), "byteOffset": start, "byteLength": len(extra) - start}
        )
        doc["accessors"].append(
            {
                "bufferView": len(doc["bufferViews"]) - 1,
                "componentType": 5125,
                "count": int(tris.size),
                "type": "SCALAR",
            }
        )
        return len(doc["accessors"]) - 1

    for mesh in doc["meshes"]:
        for prim in list(mesh["primitives"]):
            if prim.get("material") != warm or "indices" not in prim:
                continue
            if (
                blobs[doc["bufferViews"][doc["accessors"][prim["indices"]]["bufferView"]]["buffer"]]
                is None
            ):
                continue
            pos = read(prim["attributes"]["POSITION"])
            tris = read(prim["indices"]).reshape(-1, 3)
            ys = pos[tris][:, :, 1]
            tall = ys.max(1) - ys.min(1) > LOBBY_PANE
            if not tall.any():
                continue
            moved += int(tall.sum())
            if tall.all():
                prim["material"] = glass
                continue
            lobby = dict(prim, material=glass, indices=add_indices(tris[tall]))
            prim["indices"] = add_indices(tris[~tall])
            mesh["primitives"].append(lobby)
    if not moved:
        return
    doc["buffers"].append(
        {
            "byteLength": len(extra),
            "uri": "data:application/octet-stream;base64," + base64.b64encode(extra).decode(),
        }
    )
    with open(path, "w") as f:
        json.dump(doc, f)


def _scale_kit_albedo(path, albedo):
    """Scales the embedded (data URI) base colour PNG of each material in the glTF at `path`
    whose name starts with a prefix of `albedo`, by its factor in linear light, or recoloured to
    an RGB triple's brick colour (_rebrick)."""
    with open(path) as f:
        doc = json.load(f)
    done = set()
    for mat in doc.get("materials", []):
        factor = next((v for k, v in albedo.items() if mat.get("name", "").startswith(k)), None)
        tex = mat.get("pbrMetallicRoughness", {}).get("baseColorTexture")
        if factor is None or tex is None:
            continue
        src = doc["textures"][tex["index"]]["source"]
        image = doc["images"][src]
        uri = image.get("uri", "")
        if src in done or not uri.startswith("data:image/png;base64,"):
            continue
        done.add(src)
        im = Image.open(io.BytesIO(base64.b64decode(uri.split(",", 1)[1])))
        a = np.asarray(im.convert("RGBA")).astype(np.float32) / 255.0
        lin = a[..., :3] ** 2.2
        lin = lin * factor if isinstance(factor, (int, float)) else _rebrick(lin, factor)
        a[..., :3] = np.clip(lin, 0.0, 1.0) ** (1 / 2.2)
        buf = io.BytesIO()
        Image.fromarray(np.round(a * 255).astype(np.uint8), "RGBA").save(buf, "PNG")
        image["uri"] = "data:image/png;base64," + base64.b64encode(buf.getvalue()).decode()
    with open(path, "w") as f:
        json.dump(doc, f)


def bloomingdale_606(out, g, bio, road, rng, taken):
    """Dresses Harbour Isle's urban parkway corridor with the 606 / Bloomingdale Trail elevated
    viaduct kit (riveted steel-girder overpass spans, alternating weathered-brick & cast-concrete
    4 m retaining walls with iron railings, and standalone trailside concrete planter benches)."""
    has_span = _copy_kit_dir(out, "bloomingdale_kit", "606_overpass_span")
    has_conc = _copy_kit_dir(out, "bloomingdale_kit", "606_retaining_wall_concrete")
    has_brick = _copy_kit_dir(out, "bloomingdale_kit", "606_retaining_wall_brick")
    has_planter = _copy_kit_dir(out, "bloomingdale_kit", "606_planter_box")
    if not (has_span or has_conc or has_brick or has_planter):
        return
    out.group("Bloomingdale606", cull=0)
    hx, hy = bio.world["landmarks"]["harbour"]
    line = road.hub if road.hub is not None else road.line
    n = len(line)
    planters, walls, spans = 0, 0, 0
    planter_spots = []
    viaduct_view_pt = None

    # 1. Standalone 606 concrete planter + cedar bench boxes along the Lakefront Trail parkway
    if has_planter:
        for k in range(35, min(1100, n), 34):
            px, py = float(line[k, 0]), float(line[k, 1])
            if math.hypot(px - hx, py - hy) > 1250:
                continue
            tx = float(line[min(k + 4, n - 1), 0] - line[max(k - 4, 0), 0])
            ty = float(line[min(k + 4, n - 1), 1] - line[max(k - 4, 0), 1])
            nt = math.hypot(tx, ty) or 1.0
            nx, ny = -ty / nt, tx / nt
            yaw0 = math.degrees(math.atan2(ty, tx))
            road_in = float(g.at(g.inland, px, py))
            for side in (-1.0, 1.0):
                probe_x, probe_y = px + nx * side * 14.0, py + ny * side * 14.0
                if float(g.at(g.inland, probe_x, probe_y)) < road_in:
                    continue  # inland parkway side only
                qx, qy = px + nx * side * 4.8, py + ny * side * 4.8
                qz = float(g.z(qx, qy))
                if (
                    qz > 1.0
                    and float(road.dist(qx, qy)) > 3.6
                    and not any(math.hypot(qx - bx, qy - by) < 28.0 for bx, by in planter_spots)
                ):
                    byaw = yaw0 + (180.0 if side > 0 else 0.0)
                    out.add("Bloomingdale606", "606_planter_box", qx, qy, qz - 0.03, byaw)
                    planter_spots.append((qx, qy))
                    planters += 1

    # 2. Elevated 606 / Bloomingdale viaduct running parallel to the urban Lakefront corridor
    #    (~21 m inland, right between the Lakefront Trail and Lake Shore Drive / skyline): only
    #    where the plan has no raised trail of its own (deck_trail builds that).
    if (has_conc or has_brick or has_span) and not road.decks:
        seg_idx = 0
        # Walk a clean ~420 m urban stretch along the harbour bay (k = 120..540 at 6 m step)
        k = 120
        while k < min(540, n - 10):
            px, py = float(line[k, 0]), float(line[k, 1])
            if math.hypot(px - hx, py - hy) > 1250:
                k += 6
                continue
            tx = float(line[min(k + 4, n - 1), 0] - line[max(k - 4, 0), 0])
            ty = float(line[min(k + 4, n - 1), 1] - line[max(k - 4, 0), 1])
            nt = math.hypot(tx, ty) or 1.0
            ux, uy = tx / nt, ty / nt
            nx, ny = -uy, ux
            yaw0 = math.degrees(math.atan2(uy, ux))
            road_in = float(g.at(g.inland, px, py))
            # Pick the inland side
            side = 1.0 if float(g.at(g.inland, px + nx * 14.0, py + ny * 14.0)) >= road_in else -1.0
            vx, vy = px + nx * side * 21.0, py + ny * side * 21.0
            vz = float(g.z(vx, vy))
            if vz < 1.0 or float(road.dist(vx, vy)) < 14.0:
                k += 6
                continue
            # Every 11th segment (~66 m), drop a 14 m riveted steel-girder overpass bridge span
            if has_span and seg_idx > 0 and seg_idx % 11 == 5:
                out.add("Bloomingdale606", "606_overpass_span", vx, vy, vz - 0.05, yaw0)
                taken.append((vx, vy, 9.0))
                out.clear.append([round(vx, 1), round(vy, 1), 10.0])
                spans += 1
                if viaduct_view_pt is None:
                    viaduct_view_pt = (vx, vy, vz, ux, uy, nx * side, ny * side)
                seg_idx += 1
                k += 18  # clear 14 m span + abutments
                continue
            wall_key = (
                "606_retaining_wall_brick"
                if (has_brick and seg_idx % 2 == 0)
                else ("606_retaining_wall_concrete" if has_conc else "606_retaining_wall_brick")
            )
            # Place twin retaining walls (outer trail-facing + inner skyline-facing) 5.0 m apart
            for wside, flip in ((-1.0, 0.0), (1.0, 180.0)):
                wx, wy = vx + nx * side * wside * 2.5, vy + ny * side * wside * 2.5
                wz = float(g.z(wx, wy))
                if wz > 0.8:
                    out.add("Bloomingdale606", wall_key, wx, wy, wz - 0.05, yaw0 + flip)
                    walls += 1
            taken.append((vx, vy, 3.8))
            out.clear.append([round(vx, 1), round(vy, 1), 5.0])
            seg_idx += 1
            k += 6

    if viaduct_view_pt is not None:
        vx, vy, vz, ux, uy, ix, iy = viaduct_view_pt
        eye = [vx - ux * 28.0 - ix * 14.0, vy - uy * 28.0 - iy * 14.0, vz + 4.5]
        tgt = [vx + ux * 6.0, vy + uy * 6.0, vz + 3.2]
        out.views.append(["feat_606", eye, tgt])
    print(
        f"bloomingdale_606: {spans} spans, {walls} retaining walls, {planters} planter boxes",
        flush=True,
    )


# The raised trail (the user, 30 Nov: "a raised bike trail like the Bloomingdale Trail"): the
# 606 kit's 6 m retaining walls DECK_WALL m either side of the deck's centre, their 5.2 m tops at
# the deck; an 18.9 m riveted steel span wherever a city street passes under (one per
# DECK_SPAN_LEN of the street and its sidewalks); a concrete slab under the road between them.
DECK_WALL = 3.8
DECK_WALL_LEN = 6.0
DECK_WALL_TOP = 5.15  # m from a wall's base to its top
DECK_SPAN_LEN = 18.9
DECK_SPAN_TOP = 5.25
DECK_SLAB = 3.9  # m half-width
DECK_WALK = 2.5  # m of sidewalk each side of a street under a span
DECK_KIT_RUN = 9  # walls in a row of one kit before it changes
# Its planting beds (the user, 30 Nov: "there should be strips of grass along the sides and
# trees/shrubs should mostly occlude the city"), as the 606's: turf from DECK_BED[0] m off the
# centre (the trail's 1.75 m half and its rubber shoulder) to DECK_BED[1] (inside the walls, where
# make_world_level's deck rails now stand), DECK_BED_UP m proud of the trail, under short blades,
# prairie perennials and grasses, shrubs, and a small tree every DECK_TREE_EVERY m, alternating
# sides; none on the steel spans, nor at the trail's lamps.
DECK_BED = (2.0, 3.6)
DECK_BED_UP = 0.04
DECK_TREE_EVERY = 11.0
DECK_SHRUB_EVERY = 3.0  # m along each side
DECK_PRAIRIE = 1.2  # a square metre
DECK_BLADES = 32.0  # a square metre (18 showed pale bed between them, Gemini v204)
# Long, wild grass over the beds' outer part, as below the deck (the user, 1 Dec: "I thought we
# were using the long, wild grass on the overpass, too?"): mid blades from DECK_LONG_FROM m off
# the centre, and tall ones as well past DECK_TALL_FROM, so a short verge stays at the trail.
DECK_LONG_FROM = 2.35
DECK_TALL_FROM = 2.8
DECK_LONG_BLADES = 9.0  # a square metre
DECK_PRAIRIE_KINDS = [
    (f"{MS}/shared/{k}/SM_{k}_Var{v}", sc)
    for k, vs, sc in (
        ("goldenrods", "ABCDEFGH", (0.8, 1.2)),
        ("butterfly_weed", "ABCDEFGH", (0.9, 1.3)),
        ("great_brome", "ABCDEFG", (0.9, 1.2)),
        ("evening_primrose", "ABCDEF", (0.8, 1.1)),
    )
    for v in vs
]
DECK_SHRUBS = [f"{MS}/coast/boxwood_wfypfa3ha/SM_boxwood_wfypfa3ha_Var{v}" for v in "ABCDEFGHI"] + [
    f"{MS}/shared/european_spindle/SM_european_spindle_Var{v}" for v in "ABCDEFGHIJ"
]
# Tree scans built away from their pivot (cm, at scale 1): their bounds' XY centre, from the
# v202 lean probe (out/qa/v202_deck/tree_lean.py). Placed at the pivot, Birch stood 17 m off its
# spot, so the deck's birches grew out of the trail (v201 feat_606_deck).
MESH_OFF_PIVOT = {
    "/Game/Trees/birch/Birch": (92.0, 1714.0),
    "/Game/Trees/birch/Birch_21": (91.0, 770.0),
    "/Game/Trees/birch/Birch_41": (-81.0, -1046.0),
}
# Centered-pivot meshes (m below pivot at scale 1, from out/qa/fab_curated.log): Out.add lifts
# them by this * sz so rocks() and sea_cliffs() place their base, not their belly, at z.
MESH_PIVOT_Z = {
    f"{ROCK_PACK}/SM_Rock_A": 7.36,
    f"{ROCK_PACK}/SM_Rock_B": 7.42,
    f"{ROCK_PACK}/SM_Rock_C": 1.75,
}
# Real DZ_Trees Nanite broadleaf street/park trees (Oak ~18 m, Maple ~25 m, pivot Z=0 with
# underground root skirt): replaces the old single-variant beech & white-trunk birches.
URBAN_BROADLEAF = tuple(
    ((f"{DZ_TREES}/Oak/SM_Oak_{i}",), -0.15) for i in (1, 4, 8, 12, 16)
) + tuple(((f"{DZ_TREES}/Maple/SM_Maple_{i}",), -0.15) for i in (1, 5, 9, 13))
DECK_TREES = tuple(((f"{DZ_TREES}/Oak/SM_Oak_{i}",), -0.15) for i in (1, 4, 8, 12, 16))

# The wild belt at the deck's foot (the user, 30 Nov: "more of the longer, wild grass + trees on
# the underpass such that the tops of their canopies are mostly visible and whats occulding the
# buildings below"), on the ground either side between the walls and city.DECK_CLEAR, as the 606's
# self-sown strip: broad trees every DECK_WILD_TREE_EVERY m a side, scaled so their crowns stand
# past the deck's rails, over knee-to-waist grass and prairie. Not under the spans (the streets).
DECK_WILD = (DECK_WALL + 0.6, 14.0)  # m off the deck's centre
DECK_WILD_TREE_EVERY = 5.0
DECK_WILD_BLADES = 7.0  # a square metre, tall and mid blades
DECK_WILD_PRAIRIE = 0.7  # a square metre
DECK_WILD_TREES = DECK_TREES  # below the deck too: their crowns rise past its rails
# Beech/Oak spreads far wider than the birches it replaced: keep wild trees well outside the
# retaining walls (12.5 m off centerline) and slimmed horizontally so crowns frame the 606
# overpass without ever crossing over the rails into the rider's camera.
DECK_WILD_TREE_BACK = 12.5
DECK_TREE_SLIM = 0.78


def deck_wild(out, g, rng, at, beds, keep_off):
    """The wild belt (DECK_WILD) along `beds` [(s0, s1)] m of a deck run, whose point, height,
    lift and heading at s m `at` gives; nothing where `keep_off` (a shapely geometry) covers."""
    counts = {"wild_trees": 0, "wild_prairie": 0, "wild_blades": 0}
    lo, hi = DECK_WILD

    def spots(s, side, off):
        """The ground points at `s` along, `off` m out on `side`, and which are free."""
        pts = []
        for si, oi in zip(np.atleast_1d(s), np.atleast_1d(off), strict=True):
            p, _, _, d = at(si)
            pts.append(p + np.array([-d[1], d[0]]) * side * oi)
        pts = np.array(pts).reshape(-1, 2)
        free = ~shapely.contains_xy(keep_off, pts[:, 0], pts[:, 1])
        return pts, g.z(pts[:, 0], pts[:, 1]), free

    for s0, s1 in beds:
        length = s1 - s0
        for side in (-1.0, 1.0):
            ss = np.arange(s0 + rng.uniform(0, DECK_WILD_TREE_EVERY), s1, DECK_WILD_TREE_EVERY)
            ss = ss + rng.uniform(-1.5, 1.5, len(ss))
            back = max(lo + 1.2, DECK_WILD_TREE_BACK)
            pts, zs, free = spots(ss, side, rng.uniform(back, hi - 1.0, len(ss)))
            for q, z, ok, s in zip(pts, zs, free, ss, strict=True):
                if not ok:
                    continue
                _, zd, _, _ = at(s)
                parts, sink = DECK_WILD_TREES[int(rng.integers(len(DECK_WILD_TREES)))]
                # Scale 1 (DZ Oak) stands about 18 m; frame the deck without overhanging it.
                lift = max(zd - float(z), 3.0)
                sc = float(np.clip((lift + rng.uniform(2.0, 5.0)) / 18.0, 0.40, 0.72))
                wide = sc * DECK_TREE_SLIM
                yaw = float(rng.uniform(0, 360))
                for m in parts:
                    out.add("DeckWild", m, q[0], q[1], float(z) + sink * sc, yaw, (wide, wide, sc))
                counts["wild_trees"] += 1
            n = int(length * (hi - lo) * DECK_WILD_PRAIRIE)
            pts, zs, free = spots(rng.uniform(s0, s1, n), side, rng.uniform(lo, hi, n))
            for q, z in zip(pts[free], zs[free], strict=True):
                m, (a, b) = DECK_PRAIRIE_KINDS[int(rng.integers(len(DECK_PRAIRIE_KINDS)))]
                out.add(
                    "DeckWild",
                    m,
                    q[0],
                    q[1],
                    float(z) - 0.03,
                    rng.uniform(0, 360),
                    rng.uniform(a, b) * 1.15,
                )
                counts["wild_prairie"] += 1
            n = int(length * (hi - lo) * DECK_WILD_BLADES)
            pts, zs, free = spots(rng.uniform(s0, s1, n), side, rng.uniform(lo, hi, n))
            for q, z in zip(pts[free], zs[free], strict=True):
                kind = "tall" if rng.random() < 0.45 else "mid"
                v = "ABC"[int(rng.integers(3))]
                out.add(
                    "DeckWildTurf",
                    f"/Game/Climb/Blades/blade_{kind}/blade_{kind}_{v}/StaticMeshes/SM_blade_{kind}_{v}",
                    q[0],
                    q[1],
                    float(z) - 0.02,
                    rng.uniform(0, 360),
                    rng.uniform(0.8, 1.25),
                )
                counts["wild_blades"] += 1
    return counts


def deck_trail(out, g, road, taken, rng):
    """The raised trail's walls, spans and slab from routes.json "decks" (see DECK_WALL)."""
    if not road.decks:
        return
    import city as city_plan  # UNDER: how high the deck stands over a street

    has_span = _copy_kit_dir(out, "bloomingdale_kit", "606_overpass_span")
    kits = [
        k
        for k in ("606_retaining_wall_brick", "606_retaining_wall_concrete")
        if _copy_kit_dir(out, "bloomingdale_kit", k)
    ]
    out.group("DeckTrail", cull=0)
    out.group("DeckGarden", cull=0)
    out.group("DeckTurf", cull=TURF_CULL, shadows=False)  # as TownTurf
    out.group("DeckWild", cull=0)
    out.group("DeckWildTurf", cull=TURF_CULL, shadows=False)
    lamps = np.zeros((0, 2))
    if os.path.exists(os.path.join(SRC, "trail.json")):
        with open(os.path.join(SRC, "trail.json")) as f:
            lamps = np.array([p[:2] for p in json.load(f).get("lamps", [])], float) / 100.0
    lamps = cKDTree(lamps.reshape(-1, 2)) if len(lamps) else None
    streets = [
        (shapely.LineString(np.asarray(t["line"])[:, :2]), float(t["width"]))
        for t in road.city_streets
    ]
    # The wild belt keeps off the streets (and their walks), city lots, roundabouts, and all
    # raised deck corridors so wild trees/shrubs never land on J606_N roundabout or any roadway.
    keep_geoms = (
        [street.buffer(width / 2 + 2.0) for street, width in streets]
        + [shapely.Polygon(b["poly"]) for b in road.city_blocks]
        + [shapely.Point(rx, ry).buffer(isl + 20.0) for rx, ry, isl in road.roundabouts]
        + [shapely.LineString(d[:, :2]).buffer(6.0) for d in road.decks if len(d) >= 2]
    )
    keep_off = shapely.unary_union(keep_geoms)
    wild_rng = np.random.default_rng([SEED, 31])
    walls = spans = 0
    planted = {}
    for i, run in enumerate(road.decks):
        xy, z, up = run[:, :2], run[:, 2], run[:, 3]
        seg = np.r_[0, np.cumsum(np.hypot(*np.diff(xy, axis=0).T))]
        line = shapely.LineString(xy)

        def at(s, seg=seg, xy=xy, z=z, up=up):
            j = int(np.clip(np.searchsorted(seg, s), 1, len(seg) - 1))
            t = (s - seg[j - 1]) / max(seg[j] - seg[j - 1], 1e-6)
            p = xy[j - 1] + (xy[j] - xy[j - 1]) * t
            d = xy[min(j + 2, len(xy) - 1)] - xy[max(j - 3, 0)]
            d = d / (np.linalg.norm(d) or 1.0)
            return p, z[j - 1] + (z[j] - z[j - 1]) * t, up[j - 1] + (up[j] - up[j - 1]) * t, d

        # The spans: each street crossing, where the deck stands clear of it.
        open_ = []
        for street, width in streets:
            cross = line.intersection(street)
            for pt in getattr(cross, "geoms", [cross]):
                if pt.is_empty or pt.geom_type != "Point":
                    continue
                sc = line.project(pt)
                _, _, uc, d = at(sc)
                if uc < city_plan.UNDER or not has_span:
                    continue
                # The street's own direction against the deck's widens what it needs.
                sd = np.diff(np.asarray(street.coords)[:2], axis=0)[0]
                u = sd / (np.linalg.norm(sd) or 1.0)
                sin = abs(float(d[0] * u[1] - d[1] * u[0])) or 1.0
                need = (width + 2 * DECK_WALK) / sin
                count = max(1, math.ceil(need / DECK_SPAN_LEN))
                half = count * DECK_SPAN_LEN / 2
                open_.append((sc - half, sc + half))
                for k in range(count):
                    p, zk, _, d = at(sc - half + (k + 0.5) * DECK_SPAN_LEN)
                    yaw = math.degrees(math.atan2(d[1], d[0]))
                    out.add("DeckTrail", "606_overpass_span", p[0], p[1], zk - DECK_SPAN_TOP, yaw)
                    taken.append((p[0], p[1], 10.0))
                    spans += 1
                if spans == 1:  # from the street, the span and the walls beyond it
                    q = np.asarray(street.interpolate(street.project(pt) + 40.0).coords[0])
                    eye = [*q, float(g.z(*q)) + 1.7]
                    out.views.append(["feat_606", eye, [p[0], p[1], zk - 2.0]])
        # The walls, in rows of one kit, both sides, wherever no span is (and outside roundabouts).
        for k, s in enumerate(np.arange(DECK_WALL_LEN / 2, seg[-1], DECK_WALL_LEN)):
            if any(a - DECK_WALL_LEN / 2 < s < b + DECK_WALL_LEN / 2 for a, b in open_):
                continue
            p, zs, us, d = at(s)
            if us < 1.0 or not kits or road.in_roundabout(float(p[0]), float(p[1]), 17.5):
                continue
            yaw = math.degrees(math.atan2(d[1], d[0]))
            right = np.array([-d[1], d[0]])
            kit = kits[(k // DECK_KIT_RUN) % len(kits)]
            for side, flip in ((-1.0, 0.0), (1.0, 180.0)):
                w = p + right * side * DECK_WALL
                out.add("DeckTrail", kit, w[0], w[1], zs - DECK_WALL_TOP, yaw + flip)
                walls += 1
            taken.append((p[0], p[1], DECK_WALL + 1.0))
            out.clear.append([round(float(p[0]), 1), round(float(p[1]), 1), DECK_WALL + 2.0])
        # The slab under the road, from wall to wall, trimmed outside roundabouts so no concrete
        # deck wedge pokes into J606_N's carriageway.
        mesh = gltf_writer.Mesh()
        part = mesh.part("concrete")
        pts = run[:, :3][::4]
        o = pts[0]
        local = [((x - o[0]) * 100, (y - o[1]) * 100, (zz - o[2]) * 100) for x, y, zz in pts]
        w = DECK_SLAB * 100
        out_rb = np.array(
            [not road.in_roundabout(float(pt[0]), float(pt[1]), 18.0) for pt in pts], dtype=bool
        )
        has_slab = False
        for a, b in edge_runs(out_rb):
            if b - a >= 1:
                sweep(part, local[a : b + 1], [(-w, -3), (-w, -60), (w, -60), (w, -3)], closed=True)
                has_slab = True
        # Only where the deck stands up (us >= 1, as the walls), not on its spans or roundabouts.
        on_bed = (up[::4] >= 1.0) & out_rb
        beds = [
            (a, b)
            for a, b in edge_runs(on_bed)
            if b - a >= 2
            and not any(lo < seg[::4][a] < hi or lo < seg[::4][b] < hi for lo, hi in open_)
        ]
        bed_in, bed_out, top = DECK_BED[0] * 100, DECK_BED[1] * 100, DECK_BED_UP * 100
        for a, b in beds:
            sub = local[a : b + 1]
            for prof in (
                [(bed_in, -3), (bed_in, top), (bed_out, top), (bed_out, -3)],
                [(-bed_out, -3), (-bed_out, top), (-bed_in, top), (-bed_in, -3)],
            ):
                sweep(mesh.part("turf"), sub, prof, closed=True)
        spans_s = [(seg[::4][a], seg[::4][b]) for a, b in beds]
        got = deck_garden(out, rng, at, spans_s, lamps)
        got |= deck_wild(out, g, wild_rng, at, spans_s, keep_off)
        planted = {k: planted.get(k, 0) + v for k, v in got.items()}
        if has_slab or beds:
            out.gltf(f"deck_{i}", mesh)
            out.add("DeckTrail", f"deck_{i}", o[0], o[1], o[2], mark=(150, 150, 160))
        if i == 0:  # on the deck, looking along it
            p, zs, _, d = at(min(300.0, seg[-1] / 2))
            out.views.append(
                ["feat_606_deck", [*(p - d * 12), zs + 1.6], [*(p + d * 40), zs + 1.0]]
            )
    print(
        f"deck_trail: {len(road.decks)} runs, {walls} walls, {spans} spans, {planted}", flush=True
    )


def edge_runs(mask):
    """[(a, b)] the inclusive index runs where `mask` holds."""
    m = np.r_[False, np.asarray(mask, bool), False].astype(int)
    d = np.diff(m)
    return list(zip(np.flatnonzero(d == 1), np.flatnonzero(d == -1) - 1, strict=True))


def deck_garden(out, rng, at, beds, lamps):
    """The raised trail's planting (see DECK_BED): along `beds` [(s0, s1)] m of a deck run, whose
    point, height, lift and heading at s m `at` gives."""
    counts = {"trees": 0, "shrubs": 0, "prairie": 0, "blades": 0, "long_blades": 0}
    width = DECK_BED[1] - DECK_BED[0]

    def spot(s, side, off):
        p, z, _, d = at(s)
        right = np.array([-d[1], d[0]])
        return p + right * side * off, z + DECK_BED_UP

    def clear_of_lamps(q, r):
        return lamps is None or lamps.query(q)[0] > r

    for s0, s1 in beds:
        length = s1 - s0
        # Keep tall oak trees off the narrow 3 m raised deck beds (their branches overhung the
        # rider's lane and collided with the camera); trees stand in DeckWild outside the walls,
        # while the deck beds carry low manicured shrubs, prairie flowers, and grasses.
        for side in (-1.0, 1.0):
            for s in np.arange(s0 + rng.uniform(0, DECK_SHRUB_EVERY), s1, DECK_SHRUB_EVERY):
                q, z = spot(s + rng.uniform(-0.8, 0.8), side, rng.uniform(3.0, 3.35))
                if not clear_of_lamps(q, 1.2):
                    continue
                m = DECK_SHRUBS[int(rng.integers(len(DECK_SHRUBS)))]
                out.add(
                    "DeckGarden",
                    m,
                    q[0],
                    q[1],
                    z - 0.05,
                    rng.uniform(0, 360),
                    rng.uniform(0.65, 1.05),
                )
                counts["shrubs"] += 1
            for s in rng.uniform(s0, s1, int(length * width * DECK_PRAIRIE)):
                q, z = spot(s, side, rng.uniform(DECK_BED[0] + 0.2, DECK_BED[1] - 0.3))
                if not clear_of_lamps(q, 0.6):
                    continue
                m, (lo, hi) = DECK_PRAIRIE_KINDS[int(rng.integers(len(DECK_PRAIRIE_KINDS)))]
                out.add(
                    "DeckGarden", m, q[0], q[1], z - 0.02, rng.uniform(0, 360), rng.uniform(lo, hi)
                )
                counts["prairie"] += 1
            for s in rng.uniform(s0, s1, int(length * width * DECK_BLADES)):
                q, z = spot(
                    s, side, rng.uniform(DECK_BED[0], DECK_BED[1] - 0.05)
                )  # to the kerb (v201)
                v = "ABC"[int(rng.integers(3))]
                sc = float(rng.uniform(0.7, 1.1))
                out.add(
                    "DeckTurf",
                    PARK_BLADE.format(v, v),
                    q[0],
                    q[1],
                    z - 0.01,
                    rng.uniform(0, 360),
                    sc,
                )
                counts["blades"] += 1
            long_w = DECK_BED[1] - DECK_LONG_FROM
            for s in rng.uniform(s0, s1, int(length * long_w * DECK_LONG_BLADES)):
                off = rng.uniform(DECK_LONG_FROM, DECK_BED[1] - 0.05)
                q, z = spot(s, side, off)
                if not clear_of_lamps(q, 0.5):
                    continue
                kind = "tall" if off > DECK_TALL_FROM and rng.random() < 0.5 else "mid"
                v = "ABC"[int(rng.integers(3))]
                out.add(
                    "DeckWildTurf",
                    f"/Game/Climb/Blades/blade_{kind}/blade_{kind}_{v}/StaticMeshes/SM_blade_{kind}_{v}",
                    q[0],
                    q[1],
                    z - 0.02,
                    rng.uniform(0, 360),
                    rng.uniform(0.8, 1.2),
                )
                counts["long_blades"] += 1
    return counts


# The Lakefront's edge (Chicago's lakefront steps; Gemini's plan review, 30 Nov): a concrete
# promenade from the road's edge to make_world_level's REVET_IN, then four 0.6 m stone steps down
# toward the water and a face below it. (across m to the water side, up m from the road.) It
# starts at the trail's edge (1.75 m, a little under it): from 3.2 m it left a 1.45 m strip of
# bare ground below both, a grassy trench beside the trail (the user's "depressions in the
# gutter", v203 start_quay).
REVETMENT = [
    (1.7, -0.02),
    (7.4, -0.02),
    (7.4, -0.62),
    (8.6, -0.62),
    (8.6, -1.22),
    (9.8, -1.22),
    (9.8, -1.82),
    (11.0, -1.82),
    (11.0, -2.42),
    (12.2, -2.42),
    (12.2, -5.0),
    (1.7, -5.0),
]
REVET_PIECE = 200.0  # m of steps to a mesh
# Its surface is climb_world's "promenade" slot, every slab with its own UVs (m from its corner)
# and vertex colour: R a random shade, G 1 at the worn nosings over the water, B 1 at the lawn.
SLAB_LONG = 3.0  # m along the walk, a mesh row each: as long as the trail's slabs
SLAB_WIDE = 1.9  # m across: the 5.7 m promenade in three
# The steps' and edging's U starts here, clear of both of the slab's long joints.
SLAB_INSET = 0.35
# A flush concrete edging along the trail's lawn side. The trail's bank skirt meets the lawn at
# about 22 degrees, 2.05 m out, so the lawn's few cm of unevenness drew the seam as a wavy lip.
# This covers the skirt until it is under the lawn, and its upright face makes the seam straight.
EDGING = [(1.74, -0.015), (2.15, -0.03), (2.15, -0.5)]
EDGING_CLEAR = 1.95  # m: no edging nearer than this to a road's centre (its own is 2.15 away)


def _slab_strips():
    """The promenade and its steps as strips of slabs: [(two (across, up) m, their U m, their
    nosing wear)], from the trail out to the water."""
    first, last = REVETMENT[0], REVETMENT[1]
    n = round((last[0] - first[0]) / SLAB_WIDE)
    cuts = [first[0] + SLAB_WIDE * k for k in range(n)] + [last[0]]
    strips = [
        (((a, first[1]), (b, first[1])), (0.0, SLAB_WIDE), (0.0, float(b == last[0])))
        for a, b in itertools.pairwise(cuts)
    ]
    for a, b in itertools.pairwise(REVETMENT[1:-1]):
        size = math.dist(a, b)
        riser = a[0] == b[0]
        # A riser is worn at its top, a tread at its outer edge.
        strips.append(
            ((a, b), (SLAB_INSET, SLAB_INSET + size), (1.0, 0.0) if riser else (0.0, 1.0))
        )
    return strips


def _lay_slabs(part, path, side, strips, rng, lawn=(0.0, 0.0), skip=None):
    """Lays `strips` (see _slab_strips) along `path` (cm), on its `side`: one slab to each strip
    between two path points, unless `skip` says that row is left out."""
    path = np.asarray(path, float)
    ahead = np.empty_like(path[:, :2])
    ahead[1:-1] = path[2:, :2] - path[:-2, :2]
    ahead[0], ahead[-1] = path[1, :2] - path[0, :2], path[-1, :2] - path[-2, :2]
    ahead /= np.linalg.norm(ahead, axis=1)[:, None]
    out = np.stack([-ahead[:, 1], ahead[:, 0]], axis=1) * side

    def at(i, across, up):
        x, y = path[i, :2] + out[i] * across * 100
        return (float(x), float(y), float(path[i, 2] + up * 100))

    for i in range(len(path) - 1):
        if skip is not None and skip[i]:
            continue
        for (a, b), (u0, u1), (w0, w1) in strips:
            corners = [at(i, *a), at(i, *b), at(i + 1, *b), at(i + 1, *a)]
            # Outward is up for a tread and away from the trail for a riser.
            n = _cross(_sub(corners[1], corners[0]), _sub(corners[3], corners[0]))
            face_out = (*(out[i] * abs(b[1] - a[1])), abs(b[0] - a[0]))
            shade = float(rng.random())
            uvs = [(u0, 0.0), (u1, 0.0), (u1, SLAB_LONG), (u0, SLAB_LONG)]
            wear = [(w0, lawn[0]), (w1, lawn[1]), (w1, lawn[1]), (w0, lawn[0])]
            if _dot(n, face_out) < 0:
                corners, uvs, wear = corners[::-1], uvs[::-1], wear[::-1]
                n = tuple(-v for v in n)
            part.quad(
                *(
                    part.vertex(p, n, uv, (shade, *w, 1.0))
                    for p, uv, w in zip(corners, uvs, wear, strict=True)
                )
            )


def _edging_gaps(road, xyz, side):
    """Which 3 m rows of the lawn's edging another road crosses."""
    ahead = np.gradient(xyz[:, :2], axis=0)
    ahead /= np.linalg.norm(ahead, axis=1)[:, None]
    lawn = np.stack([ahead[:, 1], -ahead[:, 0]], axis=1) * side
    edge = xyz[:, :2] + lawn * EDGING[-1][0]
    near = np.asarray(road.dist(edge[:, 0], edge[:, 1])) < EDGING_CLEAR
    for x, y, reach in road.pads:
        near |= np.hypot(xyz[:, 0] - x, xyz[:, 1] - y) < reach
    return near[:-1] | near[1:]


def revetment(out, road):
    """The Lakefront's promenade, steps and lawn edging along routes.json "lakefront" (see
    REVETMENT and EDGING)."""
    if not road.lakefront:
        return
    rng = np.random.default_rng(606)
    slabs = _slab_strips()
    top, foot = math.dist(*EDGING[:2]), math.dist(*EDGING[1:])
    edging = [
        ((EDGING[0], EDGING[1]), (SLAB_INSET, SLAB_INSET + top), (0.0, 0.0)),
        ((EDGING[1], EDGING[2]), (SLAB_INSET, SLAB_INSET + foot), (0.0, 0.0)),
    ]
    gaps = 0
    out.group("Lakefront", cull=0)
    pieces = 0
    for run in road.lakefront:
        xyz, side = np.array(run["xyz"], dtype=float), float(run["side"])
        # Exact multiple of stride 3 so adjacent chunks share their end/start vertex (fixes the
        # 2 m black gap every 200 m along the Chicago Lakefront promenade).
        step = (int(REVET_PIECE) // 3) * 3
        for a in range(0, len(xyz) - 3, step):
            pts = xyz[a : a + step + 1 : 3]
            if len(pts) < 2:
                continue
            o = pts[0]
            local = [((x - o[0]) * 100, (y - o[1]) * 100, (z - o[2]) * 100) for x, y, z in pts]
            mesh = gltf_writer.Mesh()
            part = mesh.part("promenade")
            _lay_slabs(part, local, side, slabs, rng)
            skip = _edging_gaps(road, pts, side)
            gaps += int(skip.sum())
            _lay_slabs(part, local, -side, edging, rng, lawn=(0.0, 1.0), skip=skip)
            out.gltf(f"revet_{pieces}", mesh)
            out.add("Lakefront", f"revet_{pieces}", o[0], o[1], o[2], mark=(200, 195, 180))
            pieces += 1
    print(
        f"revetment: {len(road.lakefront)} runs, {pieces} pieces, {gaps} edging rows left open",
        flush=True,
    )


# Big Sur's cliff faces (make_world_level's cliff_cut): rock slabs every CLIFF_EVERY m along a
# cliff run, set CLIFF_SET m out from the road's centre (past the brink at 11.5-14 m), faces to
# the sea, hiding the 7 m heightfield's smeared drop behind real scanned rock. Each slab stands
# on the ground under it, sunk CLIFF_SINK m, and is sized to the drop so its top sits
# CLIFF_TOP m under the shoulder: v199 set them from the road's height with a random size, and
# where the cut falls 25-45 m to the sea they hung in the air (Gemini: sea_cliffs 1/10), while
# the granite stood up to 23 m over the road. Short drops take the coastal slab, tall ones the
# granite, and drops past one granite's reach stack a second under it.
CLIFF_EVERY = (5, 13)  # m between crags, varied widely to break up any regular row
CLIFF_YAW = 45.0  # degrees either way off square to the sea
CLIFF_DROP_VARY = 3.5  # m: a slab's top falls up to this much further under the shoulder
CLIFF_SET = 19.0
CLIFF_SINK = 1.5
CLIFF_TOP = 0.6
CLIFF_MIN_DROP = 2.5
# (mesh, face height m, scale range) by the drop they cover.
# Closed 360-degree Rock_Pack monoliths for Big Sur sea cliffs (no 1-sided hollow shells or
# repeating pale granite_cliff_rivav vertical streaks).
CLIFF_SMALL = (f"{ROCK_PACK}/SM_Rock_C", 3.5, (0.85, 2.2))
CLIFF_TALL = (f"{ROCK_PACK}/SM_Rock_A", 14.7, (0.65, 2.1))


def _cliff_stack(drop):
    """The (mesh, scale, base offset m) pieces that cover a face `drop` m tall, bottom first."""
    mesh, h, (lo, hi) = CLIFF_SMALL
    if drop <= h * hi:
        return [(mesh, max(drop / h, lo), 0.0)]
    mesh, h, (lo, hi) = CLIFF_TALL
    pieces, base = [], 0.0
    while drop - base > 0.5:
        sc = min(max((drop - base) / h, lo), hi)
        pieces.append((mesh, sc, base))
        base += h * sc * 0.85
    return pieces


CLIFF_BURY = 0.4  # of a stacked slab's height under the face at its centre


def _cliff_step_in(g, road, at, right, reach, bottom, mesh, sc):
    """Where a stacked slab with its base at `bottom` m meets the cut face: out from the road
    point `at` along `right`, no further than the foot slab's `reach`, the first spot whose ground
    stands CLIFF_BURY of the slab's height over its base, so its back is in the face. Stacked
    straight over the foot, as v200-v210 did, the upper slabs stood up to 33 m out from a face
    that leans back toward the road (the user's QA, 1 Dec: "a lot of floating rocks along the
    coast"; out/qa/float_rocks found 2,705 of them)."""
    tall = (CLIFF_TALL if mesh == CLIFF_TALL[0] else CLIFF_SMALL)[1] * sc
    want = bottom + CLIFF_BURY * tall
    d = np.arange(10.0, reach + 0.25, 0.5)
    px, py = at[0] + right[0] * d, at[1] + right[1] * d
    under = np.nonzero(g.z(px, py) <= want)[0]
    i = int(under[0]) if len(under) else len(d) - 1
    while i < len(d) - 1 and float(road.dist(px[i], py[i])) < 10.0:
        i += 1
    if float(road.dist(px[i], py[i])) < 10.0 or float(g.z(px[i], py[i])) < bottom:
        return None  # another road below it, or no face: left out rather than hung in the air
    return float(px[i]), float(py[i])


def sea_cliffs(out, g, road, rng, taken):
    """Scanned cliff rock down Big Sur's cut faces, along routes.json "cliffs"."""
    if not road.cliffs:
        return
    placed = 0
    for run in road.cliffs:
        xyz = np.array(run["xyz"], dtype=float)
        side, cliff = float(run["side"]), np.array(run["cliff"], bool)
        d = np.gradient(xyz[:, :2], axis=0)
        d /= np.maximum(np.hypot(*d.T), 1e-6)[:, None]
        right = np.column_stack([-d[:, 1], d[:, 0]]) * side
        k = 0
        while k < len(xyz):
            k += int(rng.integers(CLIFF_EVERY[0], CLIFF_EVERY[1] + 1))
            if k >= len(xyz) or not cliff[k]:
                continue
            reach = CLIFF_SET + float(rng.uniform(-3.0, 4.5))
            x, y = xyz[k, :2] + right[k] * reach
            if float(road.dist(x, y)) < 12.0:
                continue
            base = float(g.z(x, y)) - CLIFF_SINK
            drop = float(xyz[k, 2]) - CLIFF_TOP - float(rng.uniform(0, CLIFF_DROP_VARY)) - base
            if drop < CLIFF_MIN_DROP + CLIFF_SINK:
                continue
            turn = float(rng.uniform(-CLIFF_YAW, CLIFF_YAW))
            yaw = math.degrees(math.atan2(right[k, 1], right[k, 0])) + turn
            for mesh, sc, up in _cliff_stack(drop):
                # Drawn before any skip so the rest of the world's rocks keep their places.
                spin, pitch, roll = rng.uniform(-8, 8), rng.uniform(-6, 6), rng.uniform(-12, 12)
                tall = (CLIFF_TALL if mesh == CLIFF_TALL[0] else CLIFF_SMALL)[1] * sc
                if base + up + tall > float(xyz[k, 2]) - CLIFF_TOP:
                    # Over the shoulder it walls off the sea from the road (v211 ride_cliffs:
                    # stepped in to the brink, the top slabs stood metres over the lane).
                    continue
                px, py = x, y
                if mesh == CLIFF_SMALL[0]:
                    # A lone short-drop rock sits on the lowest ground under its footprint, and
                    # none goes where that ground falls away by over half its height: centred on
                    # the cut, 50 of 80 hung their seaward side over a 2 m+ gap (1 Dec).
                    r = 3.6 * sc
                    low = min(float(g.z(x + r * math.cos(a), y + r * math.sin(a))) for a in RING)
                    if base - low > 0.5 * tall:
                        continue
                    base = min(base, low - CLIFF_SINK)
                if up > 0:
                    spot = _cliff_step_in(g, road, xyz[k], right[k], reach, base + up, mesh, sc)
                    if spot is None:
                        continue
                    px, py = spot
                slab_r = _mesh_size(mesh) * sc * 0.5
                if float(road.rail_dist(px, py)) < slab_r + RAIL_CLEAR_PAD:
                    continue
                out.add(
                    "Cliffs",
                    mesh,
                    float(px),
                    float(py),
                    base + up,
                    yaw + float(spin),
                    sc,
                    float(pitch),
                    float(roll),
                    mark=(100, 96, 92),
                )
                placed += 1
            taken.append((float(x), float(y), 6.0))
    print(f"sea cliffs: {len(road.cliffs)} runs, {placed} rock slabs", flush=True)


RAIL_OUT = 3.65  # m from road centre: past M_MS_Prop's 3.25 m road-clear fold, right on shoulder
RAIL_POST_X = rail_plan.RAIL_POST_X  # m: local +X of the baked post in xb1icckdw panels
RAIL_POST_EMBED = 0.25  # m a post extension reaches below the shoulder ground
RAIL_POST_MIN_DROP = 0.03  # m: ignore terrain gaps smaller than this
RAIL_END_POST_X = 0.10  # m: final/terminal post centre from the exposed beam tip (local x=0)
RAIL_CLEAR_PAD = 1.8  # m: keep boulders, cliff slabs and props this far clear of the rail line
RAIL_CLEAR_BUSH = 3.0  # m: keep beach rose bushes clear so branches never poke through the rail
RAIL_CLEAR_FLOWER = 2.5  # m: keep broad-leaved wildflowers clear of the rail line
RAIL_CLEAR_FERN = 2.5  # m: keep fern rosettes clear of the rail line
RAIL_MAX_EXTEND_M = 2.0  # m: max soft-margin extension to fit a short run within +/-3% panel scale


def _sidewalk_seg_mesh():
    """14.5 m x 2.8 m concrete urban sidewalk slab (+6 cm crown, -40 cm buried skirt)."""
    mesh = gltf_writer.Mesh()
    conc = mesh.part("concrete")
    box(conc, (0.0, 0.0, -17.0), (1450.0, 260.0, 46.0))
    # Raised outer curb stone along the street-facing edge (-Y)
    box(conc, (0.0, -138.0, -14.5), (1450.0, 22.0, 51.0))
    return mesh


def _driveway_pad_mesh():
    """12.0 m x 3.2 m concrete driveway / front walkway (+6 cm crown, -45 cm buried skirt,
    oriented along +X so pitch tilts cleanly down the building-to-sidewalk slope)."""
    mesh = gltf_writer.Mesh()
    conc = mesh.part("concrete")
    box(conc, (0.0, 0.0, -19.5), (1200.0, 320.0, 51.0))
    return mesh


def _gravel_drive_seg_mesh():
    """4.4 m x 2.4 m dark weathered-gravel hamlet driveway slab with gentle tapered shoulder
    and deep buried skirt so it seats flush on slopes without looking like a bright box."""
    mesh = gltf_writer.Mesh()
    part = mesh.part("gravel")
    # Main dark gravel track (+14 cm crown, -40 cm buried skirt)
    box(part, (0.0, 0.0, -13.0), (440.0, 220.0, 54.0))
    # Slightly lower outer verge shoulders (+8 cm) so edges step down gently into grass/snow
    box(part, (0.0, -125.0, -16.0), (440.0, 35.0, 48.0))
    box(part, (0.0, 125.0, -16.0), (440.0, 35.0, 48.0))
    return mesh


def _yard_pad_mesh():
    """5.6 m x 4.0 m dark weathered-gravel cottage entry & parking apron with buried skirt."""
    mesh = gltf_writer.Mesh()
    part = mesh.part("gravel")
    box(part, (0.0, 0.0, -13.0), (560.0, 400.0, 54.0))
    return mesh


def _copy_harbour_kit(out, name, fallback_fn):
    """Uses the high-craft Blender mesh from SRC/harbour_kit if present, else builds fallback."""
    kit_file = f"{SRC}/harbour_kit/feat_{name}.gltf"
    if os.path.isfile(kit_file):
        shutil.copyfile(kit_file, f"{SRC}/feat_{name}.gltf")
        out.meshes[name] = f"gltf:{name}"
        return True
    if fallback_fn is not None:
        out.gltf(name, fallback_fn())
    return False


TOWN_CHUNK = 120  # m of Harbour Town street per mesh
TOWN_JOINT = 1.5  # m between the sidewalk's tooled joints
TOWN_SKIRT = 0.35  # m the slabs reach below their tops, hiding the ground's 7 m facets
# The parkway between the curb and the sidewalk (Gemini, 30 Nov, out/qa/curb_4b): its own turf
# strip, as the 7 m ground can't step up to the curb within its 2 m and left the curb's back
# standing as a 30-40 cm wall (feat_street_walk, v193). Its edges sit PARK_RECESS under the
# concrete either side, its middle crowned PARK_CROWN, with a PARK_EDGE soil seam at each edge;
# short turf blades grow on it, PARK_BLADES a square metre.
PARK_RECESS = 0.03
PARK_CROWN = 0.025
PARK_EDGE = 0.07
PARK_BLADES = 24.0  # 5 left bare soil between the tufts (v199)
# How far a turf clump's blades reach from its root, per unit of scale (26 cm clumps plus their
# lean; 0.4 m at 1.2). Full-size clumps held that far back left a bare soil band at every kerb
# (the user, 1 Dec: "too much grass missing"), and nearer, they grew out of the curb (30 Nov).
# So the clumps shrink toward the concrete instead: each stands its own reach back, allowing
# blades to lean a little over the edge as real turf does, down to CLUMP_EDGE from it.
CLUMP_REACH = 0.33
CLUMP_OVER = 0.8  # the share of its reach a clump keeps clear of the concrete
CLUMP_EDGE = 0.06  # the nearest a clump's root comes to the concrete
CLUMP_MIN = 0.3  # the smallest edge clump's scale
CLUMP_BAND = 0.4  # the band beside the concrete that gets a second, small clump per sample


def edge_scale(sc, edge):
    """The scale a turf clump may grow to `edge` m from the concrete, or 0 to skip it."""
    if edge < CLUMP_EDGE:
        return 0.0
    sc = min(sc, edge / (CLUMP_REACH * CLUMP_OVER))
    return sc if sc >= CLUMP_MIN else 0.0


# The turf's cull, as the landscape's far lawn row (biomes "Dirt"): at 70 m it popped in well
# after every other grass (the user, 30 Nov).
TURF_CULL = 15000
# The front yards (the user, 30 Nov: "a lot of depressions in the ground" beside the street):
# the 7 m ground under them is held down by the gutter's and sidewalk's clearance, and sat
# 16-26 cm under the concrete for the first 10 m, so each lawn read as a pit between the walks.
# They get the parkway's turf too, from the sidewalk's back to YARD_BACK m (past the houses'
# fronts at 11-14 m), its back YARD_EDGE m sloping down into the ground; only where the ground
# under it is within YARD_FIT m of the lawn's height (not at the street's tapered ends).
YARD_BACK = 14.5
YARD_EDGE = 0.8
YARD_FIT = 0.45
YARD_BOX = ((-1, -1), (1, -1), (1, 1), (-1, 1))
PARK_BLADE = "/Game/Climb/Blades/blade_short/blade_short_{}/StaticMeshes/SM_blade_short_{}"
CUT_LIP = 0.2  # of the curb's rise left across a drive's cut: a ~3 cm lip, not flush (Gemini)


def _rows(part, origin, path, normal, rows):
    """Quads between profile rows swept along `path` ((k, 3) m): each row is (across (k,),
    z (k,)) m, across along `normal` ((k, 2)); ordered street to inland over the top, so each
    face points out of the profile."""
    ox, oy, oz = origin
    for j in range(len(rows) - 1):
        (a0, z0), (a1, z1) = rows[j], rows[j + 1]
        for i in range(len(path) - 1):
            quad = []
            for ii, a, z in ((i, a0, z0), (i + 1, a0, z0), (i + 1, a1, z1), (i, a1, z1)):
                x, y = path[ii, :2] + normal[ii] * a[ii]
                quad.append(((x - ox) * 100, (y - oy) * 100, (z[ii] - oz) * 100))
            da, dz = a1[i] - a0[i], z1[i] - z0[i]
            n = normal[i]
            out = (-dz * n[0], -dz * n[1], da)
            if abs(da) + abs(dz) < 1e-6:
                continue
            face(part, quad, out)


def _slab(part, origin, a, b, half, z_at, lift=0.01, step=0.5):
    """A concrete slab `half` m either side of the straight a -> b, its top at z_at(points)."""
    a, b = np.asarray(a[:2], float), np.asarray(b[:2], float)
    length = max(float(np.hypot(*(b - a))), 0.1)
    u = (b - a) / length
    n = np.array([-u[1], u[0]])
    t = np.linspace(0.0, length, max(int(length / step), 1) + 1)
    path = a + np.outer(t, u)
    normal = np.tile(n, (len(t), 1))
    ones = np.ones(len(t))
    top = np.maximum(z_at(path + n * -half), z_at(path + n * half)) + lift
    rows = [
        (-half * ones, top - TOWN_SKIRT),
        (-half * ones, top),
        (half * ones, top),
        (half * ones, top - TOWN_SKIRT),
    ]
    _rows(part, origin, np.column_stack([path, top]), normal, rows)


TOWN_FLAT = "chicago_walkup_8m_3f"  # the town's detached lots' kit (see main_street)
# The harbour row read as one building copied (Gemini v205/v206 feat_harbour: same heights,
# widths and rooflines). Each house now takes a height from these, never its neighbour's, a width
# a little either side of the kit's (the lots stand 10-11 m apart, the kit is 8.6 m wide), and a
# setback of up to TOWN_SETBACK m behind the lot's front.
TOWN_HEIGHTS = (0.93, 1.0, 1.08, 1.16)
TOWN_WIDTHS = (0.96, 1.1)
TOWN_SETBACK = 1.2  # m


def main_street(out, g, road, rng, taken, street_trees):
    """Harbour Town's main street on the ridden lakefront road, from routes.json's "town"
    (make_world_level.py): the gutter pan and curb, cut at each drive; a scored sidewalk
    behind a 2 m parkway; front walks and driveways; the houses and the parkway's trees.
    Returns a cKDTree of the street's centre line, or None without a town."""
    with open(os.path.join(SRC, "routes.json")) as f:
        town = json.load(f).get("town")
    if not town:
        return None
    xyz = np.array(town["xyz"], float)
    s = np.array(town["s"], float)
    nrm = np.array(town["normal"], float)
    g0, g1 = town["gutter"]
    c0, c1 = town["curb"]
    w0, w1 = town["walk"]
    fall, up = town["fall"], town["curb_up"]
    lots = town["lots"]
    near = cKDTree(xyz[:, :2])

    def lot_z(z, d):
        return z + 0.02 + up + fall * np.maximum(d - c1, 0.0)

    def drive_z(p):
        k = near.query(p)[1]
        d = ((p - xyz[k, :2]) * nrm[k]).sum(1)
        ramp = np.clip((d - c0) / (w0 - c0), 0.0, 1.0)
        z = xyz[k, 2]
        return z + 0.02 + (lot_z(z, d) - z - 0.02) * ramp

    # The curb's height: flush across each drive's cut, rising over 0.6 m either side.
    hc = np.ones(len(s))
    for lot in lots:
        if lot.get("cut"):
            a, b = lot["cut"]
            mid, half = (a + b) / 2, (b - a) / 2 - 0.6
            hc = np.minimum(hc, np.clip((np.abs(s - mid) - half) / 0.6, 0.0, 1.0))
    out.group("TownStreet", cull=60000, shadows=True)
    z = xyz[:, 2]
    one = np.ones(len(s))
    curb_top = z + 0.02 + up * np.maximum(hc, CUT_LIP)
    # Street to inland: the pan dished 3 cm, the curb's face, top and back, then the walk.
    kerb = [
        (g0 * one, z - 0.15),
        (g0 * one, z + 0.02),
        ((g0 + g1) / 2 * one, z - 0.01),
        (g1 * one, z + 0.015),
        ((g1 + 0.02) * one, curb_top),
        (c1 * one, curb_top),
        (c1 * one, curb_top - TOWN_SKIRT),
    ]
    walk_top = lot_z(z, (w0 + w1) / 2)

    # The parkway's top across it, flaring at each cut down to the drive's apron (drive_z) so
    # no turf edge stands over it.
    def apron(d):
        ramp = np.clip((d - c0) / (w0 - c0), 0.0, 1.0)
        return z + 0.02 + (lot_z(z, d) - z - 0.02) * ramp

    def park_z(d, lift=0.0):
        full = lot_z(z, d) - PARK_RECESS + lift
        return apron(d) + (full - apron(d)) * hc

    pa, pb = c1 + 0.005, w0 - 0.005
    pm = (pa + pb) / 2
    soil_rows = (
        [
            (pa * one, park_z(pa) - TOWN_SKIRT),
            (pa * one, park_z(pa)),
            ((pa + PARK_EDGE) * one, park_z(pa + PARK_EDGE, 0.006)),
        ],
        [
            ((pb - PARK_EDGE) * one, park_z(pb - PARK_EDGE, 0.006)),
            (pb * one, park_z(pb)),
            (pb * one, park_z(pb) - TOWN_SKIRT),
        ],
    )
    turf_rows = [
        ((pa + PARK_EDGE) * one, park_z(pa + PARK_EDGE, 0.006)),
        (pm * one, park_z(pm, PARK_CROWN)),
        ((pb - PARK_EDGE) * one, park_z(pb - PARK_EDGE, 0.006)),
    ]
    # The parkway's runs, between the drives (hc 0 over each drive's own width).
    has = hc > 0.0
    edges = np.flatnonzero(np.diff(np.r_[0, has.astype(int), 0]))
    starts, ends = edges[::2], edges[1::2]
    park_runs = [(max(a - 1, 0), min(b, len(s) - 1)) for a, b in zip(starts, ends, strict=True)]
    walk = [
        (w0 * one, lot_z(z, w0) - TOWN_SKIRT),
        (w0 * one, lot_z(z, w0)),
        (w1 * one, lot_z(z, w1)),
        (w1 * one, lot_z(z, w1) - TOWN_SKIRT),
    ]
    # The yards' runs: where the ground under the band is near the lawn's height.
    yb = YARD_BACK - YARD_EDGE
    fits = np.ones(len(s), bool)
    for d in np.linspace(w1 + 0.5, YARD_BACK, 5):
        p = xyz[:, :2] + nrm * d
        fits &= np.abs(g.z(p[:, 0], p[:, 1]) - lot_z(z, d)) < YARD_FIT
    fits = ndimage.binary_opening(fits, iterations=3)
    edges = np.flatnonzero(np.diff(np.r_[0, fits.astype(int), 0]))
    yard_runs = list(zip(edges[::2], np.minimum(edges[1::2], len(s) - 1), strict=True))
    yard_rows = [
        ((w1 + 0.005) * one, lot_z(z, w1 + 0.005) - PARK_RECESS),
        (yb * one, lot_z(z, yb) - PARK_RECESS),
        (YARD_BACK * one, lot_z(z, YARD_BACK) - TOWN_SKIRT),
    ]
    chunks = 0
    for i0 in range(0, len(s) - 1, TOWN_CHUNK):
        i1 = min(i0 + TOWN_CHUNK, len(s) - 1) + 1
        sl = slice(i0, i1)
        origin = tuple(float(v) for v in xyz[i0])
        mesh = gltf_writer.Mesh()
        conc = mesh.part("concrete")
        joint = mesh.part("joint")
        for rows in (kerb, walk):
            _rows(conc, origin, xyz[sl], nrm[sl], [(a[sl], b[sl]) for a, b in rows])
        turf, soil = mesh.part("turf"), mesh.part("soil")
        for a, b in park_runs:
            a, b = max(a, i0), min(b, i1 - 1)
            if b <= a:
                continue
            ps = slice(a, b + 1)
            _rows(turf, origin, xyz[ps], nrm[ps], [(u[ps], v[ps]) for u, v in turf_rows])
            for rows in soil_rows:
                _rows(soil, origin, xyz[ps], nrm[ps], [(u[ps], v[ps]) for u, v in rows])
        for a, b in yard_runs:
            a, b = max(a, i0), min(b, i1 - 1)
            if b > a:
                ps = slice(a, b + 1)
                _rows(turf, origin, xyz[ps], nrm[ps], [(u[ps], v[ps]) for u, v in yard_rows])
        # Tooled expansion joints across the sidewalk, 18 mm wide, following the 2% cross-slope
        # per corner so the inland side is never buried under the slab.
        for sj in np.arange(math.ceil(s[i0] / TOWN_JOINT) * TOWN_JOINT, s[i1 - 1], TOWN_JOINT):
            k = int(np.clip(np.searchsorted(s, sj), 1, len(s) - 1))
            f = (sj - s[k - 1]) / max(s[k] - s[k - 1], 1e-6)
            p = xyz[k - 1] + (xyz[k] - xyz[k - 1]) * f
            n = nrm[k]
            u = np.array([n[1], -n[0]]) * 0.009
            ox, oy, oz = origin
            quad = []
            for a, du in ((w0 + 0.02, -1), (w0 + 0.02, 1), (w1 - 0.02, 1), (w1 - 0.02, -1)):
                x, y = p[:2] + n * a + u * du
                zz = float(lot_z(p[2], a)) + 0.005
                quad.append(((x - ox) * 100, (y - oy) * 100, (zz - oz) * 100))
            face(joint, quad, (0, 0, 1))
        name = f"town_street_{chunks:02d}"
        out.gltf(name, mesh)
        out.add("TownStreet", name, *origin)
        chunks += 1
    # Short turf on the parkway, scattered at random over it (rows across it showed as stripes
    # of tufts on bare soil in v199) at its top; not over the drives' flares, nor at the street
    # trees and lamps.
    out.group("TownTurf", cull=TURF_CULL, shadows=False)
    posts = np.array([p[:2] for p in town["trees"] + town.get("lamps", [])]).reshape(-1, 2)
    posts = cKDTree(posts) if len(posts) else None
    inner = pb - pa
    blades = 0

    def along(si, lo=0, hi=None):
        # Between the street's samples: snapped to the nearest one, the tufts stood in lines
        # across the lawn with bare soil between (v201, the user's "spotty" harbour grass).
        k = int(np.clip(np.searchsorted(s, si), max(lo, 1), len(s) - 1 if hi is None else hi))
        f = float(np.clip((si - s[k - 1]) / max(s[k] - s[k - 1], 1e-6), 0.0, 1.0))
        q = xyz[k - 1] + (xyz[k] - xyz[k - 1]) * f
        n = nrm[k - 1] + (nrm[k] - nrm[k - 1]) * f
        return k, q, n / max(float(np.hypot(*n[:2])), 1e-6)

    for si in rng.uniform(s[0], s[-1], int((s[-1] - s[0]) * inner * PARK_BLADES)):
        k, q, n = along(si)
        # Over each drive's flare too, on the flare's own slope (hc between the samples, as the
        # mesh has it): skipped wherever hc < 0.9, the flares showed as bare lime triangles
        # (Gemini, v202). Only the drive itself stays bare.
        h = float(np.interp(si, s, hc))
        if h < 0.15:
            continue
        d0 = pa + rng.uniform(0.0, inner)
        near_edge = min(d0 - pa, pb - d0) < CLUMP_BAND
        for d in (d0, d0 + rng.uniform(-0.12, 0.12)) if near_edge else (d0,):
            sc = edge_scale(float(rng.uniform(0.7, 1.1)), min(d - pa, pb - d))
            if not sc:
                continue
            p = q[:2] + n[:2] * d
            if posts is not None and posts.query(p)[0] < 0.5:
                continue
            crown = PARK_CROWN * max(0.0, 1 - abs(d - pm) / (pm - pa))
            full = float(lot_z(q[2], d)) - PARK_RECESS + crown - 0.01
            ramp = float(np.clip((d - c0) / (w0 - c0), 0.0, 1.0))
            low = q[2] + 0.02 + (float(lot_z(q[2], d)) - q[2] - 0.02) * ramp
            zb = float(low + (full - low) * h)
            v = "ABC"[int(rng.integers(3))]
            out.add("TownTurf", PARK_BLADE.format(v, v), *p, zb, rng.uniform(0, 360), sc)
            blades += 1
    # And on the yards: off the walks, drives and houses (a lot's box, w along the street).
    keep_off, paved = [], []
    for lot in lots:
        for key, wid in (("walk", town["walk_w"]), ("drive", town["drive_w"])):
            if lot[key]:
                seg = shapely.LineString([q[:2] for q in lot[key]])
                paved.append(seg.buffer(wid / 2, cap_style="flat"))
                keep_off.append(seg.buffer(wid / 2 + CLUMP_EDGE, cap_style="flat"))
        k = near.query(lot["xyz"][:2])[1]
        n, t = nrm[k], np.array([-nrm[k][1], nrm[k][0]])
        c = np.asarray(lot["xyz"][:2], float)
        corners = [c + t * lot["w"] / 2 * i + n * lot["d"] / 2 * j for i, j in YARD_BOX]
        keep_off.append(shapely.Polygon(corners))
    keep_off = shapely.union_all(keep_off)
    paved = shapely.union_all(paved) if paved else None
    shapely.prepare(keep_off)
    if paved is not None:
        shapely.prepare(paved)
    for a, b in yard_runs:
        for si in rng.uniform(s[a], s[b], int((s[b] - s[a]) * (yb - w1) * PARK_BLADES)):
            k, q, n = along(si, a, b)
            d0 = rng.uniform(w1, yb)
            for d in (d0, d0 + rng.uniform(-0.12, 0.12)):
                p = q[:2] + n[:2] * d
                if shapely.contains_xy(keep_off, *p):
                    continue
                if posts is not None and posts.query(p)[0] < 0.5:
                    continue
                edge = d - w1
                if paved is not None and edge > CLUMP_BAND:
                    edge = min(edge, float(shapely.distance(paved, shapely.Point(p))))
                if d != d0 and edge >= CLUMP_BAND:
                    break  # the second, small clump only beside the concrete
                sc = edge_scale(float(rng.uniform(0.8, 1.2)), edge)
                if not sc:
                    continue
                zb = float(lot_z(q[2], d)) - PARK_RECESS - 0.01
                v = "ABC"[int(rng.integers(3))]
                out.add("TownTurf", PARK_BLADE.format(v, v), *p, zb, rng.uniform(0, 360), sc)
                blades += 1
    # Front walks and drives, one mesh, with scored expansion joints matching the sidewalk.
    origin = tuple(float(v) for v in xyz[len(xyz) // 2])
    mesh = gltf_writer.Mesh()
    conc = mesh.part("concrete")
    wjoint = mesh.part("joint")

    def _slab_joints(a_xy, b_xy, half, z_fn, lift, spacing):
        a2, b2 = np.asarray(a_xy, float), np.asarray(b_xy, float)
        span = max(float(np.hypot(*(b2 - a2))), 0.1)
        u = (b2 - a2) / span
        n = np.array([-u[1], u[0]])
        ox, oy, oz = origin
        for t in np.arange(spacing, span - 0.35, spacing):
            mid = a2 + u * t
            zl = float(z_fn(np.array([mid - n * half]))[0])
            zr = float(z_fn(np.array([mid + n * half]))[0])
            zz = max(zl, zr) + lift + 0.005
            quad = []
            for side, du in (
                (-half + 0.02, -0.009),
                (-half + 0.02, 0.009),
                (half - 0.02, 0.009),
                (half - 0.02, -0.009),
            ):
                x, y = mid + n * side + u * du
                quad.append(((x - ox) * 100, (y - oy) * 100, (zz - oz) * 100))
            face(wjoint, quad, (0, 0, 1))

    for lot in lots:
        (ax, ay, az), (bx, by, bz) = lot["walk"]
        length = max(math.hypot(bx - ax, by - ay), 0.1)

        def walk_z(p, ax=ax, ay=ay, az=az, bx=bx, by=by, bz=bz, length=length):
            t = np.clip(((p[:, 0] - ax) * (bx - ax) + (p[:, 1] - ay) * (by - ay)) / length**2, 0, 1)
            return az + (bz - az) * t

        _slab(conc, origin, (ax, ay), (bx, by), town["walk_w"] / 2, walk_z, lift=0.0)
        _slab_joints((ax, ay), (bx, by), town["walk_w"] / 2, walk_z, 0.0, 1.5)
        if lot["drive"]:
            (ax, ay, _), (bx, by, _) = lot["drive"]
            _slab(conc, origin, (ax, ay), (bx, by), town["drive_w"] / 2, drive_z, lift=0.004)
            _slab_joints((ax, ay), (bx, by), town["drive_w"] / 2, drive_z, 0.004, 2.2)
    out.gltf("town_walks", mesh)
    out.add("TownStreet", "town_walks", *origin)
    # The houses: the kits' own scale, facing the street. The detached harbour kits read as
    # timbered Tudor cottages, not Chicago (v199): a lakefront greystone three-flat stands on
    # each of their lots instead, its front where theirs was and its extra depth behind.
    flat = (
        TOWN_FLAT
        if _copy_kit_dir(out, CITY_KITS[TOWN_FLAT][0], TOWN_FLAT, CITY_KIT_ALBEDO)
        else None
    )
    flats = _kit_variants(out, CITY_KITS[TOWN_FLAT][0], TOWN_FLAT) if flat else []
    # The 15 m walk-ups stand on their own lots (make_world_level's TOWN_HOUSES), each in its
    # brick variants: three facades in four bricks where the row was one three-flat.
    wides = {}
    for big in sorted({lot["kit"] for lot in lots if lot["kit"].startswith("chicago_walkup_15m")}):
        if _copy_kit_dir(out, CITY_KITS[big][0], big, CITY_KIT_ALBEDO):
            wides[big] = _kit_variants(out, CITY_KITS[big][0], big)
    tier = -1
    for lot in lots:
        x, y, zb = lot["xyz"]
        kit, depth, yaw = lot["kit"], lot["d"], lot["yaw"]
        if flat and kit.startswith("harbour_house_"):
            # The lot's yaw is atan2(n.x, -n.y), n pointing away from the street; the harbour
            # kits face it with CITY_KITS' sign +1, the walk-ups with -1, so turned half round.
            kit, depth, yaw = flat, CITY_KITS[flat][2], lot["yaw"] + 180.0
            back = math.radians(lot["yaw"])
            x += math.sin(back) * (depth - lot["d"]) / 2
            y -= math.cos(back) * (depth - lot["d"]) / 2
        base_kit = kit
        if kit == flat:
            kit = flats[int(rng.integers(len(flats)))]
        big = kit in wides
        if big:
            # Fronts at the kits' -Y, as the three-flat's: turned half round from the lot's.
            kit, yaw = wides[kit][int(rng.integers(len(wides[kit])))], lot["yaw"] + 180.0
        elif kit.startswith("chicago_walkup_15m"):
            continue  # its kit is missing
        tier = (tier + 1 + int(rng.integers(len(TOWN_HEIGHTS) - 1))) % len(TOWN_HEIGHTS)
        # The wide ones no wider than their lot: its side yard is 1.5-3 m.
        wide = float(rng.uniform(TOWN_WIDTHS[0], 1.0 if big else TOWN_WIDTHS[1]))
        back = math.radians(lot["yaw"])
        set_back = float(rng.uniform(0.0, TOWN_SETBACK))
        x += math.sin(back) * set_back
        y -= math.cos(back) * set_back
        # The kits' width is their X (CITY_KITS), both the walk-ups and the townhouse.
        mark = (240, 175, 80)
        out.add("HarbourTown", kit, x, y, zb, yaw, (wide, 1.0, TOWN_HEIGHTS[tier]), mark=mark)
        # Wave 4c: Deko_MatrixDemo Nanite window AC units, wall lamps & facade banners.
        if base_kit in _WALKUP_FACADE_SPEC:
            _decorate_walkup_facade(
                out,
                "HarbourProps",
                base_kit,
                x,
                y,
                zb,
                (-math.sin(back), math.cos(back)),
                wide,
                TOWN_HEIGHTS[tier],
                rng,
            )
        # Spaced cafe patio tables in front of Chicago walk-up storefronts (Wave 3 streetscape).
        if kit != "chicago_townhouse" and rng.random() < 0.35:
            cx = x - math.sin(back) * (depth * 0.5 + 1.4)
            cy = y + math.cos(back) * (depth * 0.5 + 1.4)
            if float(road.dist(cx, cy)) > 5.0:
                out.add(
                    "HarbourProps",
                    f"{CITY_PROPS}/SM_CafeTable01",
                    cx,
                    cy,
                    float(g.z(cx, cy)) - 0.02,
                    yaw,
                    1.0,
                )
        reach = math.hypot(lot["w"], depth) / 2
        taken.append((x, y, reach))
        out.clear.append([round(x, 1), round(y, 1), round(reach + 2.0, 1)])
    # Street trees in the parkway, smaller than the park's; grounded to actual terrain g.z and
    # kept well clear of all ridden roads & junctions.
    for k, (x, y, zt) in enumerate(town["trees"]):
        if float(road.dist(x, y)) < 3.4:
            continue
        parts, z_off = street_trees[k % len(street_trees)]
        sc = float(rng.uniform(0.45, 0.62))
        yaw = float(rng.uniform(0, 360))
        gz = min(float(g.z(x, y)), zt)
        for mesh_path in parts:
            out.add("HarbourTrees", mesh_path, x, y, gz + z_off * sc, yaw, sc)
        out.add("HarbourClutter", f"{CITY_PROPS}/SM_UnderTrees01", x, y, gz + 0.02, yaw, 1.0)
        taken.append((x, y, 1.5))
    # Gemini's three signoff views: the saddle, down the sidewalk, and over the town's end.
    houses = [lot for lot in lots if lot["kit"] != "chicago_townhouse"]
    if houses:
        k = int(near.query(houses[len(houses) // 3]["xyz"][:2])[1])
        k2 = min(k + 24, len(s) - 1)
        eye = xyz[k, :2] - nrm[k] * 1.4
        aim = xyz[k2, :2] + nrm[k2] * 9.0
        out.views.append(["feat_street_saddle", [*eye, xyz[k, 2] + 1.45], [*aim, xyz[k2, 2] + 2.2]])
        k = int(near.query(houses[2 * len(houses) // 3]["xyz"][:2])[1])
        k2 = min(k + 28, len(s) - 1)
        mid = (w0 + w1) / 2
        eye = xyz[k, :2] + nrm[k] * mid
        aim = xyz[k2, :2] + nrm[k2] * (mid + 1.5)
        out.views.append(
            ["feat_street_walk", [*eye, walk_top[k] + 1.6], [*aim, walk_top[k2] + 1.2]]
        )
        # Low along the gutter, curb and parkway, for the user's "depressions in the gutter".
        k = int(near.query(houses[len(houses) // 2]["xyz"][:2])[1])
        k2 = min(k + 14, len(s) - 1)
        eye = xyz[k, :2] + nrm[k] * 1.0
        aim = xyz[k2, :2] + nrm[k2] * 2.6
        out.views.append(["feat_gutter", [*eye, xyz[k, 2] + 1.3], [*aim, xyz[k2, 2]]])
    k = int(np.searchsorted(s, s[-1] - 70.0))
    k2 = int(np.searchsorted(s, s[-1] - 150.0))
    eye = xyz[k, :2] - nrm[k] * 35.0
    aim = xyz[k2, :2] + nrm[k2] * 20.0
    out.views.append(["feat_street_end", [*eye, xyz[k, 2] + 22.0], [*aim, xyz[k2, 2] + 2.0]])
    print(
        f"main street: {chunks} street meshes, {len(lots)} houses, "
        f"{sum(1 for lot in lots if lot['drive'])} drives, {len(town['trees'])} trees, "
        f"{len(park_runs)} parkway runs with {blades} turf clumps",
        flush=True,
    )
    return near


# The lighthouse's keeper's house reaches 11 m from its tower: it stands at least this far from
# every road (#1266; on the furthest shore point it stood over the coast road).
LIGHT_CLEAR = 20.0
LIGHT_ISLET = 600.0  # m2: the smallest islet that holds it
LIGHT_REACH = 1600.0  # m from the harbour, north-south counted 1.3 times, as the shore is


def lighthouse_spot(g, road, hx, hy):
    """(x, y, yaw) of the lighthouse: on the top of the furthest islet out in the bay that has
    room for it clear of every road, its house along the islet; else on the furthest such shore
    point."""

    def reach(x, y):
        return np.hypot(x - hx, (y - hy) * 1.3)

    pieces, _count = ndimage.label(g.h > 0.3)
    largest = np.argmax(np.bincount(pieces.ravel())[1:]) + 1
    best = None
    for label, box in enumerate(ndimage.find_objects(pieces), 1):
        rows, cols = np.nonzero(pieces[box] == label)
        if label == largest or len(rows) * g.spacing**2 < LIGHT_ISLET:
            continue
        x = (cols + box[1].start - (g.n - 1) / 2) * g.spacing
        y = (rows + box[0].start - (g.n - 1) / 2) * g.spacing
        mx, my = float(x.mean()), float(y.mean())
        far = float(reach(mx, my))
        if far > LIGHT_REACH or road.dist(x, y).min() < LIGHT_CLEAR or (best and far < best[0]):
            continue
        top = int(np.argmax(g.h[box][rows, cols]))
        yaw = math.degrees(math.atan2(my - y[top], mx - x[top]))
        best = (far, float(x[top]), float(y[top]), yaw)
    if best:
        return best[1:]
    rows, cols = np.nonzero((g.h > 0.3) & (g.sea == 0) & (g.inland < 30))
    x = (cols - (g.n - 1) / 2) * g.spacing
    y = (rows - (g.n - 1) / 2) * g.spacing
    clear = np.flatnonzero((reach(x, y) < LIGHT_REACH) & (road.dist(x, y) >= LIGHT_CLEAR))
    if not len(clear):
        return None
    k = clear[np.argmax(reach(x[clear], y[clear]))]
    return float(x[k]), float(y[k]), 0.0


def harbour(out, g, bio, road, rng, taken):
    """Piers into the bay with boats tied up beside them, more at anchor, a stone quay,
    a coastal harbour town along the waterfront & bike trail, dockside cranes/bollards,
    stone gateway arches, and a lighthouse on the bay's outer point."""
    out.group("Harbour", cull=0)
    out.group("Quay", cull=0)
    out.group("HarbourTown", cull=0)
    out.group("HarbourTrees", cull=80000, shadows=True)
    out.group("HarbourProps", cull=38000, shadows=False)
    out.group("Sidewalks", cull=55000, shadows=False)
    out.gltf("town_sidewalk_seg", _sidewalk_seg_mesh())
    out.gltf("town_driveway_pad", _driveway_pad_mesh())
    hx, hy = bio.world["landmarks"]["harbour"]
    for name, spec in BOATS.items():
        _copy_harbour_kit(out, f"boat_{name}", lambda s=spec: boat(*s))
    for length in (60, 90):
        _copy_harbour_kit(out, f"pier_{length}", lambda ln=length: pier(ln))
    _copy_harbour_kit(out, "lighthouse", lighthouse)
    has_houses = all(
        _copy_harbour_kit(out, f"harbour_house_{k}", None) for k in ("a", "b", "c", "d")
    )
    has_cargo = _copy_harbour_kit(out, "harbour_cargo", None)
    has_stall = _copy_harbour_kit(out, "harbour_market_stall", None)
    has_lake_pav = _copy_harbour_kit(out, "lakefront_pavilion", None)
    has_boathouse = _copy_harbour_kit(out, "modern_boathouse", None)
    has_townhouse = _copy_harbour_kit(out, "chicago_townhouse", None)
    has_overlook = _copy_harbour_kit(out, "lakefront_overlook", None)
    has_lsd = _copy_harbour_kit(out, "lsd_highway_seg", None)
    has_crane = _copy_harbour_kit(out, "harbour_crane", None)
    has_arch = _copy_harbour_kit(out, "stone_arch", None)
    # The bay's shore: land points within 1.6 km whose water side is the bay.
    s = g.spacing
    r0 = int((hy / s) + (g.n - 1) / 2)
    c0 = int((hx / s) + (g.n - 1) / 2)
    k = int(2600 / s)
    win = g.h[r0 - k : r0 + k, c0 - k : c0 + k]
    edge = (win > 0.3) & ndimage.binary_dilation(win <= 0.3) & ~ndimage.binary_erosion(win > 0.3)
    rows, cols = np.nonzero(edge)
    xs = (cols + c0 - k - (g.n - 1) / 2) * s
    ys = (rows + r0 - k - (g.n - 1) / 2) * s
    keep = np.hypot(xs - hx, (ys - hy) * 1.3) < 1500
    xs, ys = xs[keep], ys[keep]
    # Seaward: down the distance-to-land gradient.
    gy2, gx2 = np.gradient(g.inland)
    ax, ay = -g.at(gx2, xs, ys), -g.at(gy2, xs, ys)
    norm = np.hypot(ax, ay) + 1e-6
    ax, ay = ax / norm, ay / norm
    # The quay: rotation-invariant shore nearest the harbour town, concrete blocks along it.
    d_harb = np.hypot(xs - hx, ys - hy)
    order = np.argsort(d_harb)
    quay = [(xs[i], ys[i]) for i in order if d_harb[i] < 1100.0][:120]
    for i, (x, y) in enumerate(quay):
        if i % 2:
            continue
        j = np.argmin(np.hypot(xs - x, ys - y))
        # The engine's 1 m cube: 3 m deep, 16 m along the shore, from 4 m under the sea to 1.5 m.
        yaw = math.degrees(math.atan2(ay[j], ax[j]))
        out.add(
            "Quay",
            "/Engine/BasicShapes/Cube",
            x + ax[j] * 1.5,
            y + ay[j] * 1.5,
            -1.25,
            yaw,
            (3.0, 16.0, 5.5),
            mark=(120, 120, 120),
        )
    # Piers from the quay out into the bay, a few hundred metres apart.
    piers = []
    for i in rng.permutation(len(quay)):
        x, y = quay[i]
        if any(math.hypot(x - px, y - py) < 160 for px, py, *_ in piers) or road.dist(x, y) < 10:
            continue
        j = np.argmin(np.hypot(xs - x, ys - y))
        yaw = math.degrees(math.atan2(ay[j], ax[j]))
        length = 90 if len(piers) % 2 == 0 else 60
        end = (x + ax[j] * length, y + ay[j] * length)
        if float(g.z(*end)) > -0.8:  # the beach shelves gently: deep enough for a boat
            continue
        piers.append((x, y, yaw, length))
        if len(piers) == 4:
            break
    names = list(BOATS)
    boats = 0
    for x, y, yaw, length in piers:
        out.add("Harbour", f"pier_{length}", x, y, 1.6, yaw, mark=(160, 110, 60))
        r = math.radians(yaw)
        along, across = (math.cos(r), math.sin(r)), (-math.sin(r), math.cos(r))
        for t in np.arange(18, length - 6, 16):
            for side in (-1, 1):
                if rng.random() < 0.25:
                    continue
                kind = names[rng.integers(3)]
                beam_m = BOATS[kind][1]
                cx = x + along[0] * t + across[0] * side * (2 + beam_m / 2 + 0.8)
                cy = y + along[1] * t + across[1] * side * (2 + beam_m / 2 + 0.8)
                out.add(
                    "Harbour",
                    f"boat_{kind}",
                    cx,
                    cy,
                    0.0,
                    yaw + rng.choice([0, 180]) + rng.uniform(-3, 3),
                    mark=(250, 250, 250),
                )
                boats += 1
    # At anchor out in the bay, all swung to the same breeze.
    for _ in range(400):
        if boats > 34:
            break
        x, y = hx + rng.normal(0, 500), hy + rng.normal(150, 350)
        if float(g.at(g.sea, x, y)) < 45 or float(g.z(x, y)) > -2:
            continue
        if any(math.hypot(x - tx, y - ty) < 30 for tx, ty, tr in taken):
            continue
        kind = names[rng.integers(len(names))]
        out.add("Harbour", f"boat_{kind}", x, y, 0.0, 200 + rng.normal(0, 12), mark=(250, 250, 250))
        taken.append((x, y, 12))
        boats += 1
    light = lighthouse_spot(g, road, hx, hy)
    if light:
        x, y, yaw = light
        # Its foundations reach 2 m down: they go into the sea or the lowest ground under the
        # tower, or they hang in the air where the islet falls away.
        low = min(float(g.z(x + dx, y + dy)) for dx in (-4.5, 4.5) for dy in (-4.5, 4.5))
        z = min(float(g.z(x, y)) - 0.5, max(low, 0.0) + 1.8)
        out.add("Harbour", "lighthouse", x, y, z, yaw, mark=(255, 60, 60))
        light = (x, y)
    if piers:  # over the quay, out across the boats to the lighthouse
        x, y, *_ = piers[0]
        target = [*light, 8.0] if light else [hx, hy + 600, 0.0]
        out.views.append(["feat_harbour", [x, y - 60, float(g.z(x, y - 60)) + 20], target])
        # Dockside cranes & bollards/ropes along the quay edge near the piers
        bollard = ms("coast", "wooden_bollard")
        rope = ms("coast", "harbour_rope_hemp_old_02")
        for px, py, pyaw, _plen in piers:
            r = math.radians(pyaw)
            side_x, side_y = -math.sin(r), math.cos(r)
            if has_crane:
                cx, cy = px + side_x * 9.0, py + side_y * 9.0
                if road.dist(cx, cy) > 6.5:
                    out.add("Harbour", "harbour_crane", cx, cy, 1.5, pyaw, mark=(180, 140, 80))
                    taken.append((cx, cy, 3.5))
            for d_off in (-16, -8, 15, 23):
                bx, by = px + side_x * d_off, py + side_y * d_off
                if road.dist(bx, by) > 5.0 and g.z(bx, by) > -0.2:
                    out.add(
                        "HarbourProps",
                        bollard,
                        bx,
                        by,
                        max(1.4, float(g.z(bx, by))),
                        rng.uniform(0, 360),
                        rng.uniform(0.9, 1.15),
                    )
                    if rng.random() < 0.55:
                        out.add(
                            "HarbourProps",
                            rope,
                            bx + side_x * 0.8,
                            by + side_y * 0.8,
                            max(1.4, float(g.z(bx, by))),
                            rng.uniform(0, 360),
                            rng.uniform(0.8, 1.2),
                        )

    # Chicago Lakefront Trail (Lincoln Park / Lake Shore Drive cross-section):
    # Water -> green park grass + trees/shrubs + overlooks -> Bike Path -> green park grass +
    # trees/shrubs + benches -> 4-lane divided Lake Shore Drive highway -> Chicago greystone
    # buildings & 34-tower skyline.
    town_houses = []
    overlooks = []
    bench_spots = []
    lsd_segs = 0
    park_shrubs_lake = [
        f"{MS}/coast/bigleaf_hydrangea/SM_bigleaf_hydrangea_VarA",
        f"{MS}/coast/bigleaf_hydrangea/SM_bigleaf_hydrangea_VarC",
        f"{MS}/coast/bigleaf_hydrangea/SM_bigleaf_hydrangea_VarD",
        f"{MS}/urban/boxwood/SM_boxwood_VarC",
        f"{MS}/urban/boxwood/SM_boxwood_VarD",
        f"{MS}/urban/boxwood/SM_boxwood_VarE",
    ]
    park_shrubs_inland = [
        f"{MS}/urban/boxwood/SM_boxwood_VarC",
        f"{MS}/urban/boxwood/SM_boxwood_VarD",
        f"{MS}/urban/boxwood/SM_boxwood_VarE",
    ]
    # Real DZ_Trees Nanite Oak & Maple parkway trees (pivot Z=0 with underground root skirt).
    parkway_trees = URBAN_BROADLEAF
    parkway_tree_spots = []
    town = main_street(out, g, road, rng, taken, parkway_trees)
    if has_houses or has_townhouse:
        house_specs = []
        if has_townhouse:
            house_specs.extend([("chicago_townhouse", 8.8, 12.0), ("chicago_townhouse", 8.8, 12.0)])
        if has_boathouse:
            house_specs.append(("modern_boathouse", 15.4, 9.0))
        if not house_specs:
            house_specs = [
                ("harbour_house_a", 9.6, 7.2),
                ("harbour_house_b", 12.0, 7.8),
                ("harbour_house_c", 11.6, 9.2),
                ("harbour_house_d", 10.6, 6.0),
            ]
        line = road.hub if road.hub is not None else road.line
        bench = f"{EURO_PROPS}/SM_TP2_Bench"
        bench_alt = f"{EURO_PROPS}/SM_TP2_Bench"
        trash_can = f"{EURO_PROPS}/SM_TP2_Trashcan"
        bollard = f"{EURO_PROPS}/SM_TP2_Bollard_1"
        out.group("HarbourClutter", cull=35000, shadows=False)
        revetment = ms("urban", "modular_concrete_median")
        stone_wall = ms("coast", "mossy_stone_wall")
        revet_spots = []
        # Walk along the harbour road (both out from start and wrapping near end)
        # 14 m step ensures 20.4 m Lake Shore Drive segments overlap seamlessly on every curve.
        indices = list(range(25, min(1150, len(line)), 14)) + list(
            range(max(len(line) - 650, 1200), len(line) - 25, 14)
        )
        for k in indices:
            px, py = float(line[k, 0]), float(line[k, 1])
            if math.hypot(px - hx, py - hy) > 1350:
                continue
            tx = float(line[min(k + 4, len(line) - 1), 0] - line[max(k - 4, 0), 0])
            ty = float(line[min(k + 4, len(line) - 1), 1] - line[max(k - 4, 0), 1])
            norm_t = math.hypot(tx, ty) or 1.0
            nx, ny = -ty / norm_t, tx / norm_t
            yaw0 = math.degrees(math.atan2(ty, tx))
            road_in = float(g.at(g.inland, px, py))
            in_town = town is not None and town.query([px, py])[0] < 12.0
            for side in (-1.0, 1.0):
                probe_x, probe_y = px + nx * side * 14.0, py + ny * side * 14.0
                is_lake_side = float(g.at(g.inland, probe_x, probe_y)) < road_in
                if in_town and not is_lake_side:
                    continue  # main_street dresses the town's side
                # Lush Lincoln Park shrubs on BOTH sides of the bike path (manicured boxwood on the
                # sunlit inland parkway side; hydrangeas + boxwood along the shaded lake edge).
                shrub_pool = park_shrubs_lake if is_lake_side else park_shrubs_inland
                for _ in range(2):
                    soff = rng.uniform(5.5, 18.0 if not is_lake_side else 11.5)
                    sx = px + nx * side * soff + rng.uniform(-5.0, 5.0)
                    sy = py + ny * side * soff + rng.uniform(-5.0, 5.0)
                    sz = float(g.z(sx, sy))
                    # Not on the promenade and its steps (bushes grew out of the concrete, the
                    # user, 30 Nov): the lake side's shrubs keep past REVETMENT's outer edge.
                    on_steps = (
                        is_lake_side
                        and road.shore is not None
                        and road.shore.query([sx, sy])[0] < REVETMENT[-2][0] + 1.5
                    )
                    if sz > 0.8 and float(road.dist(sx, sy)) > 4.2 and not on_steps:
                        out.add(
                            "HarbourProps",
                            shrub_pool[int(rng.integers(len(shrub_pool)))],
                            sx,
                            sy,
                            sz - 0.05,
                            rng.uniform(0, 360),
                            float(rng.uniform(0.9, 1.45)),
                        )
                # Lincoln Park / Lake Shore Drive parkway shade-tree allee lining the inland lawn
                # strip between the Lakefront Trail and Lake Shore Drive (~26 m spacing) (G6).
                if not is_lake_side and not any(
                    math.hypot(px - tx0, py - ty0) < 26.0 for tx0, ty0 in parkway_tree_spots
                ):
                    toff = float(rng.uniform(13.5, 19.5))
                    ptx = px + nx * side * toff + float(rng.uniform(-2.0, 2.0))
                    pty = py + ny * side * toff + float(rng.uniform(-2.0, 2.0))
                    ptz = float(g.z(ptx, pty))
                    if ptz > 1.0 and float(road.dist(ptx, pty)) > 9.0:
                        tparts, tz_off = parkway_trees[len(parkway_tree_spots) % len(parkway_trees)]
                        tsc = float(rng.uniform(0.52, 0.72))
                        tyaw = float(rng.uniform(0, 360))
                        for tmesh in tparts:
                            out.add(
                                "HarbourTrees",
                                tmesh,
                                ptx,
                                pty,
                                ptz + tz_off * tsc,
                                tyaw,
                                tsc,
                            )
                        parkway_tree_spots.append((px, py))
                if is_lake_side:
                    # Chicago Lakefront concrete revetment seawall along the shoreline edge (G6).
                    for roff in (6.0, 9.0, 12.0, 15.0, 18.0, 22.0):
                        rx, ry = px + nx * side * roff, py + ny * side * roff
                        rz = float(g.z(rx, ry))
                        if rz <= 0.75:
                            if rz > -1.0 and not any(
                                math.hypot(rx - qx, ry - qy) < 5.5 for qx, qy in revet_spots
                            ):
                                out.add(
                                    "HarbourProps",
                                    revetment,
                                    rx,
                                    ry,
                                    max(rz, -0.25) - 0.1,
                                    yaw0,
                                    1.2,
                                )
                                revet_spots.append((rx, ry))
                            break
                    # Lake-side park bench + bin pairs facing the water (~45 m spacing).
                    # Clamp to trail height so benches never drop beneath the promenade deck.
                    bx, by = px + nx * side * 3.8, py + ny * side * 3.8
                    if (
                        road.dist(bx, by) > 3.1
                        and g.z(bx, by) > 0.9
                        and not any(
                            math.hypot(px - bx0, py - by0) < 42.0 for bx0, by0 in bench_spots
                        )
                    ):
                        byaw = yaw0 + (0.0 if side < 0 else 180.0)
                        bz = max(float(g.z(bx, by)), float(g.z(px, py))) - 0.02
                        bmesh = bench if len(bench_spots) % 3 else bench_alt
                        out.add("HarbourProps", bmesh, bx, by, bz, byaw, 1.0)
                        tx2, ty2 = bx + (tx / norm_t) * 2.1, by + (ty / norm_t) * 2.1
                        if g.z(tx2, ty2) > 0.8:
                            tz = max(float(g.z(tx2, ty2)), float(g.z(px, py))) - 0.02
                            out.add(
                                "HarbourClutter",
                                trash_can,
                                tx2,
                                ty2,
                                tz,
                                byaw,
                                1.0,
                            )
                        bench_spots.append((px, py))
                    # Keep the lake side open park grass + shrubs + spaced boardwalk overlooks
                    if (
                        has_overlook
                        and len(overlooks) < 6
                        and not any(math.hypot(px - ox, py - oy) < 180.0 for ox, oy in overlooks)
                    ):
                        ox, oy = px + nx * side * 11.5, py + ny * side * 11.5
                        oz = float(g.z(ox, oy))
                        if oz > 0.6 and float(road.dist(ox, oy)) > 6.0:
                            oyaw = yaw0 + (0.0 if side < 0 else 180.0)
                            out.add("HarbourTown", "lakefront_overlook", ox, oy, oz - 0.1, oyaw)
                            # Pair of steel trail bollards flanking the overlook entrance.
                            for bsign in (-1.6, 1.6):
                                lx = px + nx * side * 3.0 + (tx / norm_t) * bsign
                                ly = py + ny * side * 3.0 + (ty / norm_t) * bsign
                                if g.z(lx, ly) > 0.8:
                                    lz = max(float(g.z(lx, ly)), float(g.z(px, py))) - 0.02
                                    out.add(
                                        "HarbourClutter",
                                        bollard,
                                        lx,
                                        ly,
                                        lz,
                                        yaw0,
                                        1.0,
                                    )
                            overlooks.append((px, py))
                            taken.append((ox, oy, 7.0))
                            out.clear.append([round(ox, 1), round(oy, 1), 8.0])
                    continue

                # Inland side band 1 (4.0 m): spaced park bench + trash can (~45 m apart, G6)
                bx, by = px + nx * side * 4.0, py + ny * side * 4.0
                if (
                    road.dist(bx, by) > 3.2
                    and g.z(bx, by) > 1.0
                    and not any(math.hypot(px - bx0, py - by0) < 42.0 for bx0, by0 in bench_spots)
                    and rng.random() < 0.70
                ):
                    byaw = yaw0 + (0.0 if side < 0 else 180.0)
                    bmesh = bench if len(bench_spots) % 3 else bench_alt
                    out.add("HarbourProps", bmesh, bx, by, float(g.z(bx, by)) - 0.02, byaw, 1.0)
                    if rng.random() < 0.6:
                        tx2, ty2 = bx + (tx / norm_t) * 2.1, by + (ty / norm_t) * 2.1
                        if g.z(tx2, ty2) > 0.9:
                            out.add(
                                "HarbourClutter",
                                trash_can,
                                tx2,
                                ty2,
                                float(g.z(tx2, ty2)) - 0.02,
                                byaw,
                                1.0,
                            )
                    bench_spots.append((px, py))

                # Bands 2 and 3, Lake Shore Drive and the buildings behind it, gave way to the
                # main street (a 4-lane stub ending outside the town read as a dead end).
                if town is not None:
                    continue
                # Inland side band 2 (38 m): 4-lane divided Lake Shore Drive highway!
                if has_lsd:
                    lx, ly = px + nx * side * 38.0, py + ny * side * 38.0
                    lz = float(g.z(lx, ly))
                    if lz > 0.9 and float(road.dist(lx, ly)) > 26.0:
                        out.add(
                            "HarbourTown",
                            "lsd_highway_seg",
                            lx,
                            ly,
                            lz + 0.05,
                            yaw0,
                            mark=(70, 75, 85),
                        )
                        out.clear.append([round(lx, 1), round(ly, 1), 11.5])
                        taken.append((lx, ly, 9.5))
                        lsd_segs += 1
                        # Continuous raised concrete sidewalk + curb pitched to the road grade
                        swx, swy = px + nx * side * 50.5, py + ny * side * 50.5
                        swz = float(g.z(swx, swy))
                        if swz > 0.9:
                            ux_s, uy_s = tx / norm_t, ty / norm_t
                            sw_yaw = yaw0 + (0.0 if side > 0 else 180.0)
                            sgn_s = 1.0 if side > 0 else -1.0
                            z_a = float(g.z(swx - ux_s * sgn_s * 6.5, swy - uy_s * sgn_s * 6.5))
                            z_b = float(g.z(swx + ux_s * sgn_s * 6.5, swy + uy_s * sgn_s * 6.5))
                            sw_pitch = math.degrees(math.atan2(z_b - z_a, 13.0))
                            out.add(
                                "Sidewalks",
                                "town_sidewalk_seg",
                                swx,
                                swy,
                                0.5 * (z_a + z_b),
                                sw_yaw,
                                1.0,
                                sw_pitch,
                                0.0,
                            )

                # Inland side band 3 (58-82 m, across Lake Shore Drive): Chicago buildings!
                if len(town_houses) >= 28:
                    continue
                hname, hw, hd = house_specs[int(rng.integers(len(house_specs)))]
                off = rng.uniform(58.0, 82.0)
                cx, cy = px + nx * side * off, py + ny * side * off
                yaw = yaw0 + (0.0 if side < 0 else 180.0) + rng.uniform(-5.0, 5.0)
                c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
                corners = [
                    (cx + dx * c - dy * s, cy + dx * s + dy * c)
                    for dx in (-hw * 0.5, hw * 0.5)
                    for dy in (-hd * 0.5, hd * 0.5)
                ]
                zs = [float(g.z(qx, qy)) for qx, qy in corners]
                if min(zs) < 1.2 or max(zs) - min(zs) > 2.8:
                    continue
                if min(float(road.dist(qx, qy)) for qx, qy in corners) < 46.0:
                    continue
                reach = math.hypot(hw, hd) * 0.5
                if any(
                    math.hypot(cx - qx, cy - qy) < qr + reach + 3.0 for qx, qy, qr in town_houses
                ):
                    continue
                if any(math.hypot(cx - tx2, cy - ty2) < tr + reach + 2.0 for tx2, ty2, tr in taken):
                    continue
                z_base = float(np.percentile(zs, 35))
                bscale = float(rng.uniform(0.85, 1.28))
                out.add("HarbourTown", hname, cx, cy, z_base, yaw, bscale, mark=(240, 175, 80))
                # Concrete driveway pitched cleanly from the building entrance to the sidewalk
                dw_p0x, dw_p0y = px + nx * side * 50.5, py + ny * side * 50.5
                dw_p1x, dw_p1y = px + nx * side * off, py + ny * side * off
                dw_z0, dw_z1 = float(g.z(dw_p0x, dw_p0y)), float(g.z(dw_p1x, dw_p1y))
                dw_span = max(4.0, abs(off - 50.5))
                if min(dw_z0, dw_z1) > 0.9:
                    dwx, dwy, dwz = (
                        0.5 * (dw_p0x + dw_p1x),
                        0.5 * (dw_p0y + dw_p1y),
                        0.5 * (dw_z0 + dw_z1),
                    )
                    dw_yaw = math.degrees(math.atan2(dw_p1y - dw_p0y, dw_p1x - dw_p0x))
                    dw_pitch = math.degrees(math.atan2(dw_z1 - dw_z0, dw_span))
                    out.add(
                        "Sidewalks",
                        "town_driveway_pad",
                        dwx,
                        dwy,
                        dwz,
                        dw_yaw,
                        (dw_span / 12.0, 1.0, 1.0),
                        dw_pitch,
                        0.0,
                    )
                    if len(town_houses) == 3:
                        # QA camera looking right down the Harbour Town sidewalk & driveways
                        ux_h, uy_h = tx / norm_t, ty / norm_t
                        swx_v = px + nx * side * 50.5
                        swy_v = py + ny * side * 50.5
                        swz_v = float(g.z(swx_v, swy_v))
                        out.views.append(
                            [
                                "feat_sidewalk",
                                [swx_v - ux_h * 22.0, swy_v - uy_h * 22.0, swz_v + 2.4],
                                [
                                    swx_v + ux_h * 14.0 + nx * side * 5.0,
                                    swy_v + uy_h * 14.0 + ny * side * 5.0,
                                    swz_v + 1.8,
                                ],
                            ]
                        )
                town_houses.append((cx, cy, reach))
                taken.append((cx, cy, reach))
                out.clear.append([round(cx, 1), round(cy, 1), round(reach + 4.5, 1)])
        print(
            f"lakefront: {lsd_segs} Lake Shore Drive segments, {len(town_houses)} buildings",
            flush=True,
        )
        # Also place stone seawall/harbour walls, waterfront warehouses, coastal houses & cargo
        # stacks along the inland quay edge behind the piers so the harbourfront reads as a port.
        quay_buildings = 0
        quay_cargo = 0
        for i in range(0, len(quay), 6):
            qx, qy = quay[i]
            j = np.argmin(np.hypot(xs - qx, ys - qy))
            wyaw = math.degrees(math.atan2(ay[j], ax[j])) + 90.0
            wx, wy = qx - ax[j] * 4.0, qy - ay[j] * 4.0
            if road.dist(wx, wy) > 5.0 and g.z(wx, wy) > 0.8:
                out.add("HarbourProps", stone_wall, wx, wy, float(g.z(wx, wy)) - 0.15, wyaw, 1.1)
            # Dockside cargo containers, crate clusters, and market stalls near the quay apron
            if has_cargo and i % 12 == 0:
                cx, cy = qx - ax[j] * rng.uniform(7.5, 13.0), qy - ay[j] * rng.uniform(7.5, 13.0)
                if road.dist(cx, cy) > 5.5 and g.z(cx, cy) > 1.0:
                    if i % 36 == 0:
                        cidx = int(rng.integers(1, 5))
                        prop_name = f"{DEKO_PROPS}/SM_ShippingContainer_A0{cidx}_N1"
                    elif has_stall and i % 24 == 0:
                        prop_name = "harbour_market_stall"
                    else:
                        prop_name = "harbour_cargo"
                    out.add(
                        "HarbourProps",
                        prop_name,
                        cx,
                        cy,
                        float(g.z(cx, cy)) - 0.05,
                        wyaw + rng.uniform(-18, 18),
                    )
                    if i % 36 == 0:
                        # Nanite chain-link security fence + European barrier flanking cargo stacks
                        ux_q, uy_q = -ay[j], ax[j]
                        fx, fy = cx + ux_q * 4.2, cy + uy_q * 4.2
                        if road.dist(fx, fy) > 5.0 and g.z(fx, fy) > 0.8:
                            out.add(
                                "HarbourProps",
                                f"{DEKO_PROPS}/SM_Fence_ChainLink_A01_N1",
                                fx,
                                fy,
                                float(g.z(fx, fy)) - 0.02,
                                wyaw,
                                1.0,
                            )
                        bx_q, by_q = cx - ux_q * 3.8, cy - uy_q * 3.8
                        if road.dist(bx_q, by_q) > 5.0 and g.z(bx_q, by_q) > 0.8:
                            out.add(
                                "HarbourProps",
                                f"{EURO_PROPS}/SM_TP2_Barrier_1",
                                bx_q,
                                by_q,
                                float(g.z(bx_q, by_q)) - 0.02,
                                wyaw + 90.0,
                                1.0,
                            )
                    quay_cargo += 1
        # Waterfront row of modern marina boathouses and lakefront pavilions standing
        # 18-34 m inland behind the quay (100% modern Chicago Lakefront marina vibe).
        quay_specs = []
        if has_boathouse:
            quay_specs.extend([("modern_boathouse", 15.4, 9.0), ("modern_boathouse", 15.4, 9.0)])
        if has_lake_pav:
            quay_specs.append(("lakefront_pavilion", 8.0, 4.8))
        if not quay_specs:
            quay_specs.extend(house_specs)
        for i in range(0, len(quay), 10):
            if quay_buildings >= 16:
                break
            qx, qy = quay[i]
            j = np.argmin(np.hypot(xs - qx, ys - qy))
            # Face the bay (+ax, +ay): front is -Y in Blender (+Y in UE), so yaw = sea_angle - 90
            sea_yaw = math.degrees(math.atan2(ay[j], ax[j])) - 90.0 + rng.uniform(-5.0, 5.0)
            hname, hw, hd = quay_specs[int(rng.integers(len(quay_specs)))]
            inland_off = rng.uniform(19.0, 34.0)
            cx, cy = qx - ax[j] * inland_off, qy - ay[j] * inland_off
            c, s = math.cos(math.radians(sea_yaw)), math.sin(math.radians(sea_yaw))
            corners = [
                (cx + dx * c - dy * s, cy + dx * s + dy * c)
                for dx in (-hw * 0.5, hw * 0.5)
                for dy in (-hd * 0.5, hd * 0.5)
            ]
            zs = [float(g.z(px2, py2)) for px2, py2 in corners]
            if min(zs) < 0.8 or max(zs) - min(zs) > 2.6:
                continue
            if min(float(road.dist(px2, py2)) for px2, py2 in corners) < 7.0:
                continue
            reach = math.hypot(hw, hd) * 0.5
            if any(math.hypot(cx - tx2, cy - ty2) < tr + reach + 2.5 for tx2, ty2, tr in taken):
                continue
            z_base = float(np.percentile(zs, 35))
            out.add("HarbourTown", hname, cx, cy, z_base, sea_yaw, mark=(240, 175, 80))
            taken.append((cx, cy, reach))
            out.clear.append([round(cx, 1), round(cy, 1), round(reach + 4.5, 1)])
            quay_buildings += 1
            if has_cargo:
                gx, gy = cx + ax[j] * (hd * 0.5 + 3.2), cy + ay[j] * (hd * 0.5 + 3.2)
                if road.dist(gx, gy) > 5.0 and g.z(gx, gy) > 0.8:
                    out.add(
                        "HarbourProps",
                        "harbour_cargo",
                        gx,
                        gy,
                        float(g.z(gx, gy)) - 0.05,
                        sea_yaw + rng.uniform(-18, 18),
                    )
                    quay_cargo += 1
        print(
            f"harbour quayfront: {quay_buildings} waterfront buildings, {quay_cargo} cargo stacks",
            flush=True,
        )

        if town_houses:
            # Eye-level view riding through Harbour Town
            k_view = min(140, len(line) - 35)
            p0, p1 = line[k_view], line[k_view + 30]
            out.views.append(
                [
                    "feat_harbour_town",
                    [float(p0[0]), float(p0[1]), float(p0[2]) + 1.8],
                    [float(p1[0]), float(p1[1]), float(p1[2]) + 2.8],
                ]
            )

    # Modern Chicago Lakefront park shelters spaced along the coastal bike trail
    if has_lake_pav:
        line = road.hub if road.hub is not None else road.line
        lake_pavs = 0
        for k in range(180, min(1400, len(line) - 20), 260):
            if lake_pavs >= 5:
                break
            px, py = float(line[k, 0]), float(line[k, 1])
            tx = float(line[min(k + 4, len(line) - 1), 0] - line[max(k - 4, 0), 0])
            ty = float(line[min(k + 4, len(line) - 1), 1] - line[max(k - 4, 0), 1])
            norm_t = math.hypot(tx, ty) or 1.0
            nx, ny = -ty / norm_t, tx / norm_t
            yaw0 = math.degrees(math.atan2(ty, tx))
            for side in (-1.0, 1.0):
                cx, cy = px + nx * side * 10.5, py + ny * side * 10.5
                cz = float(g.z(cx, cy))
                if (
                    cz > 1.2
                    and float(g.at(g.slope, cx, cy)) < 0.22
                    and road.dist(cx, cy) > 6.5
                    and not any(math.hypot(cx - tx2, cy - ty2) < tr + 5.5 for tx2, ty2, tr in taken)
                ):
                    yaw = yaw0 + (0.0 if side < 0 else 180.0)
                    out.add("HarbourTown", "lakefront_pavilion", cx, cy, cz - 0.05, yaw)
                    taken.append((cx, cy, 4.5))
                    out.clear.append([round(cx, 1), round(cy, 1), 6.0])
                    lake_pavs += 1
                    break

    # Landmark stone gateway arches: keep medieval stone arch on Vael's mountain approach (leave
    # Harbour Isle's modern Chicago Lakefront trail open with unobstructed water sightlines).
    arches = 0
    if has_arch:
        line = road.line
        arch_spots = []
        for first, _last in _stretch_range("Vael", road)[:1]:
            arch_spots.append(first + 180)
        for k in arch_spots:
            if k < 10 or k >= len(line) - 10:
                continue
            p = line[k]
            if float(p[2]) < 1.5:
                continue
            tx = float(line[k + 4, 0] - line[k - 4, 0])
            ty = float(line[k + 4, 1] - line[k - 4, 1])
            ayaw = math.degrees(math.atan2(ty, tx))
            out.add(
                "HarbourTown",
                "stone_arch",
                float(p[0]),
                float(p[1]),
                float(p[2]) - 0.05,
                ayaw,
                mark=(220, 220, 240),
            )
            taken.append((float(p[0]), float(p[1]), 6.5))
            out.clear.append([round(float(p[0]), 1), round(float(p[1]), 1), 8.0])
            arches += 1
            if arches == 1:
                p_eye = line[max(0, k - 32)]
                out.views.append(
                    [
                        "feat_stone_arch",
                        [float(p_eye[0]), float(p_eye[1]), float(p_eye[2]) + 1.7],
                        [float(p[0]), float(p[1]), float(p[2]) + 3.5],
                    ]
                )

    print(
        f"harbour: {len(piers)} piers, {boats} boats, quay {len(quay) // 2} blocks, "
        f"{len(town_houses)} town houses, {arches} stone arches",
        flush=True,
    )


STAY_RADIUS = 5  # cm
# Conservative corridors on both lanes, including the cockpit's lean and the chase
# camera 5.3-7.1 m behind the bike (RidePawn.cpp). Heights are relative to the grade.
STAY_ENVELOPES = {"rider/eyes": (210, -10, 190), "chase": (210, 100, 300)}


def stay_clearance(road, start, end, envelope):
    """Minimum lateral clearance (cm) where the stay overlaps the envelope's height.

    Clip the entire cable against each road segment's longitudinal and grade-relative
    height slabs, then measure its lateral sweep over that interval. A 2 m still strip
    can miss a crossing between frames. Expand the slabs by the cable radius.
    """
    half, bottom, top = envelope
    leg = np.diff(road, axis=0)
    length = np.linalg.norm(leg[:, :2], axis=1)
    keep = length > 1e-6
    leg, length, road = leg[keep], length[keep], road[:-1][keep]
    fwd = leg[:, :2] / length[:, None]
    right = fwd[:, ::-1] * (-1, 1)
    delta = np.asarray(end) - start
    a = np.asarray(start) - road
    along = np.sum(a[:, :2] * fwd, axis=1)
    along_step = fwd @ delta[:2]
    slope = leg[:, 2] / length
    vertical_pad = STAY_RADIUS * np.hypot(1, slope)
    lo, hi = np.zeros(len(road)), np.ones(len(road))
    for value, step, low, high in (
        (along, along_step, -STAY_RADIUS, length + STAY_RADIUS),
        (
            a[:, 2] - slope * along,
            delta[2] - slope * along_step,
            bottom - vertical_pad,
            top + vertical_pad,
        ),
    ):
        flat = np.abs(step) < 1e-9
        hi[flat & ((value < low) | (value > high))] = -1.0
        safe = np.where(flat, 1.0, step)
        p, q = (low - value) / safe, (high - value) / safe
        lo = np.where(flat, lo, np.maximum(lo, np.minimum(p, q)))
        hi = np.where(flat, hi, np.minimum(hi, np.maximum(p, q)))
    hit = lo <= hi
    side = np.sum(a[hit, :2] * right[hit], axis=1)
    side_step = right[hit] @ delta[:2]
    p, q = side + lo[hit] * side_step, side + hi[hit] * side_step
    gap = np.where(p * q <= 0.0, 0.0, np.minimum(np.abs(p), np.abs(q)))
    return float(np.min(gap, initial=np.inf) - half - STAY_RADIUS)


def bridges(out, g, road):
    """Each bridge built where it stands: a box girder under the road deck, parapets, piers down
    to the sea floor; the longest is cable-stayed, from two towers."""
    out.group("Bridges", cull=0)
    longest = max(range(len(road.spans)), key=lambda i: road.spans[i][1] - road.spans[i][0])
    half = (ROAD_HALF + 0.2) * 100
    for i, (a, b) in enumerate(road.spans):
        mesh = gltf_writer.Mesh()
        concrete, steel, cable = mesh.part("concrete"), mesh.part("steel"), mesh.part("cable")
        pts = road.line[a : b + 1 : 4]
        o = pts[0]
        local = [((x - o[0]) * 100, (y - o[1]) * 100, (z - o[2]) * 100 + 2) for x, y, z in pts]
        sweep(
            concrete,
            local,
            [
                (-half - 40, -20),
                (-half - 40, -90),
                (-half + 60, -200),
                (half - 60, -200),
                (half + 40, -90),
                (half + 40, -20),
            ],
            closed=True,
        )
        for sgn in (-1, 1):
            edge = half + 20
            sweep(
                concrete,
                local,
                [
                    (sgn * edge, -22),
                    (sgn * edge, 75),
                    (sgn * (edge + 25), 75),
                    (sgn * (edge + 25), -22),
                ][::sgn],
            )
            # The top rail, a closed bar on posts from the parapet: open underneath and floating
            # with nothing under it, its inside showed from the road and its thin faces flickered
            # (13 Nov QA: "fuzzy artifacts around the top rail").
            sweep(
                steel,
                local,
                [
                    (sgn * (edge + 5), 100),
                    (sgn * (edge + 5), 112),
                    (sgn * (edge + 20), 112),
                    (sgn * (edge + 20), 100),
                ],
                closed=True,
            )
            for j, (x, y, z) in enumerate(local):
                d = np.subtract(local[min(j + 1, len(local) - 1)], local[max(j - 1, 0)])
                length = math.hypot(d[0], d[1]) or 1.0
                rx, ry = -d[1] / length, d[0] / length
                across = sgn * (edge + 12.5)
                yaw = math.degrees(math.atan2(d[1], d[0]))
                box(steel, (x + rx * across, y + ry * across, z + 87.5), (8, 8, 26), yaw)
        # Piers wherever the ground is well below the deck, about every 45 m.
        ground = g.z(pts[:, 0], pts[:, 1])
        seg = np.r_[0, np.cumsum(np.linalg.norm(np.diff(pts[:, :2], axis=0), axis=1))]
        stayed = i == longest
        water = np.flatnonzero(ground < 0)
        towers = []
        if stayed and len(water):
            w0, w1 = seg[water[0]], seg[water[-1]]
            towers = [w0 + (w1 - w0) * f for f in (0.28, 0.72)]
        clearance = dict.fromkeys(STAY_ENVELOPES, math.inf)
        corridor = (road.line[max(0, a - 8) : b + 9] - o) * 100 if towers else None
        spacing = 160 if stayed else 45
        for s in np.arange(spacing / 2, seg[-1], spacing):
            j = np.searchsorted(seg, s)
            if pts[j, 2] - ground[j] < 4:
                continue
            if any(abs(s - t) < 40 for t in towers):
                continue
            x, y, z = local[j]
            d = np.subtract(local[min(j + 1, len(local) - 1)], local[max(j - 1, 0)])
            yaw = math.degrees(math.atan2(d[1], d[0]))
            bottom = (ground[j] - o[2] - 3) * 100
            for side in (-1, 1):
                r = math.radians(yaw + 90)
                cx, cy = x + math.cos(r) * side * half * 0.5, y + math.sin(r) * side * half * 0.5
                tube(concrete, [(cx, cy, bottom), (cx, cy, z - 200)], 75, 10)
            box(concrete, (x, y, z - 230), (220, half * 2 + 60, 60), yaw)
        for t in towers:
            j = np.searchsorted(seg, t)
            x, y, z = local[j]
            d = np.subtract(local[min(j + 1, len(local) - 1)], local[max(j - 1, 0)])
            yaw = math.degrees(math.atan2(d[1], d[0]))
            r = math.radians(yaw + 90)
            bottom = (ground[j] - o[2] - 3) * 100
            top = z + 5500
            legs = []
            for side in (-1, 1):
                foot = (
                    x + math.cos(r) * side * (half + 250),
                    y + math.sin(r) * side * (half + 250),
                )
                head = (x + math.cos(r) * side * 120, y + math.sin(r) * side * 120)
                tube(concrete, [(*foot, bottom), (*foot, z - 100)], [140, 120], 10)
                tube(concrete, [(*foot, z - 100), (*head, top)], [120, 70], 10)
                legs.append((foot, head))
            box(concrete, (x, y, top - 600), (160, 300, 160), yaw)
            box(concrete, (x, y, z - 220), (260, half * 2 + 700, 140), yaw)
            # Stays fan from the tower head to the deck edges, out to 200 m each way.
            for dist in np.arange(20, 205, 12):
                for direction in (-1, 1):
                    s2 = t + direction * dist
                    if s2 < 0 or s2 > seg[-1]:
                        continue
                    k = np.searchsorted(seg, s2)
                    kx, ky, kz = local[k]
                    dx, dy, _ = np.subtract(local[min(k + 1, len(local) - 1)], local[max(k - 1, 0)])
                    length = math.hypot(dx, dy) or 1.0
                    # The deck anchor belongs to this station's parapet, not the tower's
                    # cross-section 200 m away. Match the parapet sweep's frame.
                    rx, ry = -dy / length, dx / length
                    for side, (foot, head) in zip((-1, 1), legs, strict=True):
                        hz = top - 400 - dist * 4
                        u = (hz - (z - 100)) / (top - (z - 100))
                        hx, hy = (f + (h - f) * u for f, h in zip(foot, head, strict=True))
                        anchor = (hx, hy, hz)
                        deck = (
                            kx + rx * side * (half + 30),
                            ky + ry * side * (half + 30),
                            kz + 60,
                        )
                        for name, envelope in STAY_ENVELOPES.items():
                            gap = stay_clearance(corridor, anchor, deck, envelope)
                            if gap <= 0:
                                raise ValueError(
                                    f"bridge {i} stay at {s2:.0f} m intersects {name} "
                                    f"envelope by {-gap:.1f} cm (side {side:+d})"
                                )
                            clearance[name] = min(clearance[name], gap)
                        tube(cable, [anchor, deck], STAY_RADIUS, 4, cap=False)
        if towers:
            print(
                "bridge stay clearance: "
                + ", ".join(f"{name} {gap:.1f} cm" for name, gap in clearance.items()),
                flush=True,
            )
        out.gltf(f"bridge_{i}", mesh)
        out.add("Bridges", f"bridge_{i}", o[0], o[1], o[2], mark=(200, 200, 210))
        length = seg[-1]
        if stayed:  # from the shore off to one side, the whole span in view
            mid = pts[len(pts) // 2]
            d = pts[-1, :2] - pts[0, :2]
            side = np.array([-d[1], d[0]]) / np.linalg.norm(d)
            eye = mid[:2] + side * 420
            out.views.append(["feat_bridge", [*eye, mid[2] + 25], mid.tolist()])
        print(f"bridge {i}: {length:.0f} m{', cable-stayed' if stayed else ''}", flush=True)


def preview(g, road, out):
    """features.png: the ground, the road, and every placement as a dot."""
    n = 2048
    step = g.n / n
    every = max(1, round(step))  # a low-res smoke test's map is under 2048 samples
    h = g.h[::every, ::every]
    img = np.zeros((*h.shape, 3), np.uint8)
    land = h > 0.3
    shade = np.clip(90 + h * 0.25, 60, 255)
    img[land] = np.stack([shade * 0.55, shade * 0.75, shade * 0.45], -1)[land].astype(np.uint8)
    img[~land] = (30, 60, 110)
    im = Image.fromarray(img)
    draw = ImageDraw.Draw(im)
    scale = h.shape[0] / (g.n * g.spacing)

    def px(x, y):
        return (x * scale + h.shape[1] / 2, y * scale + h.shape[0] / 2)

    pts = [px(x, y) for x, y, _ in road.line[::40]]
    draw.line(pts, fill=(230, 220, 200), width=1)
    for x, y, colour in out.marks:
        cx, cy = px(x, y)
        draw.ellipse((cx - 2, cy - 2, cx + 2, cy + 2), fill=colour)
    for item in out.spin:
        cx, cy = px(item[1] / 100, item[2] / 100)
        draw.ellipse((cx - 3, cy - 3, cx + 3, cy + 3), outline=(255, 255, 255))
    im.save(f"{SRC}/features.png")


# Cairns on the Moor (gap 12, signs of people): dry-stacked piles of flat stones on the knolls
# by the road, a walker's waymarks. Each stone is the tundra boulder (287 x 212 cm, 178 tall, its
# pivot 20 cm above its base) squashed flat; CAIRN_EVERY m of moor road apart at least.
CAIRN_STONE = ms("mountain", "tundra_boulder")
CAIRN_EVERY = 450.0
CAIRN_REACH = (6.0, 220.0)  # m from the road


def cairn(out, rng, x, y, z):
    """One cairn round (x, y) on ground z (m): rings of stones narrowing up to a capstone."""
    height = rng.uniform(1.2, 2.1)
    base = rng.uniform(0.55, 0.8)
    level, k = 0.0, 0
    while level < height - 0.15:
        r = base * (1 - level / height) ** 0.8
        flat = rng.uniform(0.09, 0.13)  # of 178 cm
        size = rng.uniform(0.15, 0.2)  # of 287 cm
        count = max(1, round(2 * math.pi * r / (2.87 * size * 0.8)))
        turn = rng.uniform(0, 2 * math.pi)
        for i in range(count if r > 0.12 else 1):
            a = turn + 2 * math.pi * i / count
            reach = r * 0.8 if r > 0.12 else 0.0
            out.add(
                "Cairns",
                CAIRN_STONE,
                x + reach * math.cos(a),
                y + reach * math.sin(a),
                z + level + 0.198 * flat * rng.uniform(0.6, 1.0),
                math.degrees(a) + 90 + rng.normal(0, 15),
                (size, size * rng.uniform(0.85, 1.15), flat),
                rng.normal(0, 4),
                rng.normal(0, 4) - 5 * (reach > 0),  # leaning in
            )
        level += 1.78 * flat * 0.72
        k += 1
    s = rng.uniform(0.1, 0.13)
    out.add("Cairns", CAIRN_STONE, x, y, z + level, rng.uniform(0, 360), (s, s * 0.8, s * 1.1))


def cairns(out, g, bio, road, rng, taken):
    """Cairns on the Moor's knolls near its roads, spaced along them."""
    out.group("Cairns", cull=60000)
    pts = road.tree.data
    moor = pts[bio.best(pts[:, 0], pts[:, 1]) == "heath"]
    placed = []
    for k in rng.permutation(len(moor)):
        px, py = moor[k]
        if any(math.hypot(px - cx, py - cy) < CAIRN_EVERY for cx, cy in placed):
            continue
        # The highest of a few spots off the road here, if it stands up from its surroundings.
        best = None
        for _ in range(24):
            d = rng.uniform(*CAIRN_REACH)
            a = rng.uniform(0, 2 * math.pi)
            x, y = px + d * math.cos(a), py + d * math.sin(a)
            if road.dist(x, y) < CAIRN_REACH[0] or bio.best(x, y) != "heath":
                continue
            if g.at(g.slope, x, y) > 0.25 or g.z(x, y) < 5:
                continue
            if any(math.hypot(x - tx, y - ty) < tr + 2 for tx, ty, tr in taken):
                continue
            rise = g.at(g.prominence, x, y)
            if rise > 3 and (best is None or rise > best[0]):
                best = (rise, x, y)
        if best is None:
            continue
        _, x, y = best
        z = min(g.z(x + dx, y + dy) for dx in (-0.8, 0.8) for dy in (-0.8, 0.8))
        cairn(out, rng, x, y, z)
        placed.append((px, py))
        taken.append((x, y, 1.0))
        out.marks.append((x, y, (240, 240, 240)))
    print(f"cairns: {len(placed)}", flush=True)


# --- hamlets and the tower ----------------------------------------------------------------

# Gap 12, signs of people: a hamlet of cottages and a barn on each island off the harbour, and a
# ruined tower on a knoll of Vael. Their walls, roofs and stone are Poly Haven sets on the meshes'
# own UVs (in metres), climb_world.py's M_Feature_<slot>: [set, metres a repeat, tint].
TEXTURES = {
    "plaster": ["worn_mossy_plasterwall", 2.5, [0.95, 0.95, 0.92]],
    "ochre": ["worn_mossy_plasterwall", 2.5, [1.12, 0.88, 0.62]],
    "slate": ["grey_roof_tiles", 2.6, [1.0, 1.0, 1.0]],
    "clay": ["grey_roof_tiles_02", 2.4, [1.55, 0.8, 0.55]],
    "stone": ["japanese_stone_wall", 2.4, [1.0, 1.0, 1.0]],
    "siding": ["weathered_plank_siding", 1.8, [1.4, 1.35, 1.3]],
    "boards": ["dark_wooden_planks", 1.5, [1.0, 1.0, 1.0]],
    # The town's parkway (main_street): turf under its blades, darker than the yards' as the
    # blades' roots are (AGENTS.md rule 2), and the edger's soil seam along the concrete.
    # (0.62, 0.66, 0.5) read tan between the blades (v199, Gemini 3/10): the blades' own green.
    # (0.4, 0.6, 0.26) still read pale lime in the sun beside the darker blades (v201, Gemini).
    "turf": ["leafy_grass", 1.0, [0.28, 0.43, 0.18]],
    "soil": ["brown_mud", 0.8, [0.75, 0.7, 0.65]],
}
# Each island's hamlet: its stretch on the default ride, the walls and roof its cottages take,
# and how many to try for.
HAMLETS = {
    "Greenwood": ("plaster", "slate", 7),
    "Vael": ("stone", "slate", 5),
    "The Moor": ("stone", "slate", 5),
    "Frostholm": ("stone", "slate", 6),
}
HAMLET_REACH = (30.0, 140.0)  # m from the road to the hamlet's middle
HAMLET_SPREAD = 55.0  # m: the houses within this of the middle
HOUSE_ROAD = 9.0  # m: no wall nearer the road
TOWER_REACH = (40.0, 320.0)


def quad_uv(part, corners, uvs, outward):
    """A flat quad with its own UVs (m), turned to face `outward`."""
    a, b, c = corners[:3]
    n = _cross(_sub(b, a), _sub(c, a))
    if _dot(n, outward) < 0:
        corners, uvs = corners[::-1], uvs[::-1]
        n = (-n[0], -n[1], -n[2])
    length = math.sqrt(_dot(n, n)) or 1.0
    n = (n[0] / length, n[1] / length, n[2] / length)
    ids = [part.vertex(p, n, uv) for p, uv in zip(corners, uvs, strict=True)]
    if len(ids) == 4:
        part.quad(*ids)
    else:
        part.triangle(*ids)


def cottage(rng, walls, roof, w, d, h, barn=False):
    """A cottage (cm, its middle at the ground, the ridge along X): a stone plinth sunk into the
    slope, walls, gables, a pitched roof with eaves, a chimney, a door, windows with shutters.
    The barn: plank walls, a wide door, no chimney or windows."""
    mesh = gltf_writer.Mesh()
    base = 40.0
    mesh.box("stone", (0, 0, (base - 160) / 2), (w + 12, d + 12, base + 160))
    mesh.box(walls, (0, 0, base + (h - base) / 2), (w, d, h - base))
    pitch = math.radians(rng.uniform(36, 44) if not barn else rng.uniform(26, 32))
    rise = d / 2 * math.tan(pitch)
    wall = mesh.part(walls)
    for sx in (-1, 1):
        x = sx * w / 2
        quad_uv(
            wall,
            [(x, -d / 2, h), (x, d / 2, h), (x, 0, h + rise)],
            [(-d / 200, -h / 100), (d / 200, -h / 100), (0, -(h + rise) / 100)],
            (sx, 0, 0),
        )
    # The roof: each slope a slab 14 cm thick, out past the walls by its eaves.
    over, eave_x = 45.0, w / 2 + 35.0
    top = mesh.part(roof)
    under = mesh.part("boards")
    slope = math.hypot(d / 2 + over, (d / 2 + over) * math.tan(pitch))
    for sy in (-1, 1):
        ridge_z = h + rise + 14
        eave_y, eave_z = sy * (d / 2 + over), h + rise - (d / 2 + over) * math.tan(pitch) + 14
        corners = [
            (-eave_x, 0, ridge_z),
            (eave_x, 0, ridge_z),
            (eave_x, eave_y, eave_z),
            (-eave_x, eave_y, eave_z),
        ]
        uvs = [
            (-eave_x / 100, 0),
            (eave_x / 100, 0),
            (eave_x / 100, slope / 100),
            (-eave_x / 100, slope / 100),
        ]
        up = (0, sy * math.sin(pitch), math.cos(pitch))
        quad_uv(top, corners, uvs, up)
        low = [(x, y, z - 14) for x, y, z in corners]
        quad_uv(under, low, uvs, (0, -up[1], -up[2]))
        # The slab's edges: the eave's fascia and the verges at the gable ends.
        quad_uv(
            under,
            [corners[2], corners[3], low[3], low[2]],
            [(eave_x / 100, 0), (-eave_x / 100, 0), (-eave_x / 100, 0.14), (eave_x / 100, 0.14)],
            (0, sy, 0),
        )
        for sx, (i, j) in ((-1, (0, 3)), (1, (1, 2))):
            quad_uv(
                under,
                [corners[i], corners[j], low[j], low[i]],
                [(0, 0), (slope / 100, 0), (slope / 100, 0.14), (0, 0.14)],
                (sx, 0, 0),
            )
    if not barn:
        cx = rng.choice((-1, 1)) * (w / 2 - 60)
        mesh.box("stone", (cx, rng.uniform(-0.2, 0.2) * d, h + rise / 2 + 60), (70, 55, rise + 120))
    # The door on the front (-Y) face and the windows either side, shuttered.
    door_w = 260 if barn else 100
    door_x = 0.0 if barn else rng.uniform(-0.15, 0.15) * w
    door_h = 300 if barn else 205
    mesh.box("boards", (door_x, -d / 2 - 4, base + door_h / 2), (door_w, 10, door_h))
    if barn:
        return mesh
    for side in (-1, 1):
        y = side * (d / 2 + 3)
        spots = [
            x
            for x in np.linspace(-w / 2 + 110, w / 2 - 110, 3)
            if abs(x - door_x) > 120 or side > 0
        ]
        for x in spots:
            mesh.box("glass", (x, y, base + 150), (80, 8, 105))
            mesh.box("boards", (x, y + side * 1, base + 150 + 60), (100, 10, 12))  # the lintel
            for sx in (-1, 1):
                mesh.box("boards", (x + sx * 62, y + side * 2, base + 150), (40, 6, 108))
    return mesh


def ruin_tower(rng):
    """A round tower fallen in: a ring of stone 0.9 m thick, 13 m tall on its best side and down
    to a stump on the other, its top ragged, a doorway and two window slits."""
    mesh = gltf_writer.Mesh()
    part = mesh.part("stone")
    sides, r_out, r_in = 20, 340.0, 250.0
    fall = rng.uniform(0, 2 * math.pi)
    tops = []
    for i in range(sides):
        a = 2 * math.pi * (i + 0.5) / sides
        lean = 0.5 + 0.5 * math.cos(a - fall)  # 1 on the standing side, 0 on the fallen
        tops.append(250 + 1050 * lean**1.3 + rng.uniform(-90, 60))
    gaps = {0: (0, 230), sides // 3: (520, 680), 2 * sides // 3: (780, 900)}
    for i in range(sides):
        a0, a1 = 2 * math.pi * i / sides, 2 * math.pi * (i + 1) / sides
        top = tops[i]
        spans = [(-150.0, top)]
        if i in gaps and gaps[i][1] < top - 60:
            lo, hi = gaps[i]
            spans = [(-150.0, lo), (hi, top)] if lo > 0 else [(hi, top)]
        for z0, z1 in spans:
            o0 = (r_out * math.cos(a0), r_out * math.sin(a0))
            o1 = (r_out * math.cos(a1), r_out * math.sin(a1))
            i0 = (r_in * math.cos(a0), r_in * math.sin(a0))
            i1 = (r_in * math.cos(a1), r_in * math.sin(a1))
            u0, u1 = r_out * a0 / 100, r_out * a1 / 100
            mid = (math.cos((a0 + a1) / 2), math.sin((a0 + a1) / 2), 0)
            quad_uv(
                part,
                [(*o0, z0), (*o1, z0), (*o1, z1), (*o0, z1)],
                [(u0, -z0 / 100), (u1, -z0 / 100), (u1, -z1 / 100), (u0, -z1 / 100)],
                mid,
            )
            quad_uv(
                part,
                [(*i0, z0), (*i1, z0), (*i1, z1), (*i0, z1)],
                [(u0, -z0 / 100), (u1, -z0 / 100), (u1, -z1 / 100), (u0, -z1 / 100)],
                (-mid[0], -mid[1], 0),
            )
            for z, up in ((z1, 1), (z0, -1)):
                quad_uv(
                    part,
                    [(*o0, z), (*o1, z), (*i1, z), (*i0, z)],
                    [(u0, 0), (u1, 0), (u1, 0.9), (u0, 0.9)],
                    (0, 0, up),
                )
        # A doorway's or slit's jambs: the neighbours' faces across the opening.
        if len(spans) > 1 or spans[0][0] > -150:
            lo, hi = (spans[0][1], spans[1][0]) if len(spans) > 1 else (-150.0, spans[0][0])
            for a, sgn in ((a0, -1), (a1, 1)):
                o = (r_out * math.cos(a), r_out * math.sin(a))
                n = (r_in * math.cos(a), r_in * math.sin(a))
                facing = (sgn * math.sin(a), -sgn * math.cos(a), 0)
                quad_uv(
                    part,
                    [(*o, lo), (*n, lo), (*n, hi), (*o, hi)],
                    [(0, -lo / 100), (0.9, -lo / 100), (0.9, -hi / 100), (0, -hi / 100)],
                    facing,
                )
        # The ragged steps between neighbours' tops: close each side of the segment.
        for a, j in ((a0, i - 1), (a1, i + 1)):
            other = tops[j % sides]
            if other < top:
                o = (r_out * math.cos(a), r_out * math.sin(a))
                n = (r_in * math.cos(a), r_in * math.sin(a))
                side = (-math.sin(a), math.cos(a), 0) if j > i else (math.sin(a), -math.cos(a), 0)
                quad_uv(
                    part,
                    [(*o, other), (*n, other), (*n, top), (*o, top)],
                    [(0, -other / 100), (0.9, -other / 100), (0.9, -top / 100), (0, -top / 100)],
                    side,
                )
    return mesh, fall


def _stretch_range(name, road):
    """[(first, last) index into road.line] of each run of the default ride's `name` stretch,
    the line being about a metre a point."""
    with open(f"{SRC}/info.json") as f:
        runs = json.load(f)["ride"]["stretches"]
    seg = np.r_[0, np.cumsum(np.linalg.norm(np.diff(road.line[:, :2], axis=0), axis=1))]
    out, at = [], 0.0
    for stretch, metres in runs:
        if stretch == name:
            out.append((int(np.searchsorted(seg, at)), int(np.searchsorted(seg, at + metres))))
        at += metres
    return out


def _house_fits(g, road, taken, x, y, yaw, w, d, houses):
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    corners = [
        (x + dx * c - dy * s, y + dx * s + dy * c)
        for dx in (-w / 2 - 0.5, w / 2 + 0.5)
        for dy in (-d / 2 - 0.5, d / 2 + 0.5)
    ]
    zs = [g.z(cx, cy) for cx, cy in corners]
    if max(zs) - min(zs) > 1.2 or min(zs) < 2.5:
        return None
    if min(float(road.dist(cx, cy)) for cx, cy in corners) < HOUSE_ROAD:
        return None
    reach = math.hypot(w, d) / 2
    if any(math.hypot(x - tx, y - ty) < tr + reach + 1 for tx, ty, tr in taken):
        return None
    if any(math.hypot(x - hx, y - hy) < hr + reach + 3.5 for hx, hy, hr in houses):
        return None
    return min(zs), reach


def _hamlet_at(g, road, taken, rng, cx, cy, yaw0, want):
    """Cottages round (cx, cy): turned to the road, or end on to it now and then."""
    houses, placed = [], []
    for _ in range(140):
        if len(placed) >= want + 1:
            break
        barn = len(placed) == want
        w = rng.uniform(11, 14) if barn else rng.uniform(7.5, 10.5)
        d = rng.uniform(7, 8.5) if barn else rng.uniform(5.2, 6.4)
        r = HAMLET_SPREAD * math.sqrt(rng.uniform(0.02, 1))
        a = rng.uniform(0, 2 * math.pi)
        x, y = cx + r * math.cos(a), cy + r * math.sin(a)
        yaw = yaw0 + (90 if rng.random() < 0.3 else 0) + (180 if rng.random() < 0.5 else 0)
        yaw += rng.normal(0, 5)
        fit = _house_fits(g, road, taken, x, y, yaw, w, d, houses)
        if fit is None:
            continue
        z, reach = fit
        houses.append((x, y, reach))
        placed.append((x, y, z, yaw, w, d, barn))
    return placed


def hamlets(out, g, bio, road, rng, taken):
    """A hamlet on each island off the harbour: the open, level spot off its road that fits the
    most cottages, a barn among them. Frostholm uses the bespoke Blender Alpine Chalet kit.
    Each house gets a gravel/stone yard pad and terrain-following driveway to the main road."""
    out.group("Hamlets", cull=0)
    out.group("HamletDriveways", cull=48000, shadows=False)
    out.gltf("gravel_drive_seg", _gravel_drive_seg_mesh())
    out.gltf("yard_pad", _yard_pad_mesh())
    chalets = [
        name
        for name in ("alpine_chalet_a", "alpine_chalet_b", "alpine_chalet_c")
        if _copy_kit_dir(out, "alpine_chalet_kit", name)
    ]
    road_xy = road.line[::4, :2]
    drive_segs, yard_pads = 0, 0
    kinds = {}
    for island, (walls, roof, want) in HAMLETS.items():
        best, best_score = [], -1.0
        for first, last in _stretch_range(island, road):
            if last - first < 3000:
                continue
            for _ in range(160):
                k = int(rng.integers(first + 1000, last - 1000))
                px, py = road.line[k, :2]
                tx, ty = (
                    road.line[min(k + 3, len(road.line) - 1), :2] - road.line[max(k - 3, 0), :2]
                )
                yaw0 = math.degrees(math.atan2(ty, tx))
                off = rng.uniform(*HAMLET_REACH) * rng.choice((-1, 1))
                nx, ny = -ty / (math.hypot(tx, ty) or 1), tx / (math.hypot(tx, ty) or 1)
                cx, cy = px + nx * off, py + ny * off
                max_sl = 0.28 if island == "Frostholm" else 0.12
                if island == "Frostholm" and (
                    bio.share("snow", cx, cy) < 0.96 or bio.share("snow", px, py) < 0.90
                ):
                    continue
                if g.at(g.slope, cx, cy) > max_sl or g.z(cx, cy) < 3 or g.at(g.inland, cx, cy) < 50:
                    continue
                placed = _hamlet_at(g, road, taken, rng, cx, cy, yaw0, want)
                # The most houses, and of those the nearest the road, to be seen from it.
                score = len(placed) - abs(off) / 200
                if score > best_score:
                    best, best_score = placed, score
        if len(best) < 3:
            print(f"hamlet {island}: no room", flush=True)
            continue
        for idx_h, (x, y, z, yaw, w, d, barn) in enumerate(best):
            if island == "Frostholm" and chalets:
                ch_key = chalets[idx_h % len(chalets)]
                out.add("Hamlets", ch_key, x, y, z - 0.05, yaw, mark=(220, 240, 255))
            else:
                walls_here = "siding" if barn else walls
                key = (walls_here, roof, round(w), round(d), barn)
                if key not in kinds:
                    name = f"house_{len(kinds)}"
                    h = rng.uniform(380, 440) if barn else rng.uniform(300, 340)
                    out.gltf(name, cottage(rng, walls_here, roof, w * 100, d * 100, h, barn))
                    kinds[key] = name
                out.add("Hamlets", kinds[key], x, y, z - 0.05, yaw, mark=(250, 140, 40))
            taken.append((x, y, math.hypot(w, d) / 2))
            # Its ground cleared of trees (climb_world.trees skips stems in out.clear), the
            # ones between the houses kept, as a hamlet in a wood keeps its garden trees.
            out.clear.append([round(x, 1), round(y, 1), round(math.hypot(w, d) / 2 + 4, 1)])
            # Lived-in yard dressing around cottages: garden bench, firewood log, yard stones.
            if not barn:
                rad = math.radians(yaw)
                fx, fy = math.cos(rad), math.sin(rad)
                rx, ry = -fy, fx
                bx, by = x + fx * (w * 0.5 + 2.2), y + fy * (w * 0.5 + 2.2)
                if float(road.dist(bx, by)) > 5.0:
                    bench = ms("urban", "park_bench_wood")
                    out.meshes.setdefault("hamlet_bench", bench)
                    out.add(
                        "Hamlets", "hamlet_bench", bx, by, float(g.z(bx, by)) - 0.02, yaw + 90.0
                    )
                lx, ly = x + rx * (d * 0.5 + 1.4), y + ry * (d * 0.5 + 1.4)
                if float(road.dist(lx, ly)) > 5.0:
                    log_m = ms("forest", "fallen_log")
                    out.meshes.setdefault("hamlet_log", log_m)
                    out.add("Hamlets", "hamlet_log", lx, ly, float(g.z(lx, ly)) - 0.05, yaw, 0.28)
                # Gravel entry & parking pad + terrain-following driveway to the main road
                # (skip driveways whose straight path would clip through a neighboring house)
                j_rd = int(np.argmin(np.hypot(road_xy[:, 0] - x, road_xy[:, 1] - y)))
                rx_rd, ry_rd = float(road_xy[j_rd, 0]), float(road_xy[j_rd, 1])
                ddx, ddy = rx_rd - x, ry_rd - y
                dist_rd = math.hypot(ddx, ddy)
                other_houses = [
                    (ox, oy, math.hypot(ow, od) * 0.5 + 2.4)
                    for j_o, (ox, oy, _, _, ow, od, _) in enumerate(best)
                    if j_o != idx_h
                ]
                if 7.5 < dist_rd < 120.0:
                    ux_d, uy_d = ddx / dist_rd, ddy / dist_rd
                    dyaw = math.degrees(math.atan2(uy_d, ux_d))
                    blocked = any(
                        math.hypot((x + ux_d * tc) - ox, (y + uy_d * tc) - oy) < r_o
                        for tc in np.arange(max(w, d) * 0.5 + 2.0, dist_rd - 2.0, 3.0)
                        for ox, oy, r_o in other_houses
                    )
                    # Entry parking pad right beside the house facing the driveway
                    px_p = x + ux_d * (max(w, d) * 0.5 + 2.4)
                    py_p = y + uy_d * (max(w, d) * 0.5 + 2.4)
                    pz_p = float(g.z(px_p, py_p))
                    if not blocked and pz_p > 1.5 and float(road.dist(px_p, py_p)) > 3.2:
                        out.add("HamletDriveways", "yard_pad", px_p, py_p, pz_p, dyaw)
                        yard_pads += 1
                    # Sweep terrain-pitched driveway slabs every 3.4 m from yard pad to road edge
                    t_start = max(w, d) * 0.5 + 3.0
                    t_end = dist_rd - 2.0
                    t_cur = t_start
                    while not blocked and t_cur < t_end:
                        sx0 = x + ux_d * t_cur
                        sy0 = y + uy_d * t_cur
                        sx1 = x + ux_d * min(t_cur + 3.4, t_end)
                        sy1 = y + uy_d * min(t_cur + 3.4, t_end)
                        sz0, sz1 = float(g.z(sx0, sy0)), float(g.z(sx1, sy1))
                        mx, my, mz = (sx0 + sx1) * 0.5, (sy0 + sy1) * 0.5, (sz0 + sz1) * 0.5
                        seg_d = math.hypot(sx1 - sx0, sy1 - sy0)
                        if mz > 1.2 and seg_d > 0.5 and float(road.dist(mx, my)) > 2.0:
                            dpitch = math.degrees(math.atan2(sz1 - sz0, seg_d))
                            out.add(
                                "HamletDriveways",
                                "gravel_drive_seg",
                                mx,
                                my,
                                mz,
                                dyaw,
                                1.0,
                                dpitch,
                                0.0,
                            )
                            drive_segs += 1
                        t_cur += 3.4
                    # Low yard boundary: plowed snowbank on Frostholm, dry-stone wall elsewhere
                    if island == "Frostholm":
                        sp_m = ms("mountain", "snow_embankment")
                        out.meshes.setdefault("hamlet_snowpile", sp_m)
                        sx_s = px_p - uy_d * 3.4
                        sy_s = py_p + ux_d * 3.4
                        if float(road.dist(sx_s, sy_s)) > 4.0:
                            out.add(
                                "Hamlets",
                                "hamlet_snowpile",
                                sx_s,
                                sy_s,
                                float(g.z(sx_s, sy_s)) - 0.12,
                                dyaw,
                                0.9,
                            )
                    else:
                        sw_m = ms("coast", "mossy_stone_wall")
                        out.meshes.setdefault("hamlet_wall", sw_m)
                        wx_s = px_p - uy_d * 3.6
                        wy_s = py_p + ux_d * 3.6
                        if float(road.dist(wx_s, wy_s)) > 4.5:
                            out.add(
                                "Hamlets",
                                "hamlet_wall",
                                wx_s,
                                wy_s,
                                float(g.z(wx_s, wy_s)) - 0.15,
                                dyaw,
                                0.85,
                            )
                stone_m = ms("mountain", "limestone_rocks")
                out.meshes.setdefault("hamlet_stone", stone_m)
                for si in range(3):
                    ang = rad + (si - 1) * 0.65 + rng.uniform(-0.15, 0.15)
                    sr = math.hypot(w, d) * 0.5 + rng.uniform(2.0, 4.5)
                    sx, sy = x + math.cos(ang) * sr, y + math.sin(ang) * sr
                    if float(road.dist(sx, sy)) > 5.0:
                        out.add(
                            "Hamlets",
                            "hamlet_stone",
                            sx,
                            sy,
                            float(g.z(sx, sy)) - 0.08,
                            rng.uniform(0, 360),
                            rng.uniform(0.22, 0.42),
                        )
                # Wave 5: European_Col rural village lantern near hamlet cottage entrances.
                if rng.random() < 0.5:
                    lx = x + math.cos(rad) * (math.hypot(w, d) * 0.5 + 3.2)
                    ly = y + math.sin(rad) * (math.hypot(w, d) * 0.5 + 3.2)
                    if float(road.dist(lx, ly)) > 4.2:
                        out.add(
                            "Hamlets",
                            f"{EURO_PROPS}/SM_TP2_Lantern_1",
                            lx,
                            ly,
                            float(g.z(lx, ly)) - 0.02,
                            math.degrees(rad) + 180.0,
                            0.55,
                        )
        mx = float(np.mean([p[0] for p in best]))
        my = float(np.mean([p[1] for p in best]))
        view = road_view(out, g, road, (mx, my, g.z(mx, my) + 3), (30.0, 300.0), 90.0)
        if view:
            out.views.append([f"feat_hamlet_{island.split()[-1].lower()}", *view])
        print(f"hamlet {island}: {len(best)} houses round ({mx:.0f}, {my:.0f})", flush=True)
    print(f"hamlet driveways: {yard_pads} yard pads, {drive_segs} driveway segments", flush=True)


def tower(out, g, bio, road, rng, taken):
    """The ruined tower: on the knoll off Vael's road that stands highest over its surroundings,
    with some of its fallen stone round its foot."""
    out.group("Tower", cull=0)
    best = None
    for first, last in _stretch_range("Vael", road):
        for _ in range(900):
            k = int(rng.integers(first, last))
            px, py = road.line[k, :2]
            d, a = rng.uniform(55.0, 260.0), rng.uniform(0, 2 * math.pi)
            x, y = px + d * math.cos(a), py + d * math.sin(a)
            gz = float(g.z(x, y))
            rz = float(road.line[k, 2])
            if (
                road.dist(x, y) < 45.0
                or g.at(g.slope, x, y) > 0.32
                or gz < 10
                or abs(gz - rz) > 75.0
            ):
                continue
            if any(math.hypot(x - tx, y - ty) < tr + 6 for tx, ty, tr in taken):
                continue
            rise = g.at(g.prominence, x, y)
            if best is None or rise > best[0]:
                best = (rise, x, y)
    if best is None:
        print("tower: no knoll", flush=True)
        return
    _, x, y = best
    z = min(g.z(x + dx, y + dy) for dx in (-3.4, 3.4) for dy in (-3.4, 3.4))
    mesh, fall = ruin_tower(rng)
    out.gltf("ruin_tower", mesh)
    out.add("Tower", "ruin_tower", x, y, z, 0, mark=(200, 60, 200))
    taken.append((x, y, 4.0))
    out.clear.append([round(x, 1), round(y, 1), 7.0])
    # The fallen stone, thrown out on the side it fell to.
    stone = ms("mountain", "limestone_rocks")
    for _ in range(26):
        a = fall + rng.normal(0, 0.6)
        r = rng.uniform(3.8, 11.0)
        sx, sy = x + r * math.cos(a), y + r * math.sin(a)
        size = rng.uniform(0.18, 0.45)
        out.add(
            "Tower",
            stone,
            sx,
            sy,
            g.z(sx, sy) - 0.1 * size,
            rng.uniform(0, 360),
            (size, size * rng.uniform(0.8, 1.2), size * rng.uniform(0.5, 0.8)),
        )
    view = road_view(
        out,
        g,
        road,
        (x, y, z + 8),
        (40.0, 1500.0),
        400.0,
        lifts=(1.7, 6.0, 15.0, 40.0, 80.0, 150.0),
    )
    if view:
        out.views.append(["feat_tower", *view])
    print(
        f"tower: on a {best[0]:.0f} m knoll at ({x:.0f}, {y:.0f}),"
        f" {float(road.dist(x, y)):.0f} m off the road",
        flush=True,
    )


def _barrier_xy(item):
    """The point (m) of a barrier item that roadside walls keep away from: its origin, or for a
    coast guardrail panel the far end of its beam, where the origin sat before the panels turned
    round to take a positive scale."""
    group, mesh, x, y, _z, yaw, scale, pitch = item[:8]
    x, y = x / 100.0, y / 100.0
    if group == "PCHCoast" and "guardrail" in mesh:
        reach = (rail_plan.RAIL_BEAM_START_X + rail_plan.RAIL_BEAM_END_X) * scale[0]
        reach *= math.cos(math.radians(pitch))
        x += reach * math.cos(math.radians(yaw))
        y += reach * math.sin(math.radians(yaw))
    return x, y


def roadside_dressing(out, g, bio, road, rng, taken):
    """Close-range biome roadside details (4-20 m from tarmac): mossy dry-stone walls on The Moor
    & Harbour coast, mossy logs/stumps/boulders in Greenwood, alpine boulders/scree on Vael, and
    layered sandstone outcrops along Red Sands."""
    out.group("Roadside", cull=38000)
    line = road.line
    n = len(line)
    # 1. Scenic mossy/dry stone walls running parallel to the road on Moor, Coast & Vael.
    # Never double up next to an existing guardrail or fence (user QA: one or the other).
    barriers = np.array(
        [
            _barrier_xy(it)
            for it in out.items
            if "guardrail" in it[1].lower() or "fence" in it[1].lower()
        ],
        dtype=float,
    ).reshape(-1, 2)
    barrier_tree = cKDTree(barriers) if len(barriers) else None
    wall_moss = ms("coast", "mossy_stone_wall")
    wall_dry = ms("coast", "mossy_stone_wall")
    walls = 0
    k = 450
    while k < n - 120:
        b = str(bio.best(float(line[k, 0]), float(line[k, 1])))
        wall_chance = {"heath": 0.48, "meadow": 0.34, "mountain": 0.36}.get(b, 0.0)
        if wall_chance > 0.0 and rng.random() < wall_chance:
            side = rng.choice((-1.0, 1.0))
            run_len = int(rng.integers(32, 80))
            wall_mesh = wall_moss if b == "meadow" else wall_dry
            step_m = 4.2
            s_idx = k
            while s_idx < min(k + run_len, n - 10):
                px, py = float(line[s_idx, 0]), float(line[s_idx, 1])
                tx = float(line[min(s_idx + 3, n - 1), 0] - line[max(s_idx - 3, 0), 0])
                ty = float(line[min(s_idx + 3, n - 1), 1] - line[max(s_idx - 3, 0), 1])
                norm_t = math.hypot(tx, ty) or 1.0
                nx, ny = -ty / norm_t, tx / norm_t
                wx, wy = px + nx * side * 5.2, py + ny * side * 5.2
                wz = float(g.z(wx, wy))
                if (
                    wz > 2.0
                    and float(g.at(g.slope, wx, wy)) < 0.38
                    and road.dist(wx, wy) > 5.2
                    and not road.in_roundabout(wx, wy, 18.0)
                    and (barrier_tree is None or float(barrier_tree.query([wx, wy])[0]) > 8.5)
                    and not any(math.hypot(wx - tx2, wy - ty2) < tr + 2.5 for tx2, ty2, tr in taken)
                ):
                    wyaw = math.degrees(math.atan2(ty, tx))
                    out.add("Roadside", wall_mesh, wx, wy, wz - 0.18, wyaw, rng.uniform(0.95, 1.15))
                    walls += 1
                s_idx += round(step_m)
            k += run_len + int(rng.integers(85, 210))
        else:
            k += 55

    # 2. Close-range biome boulders, mossy fallen logs & stumps right along road banks (5-26 m)
    props_by_biome = {
        "forest": [
            (ms("forest", "mossy_rocks"), (0.7, 1.6), 0.12),
            (ms("forest", "fallen_log"), (0.7, 1.3), 0.10),
            (ms("forest", "mossy_wood_stump"), (0.8, 1.4), 0.12),
            (ms("forest", "nordic_forest_cluster_rock_medium"), (0.7, 1.4), 0.12),
        ],
        "mountain": [
            (ms("mountain", "tundra_boulder"), (0.7, 1.8), 0.18),
            (ms("mountain", "limestone_rocks"), (0.9, 2.1), 0.18),
            (ms("mountain", "volcanic_scree"), (1.2, 2.6), 0.14),
            (ms("forest", "fallen_log"), (0.7, 1.2), 0.10),
        ],
        "heath": [
            (ms("mountain", "tundra_boulder"), (0.6, 1.6), 0.16),
            (ms("mountain", "icelandic_rock_plates"), (0.6, 1.3), 0.16),
            (ms("forest", "mossy_rocks"), (0.6, 1.4), 0.14),
        ],
        "snow": [
            # Plowed snowbanks, ANGRY_MESH snow boulders & winter logs (no mossy rocks!)
            (ms("mountain", "snow_embankment"), (0.7, 1.35), 0.42),
            (ms("mountain", "rocky_snow_pile"), (0.8, 1.5), 0.32),
            (f"{WINTER_ROCKS}/SM_Rock_11", (0.5, 1.0), 0.25),
            (f"{WINTER_ROCKS}/SM_Rock_12", (0.5, 1.0), 0.25),
            (f"{WINTER_ROCKS}/SM_Rock_18", (0.9, 1.8), 0.12),
            (f"{WINTER_PROPS}/SM_Log_01", (0.7, 1.2), 0.10),
        ],
        "meadow": [
            (ms("forest", "mossy_rocks"), (0.6, 1.3), 0.15),
        ],
    }
    placed = 0
    for k in range(30, n - 30, 9):
        px, py = float(line[k, 0]), float(line[k, 1])
        b = str(bio.best(px, py))
        specs = props_by_biome.get(b)
        prob = {
            "mountain": 0.72,
            "heath": 0.68,
            "snow": 0.85,
            "forest": 0.55,
            "meadow": 0.45,
        }.get(b, 0.5)
        if not specs or rng.random() > prob:
            continue
        tx = float(line[min(k + 3, n - 1), 0] - line[max(k - 3, 0), 0])
        ty = float(line[min(k + 3, n - 1), 1] - line[max(k - 3, 0), 1])
        norm_t = math.hypot(tx, ty) or 1.0
        nx, ny = -ty / norm_t, tx / norm_t
        side = rng.choice((-1.0, 1.0))
        off = rng.uniform(
            5.2 if b == "snow" else 5.8,
            14.5 if b == "snow" else (24.0 if b in ("mountain", "heath") else 18.0),
        )
        x, y = px + nx * side * off, py + ny * side * off
        z = float(g.z(x, y))
        mesh, (s0, s1), sink = specs[int(rng.integers(len(specs)))]
        sc = rng.uniform(s0, s1)
        # Keep rock footprints completely clear of every road edge (including switchbacks & new
        # branches) and roundabouts.
        rock_r = (
            2.6
            if (
                "SM_Rock_11" in mesh
                or "SM_Rock_12" in mesh
                or "SM_Rock_18" in mesh
                or "limestone" in mesh
            )
            else 1.8
        )
        min_clear = max(4.8, 2.8 + rock_r * sc)
        if (
            z < 1.5
            or road.dist(x, y) < min_clear
            or road.in_roundabout(x, y, 18.0)
            or float(road.rail_dist(x, y)) < rock_r * sc + RAIL_CLEAR_PAD
        ):
            continue
        if b == "snow" and "snow" in mesh:
            # Align plowed snowbanks along the road tangent and pitch/roll to the local terrain
            # slope so they hug Frostholm's hillsides instead of sticking out at random angles.
            road_yaw = math.degrees(math.atan2(ty, tx))
            yaw = road_yaw + (180.0 if rng.random() < 0.5 else 0.0) + rng.uniform(-12.0, 12.0)
            rad = math.radians(yaw)
            fx, fy = math.cos(rad), math.sin(rad)
            rx, ry = -fy, fx
            dz_f = float(g.z(x + fx * 1.5, y + fy * 1.5) - g.z(x - fx * 1.5, y - fy * 1.5)) / 3.0
            dz_r = float(g.z(x + rx * 1.5, y + ry * 1.5) - g.z(x - rx * 1.5, y - ry * 1.5)) / 3.0
            pitch = max(-24.0, min(24.0, math.degrees(math.atan(dz_f))))
            roll = max(-24.0, min(24.0, -math.degrees(math.atan(dz_r))))
        else:
            yaw = rng.uniform(0, 360)
            pitch = rng.uniform(-6, 6)
            roll = rng.uniform(-6, 6)
        base = z - sink * sc
        if b == "snow" and mesh in WINTER_BOULDER_RADIUS:
            radius = WINTER_BOULDER_RADIUS[mesh] * sc
            base = seated_boulder_z(g, x, y, base, radius, yaw, pitch, roll)
            if base is None:
                continue
        out.add("Roadside", mesh, x, y, base, yaw, sc, pitch, roll)
        placed += 1
    print(f"roadside: {walls} wall pieces, {placed} verge boulders/logs", flush=True)


def shore_distance(g):
    """Writes SRC/shore_dist.png (4096x4096 RGB) aligned identically to road_dist.png:
    R = distance offshore from nearest land (0..45 m -> 0..255),
    G = shallow water depth below sea level (0..6 m -> 0..255),
    B = water mask (255 in sea / shoreline band, 0 deep inland)."""
    size = 4096
    out = np.zeros((size, size, 3), np.uint8)
    out[..., 0] = 255
    out[..., 1] = 255
    n = g.n
    h = g.h + g.lift  # the water's edge as built, beaches and all
    sea = ndimage.distance_transform_edt(h <= 0.3) * g.spacing
    r_ch = np.clip(np.round(sea / 45.0 * 255.0), 0, 255).astype(np.uint8)
    g_ch = np.clip(np.round(np.maximum(0.0, -h) / 6.0 * 255.0), 0, 255).astype(np.uint8)
    b_ch = np.where(h < 1.5, 255, 0).astype(np.uint8)
    out[:n, :n, 0] = r_ch
    out[:n, :n, 1] = g_ch
    out[:n, :n, 2] = b_ch
    Image.fromarray(out).save(f"{SRC}/shore_dist.png")
    print(f"{SRC}/shore_dist.png written ({n}x{n} padded to {size})", flush=True)


def seat_beach(items, g):
    """`items` ([group, mesh, x, y, z, ...], cm) with those that stood within 2 m of the stepped
    ground raised with the beach under them. Quay footings and the like, further off, stay."""
    if not items:
        return items
    x = np.array([r[2] for r in items]) / 100.0
    y = np.array([r[3] for r in items]) / 100.0
    z = np.array([r[4] for r in items]) / 100.0
    up = g.at(g.lift, x, y)
    move = (up > 0.05) & (np.abs(z - g.z(x, y)) <= 2.0)
    return [
        [*r[:4], round(r[4] + float(u) * 100, 1), *r[5:]] if m else r
        for r, u, m in zip(items, up, move, strict=True)
    ]


def _copy_world_prop(out, name):
    """Copies a handcrafted Blender world prop from SRC/world_props if present."""
    prop_file = f"{SRC}/world_props/feat_{name}.gltf"
    if os.path.isfile(prop_file):
        shutil.copyfile(prop_file, f"{SRC}/feat_{name}.gltf")
        out.meshes[name] = f"gltf:{name}"
        return True
    return False


def world_landmarks(out, g, bio, road, rng, taken):
    """Places handcrafted Blender open-world landmarks & roadside props across all 5 islands:
    monumental bridgehead pylons with heraldic banners, scenic alpine wayside pavilions,
    timber junction signposts, carved stone km milestones, highland standing-stone cairns,
    and Red Sands sandstone ruin arches."""
    out.group("WorldLandmarks", cull=0)
    out.group("Waymarkers", cull=65000)
    has = {
        name: _copy_world_prop(out, name)
        for name in (
            "bridge_pylon",
            "alpine_pavilion",
            "wood_signpost",
            "stone_milestone",
            "desert_arch",
            "moor_cairn",
            "moor_standing_stones",
            "vael_shrine",
        )
    }
    line = road.line
    n = len(line)
    counts = dict.fromkeys(has, 0)

    def tangent(idx):
        p0 = line[max(idx - 4, 0), :2]
        p1 = line[min(idx + 4, n - 1), :2]
        dx, dy = float(p1[0] - p0[0]), float(p1[1] - p0[1])
        ln = math.hypot(dx, dy) or 1.0
        return dx / ln, dy / ln

    # 1. Twin bridgehead pylons flanking both ends of every inter-island bridge + signposts
    pylon_view_added = False
    for a, b in road.spans:
        for end_idx, inward in ((max(a - 8, 4), -1.0), (min(b + 8, n - 5), 1.0)):
            px, py = float(line[end_idx, 0]), float(line[end_idx, 1])
            tx, ty = tangent(end_idx)
            nx, ny = -ty, tx
            yaw_face = math.degrees(math.atan2(inward * ty, inward * tx))
            if has["bridge_pylon"]:
                for side in (-1.0, 1.0):
                    qx, qy = px + nx * side * 5.8, py + ny * side * 5.8
                    qz = float(g.z(qx, qy))
                    if qz > 0.4 and road.dist(qx, qy) > 4.4:
                        out.add(
                            "WorldLandmarks",
                            "bridge_pylon",
                            qx,
                            qy,
                            qz - 0.10,
                            yaw_face,
                            mark=(255, 210, 70),
                        )
                        taken.append((qx, qy, 2.2))
                        out.clear.append([round(qx, 1), round(qy, 1), 4.5])
                        counts["bridge_pylon"] += 1
                if not pylon_view_added and float(g.z(px, py)) > 1.0:
                    eye_idx = max(end_idx - 28, 0) if inward < 0 else min(end_idx + 28, n - 1)
                    ex, ey, ez = line[eye_idx]
                    out.views.append(
                        [
                            "feat_bridge_pylon",
                            [float(ex), float(ey), float(ez) + 1.8],
                            [px, py, float(line[end_idx, 2]) + 3.2],
                        ]
                    )
                    pylon_view_added = True
            # Rustic timber signpost ~22 m ahead of each bridgehead
            if has["wood_signpost"]:
                s_idx = int(np.clip(end_idx + (22 if inward > 0 else -22), 10, n - 10))
                sx, sy = float(line[s_idx, 0]), float(line[s_idx, 1])
                stx, sty = tangent(s_idx)
                snx, sny = -sty, stx
                qx, qy = sx + snx * 5.2, sy + sny * 5.2
                qz = float(g.z(qx, qy))
                if qz > 1.2 and road.dist(qx, qy) > 4.4:
                    out.add(
                        "Waymarkers",
                        "wood_signpost",
                        qx,
                        qy,
                        qz - 0.08,
                        math.degrees(math.atan2(sty, stx)),
                        mark=(210, 155, 70),
                    )
                    taken.append((qx, qy, 1.8))
                    counts["wood_signpost"] += 1

    # 2. Carved stone km milestones every ~900 m along the tarmac verge
    if has["stone_milestone"]:
        for k in range(450, n - 200, 900):
            px, py = float(line[k, 0]), float(line[k, 1])
            tx, ty = tangent(k)
            nx, ny = -ty, tx
            side = -1.0 if (k // 900) % 2 == 0 else 1.0
            qx, qy = px + nx * side * 4.7, py + ny * side * 4.7
            qz = float(g.z(qx, qy))
            if (
                qz > 1.8
                and float(g.at(g.slope, qx, qy)) < 0.35
                and road.dist(qx, qy) > 4.1
                and not any(math.hypot(qx - x0, qy - y0) < r0 + 2.0 for x0, y0, r0 in taken)
            ):
                # Front plaque (+X) faces diagonally toward oncoming rider
                yaw = math.degrees(math.atan2(-ty - ny * side * 0.4, -tx - nx * side * 0.4))
                out.add("Waymarkers", "stone_milestone", qx, qy, qz - 0.06, yaw)
                taken.append((qx, qy, 1.2))
                counts["stone_milestone"] += 1

    # 3. Scenic Nordic-alpine timber rest pavilions along Vael, Greenwood, The Moor, and Coast
    if has["alpine_pavilion"]:
        pavilion_view_added = False
        pav_spots = []
        for k in range(800, n - 400, 340):
            if counts["alpine_pavilion"] >= 14:
                break
            if any(a - 45 <= k <= b + 45 for a, b in road.spans):
                continue
            px, py = float(line[k, 0]), float(line[k, 1])
            b = str(bio.best(px, py))
            if b not in ("forest", "mountain", "heath", "meadow"):
                continue
            if any(math.hypot(px - x0, py - y0) < 950 for x0, y0 in pav_spots):
                continue
            tx, ty = tangent(k)
            nx, ny = -ty, tx
            yaw0 = math.degrees(math.atan2(ty, tx))
            for side in (-1.0, 1.0):
                qx, qy = px + nx * side * 9.5, py + ny * side * 9.5
                # Pavilion front is -Y in Blender -> +Y in UE; rotate so front faces road
                yaw = yaw0 + (0.0 if side < 0 else 180.0)
                c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
                corners = [
                    (qx + dx * c - dy * s, qy + dx * s + dy * c)
                    for dx in (-2.3, 2.3)
                    for dy in (-1.6, 1.6)
                ]
                zs = [float(g.z(cx, cy)) for cx, cy in corners]
                if min(zs) < 2.2 or max(zs) - min(zs) > 1.4:
                    continue
                if min(float(road.dist(cx, cy)) for cx, cy in corners) < 5.5:
                    continue
                if any(math.hypot(qx - x0, qy - y0) < r0 + 4.5 for x0, y0, r0 in taken):
                    continue
                z_base = float(np.percentile(zs, 30))
                out.add(
                    "WorldLandmarks",
                    "alpine_pavilion",
                    qx,
                    qy,
                    z_base,
                    yaw,
                    mark=(235, 190, 90),
                )
                taken.append((qx, qy, 4.0))
                out.clear.append([round(qx, 1), round(qy, 1), 6.0])
                pav_spots.append((px, py))
                counts["alpine_pavilion"] += 1
                if not pavilion_view_added and b in ("forest", "mountain"):
                    eye_idx = max(k - 24, 0)
                    ex, ey, ez = line[eye_idx]
                    out.views.append(
                        [
                            "feat_pavilion",
                            [float(ex), float(ey), float(ez) + 1.8],
                            [qx, qy, z_base + 1.8],
                        ]
                    )
                    pavilion_view_added = True
                break

    # 4. Highland standing-stone cairns on The Moor & Vael + sandstone ruin arches on Red Sands
    if has["moor_cairn"]:
        for k in range(400, n - 400, 420):
            if counts["moor_cairn"] >= 16:
                break
            px, py = float(line[k, 0]), float(line[k, 1])
            b = str(bio.best(px, py))
            if b not in ("heath", "mountain") or rng.random() > 0.65:
                continue
            tx, ty = tangent(k)
            nx, ny = -ty, tx
            side = rng.choice((-1.0, 1.0))
            off = rng.uniform(10.0, 26.0)
            qx, qy = px + nx * side * off, py + ny * side * off
            qz = float(g.z(qx, qy))
            if (
                qz > 4.0
                and float(g.at(g.slope, qx, qy)) < 0.30
                and road.dist(qx, qy) > 7.5
                and not any(math.hypot(qx - x0, qy - y0) < r0 + 3.5 for x0, y0, r0 in taken)
            ):
                out.add(
                    "WorldLandmarks",
                    "moor_cairn",
                    qx,
                    qy,
                    qz - 0.15,
                    rng.uniform(0, 360),
                    rng.uniform(0.9, 1.25),
                )
                taken.append((qx, qy, 2.5))
                counts["moor_cairn"] += 1

    if has["desert_arch"]:
        arches_placed = []
        for k in range(300, n - 300, 320):
            if counts["desert_arch"] >= 7:
                break
            px, py = float(line[k, 0]), float(line[k, 1])
            if str(bio.best(px, py)) != "desert":
                continue
            if any(math.hypot(px - x0, py - y0) < 600 for x0, y0 in arches_placed):
                continue
            tx, ty = tangent(k)
            nx, ny = -ty, tx
            side = rng.choice((-1.0, 1.0))
            off = rng.uniform(16.0, 38.0)
            qx, qy = px + nx * side * off, py + ny * side * off
            qz = float(g.z(qx, qy))
            if (
                qz > 3.0
                and float(g.at(g.slope, qx, qy)) < 0.25
                and road.dist(qx, qy) > 12.0
                and not any(math.hypot(qx - x0, qy - y0) < r0 + 5.0 for x0, y0, r0 in taken)
            ):
                yaw = math.degrees(math.atan2(ty, tx)) + rng.uniform(-35, 35)
                out.add(
                    "WorldLandmarks",
                    "desert_arch",
                    qx,
                    qy,
                    qz - 0.25,
                    yaw,
                    rng.uniform(1.0, 1.35),
                    mark=(240, 130, 60),
                )
                taken.append((qx, qy, 4.5))
                arches_placed.append((px, py))
                counts["desert_arch"] += 1

    # 5. Ancient megalithic stone circles on The Moor's knolls
    if has["moor_standing_stones"]:
        circles = []
        for k in range(300, n - 300, 360):
            if counts["moor_standing_stones"] >= 6:
                break
            px, py = float(line[k, 0]), float(line[k, 1])
            if str(bio.best(px, py)) != "heath":
                continue
            if any(math.hypot(px - x0, py - y0) < 900 for x0, y0 in circles):
                continue
            tx, ty = tangent(k)
            nx, ny = -ty, tx
            side = rng.choice((-1.0, 1.0))
            off = rng.uniform(14.0, 32.0)
            qx, qy = px + nx * side * off, py + ny * side * off
            qz = float(g.z(qx, qy))
            if (
                qz > 4.0
                and float(g.at(g.slope, qx, qy)) < 0.24
                and road.dist(qx, qy) > 10.0
                and not any(math.hypot(qx - x0, qy - y0) < r0 + 5.5 for x0, y0, r0 in taken)
            ):
                out.add(
                    "WorldLandmarks",
                    "moor_standing_stones",
                    qx,
                    qy,
                    qz - 0.15,
                    rng.uniform(0, 360),
                    mark=(180, 180, 210),
                )
                taken.append((qx, qy, 5.0))
                out.clear.append([round(qx, 1), round(qy, 1), 6.0])
                circles.append((px, py))
                counts["moor_standing_stones"] += 1

    # 6. Weathered Nordic stone wayside shrines along Vael's mountain climb
    if has["vael_shrine"]:
        shrines = []
        for k in range(300, n - 300, 300):
            if counts["vael_shrine"] >= 10:
                break
            if any(a - 35 <= k <= b + 35 for a, b in road.spans):
                continue
            px, py = float(line[k, 0]), float(line[k, 1])
            if str(bio.best(px, py)) != "mountain":
                continue
            if any(math.hypot(px - x0, py - y0) < 750 for x0, y0 in shrines):
                continue
            tx, ty = tangent(k)
            nx, ny = -ty, tx
            yaw0 = math.degrees(math.atan2(ty, tx))
            for side in (-1.0, 1.0):
                qx, qy = px + nx * side * 7.8, py + ny * side * 7.8
                qz = float(g.z(qx, qy))
                if (
                    qz > 5.0
                    and float(g.at(g.slope, qx, qy)) < 0.34
                    and road.dist(qx, qy) > 5.0
                    and not any(math.hypot(qx - x0, qy - y0) < r0 + 3.0 for x0, y0, r0 in taken)
                ):
                    yaw = yaw0 + (0.0 if side < 0 else 180.0)
                    out.add(
                        "WorldLandmarks",
                        "vael_shrine",
                        qx,
                        qy,
                        qz - 0.10,
                        yaw,
                        mark=(220, 200, 150),
                    )
                    taken.append((qx, qy, 2.5))
                    out.clear.append([round(qx, 1), round(qy, 1), 4.0])
                    shrines.append((px, py))
                    counts["vael_shrine"] += 1
                    break

    print(f"world_landmarks: {counts}", flush=True)


# The city (plans/city.md; the user, 27 Nov: "it's just skyscrapers on a grassy hillside"): the
# grid city.py lays inside the 606 loop, from routes.json "city" (make_world_level.py graded its
# ground and painted it bare). Asphalt streets between kerbed blocks whose edge is the sidewalk,
# then buildings fronting every street: brick walk-ups in the low-rise skirt, mid-rises in the
# collar, towers on podiums in the core. Each kit's street face is its local -Y unless noted.
CITY_KITS = {
    # name: (kit folder, width, depth, front sign (-1: -Y faces the street), height m)
    "chicago_walkup_8m_3f": ("chicago_walkups_kit", 8.6, 13.6, -1, 12.9),
    "chicago_walkup_15m_4f": ("chicago_walkups_kit", 15.6, 15.1, -1, 16.2),
    "chicago_walkup_15m_5f": ("chicago_walkups_kit", 15.6, 15.6, -1, 19.4),
    "chicago_townhouse": ("harbour_kit", 8.8, 13.9, 1, 12.6),
    "skyline_midrise": ("skyline_kit", 29.4, 17.4, -1, 45.3),
    "skyline_artdeco": ("skyline_kit", 25.4, 25.4, -1, 88.0),
    "skyline_glass_tower": ("skyline_kit", 27.4, 23.4, -1, 96.4),
    "skyline_supertall_stepped": ("skyline_kit", 34.4, 34.4, -1, 172.3),
    "skyline_tapered_braced": ("skyline_kit", 31.6, 23.6, -1, 148.3),
    "landmark_spire_tower": ("chicago_skyline_props", 42.0, 42.0, -1, 280.5),
    "skyline_podium_base": ("chicago_skyline_props", 40.0, 34.2, -1, 15.7),
}


def _missing_city_kits(src=SRC):
    """Source glTFs of CITY_KITS missing from src/<kit folder>; empty when all are present.

    city() skips any building whose kit did not copy, so a missing source folder silently
    empties the core and collar (no buildings on the avenue blocks) instead of failing."""
    return [
        f"{folder}/feat_{name}.gltf"
        for name, (folder, *_rest) in CITY_KITS.items()
        if not os.path.isfile(f"{src}/{folder}/feat_{name}.gltf")
    ]


def _require_city_kits(src=SRC):
    """Fail before the build if any city kit source is missing (see _missing_city_kits)."""
    missing = _missing_city_kits(src)
    if missing:
        listed = "\n  ".join(missing)
        raise SystemExit(
            f"missing {len(missing)} city kit source(s) under {src}:\n  {listed}\n"
            "city() would silently drop these buildings; restore or rebuild the kit folders "
            "(scripts/kits/README.md) before running make_features.py."
        )


# Exact brick-wall coordinates (local metres, front wall at y = -wall_d / 2, outward = -Y) for
# mounting Deko_MatrixDemo Nanite window AC units, wall lamps, and facade banners cleanly on
# Chicago walk-ups without colliding with built-in fire escapes or storefront awnings.
_WALKUP_FACADE_SPEC = {
    "chicago_walkup_8m_3f": {
        "wall_d": 12.0,
        "win_xs": (-2.88, 2.88),
        "floor_zs": (3.80, 7.05),
        "lamp_xs": (1.85, 3.65),
        "lamp_z": 2.45,
        "banner_x": 3.75,
    },
    "chicago_walkup_15m_4f": {
        "wall_d": 13.5,
        "win_xs": (-5.40, 0.0, 2.70, 5.40),
        "floor_zs": (3.80, 7.05, 10.30),
        "lamp_xs": (-1.35, 1.35),
        "lamp_z": 2.65,
        "banner_x": 7.15,
    },
    "chicago_walkup_15m_5f": {
        "wall_d": 14.0,
        "win_xs": (-5.40, 0.0),
        "floor_zs": (3.80, 7.05, 10.30, 13.55),
        "lamp_xs": (-2.40, 2.40),
        "lamp_z": 2.65,
        "banner_x": 7.15,
    },
}
_DEKO_AC_UNITS = (
    f"{DEKO_PROPS}/SM_BLDG_Prop_AC_Window_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_AC_Window_A02_N1",
)
_DEKO_WALL_LAMPS = (
    f"{DEKO_PROPS}/SM_BLDG_Prop_Lamp_Wall_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_Lamp_Wall_B01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_Lamp_Wall_C01_N1",
)
_DEKO_BANNERS = (
    f"{DEKO_PROPS}/SM_BLDG_Prop_BA_Banner_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_CA_Banner_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_RA_Banner_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_HA_Banner_A01_N1",
)
_DEKO_AWNINGS = (
    f"{DEKO_PROPS}/SM_BLDG_Prop_BA_Awning_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_BA_Awning_B01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_CA_Awning_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_CA_Awning_B01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_RA_Awning_A01_N1",
    f"{DEKO_PROPS}/SM_BLDG_Prop_HA_Awning_A01_N1",
)
_COMMERCIAL_FACADE_SPEC = {
    "skyline_midrise": {
        "wall_d": 17.2,
        "awning_xs": (-10.5, -5.25, 0.0, 5.25, 10.5),
        "awning_z": 3.55,
        "lamp_xs": (-7.85, -2.6, 2.6, 7.85),
        "lamp_z": 2.95,
    },
    "skyline_podium_base": {
        "wall_d": 30.0,
        "awning_xs": (-16.6, -11.9, 11.9, 16.6),
        "awning_z": 3.65,
        "lamp_xs": (-14.25, -9.5, 9.5, 14.25),
        "lamp_z": 3.05,
    },
}


def _decorate_commercial_facade(out, group, kind, cx, cy, z, face_dir, sx, sz, rng):
    """Attach Deko_MatrixDemo Nanite storefront awnings & wall sconces to mid-rise/podium bays."""
    spec = _COMMERCIAL_FACADE_SPEC.get(kind)
    if spec is None:
        return 0
    fx, fy = float(face_dir[0]), float(face_dir[1])
    lx_x, lx_y = -fy, fx
    prop_yaw = math.degrees(math.atan2(-fx, fy))
    half_d = spec["wall_d"] * 0.5
    added = 0
    awning_mesh = _DEKO_AWNINGS[int(rng.integers(len(_DEKO_AWNINGS)))]
    aw_z = z + spec["awning_z"] * sz
    for ax in spec["awning_xs"]:
        if rng.random() < 0.72:
            px = cx + lx_x * (ax * sx) + fx * half_d
            py = cy + lx_y * (ax * sx) + fy * half_d
            out.add(group, awning_mesh, px, py, aw_z, prop_yaw, (1.15, 1.0, 1.0))
            added += 1
    lamp_mesh = _DEKO_WALL_LAMPS[int(rng.integers(len(_DEKO_WALL_LAMPS)))]
    lz = z + spec["lamp_z"] * sz
    for lx in spec["lamp_xs"]:
        px = cx + lx_x * (lx * sx) + fx * (half_d + 0.05)
        py = cy + lx_y * (lx * sx) + fy * (half_d + 0.05)
        out.add(group, lamp_mesh, px, py, lz, prop_yaw, 1.0)
        added += 1
    return added


def _decorate_walkup_facade(out, group, kind, cx, cy, z, face_dir, sx, sz, rng):
    """Attach Nanite window AC units, wall lamps, and vertical banners flush to a walk-up facade."""
    spec = _WALKUP_FACADE_SPEC.get(kind)
    if spec is None:
        return 0
    fx, fy = float(face_dir[0]), float(face_dir[1])
    # Walk-up local -Y points along face_dir; local +X is (-fy, fx).
    lx_x, lx_y = -fy, fx
    # Deko props face outward along local +Y, so yaw rotates (0, 1) -> (fx, fy).
    prop_yaw = math.degrees(math.atan2(-fx, fy))
    half_d = spec["wall_d"] * 0.5
    added = 0

    # Upper-storey window AC units sitting flush on clear limestone sills (Z = fz + 0.64).
    for fz in spec["floor_zs"]:
        wz = z + (fz + 0.64) * sz
        for wx in spec["win_xs"]:
            if rng.random() < 0.34:
                px = cx + lx_x * (wx * sx) + fx * half_d
                py = cy + lx_y * (wx * sx) + fy * half_d
                mesh = _DEKO_AC_UNITS[int(rng.integers(len(_DEKO_AC_UNITS)))]
                out.add(group, mesh, px, py, wz, prop_yaw, float(rng.uniform(0.95, 1.05)))
                added += 1

    # Ground-floor architectural wall lamps flanking entry doors / storefront pilasters.
    if rng.random() < 0.65:
        lamp_mesh = _DEKO_WALL_LAMPS[int(rng.integers(len(_DEKO_WALL_LAMPS)))]
        lamp_sc = float(rng.uniform(0.85, 1.0))
        lz = z + spec["lamp_z"] * sz
        for lx in spec["lamp_xs"]:
            px = cx + lx_x * (lx * sx) + fx * half_d
            py = cy + lx_y * (lx * sx) + fy * half_d
            out.add(group, lamp_mesh, px, py, lz, prop_yaw, lamp_sc)
            added += 1

    # Vertical storefront banner projecting from an outer masonry pier above the ground floor.
    if rng.random() < 0.35:
        side_sign = -1.0 if rng.random() < 0.5 else 1.0
        bx = side_sign * spec["banner_x"] * sx
        px = cx + lx_x * bx + fx * half_d
        py = cy + lx_y * bx + fy * half_d
        bz = z + 4.45 * sz
        banner_mesh = _DEKO_BANNERS[int(rng.integers(len(_DEKO_BANNERS)))]
        # Banners project outward along local +X, which is prop_yaw + 90 deg.
        out.add(group, banner_mesh, px, py, bz, prop_yaw + 90.0, float(rng.uniform(1.0, 1.15)))
        added += 1

    return added


# The city kits' sunlit walls, darker in linear light as make_features copies them: brick clipped
# to flat peach (v166, 1.4-1.8%), and limestone/concrete podiums clipped white on feat_city_avenue
# (v173-v174, 7.2-9.2%; Gemini). Scaling in linear light keeps highlights under 1.0 in midday sun.
CITY_KIT_ALBEDO = {"brick_": 0.28, "limestone_": 0.50, "concrete_": 0.56}
CITY_ROW = {
    # ring: [(kit, weight)] along a block's street faces
    "skirt": [
        ("chicago_walkup_8m_3f", 3),
        ("chicago_walkup_15m_4f", 3),
        ("chicago_walkup_15m_5f", 2),
        ("chicago_townhouse", 3),
    ],
    "collar": [("skyline_midrise", 4), ("chicago_walkup_15m_5f", 2), ("skyline_artdeco", 1)],
    # Round the core's podium towers: a street wall, so the downtown has no open plazas.
    "core": [("skyline_midrise", 3), ("skyline_artdeco", 2)],
}
CITY_SIDE = {
    # A core block's side streets: shallow enough to fit beside its podiums.
    "core": [("chicago_walkup_15m_5f", 3), ("chicago_walkup_15m_4f", 1)],
}
CITY_TOWERS = [
    ("skyline_glass_tower", 3),
    ("skyline_artdeco", 2),
    ("skyline_tapered_braced", 2),
    ("skyline_supertall_stepped", 2),
]
CITY_CELL = 6.0  # m: the paving's facets, which follow the graded ground
CITY_KERB = 0.15  # m the blocks' paving stands above the street
PARK_TREE_AREA = 140.0  # m2 of a city park block per tree
PARK_TREE_GAP = 7.0  # m: the least spacing between the park's trees
CITY_CHUNK = 150.0  # m of street per slab
CITY_TILE = 400.0  # m: the streets and paving are merged into meshes this square


def _city_slab(part, origin, geom, g, lift):
    """Paving over `geom` (a shapely polygon or multi), its top `lift` m over the ground in
    CITY_CELL facets, with a skirt down TOWN_SKIRT round every edge (the kerb's face)."""
    ox, oy, oz = origin
    x0, y0, x1, y1 = geom.bounds
    xs = np.arange(x0, x1 + CITY_CELL, CITY_CELL)
    ys = np.arange(y0, y1 + CITY_CELL, CITY_CELL)
    gx, gy = np.meshgrid(xs[:-1], ys[:-1])
    cells = shapely.box(gx.ravel(), gy.ravel(), gx.ravel() + CITY_CELL, gy.ravel() + CITY_CELL)
    cells = cells[shapely.intersects(cells, geom)]
    pieces = shapely.intersection(cells, geom)

    def cm(x, y, z):
        return ((x - ox) * 100, (y - oy) * 100, (z - oz) * 100)

    for piece in pieces:
        for tri in shapely.constrained_delaunay_triangles(piece).geoms:
            xy = np.array(tri.exterior.coords)[:3]
            z = g.z(xy[:, 0], xy[:, 1]) + lift
            face(part, [cm(*p, zz) for p, zz in zip(xy, z, strict=True)], (0, 0, 1))
    polys = [geom] if geom.geom_type == "Polygon" else list(geom.geoms)
    for poly in polys:
        for ring in [poly.exterior, *poly.interiors]:
            xy = np.array(ring.coords)
            seg = np.hypot(*np.diff(xy, axis=0).T)
            for (ax, ay), (bx, by), length in zip(xy[:-1], xy[1:], seg, strict=True):
                n = max(int(length / CITY_CELL), 1)
                t = np.linspace(0.0, 1.0, n + 1)
                px, py = ax + (bx - ax) * t, ay + (by - ay) * t
                z = g.z(px, py) + lift
                for i in range(n):
                    mx, my = (px[i] + px[i + 1]) / 2, (py[i] + py[i + 1]) / 2
                    # Out of the slab: away from its inside, tested just beside the edge.
                    nx, ny = -(by - ay) / length, (bx - ax) / length
                    if poly.contains(shapely.Point(mx + nx * 0.05, my + ny * 0.05)):
                        nx, ny = -nx, -ny
                    quad = [
                        cm(px[i], py[i], z[i]),
                        cm(px[i + 1], py[i + 1], z[i + 1]),
                        cm(px[i + 1], py[i + 1], z[i + 1] - TOWN_SKIRT),
                        cm(px[i], py[i], z[i] - TOWN_SKIRT),
                    ]
                    face(part, quad, (nx, ny, 0.0))


class _CityTiles:
    """The city's ground meshes, merged by CITY_TILE square: one import per mesh, all in one
    editor frame, so 700 street and block meshes overflowed Vulkan's bindless descriptors
    (h4a_city_v166, 27 Nov)."""

    def __init__(self, g):
        self.g, self.tiles = g, {}

    def at(self, x, y):
        """(origin, mesh) of the tile holding (x, y)."""
        key = (math.floor(x / CITY_TILE), math.floor(y / CITY_TILE))
        if key not in self.tiles:
            cx, cy = (key[0] + 0.5) * CITY_TILE, (key[1] + 0.5) * CITY_TILE
            self.tiles[key] = ((cx, cy, float(self.g.z(cx, cy))), gltf_writer.Mesh())
        return self.tiles[key]

    def write(self, out):
        for (i, j), (origin, mesh) in sorted(self.tiles.items()):
            name = f"city_tile_{i + 50:03d}_{j + 50:03d}"
            out.gltf(name, mesh)
            out.add("CityStreets", name, *origin)
        return len(self.tiles)


def _city_streets(tiles, g, streets):
    """The asphalt: each avenue whole, each street cut at the avenues it crosses, in chunks."""
    avenues = shapely.unary_union(
        [
            shapely.LineString(t["line"]).buffer(t["width"] / 2, cap_style="flat")
            for t in streets
            if t["kind"] == "avenue"
        ]
    )
    k = 0
    for t in streets:
        line = shapely.LineString(t["line"])
        if t["kind"] != "avenue":
            line = line.difference(avenues)
        parts = [line] if line.geom_type == "LineString" else list(getattr(line, "geoms", []))
        for part_line in parts:
            if part_line.geom_type != "LineString" or part_line.length < 4.0:
                continue
            if t["kind"] != "avenue":
                _city_crosswalks(tiles, g, part_line, t["width"], avenues)
            n = max(math.ceil(part_line.length / CITY_CHUNK), 1)
            for i in range(n):
                a = np.array(part_line.interpolate(i / n, normalized=True).coords[0])
                b = np.array(part_line.interpolate((i + 1) / n, normalized=True).coords[0])
                origin, mesh = tiles.at(*((a + b) / 2))
                _slab(
                    mesh.part("asphalt"),
                    origin,
                    a,
                    b,
                    t["width"] / 2 + 0.3,
                    lambda p: g.z(p[:, 0], p[:, 1]),
                    lift=0.03,
                    step=3.0,
                )
                if t["kind"] == "avenue":
                    # The centre's dashes: 3 m on, 6 m off.
                    white = mesh.part("white")
                    length = float(np.hypot(*(b - a)))
                    u = (b - a) / max(length, 1e-6)
                    top = _street_top(g, np.array([-u[1], u[0]]), t["width"] / 2 + 0.3, 0.03)
                    for s0 in np.arange(1.5, length - 3.0, 9.0):
                        p0, p1 = a + u * s0, a + u * (s0 + 3.0)
                        _slab(white, origin, p0, p1, 0.075, top, lift=0.02, step=1.5)
                k += 1
    return k


# Continental crosswalks where a street meets an avenue: bars along the traffic, CITY_BAR wide
# with an equal gap, CITY_CROSS long, set CITY_CROSS_IN back from the avenue's kerb line. The
# streets ran clean into the avenues with no paint at all (v166, Gemini: "greybox").
CITY_BAR = 0.6  # m
CITY_CROSS = 3.0  # m
CITY_CROSS_IN = 1.0  # m


def _street_top(g, n, half, lift, shift=0.0):
    """z_at for paint on a street slab across `n`, `half` m wide: the slab's own top (the higher
    kerb edge) plus `lift`. Paint on its own ground sank under the slab on a cross-slope (v166's
    avenue showed no dashes). `shift`: how far across the paint stands off the centre line."""

    def z_at(p):
        c = p - n * shift
        lo, hi = c - n * half, c + n * half
        return np.maximum(g.z(lo[:, 0], lo[:, 1]), g.z(hi[:, 0], hi[:, 1])) + lift

    return z_at


def _city_crosswalks(tiles, g, line, width, avenues):
    xy = np.array(line.coords)[:, :2]
    for end, nxt in ((xy[0], xy[1]), (xy[-1], xy[-2])):
        if avenues.distance(shapely.Point(end)) > 1.0:
            continue  # the city's edge, not a crossing
        u = (nxt - end) / max(float(np.hypot(*(nxt - end))), 1e-6)
        n = np.array([-u[1], u[0]])
        origin, mesh = tiles.at(*end)
        white = mesh.part("white")
        half = width / 2
        count = int((2 * half - CITY_BAR) // (2 * CITY_BAR)) + 1
        span = (count - 1) * 2 * CITY_BAR
        for k in range(count):
            off = -span / 2 + k * 2 * CITY_BAR
            p0 = end + u * CITY_CROSS_IN + n * off
            _slab(
                white,
                origin,
                p0,
                p0 + u * CITY_CROSS,
                CITY_BAR / 2,
                _street_top(g, n, half + 0.3, 0.03, off),
                lift=0.02,
                step=1.5,
            )


HARBOUR_CAR_FOLDER = "/Game/World/CityProps/HarbourCars"
# (name, weight, wheel_name, track_m, rear_axle_m, front_axle_m, radius_m) from fleet stats.json.
# Saloon/Hatch/Estate common (3 each); Taxi/Van rarer (1 each), matching HarbourTraffic.h.
HARBOUR_CARS = (
    ("Saloon", 3.0, "SaloonWheel", 0.792, -1.380, 1.380, 0.343),
    ("Hatch", 3.0, "HatchWheel", 0.7524, -1.150, 1.150, 0.31556),
    ("Estate", 3.0, "EstateWheel", 0.792, -1.468, 1.380, 0.343),
    ("Taxi", 1.0, "SaloonWheel", 0.792, -1.380, 1.380, 0.343),
    ("Van", 1.0, "VanWheel", 0.792, -1.380, 1.380, 0.343),
)


# Maximum longitudinal pitch clamp (degrees) to guard against abrupt kerb discontinuities.
PARKED_CAR_MAX_PITCH_DEG = 15.0


def parked_car_parts(spec, x, y, z, car_yaw, pitch_deg=0.0):
    """Return [(mesh_path, px, py, pz, yaw, pitch, roll)] in metres/degrees for a parked HarbourCar.

    FBX import maps Blender (+X right, +Y forward, +Z up) to UE (+X right, -Y forward, +Z up).
    Because the car's nose is local -Y and right side is local +X, Unreal FRotator roll tilts -Y
    uphill by +sin(roll) while keeping +X level across the flat avenue slab. Left-side (-X) wheels
    yaw +180 deg to face outwards, so their matching road tilt is -roll. Scale is always 1.0.
    """
    name, _weight, wheel_name, track, rear_y, front_y, radius = spec
    body = f"{HARBOUR_CAR_FOLDER}/{name}"
    wheel = f"{HARBOUR_CAR_FOLDER}/{wheel_name}"
    slope = max(-PARKED_CAR_MAX_PITCH_DEG, min(PARKED_CAR_MAX_PITCH_DEG, float(pitch_deg)))
    rot = rock_seat.axes(car_yaw, 0.0, slope)
    origin = np.array([x, y, z], float)
    parts = [(body, x, y, z, car_yaw, 0.0, slope)]
    for bx in (-track, track):
        wyaw = car_yaw + (180.0 if bx < 0.0 else 0.0)
        wroll = -slope if bx < 0.0 else slope
        for by in (rear_y, front_y):
            world_pt = origin + np.array([bx, -by, radius], float) @ rot
            parts.append(
                (
                    wheel,
                    float(world_pt[0]),
                    float(world_pt[1]),
                    float(world_pt[2]),
                    wyaw,
                    0.0,
                    wroll,
                )
            )
    return parts


def parked_car_pose(spec, cp_pt, along, out_dir, slab_z_at, yaw_along, reversed_dir=False):
    """Compute (body_z, car_yaw, slope_deg) from front/rear axle slab heights along an avenue."""
    _name, _weight, _wheel, _track, rear_y, front_y, _radius = spec
    car_yaw = yaw_along + 90.0 + (180.0 if reversed_dir else 0.0)
    car_fwd = -np.asarray(along, float) if reversed_dir else np.asarray(along, float)
    p_front = np.asarray(cp_pt, float) + car_fwd * front_y
    p_rear = np.asarray(cp_pt, float) + car_fwd * rear_y
    z_front = float(slab_z_at(p_front))
    z_rear = float(slab_z_at(p_rear))
    wheelbase = front_y - rear_y
    raw_slope = math.degrees(math.atan2(z_front - z_rear, wheelbase))
    slope_deg = max(-PARKED_CAR_MAX_PITCH_DEG, min(PARKED_CAR_MAX_PITCH_DEG, raw_slope))
    t0 = -rear_y / wheelbase
    body_z = z_rear + t0 * (z_front - z_rear)
    return body_z, car_yaw, slope_deg


def _pick(rng, pool):
    names, weights = zip(*pool, strict=True)
    w = np.array(weights, float)
    return names[int(rng.choice(len(names), p=w / w.sum()))]


# The lakefront park (Lincoln Park's groves and meadows): the 75 m lawn between the shore road
# and the city's blocks ran bare the length of the harbour view (v199). Groves of
# LAKE_PARK_GROVE m radius, one per LAKE_PARK_PER m2, fill the land outside the city, within
# LAKE_PARK_REACH m of it and LAKE_PARK_SHORE m of the shore, near the harbour; open meadow
# stays between them, with an odd lone tree.
LAKE_PARK_REACH = 320.0
LAKE_PARK_SHORE = 160.0
LAKE_PARK_NEAR = 1500.0  # m from the harbour landmark
LAKE_PARK_PER = 2200.0
LAKE_PARK_GROVE = (14.0, 34.0)
LAKE_PARK_STEP = 8.5  # m between a grove's trees
LAKE_PARK_LONE = 0.025  # the share of meadow spots given a lone tree
LAKE_PARK_ROAD = 10.0  # m clear of a ridden road's centre


def lakefront_park(out, g, bio, road, rng, taken):
    with open(os.path.join(SRC, "routes.json")) as f:
        plan = json.load(f).get("city")
    if not plan:
        return
    city_fp = shapely.Polygon(plan["footprint"])
    hx, hy = bio.world["landmarks"]["harbour"]
    region = (
        city_fp.buffer(LAKE_PARK_REACH)
        .difference(city_fp.buffer(2.0))
        .intersection(shapely.Point(hx, hy).buffer(LAKE_PARK_NEAR))
    )
    if region.is_empty:
        return
    x0, y0, x1, y1 = region.bounds
    gx, gy = np.meshgrid(np.arange(x0, x1, LAKE_PARK_STEP), np.arange(y0, y1, LAKE_PARK_STEP))
    px = gx.ravel() + rng.uniform(-3.0, 3.0, gx.size)
    py = gy.ravel() + rng.uniform(-3.0, 3.0, gy.size)
    shapely.prepare(region)
    inside = shapely.contains_xy(region, px, py) & (g.at(g.inland, px, py) < LAKE_PARK_SHORE)
    px, py = px[inside], py[inside]
    n_groves = int(region.area / LAKE_PARK_PER)
    m = n_groves * 4
    centres = np.column_stack([rng.uniform(x0, x1, m), rng.uniform(y0, y1, m)])
    on = shapely.contains_xy(region, centres[:, 0], centres[:, 1])
    centres = centres[on & (g.at(g.inland, centres[:, 0], centres[:, 1]) < LAKE_PARK_SHORE)]
    radii = rng.uniform(*LAKE_PARK_GROVE, len(centres))
    near = cKDTree(centres).query(np.column_stack([px, py]))
    in_grove = near[0] < radii[near[1]]
    keep = in_grove | (rng.random(px.size) < LAKE_PARK_LONE)
    px, py = px[keep], py[keep]
    pz = g.z(px, py)
    ok = (pz > 1.0) & (road.dist(px, py) > LAKE_PARK_ROAD)
    if taken:
        tk = np.array(taken, float)
        d, i = cKDTree(tk[:, :2]).query(np.column_stack([px, py]))
        ok &= d > tk[i, 2] + 3.0
    trees = URBAN_BROADLEAF
    out.group("LakePark", cull=120000, shadows=True)
    n = 0
    for x, y, z in zip(px[ok], py[ok], pz[ok], strict=True):
        parts, z_off = trees[int(rng.integers(len(trees)))]
        sc = float(rng.uniform(0.55, 0.80))
        yaw = float(rng.uniform(0, 360))
        for mesh_path in parts:
            out.add("LakePark", mesh_path, float(x), float(y), float(z) + z_off * sc, yaw, sc)
        taken.append((float(x), float(y), 1.5))
        n += 1
    print(
        f"lakefront park: {n} trees in {len(centres)} groves over {region.area / 1e6:.2f} km2",
        flush=True,
    )


def city(out, g, rng, taken, road):
    """The city from routes.json "city": streets, paving and buildings."""
    with open(os.path.join(SRC, "routes.json")) as f:
        plan = json.load(f).get("city")
    if not plan:
        return
    _require_city_kits()
    import city as city_plan  # the plan's constants: one source for the walks and the yards

    has = {k: _copy_kit_dir(out, v[0], k, CITY_KIT_ALBEDO) for k, v in CITY_KITS.items()}
    variants = {k: _kit_variants(out, v[0], k) for k, v in CITY_KITS.items() if has[k]}
    print(f"city kits: {sum(has.values())}/{len(has)}", flush=True)
    origin0, u, v = (np.array(a, float) for a in plan["frame"])
    out.group("CityStreets", cull=0, shadows=True)
    out.group("City", cull=0, shadows=True)
    out.group("CityRooftops", cull=50000, shadows=True)
    roof_meshes = {
        "roof_vent_a": ms(
            "urban", "industrial_abandoned_factory_vent_air_metal_rusted_01_xeolffus"
        ),
        "roof_vent_b": ms("urban", "industrial_factory_component_vent_metal_rusty_09_yjjffcp"),
        "roof_vent_c": ms("urban", "industrial_factory_component_vent_metal_rusty_10_yhtcden"),
        "roof_chimney_a": ms(
            "urban", "industrial_miscellaneous_chimney_pipe_metal_rusty_xiwcecxsc"
        ),
        "roof_chimney_b": ms(
            "urban", "industrial_purification_plant_chimney_mixed_weathered_xmomdfo"
        ),
        "roof_duct_a": (
            f"{MS}/urban/industrial_construction_ducts_set_cloth_modular_01_zctndbnjs"
            "/zctndbnjs_LOD0_TIER0_000"
        ),
    }
    for k, m in roof_meshes.items():
        out.meshes.setdefault(k, m)
    roof_keys = list(roof_meshes.keys())
    n_roof = 0
    tiles = _CityTiles(g)
    streets = _city_streets(tiles, g, plan["streets"])

    # Paving: each block's lot ground, the sidewalk being its kerbed edge.
    blocks = []
    for b in plan["blocks"]:
        b = dict(b, poly=shapely.Polygon(b["poly"]))
        blocks.append(b)
        ground = city_plan.lot_ground(b)
        if ground is None or ground.is_empty:
            continue
        c = ground.centroid
        origin, mesh = tiles.at(c.x, c.y)
        _city_slab(mesh.part("concrete"), origin, ground, g, 0.03 + CITY_KERB)
    n_tiles = tiles.write(out)

    # A park block was bare lawn between the towers (feat_city_avenue, v199): plant it as a
    # city square, a loose grove of beech and birch kept off its sidewalk, with benches.
    out.group("CityPark", cull=90000, shadows=True)
    park_trees = tuple(parts for parts, _ in URBAN_BROADLEAF)
    n_park = 0
    for b in blocks:
        if not b["park"]:
            continue
        inner = b["poly"].buffer(-(city_plan.WALK["avenue"] + 3.0))
        if inner.is_empty:
            continue
        x0, y0, x1, y1 = inner.bounds
        n = int(inner.area / PARK_TREE_AREA)
        pts = np.column_stack([rng.uniform(x0, x1, n * 3), rng.uniform(y0, y1, n * 3)])
        kept = []
        for x, y in pts:
            if len(kept) >= n or not inner.contains(shapely.Point(x, y)):
                continue
            if any(math.hypot(x - kx, y - ky) < PARK_TREE_GAP for kx, ky in kept):
                continue
            kept.append((x, y))
            parts = park_trees[int(rng.integers(len(park_trees)))]
            sc = float(rng.uniform(0.55, 0.80))
            yaw = float(rng.uniform(0, 360))
            for mesh_path in parts:
                out.add("CityPark", mesh_path, x, y, float(g.z(x, y)) - 0.15 * sc, yaw, sc)
            taken.append((x, y, 1.5))
            n_park += 1
    print(f"city parks: {n_park} trees", flush=True)

    def place(kind, centre, face_dir, sx=1.0, sz=1.0):
        """`kind` at `centre`, its street face toward `face_dir`; False if it won't fit."""
        _, w, d, sign, _ = CITY_KITS[kind]
        if not has.get(kind):
            return False
        fx, fy = face_dir
        # The kit's front (sign * Y) turned to face_dir: yaw from the local front vector.
        yaw = math.degrees(math.atan2(-fx * sign, fy * sign)) if sign else 0.0
        side = np.array([fy, -fx])
        corners = [
            centre + np.array(face_dir) * (dy * d / 2) + side * (dx * w * sx / 2)
            for dx in (-1, 1)
            for dy in (-1, 1)
        ]
        zc = g.z(*np.array(corners).T)
        if float(np.min(zc)) < 1.0:
            return False
        z = float(np.max(zc)) + 0.03 + CITY_KERB
        mesh = variants[kind][int(rng.integers(len(variants[kind])))]
        out.add("City", mesh, centre[0], centre[1], z, yaw, (sx, 1.0, sz), mark=(200, 120, 90))
        if kind in _WALKUP_FACADE_SPEC:
            _decorate_walkup_facade(
                out, "CityFurniture", kind, centre[0], centre[1], z, face_dir, sx, sz, rng
            )
        elif kind in _COMMERCIAL_FACADE_SPEC:
            _decorate_commercial_facade(
                out, "CityFurniture", kind, centre[0], centre[1], z, face_dir, sx, sz, rng
            )
        # Scatter Quixel HVAC vents, ducts & chimneys on flat-roofed walk-ups and mid-rise podiums.
        h_roof = CITY_KITS[kind][4]
        if kind.startswith("chicago_walkup_") or kind == "skyline_podium_base":
            nonlocal n_roof
            n_items = 2 if kind == "skyline_podium_base" else (1 if rng.random() < 0.7 else 2)
            for _ in range(n_items):
                rx = float(rng.uniform(-w * sx * 0.28, w * sx * 0.28))
                ry = float(rng.uniform(-d * 0.28, d * 0.28))
                rp = centre + side * rx + np.array(face_dir) * ry
                rk = roof_keys[int(rng.integers(0, len(roof_keys)))]
                rscale = float(rng.uniform(0.95, 1.35))
                out.add(
                    "CityRooftops",
                    rk,
                    rp[0],
                    rp[1],
                    z + h_roof * sz - 0.15,
                    yaw + float(rng.choice([0.0, 90.0, 180.0, 270.0])),
                    rscale,
                )
                n_roof += 1
        r = math.hypot(w * sx, d) / 2
        taken.append((float(centre[0]), float(centre[1]), r))
        out.clear.append([round(float(centre[0]), 1), round(float(centre[1]), 1), round(r + 3, 1)])
        return True

    def local(p):
        q = np.asarray(p, float) - origin0
        return np.array([q @ u, q @ v])

    def world(a, b_):
        return origin0 + u * a + v * b_

    counts = {}
    core = np.array(plan["core"], float)
    spire = min((b for b in blocks if b["ring"] == "core"), key=lambda b: b["dist"], default=None)
    for b in blocks:
        if b["park"]:
            continue
        poly = b["poly"]
        room = poly.buffer(0.6)
        loc = np.array([local(p) for p in poly.exterior.coords])
        (a0, b0), (a1, b1) = loc.min(0), loc.max(0)
        walk_u, walk_v = city_plan.WALK["street"], city_plan.WALK["avenue"]
        # The four faces: (start, end along the face, the face's line, its outward direction).
        faces = [
            (world(a0, b0 + walk_v), u, a1 - a0, -v),  # the avenue below
            (world(a1, b1 - walk_v), -u, a1 - a0, v),  # the avenue above
            (world(a0 + walk_u, b1), -v, b1 - b0, -u),  # the street on the left
            (world(a1 - walk_u, b0), v, b1 - b0, u),  # the street on the right
        ]
        built = []  # this block's podium footprints, which the street wall goes round
        if b["ring"] == "core":
            # Two towers on podiums fronting the lower avenue, the nearest block's the spire;
            # then the street wall below fills the rest of the block's edge.
            pd = CITY_KITS["skyline_podium_base"][2]
            mid_v = b0 + walk_v + pd / 2
            # Side by side at the block's middle, 1 m apart, so the side streets keep room
            # for a row of walk-ups: 2 podiums (82 m) and 2 rows (about 31 m) fill 114 m.
            half = CITY_KITS["skyline_podium_base"][1] / 2 + 0.5
            for k, off in enumerate((-half, half)):
                p = world((a0 + a1) / 2 + off, mid_v)
                pw = CITY_KITS["skyline_podium_base"][1]
                built.append(
                    shapely.Polygon(
                        [
                            p + u * (su * pw / 2) + v * (sv * pd / 2)
                            for su, sv in ((-1, -1), (1, -1), (1, 1), (-1, 1))
                        ]
                    ).buffer(1.0)
                )
                if b is spire and k == 0:
                    kind, sz = "landmark_spire_tower", 1.0
                else:
                    kind = _pick(rng, CITY_TOWERS)
                    near = 1.0 - min(b["dist"] / city_plan.CORE, 1.0)
                    sz = float(rng.uniform(0.85, 1.05) + 0.3 * near)
                if place("skyline_podium_base", p, -v):
                    counts["podium"] = counts.get("podium", 0) + 1
                if place(kind, p, -v, 1.0, sz):
                    counts[kind] = counts.get(kind, 0) + 1
        pool = CITY_ROW[b["ring"]]
        for start, along, length, out_dir in faces:
            # The long faces run corner to corner; the short ones between their buildings.
            long_face = abs(float(along @ u)) > 0.5
            inset = 0.0 if long_face or b["ring"] == "core" else 16.0
            at = inset
            while at < length - inset:
                kind = _pick(rng, pool if long_face else CITY_SIDE.get(b["ring"], pool))
                _, w, d, _, _ = CITY_KITS[kind]
                sx = float(rng.uniform(0.94, 1.06))
                width = w * sx
                if at + width > length - inset:
                    break
                c = start + along * (at + width / 2) - out_dir * (d / 2)
                sz = (
                    float(rng.uniform(0.9, 1.15))
                    if b["ring"] == "skirt"
                    else float(rng.uniform(0.9, 1.3))
                    if b["ring"] == "core"
                    else float(
                        rng.uniform(0.6, 1.0)
                        if kind == "skyline_artdeco"
                        else rng.uniform(0.85, 1.2)
                    )
                )
                fp = shapely.Polygon(
                    [
                        c + along * (sa * width / 2) + out_dir * (sd * d / 2)
                        for sa, sd in ((-1, -1), (1, -1), (1, 1), (-1, 1))
                    ]
                )
                clear = not any(fp.intersects(q) for q in built)
                if clear and room.contains(fp) and place(kind, c, tuple(out_dir), sx, sz):
                    built.append(fp)
                    counts[kind] = counts.get(kind, 0) + 1
                # A gangway between, or a party wall.
                at += width + (float(rng.uniform(1.0, 2.5)) if rng.random() < 0.35 else 0.15)
    # Street furniture along the city avenues & core/collar curbs (Quixel Megascans +
    # ModernCityEnvironment01 Wave 4 urban props).
    out.group("CityFurniture", cull=35000, shadows=True)
    furn_meshes = {
        "city_hydrant_a": ms("urban", "fire_hydrant_uh4ocfafa"),
        "city_hydrant_b": ms("urban", "fire_hydrant_uiuhbegfa"),
        "city_meter_a": ms("urban", "parking_meter_ujpkaadfa"),
        "city_meter_b": ms("urban", "parking_meter_ujyvbgofa"),
        "city_mailbox_a": ms("urban", "mailbox_uhcjaisfa"),
        "city_mailbox_b": ms("urban", "mailbox_ujijbfhba"),
        "city_sign_nostop": ms("urban", "no_stopping_road_sign_uiyvcgffa"),
        "city_sign_park": ms("urban", "parking_road_sign_ui1lbhlbb"),
        "city_trash": ms("urban", "street_trash_can"),
        "city_bench": ms("urban", "park_bench_wood"),
        "city_bollard": ms("urban", "metal_bollard"),
        "city_bus_stop": "/Game/World/CityProps/bus_stop/bus_stop_LOD0",
        "city_traffic_light": f"{CITY_PROPS}/SM_Traffic_Lamp_001",
        "city_ped_lamp": f"{CITY_PROPS}/SM_Lamp_001",
        "city_modern_bin": f"{CITY_PROPS}/SM_Bin_001",
        "city_modern_bench_a": f"{CITY_PROPS}/SM_Bench01",
        "city_modern_bench_b": f"{CITY_PROPS}/SM_Bench02",
        "city_cafe_table": f"{CITY_PROPS}/SM_CafeTable01",
        "city_street_clock": f"{DEKO_PROPS}/SM_BLDG_Prop_Clock_Standing_A01_N1",
        "city_kiosk": f"{EURO_PROPS}/SM_TP2_Billboard",
        "city_euro_bollard": f"{EURO_PROPS}/SM_TP2_Bollard_1",
    }
    for k, m in furn_meshes.items():
        out.meshes.setdefault(k, m)
    # Multi-part Fab street lamps (shared origin 0,0,0) and the five HarbourCars parked models
    # (scale 1; hub-centred wheel meshes registered once per wheel design).
    cp = "/Game/World/CityProps"
    lamp_parts = [
        f"{cp}/old_street_lamp/{p}" for p in ("Old_street_lamp", "Cage", "Glass_cover", "Bulb")
    ]
    for p in lamp_parts:
        out.meshes.setdefault(p, p)
    for name, _weight, wheel_name, *_hubs in HARBOUR_CARS:
        body_path = f"{HARBOUR_CAR_FOLDER}/{name}"
        wheel_path = f"{HARBOUR_CAR_FOLDER}/{wheel_name}"
        out.meshes.setdefault(body_path, body_path)
        out.meshes.setdefault(wheel_path, wheel_path)
    car_weights = np.array([c[1] for c in HARBOUR_CARS], float)
    car_weights /= car_weights.sum()
    n_furn = 0
    n_cars = 0
    n_lamps = 0
    # A curb face runs along its block's bounding box, so where the shore cuts a block on the
    # diagonal its props stood out on the lawn beyond, lamps, benches and parked cars 15-35 m
    # from any street (feat_harbour, v199): each prop needs a street beside it.
    kerbside = shapely.union_all(
        [
            shapely.LineString(np.asarray(t["line"])[:, :2]).buffer(float(t["width"]) / 2 + 4.0)
            for t in plan["streets"]
        ]
    )
    shapely.prepare(kerbside)

    def by_street(pt):
        return kerbside.contains(shapely.Point(float(pt[0]), float(pt[1])))

    for b in blocks:
        if b["park"]:
            continue
        loc = np.array([local(p) for p in b["poly"].exterior.coords])
        (a0, b0), (a1, b1) = loc.min(0), loc.max(0)
        walk_u, walk_v = city_plan.WALK["street"], city_plan.WALK["avenue"]
        curb_faces = [
            (world(a0, b0 + 0.65), u, a1 - a0, -v, True),
            (world(a1, b1 - 0.65), -u, a1 - a0, v, True),
        ]
        if b["ring"] in ("core", "collar"):
            curb_faces.extend(
                [
                    (world(a0 + 0.65, b1), -v, b1 - b0, -u, False),
                    (world(a1 - 0.65, b0), v, b1 - b0, u, False),
                ]
            )
        for start, along, length, out_dir, is_ave in curb_faces:
            if length < 24.0:
                continue
            yaw_out = math.degrees(math.atan2(out_dir[1], out_dir[0]))
            yaw_along = math.degrees(math.atan2(along[1], along[0]))

            def put_prop(kind, s_pos, yaw, scale=1.0, start=start, along=along):
                nonlocal n_furn
                pt = start + along * s_pos
                z_pt = float(g.z(pt[0], pt[1]))
                if z_pt < 1.0 or not by_street(pt) or road.dist(float(pt[0]), float(pt[1])) < 3.4:
                    return
                out.add(
                    "CityFurniture",
                    kind,
                    pt[0],
                    pt[1],
                    z_pt + 0.03 + CITY_KERB,
                    yaw,
                    scale,
                )
                n_furn += 1

            # Corner props: hydrant near start corner, trash can & bollard pair at ends.
            put_prop("city_hydrant_a" if rng.random() < 0.5 else "city_hydrant_b", 5.0, yaw_out)
            put_prop("city_modern_bin" if rng.random() < 0.55 else "city_trash", 9.0, yaw_out)
            if not is_ave and b["ring"] in ("core", "collar"):
                # Pedestrian boulevard lamps along downtown side streets.
                s_pl = 14.0
                while s_pl < length - 12.0:
                    put_prop("city_ped_lamp", s_pl, yaw_out)
                    s_pl += 28.0
            if is_ave:
                if b["ring"] in ("core", "collar"):
                    put_prop("city_traffic_light", 2.8, yaw_along + 180.0)
                    put_prop("city_traffic_light", length - 2.8, yaw_along)
                    if b["ring"] == "core" and rng.random() < 0.30:
                        put_prop("city_street_clock", 13.5, yaw_out, scale=0.72)
                else:
                    put_prop("city_euro_bollard", 2.2, yaw_out, scale=0.85)
                    put_prop("city_euro_bollard", length - 2.2, yaw_out, scale=0.85)
                if rng.random() < 0.45:
                    put_prop(
                        "city_mailbox_a" if rng.random() < 0.5 else "city_mailbox_b",
                        length - 7.5,
                        yaw_out,
                    )
                # Parking meters, benches and road signs spaced cleanly along the avenue curb.
                s_cur = 18.0
                idx = 0
                while s_cur < length - 14.0:
                    if idx % 3 == 0:
                        put_prop(
                            "city_sign_nostop" if rng.random() < 0.5 else "city_sign_park",
                            s_cur,
                            yaw_along,
                        )
                    elif idx % 3 == 1 and b["ring"] in ("core", "collar"):
                        put_prop(
                            "city_meter_a" if rng.random() < 0.5 else "city_meter_b",
                            s_cur,
                            yaw_out,
                        )
                    elif rng.random() < 0.55:
                        b_pick = rng.random()
                        b_kind = (
                            "city_modern_bench_a"
                            if b_pick < 0.3
                            else ("city_modern_bench_b" if b_pick < 0.55 else "city_bench")
                        )
                        put_prop(b_kind, s_cur, yaw_out + 90.0)
                    s_cur += 18.0
                    idx += 1
                # Sidewalk cafe tables inset onto wide core/collar avenue sidewalks (~30% blocks).
                if b["ring"] in ("core", "collar") and length >= 48.0 and rng.random() < 0.30:
                    for frac in (0.30, 0.70):
                        ct = start + along * (length * frac) - out_dir * 2.1
                        zc_t = float(g.z(ct[0], ct[1]))
                        if zc_t >= 1.0 and by_street(ct):
                            out.add(
                                "CityFurniture",
                                "city_cafe_table",
                                ct[0],
                                ct[1],
                                zc_t + 0.03 + CITY_KERB,
                                yaw_along,
                                1.0,
                            )
                            n_furn += 1
                # Classic iron street lamps spaced every 26 m along avenue curbs.
                s_lamp = 12.0
                while s_lamp < length - 10.0:
                    lp = start + along * s_lamp
                    zl = float(g.z(lp[0], lp[1]))
                    if zl >= 1.0 and by_street(lp):
                        for p in lamp_parts:
                            out.add(
                                "CityFurniture",
                                p,
                                lp[0],
                                lp[1],
                                zl + 0.03 + CITY_KERB,
                                yaw_out,
                                1.15,
                            )
                        n_lamps += 1
                    s_lamp += 26.0
                # Bus shelter near the middle of ~35% of avenue blocks (inset onto sidewalk).
                if length >= 55.0 and rng.random() < 0.35:
                    bp = start + along * (length * 0.5) - out_dir * 1.45
                    zb = float(g.z(bp[0], bp[1]))
                    if zb >= 1.0 and by_street(bp):
                        out.add(
                            "CityFurniture",
                            "city_bus_stop",
                            bp[0],
                            bp[1],
                            zb + 0.03 + CITY_KERB,
                            yaw_out,
                            1.0,
                        )
                        n_furn += 1
                elif b["ring"] == "core" and length >= 50.0 and rng.random() < 0.30:
                    kp = start + along * (length * 0.5) - out_dir * 1.55
                    zk = float(g.z(kp[0], kp[1]))
                    if zk >= 1.0 and by_street(kp):
                        out.add(
                            "CityFurniture",
                            "city_kiosk",
                            kp[0],
                            kp[1],
                            zk + 0.03 + CITY_KERB,
                            yaw_out + 90.0,
                            0.70,
                        )
                        n_furn += 1

                # Parallel-parked cars along the avenue curbside parking lane (1.85 m off curb,
                # 9.80 m from avenue centreline); sample both +-11.3 m slab kerb edges at front
                # and rear axle stations so cars sit flush and pitch smoothly with avenue grades.
                def avenue_slab_z(pt, out_dir=out_dir):
                    kerb_near = pt - out_dir * 1.5
                    kerb_far = pt + out_dir * 21.1
                    return (
                        max(
                            float(g.z(kerb_near[0], kerb_near[1])),
                            float(g.z(kerb_far[0], kerb_far[1])),
                        )
                        + 0.03
                    )

                s_car = 16.0
                while s_car < length - 14.0:
                    if rng.random() < 0.42:
                        cp_pt = start + along * s_car + out_dir * 1.85
                        spec = HARBOUR_CARS[int(rng.choice(len(HARBOUR_CARS), p=car_weights))]
                        reversed_dir = rng.random() < 0.15
                        body_z, car_yaw, slope_deg = parked_car_pose(
                            spec, cp_pt, along, out_dir, avenue_slab_z, yaw_along, reversed_dir
                        )
                        if body_z - 0.03 >= 1.0 and by_street(cp_pt):
                            for mesh_path, px, py, pz, pyaw, ppitch, proll in parked_car_parts(
                                spec, cp_pt[0], cp_pt[1], body_z, car_yaw, slope_deg
                            ):
                                out.add(
                                    "CityFurniture",
                                    mesh_path,
                                    px,
                                    py,
                                    pz,
                                    pyaw,
                                    1.0,
                                    pitch=ppitch,
                                    roll=proll,
                                )
                            n_cars += 1
                    s_car += float(rng.uniform(11.0, 17.0))
    total = sum(counts.values())
    print(
        f"city: {streets} street pieces in {n_tiles} tile meshes, {len(blocks)} blocks, "
        f"{total} buildings {counts}, {n_furn} props, {n_lamps} lamps, {n_cars} cars, "
        f"{n_roof} rooftop props"
    )
    # Views: the skyline over the bay, an avenue at street level, and the city from the 606.
    hx, hy = core + v * 900.0
    out.views.append(
        ["feat_skyline", [hx, hy, float(g.z(hx, hy)) + 18.0], [*core, float(g.z(*core)) + 90.0]]
    )
    av = min(
        (t for t in plan["streets"] if t["kind"] == "avenue"),
        key=lambda t: float(np.hypot(*(np.mean(t["line"], axis=0) - core))),
    )
    p0, p1 = np.array(av["line"][0]), np.array(av["line"][-1])
    eye = p0 + (p1 - p0) * 0.25
    look = p0 + (p1 - p0) * 0.6  # 20 m up the avenue's far end, not 20 m above sea level
    out.views.append(
        ["feat_city_avenue", [*eye, float(g.z(*eye)) + 1.7], [*look, float(g.z(*look)) + 20.0]]
    )


def _rail_post_ext_mesh():
    """Steel post skirt under a guardrail panel's baked post (1 m tall, scaled in Z)."""
    mesh = gltf_writer.Mesh()
    steel = mesh.part("railsteel")
    box(steel, (RAIL_POST_X * 100.0, 0.0, -50.0), (11.0, 11.0, 100.0))
    return mesh


def _rail_end_post_ext_mesh():
    """Skirt under the terminal/final post at the exposed tip of a rail run (local x=10 cm)."""
    mesh = gltf_writer.Mesh()
    steel = mesh.part("railsteel")
    box(steel, (RAIL_END_POST_X * 100.0, 0.0, -50.0), (11.0, 11.0, 100.0))
    return mesh


def _rail_turned_down_nose(steel, shift_cm=0.0):
    """The turned-down W-beam end shoe, with local +X pointing into the panel run.

    Starts at the W-beam tip (x ~7 cm, z ~34..66 cm) and sweeps outward/downward along -X into
    the shoulder. `sweep` profiles are across/up cm; `shift_cm` moves the shoe along X so the
    nose-only mesh can anchor at a panel's existing baked post (10 cm behind the beam tip)."""
    sweep(
        steel,
        [
            (7.0 + shift_cm, 0.0, 50.0),
            (-8.0 + shift_cm, 0.0, 50.0),
            (-30.0 + shift_cm, 0.0, 36.0),
            (-48.0 + shift_cm, 0.0, 8.0),
            (-60.0 + shift_cm, 0.0, -38.0),
        ],
        [(-3.5, -16.0), (3.5, -16.0), (3.5, 16.0), (-3.5, 16.0)],
        closed=True,
    )


def _rail_terminal_mesh():
    """A final post with a turned-down W-beam end terminal at a run's free beam tip.

    Local +X points into the panel run, so the terminal nose sweeps outward along -X and
    buries itself below the shoulder, closing the open beam tip in a rounded/tapered end."""
    mesh = gltf_writer.Mesh()
    steel = mesh.part("railsteel")
    # Final post, matching the scan's 11 cm square section and 72 cm height above beam origin.
    box(steel, (RAIL_END_POST_X * 100.0, 0.0, 36.0), (11.0, 11.0, 72.0))
    _rail_turned_down_nose(steel)
    return mesh


def _rail_terminal_nose_mesh():
    """Turned-down end shoe for a run's far end, anchored to the panel's existing baked post.

    Local +X points into the run and the origin sits at the baked post (RAIL_POST_X along the
    boundary panel): the shoe starts 3 cm outward of that post and sweeps to 70 cm outward,
    matching the free-tip terminal without adding a second post."""
    mesh = gltf_writer.Mesh()
    steel = mesh.part("railsteel")
    _rail_turned_down_nose(steel, shift_cm=-RAIL_END_POST_X * 100.0)
    return mesh


_GUARDRAIL_FBX_CACHE = {}
_GUARDRAIL_FBX_REL = (
    "coast/modular_metal_guardrail_kit/mesh/Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx"
)


def _guardrail_fbx_candidates():
    """Candidate paths for the scanned Megascans guardrail FBX (OC_FAB_PREP, then SRC-relative)."""
    out = []
    fab_prep = os.environ.get("OC_FAB_PREP", "")
    if fab_prep:
        out.append(os.path.join(fab_prep, _GUARDRAIL_FBX_REL))
    out.append(os.path.join(os.path.dirname(os.path.dirname(SRC)), "fab_prep", _GUARDRAIL_FBX_REL))
    return out


def _load_guardrail_fbx_corners(geom_substr="xb1icckdw_00_LOD0", allow_fallback=False):
    """Load triangulated (pos_cm, norm, uv) corners from the local Megascans guardrail FBX.

    Raises FileNotFoundError (or ValueError for a bad FBX header) naming the missing path unless
    `allow_fallback` is True, in which case it warns on stderr and returns None.
    """
    candidates = _guardrail_fbx_candidates()
    fbx_path = next((p for p in candidates if p and os.path.isfile(p)), None)
    if fbx_path is None:
        msg = (
            f"Scanned guardrail FBX not found (checked: {', '.join(candidates)}). "
            "Set OC_FAB_PREP or pass --allow-guardrail-fallback to use the crude sweep mesh."
        )
        if not allow_fallback:
            raise FileNotFoundError(msg)
        print(f"WARNING: {msg}", file=sys.stderr, flush=True)
        return None
    cache_key = (fbx_path, geom_substr)
    if cache_key in _GUARDRAIL_FBX_CACHE:
        return _GUARDRAIL_FBX_CACHE[cache_key]

    import struct
    import zlib

    with open(fbx_path, "rb") as f:
        data = f.read()
    if data[:20] != b"Kaydara FBX Binary  ":
        msg = (
            f"Invalid binary FBX header in {fbx_path}. "
            "Pass --allow-guardrail-fallback to use the crude sweep mesh."
        )
        if not allow_fallback:
            raise ValueError(msg)
        print(f"WARNING: {msg}", file=sys.stderr, flush=True)
        return None
    ver = struct.unpack_from("<I", data, 23)[0]

    def read_node(pos):
        if ver >= 7500:
            end_off, num_props, _ = struct.unpack_from("<QQQ", data, pos)
            pos += 24
        else:
            end_off, num_props, _ = struct.unpack_from("<III", data, pos)
            pos += 12
        if end_off == 0:
            return None, pos
        nl = data[pos]
        pos += 1
        name = data[pos : pos + nl].decode("utf-8", errors="replace")
        pos += nl
        props = []
        for _ in range(num_props):
            t = chr(data[pos])
            pos += 1
            if t == "Y":
                v = struct.unpack_from("<h", data, pos)[0]
                pos += 2
            elif t == "C":
                v = data[pos] != 0
                pos += 1
            elif t == "I":
                v = struct.unpack_from("<i", data, pos)[0]
                pos += 4
            elif t == "F":
                v = struct.unpack_from("<f", data, pos)[0]
                pos += 4
            elif t == "D":
                v = struct.unpack_from("<d", data, pos)[0]
                pos += 8
            elif t == "L":
                v = struct.unpack_from("<q", data, pos)[0]
                pos += 8
            elif t in ("S", "R"):
                n = struct.unpack_from("<I", data, pos)[0]
                pos += 4
                v = data[pos : pos + n]
                if t == "S":
                    v = v.decode("utf-8", errors="replace")
                pos += n
            elif t in ("f", "d", "l", "i", "b"):
                arr_len, enc, comp_len = struct.unpack_from("<III", data, pos)
                pos += 12
                raw = data[pos : pos + comp_len]
                pos += comp_len
                if enc == 1:
                    raw = zlib.decompress(raw)
                v = (t, arr_len, raw)
            else:
                raise ValueError(f"unsupported FBX property type {t!r}")
            props.append(v)
        children = []
        while pos < end_off:
            child, pos = read_node(pos)
            if child is None:
                break
            children.append(child)
        return (name, props, children), end_off

    pos = 27
    corners = None
    while pos < len(data):
        node, pos = read_node(pos)
        if node is None:
            break
        if node[0] != "Objects":
            continue
        for c in node[2]:
            if c[0] != "Geometry" or geom_substr not in str(c[1][1]):
                continue
            gp = {x[0]: x for x in c[2]}
            vt, vc, vb = gp["Vertices"][1][0]
            verts = struct.unpack(f"<{vc}{vt}", vb)
            it, ic, ib = gp["PolygonVertexIndex"][1][0]
            raw_idx = struct.unpack(f"<{ic}{it}", ib)
            nn = {x[0]: x for x in gp["LayerElementNormal"][2]}
            nt, nc, nb = nn["Normals"][1][0]
            norms = struct.unpack(f"<{nc}{nt}", nb)
            un = {x[0]: x for x in gp["LayerElementUV"][2]}
            ut, uc, ub = un["UV"][1][0]
            uvs = struct.unpack(f"<{uc}{ut}", ub)
            uit, uic, uib = un["UVIndex"][1][0]
            uv_idx = struct.unpack(f"<{uic}{uit}", uib)
            # FBX Y-up RH (x, y_up, z_front) -> UE Z-up LH (x, z_front, y_up).
            # V is flipped for glTF's top-left origin so textures match UE's FBX import.
            corners = []
            for k, ri in enumerate(raw_idx):
                vi = ~ri if ri < 0 else ri
                ui = uv_idx[k]
                corners.append(
                    (
                        (verts[3 * vi], verts[3 * vi + 2], verts[3 * vi + 1]),
                        (norms[3 * k], norms[3 * k + 2], norms[3 * k + 1]),
                        (uvs[2 * ui], 1.0 - uvs[2 * ui + 1]),
                    )
                )
            break
    _GUARDRAIL_FBX_CACHE[cache_key] = corners
    return corners


def _rail_bent_panel_mesh(theta_deg, allow_fallback=False):
    """Curved W-beam guardrail panel matching xb1icckdw_LOD0_TIER1_000's local frame.

    Deforms the real scanned FBX geometry along the circular arc (keeping exact W-beam profile,
    bolts, post shape, UVs and normals). Raises if the FBX is missing unless `allow_fallback` is
    True, in which case it falls back to a sweep matched to the scan's measured bounds (beam
    z=30.7..65.7 cm, y=-0.5..5.6 cm, post 9x9 cm).
    """
    mesh = gltf_writer.Mesh()
    part = mesh.part("railsteel")
    base_chord = rail_plan.bent_base_chord(theta_deg)
    rad = math.radians(theta_deg)
    panel_l = rail_plan.RAIL_PANEL_LEN
    anchor_x = rail_plan.RAIL_ANCHOR_START_X
    use_arc = abs(rad) >= 1e-6
    if use_arc:
        radius = panel_l / rad  # signed: >0 bows toward -Y
        cx = anchor_x + base_chord * 0.5
        cy = radius * math.cos(rad * 0.5)
        a0 = -math.pi * 0.5 - rad * 0.5

    corners = _load_guardrail_fbx_corners(allow_fallback=allow_fallback)
    if corners is not None:
        cache = {}

        def add_corner(p, n, uv):
            x, y, z = p
            nx, ny, nz = n
            if use_arc:
                u = (x / 100.0 - anchor_x) / panel_l
                y_m = y / 100.0
                ang = a0 + rad * u
                ca, sa = math.cos(ang), math.sin(ang)
                px = cx + radius * ca - y_m * ca
                py = cy + radius * sa - y_m * sa
                rot = (u - 0.5) * rad
                cr, sr = math.cos(rot), math.sin(rot)
                bp = (px * 100.0, py * 100.0, z)
                bn = (nx * cr - ny * sr, nx * sr + ny * cr, nz)
            else:
                bp, bn = p, n
            key = (
                round(bp[0], 3),
                round(bp[1], 3),
                round(bp[2], 3),
                round(bn[0], 3),
                round(bn[1], 3),
                round(bn[2], 3),
                round(uv[0], 4),
                round(uv[1], 4),
            )
            idx = cache.get(key)
            if idx is None:
                idx = part.vertex(bp, bn, uv)
                cache[key] = idx
            return idx

        for i in range(0, len(corners), 3):
            a = add_corner(*corners[i])
            b = add_corner(*corners[i + 1])
            c = add_corner(*corners[i + 2])
            # Flip winding once for RH FBX -> LH UE (gltf_writer flips back to RH glTF).
            part.triangle(a, c, b)
        return mesh

    # Fallback sweep matched to the measured xb1icckdw_00_LOD0 bounds.
    steps = max(10, math.ceil(abs(theta_deg) / 2.0))
    arc_pts = []
    if not use_arc:
        for i in range(steps + 1):
            t = i / steps
            arc_pts.append(
                (
                    (
                        rail_plan.RAIL_BEAM_START_X
                        + (rail_plan.RAIL_BEAM_END_X - rail_plan.RAIL_BEAM_START_X) * t
                    )
                    * 100.0,
                    2.53,
                    48.18,
                )
            )
    else:
        u0 = (rail_plan.RAIL_BEAM_START_X - anchor_x) / panel_l
        u1 = (rail_plan.RAIL_BEAM_END_X - anchor_x) / panel_l
        for i in range(steps + 1):
            u = u0 + (u1 - u0) * (i / steps)
            ang = a0 + rad * u
            ca, sa = math.cos(ang), math.sin(ang)
            y_m = 0.0253
            arc_pts.append(
                (
                    (cx + radius * ca - y_m * ca) * 100.0,
                    (cy + radius * sa - y_m * sa) * 100.0,
                    48.18,
                )
            )
    profile = [
        (-3.05, -17.47),
        (0.5, -17.47),
        (3.05, -10.5),
        (0.8, -3.5),
        (0.8, 3.5),
        (3.05, 10.5),
        (0.5, 17.47),
        (-3.05, 17.47),
    ]
    sweep(part, arc_pts, profile, closed=True)
    post_x_cm = rail_plan.RAIL_POST_X * 100.0
    post_y_cm = -0.45
    if use_arc:
        u_post = (3.4483 - anchor_x) / panel_l
        ang = a0 + rad * u_post
        ca, sa = math.cos(ang), math.sin(ang)
        y_m = -0.0045
        post_x_cm = (cx + radius * ca - y_m * ca) * 100.0
        post_y_cm = (cy + radius * sa - y_m * sa) * 100.0
    box(part, (post_x_cm, post_y_cm, 35.93), (9.0, 9.0, 72.6))
    return mesh


def pch_coast(out, g, bio, road, rng, taken, allow_guardrail_fallback=False):
    """Dresses Harbour Isle's outer coastal road (outside the Chicago Lakefront section) like
    California State Route 1 / Big Sur: seamless photoscanned 4K Megascans W-beam guardrails
    along seaward bluffs, dark volcanic/granite rock-cut cliffs & coastal boulders along the
    inland bluff face, stone turnout overlook walls at high headlands, and Highway 1 signs."""
    out.group("PCHCoast", cull=55000)
    ms_rails = (
        f"{MS}/coast/modular_metal_guardrail_kit/xb1icckdw_LOD0_TIER1_000",
        f"{MS}/coast/modular_metal_guardrail_kit/xb1icckdw_LOD0_TIER1_002",
    )
    ms_dolerite = ms("coast", "large_nordic_coastal_cliff")
    ms_granite = ms("coast", "granite_cliff_rivav")
    ms_boulder = ms("coast", "nordic_beach_boulder_venjcjyqx")
    has_turnout = _copy_harbour_kit(out, "pch_turnout_wall", None)
    has_sign = _copy_harbour_kit(out, "pch_route_sign", None)
    out.gltf("pch_rail_post_ext", _rail_post_ext_mesh())
    out.gltf("pch_rail_end_post_ext", _rail_end_post_ext_mesh())
    out.gltf("pch_rail_terminal", _rail_terminal_mesh())
    out.gltf("pch_rail_terminal_nose", _rail_terminal_nose_mesh())
    # Walk the Grand Tour (covers both SW Big Sur peninsula and SE coastal bluffs) rather than
    # only the short harbour loop, keeping guardrails strictly on coastal/temperate cliff stretches.
    line = road.line
    n = len(line)
    hx, hy = bio.world["landmarks"]["harbour"]
    rails, turnouts, signs, cuts, boulders = 0, 0, 0, 0, 0

    # 1. Deterministic station pre-pass: record every candidate's geometry and validity reason
    # without touching rng (the scenery loop below keeps its exact rng call order).
    stations = []
    for k in range(30, n - 30, 3):
        px, py, pz = float(line[k, 0]), float(line[k, 1]), float(line[k, 2])
        st = {"k": k, "px": px, "py": py, "pz": pz, "hard": None, "soft": False}
        # Stay outside the Chicago Lakefront bay/trail zone and off snowy/alpine mountain passes
        if math.hypot(px - hx, py - hy) < 1550.0:
            st["hard"] = "harbour"
            stations.append(st)
            continue
        if str(bio.best(px, py)) not in ("meadow", "forest", "heath"):
            st["hard"] = "biome"
            stations.append(st)
            continue
        if pz < 5.5:
            st["hard"] = "low"
            stations.append(st)
            continue
        if float(g.at(g.inland, px, py)) > 135.0:
            st["hard"] = "inland"
            stations.append(st)
            continue
        tx = float(line[min(k + 3, n - 1), 0] - line[max(k - 3, 0), 0])
        ty = float(line[min(k + 3, n - 1), 1] - line[max(k - 3, 0), 1])
        norm_t = math.hypot(tx, ty) or 1.0
        nx, ny = -ty / norm_t, tx / norm_t
        yaw = math.degrees(math.atan2(ty, tx))
        # Determine which side faces the ocean (lower inland distance)
        in_pos = float(g.at(g.inland, px + nx * 16.0, py + ny * 16.0))
        in_neg = float(g.at(g.inland, px - nx * 16.0, py - ny * 16.0))
        sea_side = 1.0 if in_pos < in_neg else -1.0
        gx, gy = px + nx * sea_side * RAIL_OUT, py + ny * sea_side * RAIL_OUT
        gz = float(g.z(gx, gy))
        dz = float(line[min(k + 3, n - 1), 2] - line[max(k - 3, 0), 2])
        st.update(
            tx=tx,
            ty=ty,
            norm_t=norm_t,
            nx=nx,
            ny=ny,
            yaw=yaw,
            sea_side=sea_side,
            gx=gx,
            gy=gy,
            gz=gz,
            road_pitch=math.degrees(math.atan2(dz, norm_t)),
        )
        if gz < 4.0:
            st["hard"] = "ground"
            stations.append(st)
            continue
        # Soft clearance uses only the built route lines; the legacy all-edges test is kept
        # solely to keep existing cliffs/boulders/signs (and turnouts) on their old positions.
        st["soft"] = bool(float(road.dist_route(gx, gy)) < RAIL_OUT - 0.6)
        st["legacy_soft"] = bool(float(road.dist(gx, gy)) < RAIL_OUT - 0.6)
        stations.append(st)

    # 2. Turnouts in a deterministic pass (same conditions as before, no rng).
    turnout_by_k = {}
    turnout_spots = []
    if has_turnout:
        for st in stations:
            if st["hard"] is not None or st.get("legacy_soft"):
                continue
            px, py, pz = st["px"], st["py"], st["pz"]
            if pz <= 9.0 or len(turnout_spots) >= 12:
                continue
            if any(math.hypot(px - ox, py - oy) < 450.0 for ox, oy in turnout_spots):
                continue
            nx, ny, sea_side, yaw = st["nx"], st["ny"], st["sea_side"], st["yaw"]
            tx2, ty2 = px + nx * sea_side * 8.6, py + ny * sea_side * 8.6
            tz2 = float(g.z(tx2, ty2))
            if tz2 > 7.5 and float(road.dist(tx2, ty2)) > 7.6:
                st = dict(st, tx2=tx2, ty2=ty2, tz2=tz2)
                turnout_by_k[st["k"]] = st
                turnout_spots.append((px, py))
    # Exclude the full 12 m band around every turnout from the rail plan.
    for st in stations:
        if st["hard"] is None and any(
            math.hypot(st["px"] - ox, st["py"] - oy) < 12.0 for ox, oy in turnout_spots
        ):
            st["hard"] = "turnout"

    # 3. Plan continuous runs: bridge short soft-only holes, never hard failures, drop <4 panels.
    runs = rail_plan.plan_rail_runs(stations)
    by_k = {st["k"]: st for st in stations}

    def _extend_budget(edge_st, neighbor_k, side):
        """Allow <= RAIL_MAX_EXTEND_M extension only into gentle inland overshoot (never across
        turnouts, junctions, low roads, ground drops, biome changes or shoulder flips)."""
        nb = by_k.get(neighbor_k)
        if nb is None:
            return 0.0
        if nb.get("hard") in ("turnout", "ground", "low", "biome", "harbour"):
            return 0.0
        if (
            nb.get("hard") is None
            and nb.get("sea_side") is not None
            and (nb["sea_side"] > 0) != (side > 0)
        ):
            return 0.0
        return RAIL_MAX_EXTEND_M

    planned_runs = []
    for run in runs:
        side = run[0].get("sea_side", 1.0)
        ext_s = _extend_budget(run[0], run[0]["k"] - 3, side)
        ext_e = _extend_budget(run[-1], run[-1]["k"] + 3, side)
        planned = rail_plan.plan_panel_run(
            run, allow_extend_start_m=ext_s, allow_extend_end_m=ext_e
        )
        if planned is not None:
            planned_runs.append(planned)

    # Emit bent panel glTF meshes only for the bend buckets actually used by this build.
    bent_meshes = {}
    for planned in planned_runs:
        for panel in planned["panels"]:
            key = panel["mesh"]
            if key is not None and key not in bent_meshes:
                bent_meshes[key] = panel["theta_local"]
                out.gltf(
                    key,
                    _rail_bent_panel_mesh(
                        panel["theta_local"], allow_fallback=allow_guardrail_fallback
                    ),
                )

    # 4. Emit joint-fitted guardrail panels in run order (deterministic; straight panels alternate
    # the two Megascans kit meshes, tight bends use quantized bent meshes). Each panel fits
    # exactly between shared joints within +/-3% scale, using positive scale with yaw+180 and
    # flipped pitch so the W-beam faces roadward and posts sit seaward (negative-scale HISM
    # instances render pure black in -game/packaged builds). Both exposed ends get terminals
    # matching the boundary panel's exact local axes, scale and bend.
    rail_pts, terminals = [], 0
    for planned in planned_runs:
        for panel in planned["panels"]:
            mesh_key = (
                panel["mesh"] if panel["mesh"] is not None else ms_rails[rails % len(ms_rails)]
            )
            out.add(
                "PCHCoast",
                mesh_key,
                panel["x"],
                panel["y"],
                panel["z"],
                panel["yaw"],
                (panel["sx"], panel["sy"], panel["sz"]),
                panel["pitch"],
                0.0,
                mark=(200, 210, 220),
            )
            rails += 1
            ax, _, _ = rail_plan.panel_axes(panel)
            for s in np.linspace(0.0, panel["chord"], 8):
                rail_pts.append((panel["x"] + ax[0] * s, panel["y"] + ax[1] * s))
            # Extend the baked post down to the shoulder ground wherever terrain falls away.
            # Shift origin so the skirt box at local (RAIL_POST_X, 0, -50) sits directly under
            # panel_post_world(panel), matching both straight and bent panels at any scale.
            post_pt = rail_plan.panel_post_world(panel)
            post_gz = float(g.z(post_pt[0], post_pt[1]))
            drop = post_pt[2] - post_gz
            if drop > RAIL_POST_MIN_DROP:
                cos_p = max(math.cos(math.radians(panel["pitch"])), 0.2)
                ext = (drop + RAIL_POST_EMBED) / cos_p
                out.add(
                    "PCHCoast",
                    "pch_rail_post_ext",
                    post_pt[0] - ax[0] * RAIL_POST_X,
                    post_pt[1] - ax[1] * RAIL_POST_X,
                    post_pt[2] - ax[2] * RAIL_POST_X,
                    panel["yaw"],
                    (1.0, 1.0, ext),
                    panel["pitch"],
                    0.0,
                )
        # Both ends from each boundary panel's local orientation, scale and bend.
        ends = rail_plan.planned_terminal_placements(planned)
        for end in ("tip", "far"):
            place = ends[end]
            mesh_name = "pch_rail_terminal" if end == "tip" else "pch_rail_terminal_nose"
            out.add(
                "PCHCoast",
                mesh_name,
                place["x"],
                place["y"],
                place["z"],
                place["yaw"],
                1.0,
                place["pitch"],
                0.0,
            )
            terminals += 1
            if not place["has_post"]:
                continue  # far end already has the panel's baked post + post skirt
            rail_yaw = place["yaw"]
            rail_pitch = place["pitch"]
            ux, uy = math.cos(math.radians(rail_yaw)), math.sin(math.radians(rail_yaw))
            post_gz = float(
                g.z(place["x"] + ux * RAIL_END_POST_X, place["y"] + uy * RAIL_END_POST_X)
            )
            top_z = place["z"] + math.sin(math.radians(rail_pitch)) * RAIL_END_POST_X
            drop = top_z - post_gz
            if drop > RAIL_POST_MIN_DROP:
                cos_p = max(math.cos(math.radians(rail_pitch)), 0.2)
                ext = (drop + RAIL_POST_EMBED) / cos_p
                out.add(
                    "PCHCoast",
                    "pch_rail_end_post_ext",
                    place["x"],
                    place["y"],
                    place["z"],
                    rail_yaw,
                    (1.0, 1.0, ext),
                    rail_pitch,
                    0.0,
                )

    # Close-up review views of both terminal orientations, from actual run endpoints.
    closeup_planned = next(
        (p for p in planned_runs if 20 <= len(p["panels"]) <= 120), None
    ) or next((p for p in planned_runs if len(p["panels"]) >= 4), None)
    if closeup_planned:
        ends = rail_plan.planned_terminal_placements(closeup_planned)
        for name, end in (
            ("feat_coast_rail_terminal_tip", "tip"),
            ("feat_coast_rail_terminal_far", "far"),
        ):
            place = ends[end]
            st = place["station"]
            yaw = math.radians(place["yaw"])
            out_x, out_y = -math.cos(yaw), -math.sin(yaw)  # away from the run
            rw_x, rw_y = -st["nx"] * st["sea_side"], -st["ny"] * st["sea_side"]
            ex = place["x"] + out_x * 2.4 + rw_x * 2.8
            ey = place["y"] + out_y * 2.4 + rw_y * 2.8
            ez = max(float(g.z(ex, ey)), float(st["pz"]) - 0.2) + 1.5
            tx = place["x"] + out_x * 0.25 + rw_x * 0.15
            ty = place["y"] + out_y * 0.25 + rw_y * 0.15
            tz = place["z"] + 0.42
            out.views.append(
                [
                    name,
                    [round(ex, 3), round(ey, 3), round(ez, 3)],
                    [round(tx, 3), round(ty, 3), round(tz, 3)],
                ]
            )

    # Review views (rider's eye + side) for steepest crest, steepest dip, tightest bend & long run,
    # plus a close side view of a straight-to-bent transition seam.
    crest_pt, dip_pt, bend_pt, long_pt, trans_pt = None, None, None, None, None
    for planned in planned_runs:
        panels = planned["panels"]
        if len(panels) < 2:
            continue
        sign = panels[0]["sign"]
        for i in range(len(panels) - 1):
            p0, p1 = (panels[i], panels[i + 1]) if sign > 0 else (panels[i + 1], panels[i])
            # Convert panel pitch back to route-forward pitch (with PANEL_Y_SCALE=+1, sign>0
            # panels point backward along the route so their stored pitch is negated).
            pitch_sign = -sign * p0.get("sy", rail_plan.PANEL_Y_SCALE)
            dpitch = ((p1["pitch"] - p0["pitch"]) * pitch_sign + 180.0) % 360.0 - 180.0
            dyaw = abs((p1["yaw"] - p0["yaw"] + 180.0) % 360.0 - 180.0)
            cand = (p0, p1)
            if crest_pt is None or dpitch < crest_pt[0]:
                crest_pt = (dpitch, cand)
            if dip_pt is None or dpitch > dip_pt[0]:
                dip_pt = (dpitch, cand)
            if bend_pt is None or dyaw > bend_pt[0]:
                bend_pt = (dyaw, cand)
            if (p0["mesh"] is None) != (p1["mesh"] is None):
                bent_p = p1 if p1["mesh"] is not None else p0
                bend_abs = abs(bent_p["theta_local"])
                if trans_pt is None or bend_abs > trans_pt[0]:
                    trans_pt = (bend_abs, cand)
    if planned_runs:
        longest = max(planned_runs, key=lambda pl: len(pl["panels"]))
        mid = len(longest["panels"]) // 2
        long_pt = (
            longest["panels"][mid],
            longest["panels"][min(mid + 1, len(longest["panels"]) - 1)],
        )
    for label, pair in (
        ("crest", crest_pt[1] if crest_pt else None),
        ("dip", dip_pt[1] if dip_pt else None),
        ("bend", bend_pt[1] if bend_pt else None),
        ("long", long_pt),
    ):
        if not pair:
            continue
        p0, p1 = pair
        _, ay, _ = rail_plan.panel_axes(p0)
        sy = p0.get("sy", rail_plan.PANEL_Y_SCALE)
        # Roadward unit normal (sy * +ay always points roadward, regardless of traversal sign).
        rw_x, rw_y = sy * ay[0], sy * ay[1]
        a0_s = rail_plan.panel_anchor_start_world(p0)
        a0_e = rail_plan.panel_anchor_end_world(p0)
        a1_s = rail_plan.panel_anchor_start_world(p1)
        a1_e = rail_plan.panel_anchor_end_world(p1)
        # Shared joint between p0 and p1 regardless of whether panels traverse forward or backward.
        jx, jy, jz = (
            a0_e
            if min(math.dist(a0_e, a1_s), math.dist(a0_e, a1_e))
            <= min(math.dist(a0_s, a1_s), math.dist(a0_s, a1_e))
            else a0_s
        )
        c0 = tuple(0.5 * (a0_s[k] + a0_e[k]) for k in range(3))
        c1 = tuple(0.5 * (a1_s[k] + a1_e[k]) for k in range(3))
        fd = math.hypot(c1[0] - c0[0], c1[1] - c0[1]) or 1.0
        fw_x, fw_y = (c1[0] - c0[0]) / fd, (c1[1] - c0[1]) / fd
        # Rider's eye height (~1.55 m above road) ~10 m back along the lane, looking past the joint.
        rex = jx + rw_x * 2.4 - fw_x * 10.0
        rey = jy + rw_y * 2.4 - fw_y * 10.0
        rez = max(float(g.z(rex, rey)), jz + 0.12) + 1.55
        out.views.append(
            [
                f"feat_coast_rail_{label}_rider",
                [round(rex, 3), round(rey, 3), round(rez, 3)],
                [round(jx + fw_x * 3.0, 3), round(jy + fw_y * 3.0, 3), round(jz + 0.45, 3)],
            ]
        )
        # Side view ~7 m roadward, perpendicular to the rail, level with the W-beam top.
        sex = jx + rw_x * 7.0
        sey = jy + rw_y * 7.0
        sez = max(float(g.z(sex, sey)), jz + 0.12) + 0.85
        out.views.append(
            [
                f"feat_coast_rail_{label}_side",
                [round(sex, 3), round(sey, 3), round(sez, 3)],
                [round(jx, 3), round(jy, 3), round(jz + 0.45, 3)],
            ]
        )
    if trans_pt:
        p0, p1 = trans_pt[1]
        _, ay, _ = rail_plan.panel_axes(p0)
        sy = p0.get("sy", rail_plan.PANEL_Y_SCALE)
        rw_x, rw_y = sy * ay[0], sy * ay[1]
        a0_s = rail_plan.panel_anchor_start_world(p0)
        a0_e = rail_plan.panel_anchor_end_world(p0)
        a1_s = rail_plan.panel_anchor_start_world(p1)
        a1_e = rail_plan.panel_anchor_end_world(p1)
        jx, jy, jz = (
            a0_e
            if min(math.dist(a0_e, a1_s), math.dist(a0_e, a1_e))
            <= min(math.dist(a0_s, a1_s), math.dist(a0_s, a1_e))
            else a0_s
        )
        sex = jx + rw_x * 4.2
        sey = jy + rw_y * 4.2
        sez = max(float(g.z(sex, sey)), jz + 0.12) + 0.62
        out.views.append(
            [
                "feat_coast_rail_transition_side",
                [round(sex, 3), round(sey, 3), round(sez, 3)],
                [round(jx, 3), round(jy, 3), round(jz + 0.48, 3)],
            ]
        )

    # Keep later boulders, cliff slabs and roadside props clear of the rail corridor.
    road.rail_tree = cKDTree(np.asarray(rail_pts, dtype=float)) if rail_pts else None

    # 5. Scenery loop: turnouts, rock cuts, boulders and signs keep the original rng call order.
    sign_spots = []
    cut_spots = []
    pch_view_added = False
    for st in stations:
        k = st["k"]
        if st["hard"] not in (None, "turnout") or st.get("legacy_soft"):
            continue
        px, py, pz = st["px"], st["py"], st["pz"]
        tx, ty, norm_t = st["tx"], st["ty"], st["norm_t"]
        nx, ny, sea_side, yaw = st["nx"], st["ny"], st["sea_side"], st["yaw"]
        # High headland scenic turnout parapet wall + overlook bench every ~450 m (G6 Big Sur).
        if k in turnout_by_k:
            ts = turnout_by_k[k]
            tx2, ty2, tz2 = ts["tx2"], ts["ty2"], ts["tz2"]
            tyaw = yaw + (0.0 if sea_side < 0 else 180.0)
            out.add(
                "PCHCoast",
                "pch_turnout_wall",
                tx2,
                ty2,
                tz2 - 0.10,
                tyaw,
                mark=(210, 195, 165),
            )
            # Scenic pullout bench + bin tucked inside the turnout wall facing the ocean,
            # flanked by Coast_Dunes weathered wooden coastal overlook fences.
            utx, uty = tx / norm_t, ty / norm_t
            bx2 = px + nx * sea_side * 7.4 + utx * 1.4
            by2 = py + ny * sea_side * 7.4 + uty * 1.4
            bz2 = float(g.z(bx2, by2))
            if bz2 > 7.0 and float(road.dist(bx2, by2)) > 6.6:
                out.add("PCHCoast", f"{EURO_PROPS}/SM_TP2_Bench", bx2, by2, bz2 - 0.02, tyaw, 1.0)
                rx2 = bx2 - utx * 2.2
                ry2 = by2 - uty * 2.2
                rz2 = float(g.z(rx2, ry2))
                if rz2 > 7.0:
                    out.add(
                        "PCHCoast",
                        f"{EURO_PROPS}/SM_TP2_Trashcan",
                        rx2,
                        ry2,
                        rz2 - 0.02,
                        tyaw,
                        1.0,
                    )
            for f_off in (-5.6, -2.2, 2.2, 5.6):
                fx2 = tx2 + utx * f_off
                fy2 = ty2 + uty * f_off
                fz2 = float(g.z(fx2, fy2))
                if fz2 > 7.0 and float(road.dist(fx2, fy2)) > 7.2:
                    out.add(
                        "PCHCoast",
                        f"{COAST_FENCES}/SM_wooden_fence_A",
                        fx2,
                        fy2,
                        fz2 - 0.06,
                        yaw,
                        1.0,
                    )
            # Wave 5: sun-bleached Coast_Dunes driftwood logs along coastal turnout edges.
            for d_off in (-7.5, 7.5):
                dx2 = tx2 + utx * d_off
                dy2 = ty2 + uty * d_off
                dz2 = float(g.z(dx2, dy2))
                if dz2 > 5.0 and float(road.dist(dx2, dy2)) > 8.0:
                    dw = f"{COAST_DETAILS}/SM_beach_driftwood_0{int(rng.integers(1, 7))}"
                    out.add(
                        "PCHCoast",
                        dw,
                        dx2,
                        dy2,
                        dz2 + 0.04,
                        yaw + float(rng.uniform(-35.0, 35.0)),
                        float(rng.uniform(0.85, 1.25)),
                    )
            taken.append((tx2, ty2, 5.5))
            turnouts += 1
            if not pch_view_added:
                eye_k = max(0, k - 26)
                ex, ey, ez = line[eye_k]
                out.views.append(
                    [
                        "feat_pch_coast",
                        [float(ex), float(ey), float(ez) + 1.8],
                        [px + nx * sea_side * 12.0, py + ny * sea_side * 12.0, pz + 0.5],
                    ]
                )
                pch_view_added = True
            if turnouts == 1:
                eye_k = max(0, k - 20)
                ex, ey, ez = line[eye_k]
                out.views.append(
                    [
                        "feat_coast_rails_turnout",
                        [float(ex), float(ey), float(ez) + 1.65],
                        [round(tx2, 3), round(ty2, 3), round(tz2 + 0.75, 3)],
                    ]
                )
            continue
        # Inland Big Sur rock-cut cliffs: only embed 1-sided cliff slabs into genuinely steep
        # high banks (slope > 0.35, rise > 3.5 m) so their backs are 100% buried in the earth.
        if k % 15 == 0 and not any(math.hypot(px - cx, py - cy) < 18.0 for cx, cy in cut_spots):
            ix, iy = px - nx * sea_side * 13.0, py - ny * sea_side * 13.0
            iz = float(g.z(ix, iy))
            islope = float(g.at(g.slope, ix, iy))
            if iz > pz + 3.5 and islope > 0.35 and float(road.dist(ix, iy)) > 9.5:
                if rng.random() < 0.32 and iz > pz + 5.5 and float(road.dist(ix, iy)) > 12.0:
                    # Massive cracked granite Big Sur rock cut buried deep into the steep wall
                    sc = float(rng.uniform(0.65, 1.0))
                    out.add(
                        "Cliffs",
                        ms_granite,
                        ix - nx * sea_side * 6.5,
                        iy - ny * sea_side * 6.5,
                        iz - 3.0,
                        yaw + (90.0 if sea_side > 0 else -90.0) + rng.uniform(-12, 12),
                        sc,
                        rng.uniform(-3, 3),
                        rng.uniform(-3, 3),
                        mark=(120, 115, 110),
                    )
                else:
                    # Dark volcanic dolerite cliff slab buried into steep roadside cut
                    sc = float(rng.uniform(1.3, 2.0))
                    out.add(
                        "Cliffs",
                        ms_dolerite,
                        ix - nx * sea_side * 2.0,
                        iy - ny * sea_side * 2.0,
                        iz - 1.8,
                        yaw + (0.0 if sea_side > 0 else 180.0) + rng.uniform(-10, 10),
                        sc,
                        rng.uniform(-4, 4),
                        rng.uniform(-4, 4),
                        mark=(95, 92, 90),
                    )
                cut_spots.append((px, py))
                cuts += 1
        # Dark angular coastal boulders tucked along the inland ditch & seaward shoulder
        if k % 21 == 0:
            bx, by = (
                px - nx * sea_side * rng.uniform(5.8, 9.0),
                py - ny * sea_side * rng.uniform(5.8, 9.0),
            )
            bz = float(g.z(bx, by))
            if bz > 4.0 and float(road.dist(bx, by)) > 5.0:
                # Draw the pose first so rejected boulders keep later scenery's rng sequence.
                b_yaw = rng.uniform(0, 360)
                b_sc = float(rng.uniform(0.55, 1.25))
                b_pitch, b_roll = rng.uniform(-6, 6), rng.uniform(-6, 6)
                b_rad = 5.15 * b_sc * 0.5  # nordic_beach_boulder's 5.15 m longest side
                if float(road.rail_dist(bx, by)) > b_rad + RAIL_CLEAR_PAD:
                    out.add(
                        "PCHCoast",
                        ms_boulder,
                        bx,
                        by,
                        bz - 0.35,
                        b_yaw,
                        b_sc,
                        b_pitch,
                        b_roll,
                        mark=(110, 110, 115),
                    )
                    boulders += 1
        # California State Route 1 scenic highway shield sign on the inland shoulder
        if (
            has_sign
            and len(sign_spots) < 12
            and not any(math.hypot(px - sx, py - sy) < 950.0 for sx, sy in sign_spots)
        ):
            sx, sy = px - nx * sea_side * 4.6, py - ny * sea_side * 4.6
            sz = float(g.z(sx, sy))
            if sz > 5.0 and float(road.dist(sx, sy)) > 3.8:
                out.add("PCHCoast", "pch_route_sign", sx, sy, sz - 0.05, yaw)
                sign_spots.append((px, py))
                signs += 1
    print(
        f"pch_coast: {rails} guardrails, {terminals} end terminals, {turnouts} turnouts, "
        f"{signs} route signs, {cuts} rock-cut cliffs, {boulders} coastal boulders",
        flush=True,
    )


def _road_mark_bike_mesh():
    """Crisp white thermoplastic cycle-path bicycle stencil centered at Y=0 with a bold forward
    directional arrow along +X, elongated 2.2x along travel (+X) so it foreshortens cleanly
    from a rider's low eye height, 2 mm thick and strictly within one 1.45 m lane."""
    mesh = gltf_writer.Mesh()
    part = mesh.part("white")
    z, t = 0.1, 0.2  # cm (2 mm thick, flush to tarmac)
    sy, ex = 72.0, 2.2  # cm scale across lane; 2.2x elongation along travel (+X)
    sx = sy * ex
    bx = -0.35
    for wy in (-0.44, 0.44):
        for i in range(16):
            a0 = 2.0 * math.pi * i / 16.0
            a1 = 2.0 * math.pi * (i + 1) / 16.0
            r = 0.25
            p0 = ((bx + r * math.sin(a0)) * sx, (wy + r * math.cos(a0)) * sy)
            p1 = ((bx + r * math.sin(a1)) * sx, (wy + r * math.cos(a1)) * sy)
            mx, my = (p0[0] + p1[0]) * 0.5, (p0[1] + p1[1]) * 0.5
            seg_l = math.hypot(p1[0] - p0[0], p1[1] - p0[1]) + 1.5
            ang = math.degrees(math.atan2(p1[1] - p0[1], p1[0] - p0[0]))
            box(part, (mx, my, z), (seg_l, 0.055 * sy, t), ang)
    # Diamond frame across Y, handlebars & saddle
    box(part, ((bx + 0.06) * sx, 0.0, z), (0.060 * sx, 0.72 * sy, t))
    box(part, ((bx + 0.28) * sx, -0.04 * sy, z), (0.060 * sx, 0.54 * sy, t))
    for sign in (1.0, -1.0):
        dx = 0.36 * sx
        dy = -sign * 0.24 * sy
        box(
            part,
            ((bx + 0.17) * sx, sign * 0.24 * sy, z),
            (math.hypot(dx, dy), 0.055 * sy, t),
            math.degrees(math.atan2(dy, dx)),
        )
    box(part, ((bx + 0.42) * sx, 0.34 * sy, z), (0.060 * sx, 0.22 * sy, t))
    box(part, ((bx + 0.36) * sx, -0.32 * sy, z), (0.070 * sx, 0.22 * sy, t))
    # Forward directional arrow (+X along travel)
    box(part, (0.72 * sx, 0.0, z), (0.76 * sx, 0.15 * sy, t))
    for sign in (1.0, -1.0):
        adx = 0.36 * sx
        ady = -sign * 0.28 * sy
        box(
            part,
            (1.06 * sx, sign * 0.16 * sy, z),
            (math.hypot(adx, ady), 0.13 * sy, t),
            math.degrees(math.atan2(ady, adx)),
        )
    return mesh


def _road_mark_stop_bar_mesh():
    """Horizontal white intersection stop bar + 5 zebra crosswalk bars, strictly inside the
    3.5 m asphalt width (edge lines at +-145 cm, bars span +-140 cm / +-129 cm)."""
    mesh = gltf_writer.Mesh()
    part = mesh.part("white")
    z, t = 0.1, 0.2  # cm
    box(part, (0.0, 0.0, z), (40.0, 280.0, t))
    for iy in (-112.0, -56.0, 0.0, 56.0, 112.0):
        box(part, (125.0, iy, z), (135.0, 34.0, t))
    return mesh


# Junction markings (27 Nov, with Gemini's review of the junction pads): a yield line of shark
# teeth across the way in at each minor road's mouth and at every roundabout entry, and the
# main road's centre line carried across in its own dashes, bend or no bend. The pads' edge lines
# are the road material's (road_network.pad_mesh), like the roads' own.
# Each junction's paint is one mesh laid on its pad's plane, 2 mm proud of the tarmac.
TEETH = (0.30, 0.45, 0.15)  # m: a tooth's base, its length towards the traffic, the gap
TEETH_IN = 0.6  # m inside the pad from the mouth: the teeth's base line
THROUGH_DASH = (3.0, 3.0)  # m painted, m gap: the roads' own dashes (climb_world), carried on
LINE_W = 0.12  # m: the roads' centre line (climb_world's stripe)
PAINT_UP = 0.004  # m over the pad's plane: pad tarmac sits at plane_z + 0, paint 4 mm proud


def _pad_z(j, x, y):
    z0, gx, gy = j["plane"]
    cx, cy = j["xyz"][0], j["xyz"][1]
    return z0 + gx * (x - cx) + gy * (y - cy) + PAINT_UP


def _flat(part, j, origin, pts):
    """A painted quad or triangle on junction `j`'s plane, from (x, y) m corners."""
    ox, oy, oz = origin
    corners = [((x - ox) * 100, (y - oy) * 100, (_pad_z(j, x, y) - oz) * 100) for x, y in pts]
    quad_uv(part, corners, [(x, y) for x, y in pts], (0, 0, 1))


def _strip(part, j, origin, line, w):
    """A painted band `w` m wide along polyline `line` ((n, 2) m) on junction `j`'s plane."""
    for q0, q1 in itertools.pairwise(line):
        d = q1 - q0
        nn = np.array([-d[1], d[0]]) / max(float(np.hypot(*d)), 1e-9) * (w / 2)
        _flat(part, j, origin, [q0 - nn, q1 - nn, q1 + nn, q0 + nn])


def _major_pair(mouths, round_):
    """The main road's two mouths, those nearest opposite (into-yaws), and how far off
    straight it runs in degrees; or None at a roundabout, where every road gives way."""
    if round_ or len(mouths) < 2:
        return None
    return min(
        (abs((mouths[a]["yaw"] - mouths[b]["yaw"]) % 360.0 - 180.0), a, b)
        for a, b in itertools.combinations(range(len(mouths)), 2)
    )


def _through_dashes(total):
    """(start, end) m of each dash of a centre line `total` m long between two mouths. Every
    road's dashes end half a gap short of its mouth (make_world_level.dash_along), so these
    start and end half a gap in: stretched a little to fit, never cut short."""
    on, off = THROUGH_DASH
    n = max(round(total / (on + off)), 1)
    k = total / (n * (on + off))
    return [((i * (on + off) + off / 2) * k, (i * (on + off) + off / 2 + on) * k) for i in range(n)]


def junction_markings(out):
    """Give-way teeth and through dashes at each asphalt junction, from routes.json's
    "junctions" (make_world_level.py)."""
    path = os.path.join(SRC, "routes.json")
    with open(path) as f:
        junctions = json.load(f).get("junctions") or {}
    out.group("JunctionMarks", cull=30000, shadows=False)
    teeth, dashes = 0, 0
    for node, j in sorted(junctions.items()):
        if j["surface"] != "asphalt":
            continue
        mouths = [m for m in j["mouths"] if m["surface"] in ("asphalt", "trail")]
        if len(mouths) < 2:
            continue
        major_ = _major_pair(mouths, j.get("round"))
        major = set(major_[1:]) if major_ else set()
        pair = major_[1:] if major_ else None
        cx, cy = j["xyz"][0], j["xyz"][1]
        origin = (cx, cy, _pad_z(j, cx, cy))
        mesh = gltf_writer.Mesh()
        # The paint greys with the road's wear, as the material's own lines do.
        part = mesh.part("line_old" if j.get("wear", 0.0) > 0.5 else "line")
        for k, m in enumerate(mouths):
            if k in major:
                continue
            # Into the junction along u; the way in is the right-hand lane, +n of travel.
            a = math.radians(m["yaw"])
            u = np.array([math.cos(a), math.sin(a)])
            n = np.array([-u[1], u[0]])
            base = np.array(m["xyz"][:2]) + u * TEETH_IN
            w, length, gap = TEETH
            y = 0.15
            while y + w <= m["half"] - 0.3:
                b0, b1 = base + n * y, base + n * (y + w)
                tip = base + n * (y + w / 2) - u * length
                _flat(part, j, origin, [b0, b1, tip])
                teeth += 1
                y += w + gap
        if pair is not None:
            ma, mb = mouths[pair[0]], mouths[pair[1]]
            ua = np.array([math.cos(math.radians(ma["yaw"])), math.sin(math.radians(ma["yaw"]))])
            ub = np.array([math.cos(math.radians(mb["yaw"])), math.sin(math.radians(mb["yaw"]))])
            p0, p1 = np.array(ma["xyz"][:2]), np.array(mb["xyz"][:2])
            chord = float(np.hypot(*(p1 - p0)))
            count = max(int(chord * 4), 8)
            line = road_network.hermite(p0, ua, p1, -ub, count)
            s = np.r_[0.0, np.cumsum(np.hypot(*np.diff(line, axis=0).T))]
            for t0, t1 in _through_dashes(float(s[-1])):
                at = np.linspace(t0, t1, max(int((t1 - t0) * 4), 2))
                seg = np.column_stack([np.interp(at, s, line[:, i]) for i in (0, 1)])
                _strip(part, j, origin, seg, LINE_W)
                dashes += 1
        if not part.indices:
            continue
        name = f"junction_marks_{node.lower()}"
        out.gltf(name, mesh)
        out.add("JunctionMarks", name, *origin)
    print(
        f"junction_markings: {teeth} give-way teeth, {dashes} through dashes",
        flush=True,
    )


def road_markings(out, g, bio, road):
    """Paints thermoplastic cycle-path bike stencils, 'SLOW' warnings ahead of sharp bends,
    horizontal white stop/crosswalk bars at bridge/junction intersections, and 1 km roadside
    distance marker posts along Harbour Isle's Lakefront Trail and Coast road."""
    out.group("RoadMarkings", cull=38000, shadows=False)
    out.gltf("road_mark_bike", _road_mark_bike_mesh())
    out.gltf("road_mark_stop_bar", _road_mark_stop_bar_mesh())
    has_bike = True
    has_slow = _copy_harbour_kit(out, "road_mark_slow", None)
    # Off (27 Nov): a full-width stop bar and zebra at a rural bridge's approach read as a
    # stray T-bar across the road (v163, Gemini at BIGSUR); junction_markings paints the yields.
    has_stop = False
    has_mile = _copy_harbour_kit(out, "road_mark_mile", None)
    if not (has_bike or has_slow or has_stop or has_mile):
        return
    line = road.hub if road.hub is not None else road.line
    n = len(line)
    hx, hy = bio.world["landmarks"]["harbour"]
    bikes, slows, stops, miles = 0, 0, 0, 0
    slow_spots = []
    stop_spots = []

    def tangent_pitch(k):
        k0, k1 = max(0, k - 3), min(n - 1, k + 3)
        tx = float(line[k1, 0] - line[k0, 0])
        ty = float(line[k1, 1] - line[k0, 1])
        tz = float(line[k1, 2] - line[k0, 2])
        ds = math.hypot(tx, ty) or 1.0
        yaw = math.degrees(math.atan2(ty, tx))
        pitch = math.degrees(math.atan2(tz, ds))
        return tx / ds, ty / ds, yaw, pitch

    # Strictly guard all pavement paintings (bike stencils, SLOW, stop bars) to asphalt only:
    # never on dirt/sand/gravel paths (mountain/heath/desert), bridges, or the Lakefront Trail.
    trail_pts = None
    trail_path = os.path.join(SRC, "trail.json")
    if os.path.exists(trail_path):
        with open(trail_path) as f:
            lamps = json.load(f).get("lamps", [])
        if lamps:
            trail_pts = cKDTree(np.array([[p[0] / 100.0, p[1] / 100.0] for p in lamps]))
    bridge_pts = None
    if road.spans:
        b_xy = [road.line[a : b + 1, :2] for a, b in road.spans if b >= a]
        if b_xy:
            bridge_pts = cKDTree(np.vstack(b_xy))

    with open(os.path.join(SRC, "routes.json")) as f:
        pads = [
            (
                j["xyz"][0],
                j["xyz"][1],
                max(math.hypot(q[0] - j["xyz"][0], q[1] - j["xyz"][1]) for q in j["curb"]),
            )
            for j in (json.load(f).get("junctions") or {}).values()
        ]

    def is_asphalt(px, py, k_idx=None):
        # Not on a junction's pad: it has its own paint (junction_markings).
        if any(math.hypot(px - cx, py - cy) < r + 3.0 for cx, cy, r in pads):
            return False
        if (
            k_idx is not None
            and road.hub_asphalt is not None
            and 0 <= k_idx < len(road.hub_asphalt)
            and not bool(road.hub_asphalt[k_idx])
        ):
            return False
        if bio.best(px, py) in ("mountain", "heath", "desert"):
            return False
        if trail_pts is not None and trail_pts.query([px, py])[0] < 24.0:
            return False
        return not (bridge_pts is not None and bridge_pts.query([px, py])[0] < 10.0)

    # 1. Asphalt bike-lane stencils every 160 m near Harbour + 1 km mileposts around the coast
    for k in range(60, n - 60, 10):
        px, py, pz = float(line[k, 0]), float(line[k, 1]), float(line[k, 2])
        ux, uy, yaw, pitch = tangent_pitch(k)
        nx, ny = -uy, ux
        dist_h = math.hypot(px - hx, py - hy)
        if has_bike and dist_h < 2200.0 and k % 160 == 60 and is_asphalt(px, py, k):
            # Mesh is centered at Y=0 and elongated 2.2x along +X; +0.80 m centers in the right lane
            # and pz - 0.018 sits 2 mm above the road_mesh tarmac top (pz - 0.020 m).
            out.add(
                "RoadMarkings",
                "road_mark_bike",
                px + nx * 0.80,
                py + ny * 0.80,
                pz - 0.018,
                yaw,
                1.0,
                pitch,
                0.0,
            )
            bikes += 1
        if has_mile and k % 1000 == 0:
            mx, my = px + nx * 4.3, py + ny * 4.3
            mz = float(g.z(mx, my))
            if mz > 0.8 and float(road.dist(mx, my)) > 3.6:
                out.add("Waymarkers", "road_mark_mile", mx, my, mz - 0.05, yaw)
                miles += 1
        # 2. 'SLOW' pavement stencil strictly before tight turns on asphalt, in the right-hand lane
        if has_slow and k >= 45 and k < n - 30:
            _, _, yaw_prev, _ = tangent_pitch(k - 18)
            _, _, yaw_next, _ = tangent_pitch(k + 18)
            d_yaw = abs((yaw_next - yaw_prev + 180.0) % 360.0 - 180.0)
            if d_yaw > 52.0 and not any(
                math.hypot(px - sx, py - sy) < 420.0 for sx, sy in slow_spots
            ):
                kl = k - 25
                lx, ly, lz = float(line[kl, 0]), float(line[kl, 1]), float(line[kl, 2])
                if not is_asphalt(lx, ly, kl):
                    continue
                lux, luy, lyaw, lpitch = tangent_pitch(kl)
                lnx, lny = -luy, lux
                out.add(
                    "RoadMarkings",
                    "road_mark_slow",
                    lx + lnx * 1.45,
                    ly + lny * 1.45,
                    lz - 0.018,
                    lyaw,
                    0.72,
                    lpitch,
                    0.0,
                )
                slow_spots.append((px, py))
                slows += 1

    # 3. Horizontal white intersection stop/crosswalk bars at asphalt bridge approaches only
    if has_stop:
        for a, b in road.spans:
            for idx in (max(0, a - 14), min(len(road.line) - 1, b + 14)):
                px, py, pz = (
                    float(road.line[idx, 0]),
                    float(road.line[idx, 1]),
                    float(road.line[idx, 2]),
                )
                if not is_asphalt(px, py):
                    continue
                if any(math.hypot(px - sx, py - sy) < 40.0 for sx, sy in stop_spots):
                    continue
                j0, j1 = max(0, idx - 3), min(len(road.line) - 1, idx + 3)
                tx = float(road.line[j1, 0] - road.line[j0, 0])
                ty = float(road.line[j1, 1] - road.line[j0, 1])
                tz = float(road.line[j1, 2] - road.line[j0, 2])
                ds = math.hypot(tx, ty) or 1.0
                yaw = math.degrees(math.atan2(ty, tx))
                pitch = math.degrees(math.atan2(tz, ds))
                out.add(
                    "RoadMarkings",
                    "road_mark_stop_bar",
                    px,
                    py,
                    pz - 0.018,
                    yaw,
                    1.0,
                    pitch,
                    0.0,
                )
                stop_spots.append((px, py))
                stops += 1

    print(
        f"road_markings: {bikes} bike stencils, {slows} SLOW markings, "
        f"{stops} intersection stop bars, {miles} km posts",
        flush=True,
    )


# Deadfall under the trees (G3: lawn between the trunks): (mesh, scale range, weight), by the
# stem's kind. Logs lie at any heading; stumps stand. The log scans are 1.3-1.8 m long
# (fab_prep max_size), branches the grass hid at scale 1 (g6h3): scaled to 4-7 m trunks.
DEADFALL = {
    "pine": [
        (ms("forest", "pine_tree_stump"), (0.8, 1.3), 3),
        (ms("forest", "fallen_pine_tree"), (3.5, 4.5), 1),
        (ms("coast", "eroded_pine_log"), (3.0, 4.0), 2),
    ],
    "broadleaf": [
        (ms("forest", "mossy_wood_stump"), (0.8, 1.4), 3),
        (ms("forest", "lichen_stump"), (0.8, 1.3), 2),
        (ms("forest", "fallen_log"), (2.5, 3.5), 2),
        (ms("forest", "fallen_tree"), (2.2, 3.0), 1),
    ],
}
DEADFALL_REACH = 90.0  # m from the road: past it the floor is the far forest's, unseen
DEADFALL_WOOD = 3  # other stems within 10 m for a tree to count as in a wood
DEADFALL_SHARE = 0.18  # of the stems in reach that get one
LOG_FLOOR = 3.0  # m of litter round a fallen trunk past its half length (log_floor)
DEADFALL_SKEW = 35.0  # degrees a log lies off parallel to the nearest road
DEADFALL_OPEN = 0.8  # a broadleaf log lies past this share of every broadleaf crown's radius


def _under_broadleaf(x, y):
    """Whether (x, y) is under a broadleaf crown (DEADFALL_OPEN of _stems' crown radius). A beech's
    branches droop to the ground, so a log 2.5-6 m from its own stem lay hidden under its crown
    (feat_deadfall's under a bush, v131); pines' crowns are high, so the floor under them shows."""
    tree, _low, _top, crown, _stem = _stems()
    kinds = _stem_kinds()
    near = tree.query_ball_point((x, y), float(crown.max()))
    pos = tree.data
    return any(
        "pine" not in kinds[i]
        and math.hypot(pos[i][0] - x, pos[i][1] - y) < DEADFALL_OPEN * crown[i]
        for i in near
    )


def _stem_kinds():
    global _KINDS
    if _KINDS is None:
        with open(f"{SRC}/trees.json") as f:
            _KINDS = [row[0] for row in json.load(f)]
    return _KINDS


_KINDS = None


def deadfall(out, g, road, rng, taken):
    """Stumps and fallen trunks a few metres from the woods' stems near the road, pine under
    pine and mossy broadleaf wood under the rest, so the floor between trunks isn't lawn."""
    out.group("Deadfall", cull=12000)
    with open(f"{SRC}/trees.json") as f:
        stems = [r for r in json.load(f) if r[0] != "snag"]
    placed, logs, floors = 0, [], []
    # Only in a wood: around a lone tree the logs lay in knee-high lawn and the grass hid every
    # one (feat_deadfall, v128b). The rng is drawn for every stem, so the rest stays put.
    xy = np.array([[r[1] / 100, r[2] / 100] for r in stems])
    wood = np.array([len(h) > DEADFALL_WOOD for h in cKDTree(xy).query_ball_point(xy, 10.0)])
    for (kind, x, y, _z, _yaw, size), in_wood in zip(stems, wood, strict=True):
        x, y = x / 100, y / 100
        if rng.random() >= DEADFALL_SHARE or road.dist(x, y) > DEADFALL_REACH or not in_wood:
            continue
        table = DEADFALL["pine" if "pine" in kind else "broadleaf"]
        mesh, scales, _w = table[
            rng.choice(len(table), p=np.array([r[2] for r in table]) / sum(r[2] for r in table))
        ]
        a, r = rng.uniform(0, 2 * math.pi), rng.uniform(2.5, 6.0) * max(size, 0.7)
        px, py = x + r * math.cos(a), y + r * math.sin(a)
        log = "fallen" in mesh or "log" in mesh
        if (
            road.dist(px, py) < (9.0 if log else 5.0)  # a log reaches 3.5 m from its middle
            or (log and "pine" not in kind and _under_broadleaf(px, py))
            or float(g.at(g.slope, px, py)) > 0.7
            or any(math.hypot(px - tx, py - ty) < tr + 1.0 for tx, ty, tr in taken)
        ):
            continue
        yaw, scale = rng.uniform(0, 360), rng.uniform(*scales)
        pitch = 0.0
        if log:
            # Side-on to the road, within DEADFALL_SKEW: end-on, feat_deadfall_pine's 3 m pine
            # log read as a mossy rock (v135). The same draw sets the skew and which end leads.
            _d, i = road.tree.query((px, py))
            rx, ry = road.tree.data[i]
            along = math.degrees(math.atan2(ry - py, rx - px)) + 90.0
            skew = (yaw % 180.0) / 180.0 * 2 * DEADFALL_SKEW - DEADFALL_SKEW
            yaw = (along + skew + (180.0 if yaw >= 180.0 else 0.0)) % 360.0
            # Lie along the ground, seated 8 cm in: the scans are 16-48 cm thick (0.3-0.8 m
            # scaled), so the old level log sunk by slope went under on one side, and 0.4 m of
            # bilinear error buried both views' logs (g6l, g6q). +X is each scan's length.
            reach = 0.7 * scale
            ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
            rise = g.surface(px + ux * reach, py + uy * reach) - g.surface(
                px - ux * reach, py - uy * reach
            )
            pitch = math.degrees(math.atan2(rise, 2 * reach))
            z = g.surface(px, py) - 0.08
        else:
            z = g.surface(px, py) - 0.1 - 0.4 * float(g.at(g.slope, px, py))
        out.add("Deadfall", mesh, px, py, z, yaw, scale, pitch)
        placed += 1
        if log:
            hero = "fallen_tree" in mesh or "fallen_pine_tree" in mesh
            logs.append((road.dist(px, py), "pine" in kind, hero, px, py, yaw, scale))
            floors.append((px, py, 0.7 * scale))
    # A still each of a fallen trunk 8-22 m off the road, under broadleaf and under pine, so
    # the review sees the wood floor (the ride views' crops are the verges).
    # Prefer hero trunks (fallen_tree / fallen_pine_tree), flat-ish ground, broadside to the
    # camera, looking slightly down over grass, with no roadside fence/prop on the sight line,
    # and in a pine-majority stand for feat_deadfall_pine (v138/v139 showed no log).
    LOW = (1.7, 3.0)
    roadside = np.array(
        [[it[2] / 100, it[3] / 100] for it in out.items if it[0] in ("Roadside", "PCHCoast")],
        dtype=float,
    ).reshape(-1, 2)
    rs_tree = cKDTree(roadside) if len(roadside) else None
    tree_kdt, _low, _top, _crown, _stem = _stems()
    kinds = _stem_kinds()

    def _clear_log_view(px, py, yaw, want_pine):
        if float(g.at(g.slope, px, py)) > 0.35:
            return None
        if want_pine:
            near_stems = tree_kdt.query_ball_point((px, py), 18.0)
            pines = sum(1 for i in near_stems if "pine" in kinds[i])
            if pines < max(3, len(near_stems) // 2):
                return None
        tgt = (px, py, float(g.surface(px, py)) + 0.35)
        v = road_view(out, g, road, tgt, (8.0, 22.0), 12.0, LOW, strict=True, own=1.5)
        if not v:
            return None
        eye, tpt = v
        if eye[2] < tpt[2] + 0.4:
            return None
        dx, dy = tpt[0] - eye[0], tpt[1] - eye[1]
        dist = math.hypot(dx, dy)
        if dist < 1e-3:
            return None
        # Broadside to the camera (not just the nearest road point): |sin(angle)| >= 0.5.
        ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
        if abs(dx * uy - dy * ux) / dist < 0.5:
            return None
        if rs_tree is not None:
            ts = np.linspace(0.15, 0.9, 16)
            pts = np.column_stack([eye[0] + dx * ts, eye[1] + dy * ts])
            if any(rs_tree.query_ball_point(pts, 2.0)):
                return None
        return v

    for pine, name in ((False, "feat_deadfall"), (True, "feat_deadfall_pine")):
        near = sorted(
            (r for r in logs if r[1] == pine and 8 < r[0] < 22),
            key=lambda r: (not r[2], r[0]),
        )
        view = next(
            (
                v
                for _d, _p, _h, px, py, yaw, _sc in near[:80]
                if (v := _clear_log_view(px, py, yaw, pine))
            ),
            None,
        )
        if not view and near:
            # Relaxed fallback: any clear strict sight of a nearby log.
            tries = [
                (px, py, float(g.surface(px, py)) + 0.35)
                for _d, _p, _h, px, py, _y, _s in near[:20]
            ]
            view = next(
                (
                    v
                    for t in tries
                    if (
                        v := road_view(
                            out, g, road, t, (6.0, 30.0), 14.0, LOW, strict=True, own=2.0
                        )
                    )
                ),
                None,
            ) or road_view(out, g, road, tries[0], (6.0, 40.0), 14.0, LOW, own=2.0)
        if view:
            out.views.append([name, *view])
    print(f"deadfall: {placed} pieces under {len(stems)} stems")
    log_floor(g, floors)


def log_floor(g, floors):
    """Turns the Grass and Forest weight around each fallen trunk to Litter, in SRC's written .r8
    layers: laid in the gaps between crowns, the logs lay in a knee-high meadow that hid all but
    their ends (feat_deadfall and feat_deadfall_pine, v134). A disk LOG_FLOOR m past the log's
    half length, feathered over one 7 m sample. Idempotent: a rerun finds no weight left to move."""
    n, sp = g.n, g.spacing
    share = np.zeros((n, n), np.float32)
    for x, y, half in floors:
        reach = half + LOG_FLOOR
        c0, r0 = x / sp + (n - 1) / 2, y / sp + (n - 1) / 2
        k = math.ceil((reach + sp) / sp)
        cs = np.arange(max(0, int(c0) - k), min(n, int(c0) + k + 2))
        rs = np.arange(max(0, int(r0) - k), min(n, int(r0) + k + 2))
        d = np.hypot((cs[None, :] - c0) * sp, (rs[:, None] - r0) * sp)
        w = np.clip((reach + sp - d) / sp, 0.0, 1.0)
        sub = share[rs[0] : rs[-1] + 1, cs[0] : cs[-1] + 1]
        np.maximum(sub, w, out=sub)
    litter = np.memmap(f"{SRC}/Litter.r8", np.uint8, "r+", shape=(n, n))
    total = litter.astype(np.uint16)
    for name in ("Grass", "Forest"):
        layer = np.memmap(f"{SRC}/{name}.r8", np.uint8, "r+", shape=(n, n))
        moved = np.round(layer * share).astype(np.uint8)
        layer[:] = layer - moved
        layer.flush()
        total += moved
    litter[:] = np.minimum(total, 255)
    litter.flush()
    print(f"log floor: {int((share > 0.5).sum())} samples under {len(floors)} logs")


LOG_DIST_MAX = 16.0  # m, the grey level 255 of log_dist.png (oc_climb.LOG_DIST_MAX)


def log_dist(items):
    """SRC/log_dist.png: each texel's distance to the nearest fallen trunk among `items`
    (features.json's), on road_fine's grid (texel j at (j - (size - 1)) * spacing / 2), which
    M_MS_Plant reads to thin the ferns round each log. A log lies along its yaw, 0.7 * scale m
    to either side of its middle."""
    with open(f"{SRC}/info.json") as f:
        info = json.load(f)
    texels, sp, mid = 8192, info["spacing"] / 200, info["size"] - 1  # sp in m
    out = np.full((texels, texels), 255, np.uint8)
    logs = 0
    for group, mesh, x, y, _z, yaw, scale, *_ in items:
        if group != "Deadfall" or not ("fallen" in mesh or "log" in mesh):
            continue
        logs += 1
        x, y, half = x / 100, y / 100, 0.7 * scale
        ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
        c0, r0 = x / sp + mid, y / sp + mid
        k = math.ceil((half + 10.0) / sp)
        cs = np.arange(max(0, int(c0) - k), min(texels, int(c0) + k + 2))
        rs = np.arange(max(0, int(r0) - k), min(texels, int(r0) + k + 2))
        dx, dy = (cs[None, :] - c0) * sp, (rs[:, None] - r0) * sp
        along = np.clip(dx * ux + dy * uy, -half, half)
        d = np.hypot(dx - along * ux, dy - along * uy)
        v = np.round(np.minimum(d / LOG_DIST_MAX, 1.0) * 255).astype(np.uint8)
        sub = out[rs[0] : rs[-1] + 1, cs[0] : cs[-1] + 1]
        np.minimum(sub, v, out=sub)
    Image.fromarray(out, "L").save(f"{SRC}/log_dist.png")
    print(f"log distance: {logs} logs", flush=True)


def birch_view(out, g, road):
    """feat_birch: a still of the birch stand with the most birches 15-35 m from the road, so
    the leaves' tint is judged on a stand (the ride views hold one or two at most)."""
    with open(f"{SRC}/trees.json") as f:
        birch = np.array([[r[1] / 100, r[2] / 100] for r in json.load(f) if r[0] == "birch"])
    if not len(birch):
        return
    d = road.dist(birch[:, 0], birch[:, 1])
    count = np.array([len(h) for h in cKDTree(birch).query_ball_point(birch, 20.0)])
    for k in np.argsort(-np.where((d > 15) & (d < 35), count, -1))[:20]:
        x, y = birch[k]
        view = road_view(out, g, road, (x, y, float(g.z(x, y)) + 6.0), (10.0, 60.0), 25.0)
        if view:
            out.views.append(["feat_birch", *view])
            print(f"feat_birch: {count[k]} birches within 20 m", flush=True)
            return


# A root patch at each trunk's foot near the road (G3): the beech and pine bakes end in a flat
# cylinder with no flare, and the grass meeting it in a line read as trunks set on the lawn
# (road_kept, Gemini v121-v123). The patch is 1.47 m across, so scaled by the tree's size it
# spreads 2-3 m of roots and soil around the stem.
FEET_REACH = 70.0  # m from the road


# Fern pockets under overlapping crowns (art-direction fix 9): the Litter layer now grows its
# own ferns, but deliberate rosette pockets under the deepest cover read as undergrowth rather
# than an even scatter, and keep the floor occupied where trunks crowd the road.
FERN_SHADE = (
    tuple(f"{MS}/shared/lady_fern/SM_lady_fern_{v}" for v in ("VarA", "VarC", "VarE", "VarG"))
    + tuple(f"{MS}/shared/fern/SM_fern_{v}" for v in ("VarA", "VarB", "VarC", "VarD"))
    + tuple(f"{MS}/shared/common_fern/SM_common_fern_{v}" for v in ("VarA", "VarB"))
    + tuple(f"{MS}/shared/leather_fern/SM_leather_fern_{v}" for v in ("VarA", "VarB"))
)
FERN_EDGE = tuple(f"{MS}/shared/bracken_fern/SM_bracken_fern_{v}" for v in ("VarA", "VarB", "VarF"))
UNDERGROWTH_REACH = 55.0  # m from the road
UNDERGROWTH_OVERLAP = 10.0  # m: stems within this count as overlapping crowns
UNDERGROWTH_WOOD = 3  # stems within UNDERGROWTH_OVERLAP (including the pocket's own stem)
UNDERGROWTH_SHARE = 0.62  # of overlapping stems near the road that get a pocket
UNDERGROWTH_CLEAR = 5.8  # m from the road centre: fronds reach ~0.8 m, keeping the lane clear
UNDERGROWTH_LITTER = 135  # of 255: place only where paint_litter turned the floor to litter


def _litter_layer(g):
    """The Litter .r8 layer as written by make_world_level.paint_litter and log_floor."""
    return np.memmap(f"{SRC}/Litter.r8", np.uint8, "r", shape=(g.n, g.n))


def _litter_at(litter, g, x, y):
    n, sp = g.n, g.spacing
    c = np.clip(np.round(np.asarray(x) / sp + (n - 1) / 2).astype(int), 0, n - 1)
    r = np.clip(np.round(np.asarray(y) / sp + (n - 1) / 2).astype(int), 0, n - 1)
    return litter[r, c]


def undergrowth(out, g, road, rng, taken):
    """Fern rosettes in pockets under overlapping trunks within UNDERGROWTH_REACH of the road,
    on the Litter layer and outside the road corridor."""
    out.group("Undergrowth", cull=11000)
    with open(f"{SRC}/trees.json") as f:
        stems = [r for r in json.load(f) if r[0] != "snag"]
    xy = np.array([[r[1] / 100, r[2] / 100] for r in stems], dtype=float)
    neighbours = cKDTree(xy).query_ball_point(xy, UNDERGROWTH_OVERLAP)
    litter = _litter_layer(g)
    tk_arr = np.array(taken, float) if taken else None
    tk_tree = cKDTree(tk_arr[:, :2]) if tk_arr is not None and len(tk_arr) else None
    logs = np.array(
        [[it[2] / 100, it[3] / 100] for it in out.items if it[0] == "Deadfall"], dtype=float
    ).reshape(-1, 2)
    log_tree = cKDTree(logs) if len(logs) else None
    placed, pocket_count = 0, 0
    for (_kind, x, y, _z, _yaw, size), near in zip(stems, neighbours, strict=True):
        roll = rng.random()
        x, y = x / 100, y / 100
        if roll >= UNDERGROWTH_SHARE or len(near) < UNDERGROWTH_WOOD:
            continue
        if road.dist(x, y) > UNDERGROWTH_REACH:
            continue
        center = None
        for _ in range(4):
            angle = rng.uniform(0, 2 * math.pi)
            radius = rng.uniform(1.8, 5.0) * max(size, 0.75)
            cx, cy = x + radius * math.cos(angle), y + radius * math.sin(angle)
            if road.dist(cx, cy) < UNDERGROWTH_CLEAR:
                continue
            if float(g.at(g.slope, cx, cy)) > 0.65:
                continue
            if _litter_at(litter, g, cx, cy) < UNDERGROWTH_LITTER:
                continue
            if tk_tree is not None:
                d, i = tk_tree.query((cx, cy))
                if d <= tk_arr[i, 2] + 1.0:
                    continue
            if log_tree is not None and log_tree.query((cx, cy))[0] < 2.0:
                continue
            center = (cx, cy)
            break
        if center is None:
            continue
        cx, cy = center
        primary = (
            FERN_EDGE[int(rng.integers(len(FERN_EDGE)))]
            if rng.random() < 0.14
            else FERN_SHADE[int(rng.integers(len(FERN_SHADE)))]
        )
        secondary = FERN_SHADE[int(rng.integers(len(FERN_SHADE)))]
        k = int(rng.integers(5, 10))
        ox = cx + rng.normal(0.0, 1.3, k)
        oy = cy + rng.normal(0.0, 1.3, k)
        rd = road.dist(ox, oy)
        lit = _litter_at(litter, g, ox, oy)
        oz, sl = g.z(ox, oy), g.at(g.slope, ox, oy)
        ok = (rd > UNDERGROWTH_CLEAR) & (lit >= UNDERGROWTH_LITTER - 25) & (sl < 0.65)
        if not np.any(ok):
            continue
        count = 0
        near_rail = road.rail_dist(ox[ok], oy[ok]) < RAIL_CLEAR_FERN
        for px, py, pz, near in zip(ox[ok], oy[ok], oz[ok], near_rail, strict=True):
            mesh = primary if rng.random() < 0.72 else secondary
            yaw = float(rng.uniform(0, 360))
            sc = float(rng.uniform(0.9, 1.55))
            if near:  # dropped after its draws, so every other plant stays where it was
                continue
            out.add("Undergrowth", mesh, float(px), float(py), float(pz) - 0.04, yaw, sc)
            count += 1
        if count:
            placed += count
            pocket_count += 1
    print(
        f"undergrowth: {placed} ferns in {pocket_count} pockets under {len(stems)} stems",
        flush=True,
    )


def tree_feet(out, g, road, rng):
    """A root patch under each stem within FEET_REACH of the road."""
    out.group("TreeFeet", cull=9000)
    roots = ms("forest", "nordic_forest_ground_patch_root")
    with open(f"{SRC}/trees.json") as f:
        stems = json.load(f)
    placed = 0
    for _kind, x, y, _z, _yaw, size in stems:
        x, y = x / 100, y / 100
        if road.dist(x, y) > FEET_REACH:
            continue
        slope = float(g.at(g.slope, x, y))
        # The patch is 14 cm thick: seat it on the landscape's own triangles (g6q), not `z`.
        z = g.surface(x, y) - 0.05 - 0.1 * slope
        rng.uniform(0, 360)  # the old random yaw's draw, so the rest of the dressing holds
        # Facing down the fall line and pitched down it, like the scree: laid level, a 3 m
        # disc on a 0.3 slope stood 0.45 m proud on its downhill side.
        gx = g.surface(x + 1.5, y) - g.surface(x - 1.5, y)
        gy = g.surface(x, y + 1.5) - g.surface(x, y - 1.5)
        down = math.degrees(math.atan2(-gy, -gx))
        lie = math.degrees(math.atan(math.hypot(gx, gy) / 3.0))
        out.add("TreeFeet", roots, x, y, z, down, rng.uniform(1.6, 2.2) * size, -lie)
        placed += 1
    print(f"tree_feet: {placed} pieces")


def fab_foliage(out, g, bio, road, rng, taken=None):
    """3D wildflowers (PN_MeadowFlowers) on The Moor / meadows, coastal bluff grass + wild
    roses (Coast_Dunes) along Big Sur & island shorelines, and frosted winter bushes
    (ANGRY_MESH) in Frostholm. Keeps >=4.7 m off road centres (>=5.8 m on coast/rail runs),
    avoids `taken` footprints & `town` biome, and gives 1.6-2.1 m bushes shadows + 250 m cull
    so they never pop in shadowless."""
    # Taller 0.6 m flower_02 rises above knee-high grass (weighted 2x vs 0.3 m flower_01/08).
    flowers = [f"{MEADOW_FLOWERS}/flower_02_{v:02d}" for v in (1, 2, 3, 4)] * 2 + [
        f"{MEADOW_FLOWERS}/flower_{k:02d}_{v:02d}" for k in (1, 8) for v in (1, 2, 3, 4)
    ]
    beach_grass = [f"{COAST_FOLIAGE}/SM_beach_grass_01_{v}" for v in (1, 2, 3, 4)]
    beach_roses = [
        f"{COAST_FOLIAGE}/SM_beach_rose_{v:02d}_with_{c}_flowers"
        for v in (1, 2)
        for c in ("pink", "white")
    ]
    out.group("FabWildflowers", cull=7000, shadows=False)
    out.group("FabCoastFoliage", cull=9000, shadows=False)
    out.group("FabBushes", cull=25000, shadows=True)

    tk_arr = np.array(taken, float) if taken else None
    tk_tree = cKDTree(tk_arr[:, :2]) if tk_arr is not None and len(tk_arr) else None

    def clear_taken(xs, ys, pad=1.5):
        if tk_tree is None:
            return np.ones(len(xs), dtype=bool)
        d, i = tk_tree.query(np.column_stack([xs, ys]))
        return d > tk_arr[i, 2] + pad

    pts = road.tree.data  # every 5 m along all roads
    # Exclude Harbor urban lakefront & city core so wildflowers stay rural/coastal.
    shore_d = road.shore.query(pts)[0] if road.shore is not None else np.full(len(pts), 999.0)
    rural = shore_d > 55.0

    # 1. 3D Meadow Wildflowers on The Moor (heath), meadows, and open forest verges.
    rpts = pts[rural]
    biomes = bio.best(rpts[:, 0], rpts[:, 1])
    inland = g.at(g.inland, rpts[:, 0], rpts[:, 1])

    # Organic wildflower clusters: denser on The Moor (heath) and meadows, lighter in forest.
    n_flw = 0
    for idx in range(0, len(rpts), 2):
        b = biomes[idx]
        if b not in ("heath", "meadow", "forest"):
            continue
        chance = 0.55 if b == "heath" else (0.35 if b == "meadow" else 0.14)
        if rng.random() > chance:
            continue
        cx, cy = rpts[idx]
        ang = rng.uniform(0, 2 * math.pi)
        dist = rng.uniform(6.5, 18.0)
        bx, by = cx + math.cos(ang) * dist, cy + math.sin(ang) * dist
        # 10-20 stems per natural wildflower drift (Claude QA: drifts, not confetti)
        k = int(rng.integers(10, 21))
        ox = bx + rng.normal(0.0, 1.8, k)
        oy = by + rng.normal(0.0, 1.8, k)
        rd = road.dist(ox, oy)
        oz = g.z(ox, oy)
        sl = g.at(g.slope, ox, oy)
        ok = (rd > 4.7) & (oz > 1.5) & (sl < 0.70) & clear_taken(ox, oy)
        if not np.any(ok):
            continue
        # Pick 1-2 species per drift so patches read naturally instead of random confetti.
        sp_a = flowers[int(rng.integers(len(flowers)))]
        sp_b = flowers[int(rng.integers(len(flowers)))]
        near_rail = road.rail_dist(ox[ok], oy[ok]) < RAIL_CLEAR_FLOWER
        for x, y, z, near in zip(ox[ok], oy[ok], oz[ok], near_rail, strict=True):
            mesh = sp_a if rng.random() < 0.7 else sp_b
            sc = float(rng.uniform(1.1, 1.65))
            yaw = float(rng.uniform(0, 360))
            if near:
                continue
            out.add("FabWildflowers", mesh, float(x), float(y), float(z) - 0.02, yaw, sc)
            n_flw += 1

    # 2. Coastal bluff grass & wild beach roses near the sea (Big Sur cliffs & headlands).
    n_cg, n_cr = 0, 0
    coast_idx = np.where((inland < 95.0) & ~np.isin(biomes, ("snow", "desert", "town")))[0]
    for idx in coast_idx[::2]:
        cx, cy = rpts[idx]
        # 3-6 beach grass tufts + occasional wild coastal rose bush per bluff sample
        k = int(rng.integers(3, 7))
        ang = rng.uniform(0, 2 * math.pi, k)
        dist = rng.uniform(6.2, 24.0, k)
        ox = cx + np.cos(ang) * dist
        oy = cy + np.sin(ang) * dist
        rd = road.dist(ox, oy)
        rdist = road.rail_dist(ox, oy)
        oz = g.z(ox, oy)
        sl = g.at(g.slope, ox, oy)
        ok = (rd > 5.8) & (oz > 1.2) & (sl < 0.85) & clear_taken(ox, oy)
        for x, y, z, r_d in zip(ox[ok], oy[ok], oz[ok], rdist[ok], strict=True):
            if rng.random() < 0.22:
                mesh = beach_roses[int(rng.integers(len(beach_roses)))]
                sc = float(rng.uniform(0.75, 1.25))
                yaw = float(rng.uniform(0, 360))
                if r_d < RAIL_CLEAR_BUSH:
                    continue
                out.add(
                    "FabBushes",
                    mesh,
                    float(x),
                    float(y),
                    float(z) - 0.05,
                    yaw,
                    sc,
                )
                n_cr += 1
            else:
                mesh = beach_grass[int(rng.integers(len(beach_grass)))]
                sc = float(rng.uniform(0.8, 1.35))
                out.add(
                    "FabCoastFoliage",
                    mesh,
                    float(x),
                    float(y),
                    float(z) - 0.05,
                    float(rng.uniform(0, 360)),
                    sc,
                )
                n_cg += 1

    # 3. Frostholm winter bushes (ANGRY_MESH) along snowy roadsides. The old winter grass scatter
    # (SM_Grass_A/B) was removed: those meshes render as bright green summer tufts on the snow
    # (Brief 3). The skipped grass sites still consume the same RNG draws so every bush stays put.
    winter_bushes = [f"{WINTER_TREES}/SM_Bush_A_{i:02d}" for i in range(1, 6)]
    n_wb = 0
    snow_idx = np.where(biomes == "snow")[0]
    for idx in snow_idx[::2]:
        cx, cy = rpts[idx]
        k = int(rng.integers(3, 6))
        ang = rng.uniform(0, 2 * math.pi, k)
        dist = rng.uniform(5.2, 19.0, k)
        ox = cx + np.cos(ang) * dist
        oy = cy + np.sin(ang) * dist
        rd = road.dist(ox, oy)
        oz = g.z(ox, oy)
        sl = g.at(g.slope, ox, oy)
        ok = (rd > 4.7) & (oz > 2.0) & (sl < 0.75) & clear_taken(ox, oy)
        for x, y, z in zip(ox[ok], oy[ok], oz[ok], strict=True):
            if rng.random() < 0.30:
                mesh = winter_bushes[int(rng.integers(len(winter_bushes)))]
                sc = float(rng.uniform(0.7, 1.3))
                out.add(
                    "FabBushes",
                    mesh,
                    float(x),
                    float(y),
                    float(z) - 0.04,
                    float(rng.uniform(0, 360)),
                    sc,
                )
                n_wb += 1
            else:
                # The removed winter grass branch drew three values per skipped site (mesh pick,
                # scale, yaw); draw them here so later frost bush positions stay deterministic.
                _ = rng.integers(8)
                rng.uniform(0.8, 1.4)
                rng.uniform(0, 360)

    print(
        f"fab_foliage: {n_flw} wildflowers, {n_cg} coastal grass, {n_cr} beach roses, "
        f"{n_wb} winter bushes",
        flush=True,
    )


WINTER_SNOW = 20  # of 255 on the Snow layer: only winter plants from here up (make_world_level's)
SNOW_PASS_COVER = 140  # of 255 on the Snow layer: the ground reads as snow from here up


WINTER_REACH = 3  # samples around a plant that count as its ground (make_world_level's)


def _snow_near(g, reach=WINTER_REACH):
    """The most painted Snow (0-255) within `reach` samples of each."""
    snow = np.memmap(f"{SRC}/Snow.r8", np.uint8, "r", shape=(g.n, g.n))
    return ndimage.maximum_filter(np.asarray(snow), 2 * reach + 1)


def _snow_at(g, x, y):
    """The painted Snow layer (0-255) at x, y. The biome weights miss the pass from Vael to
    Frostholm: it is snow on the ground but mountain in Biomes.best."""
    snow = np.memmap(f"{SRC}/Snow.r8", np.uint8, "r", shape=(g.n, g.n))
    return _litter_at(snow, g, x, y)


MOSSY_BOULDER_RADIUS = {"SM_tundra_boulder": 1.6}  # m: half its span at scale 1
WINTER_ONLY_GROUPS = ("Undergrowth", "Roadside", "Rocks", "Cliffs", "Deadfall")  # not the cairns


def winter_only(items, g):
    """`items` without summer green on or beside painted snow: ferns and mossy walls, logs and
    stumps go, and a mossy boulder becomes a snow-capped one of its size. Runs over the finished
    list, so nothing else moves."""
    out, count = [], collections.Counter()
    boulder = f"{WINTER_ROCKS}/SM_Rock_12"
    snow = _snow_near(g)
    for r in items:
        name = r[1].rsplit("/", 1)[-1]
        green = r[0] in WINTER_ONLY_GROUPS and (
            r[0] == "Undergrowth"
            or "moss" in name
            or "lichen" in name
            or name in MOSSY_BOULDER_RADIUS
        )
        x, y = r[2] / 100, r[3] / 100
        if not green or _litter_at(snow, g, x, y) < WINTER_SNOW:
            out.append(r)
            continue
        if name not in MOSSY_BOULDER_RADIUS:
            count["dropped"] += 1
            continue
        scale = float(np.max(r[6])) * MOSSY_BOULDER_RADIUS[name] / WINTER_BOULDER_RADIUS[boulder]
        radius = WINTER_BOULDER_RADIUS[boulder] * scale
        z = seated_boulder_z(g, x, y, float(g.z(x, y)) - 0.25 * scale, radius, r[5], r[7], r[8])
        if z is None:
            count["dropped"] += 1
            continue
        count["boulders"] += 1
        out.append([r[0], boulder, r[2], r[3], round(z * 100, 1), r[5], round(scale, 3), *r[7:]])
    print(
        f"winter_only: {count['boulders']} mossy boulders changed for snowy ones,"
        f" {count['dropped']} ferns and mossy pieces dropped",
        flush=True,
    )
    return out


def snowed_feet(items, g):
    """`items` without the root mats (TreeFeet) on painted snow, which would bury them: a flat
    brown disc 2-3 m across lay on the white, and stood off it wherever a bank's edge curves."""
    snow = _snow_near(g, 1)  # the paint fades over a sample, and a mat reaches 1.8 m
    kept = [
        r
        for r in items
        if r[0] != "TreeFeet" or _litter_at(snow, g, r[2] / 100, r[3] / 100) < WINTER_SNOW
    ]
    print(f"snowed_feet: {len(items) - len(kept)} root mats on snow dropped", flush=True)
    return kept


def snow_pass(out, g, bio, road, rng, taken):
    """Ploughed banks, snow-capped rocks and frosted bushes on both sides of every road in painted
    snow that roadside_dressing misses: it goes by biome, and it walks the default ride only,
    which the pass is not on. Bare, that ground was one flat white shelf between the road and
    the rock ("there's no ground beside the road", the user, 23 Dec)."""
    out.group("PassBanks", cull=38000)
    out.group("PassBushes", cull=25000)
    with open(f"{SRC}/routes.json") as f:
        routes = json.load(f)["routes"].values()
    default = cKDTree(road.line[:, :2])
    step = 5  # m of road (a point a metre)
    near = _snow_near(g)
    spots = []  # (x, y, unit tangent x, y, patchy)
    # Patchy: snow beside the road but little on it (the pass's dip). Rocks and bushes, no banks.
    for patchy in (False, True):
        seen = np.empty((0, 2))  # routes share roads: each road once
        for line in (np.array(v, float)[:, :2] for v in routes):
            k = np.arange(30, len(line) - 30, step)
            at = line[k]
            missed = (bio.best(at[:, 0], at[:, 1]) != "snow") | (default.query(at)[0] > 3.0)
            snowy = _snow_at(g, at[:, 0], at[:, 1]) >= SNOW_PASS_COVER
            if patchy:
                snowy = ~snowy & (_litter_at(near, g, at[:, 0], at[:, 1]) >= WINTER_SNOW)
            missed &= snowy
            if len(seen):
                missed &= cKDTree(seen).query(at)[0] > step
            for i in k[missed]:
                t = line[i + 3] - line[i - 3]
                t /= np.hypot(*t) or 1.0
                spots.append((*(float(v) for v in line[i]), float(t[0]), float(t[1]), patchy))
            seen = np.vstack([seen, at[missed]])
    stood = [
        (r[2] / 100, r[3] / 100)
        for r in out.items
        if r[0] in ("Roadside", "Rocks", "FabBushes", "Deadfall")
    ]
    with open(f"{SRC}/trees.json") as f:
        stood += [(r[1] / 100, r[2] / 100) for r in json.load(f)]
    stood = cKDTree(np.array(stood, float).reshape(-1, 2))
    grounds = np.array([t[:3] for t in taken], float).reshape(-1, 3)
    grounds_tree = cKDTree(grounds[:, :2]) if len(grounds) else None
    mine = []  # (x, y, radius) of what this pass has put down

    def free(x, y, radius, clear, patchy=False):
        snow = _litter_at(near, g, x, y) if patchy else _snow_at(g, x, y)
        if (
            float(g.z(x, y)) < 1.5
            or float(road.dist(x, y)) < clear
            or road.in_roundabout(x, y, 18.0)
            or float(road.rail_dist(x, y)) < radius + RAIL_CLEAR_PAD
            or float(snow) < (WINTER_SNOW if patchy else SNOW_PASS_COVER)
            or float(stood.query((x, y))[0]) < radius + 0.6
        ):
            return False
        if grounds_tree is not None:
            d, i = grounds_tree.query((x, y))
            if d < grounds[i, 2] + radius:
                return False
        return all(math.hypot(x - a, y - b) > 0.75 * (radius + r) for a, b, r in mine[-80:])

    bank = ms("mountain", "snow_embankment")
    pile = ms("mountain", "rocky_snow_pile")
    rocks_ = [f"{WINTER_ROCKS}/SM_Rock_{i}" for i in (11, 12, 18)]
    bushes = [f"{WINTER_TREES}/SM_Bush_A_{i:02d}" for i in range(1, 6)]
    count = collections.Counter()

    def lying(x, y, yaw):
        """(pitch, roll) that lay a mesh at `yaw` on the slope."""
        c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
        along = float(g.z(x + c * 1.5, y + s * 1.5) - g.z(x - c * 1.5, y - s * 1.5)) / 3.0
        across = float(g.z(x - s * 1.5, y + c * 1.5) - g.z(x + s * 1.5, y - c * 1.5)) / 3.0
        return (
            max(-24.0, min(24.0, math.degrees(math.atan(along)))),
            max(-24.0, min(24.0, -math.degrees(math.atan(across)))),
        )

    for px, py, tx, ty, patchy in spots:
        road_yaw = math.degrees(math.atan2(ty, tx))
        for side in (-1.0, 1.0):
            nx, ny = -ty * side, tx * side
            # The plough's bank, broken by gaps. closed_banks() turns each into a pile at the end:
            # the scan's back is open. Falling ground gets the pile here, and so does the odd
            # spot elsewhere.
            if not patchy and rng.random() < 0.55:
                sc = float(rng.uniform(0.8, 1.45))
                off = float(rng.uniform(5.2, 6.6))
                x, y = px + nx * off, py + ny * off
                rise = float(g.z(x + nx * 3.0, y + ny * 3.0) - g.z(x, y))
                yaw = road_yaw + (180.0 if side > 0 else 0.0) + float(rng.uniform(-9.0, 9.0))
                mesh, sink = bank, 0.30
                if rng.random() < 0.15 or rise < -0.6:
                    mesh, sink, sc = pile, 0.5, 0.7 * sc
                radius = 1.9 * sc
                if free(x, y, radius, max(4.8, 3.0 + 1.2 * sc)):
                    pitch, roll = lying(x, y, yaw)
                    z = float(g.z(x, y)) - sink * sc
                    out.add("PassBanks", mesh, x, y, z, yaw, sc, pitch, roll)
                    mine.append((x, y, radius))
                    count["banks"] += 1
            # Snow-capped rocks, most of them small, thinning out up the slope.
            if rng.random() < 0.42:
                mesh = rocks_[int(rng.integers(3))]
                small = mesh.endswith("18")
                sc = float(rng.uniform(1.0, 2.4) if small else rng.uniform(0.35, 0.95))
                radius = (0.55 if small else WINTER_BOULDER_RADIUS[mesh]) * sc
                off = 6.0 + 13.0 * float(rng.random()) ** 1.5
                x, y = px + nx * off, py + ny * off
                yaw = float(rng.uniform(0, 360))
                pitch, roll = (float(v) for v in rng.uniform(-6, 6, 2))
                if free(x, y, radius, max(4.8, 2.8 + radius), patchy):
                    z = float(g.z(x, y)) - 0.25 * sc
                    z = seated_boulder_z(g, x, y, z, radius, yaw, pitch, roll)
                    if z is not None:
                        out.add("PassBanks", mesh, x, y, z, yaw, sc, pitch, roll)
                        mine.append((x, y, radius))
                        count["rocks"] += 1
            # Frosted bushes, in twos and threes.
            if rng.random() < 0.30:
                off = float(rng.uniform(6.0, 17.0))
                cx, cy = px + nx * off, py + ny * off
                for _ in range(int(rng.integers(1, 4))):
                    x, y = (
                        c + float(d) for c, d in zip((cx, cy), rng.normal(0.0, 1.5, 2), strict=True)
                    )
                    mesh = bushes[int(rng.integers(5))]
                    sc, yaw = float(rng.uniform(0.6, 1.2)), float(rng.uniform(0, 360))
                    if float(g.at(g.slope, x, y)) < 0.75 and free(x, y, 0.8 * sc, 5.2, patchy):
                        out.add("PassBushes", mesh, x, y, float(g.z(x, y)) - 0.04, yaw, sc)
                        mine.append((x, y, 0.8 * sc))
                        count["bushes"] += 1
    print(f"snow_pass: {dict(count)} along {len(spots) * step} m", flush=True)


# Every file a full build reads besides the city kits (CITY_KITS) and the guardrail scan. Without
# one, the build used to carry on with items missing or misplaced (no graph.json: 101,000 fewer
# items and rails up to 8.7 m off).
PLAN_INPUTS = ("graph.json", "world.json", "weights.npz")
SRC_INPUTS = (
    "info.json",
    "height.r16",
    "routes.json",
    "trees.json",
    "roundabouts.json",
    "trail.json",
)
KIT_INPUTS = {
    "alpine_chalet_kit": ("alpine_chalet_a", "alpine_chalet_b", "alpine_chalet_c"),
    "bloomingdale_kit": (
        "606_overpass_span",
        "606_retaining_wall_concrete",
        "606_retaining_wall_brick",
        "606_planter_box",
    ),
    "harbour_kit": (
        # No boat_sloop: the kit has none, so it is always the procedural boat().
        "boat_dinghy",
        "boat_launch",
        "boat_trawler",
        "pier_60",
        "pier_90",
        "lighthouse",
        "harbour_house_a",
        "harbour_house_b",
        "harbour_house_c",
        "harbour_house_d",
        "harbour_cargo",
        "harbour_market_stall",
        "lakefront_pavilion",
        "modern_boathouse",
        "chicago_townhouse",
        "lakefront_overlook",
        "lsd_highway_seg",
        "harbour_crane",
        "stone_arch",
        "pch_turnout_wall",
        "pch_route_sign",
        "road_mark_slow",
        "road_mark_mile",
    ),
    "world_props": (
        "bridge_pylon",
        "alpine_pavilion",
        "wood_signpost",
        "stone_milestone",
        "desert_arch",
        "moor_cairn",
        "moor_standing_stones",
        "vael_shrine",
    ),
}


def _missing_inputs(src, plan):
    """Paths of the PLAN_INPUTS, SRC_INPUTS and KIT_INPUTS files that are not there."""
    paths = [f"{plan}/{name}" for name in PLAN_INPUTS]
    paths += [f"{src}/{name}" for name in SRC_INPUTS]
    paths += [
        f"{src}/{folder}/feat_{name}.gltf" for folder, names in KIT_INPUTS.items() for name in names
    ]
    return [p for p in paths if not os.path.isfile(p)]


def _require_inputs(src, plan):
    """Fail before anything is written or removed if an input is missing."""
    missing = _missing_inputs(src, plan)
    if missing:
        listed = "\n  ".join(missing)
        raise SystemExit(
            f"missing {len(missing)} input file(s) (OC_SRC={src}, OC_PLAN={plan}):\n  {listed}"
        )


def clear_road(items, meshes, g):
    """Nothing stands on the road (road_clear): what reaches into a lane moves off it or goes."""
    check = road_clear.Check(road_clear.Surface.load(SRC), road_clear.Shapes(SRC, meshes))
    before = check.overlaps(items)
    print(f"clear_road: {len(before)} items in a lane\n{road_clear.summary(items, before)}")
    items, changes = check.clear(items, lambda x, y: g.surface(float(x), float(y)))
    dropped = sum(new is None for _, new in changes)
    print(f"clear_road: {len(changes) - dropped} moved, {dropped} dropped", flush=True)
    for path in sorted(check.shapes.unknown):
        print(f"clear_road: not checked, no shape in road_shapes.json: {path}", flush=True)
    return items


def main(allow_guardrail_fallback=False):
    _load_guardrail_fbx_corners(allow_fallback=allow_guardrail_fallback)
    _require_city_kits(SRC)
    _require_inputs(SRC, PLAN)
    for name in os.listdir(SRC):
        if name.startswith("feat_") and name.endswith(".gltf"):
            os.remove(f"{SRC}/{name}")
    g, bio, road = Ground(), Biomes(), Road()
    shore_distance(g)
    harbour_foam.write(SRC)
    out = Out()
    bridges(out, g, road)
    taken = []  # (x, y, radius m) of what stands, so nothing is placed through it
    # Each kind its own stream (24 Nov), as the later ones already had: with one, a change to
    # the harbour moved every turbine, rock and cliff after it and spoiled A/Bs.
    harbour(out, g, bio, road, np.random.default_rng([SEED, 1]), taken)
    bloomingdale_606(out, g, bio, road, np.random.default_rng(SEED + 21), taken)
    deck_trail(out, g, road, taken, np.random.default_rng([SEED, 30]))
    revetment(out, road)
    city(out, g, np.random.default_rng(SEED + 17), taken, road)
    lakefront_park(out, g, bio, road, np.random.default_rng(SEED + 24), taken)
    pch_coast(
        out,
        g,
        bio,
        road,
        np.random.default_rng(SEED + 18),
        taken,
        allow_guardrail_fallback=allow_guardrail_fallback,
    )
    sea_cliffs(out, g, road, np.random.default_rng(SEED + 23), taken)
    road_markings(out, g, bio, road)
    junction_markings(out)
    farm = turbines(out, g, bio, road, np.random.default_rng([SEED, 2]), taken)
    # No pylons or power lines since 13 Nov (the AAA review: "out of register with a fantasy
    # world"); power_line() stays for a later setting that wants them.
    taken = taken + rocks(out, g, bio, road, np.random.default_rng([SEED, 3]))
    cliffs(out, g, bio, road, np.random.default_rng([SEED, 4]), taken)
    moor_tors(out, g, road, np.random.default_rng([SEED, 32]))
    sea_stacks(out, g, bio, road, np.random.default_rng([SEED, 5]))
    # Their own stream, so adding them moved nothing placed before.
    cairns(out, g, bio, road, np.random.default_rng(SEED + 12), taken)
    hamlets(out, g, bio, road, np.random.default_rng(SEED + 13), taken)
    tower(out, g, bio, road, np.random.default_rng(SEED + 14), taken)
    world_landmarks(out, g, bio, road, np.random.default_rng(SEED + 16), taken)
    roadside_dressing(out, g, bio, road, np.random.default_rng(SEED + 15), taken)
    deadfall(out, g, road, np.random.default_rng(SEED + 19), taken)
    undergrowth(out, g, road, np.random.default_rng(SEED + 26), taken)
    tree_feet(out, g, road, np.random.default_rng(SEED + 20))
    fab_foliage(out, g, bio, road, np.random.default_rng(SEED + 25), taken)
    snow_pass(out, g, bio, road, np.random.default_rng([SEED, 33]), taken)
    birch_view(out, g, road)
    moor_hill(out, g, road)
    out.items, _counts = seat_moor(out.items, g, bio)
    out.items = snowed_feet(winter_only(out.items, g), g)
    out.items = seat_rest(closed_banks(out.items, out.meshes), g, bio)
    out.meshes.setdefault(f"{WINTER_ROCKS}/SM_Rock_12", f"{WINTER_ROCKS}/SM_Rock_12")
    out.items = clear_road(out.items, out.meshes, g)
    out.items = seat_beach(out.items, g)
    out.items.sort(key=lambda r: (r[0], r[1]))
    with open(f"{SRC}/features.json", "w") as f:
        json.dump(
            {
                "paints": PAINTS,
                "textures": TEXTURES,
                "clear": out.clear,
                "meshes": out.meshes,
                "groups": out.groups,
                "items": out.items,
                "spin": out.spin,
                "views": out.views,
            },
            f,
        )
    log_dist(out.items)
    preview(g, road, out)
    print(
        f"{SRC}/features.json: {len(out.items)} placed, {len(out.spin)} rotors,"
        f" {sum(v.startswith('gltf:') for v in out.meshes.values())} meshes made;"
        f" {len(farm)} turbines",
        flush=True,
    )


def reseat():
    """Seats the rocks and banks of the existing features.json and drops its root mats on snow,
    leaving all else in it as it is."""
    g, bio = Ground(), Biomes()
    with open(f"{SRC}/features.json") as f:
        spec = json.load(f)
    items = snowed_feet(spec["items"], g)
    items = seat_rest(closed_banks(items, spec["meshes"]), g, bio)
    items = clear_road(items, spec["meshes"], g)
    items.sort(key=lambda r: (r[0], r[1]))
    print(f"reseat: {len(spec['items'])} placed before, {len(items)} now", flush=True)
    spec["items"] = items
    with open(f"{SRC}/features.json.new", "w") as f:
        json.dump(spec, f)
    os.replace(f"{SRC}/features.json.new", f"{SRC}/features.json")


def _stretch_starts(key=None):
    """{stretch name: [metres where each of its runs starts]} on the default ride, or the ride
    `key`, from info.json."""
    with open(f"{SRC}/info.json") as f:
        info = json.load(f)
    ride = next((r for r in info.get("rides", []) if r["key"] == key), info["ride"])
    runs = ride["stretches"]
    out, at = {}, 0
    for name, metres in runs:
        out.setdefault(name, []).append(at)
        at += metres
    return out


if __name__ == "__main__":
    import argparse

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--log-dist",
        action="store_true",
        help="Write only log_dist.png from the existing features.json.",
    )
    parser.add_argument(
        "--allow-guardrail-fallback",
        action="store_true",
        help="Fall back to the procedural sweep mesh if the scanned guardrail FBX is missing.",
    )
    parser.add_argument(
        "--reseat",
        action="store_true",
        help="Only seat the rocks and snow banks of the existing features.json, and drop its root"
        " mats on snow.",
    )
    args = parser.parse_args()
    if args.reseat:
        reseat()
    elif args.log_dist:
        with open(f"{SRC}/features.json") as f:
            log_dist(json.load(f)["items"])
    else:
        main(allow_guardrail_fallback=args.allow_guardrail_fallback)
