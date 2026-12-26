"""Tests for the offline GIS-to-world converter (`scripts/osm_to_world.py`).

Uses only the small synthetic fixture in `tests/data/sample_loop/` and in-memory synthetic graphs
(no real data, no downloads, no Unreal).
"""

import json
import math
import sys
import time
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
from PIL import Image  # noqa: E402
from PIL.TiffImagePlugin import ImageFileDirectory_v2  # noqa: E402

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import osm_to_world as otw  # noqa: E402
import route_regions  # noqa: E402

FIXTURE = HERE.parent / "tests" / "data" / "sample_loop"


def _write_geotiff(
    path: Path,
    arr: np.ndarray,
    *,
    x_min_edge: float,
    y_max_edge: float,
    dx: float,
    dy: float,
    epsg: int | None = None,
    vertical_unit_code: int | None = None,
    nodata: float | None = None,
) -> None:
    ifd = ImageFileDirectory_v2()
    ifd[33550] = (float(dx), float(dy), 0.0)  # ModelPixelScaleTag
    ifd[33922] = (0.0, 0.0, 0.0, float(x_min_edge), float(y_max_edge), 0.0)  # ModelTiepointTag
    if epsg is not None or vertical_unit_code is not None:
        entries: list[tuple[int, int, int, int]] = []
        if epsg is not None:
            key_id = 2048 if epsg in (4326, 4269) else 3072
            entries.append((key_id, 0, 1, int(epsg)))
        if vertical_unit_code is not None:
            entries.append((4099, 0, 1, int(vertical_unit_code)))
        flat = [1, 1, 0, len(entries)]
        for e in entries:
            flat.extend(e)
        ifd[34735] = tuple(flat)
    if nodata is not None:
        ifd[42113] = f"{nodata}\x00"
    Image.fromarray(arr.astype(np.float32), mode="F").save(path, tiffinfo=ifd)


def test_projection_formulas_match_published_control_points():
    # Published Empire State Building coordinates:
    #   WGS84:     40.74844 N, -73.98566 W
    #   UTM 18N:   585631.735 E, 4511326.927 N (maplabtech.com / gps-latitude-longitude.com)
    #   EPSG:2263: 988223.32 ftUS E, 211953.85 ftUS N (coordinate-converter.com / SPCS83 3104)
    lat, lon = 40.74844, -73.98566

    e_wgs, n_wgs = otw.latlon_to_utm18n(lat, lon, nad83=False)
    e_nad, n_nad = otw.latlon_to_utm18n(lat, lon, nad83=True)
    assert e_wgs == pytest.approx(585631.735, abs=0.05)
    assert n_wgs == pytest.approx(4511326.927, abs=0.05)
    assert e_nad == pytest.approx(585631.735, abs=0.05)
    assert n_nad == pytest.approx(4511326.927, abs=0.05)

    e_2263, n_2263 = otw.latlon_to_epsg2263(lat, lon)
    assert e_2263 == pytest.approx(988223.32, abs=0.05)
    assert n_2263 == pytest.approx(211953.85, abs=0.05)

    # Projection origins (exact analytical definitions)
    assert otw.latlon_to_epsg2263(40.0 + 10.0 / 60.0, -74.0) == pytest.approx(
        (984250.0, 0.0), abs=1e-6
    )
    assert otw.latlon_to_utm18n(0.0, -75.0) == pytest.approx((500000.0, 0.0), abs=1e-6)

    # Round-trips accurate to < 1 cm (< 1e-7 deg)
    rt_lat, rt_lon = otw.utm18n_to_latlon(e_nad, n_nad, nad83=True)
    assert rt_lat == pytest.approx(lat, abs=1e-7)
    assert rt_lon == pytest.approx(lon, abs=1e-7)
    rt_lat2, rt_lon2 = otw.epsg2263_to_latlon(e_2263, n_2263)
    assert rt_lat2 == pytest.approx(lat, abs=1e-7)
    assert rt_lon2 == pytest.approx(lon, abs=1e-7)


def test_projected_geotiff_epsg2263_ftus_and_utm18n_m(tmp_path):
    # Small loop around Empire State Building (40.74844, -73.98566)
    olat, olon = 40.74844, -73.98566
    dlat = 100.0 / otw.EARTH_M_PER_DEG
    dlon = 100.0 / (math.cos(math.radians(olat)) * otw.EARTH_M_PER_DEG)
    elements = [
        {"type": "node", "id": 1, "lat": olat - dlat, "lon": olon + dlon},
        {"type": "node", "id": 2, "lat": olat + dlat, "lon": olon + dlon},
        {"type": "node", "id": 3, "lat": olat + dlat, "lon": olon - dlon},
        {"type": "node", "id": 4, "lat": olat - dlat, "lon": olon - dlon},
        {
            "type": "way",
            "id": 10,
            "nodes": [1, 2, 3, 4, 1],
            "tags": {"highway": "secondary", "name": "Test Loop", "oneway": "yes"},
        },
    ]
    osm_json = tmp_path / "loop.json"
    osm_json.write_text(json.dumps({"elements": elements}))

    # 1) EPSG:2263 GeoTIFF with sloped heights in US survey feet (GeoKey 4099 = 9003)
    ec, nc = otw.latlon_to_epsg2263(olat, olon)
    cols = np.linspace(ec - 1000.0, ec + 1000.0, 41)
    rows = np.linspace(nc + 1000.0, nc - 1000.0, 41)  # north -> south
    _xx, yy = np.meshgrid(cols, rows, indexing="xy")
    # Linear slope in ftUS: 100 ftUS at south -> 200 ftUS at north (30.48 m -> 60.96 m)
    z_ftus = 100.0 + (yy - (nc - 1000.0)) / 2000.0 * 100.0
    tif_2263 = tmp_path / "dem_2263.tif"
    _write_geotiff(
        tif_2263,
        z_ftus,
        x_min_edge=float(cols[0] - 25.0),
        y_max_edge=float(rows[0] + 25.0),
        dx=50.0,
        dy=50.0,
        epsg=2263,
        vertical_unit_code=9003,
    )
    report = otw.convert(
        osm_path=osm_json,
        dem_path=tif_2263,
        ride_out=tmp_path / "ride_2263",
        name_filters=["Test Loop"],
        direction="ccw",
        res=255,
        extent_m=600.0,
        max_grade=0.25,
    )
    assert report["dem_crs"] == "epsg:2263"
    assert report["dem_z_unit"] == "ftus"
    # If CRS had been ignored, heights would have clamped flat to a single edge value.
    assert report["metrics"]["max_z_m"] - report["metrics"]["min_z_m"] > 8.0
    assert 35.0 <= report["metrics"]["min_z_m"] <= 46.0
    assert 46.0 <= report["metrics"]["max_z_m"] <= 56.0

    # 2) EPSG:26918 (NAD83 / UTM 18N metres) GeoTIFF with sloped heights in metres
    eu, nu = otw.latlon_to_utm18n(olat, olon, nad83=True)
    ucols = np.linspace(eu - 400.0, eu + 400.0, 41)
    urows = np.linspace(nu + 400.0, nu - 400.0, 41)
    uxx, _uyy = np.meshgrid(ucols, urows, indexing="xy")
    z_m = 20.0 + (uxx - (eu - 400.0)) / 800.0 * 40.0
    tif_utm = tmp_path / "dem_26918.tif"
    _write_geotiff(
        tif_utm,
        z_m,
        x_min_edge=float(ucols[0] - 10.0),
        y_max_edge=float(urows[0] + 10.0),
        dx=20.0,
        dy=20.0,
        epsg=26918,
    )
    report_u = otw.convert(
        osm_path=osm_json,
        dem_path=tif_utm,
        ride_out=tmp_path / "ride_26918",
        name_filters=["Test Loop"],
        direction="ccw",
        res=255,
        extent_m=600.0,
        max_grade=0.25,
    )
    assert report_u["dem_crs"] == "epsg:26918"
    assert report_u["dem_z_unit"] == "meters"
    assert report_u["metrics"]["max_z_m"] - report_u["metrics"]["min_z_m"] > 8.0


def test_refuses_unknown_crs_and_ambiguous_epsg2263_vertical_units(tmp_path):
    arr = np.full((16, 16), 10.0, dtype=np.float32)
    unknown = tmp_path / "unknown.tif"
    _write_geotiff(unknown, arr, x_min_edge=0.0, y_max_edge=160.0, dx=10.0, dy=10.0, epsg=9999)
    with pytest.raises(ValueError, match="unsupported CRS 'epsg:9999'"):
        otw.load_dem_tiff(unknown)

    missing_crs = tmp_path / "nocrs.tif"
    _write_geotiff(missing_crs, arr, x_min_edge=0.0, y_max_edge=160.0, dx=10.0, dy=10.0)
    with pytest.raises(ValueError, match="could not determine CRS"):
        otw.load_dem_tiff(missing_crs)

    no_z_unit = tmp_path / "2263_no_z.tif"
    _write_geotiff(
        no_z_unit,
        arr,
        x_min_edge=980000.0,
        y_max_edge=220000.0,
        dx=10.0,
        dy=10.0,
        epsg=2263,
    )
    with pytest.raises(ValueError, match="specify --dem-z-unit"):
        otw.load_dem_tiff(no_z_unit)


def test_loop_fails_when_outside_raster_or_on_nodata(tmp_path):
    olat, olon = 40.74844, -73.98566
    eu, nu = otw.latlon_to_utm18n(olat, olon, nad83=True)
    # Raster stops short east of the loop
    arr = np.full((21, 21), 20.0, dtype=np.float32)
    tif_small = tmp_path / "small.tif"
    _write_geotiff(
        tif_small,
        arr,
        x_min_edge=eu - 400.0,
        y_max_edge=nu + 200.0,
        dx=10.0,
        dy=10.0,
        epsg=26918,
    )
    dem = otw.load_dem_tiff(tif_small)
    with pytest.raises(ValueError, match=r"outside DEM bounds.*raster bounds="):
        dem.sample_world_xy(
            np.array([0.0, 50.0]),
            np.array([0.0, 0.0]),
            olat,
            olon,
            allow_outside=False,
            label="loop",
        )

    # Nodata hole directly under loop point
    arr_nd = np.full((21, 21), 20.0, dtype=np.float32)
    arr_nd[10, 10] = -9999.0
    tif_nd = tmp_path / "nodata.tif"
    _write_geotiff(
        tif_nd,
        arr_nd,
        x_min_edge=eu - 105.0,
        y_max_edge=nu + 105.0,
        dx=10.0,
        dy=10.0,
        epsg=26918,
        nodata=-9999.0,
    )
    dem_nd = otw.load_dem_tiff(tif_nd)
    with pytest.raises(ValueError, match=r"touch DEM nodata.*raster bounds="):
        dem_nd.sample_world_xy(
            np.array([0.0]),
            np.array([0.0]),
            olat,
            olon,
            allow_nodata=False,
            label="loop",
        )


def test_sample_loop_closed_oneway_bridges_tunnels_splits_and_multipolygon(tmp_path):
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
        way_ids={101, 102, 103, 104, 105, 106, 107, 108},
        direction="ccw",
        res=255,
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
    # 1 standalone pond + 1 multipolygon reservoir with island hole
    assert report["water_count"] == 2
    assert report["buildings_count"] == 2
    assert all(report["checks"].values())
    # Wider 1200 m landscape extends past 900 m DEM, reported cleanly
    assert report["landscape_fill"]["outside_pct"] > 0.0

    # Way 102 shares internal node 11 with Side Street (way 110)
    osm = otw.load_osm(FIXTURE / "roads.osm")
    road_ways = [w for w in osm.ways if "highway" in w.tags]
    split = otw.split_ways_at_shared_nodes(road_ways)
    w102_parts = [w for w in split if w.way_id == 102]
    assert len(w102_parts) == 2
    assert w102_parts[0].node_ids == [2, 11]
    assert w102_parts[1].node_ids == [11, 3]

    # Multipolygon water relation preserved inner ring as island hole
    water = json.loads((ride_out / "water.json").read_text())
    resv = next(w for w in water if w["name"] == "Sample Reservoir")
    assert len(resv["polygon"]) >= 4
    assert len(resv["holes"]) == 1
    assert len(resv["holes"][0]) >= 4

    # Bridge smoothed trench & tunnel smoothed overpass spike
    assert report["smoothing"]["bridges"][0]["max_correction_m"] > 10.0
    assert report["smoothing"]["tunnels"][0]["max_correction_m"] > 10.0

    info = json.loads((ride_out / "info.json").read_text())
    routes = json.loads((ride_out / "routes.json").read_text())
    assert info["size"] == 255
    assert (info["size"] - 1) % 127 == 0
    assert info["rides"][0]["closed"] is True
    assert info["keep_left"] < 0
    pts = np.asarray(routes["island"], dtype=np.float64)
    wrap_gap = float(np.hypot(*(pts[0, :2] - pts[-1, :2])))
    assert wrap_gap < 2.5
    assert otw.loop_winding(pts[:, :2]) == "ccw"

    dz = np.diff(np.r_[pts[:, 2], pts[0, 2]])
    ds = np.hypot(np.diff(np.r_[pts[:, 0], pts[0, 0]]), np.diff(np.r_[pts[:, 1], pts[0, 1]]))
    assert float(np.abs(dz / np.maximum(ds, 1e-6)).max()) <= 0.08 + 1e-3
    assert pts[:, 2].min() > 14.0
    assert pts[:, 2].max() < 34.0

    bounds = route_regions.route_boundaries(info, routes)
    assert len(bounds) == 1 and bounds[0]["key"] == "sample_loop"

    assert (plan_out / "height.npy").exists()
    assert (plan_out / "weights.npz").exists()
    plan_roads = json.loads((plan_out / "roads.json").read_text())
    assert len(plan_roads["routes"][0]["xyz"]) == pytest.approx(len(pts) / 10.0, abs=3)


def test_overpass_json_multipolygon_relation_with_island(tmp_path):
    doc = {
        "elements": [
            {"type": "node", "id": 1, "lat": 40.002, "lon": -74.002},
            {"type": "node", "id": 2, "lat": 40.002, "lon": -73.998},
            {"type": "node", "id": 3, "lat": 39.998, "lon": -73.998},
            {"type": "node", "id": 4, "lat": 39.998, "lon": -74.002},
            {"type": "node", "id": 10, "lat": 40.0005, "lon": -74.0005},
            {"type": "node", "id": 11, "lat": 40.0005, "lon": -73.9995},
            {"type": "node", "id": 12, "lat": 39.9995, "lon": -73.9995},
            {"type": "node", "id": 13, "lat": 39.9995, "lon": -74.0005},
            {"type": "way", "id": 101, "nodes": [1, 2, 3]},
            {"type": "way", "id": 102, "nodes": [3, 4, 1]},
            {"type": "way", "id": 103, "nodes": [10, 11, 12, 13, 10]},
            {
                "type": "relation",
                "id": 900,
                "members": [
                    {"type": "way", "ref": 101, "role": "outer"},
                    {"type": "way", "ref": 102, "role": "outer"},
                    {"type": "way", "ref": 103, "role": "inner"},
                ],
                "tags": {"type": "multipolygon", "natural": "water", "name": "JSON Lake"},
            },
        ]
    }
    p = tmp_path / "water.json"
    p.write_text(json.dumps(doc))
    osm = otw.load_osm(p)
    dem = otw.load_dem_asc(FIXTURE / "dem.asc")
    water = otw.extract_water(osm, 40.0, -74.0, dem)
    assert len(water) == 1
    assert water[0]["name"] == "JSON Lake"
    assert len(water[0]["holes"]) == 1
    assert len(water[0]["polygon"]) == 5


def test_oneway_bicycle_precedence_and_direction_mismatch():
    w_contra = otw.OsmWay(1, [1, 2], {"oneway": "yes", "oneway:bicycle": "no"})
    assert w_contra.oneway == 0
    w_bike_only = otw.OsmWay(2, [1, 2], {"oneway": "no", "oneway:bicycle": "yes"})
    assert w_bike_only.oneway == 1
    w_bike_rev = otw.OsmWay(3, [1, 2], {"oneway": "yes", "oneway:bicycle": "-1"})
    assert w_bike_rev.oneway == -1
    w_car = otw.OsmWay(4, [1, 2], {"oneway": "yes"})
    assert w_car.oneway == 1

    osm = otw.load_osm(FIXTURE / "roads.osm")
    with pytest.raises(ValueError, match="contradicting requested --direction cw"):
        otw.trace_closed_loop(osm, way_ids={101, 102, 103, 104, 105, 106, 107, 108}, direction="cw")


def test_name_filter_and_2000_way_grid_performance():
    # On the un-filtered sample (with Side Street at node 11), requiring no selector fails cleanly
    osm = otw.load_osm(FIXTURE / "roads.osm")
    with pytest.raises(ValueError, match="Ambiguous branch"):
        otw.trace_closed_loop(osm, direction="ccw")

    # Selecting by name filters cleanly ignores Side Street and Side Spur
    segs, _, winding = otw.trace_closed_loop(
        osm,
        name_filters=[
            "South Drive",
            "East Drive",
            "East Transverse Bridge",
            "North Hill Drive",
            "West Drive",
            "West Underpass",
        ],
        direction="ccw",
    )
    assert winding == "ccw"
    assert len(segs) >= 8

    # Build a synthetic 33x33 grid -> 2 * 33 * 32 = 2,112 road ways!
    n = 33
    olat, olon = 40.78, -73.96
    step_lat = 50.0 / otw.EARTH_M_PER_DEG
    step_lon = 50.0 / (math.cos(math.radians(olat)) * otw.EARTH_M_PER_DEG)
    nodes = {}
    for r in range(n):
        for c in range(n):
            nodes[r * n + c + 1] = (olat + r * step_lat, olon + c * step_lon)
    ways = []
    wid = 1
    for r in range(n):
        for c in range(n - 1):
            a, b = r * n + c + 1, r * n + c + 2
            ways.append(otw.OsmWay(wid, [a, b], {"highway": "residential", "name": f"Street {r}"}))
            wid += 1
    for r in range(n - 1):
        for c in range(n):
            a, b = r * n + c + 1, (r + 1) * n + c + 1
            ways.append(otw.OsmWay(wid, [a, b], {"highway": "residential", "name": f"Ave {c}"}))
            wid += 1
    assert len(ways) == 2112
    grid_osm = otw.OsmData(nodes=nodes, ways=ways)

    # 4 corner waypoints for a 500 m x 500 m CCW loop in the middle of the grid
    wps = [
        nodes[10 * n + 10 + 1],
        nodes[10 * n + 20 + 1],
        nodes[20 * n + 20 + 1],
        nodes[20 * n + 10 + 1],
    ]
    t0 = time.perf_counter()
    loop_segs, _, got_dir = otw.trace_closed_loop(grid_osm, waypoints=wps, direction="ccw")
    elapsed = time.perf_counter() - t0
    assert got_dir == "ccw"
    assert len(loop_segs) == 40
    assert elapsed < 3.0, f"2,112-way grid routing took {elapsed:.2f}s (expected < 3s)"


def test_grade_smoothing_limits_steep_hill_across_seam():
    n = 400
    idx = np.arange(n)
    dist = np.minimum(idx, n - idx)
    z_raw = 10.0 + 30.0 * np.exp(-((dist / 18.0) ** 2))
    z_out, _ = otw.smooth_elevations(
        z_raw, np.zeros(n, dtype=bool), np.zeros(n, dtype=bool), max_grade=0.07, smooth_m=4
    )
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
            "--way-ids",
            "101,102,103,104,105,106,107,108",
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
