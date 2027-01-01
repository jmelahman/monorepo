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
        points = np.array(part.positions).reshape(-1, 4, 3)[:, :, :2] / 100
        for quad in sh.convex_hull(sh.multipoints(points)):
            city.check_clear(plan.clear, quad)
    boats = [r["xyz"][:2] for r in plan.items if r["mesh"].startswith("boat_")]
    assert len(boats) >= 20 and terrain.sample(plan.h, np.array(boats)).max() < 0
