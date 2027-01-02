"""Cay contracts. Set OC_V2_OUT to include the exported landscape and full road survey."""

import json
import os
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
sh = pytest.importorskip("shapely")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
cay = pytest.importorskip("v2_1.cay")
shore = pytest.importorskip("v2_1.shore")
terrain = pytest.importorskip("v2_1.terrain")
city = pytest.importorskip("v2_1.city")


def test_lee_face_steeper_than_windward_sand():
    # Long transect, not a single lucky pair of raster samples.
    z = shore.ridges(np.arange(3800, 4400, 0.25), 2450)
    rise = np.diff(z) / 0.25
    assert np.ptp(z) > 9
    assert (rise > 0).sum() > 3 * (rise < 0).sum()
    assert np.quantile(rise, 0.02) < -0.54
    assert rise.max() < 0.20


def test_well_and_kilns_are_not_the_old_dry_ellipse():
    assert shore.radius(*shore.WELL) == 0
    assert terrain.oasis(543.4, 473.9) == 0
    assert terrain.oasis(*(shore.WELL / terrain.a.UNIT + 300)) == 1
    assert terrain.dune_pocket(*(shore.K / terrain.a.UNIT + 300), 0) == 0


@pytest.fixture(scope="module")
def survey():
    if not os.getenv("OC_V2_OUT"):
        pytest.skip("Set OC_V2_OUT to an isolated Inner Sound make")
    out = Path(os.environ["OC_V2_OUT"])
    spec = json.loads((out / "routes.json").read_text())
    lines = {r["key"]: np.array(r["xyz"]) for r in spec["network"]["roads"]}
    return out, spec, lines


def test_shore_does_not_move_interpolation_cells(survey):
    _, spec, _ = survey
    lines = {
        r["key"]: np.array(p) for r, p in zip(spec["network"]["roads"], spec["extra"], strict=True)
    }
    h = np.full((terrain.SIZE, terrain.SIZE), 5, dtype="f")
    shore.cut(h, lines, terrain.STEP, terrain.HALF)
    # Query just the cells within a diagonal of the wearing course. A
    # single bounding box around the whole winding DK loop is very costly.
    y, x = np.where(h != 5)
    cells = sh.STRtree(sh.points((np.c_[x, y] - terrain.HALF) * terrain.STEP))
    for row in spec["network"]["roads"] + spec["network"]["turns"]:
        p = np.array(row["xyz"])[:, :2]
        for i in range(0, len(p) - 1, 32):
            assert not cells.query(
                sh.LineString(p[i : i + 33]),
                predicate="dwithin",
                distance=city.HALF + terrain.STEP * 2**0.5,
            ).size
    for pad in spec["junctions"].values():
        assert not cells.query(
            sh.Polygon(pad["curb"]), predicate="dwithin", distance=terrain.STEP * 2**0.5
        ).size


def test_paint_and_water_at_saddle(survey):
    out, _, lines = survey

    def plane(name):
        return np.memmap(
            out / f"{name}.r8", dtype="u1", mode="r", shape=(terrain.SIZE, terrain.SIZE)
        )

    h = (
        np.fromfile(out / "height.r16", "<u2").reshape(terrain.SIZE, terrain.SIZE).astype(float)
        - 32768
    ) * 0.04
    info = json.loads((out / "info.json").read_text())
    base = Path("base_layers") if "extra_layers" in info else Path()
    assert np.all(sum(plane(base / k).astype("u2") for k in info["layers"]) == 255)
    for key in ("CR", "CK", "DK", "KD"):
        p = lines[key][:, :2]
        normal = np.gradient(p, axis=0)[:, ::-1] * [-1, 1]
        for side in (-1, 1):
            assert terrain.sample(plane("Verge"), p + side * 4 * normal).min() == 255
            if key == "CK":
                run = slice(850, 3000)
                # Even through the village there is water within 85 m.
                assert terrain.sample(h, p[run] + side * 85 * normal[run]).max() < 0
                assert terrain.sample(plane("Verge"), p[run] + side * 21 * normal[run]).min() == 255
                # Check the whole dressed cross-section for green seams, not
                # just the terrain stage or a handful of shoulder probes.
                for layer in ["Grass", "Forest", *info.get("extra_layers", [])]:
                    for depth in range(0, 25, 2):
                        xy = p[run] + side * depth * normal[run]
                        assert not terrain.sample(plane(layer), xy).any()
    assert terrain.sample(h, shore.WELL[None, :])[0] < shore.LEVEL - 1
    assert terrain.sample(plane("Verge"), np.array([[4327, 3091]]))[0] == 255


def test_schedule_foundations_clearance_and_zones(survey, tmp_path):
    out, spec, lines = survey
    (tmp_path / "height.r16").symlink_to((out / "height.r16").resolve())
    plan = cay.write(tmp_path, spec)
    first = [(tmp_path / name).read_bytes() for name in ("cay.json", "Cay.gltf")]
    cay.write(tmp_path, spec)
    assert first == [(tmp_path / name).read_bytes() for name in ("cay.json", "Cay.gltf")]
    assert len(plan.lots) >= 40
    exclusion = sh.STRtree(plan.exclusions())
    for lot in plan.lots:
        assert exclusion.query(lot, predicate="within").size
        city.check_clear(plan.clear, lot)
        assert city.foundation(plan.h, lot) > 1
    for key, station in (("CR", 200), ("CK", 610), ("CK", 1140), ("CK", 3240)):
        xy, _, _ = plan.station(key, station, 4.5)
        assert exclusion.query(sh.Point(xy + plan.origin), predicate="within").size
    if (out / "ground_cover.json").exists():
        cover = json.loads((out / "ground_cover.json").read_text())
        trees = json.loads((out / "trees.json").read_text())
        for rows in ([r["xyz_cm"][:2] for r in cover], [r[1:3] for r in trees]):
            xy = np.array(rows) / 100
            assert not exclusion.query(sh.points(xy), predicate="intersects").size
            verge = np.memmap(out / "Verge.r8", dtype="u1", mode="r", shape=plan.h.shape)
            assert not terrain.sample(verge, xy).any()
    # A level cap along the descending quay can hide the whole channel.
    # Check the eye-to-water ray over both the terrain and the stone steps.
    stone = np.array(plan.paving.parts["stone"].positions) / 100
    for key, side, station in (("CR", -1, 238), ("CR", -1, 340), ("CK", 1, 170)):
        eye = lines[key][station] + [0, 0, 1.6]
        _, _, yaw = plan.station(key, station, 0)
        tangent, normal = city.axes(yaw)
        across = normal * side
        d = np.arange(1, 64)
        assert np.all(terrain.sample(plan.h, eye[:2] + d[:, None] * across) < eye[2] * (1 - d / 63))
        offset = stone[:, :2] - eye[:2]
        near = (abs(offset @ tangent) < 5) & (offset @ across > 0)
        assert near.any()
        assert np.all(stone[near, 2] < eye[2] * (1 - offset[near] @ across / 63))
    for part in plan.paving.parts.values():
        vertices = np.array(part.positions)[:, :2] / 100
        triangles = vertices[part.indices].reshape(-1, 3, 2)
        # Includes vertical faces (lines in plan) and stems as well as tops.
        shapes = sh.convex_hull(sh.multipoints(triangles))
        for tree, d in zip(plan.clear, (city.HALF + 0.25, 0.25), strict=True):
            assert not tree.query(shapes, predicate="dwithin", distance=d).size
    items = plan.items

    def sites(key):
        return np.array([row["xyz"][:2] for row in items if key in row["mesh"]])

    assert len(sites("market_stall")) >= 30
    assert terrain.sample(plan.h, sites("boat_dinghy")).max() < 0
    assert not any("hydrangea" in row["mesh"] for row in items)
    pine = sites("Torrey_Pine")
    grass = np.memmap(out / "Grass.r8", dtype="u1", mode="r", shape=plan.h.shape)
    assert len(pine) >= 50 and terrain.sample(grass, pine).min() > 220
    for name in ("palm", "rush", "giant_reed"):
        dist = np.linalg.norm(sites(name) - shore.WELL, axis=1)
        assert (dist < 35).sum() >= 8
        assert not ((dist >= 35) & (dist < 1500)).any()
    marram = np.linalg.norm(sites("marram") - shore.WELL, axis=1)
    assert marram.min() >= 35
    assert (marram < 65).sum() > ((marram >= 65) & (marram < 95)).sum() > 20
