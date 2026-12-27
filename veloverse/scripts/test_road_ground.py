"""road_ground and make_world_level.clear_points: no road stands over missing ground."""

import importlib.util
import os
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
import road_ground  # noqa: E402

ROAD = [[x, 0.0, 10.0] for x in range(-40, 41)]


def ground(res=41, z=10.0):
    return np.full((res, res), z)


def test_a_pit_beside_the_road_is_found():
    h = ground()
    h[20, 18:23] = 2.0  # under the road around x 0
    found = road_ground.holes(h, 7.0, [ROAD])
    assert len(found) == 1 and found[0][3] == pytest.approx(8.0)
    assert not road_ground.holes(h, 7.0, [ROAD], decks=ROAD)


def world(tmp_path, monkeypatch):
    """make_world_level on a small empty world (it reads its plan and grid when imported)."""
    pytest.importorskip("shapely")
    pytest.importorskip("PIL")
    (tmp_path / "world.json").write_text('{"extent_m": 7112.0, "islands": []}')
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    monkeypatch.setenv("OC_RES", "1017")
    path = Path(__file__).with_name("make_world_level.py")
    spec = importlib.util.spec_from_file_location("road_ground_world", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_clearing_never_digs_far_under_the_road(tmp_path, monkeypatch):
    mwl = world(tmp_path, monkeypatch)
    # A bank 4 m over the road beside ground level with it, as where another road's carve ran by.
    h = np.full((mwl.RES, mwl.RES), 10.0, np.float32)
    mid = mwl.RES // 2
    h[mid + 1 :, :] = 14.0
    p = np.array([[x, mwl.SPACING * 0.5] for x in np.arange(-20.0, 20.0)])
    mwl.clear_points(h, p, np.full(len(p), 10.0))
    patch = h[mid - 3 : mid + 4, mid - 3 : mid + 4]
    assert patch.min() >= 10.0 - 0.14 - mwl.CLEAR_DIG - 1e-3


def test_built_world_has_ground_under_its_roads():
    src = Path(os.environ.get("OC_SRC") or "/workspace/ue/world_gen/ride_hub")
    if not (src / "height.r16").exists():
        pytest.skip(f"no built world at {src}")
    found = road_ground.built_holes(src)
    assert not found, road_ground.describe(found)
