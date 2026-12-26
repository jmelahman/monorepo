"""Tests for the offline GIS-to-world converter (`scripts/osm_to_world.py`).

Uses only the small synthetic fixture in `tests/data/sample_loop/` (no real data, no downloads,
no Unreal).
"""

import json
import math
import sys
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
from PIL import Image  # noqa: E402

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import osm_to_world as otw  # noqa: E402
import route_regions  # noqa: E402

FIXTURE = HERE.parent / "tests" / "data" / "sample_loop"


def test_sample_loop_closed_oneway_bridges_tunnels_and_schemas(tmp_path):
    ride_out = tmp_path / "ride"
    plan_out = tmp_path / "plan"
    report = otw.convert(
        osm_path=FIXTURE / "roads.osm",
        dem_path=FIXTURE / "dem.asc",
        ride_out=ride_out,
        plan_out=plan_out,
        route_key="sample_loop",
        title="Sample Loop",
        region_name="Sample Park",
        direction="ccw",
        res=255,  # 2 * 127 + 1
        plan_res=129,
        extent_m=1200.0,
        max_grade=0.08,
        pad_m=10,
        anchor_m=10,
        smooth_m=5,
        buildings_path=FIXTURE / "buildings.geojson",
        expected_km=1.6,
        expected_climb_m=12.8,
        tolerance_pct=10.0,
    )

    assert report["winding"] == "ccw"
    assert report["bridges_count"] == 1
    assert report["tunnels_count"] == 1
    assert report["water_count"] == 1
    assert report["buildings_count"] == 2
    assert all(report["checks"].values())

    # Bridge smoothed out the deep trench under the road deck
    bridge_info = report["smoothing"]["bridges"][0]
    assert bridge_info["max_correction_m"] > 10.0

    # Tunnel smoothed out the raised overpass deck spike above the underpass
    tunnel_info = report["smoothing"]["tunnels"][0]
    assert tunnel_info["max_correction_m"] > 10.0

    # Outputs match make_world_level.py / climb_world.py / route_regions.py schemas
    info = json.loads((ride_out / "info.json").read_text())
    routes = json.loads((ride_out / "routes.json").read_text())
    assert info["size"] == 255
    assert (info["size"] - 1) % 127 == 0
    assert info["rides"][0]["closed"] is True
    assert info["keep_left"] < 0
    assert "island" in routes and "network" in routes
    pts = np.asarray(routes["island"], dtype=np.float64)
    assert pts.shape[1] == 3
    # Loop closes cleanly (last point to first point ~ 1 m step)
    wrap_gap = float(np.hypot(*(pts[0, :2] - pts[-1, :2])))
    assert wrap_gap < 2.5
    assert otw.loop_winding(pts[:, :2]) == "ccw"

    # Grades are smooth everywhere, including across the wrap seam
    dz = np.diff(np.r_[pts[:, 2], pts[0, 2]])
    ds = np.hypot(np.diff(np.r_[pts[:, 0], pts[0, 0]]), np.diff(np.r_[pts[:, 1], pts[0, 1]]))
    max_grade_1m = float(np.abs(dz / np.maximum(ds, 1e-6)).max())
    assert max_grade_1m <= 0.08 + 1e-3

    # Neither the -10 m trench nor the +18 m overpass spike survived in the ride profile
    assert pts[:, 2].min() > 14.0
    assert pts[:, 2].max() < 34.0

    # Heightmap round-trips cleanly
    raw_r16 = np.fromfile(ride_out / "height.r16", dtype="<u2").reshape(255, 255)
    decoded_m = (raw_r16.astype(np.float64) - 32768.0) * info["z_scale"] / 128.0 / 100.0
    assert 10.0 <= float(np.median(decoded_m)) <= 30.0

    # route_regions helper accepts generated info.json + routes.json directly
    bounds = route_regions.route_boundaries(info, routes)
    assert len(bounds) == 1
    assert bounds[0]["key"] == "sample_loop"

    # Plan dir matches make_chain.py schema
    assert (plan_out / "height.npy").exists()
    assert (plan_out / "weights.npz").exists()
    plan_roads = json.loads((plan_out / "roads.json").read_text())
    assert len(plan_roads["routes"]) == 1
    assert len(plan_roads["routes"][0]["xyz"]) == pytest.approx(len(pts) / 10.0, abs=3)
    plan_graph = json.loads((plan_out / "graph.json").read_text())
    assert len(plan_graph["edges"]) == 1
    plan_world = json.loads((plan_out / "world.json").read_text())
    assert plan_world["res"] == 129

    # Buildings converted from feet -> metres, water sampled at DEM surface height
    buildings = json.loads((ride_out / "buildings.json").read_text())
    assert buildings[0]["height_m"] == pytest.approx(328.08 * 0.3048, abs=0.1)
    water = json.loads((ride_out / "water.json").read_text())
    assert water[0]["name"] == "Sample Pond"
    assert 15.0 <= water[0]["surface_z_m"] <= 25.0


def test_oneway_contradicting_direction_fails():
    osm = otw.load_osm(FIXTURE / "roads.osm")
    with pytest.raises(ValueError, match="contradicting requested --direction cw"):
        otw.trace_closed_loop(osm, direction="cw")


def test_overpass_json_and_geotiff_input(tmp_path):
    # Minimal Overpass JSON loop with oneway=yes (CCW around origin)
    origin_lat, origin_lon = 40.0, -74.0
    dlat = 100.0 / otw.EARTH_M_PER_DEG
    dlon = 100.0 / (math.cos(math.radians(origin_lat)) * otw.EARTH_M_PER_DEG)
    elements = [
        {"type": "node", "id": 1, "lat": origin_lat - dlat, "lon": origin_lon + dlon},
        {"type": "node", "id": 2, "lat": origin_lat + dlat, "lon": origin_lon + dlon},
        {"type": "node", "id": 3, "lat": origin_lat + dlat, "lon": origin_lon - dlon},
        {"type": "node", "id": 4, "lat": origin_lat - dlat, "lon": origin_lon - dlon},
        {
            "type": "way",
            "id": 10,
            "nodes": [1, 2, 3],
            "tags": {"highway": "secondary", "oneway": "yes"},
        },
        {
            "type": "way",
            "id": 11,
            "nodes": [1, 4, 3],
            "tags": {"highway": "secondary", "oneway": "-1"},
        },
    ]
    osm_json = tmp_path / "loop.json"
    osm_json.write_text(json.dumps({"elements": elements}))

    # Simple single-band float32 TIFF with explicit --dem-bounds
    dem_arr = np.full((32, 32), 20.0, dtype=np.float32)
    dem_tif = tmp_path / "dem.tif"
    Image.fromarray(dem_arr, mode="F").save(dem_tif)

    ride_out = tmp_path / "ride_json"
    report = otw.convert(
        osm_path=osm_json,
        dem_path=dem_tif,
        ride_out=ride_out,
        direction="ccw",
        res=255,
        extent_m=600.0,
        dem_bounds=(
            origin_lon - 4 * dlon,
            origin_lat - 4 * dlat,
            origin_lon + 4 * dlon,
            origin_lat + 4 * dlat,
        ),
    )
    assert report["winding"] == "ccw"
    assert report["metrics"]["km"] == pytest.approx(0.8, abs=0.02)
    assert report["metrics"]["min_z_m"] == pytest.approx(20.0, abs=0.1)


def test_grade_smoothing_limits_steep_hill_across_seam():
    n = 400
    # Steep Gaussian hill centered right on index 0 (the closed loop wrap seam)
    idx = np.arange(n)
    dist = np.minimum(idx, n - idx)
    z_raw = 10.0 + 30.0 * np.exp(-((dist / 18.0) ** 2))
    bridge = np.zeros(n, dtype=bool)
    tunnel = np.zeros(n, dtype=bool)
    z_out, _ = otw.smooth_elevations(z_raw, bridge, tunnel, max_grade=0.07, smooth_m=4)
    dz = np.abs(np.diff(np.r_[z_out, z_out[0]]))
    assert float(dz.max()) <= 0.07 + 1e-3
    assert abs(float(z_out[0] - z_out[-1])) <= 0.07 + 1e-3


def test_expected_length_check_fails_when_outside_tolerance(tmp_path):
    rc = otw.main(
        [
            "--osm",
            str(FIXTURE / "roads.osm"),
            "--dem",
            str(FIXTURE / "dem.asc"),
            "--ride-out",
            str(tmp_path / "ride_fail"),
            "--res",
            "255",
            "--extent-m",
            "1200",
            "--expected-km",
            "9.8",
            "--tolerance-pct",
            "5",
        ]
    )
    assert rc == 1
