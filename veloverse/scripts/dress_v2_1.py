"""Prepare isolated Inner Sound kit approaches, water, scatter and ride data after make_v2_1."""

import json
from pathlib import Path

import gltf_writer
import numpy as np
import road_mesh
import shapely
from make_v2_1 import OUT
from scipy.spatial import cKDTree
from v2_1 import atlas, baths, city, falls
from v2_1.roads import HALF, SUMMITS, metres, ride_info
from v2_1.terrain import HALF as ORIGIN
from v2_1.terrain import SIZE, STEP, sample, smooth


def bridges(out, spec, sites):
    """Replace the curved ribbon by the actual pitched FBX deck, including on reverse rides."""
    for site in sites["bridges"]:
        if site["asset"] not in ("CliffArch", "StoneRiver"):
            continue
        key = site["link"]
        road = next(r for r in spec["network"]["roads"] if r["key"] == key)
        line = np.array(road["xyz"])
        i = np.linalg.norm(line - site["xyz"], axis=1).argmin()
        n = round(site["span_m"] / 2)
        a, b = line[i - n], line[i + n]
        axis = (b - a) / np.linalg.norm(b - a)
        pivot = (a + b) / 2
        site.update(
            xyz=pivot.tolist(),
            yaw_deg=np.degrees(np.arctan2(*axis[1::-1])),
            pitch=np.degrees(np.arcsin(axis[2])),
        )
        for route in [road["xyz"], *spec["routes"].values()]:
            p = np.array(route)
            delta = p - pivot
            along = delta @ axis
            near = np.linalg.norm(delta, axis=1) < n + 2
            p[near] -= (delta[near] - along[near, None] * axis) * smooth(
                (n + 2 - abs(along[near])) / 2
            )[:, None]
            route[:] = p.round(5).tolist()
        line[i - n : i + n + 1] = pivot + np.arange(-n, n + 1)[:, None] * axis
        road["xyz"] = line.tolist()
        for j, part in enumerate([line[: i - n + 1], line[i + n :]]):
            for k, mesh in enumerate(road_mesh.road_pieces(part * 100, HALF * 100, piece=1000)):
                mesh.write(out / f"approach_{key}_{j}_{k}.gltf")
    spec["island"] = spec["routes"]["All coast"]


def water(out, jade):
    # Split at the vertical reach: only the waterfall kit renders the drop.
    cut = np.argmin(np.diff(jade[:, 2])) + 1
    # Its own channel runs the last few metres to the lip.
    above = np.hypot(*(jade[:cut, :2] - jade[cut, :2]).T) > falls.FEEDER
    for name, p in [("Headwater", jade[:cut][above]), ("Estuary", jade[cut:])]:
        mesh = gltf_writer.Mesh()
        part = mesh.part("Water")
        side = np.gradient(p[:, :2], axis=0)[:, ::-1] * [1, -1]
        side /= np.linalg.norm(side, axis=1)[:, None]
        for i, (row, normal) in enumerate(zip(p, side, strict=True)):
            for sign in (-1, 1):
                xy = row[:2] + sign * normal * (row[3] / 2 + 1.65)
                part.vertex([*(xy * 100), row[2] * 100 + 2], uv=xy / 10)
            if i:
                part.quad(i * 2 - 2, i * 2 - 1, i * 2 + 1, i * 2)
        mesh.write(out / f"{name}.gltf")
    mesh = gltf_writer.Mesh()
    part = mesh.part("Water")
    # Bury the smooth fan perimeter a few metres into the rising littoral.
    centre = metres([156, 87])
    part.vertex([*(centre * 100), atlas.LAKE_LEVEL * 100], uv=centre / 10)
    count = 512
    theta = np.arange(count) * 2 * np.pi / count
    radius = atlas.crater_radius(theta) + 0.025
    dy = 15 * radius * np.sin(theta)
    dx = 22 * radius * np.cos(theta) - 0.35 * dy
    for xy in centre + atlas.UNIT * np.column_stack([dx, dy]):
        part.vertex([*(xy * 100), atlas.LAKE_LEVEL * 100], uv=xy / 10)
    for i in range(count):
        part.triangle(0, 1 + i, 1 + (i + 1) % count)
    mesh.write(out / "Crater.gltf")


# Horizontal crown budgets at the fitted heights (20 m oak/fir, 17 m maple).
# Apply after drawing the scale so culling never rerolls the rest of the forest.
CROWN = {"beech": 12, "birch": 10, "pine": 7}


def clear_trees(trees, spec, sites):
    """Reserve the final wearing course, whole pads and bridge reveals in plan metres."""
    if not trees:
        return []
    network = spec["network"]
    corridors = []
    for edge in network["roads"] + network["turns"]:
        p = np.asarray(edge["xyz"])[:, :2]
        # Short pieces keep the spatial index local, even on switchbacks.
        corridors.extend(shapely.LineString(p[i : i + 17]) for i in range(0, len(p) - 1, 16))
    corridors.extend(shapely.Polygon(j["curb"]) for j in spec["junctions"].values())
    for site in sites["bridges"]:
        if site["asset"] not in ("CliffArch", "StoneRiver"):
            continue
        a = np.radians(site["yaw_deg"])
        axis = np.array([np.cos(a), np.sin(a)])
        centre = np.array(site["xyz"][:2])
        ends = centre + np.array([[-1], [1]]) * axis * site["span_m"] / 2
        # Keep both approaches open down the inlet, not a circular clearing.
        corridors.append(shapely.LineString(ends).buffer(9, cap_style="square"))
        if site["asset"] == "CliffArch":
            # Seaward sight triangle from the surveyed #1492 overlook to both abutments.
            corridors.append(shapely.Polygon([*ends, centre - axis * 60 + axis[::-1] * [46, -46]]))
    xy = np.array([row[1:3] for row in trees]) / 100
    reach = np.array([CROWN[row[0]] * row[5] for row in trees]) + HALF + 0.5
    _, distance = shapely.STRtree(corridors).query_nearest(
        shapely.points(xy), return_distance=True, all_matches=False
    )
    return [row for row, keep in zip(trees, distance > reach, strict=True) if keep]


def scatter(out, spec, sites, jade):
    def grid(name):
        return np.fromfile(out / f"{name}.r8", "u1").reshape(SIZE, SIZE)

    h = (np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype(float) - 32768) * 0.04
    rng = np.random.default_rng(1492)
    xy = rng.uniform(-ORIGIN * STEP, ORIGIN * STEP, (1250000, 2))
    xy = xy[(sample(grid("Forest"), xy) > 100) & (sample(grid("slope"), xy) < 82)]
    line = np.vstack(spec["extra"])
    d = cKDTree(line[:, :2]).query(xy, workers=5)[0]
    bank, idx = cKDTree(jade[:, :2]).query(xy)
    clear = cKDTree([s["xyz"][:2] for s in sites["landmarks"]]).query(xy)[0]
    xy = xy[(d > 9) & (d < 290) & (bank > jade[idx, 3] / 2 + 6) & (clear > 90)]
    z = sample(h, xy)
    # Wind-pruned pine scrub in damp limestone folds, taller woods to windward.
    lee = smooth((xy[:, 0] - metres(380)) / (70 * atlas.UNIT))
    scrub = lee * smooth((210 - sample(grid("moisture"), xy).astype(float)) / 65)
    trees = [
        [
            ("pine" if alt > 95 or dry > 0.25 else rng.choice(["beech", "birch", "pine"])),
            round(x * 100),
            round(y * 100),
            round(alt * 100) - 32,
            int(rng.integers(360)),
            round(rng.uniform(0.64, 1.24) * (1 - 0.46 * dry), 2),
        ]
        for (x, y), alt, dry in zip(xy, z, scrub, strict=True)
        if 8 < alt < 315
    ]
    trees = clear_trees(trees, spec, sites)
    trees = baths.clear_trees(trees)
    print(len(trees), "trees")
    (out / "trees.json").write_text(json.dumps(trees))


def update_rides(info, spec):
    # Recalculate after deck projection. Keep the moor probe in the geometry only.
    paths = spec["routes"]
    roads_by_key = {road["key"]: road for road in spec["network"]["roads"]}
    for road in spec["network"]["roads"]:
        if road["key"] in SUMMITS or road["key"] == "ME":
            paths[road["key"]] = road["xyz"]
    info["rides"] = [
        ride_info(k, p, roads_by_key=roads_by_key) for k, p in paths.items() if k != "ME"
    ]


def main(out: Path):
    def read(name):
        return json.loads((out / f"{name}.json").read_text())

    info = read("info")
    assert info["asset_root"] == "/Game/World_v2"
    spec, sites = read("routes"), read("placements")
    bridges(out, spec, sites)
    city.write(out, spec)
    jade = np.array(read("jade")["samples"])
    water(out, jade)
    scatter(out, spec, sites, jade)
    update_rides(info, spec)
    for name, data in [("ride_routes", spec), ("ride_info", info), ("sites", sites)]:
        (out / f"{name}.json").write_text(json.dumps(data, separators=(",", ":")))


if __name__ == "__main__":
    main(OUT)
