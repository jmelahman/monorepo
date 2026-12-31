"""Prepare isolated Inner Sound kit approaches, water, scatter and ride data after make_v2_1."""

import json
from pathlib import Path

import gltf_writer
import numpy as np
import road_mesh
from make_v2_1 import OUT
from scipy.spatial import cKDTree
from v2_1.roads import HALF, SUMMITS, ride_info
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


def water(out, jade, lake):
    # Split at the vertical reach: only the waterfall kit renders the drop.
    cut = np.argmin(np.diff(jade[:, 2])) + 1
    for name, p in [("Headwater", jade[:cut]), ("Estuary", jade[cut:])]:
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
    ids = {}
    for y, x in zip(*np.where(lake > 127), strict=True):
        quad = []
        for dx, dy in [(0, 0), (1, 0), (1, 1), (0, 1)]:
            k = (x + dx, y + dy)
            if k not in ids:
                xy = (np.array(k) - ORIGIN - 0.5) * STEP
                ids[k] = part.vertex([*(xy * 100), 10308], uv=xy / 10)
            quad.append(ids[k])
        part.quad(*quad)
    mesh.write(out / "Crater.gltf")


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
    trees = [
        [
            ("pine" if alt > 95 else rng.choice(["beech", "birch", "pine"])),
            round(x * 100),
            round(y * 100),
            round(alt * 100) - 32,
            int(rng.integers(360)),
            round(rng.uniform(0.64, 1.24), 2),
        ]
        for (x, y), alt in zip(xy, z, strict=True)
        if 8 < alt < 315
    ]
    print(len(trees), "trees")
    (out / "trees.json").write_text(json.dumps(trees))


def update_rides(info, spec):
    # Recalculate after deck projection. Keep the moor probe in the geometry only.
    paths = spec["routes"]
    for road in spec["network"]["roads"]:
        if road["key"] in SUMMITS or road["key"] == "ME":
            paths[road["key"]] = road["xyz"]
    info["rides"] = [ride_info(k, p) for k, p in paths.items() if k != "ME"]


def main(out: Path):
    def read(name):
        return json.loads((out / f"{name}.json").read_text())

    info = read("info")
    assert info["asset_root"] == "/Game/World_v2"
    spec, sites = read("routes"), read("placements")
    bridges(out, spec, sites)
    jade = np.array(read("jade")["samples"])
    water(out, jade, np.fromfile(out / "crater_lake.r8", "u1").reshape(SIZE, SIZE))
    scatter(out, spec, sites, jade)
    update_rides(info, spec)
    for name, data in [("ride_routes", spec), ("ride_info", info), ("sites", sites)]:
        (out / f"{name}.json").write_text(json.dumps(data, separators=(",", ":")))


if __name__ == "__main__":
    main(OUT)
