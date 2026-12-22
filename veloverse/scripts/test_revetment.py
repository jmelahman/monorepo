"""The lakefront promenade's slabs and lawn edging (make_features.revetment)."""

import importlib
import math

import pytest

# The generators have a separate uv environment; the monorepo's default pytest does not.
np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
pytest.importorskip("shapely")
features = importlib.import_module("make_features")
gltf_writer = importlib.import_module("gltf_writer")


def _path(n=5):
    angle = np.arange(n) * 0.05
    return np.stack([np.cumsum(np.cos(angle)), np.cumsum(np.sin(angle)), angle * 0], axis=1) * 300


def _lay(side, strips, **kwargs):
    part = gltf_writer.Mesh().part("promenade")
    features._lay_slabs(part, _path(), side, strips, np.random.default_rng(1), **kwargs)
    return part


def test_strips_cover_the_profile_in_whole_slabs():
    strips = features._slab_strips()
    points = [strips[0][0][0], *(b for (_, b), _, _ in strips)]
    assert points[0] == features.REVETMENT[0]
    assert points[3:] == features.REVETMENT[1:-1]
    for (_, b), (after, _) in zip((s[0] for s in strips), (s[0] for s in strips[1:]), strict=False):
        assert b == after
    for (a, b), (u0, u1), _ in strips[:3]:
        assert math.dist(a, b) == pytest.approx(features.SLAB_WIDE)
        assert (u0, u1) == (0.0, features.SLAB_WIDE)
    # A step's faces draw no long joint of their own.
    for _, (u0, u1), _ in strips[3:7]:
        assert u0 > 0.2 and u1 < features.SLAB_WIDE - 0.2


@pytest.mark.parametrize("side", [-1.0, 1.0])
def test_slabs_face_up_and_out_and_wind_with_their_normals(side):
    part = _lay(side, features._slab_strips())
    assert len(part.indices) // 6 == 4 * len(features._slab_strips())
    p, n = np.array(part.positions), np.array(part.normals)
    for a, b, c in np.array(part.indices).reshape(-1, 3):
        assert np.dot(np.cross(p[b] - p[a], p[c] - p[a]), n[a]) > 0
    assert (n[:, 2] >= -1e-6).all()
    assert (n[:12, 2] > 0).all()


def test_edging_sits_on_the_lawn_side_and_skips_crossings():
    strips = [((features.EDGING[0], features.EDGING[1]), (0.35, 0.76), (0.0, 0.0))]
    skip = np.array([False, True, False, False])
    part = _lay(-1.0, strips, lawn=(0.0, 1.0), skip=skip)
    assert len(part.positions) == 3 * 4
    assert part.positions[0][1] < 0  # the other side of the path from side +1
    assert {c[2] for c in part.colors} == {0.0, 1.0}
