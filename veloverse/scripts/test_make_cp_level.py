"""make_cp_level.py and the converter options it relies on, on small synthetic data."""

import json
import struct

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("shapely")

import gltf_writer  # noqa: E402
import make_cp_level as cp  # noqa: E402
import oc_map  # noqa: E402
import osm_to_world as otw  # noqa: E402
from shapely.geometry import Polygon  # noqa: E402

LAT, LON = 40.78, -73.97
LAYERS = ["Grass", "Forest", "Rock", "Snow", "Desert", "Sand", "Dirt", "Verge", "Heath", "Litter"]


def latlon(x, y):
    """Local metres (X east, Y south) back to degrees, to write synthetic OSM."""
    ref_x, ref_y = otw.latlon_to_xy(LAT + 0.01, LON + 0.01, LAT, LON)
    return LAT - y * 0.01 / -ref_y, LON + x * 0.01 / ref_x


def way(ident, ring, tags):
    """The way and its nodes, closed."""
    ids = [ident * 100 + i for i in range(len(ring) - 1)]
    nodes = [
        {"type": "node", "id": n, "lat": lat, "lon": lon}
        for n, (lat, lon) in zip(ids, (latlon(x, y) for x, y in ring[:-1]), strict=True)
    ]
    return [*nodes, {"type": "way", "id": ident, "tags": tags, "nodes": [*ids, ids[0]]}]


def square(cx, cy, r):
    return [
        (cx - r, cy - r),
        (cx + r, cy - r),
        (cx + r, cy + r),
        (cx - r, cy + r),
        (cx - r, cy - r),
    ]


def test_triangles_keep_area_outside_holes():
    poly = Polygon(square(0, 0, 10), [square(0, 0, 4)])
    area = sum(Polygon(t).area for t in cp.triangles(poly))
    assert area == pytest.approx(poly.area)


def test_block_faces_point_outwards():
    part = gltf_writer.Part()
    cp.add_block(part, Polygon(square(0, 0, 5)), 0.0, 20.0, (0.0, 0.0))
    pos = np.array(part.positions)
    tris = np.array(part.indices).reshape(-1, 3)
    a, b, c = pos[tris[:, 0]], pos[tris[:, 1]], pos[tris[:, 2]]
    out = np.cross(b - a, c - a)
    nor = np.array(part.normals)[tris[:, 0]]
    assert (np.einsum("ij,ij->i", out, nor) > 0).all()
    assert pos[:, 2].max() == pytest.approx(2000.0)


def test_wall_uvs_count_bays_and_floors():
    part = gltf_writer.Part()
    cp.add_block(part, Polygon(square(0, 0, 6)), -1.0, 34.0, (0.0, 0.0), ground=0.0)
    uv = np.array(part.uvs)[:4]
    assert uv[:, 0].max() == 4  # a 12 m wall in 3 m bays
    assert uv[:, 1].max() == pytest.approx(10)  # 34 m in 3.4 m floors
    assert uv[:, 1].min() < 0  # the footing is under the first floor


def test_parapets_run_on_over_a_drop():
    h = np.zeros((64, 64))
    line = np.array([[x, 0.0, 0.5] for x in range(-100, 100)], float)
    h[:, 32:36] = -8.0  # low ground just past the deck (x 0..28 m from the middle)
    ((first, last),) = cp.parapet_runs(line, [[80, 95]], h, 7.0, 4.0)
    assert first == 80 - cp.BRIDGE_PAD
    assert last > 95 + cp.BRIDGE_PAD


def test_asset_root_refuses_other_levels(tmp_path):
    assert oc_map.asset_root(str(tmp_path), "/Game/World/L_World") is None
    (tmp_path / "info.json").write_text(json.dumps({"asset_root": "/Game/CentralPark"}))
    assert oc_map.asset_root(str(tmp_path), "/Game/CentralPark/L_Park") == "/Game/CentralPark"
    for level in ("/Game/World/L_World", "/Game/CentralParkOld/L_Park"):
        with pytest.raises(ValueError):
            oc_map.asset_root(str(tmp_path), level)


def test_level_from_synthetic_data(tmp_path):
    ride, out = tmp_path / "ride", tmp_path / "out"
    ride.mkdir()
    size, spacing = 128, 7.0
    half = (size - 1) / 2 * spacing
    (ride / "info.json").write_text(
        json.dumps(
            {
                "size": size,
                "spacing": spacing * 100,
                "z_scale": 512,
                "road_half": 4.0,
                "origin_lat": LAT,
                "origin_lon": LON,
                "layers": LAYERS,
            }
        )
    )
    np.full(size * size, 32768 + int(10 * 100 * 128 / 512), "<u2").tofile(ride / "height.r16")
    loop = [[200 * np.cos(a), -200 * np.sin(a), 10.0] for a in np.linspace(0, 2 * np.pi, 1257)[:-1]]
    (ride / "routes.json").write_text(
        json.dumps({"routes": {"full_loop": loop}, "bridges": [], "tunnels": []})
    )
    lakes = [
        {"name": "High", "surface_z_m": 9.0, "polygon": square(-60, 0, 40), "holes": []},
        {"name": "Low", "surface_z_m": 4.0, "polygon": square(60, 0, 40), "holes": []},
    ]
    (ride / "water.json").write_text(json.dumps(lakes))
    (ride / "buildings.json").write_text(
        json.dumps([{"height_m": 30.0, "ground_m": 10.0, "polygon": square(340, 0, 15)}])
    )
    (ride / "nodata.r8").write_bytes(struct.pack("B", 0) * size * size)
    osm = tmp_path / "osm.json"
    park = way(1, square(0, 0, 300), {"leisure": "park", "name": "Central Park"})
    wood = way(2, square(0, 110, 50), {"natural": "wood"})
    osm.write_text(json.dumps({"elements": [*park, *wood]}))

    cp.build(ride, osm, out)

    info = json.loads((out / "info.json").read_text())
    assert info["asset_root"] == "/Game/CentralPark"
    assert info["ride"]["closed"]
    assert info["ride"]["stretches"][0][1] == pytest.approx(2 * np.pi * 200, abs=5)
    h = np.fromfile(out / "height.r16", "<u2").reshape(size, size).astype(float)
    h = (h - 32768) * 512 / 128 / 100

    def at(x, y):
        return h[round((y + half) / spacing), round((x + half) / spacing)]

    assert at(-60, 0) < 9.0 and at(60, 0) < 4.0  # each bed under its own surface
    feats = json.loads((out / "features.json").read_text())
    water = [i for i in feats["items"] if i[0] == "Water"]
    assert sorted(i[4] for i in water) == [400, 900]
    assert any(i[0] == "Skyline" for i in feats["items"])
    assert set(feats["facades"]) >= set(cp.MASONRY) | set(cp.TOWER)
    trees = json.loads((out / "trees.json").read_text())
    assert any(abs(t[1]) < 5000 and 6000 < t[2] < 16000 for t in trees)
    radius = [np.hypot(t[1], t[2]) / 100 for t in trees]
    assert min(abs(r - 200) for r in radius) >= 6.5  # clear of the road
    assert list(out.glob("road_asphalt_*.gltf"))
    assert half > 300
    assert "OpenStreetMap contributors" in (out / "credits.txt").read_text()


def test_dem_mask_marks_nodata_and_outside():
    nodata = np.zeros((5, 5), bool)
    nodata[2, 3] = True
    dem = otw.DemGrid(np.zeros((5, 5), np.float32), nodata, -2.0, 2.0, 1.0, 1.0, "local_meters")
    mask = dem.filled_world_xy(np.array([0.0, 1.0, 9.0]), np.array([0.0, 0.0, 0.0]), LAT, LON)
    assert mask.tolist() == [False, True, True]


def test_buildings_read_nyc_feet(tmp_path):
    ring = [latlon(x, y)[::-1] for x, y in square(0, 0, 10)]
    feature = {
        "properties": {"height_roof": "100", "ground_elevation": "50"},
        "geometry": {"type": "Polygon", "coordinates": [ring]},
    }
    path = tmp_path / "b.geojson"
    path.write_text(json.dumps({"features": [feature]}))
    (building,) = otw.extract_buildings(path, LAT, LON, 1000.0)
    assert building["height_m"] == pytest.approx(30.48)
    assert building["ground_m"] == pytest.approx(15.24)


def test_border_walls_the_park_edge_beside_the_road(tmp_path):
    park = Polygon([(-100, -600), (100, -600), (100, 600), (-100, 600)])
    road = cp.LineString([(80, -250), (80, 250)])
    h = np.zeros((101, 101), np.float32)
    runs = cp.border_runs(park, road)
    ((pts, away),) = runs
    np.testing.assert_allclose(pts[:, 0], 100, atol=1e-6)
    np.testing.assert_allclose(away[1:-1], [[1, 0]] * (len(away) - 2), atol=1e-6)
    found = cp.border(runs, h, 7.0, tmp_path)
    assert found["ParkWall"] and found["Streets"]
    stems = cp.street_trees(np.random.default_rng(1), runs, h, 7.0)
    assert stems and all(s[1] == 10000 + cp.STREET_TREE_OUT * 100 for s in stems)
