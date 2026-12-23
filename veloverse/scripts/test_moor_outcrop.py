"""moor_outcrop: the hill's shell stays rooted in the ground and off the road (#1251)."""

import pytest

np = pytest.importorskip("numpy")
import moor_outcrop as mo  # noqa: E402


def mound(x, y):
    """About the Moor's: 18 m high and steep, on level ground at 123 m."""
    r = np.hypot((x - 5970) / 1.2, y + 4478)
    return 123 + 18 / (1 + np.exp((r - 15) / 2.2))


def road(x, y):
    return np.abs(y + 4430.0)


@pytest.fixture(scope="module")
def shell():
    return mo.build(mound, road)


def test_the_whole_edge_is_under_the_ground(shell):
    points, _normals, tris, _share = shell
    rim = mo.rim_points(points, tris)
    assert len(rim) > 100
    assert (rim[:, 2] - mound(rim[:, 0], rim[:, 1])).max() < -0.5


def test_it_keeps_off_the_road(shell):
    assert road(shell[0][:, 0], shell[0][:, 1]).min() > 8.0


def test_the_rock_stands_out_of_the_face_in_ledges(shell):
    points, normals, _tris, share = shell
    whole = share > 0.95
    clear = points[whole, 2] - mound(points[whole, 0], points[whole, 1])
    assert clear.min() > -0.3 and 1.0 < clear.mean() < 8.0
    level, sheer = (normals[whole, 2] > 0.8).mean(), (normals[whole, 2] < 0.35).mean()
    assert level > 0.05 and sheer > 0.2  # treads and risers, not one slope


def test_it_is_the_same_every_time(shell):
    again = mo.build(mound, road)
    assert np.array_equal(shell[0], again[0]) and np.array_equal(shell[2], again[2])


def test_normals_face_out(shell):
    _points, normals, _tris, _share = shell
    assert np.allclose(np.linalg.norm(normals, axis=1), 1.0, atol=1e-6)
    assert normals[:, 2].mean() > 0.2


def test_fill_writes_centimetres_about_the_origin(shell):
    class Part:
        def __init__(self):
            self.rows, self.indices = [], []

        def vertex(self, p, n, uv):
            self.rows.append((p, uv))

    part = Part()
    mo.fill(part, *shell[:3], (5960.0, -4462.0, 120.0))
    first = shell[0][0]
    assert part.rows[0][0] == pytest.approx(
        ((first[0] - 5960) * 100, (first[1] + 4462) * 100, (first[2] - 120) * 100)
    )
    assert len(part.indices) == shell[2].size
