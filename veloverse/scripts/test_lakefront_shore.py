"""The shore of land left past the lakefront's cut: a smooth beach, not the grid's square teeth."""

import importlib.util
import json
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
ndimage = pytest.importorskip("scipy.ndimage")
pytest.importorskip("PIL")
pytest.importorskip("shapely")


@pytest.fixture
def mwl(tmp_path, monkeypatch):
    (tmp_path / "world.json").write_text(json.dumps({"extent_m": 7112.0, "islands": []}))
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    monkeypatch.setenv("OC_RIDE_OUT", str(tmp_path))
    monkeypatch.setenv("OC_RES", "1017")
    path = Path(__file__).with_name("make_world_level.py")
    spec = importlib.util.spec_from_file_location("lakefront_shore_world", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def cut_slanting_road(mwl, angle):
    """A road slanting across the grid at `angle`, water to one side of it from 75 m out; the
    ground between is what a road that bent inland leaves. Returns (h before, h after, sample)."""
    a = np.radians(angle)
    along, out = np.array([np.cos(a), np.sin(a)]), np.array([-np.sin(a), np.cos(a)])
    xy = mwl.coords(np.arange(mwl.RES))
    x, y = np.meshgrid(xy, xy)
    offset = x * out[0] + y * out[1]
    # A little higher inland, so water_side() takes the side the channel is on.
    before = np.where(offset < 0.0, 3.4, np.where(offset < 75.0, 3.3, -6.0))
    xyz = np.column_stack([np.outer(np.arange(-600.0, 601.0, 10.0), along), np.full(121, 3.0)])
    h = before.copy()
    cut = np.zeros(h.shape, bool)
    assert mwl.lakefront_cut(h, xyz, np.zeros(h.shape, np.uint8), cut) == 1.0
    mwl.drop_scraps(h, cut)

    def sample(s, d):
        p = np.multiply.outer(s, along) + np.multiply.outer(d, out)
        rc = np.moveaxis(p[..., ::-1] / mwl.SPACING + mwl.HALF, -1, 0)
        return ndimage.map_coordinates(h, rc, order=1)

    return before, h, sample, offset


@pytest.mark.parametrize("angle", [12.0, 27.0, 40.0])
def test_the_path_side_shore_is_a_smooth_beach(mwl, angle):
    before, h, sample, offset = cut_slanting_road(mwl, angle)
    s, d = np.arange(-400.0, 400.0, 1.0), np.arange(20.0, 50.0, 0.25)
    z = sample(s[:, None], d[None, :])
    shore = d[np.argmax(z > 0.0, axis=1)]
    assert shore.min() > 20.0  # there is a channel, so this is a real shore
    assert np.ptp(shore) < 2.0  # a step at REVET_OUT wandered by most of a 7 m sample
    assert np.abs(np.diff(z, axis=1)).max() / 0.25 < 0.55  # 1:2 at the steepest
    # Never further out than the step was, and nothing past REVET_OUT moves.
    assert shore.max() < mwl.REVET_OUT
    beyond = offset >= mwl.REVET_OUT
    np.testing.assert_array_equal(h[beyond], before[beyond])


def test_scraps_the_cut_leaves_are_sunk(mwl):
    h = np.full((mwl.RES, mwl.RES), -6.0)
    cut = np.zeros(h.shape, bool)
    cut[100:110, 100:130] = True
    h[105, 102:104] = 2.0  # wholly in the cut
    h[109:113, 120] = 2.0  # small, and reaching out of it
    h[109:120, 110:118] = 2.0  # big: stays
    h[300:302, 300:302] = 2.0  # small, nowhere near a cut: a rock awash
    mwl.drop_scraps(h, cut)
    assert (h[105, 102:104] < 0).all() and (h[109:113, 120] < 0).all()
    assert (h[109:120, 110:118] == 2.0).all() and (h[300:302, 300:302] == 2.0).all()


def test_the_ground_under_the_lighthouse_stays(mwl, monkeypatch):
    xyz = np.column_stack([np.arange(-600.0, 601.0, 10.0), np.zeros(121), np.full(121, 3.0)])
    xy = mwl.coords(np.arange(mwl.RES))
    x, y = np.meshgrid(xy, xy)
    spot = (21.0, 44.0)
    monkeypatch.setattr(mwl, "LIGHTHOUSE_AT", spot)
    before = np.where(y < 0.0, 3.4, np.where(y < 75.0, 3.3, -6.0))
    h = before.copy()
    mwl.lakefront_cut(h, xyz, np.zeros(h.shape, np.uint8))
    under = np.hypot(x - spot[0], y - spot[1]) <= mwl.LIGHT_KEEP
    step = np.where((y >= mwl.REVET_IN) & (y <= mwl.REVET_OUT), -1.6, before)
    np.testing.assert_allclose(h[under], step[under])


def test_what_stands_on_a_beach_is_lifted_with_it(monkeypatch, tmp_path):
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    monkeypatch.setenv("OC_RIDE_OUT", str(tmp_path))
    monkeypatch.setenv("OC_SRC", str(tmp_path))
    mf = pytest.importorskip("make_features")

    class Ground:
        lift = 1.5

        def at(self, a, x, y):
            return np.where(x > 0, a, 0.0)

        def z(self, x, y):
            return np.zeros_like(x)

    on = ["LakePark", "tree", 100.0, 0.0, -10.0, 90.0]
    footing = ["Quay", "Cube", 100.0, 0.0, -400.0, 0.0]
    off = ["LakePark", "tree", -100.0, 0.0, -10.0, 90.0]
    out = mf.seat_beach([on, footing, off], Ground())
    assert out == [["LakePark", "tree", 100.0, 0.0, 140.0, 90.0], footing, off]
