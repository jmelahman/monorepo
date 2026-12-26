"""Roads as meshes for the generated worlds: a cross-section swept along a centreline.

Used by make_trial_world.py and make_island.py, with system Python.
"""

import bisect
import itertools
import math

import gltf_writer


def section(half, bank=0.0, spread=1.7):
    """Across the road, in cm: offset from the centre and height under the centreline. The
    tarmac is 2 cm under it; a 20 cm skirt each side drops below the ground so the edge doesn't
    float. A `bank` (cm) carries the skirt on down at about 30 degrees, for ground too coarse to
    meet the road: where it sits low, the road stands on an earth bank, not a slab with a shadow
    under its edge. `spread` is its run per cm of drop: 1.7 is about 30 degrees."""
    inner = ((-half - 20, -12.0), (-half, -2.0), (half, -2.0), (half + 20, -12.0))
    if not bank:
        return inner
    out = 20 + bank * spread
    return ((-half - out, -12.0 - bank), *inner, (half + out, -12.0 - bank))


V_TURN = 12.0  # m: v can shift by this and leave the dashes (6, 4 m) and slabs (3 m) as they were
MAX_BEND = math.radians(1.5)  # between neighbouring segments of an edge: more shows as a corner


def bend_rows(points, closed):
    """Where each row across the road goes, so that no edge turns by over MAX_BEND from one
    segment to the next: [(s, (x, y, z), (dx, dy))], `s` the place in `points` (i + 0.5 is half
    way from i to the next), then the direction of travel there. A point where the line turns
    less keeps its one row. A sharper one is rounded off instead, by a quadratic curve from
    half way along the segment before it to half way along the one after, cut into an even
    number of rows, so a piece can end at its middle (s whole). Ends of an open road stay put."""
    last = len(points) - 1
    rows = []
    for k, p in enumerate(points):
        inner = closed or 0 < k < last
        a = points[k - 1] if k > 0 else (points[-2] if closed else p)
        b = points[k + 1] if k < last else (points[1] if closed else p)
        into, out = (p[0] - a[0], p[1] - a[1]), (b[0] - p[0], b[1] - p[1])
        turn = abs(
            math.atan2(into[0] * out[1] - into[1] * out[0], into[0] * out[0] + into[1] * out[1])
        )
        # Past a right angle the line doubles back: no bend to round.
        if not (inner and MAX_BEND < turn <= math.pi / 2):
            rows.append((float(k), tuple(p), (b[0] - a[0], b[1] - a[1])))
            continue
        # The curve turns a little faster at its middle than on average.
        n = 2 * math.ceil(turn * 1.1 / MAX_BEND / 2)
        m0 = [(u + v) / 2 for u, v in zip(a, p, strict=True)]
        m1 = [(u + v) / 2 for u, v in zip(p, b, strict=True)]
        for j in range(n + 1):
            t = j / n
            s = k - 0.5 + t
            # A closed road's seam is both s = 0 and s = last: keep each half on its own side.
            if closed and k == 0 and t < 0.5:
                s += last
            elif closed and k == last and t > 0.5:
                s -= last
            at = tuple(
                (1 - t) ** 2 * u + 2 * t * (1 - t) * v + t**2 * w
                for u, v, w in zip(m0, p, m1, strict=True)
            )
            ahead = tuple((1 - t) * (p[i] - m0[i]) + t * (m1[i] - p[i]) for i in (0, 1))
            if closed and ((k == 0 and t < 0.5) or (k == last and t > 0.5)):
                continue
            # Half way between two bent points both curves end on the same row: keep one.
            if rows and s <= rows[-1][0]:
                continue
            rows.append((s, at, ahead))
    return rows


def between(values, s):
    """`values` per point, at place `s` between them."""
    i = min(int(s), len(values) - 2)
    return float(values[i]) + (float(values[i + 1]) - float(values[i])) * (s - i)


def road_pieces(
    centre,
    half,
    closed=False,
    piece=200,
    bank=0.0,
    wear=None,
    spread=1.7,
    no_edge=None,
    no_line=None,
    cross_slope=None,
    along=None,
):
    """The road as meshes, one per `piece` centreline points (a metre apart), each in world
    coordinates,
    with more rows where it bends (bend_rows). `centre` is (x, y, z) in cm; UVs are in metres, u
    across and v along, for the markings; `along` (m per point) gives v, less whole V_TURNs to
    stay near 0 (a mesh's UVs are half floats), else the point's number. A closed road joins its
    end to its start. `bank` is one depth or one per point. Vertex colour stores: - R: `wear`,
    0 (kept like new) to 1 (old country tarmac); default 1; - G: `no_edge` ((left, right) masks,
    0..1) breaking the solid edge line at junction mouths; - B: `no_line` (0..1) fading all paint
    lines at branch ends so markings
    never intersect. `cross_slope` (per-point dz/doff along `side`) tilts the cross-section to
    meet sloped junction pads flush with zero vertical step.
    """
    points = list(centre) + ([centre[0]] if closed else [])

    def round_again(values):
        return None if values is None else list(values) + ([values[0]] if closed else [])

    wear, no_line, cross_slope = map(round_again, (wear, no_line, cross_slope))
    # A bank per point keeps one section throughout, so it can all but vanish along a deck.
    banks = None if isinstance(bank, (int, float)) else round_again(bank)
    no_edge = None if no_edge is None else [round_again(side) for side in no_edge]
    v_at = [float(k) for k in range(len(points))] if along is None else list(along)
    if along is not None and closed:
        # Back at the start, v runs on by the last step rather than jumping back to 0.
        v_at.append(v_at[-1] + math.dist(centre[-1][:2], centre[0][:2]) / 100.0)
    every = bend_rows(points, closed)
    places = [s for s, _, _ in every]
    pieces = []
    for start in range(0, len(points) - 1, piece):
        end = min(start + piece, len(points) - 1)
        mesh = gltf_writer.Mesh()
        part = mesh.part("Road")
        rows = []
        back = 0.0
        if along is not None:
            back = V_TURN * round(v_at[(start + end + 1) // 2] / V_TURN)
        # The rows from one end of the piece to the other, in order along the road.
        first = bisect.bisect_left(places, start) if start else 0
        final = bisect.bisect_right(places, end) if end < len(points) - 1 else len(every)
        for s, (x, y, z), (dx, dy) in every[first:final]:
            w = 1.0 if wear is None else between(wear, s)
            nl = 0.0 if no_line is None else between(no_line, s)
            ne_l = 0.0 if no_edge is None else between(no_edge[0], s)
            ne_r = 0.0 if no_edge is None else between(no_edge[1], s)
            cs = 0.0 if cross_slope is None else between(cross_slope, s)
            v = between(v_at, s) - back
            deep = bank if banks is None else max(between(banks, s), 1.0)
            across = section(half, deep, spread)
            length = math.hypot(dx, dy) or 1.0
            # Left of travel, in UE's left-handed axes (X forward, Y right).
            side = (dy / length, -dx / length)
            rows.append(
                [
                    part.vertex(
                        (
                            x + side[0] * off,
                            y + side[1] * off,
                            z + dz + cs * max(-half, min(half, off)),
                        ),
                        (0, 0, 1),
                        (off / 100.0, v),
                        (w, ne_l if off < 0 else (ne_r if off > 0 else 0.0), nl, 1.0),
                    )
                    for off, dz in across
                ]
            )
        for r0, r1 in itertools.pairwise(rows):
            for j in range(len(r0) - 1):
                part.quad(r0[j], r0[j + 1], r1[j + 1], r1[j])
        pieces.append(mesh)
    return pieces
