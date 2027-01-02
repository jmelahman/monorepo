"""Lakefront contract tests. Set OC_V2_OUT after make to exercise the real graded survey."""

import json
import os
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
sh = pytest.importorskip("shapely")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
city = pytest.importorskip("v2_1.city")
terrain = pytest.importorskip("v2_1.terrain")


def test_foundations_check_interior_and_edges():
    h = np.full((terrain.SIZE, terrain.SIZE), 4, dtype="f")
    lot = city.footprint([0, 0], 38, 36, 26)
    assert city.foundation(h, lot) == 4
    for alt in (0, 4.5):
        h[terrain.HALF, terrain.HALF] = alt
        with pytest.raises(ValueError, match="foundation"):
            city.foundation(h, lot)
    h.fill(-1)
    with pytest.raises(ValueError, match="foundation"):
        city.foundation(h, lot)


def test_clearance_is_to_rotated_edges_and_turns_not_just_origins():
    network = dict(
        roads=[dict(xyz=[[0, 0, 0], [40, 0, 0]])], turns=[dict(xyz=[[40, 0, 0], [40, 40, 0]])]
    )
    spec = dict(network=network, junctions={"H": dict(curb=[[40, 40], [45, 42], [40, 46]])})
    index = city.reserves(spec)
    city.check_clear(index, city.footprint([15, 12], 45, 8, 10))
    for centre in ([15, 8], [32, 20], [48, 45]):
        with pytest.raises(ValueError, match="encroachment"):
            city.check_clear(index, city.footprint(centre, 45, 8, 10))


def test_lakefront_repeatable_and_clear(tmp_path):
    if not os.getenv("OC_V2_OUT"):
        pytest.skip("Set OC_V2_OUT to the isolated make_v2_1 survey")
    out = Path(os.environ["OC_V2_OUT"])
    spec = json.loads((out / "routes.json").read_text())
    (tmp_path / "height.r16").symlink_to((out / "height.r16").resolve())
    plan = city.write(tmp_path, spec)
    paths = [tmp_path / "lakefront.json", tmp_path / "Lakefront.gltf"]
    first = [p.read_bytes() for p in paths]
    city.write(tmp_path, spec)
    assert first == [p.read_bytes() for p in paths]
    assert len(plan.lots) >= 40
    for lot in plan.lots:
        city.check_clear(plan.clear, lot)
        assert city.foundation(plan.h, lot) > 1
    lamps = sh.points([r["xyz"][:2] for r in plan.items if r["mesh"] == city.LAMP])
    assert not sh.STRtree(plan.lots).query(lamps, predicate="dwithin", distance=0.8).size
    # Also catch any future generated paving that bypasses Plan.slab.
    for part in plan.paving.parts.values():
        points = np.array(part.positions)[part.indices, :2].reshape(-1, 3, 2) / 100
        for triangle in sh.convex_hull(sh.multipoints(points)):
            city.check_clear(plan.clear, triangle)
    boats = [r["xyz"][:2] for r in plan.items if r["mesh"].startswith("boat_")]
    assert len(boats) >= 20 and terrain.sample(plan.h, np.array(boats)).max() < 0
    # The quay follows the first straight, and the fairway runs through to the inlet.
    hw = plan.lines["HW"][:529, :2]
    distance = city.basin.QUAY - hw @ city.basin.FRAME[1] - city.HALF
    assert 12 <= distance.min() <= distance.max() <= 25
    channel = plan.origin + np.array([city.quay(308, t) for t in range(30, 385)])
    assert terrain.sample(plan.h, channel).max() < -2


def test_paved_covers_paving_once_and_leaves_the_rest():
    paving = city.gltf_writer.Mesh()
    paving.box("concrete", np.array([1000, 1000, 400]), np.array([2000, 1200, 100]))
    paving.box("asphalt", np.array([1000, 3000, 400]), np.array([600, 600, 100]), 45)
    cells = [
        (i, j)
        for x, y, w, d in city.paved(paving)
        for i in range(x, x + w)
        for j in range(y, y + d)
    ]
    assert len(cells) == len(set(cells))
    assert {(i, j) for i, j in cells if j < 9} == {(i, j) for i in range(10) for j in range(2, 8)}
    # The turned square fills a four by four block but for its corners.
    block = {(i, j) for i in range(3, 7) for j in range(13, 17)}
    assert {c for c in cells if c[1] > 9} == block - {(3, 13), (6, 13), (3, 16), (6, 16)}


def test_city_paving_header_is_current():
    if not os.getenv("OC_V2_OUT"):
        pytest.skip("Set OC_V2_OUT to the isolated make_v2_1 survey")
    import make_city_paving

    assert make_city_paving.HEADER.read_text() == make_city_paving.text(
        Path(os.environ["OC_V2_OUT"])
    ), "run make_city_paving.py"


def test_basin_preserves_road_cells_and_hides_bank():
    if not os.getenv("OC_V2_OUT"):
        pytest.skip("Set OC_V2_OUT to the isolated make_v2_1 survey")
    from v2_1 import basin

    out = Path(os.environ["OC_V2_OUT"])
    spec = json.loads((out / "routes.json").read_text())
    lines = {r["key"]: np.array(r["xyz"]) for r in spec["network"]["roads"]}
    h = np.full((terrain.SIZE, terrain.SIZE), 5, dtype="f")
    basin.cut(h, lines, terrain.STEP, terrain.HALF)
    y, x = np.where(h != 5)
    changed = (np.c_[x, y] - terrain.HALF) * terrain.STEP
    # Include landscape cells whose corners interpolate onto a road or turn.
    roads, pads = city.reserves(spec)
    points = sh.points(changed)
    assert not roads.query(
        points, predicate="dwithin", distance=city.HALF + terrain.STEP * 2**0.5
    ).size
    assert not pads.query(points, predicate="dwithin", distance=terrain.STEP * 2**0.5).size

    # Check every vertex of every mixed dry/submerged cell against actual
    # wall boxes. The seaward end is open to the existing deep inlet.
    plan = city.Plan(h, spec)
    plan.marina()
    walls = []
    for box in np.array(plan.paving.parts["concrete"].positions).reshape(-1, 24, 3) / 100:
        if box[:, 2].min() < -5 and box[:, 2].max() > 4.5:
            walls.append(sh.MultiPoint(box[:, :2]).convex_hull)
    wet = h < 0
    edge = terrain.nd.maximum_filter(wet, 3) != terrain.nd.minimum_filter(wet, 3)
    y, x = np.where(edge)
    bank = (np.c_[x, y] - terrain.HALF) * terrain.STEP
    bank = bank[(bank - plan.origin) @ basin.FRAME[1] < 340]
    assert len(bank) > 500
    assert sh.intersects_xy(sh.union_all(walls), *bank.T).all()
