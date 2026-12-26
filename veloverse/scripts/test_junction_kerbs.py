"""The kerb at a junction runs smoothly into its road's edge, on roads that bend, and the pad
still meets the roads with no gap and no overlap."""

import math
import os
import sys

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
shapely = pytest.importorskip("shapely")

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import road_network  # noqa: E402

MAX_CORNER = 3.0  # degrees between kerb and road at a mouth's corner
HALF, PATH_HALF = 1.75, 1.2
REACH = 400.0  # m a road runs from the junction


def arc(deg, radius, straight=0.0):
    """A road from the node at `deg`, turning left round `radius` m (right if negative) from
    `straight` m out, a point a metre."""
    s = np.arange(0.0, REACH + 1)
    turn = np.clip(s - straight, 0.0, abs(radius) * math.radians(70)) / radius
    heading = math.radians(deg) + turn
    xy = np.cumsum(np.column_stack([np.cos(heading), np.sin(heading)]), axis=0)
    xy = np.vstack([[0.0, 0.0], xy[:-1]])
    return np.column_stack([xy, np.full(len(xy), 10.0)])


def network(roads, rounds=None):
    nodes = [{"id": "J", "xyz": [0.0, 0.0, 10.0]}]
    edges = []
    for k, xyz in enumerate(roads):
        nodes.append({"id": f"N{k}", "xyz": xyz[-1].tolist()})
        edges.append({"a": "J", "b": f"N{k}", "xyz": xyz.tolist(), "bridges": []})
    n = len(roads)
    # Every way through: out along one road and back, then in from its end to another's.
    rides = {
        f"{a}{b}": [f"N{a}", "J", f"N{b}", "J", f"N{a}"] for a in range(n) for b in range(a + 1, n)
    }
    return road_network.Network(
        {"nodes": nodes, "edges": edges}, rides, lambda xy: np.zeros(len(xy)), rounds, HALF
    )


JUNCTIONS = {
    "tee on a bend": ([arc(0, 90), arc(180, -90), arc(-90, 120)], None),
    "crossroads": ([arc(0, 70), arc(90, 70), arc(180, 110), arc(270, -80)], None),
    "bends past the estimate": ([arc(10, 60, 15), arc(130, -75, 15), arc(250, 60, 15)], None),
    "fork": ([arc(-30, -100), arc(30, 100), arc(180, 200)], None),
    "roundabout": ([arc(20, 80), arc(140, 100), arc(260, -90)], {"J": 15.0}),
}


def corners(net):
    """(degrees off the road, edge) for the kerb leaving each mouth corner of the junction."""
    ring = net.pads["J"].exterior
    for i, end, left, right in net.mouths["J"]:
        p, r = net.edges[i].from_node(end), net.edges[i].mouth[end]
        into = p[r - 1, :2] - p[r + 1, :2]
        for corner in (left, right):
            at = ring.project(shapely.Point(corner))
            angles = []
            # One way round is the mouth, the other the kerb.
            for step in (-0.25, 0.25):
                v = np.array(ring.interpolate((at + step) % ring.length).coords[0]) - corner
                cos = float(v @ into / np.linalg.norm(v) / np.linalg.norm(into))
                angles.append(math.degrees(math.acos(np.clip(cos, -1, 1))))
            yield min(angles), i


@pytest.mark.parametrize("path", [False, True], ids=["roads", "with a path"])
@pytest.mark.parametrize("name", JUNCTIONS)
def test_kerbs_leave_each_mouth_along_the_road(name, path):
    net = network(*JUNCTIONS[name])
    halves = {
        (i, end): PATH_HALF if path and i == 0 else HALF for i in net.edges for end in ("a", "b")
    }
    pad = net.build_pads(halves)["J"]
    worst, edge = max(corners(net))
    assert worst <= MAX_CORNER, f"edge {edge}: {worst:.1f} degrees"
    for i, end, left, right in net.mouths["J"]:
        e = net.edges[i]
        # No gap: both corners are on the pad, and the road starts on the junction's plane.
        for corner in (left, right):
            assert pad.exterior.distance(shapely.Point(corner)) < 0.001
        p, r = e.from_node(end), e.mouth[end]
        assert p[r, 2] == pytest.approx(float(net.plane_z("J", *p[r, :2])), abs=0.01)
        # No overlap: the road's own mesh, mouth to mouth, is clear of the pad.
        k0, k1 = e.span()
        road = shapely.LineString(e.xyz[k0 : k1 + 1, :2])
        assert road.buffer(halves[(i, end)], cap_style="flat").intersection(pad).area < 0.05
    for xy in net.swept["J"]:
        assert shapely.LineString(xy).difference(pad.buffer(0.05)).length < 0.1
