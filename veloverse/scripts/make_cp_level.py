"""Central Park's level description, from osm_to_world.py's ride folder and the OSM extract.

    python3 scripts/make_cp_level.py --ride RIDE --osm osm.json --out OUT
    OC_SRC=OUT OC_LEVEL=/Game/CentralPark/L_CentralPark oc.py build-level ...

Writes what climb_world.py reads: the Drive's meshes, the carved height.r16, the paint layers,
the road fold maps, trees.json, and features.json with one water sheet per lake and the skyline
as merged blocks. The rivers are carved below the sea plane. info.json's "asset_root" keeps
every generated asset under /Game/CentralPark, so building it can't overwrite L_World's.
The road, water and map helpers are make_world_level.py's. See .ai/central-park.md.
"""

import argparse
import hashlib
import itertools
import json
import math
import os
import shutil
import sys
from pathlib import Path

import numpy as np
import shapely
from PIL import Image, ImageDraw
from scipy import ndimage
from shapely.geometry import LineString, Polygon
from shapely.ops import polygonize, unary_union

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import gltf_writer
import osm_to_world
import road_mesh

ASSET_ROOT = "/Game/CentralPark"
PARK_WAY = "Central Park"
CREDITS = """\
Central Park uses open data:
- Roads, water, woods and trees: © OpenStreetMap contributors, under the Open Database
  License (ODbL), https://www.openstreetmap.org/copyright
- Building footprints and heights: NYC Office of Technology and Innovation (OTI), NYC Open Data
- Elevation: U.S. Geological Survey, 3DEP 1-Meter DEM (NY_CMPG_2013), public domain
"""

ROAD_BANK = 60.0  # cm: the shoulder skirt
PIECE = 1000  # road points (1 m apart) per mesh
SKYLINE_REACH = 500.0  # m past the park's edge
SKYLINE_TILE = 600.0  # m: one merged mesh per tile and paint
RIVER_AREA = 1.0e6  # m2: bigger water is a river, drawn by the sea plane at 0 m
RIVER_BED = -3.0
LAKE_DEPTH = 2.5  # m, at most
TREE_STEP, LAWN_STEP, LAWN_SHARE = 8.0, 24.0, 0.3
SEED = 41
# name: linear r, g, b, roughness, metalness (climb_world's M_FeaturePaint instances).
PAINTS = {
    "lake_water": [0.015, 0.045, 0.05, 0.06, 0.0],
}
# Poly Haven sets on a mesh's own UVs (in metres): [set, metres a repeat, tint].
TEXTURES = {
    "bridge_stone": ["japanese_stone_wall", 2.4, [0.75, 0.68, 0.56]],
    "pavement": ["concrete_pavement", 2.6, [0.8, 0.8, 0.8]],
    "kerbstone": ["brushed_concrete", 1.9, [0.9, 0.9, 0.9]],
    "street": ["asphalt_02", 4.0, [0.65, 0.65, 0.68]],
}
# climb_world's M_FeatureFacade instances: the wall's linear r, g, b and roughness, a window's
# share of its bay across and of its floor up, and the glass' r, g, b.
FACADES = {
    "bldg_limestone": [0.36, 0.32, 0.25, 0.8, 0.45, 0.58, 0.035, 0.045, 0.055],
    "bldg_tan": [0.27, 0.19, 0.11, 0.85, 0.42, 0.55, 0.03, 0.04, 0.05],
    "bldg_brick": [0.19, 0.075, 0.048, 0.85, 0.4, 0.55, 0.03, 0.04, 0.05],
    "bldg_brown": [0.11, 0.065, 0.045, 0.85, 0.42, 0.55, 0.035, 0.04, 0.045],
    "bldg_stone": [0.17, 0.165, 0.155, 0.75, 0.55, 0.62, 0.025, 0.035, 0.045],
    "bldg_glass": [0.16, 0.18, 0.19, 0.35, 0.9, 0.82, 0.04, 0.075, 0.1],
    "bldg_darkglass": [0.035, 0.04, 0.045, 0.3, 0.92, 0.8, 0.018, 0.028, 0.04],
}
MASONRY = ("bldg_limestone", "bldg_tan", "bldg_brick", "bldg_brown")
TOWER = ("bldg_limestone", "bldg_stone", "bldg_glass", "bldg_darkglass")
TOWER_M = 90.0  # m: taller buildings draw from TOWER
FLOOR_M, BAY_M, GLASS_BAY_M = 3.4, 3.0, 1.8
NARROW_M = 1.6  # a wall shorter than this has no window

PARAPET_OUT = 0.9  # m past the road's half width to a parapet's inner face
PARAPET_THICK, PARAPET_HIGH = 0.45, 1.05
LEDGE_DROP = 0.07  # m under the road: the deck's margin, out to the parapet
BRIDGE_PAD = 6  # road points (1 m apart) a parapet runs past each end of its deck
BRIDGE_DROP = 1.2  # m: it runs on while the ground beside it is this far under the road
BRIDGE_REACH = 30  # but no further than this

# The park's edge where the Drive comes near it: a low wall, then the avenue outside. Offsets
# are m out from the edge, heights m over the ground. OSM's buildings start about 28 m out.
BORDER_REACH = 90.0  # m from the Drive
BORDER_MIN = 40.0  # m: a shorter run of edge is left open
BORDER_STEP = 3.0
WALL_THICK, WALL_HIGH = 0.45, 1.15
KERB, FAR_KERB, BUILDING_LINE = 7.0, 23.0, 27.0
STREET_LIFT, PAVEMENT_LIFT = 0.1, 0.2
STREET_TREE_OUT, STREET_TREE_STEP = 3.5, 8.0
BORDER_PIECE = 60  # sections per mesh, about 180 m


def load_mwl(out, size, spacing):
    """make_world_level, set up for this grid: it reads its world's size from a world.json and
    its output folder from the environment as it is imported."""
    plan = Path(out, "_plan")
    plan.mkdir(parents=True, exist_ok=True)
    extent = (size - 1) * spacing
    (plan / "world.json").write_text(json.dumps({"extent_m": extent}))
    os.environ.update(OC_PLAN=str(plan), OC_RIDE_OUT=str(out), OC_RES=str(size))
    sys.modules.pop("make_world_level", None)
    import make_world_level as mwl

    shutil.rmtree(plan)
    return mwl


def osm_areas(osm, lat0, lon0):
    """[(tags, polygon)] of every closed way and multipolygon relation, in the level's metres."""
    nodes = {e["id"]: e for e in osm["elements"] if e["type"] == "node"}
    ways = {e["id"]: e for e in osm["elements"] if e["type"] == "way"}

    def line(way):
        pts = []
        for n in way.get("nodes", []):
            if n in nodes:
                x, y = osm_to_world.latlon_to_xy(nodes[n]["lat"], nodes[n]["lon"], lat0, lon0)
                pts.append((float(x), float(y)))
        return pts

    out = []
    for e in osm["elements"]:
        tags = e.get("tags")
        if not tags:
            continue
        if e["type"] == "way":
            pts = line(e)
            if len(pts) >= 4 and e["nodes"][0] == e["nodes"][-1]:
                out.append((tags, Polygon(pts).buffer(0)))
        elif e["type"] == "relation":
            parts = {"outer": [], "inner": []}
            for m in e.get("members", []):
                if m["type"] == "way" and m["ref"] in ways:
                    pts = line(ways[m["ref"]])
                    if len(pts) >= 2:
                        parts["inner" if m.get("role") == "inner" else "outer"].append(
                            LineString(pts)
                        )
            if not parts["outer"]:
                continue
            area = unary_union(list(polygonize(unary_union(parts["outer"]))))
            if parts["inner"]:
                area = area.difference(unary_union(list(polygonize(unary_union(parts["inner"])))))
            if not area.is_empty:
                out.append((tags, area))
    return out


def polygons(shape):
    """The Polygons in any shapely geometry."""
    if isinstance(shape, Polygon):
        return [shape] if not shape.is_empty else []
    return [p for part in getattr(shape, "geoms", []) for p in polygons(part)]


def raster(shapes, size, spacing):
    """A boolean mask of the grid samples inside `shapes`."""
    half = (size - 1) / 2
    img = Image.new("L", (size, size), 0)
    draw = ImageDraw.Draw(img)
    for shape in shapes:
        for poly in polygons(shape):
            for ring, fill in [(poly.exterior, 1), *((r, 0) for r in poly.interiors)]:
                draw.polygon(
                    [(x / spacing + half, y / spacing + half) for x, y in ring.coords], fill
                )
    return np.array(img, bool)


def sample(h, x, y, spacing):
    half = (h.shape[0] - 1) / 2
    at = [np.asarray(y) / spacing + half, np.asarray(x) / spacing + half]
    return ndimage.map_coordinates(h, at, order=1, mode="nearest")


def triangles(poly):
    """The polygon (with its holes) as triangles, [(a, b, c)] counter-clockwise in (x, y)."""
    out = []
    for t in shapely.constrained_delaunay_triangles(poly).geoms:
        a, b, c = list(t.exterior.coords)[:3]
        if (b[0] - a[0]) * (c[1] - a[1]) - (b[1] - a[1]) * (c[0] - a[0]) < 0:
            b, c = c, b
        out.append((a, b, c))
    return out


def add_flat(part, poly, z, origin):
    """`poly` (m) as an upward face at height z (m), relative to `origin` (m)."""
    ox, oy = origin
    for tri in triangles(poly):
        ids = [
            part.vertex(((x - ox) * 100, (y - oy) * 100, z * 100), (0, 0, 1), (x, y))
            for x, y in tri
        ]
        part.triangle(*ids)


def add_block(part, poly, base, top, origin, ground=None, bay=BAY_M):
    """A building: walls from base to top (m) round every ring, and its flat roof. A wall's UVs
    count window bays along it and floors up from `ground` (default: base), whole numbers of
    both, for the facade material."""
    ox, oy = origin
    ground = base if ground is None else ground
    floors = max(1, round((top - ground) / FLOOR_M))
    per_m = floors / max(top - ground, 1e-6)
    poly = shapely.geometry.polygon.orient(poly, 1.0)  # outer ccw, holes cw: outward is right
    for ring in [poly.exterior, *poly.interiors]:
        pts = list(ring.coords)
        for (ax, ay), (bx, by) in itertools.pairwise(pts):
            length = math.hypot(bx - ax, by - ay)
            if length < 1e-3:
                continue
            normal = ((by - ay) / length, -(bx - ax) / length, 0.0)
            bays = max(1, round(length / bay)) if length >= NARROW_M else 0
            ids = [
                part.vertex(
                    ((x - ox) * 100, (y - oy) * 100, z * 100),
                    normal,
                    (float(u), (z - ground) * per_m),
                )
                for x, y, z, u in (
                    (ax, ay, base, 0),
                    (bx, by, base, bays),
                    (bx, by, top, bays),
                    (ax, ay, top, 0),
                )
            ]
            part.quad(*ids)
    add_flat(part, poly, top, origin)


def facade(height, seed):
    """A building's facade by its height (m), the same one on every build."""
    choice = TOWER if height > TOWER_M else MASONRY
    return choice[seed % len(choice)]


def quad_facing(part, corners, normal):
    """A flat quad wound so its front is `normal`'s side."""
    a, b, c = (np.array(p) for p in corners[:3])
    if np.dot(np.cross(b - a, c - a), normal) < 0:
        corners = corners[::-1]
    # UVs in metres: along the face and up it, or across a top.
    flat = abs(normal[2]) > 0.5
    side = np.array([1.0, 0.0, 0.0]) if flat else np.array([-normal[1], normal[0], 0.0])
    up = np.array([0.0, 1.0, 0.0]) if flat else np.array([0.0, 0.0, -1.0])
    part.quad(
        *(
            part.vertex(tuple(p), tuple(normal), (float(p @ side) / 100, float(p @ up) / 100))
            for p in corners
        )
    )


def parapet_runs(line, bridges, h, spacing, half):
    """[(first, last)] road points of each bridge's parapets: its deck, a little more, and on
    while the ground beside it is still well below the road."""
    n = len(line)
    out = 2.0 + half + PARAPET_OUT

    def drops(k):
        k %= n
        t = line[(k + 1) % n, :2] - line[k - 1, :2]
        side = np.array([-t[1], t[0]]) / max(float(np.hypot(*t)), 1e-9)
        xy = line[k, :2] + np.outer([-out, out], side)
        return line[k, 2] - sample(h, xy[:, 0], xy[:, 1], spacing).min() > BRIDGE_DROP

    runs = []
    for first, last in bridges:
        a, b = first - BRIDGE_PAD, last + BRIDGE_PAD
        while a > first - BRIDGE_REACH and drops(a):
            a -= 1
        while b < last + BRIDGE_REACH and drops(b):
            b += 1
        runs.append((a, b))
    return runs


def parapets(line, runs, h, spacing, half, out):
    """A stone wall down each side of every run, reaching the ground below: {mesh name:
    item [x, y, z] cm}."""
    n = len(line)
    items = {}
    for number, (first, last) in enumerate(runs):
        ks = [*range(first, last, 2), last]
        origin = line[ks[len(ks) // 2] % n]
        mesh = gltf_writer.Mesh()
        part = mesh.part("bridge_stone")
        for sign in (-1.0, 1.0):
            sections = []
            for k in ks:
                p = line[k % n]
                t = line[(k + 1) % n, :2] - line[(k - 1) % n, :2]
                t = t / max(float(np.hypot(*t)), 1e-9)
                away = sign * np.array([-t[1], t[0]])
                inner = p[:2] + away * (half + PARAPET_OUT)
                outer = inner + away * PARAPET_THICK
                below = outer + np.outer([0.0, 1.5, 3.0], away)
                low = float(sample(h, below[:, 0], below[:, 1], spacing).min())
                bottom = min(low, p[2]) - 1.0
                top = p[2] + PARAPET_HIGH

                def at(xy, z, middle=origin[:2]):
                    return np.array([*((xy - middle) * 100), z * 100])

                sections.append(
                    (
                        [at(inner, p[2] - 0.6), at(inner, top), at(outer, top), at(outer, bottom)],
                        np.array([away[0], away[1], 0.0]),
                        np.array([t[0], t[1], 0.0]),
                    )
                )
            for (a, away, _), (b, _, _) in itertools.pairwise(sections):
                for i, normal in enumerate((-away, np.array([0.0, 0.0, 1.0]), away)):
                    quad_facing(part, [a[i], b[i], b[i + 1], a[i + 1]], normal)
            # The deck's margin: the ground is metres down here, and showed as a black slot
            # between the tarmac's edge and the wall.
            ledge = []
            for k in ks:
                q = line[k % n]
                t = line[(k + 1) % n, :2] - line[(k - 1) % n, :2]
                t = t / max(float(np.hypot(*t)), 1e-9)
                away = sign * np.array([-t[1], t[0]])
                ledge.append(
                    [
                        np.array(
                            [*((q[:2] + away * w - origin[:2]) * 100), (q[2] - LEDGE_DROP) * 100]
                        )
                        for w in (half + 0.05, half + PARAPET_OUT)
                    ]
                )
            for a, b in itertools.pairwise(ledge):
                quad_facing(part, [a[0], b[0], b[1], a[1]], np.array([0.0, 0.0, 1.0]))
            for (corners, _, along), end in ((sections[0], -1.0), (sections[-1], 1.0)):
                quad_facing(part, corners, end * along)
        name = f"parapet_{number:02d}"
        mesh.write(f"{out}/feat_{name}.gltf")
        items[name] = [float(origin[0]) * 100, float(origin[1]) * 100, 0.0]
    return items


def skyline(buildings, park, h, spacing, road, out):
    """Merged blocks: {mesh name: item [x, y, z] cm} for the buildings in and round the park."""
    near = park.buffer(SKYLINE_REACH)
    shapely.prepare(near)
    half = (h.shape[0] - 1) / 2 * spacing
    tiles, count = {}, 0
    for b in buildings:
        poly = Polygon(b["polygon"]).buffer(0).simplify(1.5)
        height = float(b.get("height_m") or 0)
        for p in polygons(poly):
            c = p.centroid
            if height < 3 or p.area < 20 or max(abs(c.x), abs(c.y)) > half:
                continue
            if not near.contains(c) or p.distance(road) < 8.0:
                continue
            x, y = np.array(p.exterior.coords).T
            low = float(sample(h, x, y, spacing).min())
            ground = b.get("ground_m")
            top = (float(ground) if ground is not None else low) + height
            if top <= low:
                continue
            seed = int(hashlib.sha1(str(b.get("bin", (c.x, c.y))).encode()).hexdigest()[:4], 16)
            paint = facade(height, seed)
            key = (math.floor(c.x / SKYLINE_TILE), math.floor(c.y / SKYLINE_TILE))
            tiles.setdefault(key, []).append((p, low, top, paint))
            count += 1
    items = {}
    for n, (key, blocks) in enumerate(sorted(tiles.items())):
        origin = ((key[0] + 0.5) * SKYLINE_TILE, (key[1] + 0.5) * SKYLINE_TILE)
        mesh = gltf_writer.Mesh()
        for p, low, top, paint in blocks:
            bay = GLASS_BAY_M if "glass" in paint else BAY_M
            add_block(mesh.part(paint), p, low - 1.0, top, origin, ground=low, bay=bay)
        name = f"skyline_{n:02d}"
        mesh.write(f"{out}/feat_{name}.gltf")
        items[name] = [origin[0] * 100, origin[1] * 100, 0.0]
    print(f"skyline: {count} buildings in {len(items)} blocks", flush=True)
    return items


def border_runs(park, road):
    """[(points, outward)] along the park's edge near the road: points every BORDER_STEP m and
    at each the step (m) that moves a metre out of the park, mitred at corners."""
    near = park.exterior.intersection(road.buffer(BORDER_REACH))
    parts = [g for g in getattr(near, "geoms", [near]) if g.geom_type == "LineString"]
    if len(parts) > 1:
        merged = shapely.line_merge(shapely.MultiLineString(parts))
        parts = list(getattr(merged, "geoms", [merged]))
    runs = []
    for line in parts:
        line = line.simplify(2.0)
        if line.length < BORDER_MIN:
            continue
        corners = np.array(line.coords)
        pts = [corners[:1]]
        for a, b in itertools.pairwise(corners):
            n = max(1, math.ceil(float(np.hypot(*(b - a))) / BORDER_STEP))
            pts.append(a + (b - a) * (np.arange(1, n + 1) / n)[:, None])
        pts = np.vstack(pts)
        d = np.diff(pts, axis=0)
        d /= np.maximum(np.hypot(*d.T), 1e-9)[:, None]
        side = np.stack([d[:, 1], -d[:, 0]], axis=1)
        mid = (pts[:-1] + pts[1:]) / 2 + side
        if shapely.contains_xy(park, mid[:, 0], mid[:, 1]).mean() > 0.5:
            side = -side
        before, after = np.vstack([side[:1], side]), np.vstack([side, side[-1:]])
        out = before + after
        out /= np.maximum(np.hypot(*out.T), 1e-9)[:, None]
        out /= np.maximum((out * after).sum(axis=1), 0.6)[:, None]
        runs.append((pts, out))
    return runs


def border(runs, h, spacing, out):
    """The wall, pavements, kerbs and street along `runs`, draped on the ground: {group: {mesh
    name: item [x, y, z] cm}}."""
    # (slot, from, to, lift at from, lift at to, facing out): flat strips face up, facing 0.
    street = [
        ("pavement", WALL_THICK, KERB, PAVEMENT_LIFT, PAVEMENT_LIFT, 0),
        ("kerbstone", KERB, KERB, STREET_LIFT, PAVEMENT_LIFT, 1),
        *(
            ("street", a, a + 4.0, STREET_LIFT, STREET_LIFT, 0)
            for a in np.arange(KERB, FAR_KERB, 4.0)
        ),
        ("kerbstone", FAR_KERB, FAR_KERB, STREET_LIFT, PAVEMENT_LIFT, -1),
        ("pavement", FAR_KERB, BUILDING_LINE, PAVEMENT_LIFT, PAVEMENT_LIFT, 0),
    ]
    wall = [
        ("bridge_stone", 0.0, 0.0, -0.5, WALL_HIGH, -1),
        ("bridge_stone", 0.0, WALL_THICK, WALL_HIGH, WALL_HIGH, 0),
        ("bridge_stone", WALL_THICK, WALL_THICK, -0.5, WALL_HIGH, 1),
    ]
    found = {"ParkWall": {}, "Streets": {}}
    count = 0
    # Narrow enough across that the ground between two edges doesn't come up through them.
    narrow = []
    for slot, a, b, za, zb, facing in street:
        n = max(1, math.ceil((b - a) / 1.7))
        step = (b - a) / n
        narrow += [(slot, a + i * step, a + (i + 1) * step, za, zb, facing) for i in range(n)]
    street = [s for s in narrow if s[5] == 0] + [s for s in street if s[5] != 0]
    for pts, away in runs:
        for first in range(0, len(pts) - 1, BORDER_PIECE):
            p, o = pts[first : first + BORDER_PIECE + 1], away[first : first + BORDER_PIECE + 1]
            origin = p[len(p) // 2]
            for group, strips, stem in (("ParkWall", wall, "wall"), ("Streets", street, "street")):
                mesh = gltf_writer.Mesh()
                for slot, a, b, za, zb, facing in strips:
                    edges = []
                    for off, lift in ((a, za), (b, zb)):
                        xy = p + o * off
                        z = sample(h, xy[:, 0], xy[:, 1], spacing) + lift
                        edges.append(np.column_stack([(xy - origin) * 100, z * 100]))
                    for k in range(len(p) - 1):
                        normal = (0.0, 0.0, 1.0) if facing == 0 else (*(o[k] * facing), 0.0)
                        normal = np.array(normal) / np.linalg.norm(normal)
                        quad = [edges[0][k], edges[0][k + 1], edges[1][k + 1], edges[1][k]]
                        quad_facing(mesh.part(slot), quad, normal)
                if group == "ParkWall":
                    for k, end in ((0, -1.0), (len(p) - 1, 1.0)):
                        along = p[min(k + 1, len(p) - 1)] - p[max(k - 1, 0)]
                        along = np.array([*along, 0.0]) / max(float(np.hypot(*along)), 1e-9)
                        xy = p[k] + np.outer([0.0, WALL_THICK], o[k])
                        z = sample(h, xy[:, 0], xy[:, 1], spacing)
                        quad = [
                            np.array([*((xy[i] - origin) * 100), (z[i] + up) * 100])
                            for i, up in ((0, -0.5), (0, WALL_HIGH), (1, WALL_HIGH), (1, -0.5))
                        ]
                        quad_facing(mesh.part("bridge_stone"), quad, end * along)
                name = f"{stem}_{count:02d}"
                mesh.write(f"{out}/feat_{name}.gltf")
                found[group][name] = [float(origin[0]) * 100, float(origin[1]) * 100, 0.0]
            count += 1
    metres = sum(float(np.hypot(*np.diff(p, axis=0).T).sum()) for p, _ in runs)
    print(f"border: {metres:.0f} m of wall and street in {count} pieces", flush=True)
    return found


def street_trees(rng, runs, h, spacing):
    """[kind, x, y, z, yaw, scale] stems (cm) on the pavement behind the wall."""
    pts = []
    for p, away in runs:
        along = np.concatenate([[0.0], np.cumsum(np.hypot(*np.diff(p, axis=0).T))])
        at = np.arange(STREET_TREE_STEP / 2, along[-1], STREET_TREE_STEP)
        xy = p + away * STREET_TREE_OUT
        pts.append(np.column_stack([np.interp(at, along, xy[:, i]) for i in (0, 1)]))
    if not pts:
        return []
    pts = np.vstack(pts)
    z = sample(h, pts[:, 0], pts[:, 1], spacing) + PAVEMENT_LIFT
    return [
        [
            "beech",
            round(float(x) * 100),
            round(float(y) * 100),
            round(float(zz) * 100),
            round(float(rng.uniform(0, 360))),
            round(float(rng.uniform(0.45, 0.6)), 2),
        ]
        for (x, y), zz in zip(pts, z, strict=True)
    ]


def lakes_and_rivers(water, h, spacing, road_d, road_half, nodata, out):
    """Carves the lake beds and rivers into h; one sheet per lake at its own level."""
    size = h.shape[0]
    items, levels, rivers = {}, {}, []
    keep = road_d < road_half + 3.0
    for n, w in enumerate(water):
        poly = Polygon(w["polygon"], w.get("holes") or []).buffer(0)
        if "Channel" in w["name"] or poly.area > RIVER_AREA:
            rivers.append(poly)
            continue
        level = float(w["surface_z_m"])
        inside = raster([poly], size, spacing)
        depth = np.minimum(
            0.4 + 0.15 * ndimage.distance_transform_edt(inside) * spacing, LAKE_DEPTH
        )
        bed = inside & ~keep
        h[bed] = np.minimum(h[bed], level - depth[bed])
        mesh = gltf_writer.Mesh()
        c = poly.centroid
        # A little past the shore: the banks hide the margin, and no gap shows.
        for p in polygons(poly.buffer(2.0).simplify(1.0)):
            add_flat(mesh.part("lake_water"), p, 0.0, (c.x, c.y))
        name = f"water_{n:02d}"
        mesh.write(f"{out}/feat_{name}.gltf")
        items[name] = [c.x * 100, c.y * 100, level * 100]
        levels[w["name"]] = level
    wet = (raster(rivers, size, spacing) | nodata) & ~keep
    h[wet] = np.minimum(h[wet], RIVER_BED)
    print(f"water: {len(items)} lakes, {float(wet.mean()) * 100:.1f}% river", flush=True)
    return items, levels, wet


def plant(rng, areas, mapped, park, water, road, h, spacing, size):
    """[kind, x, y, z, yaw, scale] stems (cm): the mapped trees, the woods filled, and a sparse
    scatter over the lawns."""
    woods = unary_union(
        [p for t, p in areas if t.get("natural") == "wood" or t.get("landuse") == "forest"]
    ).intersection(park)
    bare = unary_union(
        [
            p
            for t, p in areas
            if t.get("leisure") in ("pitch", "playground", "swimming_pool", "track")
        ]
    )
    blocked = unary_union([bare, water.buffer(3.0), road.buffer(7.0)])
    shapely.prepare(blocked)

    def grid(shape, step):
        if shape.is_empty:
            return np.empty((0, 2))
        x0, y0, x1, y1 = shape.bounds
        gx, gy = np.meshgrid(np.arange(x0, x1, step), np.arange(y0, y1, step))
        pts = np.column_stack([gx.ravel(), gy.ravel()])
        pts += rng.uniform(-0.4, 0.4, pts.shape) * step
        return pts[shapely.contains_xy(shape, pts[:, 0], pts[:, 1])]

    lawn = grid(park.difference(woods), LAWN_STEP)
    lawn = lawn[rng.random(len(lawn)) < LAWN_SHARE]
    pts = np.vstack([grid(woods, TREE_STEP), lawn])
    if len(mapped):
        pts = np.vstack([mapped, pts])
    half = (size - 1) / 2 * spacing
    pts = pts[(np.abs(pts) < half).all(axis=1)]
    pts = pts[~shapely.contains_xy(blocked, pts[:, 0], pts[:, 1])]
    z = sample(h, pts[:, 0], pts[:, 1], spacing)
    kinds = rng.choice(["beech", "birch", "pine"], len(pts), p=[0.78, 0.14, 0.08])
    return [
        [
            str(k),
            round(float(x) * 100),
            round(float(y) * 100),
            round(float(zz) * 100),
            round(float(rng.uniform(0, 360))),
            round(float(rng.uniform(0.6, 1.1)), 2),
        ]
        for k, (x, y), zz in zip(kinds, pts, z, strict=True)
    ]


def mapped_trees(osm, lat0, lon0, park):
    pts = [
        osm_to_world.latlon_to_xy(e["lat"], e["lon"], lat0, lon0)
        for e in osm["elements"]
        if e["type"] == "node" and e.get("tags", {}).get("natural") == "tree"
    ]
    pts = np.array(pts, float).reshape(-1, 2)
    if not len(pts):
        return pts
    return pts[shapely.contains_xy(park, pts[:, 0], pts[:, 1])]


def write_roads(line, bridge, half, out):
    """The loop as one road, so neighbouring pieces share their end rows: swept deck by deck,
    each end took its own heading and left a wedge across the road on a bend."""
    n = len(line)
    step = np.hypot(*np.diff(line[:, :2], axis=0).T)
    along = np.concatenate([[0.0], np.cumsum(step)])
    for name in os.listdir(out):
        if name.startswith("road_") and name.endswith(".gltf"):
            os.remove(f"{out}/{name}")
    pieces = road_mesh.road_pieces(
        [(p[0] * 100, p[1] * 100, p[2] * 100 + 2) for p in line],
        half * 100,
        closed=True,
        piece=PIECE,
        bank=[0.0 if bridge[k] else ROAD_BANK for k in range(n)],
        wear=[0.0] * n,
        spread=2.4,
        along=along,
    )
    for count, piece in enumerate(pieces):
        piece.write(f"{out}/road_asphalt_{count:03d}.gltf")
    return len(pieces)


def build(ride, osm_path, out, seed=SEED):
    ride, out = Path(ride), Path(out)
    if ride.resolve() == out.resolve():
        raise SystemExit("--out must not be the ride folder: its heights would be carved twice")
    out.mkdir(parents=True, exist_ok=True)
    info = json.loads((ride / "info.json").read_text())
    routes = json.loads((ride / "routes.json").read_text())
    water = json.loads((ride / "water.json").read_text())
    buildings = json.loads((ride / "buildings.json").read_text())
    osm = json.loads(Path(osm_path).read_text())
    size, spacing = int(info["size"]), float(info["spacing"]) / 100.0
    lat0, lon0 = info["origin_lat"], info["origin_lon"]
    half = float(info["road_half"])

    mwl = load_mwl(out, size, spacing)
    mwl.mi.ROAD_HALF = half

    raw = np.fromfile(ride / "height.r16", "<u2").reshape(size, size)
    unit = info["z_scale"] / 128.0 / 100.0
    h = ((raw.astype(np.float32) - 32768.0) * unit).astype(np.float32)
    nodata_path = ride / "nodata.r8"
    nodata = (
        np.fromfile(nodata_path, np.uint8).reshape(size, size) > 0
        if nodata_path.exists()
        else np.zeros((size, size), bool)
    )

    line = np.array(routes["routes"]["full_loop"], float)
    bridge = np.zeros(len(line), bool)
    for a, b in routes["bridges"]:
        bridge[a : b + 1] = True

    road_d = mwl.carve(h, line, bridge)
    water_items, levels, river = lakes_and_rivers(water, h, spacing, road_d, half, nodata, out)
    mwl.clear_road(h, line)

    areas = osm_areas(osm, lat0, lon0)
    parks = [p for t, p in areas if t.get("name") == PARK_WAY and t.get("leisure") == "park"]
    if not parks:
        raise SystemExit(f"no leisure=park named {PARK_WAY} in {osm_path}")
    park = max(parks, key=lambda p: p.area)
    road = LineString(np.vstack([line[:, :2], line[:1, :2]]))
    lakes = unary_union(
        [
            Polygon(w["polygon"], w.get("holes") or []).buffer(0)
            for w in water
            if w["name"] in levels
        ]
    )
    rng = np.random.default_rng(seed)
    mapped = mapped_trees(osm, lat0, lon0, park)
    stems = plant(rng, areas, mapped, park, lakes, road, h, spacing, size)
    edge = border_runs(park, road)
    stems += street_trees(rng, edge, h, spacing)
    print(f"trees: {len(stems)}", flush=True)

    block_items = skyline(buildings, park, h, spacing, road, out)

    np.round(32768 + h / unit).clip(0, 65535).astype("<u2").tofile(out / "height.r16")

    mwl.road_distance({"full_loop": (line, bridge)})
    in_park = raster([park], size, spacing)
    cover = {
        name: raster([p for t, p in areas if test(t)], size, spacing)
        for name, test in (
            ("Forest", lambda t: t.get("natural") == "wood" or t.get("landuse") == "forest"),
            ("Rock", lambda t: t.get("natural") == "bare_rock"),
            ("Sand", lambda t: t.get("natural") == "sand"),
        )
    }
    # One layer a sample. Outside the park the city's ground is the gravel "Dirt" layer.
    paint = np.full((size, size), "Dirt", dtype="<U6")
    paint[in_park] = "Grass"
    for name in ("Forest", "Rock", "Sand"):
        paint[cover[name] & in_park] = name
    paint[(road_d < 11.0) & (paint != "Grass")] = "Grass"  # a green verge beside the Drive
    paint[river | raster([lakes], size, spacing)] = "Sand"
    for name in info["layers"]:
        ((paint == name) * np.uint8(255)).astype(np.uint8).tofile(out / f"{name}.r8")
    # Leaf litter only in the mapped woods: under a lone tree on a lawn the park has lawn.
    woods = ndimage.binary_dilation(cover["Forest"] & in_park)
    mwl.paint_litter(mwl.canopy_map(stems) * woods)

    (out / "trees.json").write_text(json.dumps(stems, separators=(",", ":")))
    write_roads(line, bridge, half, out)

    meshes, items = {}, []
    walls = parapets(
        line, parapet_runs(line, routes["bridges"], h, spacing, half), h, spacing, half, out
    )
    placed = {"Water": water_items, "Skyline": block_items, "Bridges": walls}
    placed |= border(edge, h, spacing, out)
    for group, found in placed.items():
        for name, (x, y, z) in found.items():
            meshes[name] = f"gltf:{name}"
            items.append([group, name, x, y, z, 0.0, 1.0, 0.0, 0.0])
    views = [
        ["above_south", [0.0, 3300.0, 700.0], [0.0, 300.0, 20.0]],
        ["above_reservoir", [-900.0, 200.0, 250.0], [200.0, -300.0, 35.0]],
    ]
    features = {
        "meshes": meshes,
        "groups": {
            "Water": {"cull": 0, "shadows": False},
            "Skyline": {"cull": 0, "shadows": True},
            "Bridges": {"cull": 0, "shadows": True},
            "ParkWall": {"cull": 0, "shadows": True},
            "Streets": {"cull": 0, "shadows": False},
        },
        "items": items,
        "spin": [],
        "paints": PAINTS,
        "facades": FACADES,
        "textures": TEXTURES,
        "views": views,
        "clear": [],
    }
    (out / "features.json").write_text(json.dumps(features))

    info["asset_root"] = ASSET_ROOT
    # The default ride (climb_world.track): once round the loop, one stretch.
    metres = float(np.hypot(*np.diff(line[:, :2], axis=0, append=line[:1, :2]).T).sum())
    info["ride"] = {
        "key": "full_loop",
        "title": "Central Park",
        "blurb": f"The full Park Drive loop, counterclockwise: {metres / 1000:.1f} km.",
        "closed": True,
        "stretches": [["Park Drive", round(metres)]],
    }
    (out / "info.json").write_text(json.dumps(info))
    shutil.copyfile(ride / "routes.json", out / "routes.json")
    (out / "credits.txt").write_text(CREDITS)
    return {"trees": len(stems), "lakes": levels, "blocks": len(block_items)}


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--ride", required=True, help="osm_to_world.py's --ride-out folder")
    ap.add_argument("--osm", required=True, help="the OSM extract it was made from")
    ap.add_argument("--out", required=True)
    args = ap.parse_args(argv)
    build(args.ride, args.osm, args.out)


if __name__ == "__main__":
    main()
