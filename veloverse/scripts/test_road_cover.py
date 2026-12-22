"""Every metre of every ride has road surface (road_cover.py). OC_SRC names the built world."""

import importlib.util
import os
from pathlib import Path

import pytest

# The generators have a separate uv environment; the monorepo's default pytest does not.
np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
pytest.importorskip("shapely")

import road_cover  # noqa: E402
import road_mesh  # noqa: E402

BUILT = Path(os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub"))
# A straight 600 m dirt path, a bridge from 200 to 400 m, over sand from 100 to 500 m.
LINE = [(float(x), 0.0, 20.0) for x in range(601)]
BRIDGE = (200, 400)


@pytest.fixture
def world(tmp_path, monkeypatch):
    """make_world_level, writing its road pieces to tmp_path."""
    (tmp_path / "world.json").write_text('{"extent_m": 28448}')
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    monkeypatch.setenv("OC_RIDE_OUT", str(tmp_path))
    spec = importlib.util.spec_from_file_location(
        "world_for_road_test", Path(__file__).with_name("make_world_level.py")
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_bridge_over_a_sandy_seabed_keeps_its_road(world, tmp_path):
    sand = np.zeros(len(LINE), bool)
    sand[100:501] = True
    count = {"asphalt": 0, "path": 0, "bridge": 0, "trail": 0}
    centre = [(x * 100, y * 100, z * 100) for x, y, z in LINE]
    world.mesh_run(centre, 0, 600, "path", [BRIDGE], count, sand=sand)

    pieces = sorted(tmp_path.glob("road_*.gltf"))
    # Only the sand ashore is the ground's to draw; without that it is all a gap.
    assert road_cover.gaps({"ride": LINE}, pieces) == {"ride": [(100, 199), (401, 500)]}
    ashore = road_cover.runs(world.ground_drawn(sand, [BRIDGE]))
    assert road_cover.gaps({"ride": LINE}, pieces, {"ride": ashore}) == {}


def test_a_missing_stretch_is_reported(tmp_path):
    centre = [(x * 100, 0.0, 2000.0) for x in range(301)]
    for i, part in enumerate((centre[:101], centre[150:])):
        road_mesh.road_pieces(part, 175.0)[0].write(tmp_path / f"road_asphalt_{i:03d}.gltf")

    found = road_cover.gaps({"ride": LINE[:301]}, sorted(tmp_path.glob("road_*.gltf")))

    assert found == {"ride": [(101, 149)]}


@pytest.mark.skipif(not (BUILT / "routes.json").exists(), reason="no built world (run inside vv)")
def test_built_routes_have_road_surface_all_the_way():
    assert road_cover.built_gaps(BUILT) == {}
