"""The land behind the Inner Sound waterfall: nix develop -c pytest -q scripts/test_falls.py"""

import pytest

np = pytest.importorskip("numpy")
ndimage = pytest.importorskip("scipy.ndimage")
pytest.importorskip("shapely")

from v2_1 import falls, terrain  # noqa: E402

STEP = 2.8871391


def site():
    river = terrain.jade()
    river[:, :2] -= river[1901, :2]
    x, y = np.array([(-22, -15), (-36, -36), (-58, -65), (-85, -105), (-119, -154), (-200, -270)]).T
    at = np.linspace(-270, -15, 500)
    climb = np.column_stack([np.interp(at, y[::-1], x[::-1]), at, np.full(500, 60.0)])
    south = np.column_stack([np.full(500, -25.0), np.linspace(0, 400, 500), np.full(500, 59.3)])
    return river, [south, climb]


def test_channel_keeps_the_anchor_and_only_narrows_upstream():
    river, _ = site()
    out = falls.channel(river.copy())
    assert np.array_equal(out[1901:], river[1901:])  # pool and everything below it
    assert np.allclose(out[1900, :3], river[1900, :3])
    assert out[:1901, 3].max() <= 9
    assert np.array_equal(out[:, 1], river[:, 1])
    lift = out[:1901, 2] - river[:1901, 2]
    assert lift.min() >= 0 and falls.RISE - 2 < lift.max() <= falls.RISE
    assert (np.diff(out[:1901, 2]) <= 1e-9).all()  # the river still only runs downhill


def test_headland_backs_the_lip_without_touching_roads_or_pool():
    river, roads = site()
    river = falls.channel(river)
    yy, xx = (np.mgrid[:601, :601] - 300) * STEP
    climb = roads[1]  # the real hill rises from its east side
    east = xx - np.interp(yy, climb[:, 1], climb[:, 0]) - 12
    before = np.where(yy < -25, 60 + np.clip(east, 0, 90) * 0.85, 60.0)
    h = before.copy()
    falls.headland(h, river, roads, STEP)
    beyond = np.hypot(xx, yy) > 33
    assert (h >= before)[beyond].all()  # only the plunge pool is dug out

    def at(p):
        return tuple(np.rint(p[:, 1::-1] / STEP + 300).astype(int).T)

    for road in roads:
        assert (h[at(road)] <= np.maximum(before[at(road)], road[:, 2] + 0.3)).all()
    assert (h <= before)[np.hypot(xx, yy) < 8].all()
    near = river[(river[:, 1] < -30) & (river[:, 1] > -200)][:-9]
    assert (near[:, 2] - h[at(near)]).max() < 8  # the river no longer hangs in the air
    yy, xx = near[:, 1] / STEP + 300, near[:, 0] / STEP + 300
    assert (ndimage.map_coordinates(h, [yy, xx], order=1) < near[:, 2]).all()  # nor is buried


def test_cliff_is_even_and_faces_the_rider():
    wall = falls.cliff()
    gaps = np.hypot(*np.diff(wall[:, :2], axis=0).T)
    assert gaps.min() > 0.95 and gaps.max() < 1.05
    k = np.argmin(np.hypot(*wall[:, :2].T))
    assert wall[k, 4] > 0.5  # out points south, over the pool
