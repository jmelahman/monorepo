"""road_mesh: the edges on the inside of a tight bend stay smooth. Engine-free."""

import itertools
import math

import pytest
import road_mesh

HALF = 400.0  # cm, as Central Park's road


def arc(radius, degrees, step=100.0, lead=5):
    """A straight, a left bend of `radius` cm sampled every `step` cm of chord, a straight."""
    turn = 2 * math.asin(step / 2 / radius)
    heading, p, out = 0.0, (0.0, 0.0, 0.0), [(0.0, 0.0, 0.0)]
    turns = [0.0] * lead + [turn] * round(math.radians(degrees) / turn) + [0.0] * lead
    for t in turns:
        heading -= t
        p = (p[0] + step * math.cos(heading), p[1] + step * math.sin(heading), 0.0)
        out.append(p)
    return out


def corner(degrees):
    """Two straights sampled every metre, meeting at one point."""
    a = math.radians(degrees)
    back = [(x * 100.0, 0.0, 0.0) for x in range(-5, 1)]
    return back + [(k * 100 * math.cos(a), -k * 100 * math.sin(a), 0.0) for k in range(1, 6)]


def columns(pieces, width):
    """Each column of vertices along the whole road, pieces joined."""
    out = [[] for _ in range(width)]
    for mesh in pieces:
        p = mesh.parts["Road"].positions
        for j, col in enumerate(out):
            col.extend(p[j::width][1 if col else 0 :])
    return out


def bends(line):
    heads = [math.atan2(b[1] - a[1], b[0] - a[0]) for a, b in itertools.pairwise(line)]
    return [abs(math.remainder(b - a, math.tau)) for a, b in itertools.pairwise(heads)]


@pytest.mark.parametrize(
    "centre",
    [arc(450.0, 90), arc(600.0, 180), arc(1200.0, 90), corner(5), corner(12)],
    ids=["radius-near-half", "hairpin", "bend", "corner", "sharp-corner"],
)
def test_edges_never_turn_a_visible_corner(centre):
    pieces = road_mesh.road_pieces(centre, HALF, piece=4)
    for col in columns(pieces, 4):
        assert max(bends(col)) <= road_mesh.MAX_BEND
        # Nor does an edge fold back: every segment still goes somewhere.
        assert min(math.dist(a, b) for a, b in itertools.pairwise(col)) > 0.5


def test_a_gentle_road_keeps_one_row_a_point():
    centre = arc(6000.0, 40)
    (mesh,) = road_mesh.road_pieces(centre, HALF, piece=1000)
    assert len(mesh.parts["Road"].positions) == 4 * len(centre)


def test_the_ends_stay_and_pieces_meet():
    centre = arc(600.0, 90)
    pieces = road_mesh.road_pieces(centre, HALF, piece=7)
    assert len(pieces) == math.ceil((len(centre) - 1) / 7)
    for a, b in itertools.pairwise(pieces):
        assert a.parts["Road"].positions[-4:] == b.parts["Road"].positions[:4]
    for end, k in ((pieces[0].parts["Road"].positions[:4], 0), (None, -1)):
        row = end or pieces[-1].parts["Road"].positions[-4:]
        assert [(row[1][i] + row[2][i]) / 2 for i in (0, 1)] == pytest.approx(centre[k][:2])


def test_a_closed_road_is_smooth_across_its_seam():
    centre = [
        (600 * math.cos(-k / 37 * math.tau), 600 * math.sin(-k / 37 * math.tau), 0.0)
        for k in range(37)
    ]
    pieces = road_mesh.road_pieces(centre, HALF, closed=True, piece=10)
    for col in columns(pieces, 4):
        assert col[0] == pytest.approx(col[-1])
        assert max(bends(col + col[1:2])) <= road_mesh.MAX_BEND
