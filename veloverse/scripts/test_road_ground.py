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


def test_frost_bay_banks_leave_sky_above_both_legs(tmp_path, monkeypatch):
    mwl = world(tmp_path, monkeypatch)
    # Two approaches across a 250 m high massif. The outer foot of the
    # mountain and the ridge between them must both recede from the road.
    x = np.arange(-400, 401)
    legs = [np.column_stack((x, np.full_like(x, y), np.full_like(x, 150))) for y in (-56, 56)]
    h = np.full((mwl.RES, mwl.RES), 400.0, np.float32)
    mwl.frost_gorge(h, legs)
    mid = mwl.RES // 2
    y = mwl.coords(np.arange(mid - 32, mid + 33))
    d = np.abs(np.abs(y) - 56)
    section = h[mid - 32 : mid + 33, mid]
    assert np.all(section <= 150 + d * 0.9 + 1)
    assert section[32] > 165  # a low spur, not a flat floor
    assert np.max(np.abs(np.diff(section))) < 1.5 * mwl.SPACING
    assert h[mid + 100, mid] == 400
