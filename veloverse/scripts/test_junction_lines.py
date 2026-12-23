"""The lane lines' rule at the junctions: every road's dashes meet each mouth in the middle of a
gap, run on over its bridges, and the pad's edge lines meet the roads' own."""

import os
import re
import sys
from types import SimpleNamespace

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
shapely = pytest.importorskip("shapely")

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import road_mesh  # noqa: E402
import road_network  # noqa: E402


def functions(path, names, **scope):
    """The named top-level functions and constants of a script that can't be imported alone."""
    with open(os.path.join(HERE, path)) as f:
        text = f.read()
    for name in names:
        found = re.search(rf"^(def {name}\(|{name} = ).*?(?=^\S(?<!\)))", text, re.M | re.S)
        exec(compile(found.group(0), path, "exec"), scope)
    return scope


@pytest.fixture
def level():
    return functions("make_world_level.py", ["DASHES", "dash_along"], np=np)


def road(metres):
    x = np.linspace(0.0, metres, round(metres) + 1)
    return np.column_stack([x, np.zeros_like(x), np.zeros_like(x)])


@pytest.mark.parametrize("metres", [40.0, 251.3, 1234.0])
def test_dashes_reach_each_mouth_mid_gap(level, metres):
    xyz = road(metres)
    n = len(xyz) - 1
    v = level["dash_along"](
        xyz, [("asphalt", False, 0, 9), ("bridge", True, 9, 20), ("asphalt", False, 20, n)]
    )
    v = v["road"]
    assert v[0] % 6 == 4.5
    assert v[-1] % 6 == 4.5
    assert np.abs(np.diff(v) - 1).max() <= 0.3  # no jump at the bridge


def test_the_trail_and_the_road_change_over_mid_gap(level):
    v = level["dash_along"](road(300.0), [("trail", True, 0, 101), ("asphalt", False, 101, 300)])
    assert v["trail"][0] % 4 == v["trail"][101] % 4 == 2.5
    assert v["road"][101] % 6 == v["road"][300] % 6 == 4.5


def test_v_survives_a_half_float(level, monkeypatch):
    seen = []
    keep = road_mesh.gltf_writer.Mesh

    class Spy(keep):
        def part(self, name):
            part = super().part(name)
            add = part.vertex
            part.vertex = lambda p, n, uv, c: (seen.append(uv[1]), add(p, n, uv, c))[1]
            return part

    monkeypatch.setattr(road_mesh.gltf_writer, "Mesh", Spy)
    xyz = road(3003.0)
    v = level["dash_along"](xyz, [("asphalt", False, 0, len(xyz) - 1)])["road"]
    road_mesh.road_pieces((xyz * 100).tolist(), 175.0, piece=1000, along=v)
    seen = np.array(seen)
    assert (seen.astype(np.float16) == seen).all()


def test_through_dashes_fall_in_with_the_roads():
    scope = functions("make_features.py", ["THROUGH_DASH", "_through_dashes"])
    for total in (5.0, 23.0, 41.7):
        dashes = scope["_through_dashes"](total)
        assert dashes[0][0] == pytest.approx(total - dashes[-1][1])  # the same half gap each end
        for a, b in dashes:
            assert 2.0 < b - a < 4.5


def test_a_pad_is_as_wide_as_its_road_at_the_mouth():
    xy = np.column_stack([np.linspace(0, 20, 40), np.zeros(40)])
    ribbon = road_network._ribbon(xy, 1.75)

    def width(x):
        return ribbon.intersection(shapely.LineString([(x, -5), (x, 5)])).length

    assert width(0.02) == pytest.approx(3.5, abs=0.02)
    assert width(10.0) == pytest.approx(3.5 + 2 * road_network.SWEPT_CLEAR, abs=0.02)


def test_a_pads_edge_line_meets_the_roads_at_both_corners_of_a_mouth():
    """u is half a road at the curb; a mouth corner 0.1 m short stepped its line."""
    pad = shapely.Polygon([(-5, -1.75), (5, -1.75), (5, 1.75), (-5, 1.75)])
    ends = [(np.array([x, -1.75]), np.array([x, 1.75])) for x in (-5.0, 5.0)]
    net = SimpleNamespace(
        pads={"N": pad},
        mouths={"N": [(k, 0, *q) for k, q in enumerate(ends)]},
        plane_z=lambda node, x, y: np.zeros(len(x)),
    )
    mesh = road_network.Network.pad_mesh(net, "N", 1.75, [1.0, 1.0], lines=True)
    part = mesh.part("Road")
    for corner in [c for q in ends for c in q]:
        u = [
            uv[0]
            for p, uv in zip(part.positions, part.uvs, strict=True)
            if np.allclose(p[:2], corner * 100, atol=0.1)
        ]
        assert u and u[0] == pytest.approx(1.75, abs=1e-6)
