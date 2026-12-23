"""Roads as meshes for the generated worlds: a cross-section swept along a centreline.

Used by make_trial_world.py and make_island.py, with system Python.
"""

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
    coordinates. `centre` is (x, y, z) in cm; UVs are in metres, u across and v along, for
    the markings; `along` (m per point) gives v, less whole V_TURNs to stay near 0 (a mesh's UVs
    are half floats), else the point's number. A closed road joins its end to its start.
    Vertex colour stores:
    - R: `wear`, 0 (kept like new) to 1 (old country tarmac); default 1;
    - G: `no_edge` ((left, right) masks, 0..1) breaking the solid edge line at junction mouths;
    - B: `no_line` (0..1) fading all paint lines at branch ends so markings never intersect.
    `cross_slope` (per-point dz/doff along `side`) tilts the cross-section to meet sloped
    junction pads flush with zero vertical step."""
    across = section(half, bank, spread)
    points = list(centre) + ([centre[0]] if closed else [])
    pieces = []
    for start in range(0, len(points) - 1, piece):
        chunk = points[start : start + piece + 1]
        mesh = gltf_writer.Mesh()
        part = mesh.part("Road")
        rows = []
        if along is not None:
            back = V_TURN * round(float(along[(start + len(chunk) // 2) % len(centre)]) / V_TURN)
        for i, (x, y, z) in enumerate(chunk):
            k = start + i
            idx = k % len(centre)
            w = 1.0 if wear is None else float(wear[idx])
            nl = 0.0 if no_line is None else float(no_line[idx])
            ne_l = 0.0 if no_edge is None else float(no_edge[0][idx])
            ne_r = 0.0 if no_edge is None else float(no_edge[1][idx])
            cs = 0.0 if cross_slope is None else float(cross_slope[idx])
            a = points[k - 1] if k > 0 else (points[-2] if closed else points[0])
            b = points[k + 1] if k + 1 < len(points) else (points[1] if closed else points[-1])
            dx, dy = b[0] - a[0], b[1] - a[1]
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
                        (off / 100.0, k * 1.0 if along is None else float(along[idx]) - back),
                        (w, ne_l if off < 0 else (ne_r if off > 0 else 0.0), nl, 1.0),
                    )
                    for off, dz in across
                ]
            )
        for r0, r1 in itertools.pairwise(rows):
            for j in range(len(across) - 1):
                part.quad(r0[j], r0[j + 1], r1[j + 1], r1[j])
        pieces.append(mesh)
    return pieces
