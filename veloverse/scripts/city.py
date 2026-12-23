"""The city's plan: its footprint, street grid and blocks (plans/city.md, the user 27 Nov: "make
the city look like a real metropolitan area. Currently, it's just skyscrapers on a grassy
hillside").

The city fills the urban loop the 606 leg closes (QUAY - URB_W - J606_N - URB_E): a grid squared
to the 606 leg, kept clear of the ridden roads and of Harbour Town's street, with the towers in a
core inland of the harbour, a mid-rise collar round them and brick low-rise along the 606.
make_world_level grades the ground to it and make_features builds its streets and buildings,
both from this one plan so they agree. Pure numpy and shapely: no editor, no world state.
"""

import itertools
import math

import numpy as np
import shapely

LOOP = ("QUAY", "URB_W", "J606_N", "URB_E")  # the loop's nodes, in order round it
GRID_NODES = ("J606_N", "URB_E")  # the grid squares to this leg
ROAD_CLEAR = 30.0  # m from an at-grade ridden road's centre to the city's edge
PAD_CLEAR = 20.0  # m of grass kept round a junction's pad, whose raised ones stand on a bank
# The raised trail (the user, 30 Nov: the loop's far side runs *through* the city, on a raised
# trail like the Bloomingdale Trail): the city spreads OUTER m past it, its blocks DECK_CLEAR m
# off the deck's centre and its streets passing under wherever the deck stands UNDER m clear.
OUTER = 240.0
# 15 m since 30 Nov, from 8: room below the deck for a wild belt of trees and long grass whose
# canopies rise past the deck and hide the streets below (make_features' DECK_WILD; the user:
# "more of the longer, wild grass + trees on the underpass such that the tops of their canopies
# are mostly visible and whats occulding the buildings below").
DECK_CLEAR = 15.0
UNDER = 4.4
STEEP = 0.06  # an outer block whose ground falls more than this across it is dropped
TOWN_CLEAR = 90.0  # m from Harbour Town's street, whose own lots and houses stand there
AVENUE_W, STREET_W = 22.0, 14.0  # m kerb to kerb plus walks: avenues run along the 606 leg
BLOCK = (120.0, 80.0)  # m: a block's length along the avenues, and across them
CORE = 260.0  # m round the core's centre: the towers
COLLAR = 560.0  # m: mid-rises; past it, the low-rise skirt
MIN_BLOCK = 0.45  # a block keeps this share of its full area after clipping, or it's dropped
RINGS = ("core", "collar", "skirt")
PARK_EVERY = 13  # about one block in this many, off the core, is a park
YARD = 20.0  # m: a low-rise block's walk and buildings stand in this outer ring; inside, yards
WALK = {"avenue": 4.0, "street": 3.0}  # m of sidewalk along each kind, on the block's edge


def _edge_line(graph, a, b):
    """The (n, 2) m polyline from node a to b, from graph.json's edges (either direction)."""
    for e in graph["edges"]:
        if (e["a"], e["b"]) == (a, b):
            return np.array(e["xyz"])[:, :2]
        if (e["a"], e["b"]) == (b, a):
            return np.array(e["xyz"])[::-1, :2]
    raise KeyError(f"no edge {a}-{b}")


def _split_roads(graph, near):
    """The ridden roads within `near` (a geometry), split into the at-grade lines, the raised
    deck's lines where it stands UNDER clear (streets pass under) and where it's lower (ramps)."""
    ground, high, low = [], [], []
    for e in graph["edges"]:
        p = np.array(e["xyz"])[:, :2]
        if not shapely.LineString(p).intersects(near):
            continue
        lift = np.array(e.get("lift") or np.zeros(len(p)))
        for mask, out in ((lift <= 0.3, ground), (lift >= UNDER, high)):
            idx = np.flatnonzero(np.diff(np.r_[False, mask, False].astype(np.int8)))
            for a, b in zip(idx[::2], idx[1::2], strict=True):
                if b - a > 1:
                    out.append(shapely.LineString(p[max(a - 1, 0) : min(b + 1, len(p))]))
        ramp = (lift > 0.3) & (lift < UNDER)
        idx = np.flatnonzero(np.diff(np.r_[False, ramp, False].astype(np.int8)))
        for a, b in zip(idx[::2], idx[1::2], strict=True):
            if b - a > 1:
                low.append(shapely.LineString(p[a:b]))
    return ground, high, low


def plan(graph, town_xyz=None, water=None, ground=None, pads=()):
    """The city's plan from graph.json (`graph`), Harbour Town's street ((n, 2+) m, or None), a
    `water(x, y)` test, a `ground(x, y)` height (each or None) and the junctions' `pads`
    (Polygons): {"frame": (origin, u, v), "footprint": Polygon,
    "blocks": [{"poly", "ring", "centre", "dist", "ij", "park"}],
    "streets": [{"line", "width", "kind"}], "core": (x, y), "deck": [LineString]}. Metres."""
    ring = [_edge_line(graph, LOOP[k], LOOP[(k + 1) % len(LOOP)]) for k in range(len(LOOP))]
    loop = shapely.Polygon(np.vstack([r[:-1] for r in ring])).buffer(0)
    # Past the raised legs the city goes on, a band OUTER wide; the lakefront legs keep the shore.
    raised = [shapely.LineString(r) for r in ring[1:3]]
    area = loop.union(shapely.unary_union(raised).buffer(OUTER, join_style="round"))
    at_grade, deck, ramps = _split_roads(graph, area)
    foot = area.difference(shapely.unary_union(at_grade + ramps).buffer(ROAD_CLEAR))
    if town_xyz is not None and len(town_xyz) > 1:
        foot = foot.difference(shapely.LineString(np.asarray(town_xyz)[:, :2]).buffer(TOWN_CLEAR))
    if pads:  # a street ran under the 606's roundabout and up through its bank
        discs = [shapely.Polygon(p.exterior) for p in pads]
        foot = foot.difference(shapely.unary_union(discs).buffer(PAD_CLEAR))
    if foot.geom_type == "MultiPolygon":
        # The mainland roads leaving J606_N cut the outer band; keep each real piece.
        foot = shapely.MultiPolygon([g for g in foot.geoms if g.area > 4e4])

    # The grid's frame: u along the 606 leg, v across it, toward the harbour.
    leg = _edge_line(graph, *GRID_NODES)
    d = leg[-1] - leg[0]
    u = d / np.hypot(*d)
    v = np.array([-u[1], u[0]])
    if np.dot(np.array(loop.centroid.coords[0]) - leg[0], v) < 0:
        v = -v
    origin = leg[0]
    # The towers stand inland of the harbour, about a third of the way from the quay to the 606.
    quay = ring[0][0]
    core = quay + (np.array(loop.centroid.coords[0]) - quay) * 0.9

    def world(a, b):
        return origin + np.outer(a, u) + np.outer(b, v)

    def local(p):
        q = np.asarray(p, float) - origin
        return np.array([np.dot(q, u), np.dot(q, v)])

    rim = [p for g in getattr(foot, "geoms", [foot]) for p in g.exterior.coords]
    lo = np.min([local(p) for p in rim], axis=0)
    hi = np.max([local(p) for p in rim], axis=0)
    c = local(core)
    # Street centre lines on a lattice through the core, so a street crosses at its middle.
    pitch_u, pitch_v = BLOCK[0] + STREET_W, BLOCK[1] + AVENUE_W
    us = c[0] + pitch_u * np.arange(
        math.floor((lo[0] - c[0]) / pitch_u), math.ceil((hi[0] - c[0]) / pitch_u) + 1
    )
    vs = c[1] + pitch_v * np.arange(
        math.floor((lo[1] - c[1]) / pitch_v), math.ceil((hi[1] - c[1]) / pitch_v) + 1
    )

    # Blocks keep off the deck; the streets run on under it.
    lots_foot = foot.difference(shapely.unary_union(deck).buffer(DECK_CLEAR)) if deck else foot
    blocks = []
    for a0, a1 in itertools.pairwise(us):
        for b0, b1 in itertools.pairwise(vs):
            ca, cb = a0 + STREET_W / 2, b0 + AVENUE_W / 2
            da, db = a1 - STREET_W / 2, b1 - AVENUE_W / 2
            full = shapely.Polygon(world([ca, da, da, ca], [cb, cb, db, db]))
            cut = full.intersection(lots_foot)
            if cut.is_empty or cut.area < MIN_BLOCK * full.area:
                continue
            if cut.geom_type != "Polygon":
                cut = max(cut.geoms, key=lambda g: g.area)
            mid = np.array(cut.centroid.coords[0])
            if water is not None and water(*mid):
                continue
            if ground is not None and not loop.contains(shapely.Point(mid)):
                corners = np.array(cut.exterior.coords)
                zs = np.array([ground(*q) for q in corners])
                span = np.hypot(*(corners.max(0) - corners.min(0)))
                if zs.max() - zs.min() > STEEP * span:
                    continue
            dist = float(np.hypot(*(mid - core)))
            kind = "core" if dist < CORE else "collar" if dist < COLLAR else "skirt"
            ij = (round((a0 - c[0]) / pitch_u), round((b0 - c[1]) / pitch_v))
            # A park every so often off the core: a city of only buildings reads as a model.
            park = kind != "core" and (ij[0] * 5 + ij[1] * 3) % PARK_EVERY == 0
            blocks.append(
                {"poly": cut, "ring": kind, "centre": mid, "dist": dist, "ij": ij, "park": park}
            )

    # Streets: each lattice line, clipped to the footprint and kept where a block fronts it.
    lots = shapely.unary_union([b["poly"] for b in blocks]) if blocks else shapely.Polygon()
    reach = lots.buffer(AVENUE_W)
    streets = []
    for a in us:
        line = shapely.LineString(world([a, a], [lo[1] - 50, hi[1] + 50]))
        streets += _clip(line, foot, reach, STREET_W, "street")
    for b in vs:
        line = shapely.LineString(world([lo[0] - 50, hi[0] + 50], [b, b]))
        streets += _clip(line, foot, reach, AVENUE_W, "avenue")
    return {
        "frame": (origin, u, v),
        "footprint": foot,
        "blocks": blocks,
        "streets": streets,
        "core": core,
        "deck": deck,
    }


def _clip(line, foot, reach, width, kind):
    cut = line.intersection(foot).intersection(reach)
    parts = [cut] if cut.geom_type == "LineString" else list(getattr(cut, "geoms", []))
    return [
        {"line": np.array(p.coords), "width": width, "kind": kind}
        for p in parts
        if p.geom_type == "LineString" and p.length > 20.0
    ]


def summary(p):
    counts = {k: sum(b["ring"] == k for b in p["blocks"]) for k in RINGS}
    counts["park"] = sum(b["park"] for b in p["blocks"])
    km = sum(float(np.hypot(*np.diff(s["line"], axis=0).T).sum()) for s in p["streets"]) / 1000
    return (
        f"city: {p['footprint'].area / 1e6:.2f} km2, {len(p['blocks'])} blocks {counts}, "
        f"{km:.1f} km of street"
    )


def lot_ground(b):
    """A block's paved ground: all of it, less a low-rise block's back yards; None for a park."""
    if b["park"]:
        return None
    if b["ring"] != "skirt":
        return b["poly"]
    inner = b["poly"].buffer(-YARD, join_style="mitre")
    return b["poly"] if inner.is_empty else b["poly"].difference(inner)


def paved(p):
    """The city's paving: its streets and its blocks' lot_ground, inside the footprint."""
    streets = [
        shapely.LineString(t["line"]).buffer(t["width"] / 2 + 0.5, cap_style="flat")
        for t in p["streets"]
    ]
    lots = [g for g in (lot_ground(b) for b in p["blocks"]) if g is not None]
    return shapely.unary_union(streets + lots).intersection(p["footprint"])
