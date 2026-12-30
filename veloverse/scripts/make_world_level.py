"""The golden ride: the whole world plan as one level, with its roads carved in.

The plan (OC_PLAN) is make_chain.py's hub and islands: its world.json gives the size, and its
weights.npz the biome weights. (The old single-island plan before 12 Nov is archived and no
longer builds here.) This lays the plan out for Unreal at 4065 samples a
side (32 x 32 landscape components): 7 m a sample for the 28 km chain. The plan's
roads are carved in as a bike path, except where they cross the sea on a bridge. They come from
road_network (since 27 Nov): each road of make_chain's graph is meshed once, from junction to
junction, and each junction is one planar pad with curbs that its rides cross on smooth
connectors, so no two rides' roads overlap at a junction.
The output has the climb plan's layout, so climb_world.py and oc_climb.py build it as
/Game/World/L_World:

    uv run -q --no-project --with numpy --with scipy --with pillow --with shapely python -I \
        scripts/make_world_level.py
    OC_SRC=/workspace/ue/world_gen/ride_hub OC_LEVEL=/Game/World/L_World oc.py build-level ...

The seven paint layers mean what biomes.py's "world" preset says: Desert is the desert's sand,
Sand the beaches, the rest as on the alpine climb. Trees stand only in a corridor along the
ring: the woods past it are the ground's colour, seen from kilometres off.

Everything is done in bands of rows: a whole-map float array is 264 MB, and the editor may be
running beside this.
"""

import itertools
import json
import math
import os
import sys
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw
from scipy import ndimage
from scipy.spatial import cKDTree

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import city as city_plan
import make_chain as mc
import make_island as mi
import road_cover
import road_ground
import road_mesh
import road_network
import shapely
from shapely.geometry import Point
from shapely.ops import unary_union

# A two-lane bike path, 3.5 m across (11 Nov: the island's 6.4 m read as a road for cars). Set
# before anything reads it: carve, clear_road, the verge and the trees all keep clear of it.
mi.ROAD_HALF = 1.75
# The remote country's dirt path, m from the middle: narrower than the asphalt, its pieces cut to
# it (an opaque edge; a masked one crashes the shader compiler on Nanite).
PATH_HALF = 1.2
# m right of the centre line the rider and the stills ride: centred in the inner paved lane
# (the solid edge line sits 30 cm inside ROAD_HALF at 1.45 m, so 0.70 m is 70 cm from centre,
# 75 cm inside the edge line, and 50 cm inside dirt paths' 1.2 m half-width).
RIDE_LANE = 0.70

PLAN = os.environ.get("OC_PLAN", "/workspace/ue/world_gen/hub")
# make_chain.py's world.json.
_WORLD = Path(PLAN, "world.json")
if not _WORLD.exists():
    sys.exit(f"no {_WORLD}: run make_chain.py first (OC_PLAN names its output)")
CHAIN = json.loads(_WORLD.read_text())
OUT = os.environ.get("OC_RIDE_OUT", "/workspace/ue/world_gen/ride_hub")
# Components of 127 quads, plus one. 8129 (7 m) lost the GPU on 11 Nov: the editor's
# ChangeGridSize on 64 x 64 components sat 8 minutes on one frame with 7.5 GB free, then
# VK_ERROR_DEVICE_LOST. 4065 (32 x 32) built on 9 Nov, its grid step leaving 4.2 GB free.
RES = int(os.environ.get("OC_RES", "4065"))
EXTENT = CHAIN["extent_m"]
SPACING = EXTENT / (RES - 1)  # 7 m
# The ground flat beside the road. At 14 m a sample the climb's 3 m shoulder fell between
# samples, so the bank rose over the road (11 Nov): it takes at least a sample's width.
FLAT = max(mi.SHOULDER, SPACING * 1.1)
# The island's layers and Verge, the bare sand beside the road in the desert and on the beaches:
# a layer of its own because Desert and Sand grow plants (paint_band). Heath is the Moor's open
# ground, heather and sedge rather than the meadows' turf (gap 8: the Moor read as a lawn).
# Litter is the woods' floor under the near trees' crowns (paint_litter), with no grass patches.
LAYERS = {**mi.LAYERS, "Verge": (215, 180, 130), "Heath": (125, 95, 90), "Litter": (95, 65, 35)}
# The road's earth bank, cm down (road_mesh.section): clear_road sinks whole 14 m cells, so
# beside the road the ground can sit tens of cm low, and a bare slab edge cast a dark band.
BANK = 80.0
# m: clear_points digs no cell corner further than this under the height it clears to, which
# keeps the ground within the road's bank. Lowering all four alike, where a neighbouring road's
# bank stood on one side of a cell, dug the other side 16 m out from under the Harbour-Greenwood
# pass, and 190 m under a Frostholm road (the user, 27 Dec: "missing ground").
CLEAR_DIG = 0.6
# Enough for the high corners alone to come down a mountain side; it stops once the road is clear.
CLEAR_ROUNDS = 200
REACH = math.ceil(SPACING * 1.5)  # road points either side of a cell's one, for carve()
HALF = (RES - 1) / 2
BAND = 512  # rows per band
SEED = 41
# Vael tops out at 1150 m since 13 Nov (760 before), the old island's 900 m-odd: one treeline.
TREELINE = 820.0
SNOWLINE = 900.0
WOODS = 160.0  # m from the ring: trees stand this far out
# Past WOODS, to FAR_WOODS, a sparse far forest every FAR_STEP m (trees_far.json): it casts no
# shadow and is only seen from a distance, so the hills to the horizon aren't bare.
FAR_WOODS, FAR_STEP, FAR_MAX = 3500.0, 42.0, 150000
TREE_STEP = 7.0  # m between candidate stems
STAND_GAP = 0.05  # the wood left in the gaps between stands (trees_band)
# m the wood's edge steps back from the road along open stretches. 0: at 16 (v138) it took
# road_kept's shade trees off the path; the glades between stands already break the wall.
EDGE_WANDER = 0.0
PIECE = 1000  # road points (1 m apart) per road mesh
MIN_STRETCH = 1500.0  # m: shorter biome runs join neighbour (keeps Harbor & Coast distinct)
# A route adds to the carved and meshed road if more than COVER_GAP of its metres lie over
# COVER_FAR m from the routes already taken (covering()).
COVER_FAR, COVER_GAP = 6.0, 200
# The dirt path sits 2 cm lower than tarmac (-4 cm total vs centre), staying 10 cm clear above
# clear_points' -14 cm terrain bed so 7 m landscape triangles never poke through and bury dirt.
PATH_SINK, PATH_SPREAD = 2.0, 1.7
# The road's surface by stretch: asphalt near people, a compacted dirt path in the remote
# country (the user, 11 Nov: "it should stay a path in the more remote regions").
REMOTE = {"The Moor", "Vael"}
# A stretch is named for its island, with the harbour town and its farmland apart.
CHAIN_NAMES = {
    "town": "Harbor",
    "meadow": "The Coast",
    "forest": "Greenwood",
    "heath": "The Moor",
    "mountain": "Vael",
    "snow": "Frostholm",
}
# The mountain's stretches stay asphalt from either end until the road has climbed this far (m):
# the dirt path starts with the climb, not at the shore (the user, 13 Nov: "keep an asphalt road
# in Vael until the climb starts").
PAVED_TO_CLIMB = {"Mountain", "Vael"}
CLIMB_RISE = 20.0


def coords(idx):
    return ((np.asarray(idx, dtype=np.float64) - HALF) * SPACING).astype(np.float32)


class Plan:
    """The world plan's heights and what goes with them, sampled anywhere in world metres."""

    def __init__(self):
        self.h = np.load(f"{PLAN}/height.npy")
        self.res = self.h.shape[0]
        self.spacing = EXTENT / (self.res - 1)
        land = self.h > 0
        self.inland = (ndimage.distance_transform_edt(land) * self.spacing).astype(np.float32)
        gy, gx = np.gradient(self.h, self.spacing)
        self.slope = np.hypot(gx, gy).astype(np.float32)
        # The harbour, m (make_chain's landmark).
        self.harbour = tuple(CHAIN.get("landmarks", {}).get("harbour", (0, 0)))
        with np.load(f"{PLAN}/weights.npz") as f:
            self.w = {k: f[k].astype(np.float32) for k in f.files}

    def at(self, a, x, y, order=1):
        col = x / self.spacing + (self.res - 1) / 2
        row = y / self.spacing + (self.res - 1) / 2
        return ndimage.map_coordinates(a, [row, col], order=order, mode="nearest").astype(
            np.float32
        )


def weights(plan, x, y):
    """Each biome's share of the ground at (x, y) m."""
    return {k: plan.at(v, x, y) for k, v in plan.w.items()}


# Rock benches (13 Nov, the AAA review: "terraces steep ground into benches so rock reads as
# strata"): STRATA m between ledges, on ground steeper than STEEP_ROCK in rocky country.
STRATA = 24.0
STEEP_ROCK = (0.55, 1.0)


def benches(x, y, base, slope, rocky):
    """How far (m, at most 0) to lower the ground so steep rocky slopes step down in ledges: a
    flat-ish bench, then a riser, the layers tilted by a broad noise so they aren't contours."""
    tilt = (mi.fbm(x, y, 900, 2, SEED + 31) - 0.5) * 2 * STRATA * 1.5
    hb = base + tilt
    f = hb / STRATA - np.floor(hb / STRATA)
    step = (mi.smoothstep(0.55, 0.95, f) - f) * STRATA  # -0.55..0 strata: the bench cut back
    where = mi.smoothstep(*STEEP_ROCK, slope) * rocky
    return np.minimum(step, 0.0) * 0.75 * where


def detail(x, y, base, slope):
    """Relief the 28 m plan can't hold: gullies, swells and crags on the steep and high
    ground. Nothing finer than the landscape's grid."""
    steep = np.clip(
        mi.smoothstep(0.15, 0.5, slope) + mi.smoothstep(TREELINE + 30, TREELINE + 230, base), 0, 1
    )
    gully = (mi.fbm(x * 1.0, y * 0.35, 220, 4, SEED) - 0.5) * 14
    swell = (mi.fbm(x, y, 520, 3, SEED + 7) - 0.5) * 18
    crag = (mi.ridged(x, y, 120, 4, SEED + 13) - 0.35) * 12 * steep
    fine = (mi.fbm(x, y, 45, 3, SEED + 21) - 0.5) * 3
    land = mi.smoothstep(2.0, 12.0, base)
    return (gully + swell + crag + fine) * land


def ground(plan):
    """Heights at SPACING: the plan bicubic plus detail, band by band."""
    h = np.empty((RES, RES), dtype=np.float32)
    cols = np.arange(RES)
    for r0 in range(0, RES, BAND):
        rows = np.arange(r0, min(r0 + BAND, RES))
        y, x = np.meshgrid(coords(rows), coords(cols), indexing="ij")
        base = plan.at(plan.h, x, y, order=3)
        slope = plan.at(plan.slope, x, y)
        h[rows] = base + detail(x, y, base, slope)
        extra_rock = plan.w.get("snow", plan.w.get("desert"))
        rocky = plan.at(plan.w["mountain"], x, y) + (
            plan.at(extra_rock, x, y) if extra_rock is not None else 0.0
        )
        rocky = rocky + 0.6 * plan.at(plan.w["heath"], x, y)
        h[rows] += benches(x, y, base, slope, np.clip(rocky, 0, 1))
    return h


def plan_routes():
    """The plan's routes, the level's default first: [{"key", "title", "blurb", "xyz" (every 10
    m), "bridges" ((first, last) indices into xyz)}], as make_chain.py writes them."""
    with open(f"{PLAN}/roads.json") as f:
        return json.load(f)["routes"]


def covering(lines):
    """The fewest routes whose roads cover every route's: each route in turn, if more than
    COVER_GAP of its points are over COVER_FAR from those already taken. On the hub plan that's
    the Grand Tour and the coast road."""
    taken = []
    for key, (line, _) in lines.items():
        if not taken:
            taken.append(key)
            continue
        tree = cKDTree(np.vstack([lines[k][0][:, :2] for k in taken]))
        d, _ = tree.query(line[:, :2])
        if (d > COVER_FAR).sum() > COVER_GAP:
            taken.append(key)
    return taken


def carve(h, line, bridge, closed=True, raised=None):
    """make_island.carve in tiles: the ground cut and filled to the road `line`, but for the sea
    under a bridge (`bridge`: per point), which keeps its depth, and the ground under the raised
    trail (`raised`: m over the ground per point, or None), which keeps its own height (the
    streets pass under). `closed`: the line's end runs back to its start (a ride), else it's one
    road between two junctions. Returns the distance (m) to the road for each sample, capped at
    1000."""
    xy, z = line[:, :2], line[:, 2]
    n = len(xy)
    after = np.roll(np.arange(n), -1) if closed else np.minimum(np.arange(n) + 1, n - 1)
    col = np.round(xy[:, 0] / SPACING + HALF).astype(int)
    row = np.round(xy[:, 1] / SPACING + HALF).astype(int)
    dist_all = np.full((RES, RES), 1000.0, dtype=np.float32)
    tile, margin = 1024, int(WOODS / SPACING) + 8
    for r0 in range(0, RES, tile):
        for c0 in range(0, RES, tile):
            ra, rb = max(r0 - margin, 0), min(r0 + tile + margin, RES)
            ca, cb = max(c0 - margin, 0), min(c0 + tile + margin, RES)
            inside = np.flatnonzero((row >= ra) & (row < rb) & (col >= ca) & (col < cb))
            if not len(inside):
                continue
            target = np.full((rb - ra, cb - ca), -1, dtype=np.int64)
            target[row[inside] - ra, col[inside] - ca] = inside
            dist, (ri, ci) = ndimage.distance_transform_edt(target < 0, return_indices=True)
            dist = (dist * SPACING).astype(np.float32)
            nearest = target[ri, ci]
            py, px = np.meshgrid(
                coords(np.arange(ra, rb)), coords(np.arange(ca, cb)), indexing="ij"
            )
            p = np.stack([px, py], axis=-1).astype(np.float64)

            def along(a, b, p=p):
                d = xy[b] - xy[a]
                length2 = np.maximum((d * d).sum(-1), 1e-9)
                t = np.clip(((p - xy[a]) * d).sum(-1) / length2, 0, 1)
                off = p - (xy[a] + d * t[..., None])
                return (off * off).sum(-1), z[a] + (z[b] - z[a]) * t

            # The road's nearest grid cell holds one of the ~14 metre points through it, often
            # not the one nearest the sample: checking only that point's two segments measured
            # samples 10 m out as 20 (11 Nov), so the verge stopped short and grass grew through
            # the tarmac. Every segment within a cell and a half of it is checked.
            gap, bed = np.full(nearest.shape, np.inf), np.zeros(nearest.shape)
            pick = nearest
            for k in range(-REACH, REACH):
                a = (nearest + k) % n if closed else np.clip(nearest + k, 0, n - 1)
                g, zz = along(a, after[a])
                closer = g < gap
                gap, bed = np.where(closer, g, gap), np.where(closer, zz, bed)
                pick = np.where(closer, a, pick)
            bed = (bed - 0.15).astype(np.float32)
            dist = np.sqrt(gap).astype(np.float32)
            sub = h[ra:rb, ca:cb]
            # Cuts into steep hills keep BANK_SLOPE (0.7) so mountain slopes aren't carved away,
            # while fill embankments use a gentler 0.28 slope + wider ease so dune/coast roads
            # (ride_05_the coast, roundabout) don't sit on knife-edged triangular levees (G5).
            d_edge = np.maximum(dist - mi.ROAD_HALF - FLAT, 0)
            out_cut = d_edge * mi.BANK_SLOPE
            out_fill = d_edge * 0.28
            capped = np.maximum(np.minimum(sub, bed + out_cut), bed - out_fill)
            ease = np.where(sub < bed, mi.smoothstep(0, 8, out_fill), mi.smoothstep(0, 4, out_cut))
            result = bed + (capped - bed) * ease
            keep = mi.smoothstep(mi.CORRIDOR * 0.6, mi.CORRIDOR, dist)
            result = result + (sub - result) * keep
            # No causeway: a bridge's sea stays sea. Its ends ashore are carved like the road.
            result = np.where(bridge[pick] & (sub < 0.5), sub, result)
            if raised is not None:
                # Only under the deck itself (slab half-width 3.9 m, walls at 3.8 m): `pick` is
                # the nearest point of a long edge whose lift can be positive hundreds of metres
                # away, and without this distance guard it truncated terrain across whole tiles
                # (e.g. 25.8 m under the 33 m Big Sur coast road at feat_coast_rails_drop).
                under = mi.smoothstep(DECK_FILL, DECK_FILL + 1.5, raised[pick])
                under = under * (1.0 - mi.smoothstep(4.5, 6.5, dist))
                result = result + (np.minimum(sub, bed - 1.0) - result) * under
            # Only the tile's own samples: the margin belongs to its neighbours.
            ir = slice(r0 - ra, r0 - ra + min(tile, RES - r0))
            ic = slice(c0 - ca, c0 - ca + min(tile, RES - c0))
            h[r0 : r0 + tile, c0 : c0 + tile] = result[ir, ic]
            dist_all[r0 : r0 + tile, c0 : c0 + tile] = np.minimum(dist[ir, ic], 1000.0)
    return dist_all


def frost_gorge(h, legs):
    """Open the bay valley through the massif, beyond the ordinary road cut.

    Take the lower of the two banks, not the last road carved: the returning
    leg mustn't build a spine back up between the two. Vary the width along
    the valley and break the slope into snow shelves and rock outcrops.
    """
    reach = 540.0
    for line in legs:
        xy = line[:, :2]
        lo = np.floor((xy.min(axis=0) - reach) / SPACING + HALF).astype(int)
        hi = np.ceil((xy.max(axis=0) + reach) / SPACING + HALF).astype(int)
        cols, rows = (slice(max(0, a), min(RES, b)) for a, b in zip(lo, hi, strict=True))
        x, y = np.meshgrid(coords(np.arange(RES)[cols]), coords(np.arange(RES)[rows]))
        d, j = cKDTree(xy).query(np.stack([x, y], axis=-1))
        width = mi.fbm(x, y, 135, 3, SEED + 71) - 0.5
        rise = np.maximum(d - 14 - 24 * width, 0) * 0.67
        # Break the slopes along world-space ribs, not at regular heights:
        # contour steps make stripes of rock and snow around the whole bend.
        ribs = mi.ridged(x, y, 90, 3, SEED + 72)
        shelves = mi.smoothstep(0.35, 0.75, ribs) - 0.5
        rise += mi.smoothstep(0, 32, rise) * (12 * shelves + 18 * width)
        bank = ndimage.gaussian_filter(line[j, 2] + rise, 0.8)
        patch = h[rows, cols]
        patch -= np.maximum(patch - bank, 0) * (1 - mi.smoothstep(400, reach, d))


def clear_road(h, line, below=0.1, rounds=CLEAR_ROUNDS, closed=True):
    """Lowers the ground wherever it would show through the road: carve() sets each sample to
    its nearest road point's height, but on bends the bilinear ground between 14 m samples rose
    up to 0.8 m over the tarmac (11 Nov, 5% of the ring). Samples the road's centre and edges
    every metre and drops each offending cell's corners until the ground is `below` m under."""
    xy, z = line[:, :2], line[:, 2]
    d = np.roll(xy, -1, axis=0) - np.roll(xy, 1, axis=0) if closed else np.gradient(xy, axis=0)
    side = np.stack([-d[:, 1], d[:, 0]], axis=-1) / np.maximum(np.hypot(*d.T), 1e-9)[:, None]
    offsets = (-mi.ROAD_HALF - 0.5, -mi.ROAD_HALF / 2, 0.0, mi.ROAD_HALF / 2, mi.ROAD_HALF + 0.5)
    p = np.concatenate([xy + side * o for o in offsets])
    clear_points(h, p, np.tile(z, len(offsets)), below, rounds)


def clear_points(h, p, z, below=0.14, rounds=CLEAR_ROUNDS):
    """Drops the ground's cells under points `p` ((n, 2) m) until it's `below` m under `z`, no
    corner more than CLEAR_DIG under that: only the corners standing high keep coming down."""
    top = z - below
    c, r = p[:, 0] / SPACING + HALF, p[:, 1] / SPACING + HALF
    r0, c0 = np.floor(r).astype(int), np.floor(c).astype(int)
    for _ in range(rounds):
        over = ndimage.map_coordinates(h, [r, c], order=1) - top
        k = np.flatnonzero(over > 0.005)
        if not len(k):
            break
        for dr in (0, 1):
            for dc in (0, 1):
                rr, cc = r0[k] + dr, c0[k] + dc
                low = np.maximum(h[rr, cc] - over[k] - 0.01, top[k] - CLEAR_DIG)
                np.minimum.at(h, (rr, cc), low)
    over = ndimage.map_coordinates(h, [r, c], order=1) - top - below
    print(f"road cleared: ground at most {over.max():.2f} m over the tarmac", flush=True)


# The road distance map (road_dist.png, read by oc_climb._road_hide): each sample's offset to the
# nearest road centre within DIST_NEAR m, which the plants' vertex shader reads at each plant's
# base to drop any plant standing on the tarmac. The grass map has a sample (7 m) per texel, so
# the paint alone can't stop grass at the road's edge: a verge wide enough to keep blades off the
# tarmac left 14..21 m of bare turf beside the road (12 Nov stills). Offsets, not distances,
# because they interpolate linearly across the road, so the bilinear sample is right to a few cm.
# They are stored premultiplied by a near flag (B), so a sample past DIST_NEAR doesn't drag its
# near neighbours' offsets: (R, G) = (flag * offset / DIST_NEAR + 1) / 2.
DIST_NEAR = 16.0
DIST_SIZE = 4096  # the texture, RES padded to a power of two; the padding is far


def road_distance(lines, narrow=None, sandy=None, closed=None, scales=None, forest=None):
    """Writes OUT/road_dist.png from every route's centre line. `narrow`, a mask per route key,
    marks the gravel path's points: their offsets are stretched by ROAD_HALF / PATH_HALF, so the
    fold's one "Road clear" (the road's half width plus a reach) stops at the path's own edge.
    Until 23 Nov it cleared 0.9 m of the ground beside each path, where only the road mesh's
    earth bank showed, a smooth green lip (Vael, the Moor). `closed` {key: True, False or None}
    says whether a line runs back to its start, is open (an edge), or is loose points (a
    junction pad's core); a missing key is closed. `scales` {key: s} stretches a key's offsets
    by s after the wide-road rule: Harbour Town's concrete strips, dense loose points each
    folding the blades within (ROAD_HALF + 0.40) / s of itself. `forest` marks asphalt points
    eligible for the fine map's Greenwood verge correction."""
    pts, scale, sand, verge = [], [], [], []
    for key, (line, _bridge) in lines.items():
        p = line[:, :2]
        shape = True if closed is None else closed.get(key, True)
        seg = np.roll(p, -1, axis=0) - p
        if shape is None:
            seg[:] = 0.0
        elif not shape:
            seg[-1] = 0.0
        pts += [p + seg * t for t in (0.0, 0.25, 0.5, 0.75)]  # 0.25 m apart
        s = np.ones(len(p))
        if narrow is not None and key in narrow:
            # Asphalt clears to ROAD_HALF + 0.40 (2.15 m, off the shoulder), while dirt paths
            # clear to their mesh's visible edge: the 2 cm top ends at PATH_HALF (1.2 m) and
            # the 10 cm skirt runs out to 1.4 m, where it meets the ground. "Road clear"
            # (ROAD_HALF + blade reach = 1.99 map-m) starts the grass at 1.99 / 1.40 = 1.42 m,
            # 2 cm outside the skirt, full by 1.55 m. 1.22 left a 23 cm strip of bare ground
            # (teal on Vael, pale/grey on Moor); stretching past 1.42 m folds onto the skirt.
            s[narrow[key]] = 1.40
        scale += [s] * 4
        on = np.zeros(len(p), bool) if sandy is None or key not in sandy else sandy[key]
        sand += [on] * 4
        on = np.zeros(len(p), bool) if forest is None or key not in forest else forest[key]
        verge += [on] * 4
    pts, scale, sand = np.vstack(pts), np.concatenate(scale), np.concatenate(sand)
    verge = np.concatenate(verge)
    # Where a path meets or runs on a wider road, the road's width wins: never a blade on tarmac.
    wide = cKDTree(pts[scale == 1.0])
    if wide.n:
        gap, _ = wide.query(pts[scale > 1.0], distance_upper_bound=mi.ROAD_HALF + 2.0)
        s = scale[scale > 1.0]
        s[np.isfinite(gap)] = 1.0
        scale[scale > 1.0] = s
    town = np.zeros(len(pts), bool)
    if scales:
        at = 0
        for key, (line, _bridge) in lines.items():
            n = len(line) * 4
            if key in scales:
                scale[at : at + n] = scales[key]
                town[at : at + n] = True
            at += n
    groups = scale_groups(pts, scale)
    out = np.zeros((DIST_SIZE, DIST_SIZE, 4), np.uint8)
    out[..., :2] = 128
    cols = coords(np.arange(RES))
    near = 0
    for r0 in range(0, RES, BAND):
        r1 = min(r0 + BAND, RES)
        y, x = np.meshgrid(coords(np.arange(r0, r1)), cols, indexing="ij")
        here = np.column_stack([x.ravel(), y.ravel()]).astype(np.float64)
        idx, hit = scaled_nearest(groups, here)
        v = np.zeros_like(here)
        v[hit] = (pts[idx[hit]] - here[hit]) * scale[idx[hit], None]
        enc = np.clip(np.round((v / DIST_NEAR + 1) / 2 * 255), 0, 255).astype(np.uint8)
        enc[~hit] = 128
        block = out[r0:r1, :RES]
        block[..., 0] = enc[:, 0].reshape(x.shape)
        block[..., 1] = enc[:, 1].reshape(x.shape)
        block[..., 2] = np.where(hit, 255, 0).reshape(x.shape)
        # A: the nearest centre is a path's on sand, which has no mesh: the ground draws it.
        track = np.zeros(len(here), bool)
        track[hit] = sand[idx[hit]]
        block[..., 3] = np.where(track, 255, 0).reshape(x.shape)
        near += int(hit.sum())
    Image.fromarray(out, "RGBA").save(f"{OUT}/road_dist.png")
    print(f"road distance: {near} samples within {DIST_NEAR:.0f} m", flush=True)
    grow = ndimage.binary_dilation(out[:RES, :RES, 2] > 0, iterations=1)
    del out
    # Keep the existing junction protection: use the verge correction only on Greenwood
    # asphalt, outside the interpolation footprint of pads, other surfaces and transitions.
    if verge.any():
        gap, _ = cKDTree(pts[~verge]).query(pts[verge], distance_upper_bound=2 * DIST_NEAR)
        verge[verge] = ~np.isfinite(gap)
    fine_distance(pts, scale, groups, grow, verge)
    town_distance(pts, scale, groups, town)


# The fine road map (road_fine.png, read by the blade, plant and prop fold): road_dist.png's
# offsets at half its spacing (3.5 m), near the roads only. Offsets interpolate truly across one
# straight road, but where texels point at different centres (a junction's legs and pad, the
# wedge between two legs, a roundabout's ring) the bilinear blend went wrong both ways at 7 m: up
# to 35 m2 of blades on a junction's tarmac and 80 m2 of bare turf in a wedge (v163, both
# reviews). Half the spacing roughly halved the first and ended most of the second (out/qa/pads).
FINE_SIZE = 8192  # texels: 2 * (RES - 1) + 1 = 8129, padded far


# The town's own fold map (road_town.png and .json). A front walk is 1.2 m wide and folds at a
# scale of 2.4, so between two 3.5 m fine texels either side of it the blended distance read up
# to 4 m, past the 2.15 m clear, and blades grew in the middle of the walks (v168
# feat_street_walk). Offsets blended right there only by cancelling, which bared the lawns
# between walks (v166). At 0.875 m the blend stays within about 1 m of a walk's line.
TOWN_TEXEL = 0.875  # m
TOWN_MAX = 4096  # texels a side; a larger town coarsens the texel


def town_distance(pts, scale, groups, town):
    """Writes OUT/road_town.png, the scaled distance / DIST_NEAR in every channel (255 far) over
    the town strips' bounds plus DIST_NEAR, and road_town.json with its origin (m, texel 0's
    centre), texel (m) and size (columns, rows). Removes both without a town."""
    png, meta = f"{OUT}/road_town.png", f"{OUT}/road_town.json"
    for path in (png, meta):
        if os.path.exists(path):
            os.remove(path)
    if not town.any():
        return
    lo = pts[town].min(0) - DIST_NEAR
    span = pts[town].max(0) + DIST_NEAR - lo
    texel = max(TOWN_TEXEL, float(span.max()) / (TOWN_MAX - 1))
    cols, rows = (np.ceil(span / texel).astype(int) + 1).tolist()
    out = np.full((rows, cols), 255, np.uint8)
    for r0 in range(0, rows, 512):
        r = np.arange(r0, min(rows, r0 + 512))
        x, y = np.meshgrid(lo[0] + np.arange(cols) * texel, lo[1] + r * texel)
        here = np.column_stack([x.ravel(), y.ravel()])
        idx, hit = scaled_nearest(groups, here)
        d = np.ones(len(here))
        d[hit] = np.hypot(*(pts[idx[hit]] - here[hit]).T) * scale[idx[hit]] / DIST_NEAR
        out[r] = np.clip(np.round(d * 255), 0, 255).astype(np.uint8).reshape(len(r), cols)
    Image.fromarray(np.repeat(out[..., None], 4, 2), "RGBA").save(png)
    with open(meta, "w") as f:
        json.dump({"origin": lo.tolist(), "texel": texel, "size": [cols, rows]}, f)
    print(f"town fold map: {cols} x {rows} at {texel:.3f} m", flush=True)


def scale_groups(pts, scale):
    """A KD tree per distinct offset scale: [(tree, indices into pts, scale)]."""
    groups = []
    for s in np.unique(scale):
        sel = np.flatnonzero(scale == s)
        groups.append((cKDTree(pts[sel]), sel, float(s)))
    return groups


def scaled_nearest(groups, here):
    """Each point of `here`'s nearest centre by scaled distance, the measure the fold tests
    (index into pts), and whether one lies within DIST_NEAR. Until 27 Nov the plain nearest
    won: by the town's kerb a gutter point (scale 7) 1.4 m off beat the street's centre 1.8 m
    off, so the fold read 10 m there, and half the street and sidewalk kept their blades
    (v164's feat_street_walk; out/qa/town/fold/walk_emul.py)."""
    best = np.full(len(here), np.inf)
    idx = np.zeros(len(here), np.int64)
    for tree, sel, s in groups:
        d, k = tree.query(here, distance_upper_bound=DIST_NEAR, workers=-1)
        better = np.isfinite(d) & (d * s < best)
        best[better] = d[better] * s
        idx[better] = sel[k[better]]
    return idx, np.isfinite(best)


def fine_distance_alpha(raw_d, verge, spacing, scale):
    """Keep the scalar fallback from unfolding plants too early on isolated forest asphalt.

    Bilinear interpolation of unsigned distances across a straight centreline fills in
    its V-shaped minimum. The RG offsets stay linear there. For A, subtract the maximum
    weighted texel-centre distance (half a texel diagonal), plus lookup/UNORM slack,
    so A cannot report windrows of roots on the pavement as off-road. A stretched offset
    (scale > 1, the dirt paths) scales that texel-centre error too: at 1.40x the old 0.25 m
    bias let A reach 2.2 m on the path between 3.5 m texels, past Road clear (1.99 m), so
    blades grew across Vael's bends. Subtract the scaled half diagonal for those groups;
    leave the unscaled 0.25 m cancellation guard elsewhere, especially at road pads.
    """
    texel = spacing / math.sqrt(2)
    bias = np.where(verge, texel + 0.20, 0.25)
    bias = np.where(scale > 1.0, np.maximum(bias, scale * texel + 0.20), bias)
    return np.maximum(raw_d - bias, 0.0)


def fine_distance(pts, scale, groups, grow, verge):
    """Writes OUT/road_fine.png, encoded as road_dist.png (no sand flag): texel j's centre is
    at (j - (RES - 1)) * SPACING / 2. `grow` (RES x RES) marks the coarse samples near a road,
    grown by one, the only places it queries."""
    n = 2 * (RES - 1) + 1
    j = np.minimum((np.arange(n) + 1) // 2, RES - 1)
    rows, cols = np.nonzero(grow[np.ix_(j, j)])
    here = (np.column_stack([cols, rows]).astype(np.float64) - (RES - 1)) * SPACING / 2
    idx, hit = scaled_nearest(groups, here)
    v = np.zeros_like(here)
    v[hit] = (pts[idx[hit]] - here[hit]) * scale[idx[hit], None]
    enc = np.clip(np.round((v / DIST_NEAR + 1) / 2 * 255), 0, 255).astype(np.uint8)
    enc[~hit] = 128
    # Continuous linear offset instead of a hard step cliff: prevents 3.5 m grid-phase aliasing
    # (alternating S-shaped bare strips on left/right asphalt shoulders) while keeping worst-case
    # 45-degree asphalt edge reads (1.90 m at 0.25 offset) strictly below ROAD_REACH (2.05 m) and
    # letting grass hug asphalt dirt/grass shoulders ~30 cm closer than the old 0.55 offset.
    raw_d = np.hypot(v[:, 0], v[:, 1])
    clamped_d = fine_distance_alpha(raw_d, verge[idx], SPACING / 2, scale[idx])
    dist = np.where(hit, clamped_d / DIST_NEAR, 1.0)
    out = np.zeros((FINE_SIZE, FINE_SIZE, 4), np.uint8)
    out[..., :2] = 128
    out[..., 3] = 255
    out[rows, cols, 0], out[rows, cols, 1] = enc[:, 0], enc[:, 1]
    out[rows, cols, 2] = np.where(hit, 255, 0)
    out[rows, cols, 3] = np.clip(np.round(dist * 255), 0, 255).astype(np.uint8)
    Image.fromarray(out, "RGBA").save(f"{OUT}/road_fine.png")
    print(f"fine road distance: {int(hit.sum())} samples within {DIST_NEAR:.0f} m", flush=True)


# The canopy map (canopy.png, read by oc_climb's ground): how much each sample lies under the
# near trees' crowns, 0 to 1. The woods' floor grows its grass patches only where it is low, so
# under the trunks it is litter and the deadfall reads, and the grass keeps to the light between
# them: at one share everywhere, knee-high blades buried every log (v129, g7c; Gemini, g7).
# A broadleaf's crown is 10-16 m across, not the old 0.8-sample (5.6 m) sigma's footprint: that
# narrow blur left neighbouring beech and pine crowns at cover 0.2-0.4 even under a closed
# tunnel, so paint_litter kept bright grass under them (art-direction fix 9).
CANOPY_SIGMA = 1.4  # samples (7 m): a crown's spread, smoothed
CANOPY_GAIN = 1.8  # stems per smoothed sample for e^-1 open sky: a lone tree shades about half


def canopy_map(stems):
    """The near trees' crown cover, 0..1 per sample (RES x RES, rows north), from their stems
    ([kind, x, y, z, yaw, scale] in cm); also written as OUT/canopy.png, 8-bit grey at
    road_dist.png's size and texels, to look at. Snags have no crown."""
    grid = np.zeros((RES, RES), np.float32)
    for kind, x, y, _z, _yaw, scale in stems:
        if kind == "snag":
            continue
        c, r = round(x / 100 / SPACING + HALF), round(y / 100 / SPACING + HALF)
        if 0 <= r < RES and 0 <= c < RES:
            grid[r, c] += max(float(scale), 0.5)
    dense = ndimage.gaussian_filter(grid, CANOPY_SIGMA) * (2 * math.pi * CANOPY_SIGMA**2)
    cover = 1.0 - np.exp(-dense / CANOPY_GAIN)
    out = np.zeros((DIST_SIZE, DIST_SIZE), np.uint8)
    out[:RES, :RES] = np.round(cover * 255)
    Image.fromarray(out, "L").save(f"{OUT}/canopy.png")
    print(f"canopy: {float((cover > 0.5).mean()) * 100:.1f}% of the map under crowns", flush=True)
    return cover


# The woods' floor turns from Forest (grass patches and their blades) to Litter as the crowns
# close: none in a gap, all of it under a closed canopy. The canopy fade was a texture in the
# ground material until it hung the editor's grass build (g7f): the layer carries it instead.
# Fully litter from cover 0.45: at (0.3, 0.8) a 0.65 crown left 20% of its Forest and Grass weight,
# and at 160-240 blades a square metre per unit weight that is still a meadow over the logs (v130).
LITTER_COVER = (0.15, 0.45)
# The road's wooded margin is the Grass layer (paint_band), and it ran under the crowns to the
# deadfall 10-20 m off, hiding it (v130): under the crowns it turns to Litter too, from
# LITTER_VERGE m off the road's centre (fully by the second), so a sunny verge stays at the edge.
# Fix 9: 7-10 m still left a 3-5 m bright lawn strip under the closed tunnel in ride_02; the
# shoulder ends at ~4.1 m, so the leaf mould now begins just past the dirt verge (4.5-7 m).
LITTER_VERGE = (4.5, 7.0)


def written_road_distance():
    """Each sample's distance to a road's centre (m) from OUT/road_dist.png, DIST_NEAR and over
    where none is near."""
    rg = np.asarray(Image.open(f"{OUT}/road_dist.png"))[:RES, :RES]
    off = (rg[..., :2].astype(np.float32) / 255 * 2 - 1) * DIST_NEAR
    return np.where(rg[..., 2] > 0, np.hypot(off[..., 0], off[..., 1]), DIST_NEAR)


def paint_litter(cover):
    """Moves the Forest weight under the crowns, and the Grass weight there past the verge, to
    Litter, in the written .r8 layers."""
    dist = written_road_distance()
    share = mi.smoothstep(*LITTER_COVER, cover)
    litter = np.memmap(f"{OUT}/Litter.r8", np.uint8, "r+", shape=(RES, RES))
    total = np.zeros((RES, RES), np.uint16)
    for name, part in (("Forest", share), ("Grass", share * mi.smoothstep(*LITTER_VERGE, dist))):
        layer = np.memmap(f"{OUT}/{name}.r8", np.uint8, "r+", shape=(RES, RES))
        moved = np.round(layer * part).astype(np.uint8)
        layer[:] = layer - moved
        layer.flush()
        total += moved
    litter[:] = np.minimum(total, 255)
    litter.flush()
    moved = litter
    print(f"litter: {float((moved > 127).mean()) * 100:.2f}% of the map", flush=True)


# The cut banks' bare ground: fully bare where the cut is CUT_BARE m deep, within CUT_REACH m.
CUT_BARE, CUT_REACH = 2.0, 45.0


def paint_band(x, y, h, slope, d, w, inland, cut=None):
    """Each layer's weight, 0..1, for one band; `cut` (m) is how far carve() lowered the ground."""
    n = lambda s, seed, octaves=3: mi.fbm(x, y, s, octaves, SEED + seed)  # noqa: E731
    shoulder = mi.smoothstep(mi.ROAD_HALF + 0.9, mi.ROAD_HALF + 0.2, d)
    rock = mi.smoothstep(0.75, 1.05, slope) * mi.smoothstep(10.0, 25.0, d)
    high = w["mountain"] + w["heath"]
    # Alpine turf holds to about 40 degrees: from 0.45 the mountain's open slopes behind the
    # verges were bare grey rock with a few clumps (ride_02's bank, v115).
    rock = np.maximum(rock, high * mi.smoothstep(0.65, 0.95, slope) * mi.smoothstep(15, 30, d))
    # The sea cliffs: their faces read as turf at 0.75 (v45 stills), so rock from 0.35 near water.
    sea = mi.smoothstep(80.0, 30.0, inland) * (h > 6)
    rock = np.maximum(rock, sea * mi.smoothstep(0.35, 0.6, slope) * mi.smoothstep(10, 25, d))
    snow = mi.smoothstep(SNOWLINE - 40, SNOWLINE + 40, h + 90 * (n(70, 1) - 0.5))
    snow *= 1 - mi.smoothstep(0.7, 1.1, slope)
    # Frostholm (snow island): blanketed in crisp winter snow right down to the plowed asphalt,
    # exposing dark alpine rock only on steep crags and cliff walls.
    harbour_coast = np.clip(w["town"] + w["meadow"], 0.0, 1.0)
    # Full snow from a third of Frostholm's share: at its blend's half (mid slopes) the snow was
    # 0.5 and grass grew through the rest (Grass 0.19 / Rock 0.31 / Snow 0.5, 30 Nov review).
    frost = mi.smoothstep(0.05, 0.35, w.get("snow", np.zeros_like(h))) * (1.0 - harbour_coast)
    w_desert = w.get("desert", np.zeros_like(h))
    snow = np.maximum(snow, frost * (1 - mi.smoothstep(0.55, 0.90, slope)))
    rock = np.maximum(rock, frost * mi.smoothstep(0.50, 0.85, slope))
    rock *= 1 - snow
    # Gap 5, cut and fill: where the road was cut into a hill its bank is bare, earth in the low
    # country and rock in the high (the Moor's cut read as a lime lawn, wf_55000); the fill
    # below the road grows over. Patchy, with turf hanging over the bank's top.
    face = np.zeros_like(h)
    if cut is not None:
        face = mi.smoothstep(0.5, CUT_BARE, cut) * mi.smoothstep(0.25, 0.5, slope)
        face *= mi.smoothstep(CUT_REACH, CUT_REACH * 0.6, d) * (0.55 + 0.45 * n(9, 8))
        face *= 1 - snow
        rock = np.maximum(rock, face * np.clip(high + w_desert + frost, 0, 1))
        face *= np.clip(1 - high - w_desert - frost, 0, 1)
    beach_top = 2.8 + 1.2 * n(300, 2)
    # Keep golden sand strictly along the shoreline strip (0..22 m inland) so coastal roads hugging
    # the shore (~22 m inland) run through lush green coastal grass with sand down at the water.
    beach = mi.smoothstep(beach_top + 1.2, beach_top - 0.8, h) * mi.smoothstep(24, 10, inland)
    beach = np.maximum(beach, h < 0.5) * (1 - frost)
    # Full park wherever the town or meadow has any real share: at their blend's ~0.75 a quarter
    # of the beach's sand stayed under road_kept's verge, pale through the grass (v116).
    park = mi.smoothstep(0.1, 0.4, harbour_coast)
    lakefront_park = park * mi.smoothstep(6.0, 12.0, inland) * (h > 0.6)
    beach = beach * (1.0 - lakefront_park)
    desert = w_desert * (1.0 - harbour_coast)
    # The shoulder is bare sand (Verge) only in the desert and on the beaches. In the green
    # stretches the meadow, heath or forest runs to the tarmac, and the plants' shaders drop
    # whatever stands on it (road_distance). On Frostholm, snow runs right to the plowed asphalt.
    dry = np.clip(beach + desert, 0, 1)
    rock = rock * (1 - shoulder)
    snow = np.where(frost > 0.2, snow, snow * (1 - shoulder))
    face = face * (1 - shoulder)
    # Woods: the forest's and the mountain's below the treeline, copses in the meadows, with
    # clearings; open grass in the meadows, the town, the heath and above the trees.
    alpine = mi.smoothstep(TREELINE - 30, TREELINE + 15, h + 40 * (n(90, 3) - 0.5))
    clearing = mi.smoothstep(0.62, 0.72, n(160, 4))
    copse = mi.smoothstep(0.6, 0.68, n(240, 5))
    wooded = (w["forest"] + w["mountain"]) * (1 - clearing) + w["meadow"] * copse
    wooded = wooded + w["heath"] * mi.smoothstep(0.66, 0.72, n(200, 6))
    wooded = wooded + lakefront_park * mi.smoothstep(0.54, 0.68, n(180, 9))
    wooded = np.clip(wooded, 0, 1) * (1 - alpine)
    # A wood's road has a grassy margin where the light gets in: forest to the path left its dark
    # bare floor in a band where the road fold clears the understory (Vael, v93). The margin was
    # the shoulder alone, 0.9 m that the fold flattens, so forest roads had no blades at all
    # (Greenwood's start, 5 Dec): it runs 3-6 m past the tarmac, ragged, before the woods' floor.
    margin = mi.ROAD_HALF + 3.0 + 3.0 * n(25, 10)
    wooded = wooded * mi.smoothstep(margin - 1.5, margin + 1.5, d)
    soft = (1 - rock) * (1 - snow) * (1 - face) * (1 - shoulder * dry)
    out = {
        "Sand": soft * beach,
        "Desert": soft * (1 - beach) * desert,
    }
    green = soft * (1 - beach) * (1 - desert)
    out["Forest"] = green * wooded
    # The Moor's open ground is heath, with patches of turf a hundred metres or so across.
    heath = w["heath"] * (0.3 + 0.7 * mi.smoothstep(0.38, 0.58, n(130, 7)))
    open_grass = green * (1 - wooded) * (1 - heath)
    # Harbour Town / Chicago Lakefront Trail gets short, freshly mowed park lawn (Dirt layer:
    # dense short blade_short + clover, no tall meadow weeds/wildflowers) (G6).
    mown = mi.smoothstep(0.15, 0.5, w["town"])
    out["Grass"] = open_grass * (1 - mown)
    out["Heath"] = green * (1 - wooded) * heath
    out["Rock"] = rock
    out["Snow"] = snow
    out["Dirt"] = face * (1 - rock) + open_grass * mown
    out["Verge"] = shoulder * dry
    out["Litter"] = np.zeros_like(out["Forest"])  # paint_litter, once the trees stand
    return {k: out[k].astype(np.float32) for k in LAYERS}


def at_stem(grid, px, py):
    """`grid` (the whole map, as h or dist) bilinearly at world points (m). Stems are jittered off
    their sample, so its height and road distance were metres out: on slopes trees floated or
    sank, and one stood in the road at the end of Vael's bridge (13 Nov QA)."""
    c = np.clip(np.asarray(px, np.float64) / SPACING + HALF, 0, RES - 1.001)
    r = np.clip(np.asarray(py, np.float64) / SPACING + HALF, 0, RES - 1.001)
    c0, r0 = c.astype(int), r.astype(int)
    fc, fr = c - c0, r - r0
    top = grid[r0, c0] * (1 - fc) + grid[r0, c0 + 1] * fc
    low = grid[r0 + 1, c0] * (1 - fc) + grid[r0 + 1, c0 + 1] * fc
    return top * (1 - fr) + low * fr


def species(rng, px, py, zz, snags):
    """Each stem's kind: pine above a wandering line and in stands below it, beech elsewhere, with
    birch in stands among the beech, windswept pine toward the treeline, and about `snags` of
    them dead (more near the treeline, where the weather kills them)."""
    line = 260 + 120 * (mi.fbm(px, py, 900, 3, SEED + 60) - 0.5)
    # Pine woods below the line too, in stands a few hundred metres across (G3: the woods were
    # all broadleaf under 260 m, where the direction wants red-brown pine trunks).
    pines = 0.85 * mi.smoothstep(0.5, 0.62, mi.fbm(px, py, 350, 2, SEED + 90))
    conifer = rng.random(len(zz)) < np.maximum(mi.smoothstep(line - 80, line + 80, zz), pines)
    wind = rng.random(len(zz)) < 0.1 + 0.7 * mi.smoothstep(TREELINE - 220, TREELINE - 40, zz)
    stand = mi.smoothstep(0.52, 0.6, mi.fbm(px, py, 180, 2, SEED + 80))
    birch = rng.random(len(zz)) < 0.1 + 0.75 * stand
    dead = rng.random(len(zz)) < snags + 0.06 * mi.smoothstep(TREELINE - 150, TREELINE, zz)
    kind = np.where(conifer, np.where(wind, "windpine", "pine"), np.where(birch, "birch", "beech"))
    return np.where(dead, "snag", kind)


def trees_band(rng, x, y, h, slope, d, forest, snow_w, whole):
    """Candidate stems every TREE_STEP m near the ring, kept where the band is woods. `whole` is
    (h, dist) for the whole map, read at each stem's own point."""
    near = d < WOODS
    if not near.any():
        return []
    stride = max(1, round(TREE_STEP / SPACING))
    pick = np.zeros_like(near)
    pick[::stride, ::stride] = True
    rows, cols = np.nonzero(near & pick)
    jitter = rng.normal(0, 0.45, (2, len(rows))) * TREE_STEP
    px, py = x[rows, cols] + jitter[0], y[rows, cols] + jitter[1]
    zz, dd, ww = at_stem(whole[0], px, py), at_stem(whole[1], px, py), forest[rows, cols]
    fw = snow_w[rows, cols]
    clump = mi.smoothstep(0.3, 0.62, mi.fbm(px, py, 60, 3, SEED + 70))
    # Stands of a few trees with gaps between, every 25-40 m (the AAA review's gap 3): on the old
    # grid alone the woods read as planted.
    stand = mi.smoothstep(0.3, 0.55, mi.fbm(px, py, 28, 2, SEED + 75))
    # Frostholm: conifer stands on snowy lower/mid slopes (below ~280 m), keeping open white peaks.
    frost_clear = mi.smoothstep(0.56, 0.72, mi.fbm(px, py, 180, 3, SEED + 4))
    frost_wood = fw * (1 - frost_clear) * 0.85 * mi.smoothstep(310, 220, zz)
    wood = np.maximum(ww, frost_wood) * np.clip(0.15 + 1.1 * clump, 0, 1)
    # Glades between the stands (G3 "stands, not rows"): at 0.3-1.2 of the wood the stems lay at
    # one even spread on the 7 m grid and read as planted (g8 plan_pine, plan_deadfall), so a
    # stand's gap now falls to STAND_GAP of it.
    wood = np.clip(wood * (STAND_GAP + (1.25 - STAND_GAP) * stand), 0, 1)
    far = np.where(dd < 50, 1.0, 0.3)
    # The wood's edge wanders back from the road along it, so some stretches look into a glade
    # rather than along one wall of trunks at the same setback.
    setback = (
        mi.ROAD_HALF
        + 2.5
        + EDGE_WANDER * mi.smoothstep(0.45, 0.7, mi.fbm(px, py, 90, 2, SEED + 77))
    )
    keep = (
        (dd > setback)
        & (rng.random(len(dd)) < mi.smoothstep(setback, setback + 6.5, dd))
        & (slope[rows, cols] < 1.3)
        & (rng.random(len(dd)) < wood * 0.9 * far)
        & (rng.random(len(dd)) < mi.smoothstep(TREELINE + 45, TREELINE - 20, zz))
        & (zz > 1.6)
    )
    px, py, zz, dd, thin = px[keep], py[keep], zz[keep], dd[keep], 1 - wood[keep]
    on_frost = fw[keep] > 0.35
    kinds = species(rng, px, py, zz, 0.04)
    # Frostholm is 100% winter conifers: M_Tree_Leaf smoothly ramps bough snow coverage from
    # ~35% light dusting in southern grassy Frostholm (Y > -4800 m) to 100% on deep snowpack.
    if on_frost.any():
        wind_f = rng.random(len(zz)) < 0.15 + 0.6 * mi.smoothstep(160, 290, zz)
        f_kind = np.where(wind_f, "windpine_snow", "pine_snow")
        kinds = np.where(on_frost, f_kind, kinds)
    stunt = 1 - 0.5 * mi.smoothstep(TREELINE - 150, TREELINE + 20, zz)
    # Age by stand (G3): old stands with veterans in their cores, young growth and saplings at
    # the wood's thin edges, where light gets in. The same draws as before, so no
    # stem moves; only the odds of each size class change.
    old = mi.smoothstep(0.42, 0.62, mi.fbm(px, py, 220, 2, SEED + 95))
    # The road's own pull is light: at full strength (v123) Greenwood's roadside trees all
    # came out young and its canopy over the road opened to the sky.
    road = 0.4 * (1 - mi.smoothstep(mi.ROAD_HALF + 6, mi.ROAD_HALF + 20, dd))
    edge = np.maximum(road, thin)
    rolls = rng.random(len(zz))
    big_p = (0.02 + 0.22 * old) * (1 - 0.7 * edge)
    small_p = big_p + 0.12 + 0.45 * np.maximum(1 - old, edge) * (1 - 0.5 * old)
    big, small, mid = (rng.uniform(*r, len(zz)) for r in ((1.25, 1.5), (0.55, 0.8), (0.85, 1.2)))
    sapling = (rolls >= big_p) & (rolls < big_p + 0.3 * edge * (small_p - big_p))
    sizes = (
        np.where(rolls < big_p, big, np.where(rolls < small_p, small, mid))
        * np.where(sapling, 0.65, 1.0)
        * stunt
    )
    # Root every trunk solidly into steep slopes and 7 m landscape quads, scaling footprint &
    # sink depth with tree size so even 1.5x giant trunks never float on cut banks.
    rad = 2.0 + 1.4 * sizes
    z_foot = np.minimum.reduce(
        [
            zz,
            at_stem(whole[0], px + rad, py),
            at_stem(whole[0], px - rad, py),
            at_stem(whole[0], px, py + rad),
            at_stem(whole[0], px, py - rad),
            at_stem(whole[0], px + rad * 0.7, py + rad * 0.7),
            at_stem(whole[0], px - rad * 0.7, py - rad * 0.7),
            at_stem(whole[0], px + rad * 0.7, py - rad * 0.7),
            at_stem(whole[0], px - rad * 0.7, py + rad * 0.7),
        ]
    )
    sink = (0.75 + 1.35 * slope[rows, cols][keep]) * np.maximum(sizes, 0.85)
    zz = z_foot - sink
    # A conifer's lowest boughs reach 4-5 m at full size since v121 lowered them: one by the
    # verge hung into the lane (ride_01_the_coast, Gemini v121-v123). Stand them back by size.
    conifer = np.char.find(kinds.astype(str), "pine") >= 0
    clear = ~conifer | (dd > mi.ROAD_HALF + 2.0 + 3.5 * sizes)
    px, py, zz, kinds, sizes = px[clear], py[clear], zz[clear], kinds[clear], sizes[clear]
    out = []
    for xm, ym, zm, kind, sc in zip(px, py, zz, kinds, sizes, strict=True):
        out.append(
            [
                str(kind),
                round(float(xm) * 100, 1),
                round(float(ym) * 100, 1),
                round(float(zm) * 100, 1),
                round(float(rng.uniform(0, 360)), 1),
                round(float(sc), 3),
            ]
        )
    return out


# Of 255 on the Snow layer: from here up only winter plants grow. The same share stops the grass
# (oc_climb.SNOW_GRASS_END) and the ferns and moss (make_features.winter_only).
WINTER_SNOW = 20
# Samples (7 m each) around a plant that count as its ground: a green tree one sample off the snow
# still stood against it on the pass.
WINTER_REACH = 3


def snow_nearby(snow):
    """The most painted snow within WINTER_REACH samples of each."""
    return ndimage.maximum_filter(np.asarray(snow), 2 * WINTER_REACH + 1)


def winter_trees(stems, snow, dist):
    """`stems` ([kind, x, y, z, yaw, scale], cm) with the winter kind of each tree that stands on
    or beside painted snow (`snow`, from snow_nearby). The bands choose by Frostholm's own share,
    which is still low where the ground is already white: a lime green maple stood on the pass's
    snow at 2.95 km (the user, 23 Dec). Runs after every draw, so no other tree moves. `dist` (m to
    the road) drops the conifers whose low boughs would hang into the lane."""
    out = []
    for stem in stems:
        kind, x, y, _z, _yaw, size = stem
        x, y = np.float64(x / 100), np.float64(y / 100)
        if kind == "snag" or kind.endswith("_snow") or at_stem(snow, x, y) < WINTER_SNOW:
            out.append(stem)
        elif at_stem(dist, x, y) > mi.ROAD_HALF + 2.0 + 3.5 * size:
            out.append(["windpine_snow" if kind == "windpine" else "pine_snow", *stem[1:]])
    return out


def far_trees_band(rng, x, y, h, slope, d, forest, snow_w, whole):
    """The far forest's stems in a band: [kind, x, y, z, yaw, scale] in cm, as trees.json; `whole`
    as for trees_band."""
    stride = max(1, round(FAR_STEP / SPACING))
    pick = np.zeros(d.shape, bool)
    pick[::stride, ::stride] = True
    rows, cols = np.nonzero(pick & (d >= WOODS) & (d < FAR_WOODS))
    if not len(rows):
        return []
    jitter = rng.normal(0, 0.45, (2, len(rows))) * FAR_STEP
    px, py = x[rows, cols] + jitter[0], y[rows, cols] + jitter[1]
    zz = at_stem(whole[0], px, py)
    fw = snow_w[rows, cols]
    clump = mi.smoothstep(0.3, 0.62, mi.fbm(px, py, 60, 3, SEED + 70))
    frost_wood = fw * 0.75 * mi.smoothstep(310, 220, zz)
    wood = np.maximum(forest[rows, cols], frost_wood) * np.clip(0.15 + 1.1 * clump, 0, 1)
    keep = (
        (at_stem(whole[1], px, py) >= WOODS - 10)
        & (slope[rows, cols] < 1.0)
        & (rng.random(len(rows)) < wood * 0.8)
        & (rng.random(len(rows)) < mi.smoothstep(TREELINE + 45, TREELINE - 20, zz))
        & (zz > 6)
    )
    px, py, zz = px[keep], py[keep], zz[keep]
    on_frost = fw[keep] > 0.35
    kinds = species(rng, px, py, zz, 0.02)
    if on_frost.any():
        kinds = np.where(on_frost, "pine_snow", kinds)
    size = rng.uniform(0.9, 1.35, len(zz)) * (
        1 - 0.5 * mi.smoothstep(TREELINE - 150, TREELINE + 20, zz)
    )
    zz = zz - (0.85 + 1.35 * slope[rows, cols][keep]) * np.maximum(size, 0.9)
    yaw = rng.uniform(0, 360, len(zz))
    return [
        [
            str(s),
            round(float(a) * 100, 1),
            round(float(b) * 100, 1),
            round(float(c) * 100, 1),
            round(float(r), 1),
            round(float(k), 3),
        ]
        for a, b, c, s, r, k in zip(px, py, zz, kinds, yaw, size, strict=True)
    ]


def paint_and_trees(plan, h, dist, cut, paved, tree_h, tree_cut):
    """Writes each layer's .r8 band by band; returns the trees and the preview's colours. `paved`
    (uint8, 1 for the city's paving) is Verge and grows no tree. The trees are planted on
    `tree_h` and `tree_cut`, the ground without the lakefront's beaches."""

    def unpaved(trees):
        if not trees:
            return trees
        xy = np.array([[t[1], t[2]] for t in trees]) / 100.0
        rr = np.clip(np.round(xy[:, 1] / SPACING + HALF).astype(int), 0, RES - 1)
        cc = np.clip(np.round(xy[:, 0] / SPACING + HALF).astype(int), 0, RES - 1)
        return [t for t, p in zip(trees, paved[rr, cc], strict=True) if not p]

    rng = np.random.default_rng(SEED + 100)
    for k in LAYERS:
        open(f"{OUT}/{k}.r8", "wb").close()
    names = list(LAYERS)
    colours = np.array([LAYERS[k] for k in names], dtype=np.uint8)
    small = []
    stems = []
    far = []
    cols = np.arange(RES)
    for r0 in range(0, RES, BAND):
        r1 = min(r0 + BAND, RES)
        a, b = max(r0 - 1, 0), min(r1 + 1, RES)  # a row either side, for the slope
        gy, gx = np.gradient(h[a:b], SPACING)
        slope = np.hypot(gx, gy)[r0 - a : r0 - a + (r1 - r0)]
        y, x = np.meshgrid(coords(np.arange(r0, r1)), coords(cols), indexing="ij")
        hb, db = h[r0:r1], dist[r0:r1]
        w = weights(plan, x, y)
        inland = plan.at(plan.inland, x, y)
        layers = paint_band(x, y, hb, slope, db, w, inland, cut[r0:r1])
        pb = paved[r0:r1].astype(np.float32)
        if pb.any():
            layers = {k: v * (1.0 - pb) for k, v in layers.items()}
            layers["Verge"] = layers["Verge"] + pb
        total = sum(layers.values()) + 1e-6
        q8 = {k: np.round(v / total * 255).astype(np.uint8) for k, v in layers.items()}
        for k in names:
            with open(f"{OUT}/{k}.r8", "ab") as f:
                q8[k].tofile(f)
        top = np.argmax(np.stack([q8[k] for k in names]), axis=0)
        img = np.where((hb > 0)[..., None], colours[top], np.uint8([40, 80, 120]))
        small.append(img[::4, ::4])
        # Each band's near and far trees draw from their own stream: with one stream for the
        # map, any change upstream moved every tree after it, which spoiled A/Bs between
        # versions (v95's trail lost the tree that shaded it). Gemini's advice, 24 Nov.
        near_rng = np.random.default_rng([SEED + 100, r0, 0])
        far_rng = np.random.default_rng([SEED + 100, r0, 1])
        snow_w = w.get("snow", np.zeros_like(hb))
        forest = layers["Forest"]
        if not np.array_equal(h[a:b], tree_h[a:b]):
            gy, gx = np.gradient(tree_h[a:b], SPACING)
            slope = np.hypot(gx, gy)[r0 - a : r0 - a + (r1 - r0)]
            hb = tree_h[r0:r1]
            stepped = paint_band(x, y, hb, slope, db, w, inland, tree_cut[r0:r1])
            forest = stepped["Forest"] * (1.0 - pb)
        band = (x, y, hb, slope, db, forest, snow_w, (tree_h, dist))
        stems += unpaved(trees_band(near_rng, *band))
        far += unpaved(far_trees_band(far_rng, *band))
        print(f"band {r0 // BAND + 1}/{math.ceil(RES / BAND)}: {len(stems)} trees", flush=True)
    snow = snow_nearby(np.memmap(f"{OUT}/Snow.r8", np.uint8, "r", shape=(RES, RES)))
    stems, far = winter_trees(stems, snow, dist), winter_trees(far, snow, dist)
    if len(far) > FAR_MAX:
        far = [far[i] for i in sorted(rng.choice(len(far), FAR_MAX, replace=False))]
    print(f"far forest: {len(far)} trees", flush=True)
    with open(f"{OUT}/trees_far.json", "w") as f:
        json.dump(far, f)
    return stems, np.vstack(small)


def stretches(plan, line):
    """The ring's biomes in order from its start: [(name, metres)], short runs merged."""
    x, y = line[::50, 0], line[::50, 1]
    w = weights(plan, x, y)
    keys = list(w)
    best = np.array(keys)[np.argmax(np.stack([w[k] for k in keys]), axis=0)]
    runs = []
    for k in best:
        if runs and runs[-1][0] == k:
            runs[-1][1] += 50.0
        else:
            runs.append([str(k), 50.0])
    while len(runs) > 1:
        short = min(range(len(runs)), key=lambda i: runs[i][1])
        if runs[short][1] >= MIN_STRETCH:
            break
        # Into the longer neighbour.
        prev, nxt = (short - 1) % len(runs), (short + 1) % len(runs)
        into = prev if runs[prev][1] >= runs[nxt][1] else nxt
        runs[into][1] += runs[short][1]
        del runs[short]
        merged = []
        for r in runs:
            if merged and merged[-1][0] == r[0]:
                merged[-1][1] += r[1]
            else:
                merged.append(r)
        runs = merged
    names = CHAIN_NAMES
    return [(names.get(k, k.title()), round(m)) for k, m in runs]


# The town's bike trail (the user, 13 Nov, after Chicago's Bloomingdale Trail): the road out of
# the start and home again, while it is within TRAIL_REACH of the harbour, is a pale concrete
# trail with blue-grey rubber shoulders and a yellow dashed line, railed both sides, with
# swan-neck lamps along one (climb_world.trail_dressing, from trail.json).
TRAIL_REACH = 1500.0  # m from the harbour
TRAIL_START = 300.0  # m from the start, wherever the harbour is
TRAIL_RAIL_OUT = 0.35  # m outside the deck's edge
TRAIL_POST_EVERY = 2.5  # m
TRAIL_LAMP_OUT = 0.75  # m outside the deck's edge, behind the rail
TRAIL_LAMP_EVERY = 36  # m
# The raised trail's rails stand at its walls' inner faces (make_features' DECK_WALL 3.8), outside
# its planting beds as the 606's fences do, not at the trail's edge: the beds are between.
DECK_RAIL = 3.65  # m from the centre


def trail_mask(plan, line):
    """Which points of the ring `line` ((n, 3) m, a metre apart) are the town's trail: the
    stretch out of the start and the stretch home, while they are near the harbour."""
    hx, hy = plan.harbour
    near = np.hypot(line[:, 0] - hx, line[:, 1] - hy) < TRAIL_REACH
    near |= np.hypot(line[:, 0] - line[0, 0], line[:, 1] - line[0, 1]) < TRAIL_START
    out = np.zeros(len(line), bool)
    if near.all():
        return ~out
    if not near[0]:
        return out
    a, b = int(np.argmax(~near)), len(line) - int(np.argmax(~near[::-1]))
    out[:a] = True
    out[b:] = True
    return out


# The roundabout (the user, 13 Nov: "a roundabout with a vigil in the middle") at ROUNDABOUT, the
# harbour's 606 junction: its rides go round the ring the way right-hand traffic does, the island
# on the rider's left (road_network), and climb_world dresses the island from roundabouts.json.
ROUNDABOUT = "J606_N"
ROUND_R = 15.0  # m: the ring's centre line from the island's middle
ROUND_REACH = 42.0  # m from the middle: where the roundabout's view looks from, 40 m before
# Junctions with a still each (feat_junction_<node>, from above, and _bike, a rider's eye).
JUNCTION_VIEWS = ("MOOR_E", "BIGSUR", "PASS", "GW_C", "J606_N", "URB_W")


def roundabouts(plan, centres):
    """roundabouts.json: each island's middle (cm), its radius (cm) and what stands on it, the
    vigil on the one nearest the harbour and planting on the rest."""
    hx, hy = plan.harbour
    order = sorted(
        range(len(centres)), key=lambda i: np.hypot(centres[i][0] - hx, centres[i][1] - hy)
    )
    out = []
    for i, c in enumerate(centres):
        out.append(
            {
                "x": float(c[0] * 100),
                "y": float(c[1] * 100),
                "z": float(c[2] * 100),
                "island": float((ROUND_R - mi.ROAD_HALF - 0.4) * 100),
                "kind": "vigil" if order and i == order[0] else "planted",
            }
        )
    return out


def round_views(lines, centres, plan):
    """A rider's view of the vigil's roundabout: 80 m up the first route that rides through it,
    looking at the island's middle 4 m up."""
    hx, hy = plan.harbour
    if not centres:
        return []
    c = min(centres, key=lambda q: np.hypot(q[0] - hx, q[1] - hy))
    for line, _ in lines.values():
        d = np.hypot(line[:, 0] - c[0], line[:, 1] - c[1])
        if d.min() > ROUND_R + 1:
            continue
        k = int(np.argmax(d < ROUND_REACH)) - 40
        eye = lane_eye(line, k % len(line))[0]
        return [["roundabout", eye, [float(c[0]), float(c[1]), float(c[2]) + 4.0]]]
    return []


def surfaces(runs, points, trail=None, z=None):
    """[(surface, first point, end point)] round the ring: runs of stretches on one surface, the
    asphalt of `trail`'s points (a mask, see trail_mask) the trail's. With `z` (m, per point) a
    PAVED_TO_CLIMB stretch is asphalt from each end until it has climbed CLIMB_RISE."""
    each = np.empty(points, object)
    start = 0
    for name, metres in runs:
        end = min(start + round(metres), points)
        each[start:end] = "path" if name in REMOTE else "asphalt"
        if z is not None and name in PAVED_TO_CLIMB and end > start:
            run = np.asarray(z[start:end])
            up = run - min(run[0], run[-1]) > CLIMB_RISE
            if up.any():
                first, last = np.argmax(up), len(up) - np.argmax(up[::-1])
                each[start : start + first] = "asphalt"
                each[start + last : end] = "asphalt"
            else:
                each[start:end] = "asphalt"
        start = end
    each[start:] = each[start - 1] if start else "asphalt"
    if trail is not None:
        each[trail & (each == "asphalt")] = "trail"
    out = []
    for k, surface in enumerate(each):
        if out and out[-1][0] == surface:
            out[-1][2] = k + 1
        else:
            out.append([surface, k, k + 1])
    return [tuple(r) for r in out]


def trail_dressing(line, trail, bridges):
    """trail.json: the trail's rail posts, the spans between them and its lamps, in cm, from the
    ring `line` (m) where `trail` (a mask) holds and no bridge is."""
    n = len(line)
    on = trail.copy()
    for a, b in bridges:
        on[np.arange(a, b + 1) % n] = False
    if not on.any():
        return {"posts": [], "spans": [], "lamps": []}
    # The trail as one run of indices, through the ring's start when it wraps.
    first = int(np.argmax(~on)) if not on.all() else 0
    order = np.roll(np.arange(n), -first)
    order = order[on[order]]
    ahead = line[(order + 2) % n, :2] - line[(order - 2) % n, :2]
    ahead /= np.maximum(np.hypot(ahead[:, 0], ahead[:, 1]), 1e-6)[:, None]
    left = np.stack([ahead[:, 1], -ahead[:, 0]], 1)  # road_mesh's left of travel
    half = mi.ROAD_HALF
    posts, spans, lamps = [], [], []
    # Open Chicago Lakefront Trail: no continuous Bloomingdale-style railings boxing in the
    # lakeside park path (save railings for elevated urban/interior trails where buildings abut);
    # keep only the graceful swan-neck lamps lighting the bikeway.
    for i in range(TRAIL_LAMP_EVERY // 2, len(order), TRAIL_LAMP_EVERY):
        x, y = line[order[i], :2] + left[i] * (half + TRAIL_LAMP_OUT)
        # The arm reaches over the trail: toward its middle, to the right of the lamp.
        yaw = math.degrees(math.atan2(-left[i, 1], -left[i, 0]))
        lamps.append([float(x * 100), float(y * 100), float(line[order[i], 2] * 100), yaw])
    return {"posts": posts, "spans": spans, "lamps": lamps}


# Gap 12, signs of people: old timber fences (climb_world.rails) along the farmland's roads, in
# fields of FIELD m each side, the odd one left open, a gate gap in some, and a boundary running
# back from the road between neighbouring fields, so the open country reads as worked land.
FENCE_OUT = 6.5  # m from the road's middle: past the verge, on the flat beside it
FENCE_COUNTRY = ("meadow", "town")
FENCE_FROM_HARBOUR = 1800.0  # m: the town's own streets have none
FIELD = (80.0, 300.0)  # m along the road
FENCED = 0.7  # of fields
GATE = 4.0  # m
SHORE_CLEAR = 120.0  # m inland: no fence between the road and the beach
# make_features' Big Sur guardrails stand on the sea side wherever the road is within 135 m of
# the shore: no fence on that side there (the user's QA, 1 Dec: "Sometimes there is a fence next
# to a guardrail when it should just be a guardrail"; 2,481 fence metres stood within 4 m of one).
RAIL_SHORE = 140.0
FENCE_STEP = 2.0  # m: a run breaks where its offset line jumps further, across a tight bend


def field_fences(plan, h, lines, cover, stems):
    """rails.json's runs, each [[x, y, z], ...] in cm a metre apart, and props.json's gates in
    the gaps, each ["gate", x, y, z, yaw, width, open, drop] in cm and degrees: hung at (x, y, z),
    shut along yaw onto a post `drop` higher, or swung `open` degrees into the field."""
    rng = np.random.default_rng(SEED + 12)
    road = cKDTree(np.vstack([line[:, :2] for line, _ in lines.values()]))
    trunks = cKDTree(np.array([[t[1] / 100, t[2] / 100] for t in stems] or [[1e9, 1e9]]))
    harbour = np.array(plan.harbour)

    def ok(p):
        x, y = p[:, 0], p[:, 1]
        w = weights(plan, x, y)
        farm = sum(w[k] for k in FENCE_COUNTRY if k in w)
        z = ground_z(h, x, y)
        return (
            (farm > 0.6)
            & (z > 2.0)
            & (plan.at(plan.inland, x, y) > SHORE_CLEAR)
            & (plan.at(plan.slope, x, y) < 0.3)
            & (np.hypot(x - harbour[0], y - harbour[1]) > FENCE_FROM_HARBOUR)
            & (road.query(p, workers=-1)[0] > FENCE_OUT - 1.0)
            & (trunks.query(p, workers=-1)[0] > 2.5)
        )

    runs, placed, gates = [], [], []
    shore = ndimage.distance_transform_edt(h > 0.3) * SPACING

    def shore_at(p):
        return ndimage.map_coordinates(
            shore, [p[:, 1] / SPACING + HALF, p[:, 0] / SPACING + HALF], order=1, mode="nearest"
        )

    def gate(a, b, into):
        """A gate hung at side point a, shutting onto b, swinging `into` the field."""
        (x0, y0), (x1, y1) = a, b
        d = np.array([x1 - x0, y1 - y0])
        sway = 1.0 if d[0] * into[1] - d[1] * into[0] > 0 else -1.0
        swing = 0.0 if rng.random() < 0.65 else sway * rng.uniform(55, 105)
        z, z1 = (float(v) for v in ground_z(h, [x0, x1], [y0, y1]))
        if abs(z1 - z) > 0.4:  # too steep to hang
            return
        gates.append(
            [
                "gate",
                round(float(x0) * 100, 1),
                round(float(y0) * 100, 1),
                round(z * 100, 1),
                round(math.degrees(math.atan2(d[1], d[0])), 1),
                round(float(np.hypot(*d)) * 100, 1),
                round(swing, 1),
                round((z1 - z) * 100, 1),
            ]
        )

    def keep(points):
        """Each piece of `points` whose spans stay off the roads: on the inside of a bend tighter
        than FENCE_OUT the offset line jumps the road, and the 13 m span between two good points
        lay over the tarmac (the user's QA, 1 Dec: a fence across the road from the Coast into
        Greenwood that turned riders round)."""
        if len(points) < 2:
            return
        step = np.hypot(*np.diff(points, axis=0).T)
        mid = (points[1:] + points[:-1]) / 2
        bad = (step > FENCE_STEP) | (road.query(mid, workers=-1)[0] < FENCE_OUT - 1.0)
        for piece in np.split(points, np.flatnonzero(bad) + 1):
            keep_run(piece)

    def keep_run(points):
        if len(points) >= 15:
            z = ground_z(h, points[:, 0], points[:, 1])
            runs.append(
                [
                    [round(float(a) * 100, 1), round(float(b) * 100, 1), round(float(c) * 100, 1)]
                    for (a, b), c in zip(points, z, strict=True)
                ]
            )

    for key in cover:
        line, bridge = lines[key]
        n = len(line)
        ahead = np.roll(line[:, :2], -2, 0) - np.roll(line[:, :2], 2, 0)
        ahead /= np.maximum(np.hypot(ahead[:, 0], ahead[:, 1]), 1e-6)[:, None]
        left = np.stack([ahead[:, 1], -ahead[:, 0]], 1)
        earlier = cKDTree(np.vstack(placed)) if placed else None
        coastal = shore_at(line[:, :2]) <= RAIL_SHORE
        seaward = np.sign(
            shore_at(line[:, :2] - left * 16.0) - shore_at(line[:, :2] + left * 16.0)
        )  # +1 where the sea is on the +left side
        for sign in (1.0, -1.0):
            side = line[:, :2] + sign * left * FENCE_OUT
            good = ok(side) & ~bridge & ~(coastal & (seaward == sign))
            if earlier is not None:  # a road an earlier route already fenced
                good &= earlier.query(side, workers=-1)[0] > 3.0
            i = 0
            while i < n:
                j = min(n, i + int(rng.uniform(*FIELD)))
                if rng.random() < FENCED:
                    cuts = [i, j]
                    if rng.random() < 0.5 and j - i > 30:
                        g = int(rng.uniform(i + 10, j - 10 - GATE))
                        cuts = [i, g, g + int(GATE), j]
                        if good[g - 1 : g + int(GATE) + 1].all():
                            gate(side[g - 1], side[g + int(GATE)], sign * left[g])
                    for a, b in zip(cuts[::2], cuts[1::2], strict=True):
                        seg = np.flatnonzero(good[a:b]) + a
                        # Each unbroken stretch of good ground in the field.
                        for part in np.split(seg, np.flatnonzero(np.diff(seg) > 1) + 1):
                            if len(part):
                                keep(side[part])
                                placed.append(side[part])
                    # The field's boundary back from the road, from its start.
                    if good[i] and rng.random() < 0.6:
                        turn = math.radians(rng.normal(0, 8))
                        out = sign * left[i]
                        out = np.array(
                            [
                                out[0] * math.cos(turn) - out[1] * math.sin(turn),
                                out[0] * math.sin(turn) + out[1] * math.cos(turn),
                            ]
                        )
                        steps = np.arange(1, int(rng.uniform(60, 220)))[:, None]
                        back = side[i] + out * steps
                        fine = ok(back)
                        stop = int(np.argmin(fine)) if not fine.all() else len(back)
                        keep(np.vstack([side[i : i + 1], back[:stop]]))
                        placed.append(back[:stop])
                i = j
    metres = sum(map(len, runs))
    print(f"field fences: {len(runs)} runs, {metres / 1000:.1f} km, {len(gates)} gates", flush=True)
    return runs, gates


def gate_views(gates):
    """[name, eye, target] m: the first shut gate and the first open one, from 9 m back along
    the fence line and 3 m to one side, at a standing eye."""
    out = []
    for name, want in (("gate", False), ("gate_open", True)):
        for _, x, y, z, yaw, width, swing, drop in gates:
            if (swing != 0) == want:
                r = math.radians(yaw)
                mx, my = x / 100 + width / 200 * math.cos(r), y / 100 + width / 200 * math.sin(r)
                eye = [
                    mx - 9 * math.cos(r) - 3 * math.sin(r),
                    my - 9 * math.sin(r) + 3 * math.cos(r),
                ]
                out.append([name, [*eye, z / 100 + 1.7], [mx, my, (z + drop / 2) / 100 + 0.7]])
                break
    return out


def ground_z(h, x, y):
    """The level's ground (m) under (x, y) m."""
    return ndimage.map_coordinates(
        h, [np.asarray(y) / SPACING + HALF, np.asarray(x) / SPACING + HALF], order=1, mode="nearest"
    )


def views(line, runs, plan):
    """Stills along the ride, [name, eye, target] in m: a rider's eye halfway along each
    stretch in the right lane looking 30 m up the road, and one from 120 m up over the first
    mountain stretch."""
    out, start = [], 0.0
    # The start at the quay (the user, 30 Nov: the harbor start beside the water, in view): 40 m
    # in, looking 30 m on. Its own view, as the shore legs' short Harbor stretch can merge into
    # the Coast's (MIN_STRETCH) and leave no ride_NN_harbor.
    d = line[70, :2] - line[40, :2]
    d = d / max(float(np.hypot(*d)), 1e-6)
    r = np.array([-d[1], d[0]]) * RIDE_LANE
    out.append(
        [
            "start_quay",
            [float(line[40, 0] + r[0]), float(line[40, 1] + r[1]), float(line[40, 2] + 1.6)],
            [float(line[70, 0] + r[0]), float(line[70, 1] + r[1]), float(line[70, 2] + 1.2)],
        ]
    )
    coast = np.zeros(len(line), bool)
    for name, metres in runs:
        if name == "The Coast":
            coast[(int(start) + np.arange(int(metres))) % len(line)] = True
        start += metres
    start = 0.0
    for i, (name, metres) in enumerate(runs):
        k = int(start + metres / 2) % len(line)
        ahead = line[(k + 30) % len(line)]
        # Eye and target moved by the same step to the right of the line between them, so the
        # view keeps pointing straight up the road (RideTrack::Point: +lateral is right).
        dx, dy = ahead[0] - line[k, 0], ahead[1] - line[k, 1]
        n = max(float(np.hypot(dx, dy)), 1e-6)
        rx, ry = -dy / n * RIDE_LANE, dx / n * RIDE_LANE
        out.append(
            [
                f"ride_{i:02d}_{name.lower()}",
                [float(line[k, 0] + rx), float(line[k, 1] + ry), float(line[k, 2] + 1.6)],
                [float(ahead[0] + rx), float(ahead[1] + ry), float(ahead[2] + 1.2)],
            ]
        )
        if name in ("Mountain", "Vael") and not any(v[0] == "above" for v in out):
            far = line[(k + 400) % len(line)]
            back = line[(k - 200) % len(line)]
            # Over the peaks, not 120 m up a gorge: since Vael was raised the ridges either side
            # of the road stood above the old eye and filled the frame with a wall of rock.
            t = np.linspace(0.0, 1.0, 64)
            under = plan.at(
                plan.h, back[0] + t * (far[0] - back[0]), back[1] + t * (far[1] - back[1])
            )
            lift = max(float(back[2] + 120), float(under.max()) + 80)
            out.append(
                [
                    "above",
                    [float(back[0]), float(back[1]), lift],
                    [float(far[0]), float(far[1]), float(far[2])],
                ]
            )
        start += metres
    out += cliff_views(line, plan, coast)
    # The best-kept road (road_wear) off the trail, nearest the harbour, and 250 m into the
    # town's trail: a rider's eye as above.
    trail = trail_mask(plan, line)
    if trail[250 % len(line)]:
        out.append(["trail", *lane_eye(line, 250)])
    wear = road_wear(plan, line) + trail
    hx, hy = plan.harbour
    k = int(np.argmin(wear + 1e-5 * np.hypot(line[:, 0] - hx, line[:, 1] - hy)))
    out.append(["road_kept", *lane_eye(line, k)])
    return out


def lane_eye(line, k):
    """[eye, target] m: a rider's eye in the right lane at line[k], looking 30 m up the road."""
    ahead = line[(k + 30) % len(line)]
    dx, dy = ahead[0] - line[k, 0], ahead[1] - line[k, 1]
    n = max(float(np.hypot(dx, dy)), 1e-6)
    rx, ry = -dy / n * RIDE_LANE, dx / n * RIDE_LANE
    return (
        [float(line[k, 0] + rx), float(line[k, 1] + ry), float(line[k, 2] + 1.6)],
        [float(ahead[0] + rx), float(ahead[1] + ry), float(ahead[2] + 1.2)],
    )


def cliff_views(line, plan, coast):
    """The coast road where it runs along a cliff top (high, near the sea): one view from the
    saddle and one from 350 m out to sea, 30 m up, looking back at the cliff and its stacks."""
    if plan.inland is None:
        return []
    inland = plan.at(plan.inland, line[:, 0], line[:, 1])
    tops = np.flatnonzero(coast & (inland < 120) & (line[:, 2] > 20))
    if not len(tops):
        return []
    k = int(tops[np.argmax(line[tops, 2] - 0.05 * inland[tops])])
    ahead = line[(k + 30) % len(line)]
    dx, dy = ahead[0] - line[k, 0], ahead[1] - line[k, 1]
    n = max(float(np.hypot(dx, dy)), 1e-6)
    rx, ry = -dy / n * RIDE_LANE, dx / n * RIDE_LANE
    # Seaward: the way round of 16 where the sea is nearest, 150 m out (a gradient measured 20 m
    # either side came out flat on a cliff top, and put the sea view on the road, 13 Nov).
    x0, y0 = float(line[k, 0]), float(line[k, 1])
    turn = np.linspace(0, 2 * np.pi, 16, endpoint=False)
    near = plan.at(plan.inland, x0 + 150 * np.cos(turn), y0 + 150 * np.sin(turn))
    # With no lead, away from the island's middle.
    flat = np.ptp(near) < 1e-3
    best = float(np.arctan2(y0, x0) if flat else turn[int(np.argmin(near))])
    sx, sy = float(np.cos(best)), float(np.sin(best))
    out_to = 350.0 + float(inland[k])
    return [
        [
            "ride_cliffs",
            [float(line[k, 0] + rx), float(line[k, 1] + ry), float(line[k, 2] + 1.6)],
            [float(ahead[0] + rx), float(ahead[1] + ry), float(ahead[2] + 1.2)],
        ],
        [
            "sea_cliffs",
            [float(line[k, 0] + sx * out_to), float(line[k, 1] + sy * out_to), 30.0],
            [float(line[k, 0]), float(line[k, 1]), float(line[k, 2] * 0.5)],
        ],
    ]


def bridge_spans(bridge):
    """[(first, last)] 1 m point indices of each bridge, for a loop that doesn't start on one."""
    edges = np.flatnonzero(np.diff(bridge.astype(np.int8)))
    return [(int(a) + 1, int(b)) for a, b in zip(edges[::2], edges[1::2], strict=True)]


def split_at_bridges(a, b, spans, n):
    """The run of points a..b (b may pass n, wrapping) cut where it meets a bridge:
    [(on a bridge, first, last)], each a point past its end so the pieces meet."""
    cuts = []
    for c, d in spans:
        for off in (0, n):  # a bridge on the far side of the wrap
            lo, hi = max(a, c + off), min(b, d + off)
            if lo < hi:
                cuts.append((lo, hi))
    cuts.sort()
    out, at = [], a
    for lo, hi in cuts:
        if lo > at:
            out.append((False, at, lo))
        out.append((True, lo, hi))
        at = hi
    if at < b:
        out.append((False, at, b))
    return out


def ride_of(route, runs):
    """info.json's ride entry for a route."""
    return {
        "key": route["key"],
        "title": route["title"],
        "blurb": route["blurb"],
        "closed": True,
        "stretches": runs,
        # Rides start past the harbour (the island's coast), not in the town's bare ground.
        "start": "Harbour",
    }


# The road's upkeep (the user, 13 Nov: "the closer to civilization, the more maintained"): near
# like new by the harbour, kept on the hub's flat low ground, old country tarmac out on the
# islands and up the climbs. Wear 0..1 per metre of road, eased along it so it never steps.
KEPT_TOWN = (3500.0, 1200.0)  # m from the harbour: worn past 3500, like new inside 1200
KEPT_FLAT = (0.035, 0.015)  # grade over 200 m: a climb is worn, the flat is kept
KEPT_LOW = (60.0, 25.0)  # m up: the hub's low ground, not its hilltops
KEPT_HUB = (5200.0, 4200.0)  # m from the hub's centre: the flat kept only on the hub
KEPT_FLAT_SHARE = 0.75  # how kept the hub's flat road is, at most
KEPT_EASE = 400  # m along the road the wear changes over
KEPT_BRIDGE = 120  # m: a bridge's deck is like new, eased in over this much of each approach


def road_wear(plan, line, bridge=None, closed=True):
    """Wear, 0 (like new) to 1 (old), at each point of `line` ((n, 3) m, a metre apart). A
    bridge's deck (`bridge`, a mask) is kept like new, eased in over its approaches."""
    mode = "wrap" if closed else "nearest"
    x, y, z = line[:, 0], line[:, 1], line[:, 2]
    hx, hy = plan.harbour
    town = mi.smoothstep(*KEPT_TOWN, np.hypot(x - hx, y - hy))
    grade = np.abs(ndimage.uniform_filter1d(np.gradient(z), 200, mode=mode))
    flat = mi.smoothstep(*KEPT_FLAT, grade) * mi.smoothstep(*KEPT_LOW, z)
    flat *= mi.smoothstep(*KEPT_HUB, np.hypot(x, y)) * KEPT_FLAT_SHARE
    kept = ndimage.uniform_filter1d(np.maximum(town, flat), KEPT_EASE, mode=mode)
    if bridge is not None and bridge.any():
        # Grown by half the ease first, so the deck itself is wholly kept.
        deck = ndimage.maximum_filter1d(bridge.astype(np.float32), KEPT_BRIDGE, mode=mode)
        kept = np.maximum(kept, ndimage.uniform_filter1d(deck, KEPT_BRIDGE, mode=mode))
    return np.clip(1.0 - kept, 0.0, 1.0).astype(np.float32)


TRACK_LAP = 14  # points (m): two texels of road_dist.png
# A path on sand is drawn by the ground (the track in oc_climb.Ground), not a mesh: a mesh strip
# on the dunes drew a ruled crease at its edge however it was sunk, skirted or blended (v115 to
# v118). Sand is these layers' share at the centre line; runs shorter than SAND_RUN points (1 m
# each) take their neighbours' surface, so the mesh doesn't flicker on and off at a border.
SAND_LAYERS, SAND_SHARE, SAND_RUN = ("Desert", "Sand", "Verge"), 0.5, 40


def sandy_points(line, closed=True):
    """Per point of `line` (m), whether it's a path point's ground is sand (after the layers are
    written)."""
    share = np.zeros(len(line), np.float32)
    col = np.clip(np.round(line[:, 0] / SPACING + HALF).astype(int), 0, RES - 1)
    row = np.clip(np.round(line[:, 1] / SPACING + HALF).astype(int), 0, RES - 1)
    for name in SAND_LAYERS:
        layer = np.memmap(f"{OUT}/{name}.r8", np.uint8, "r", shape=(RES, RES))
        share += layer[row, col] / 255.0
    mode = "wrap" if closed else "nearest"
    sand = ndimage.median_filter((share > SAND_SHARE).astype(np.uint8), SAND_RUN, mode=mode)
    return sand.astype(bool)


def ground_drawn(sand, spans):
    """`sand` less the bridge and deck `spans`: there the sand is the sea's or the street's, far
    under the road, and only the mesh can draw it."""
    out = sand.copy()
    for a, b in spans:
        out[np.arange(a, b + 1) % len(out)] = False
    return out


def route_ground_drawn(route, edges):
    """[(first, last)] points of a ride (road_network.Route) where the ground draws its path:
    `edges` is {edge id: mask per edge point}. A junction's pad is always meshed."""
    on = np.zeros(len(route.line), bool)
    for eid, mask in edges.items():
        here = route.edge == eid
        on[here] = mask[np.clip(np.round(route.at[here]).astype(int), 0, len(mask) - 1)]
    # A couple of points either side: the ride's line and the edge's points don't quite coincide.
    on = ndimage.binary_dilation(on, iterations=2) & ~route.bridge
    return road_cover.runs(on)


# Each marking's (m from one dash's start to the next, V in the middle of a gap): climb_world's
# M_ClimbRoad paints V 0..3 of every 6, its M_Trail 0..1 of every 4 (TRAIL_DASH).
DASHES = {"road": (6.0, 4.5), "trail": (4.0, 2.5)}


def run_surfaces(a, b, surface, spans, n, deck):
    """[(surface, spanned, c, d)] along points a..b: a bridge span where `deck` (a mask per point)
    holds is the raised trail's deck, any other span a bridge, and the rest `surface`."""
    out = []
    for kind, c, d in split_at_bridges(a, b, spans, n):
        here = surface
        if kind:
            here = "trail" if deck is not None and deck[(c + d) // 2 % n] else "bridge"
        out.append((here, kind, c, d))
    return out


def dash_along(xyz, stretches):
    """{marking: V per point} for one road, whose `stretches` are its run_surfaces() from mouth to
    mouth: V runs on over every mesh of the same marking, stretched a little so each length of
    it starts and ends in the middle of a gap. Counted from each mesh's own start, a dash was
    cut at every bridge and mouth, and junction_markings' dashes had nothing to fall in with."""
    s = np.r_[0.0, np.cumsum(np.hypot(*np.diff(xyz[:, :2], axis=0).T))]
    out = {m: np.zeros(len(xyz)) for m in DASHES}
    lengths = []
    for here, _, c, d in stretches:
        mark = "trail" if here == "trail" else "road"
        if lengths and lengths[-1][0] == mark:
            lengths[-1][2] = d
        else:
            lengths.append([mark, c, d])
    for mark, c, d in lengths:
        period, gap = DASHES[mark]
        total = s[d] - s[c]
        whole = max(round(total / period), 1) * period
        v = gap + (s[c : d + 1] - s[c]) * whole / max(total, 1e-6)
        out[mark][c : d + 1] = np.round(v * 4) / 4  # exact in a half float to 512 m (V_TURN)
    return out


def mesh_run(
    centre,
    a,
    b,
    surface,
    spans,
    count,
    sink=0.0,
    wear=None,
    sand=None,
    lift=None,
    deck=None,
    cross_slope=None,
    along=None,
):
    """Road pieces for centre[a..b] (wrapping), split where bridges are; `sink` cm lower. A
    bridge span where `deck` (a mask per point) holds is the raised trail's deck, built as the
    trail (M_Trail) rather than a road bridge. A path
    has none where `sand` (a mask per point) is set ashore (ground_drawn): the ground draws it
    there. `lift` (0..1 per point) takes back that share of a path's PATH_SINK, where it meets
    an asphalt pad. `along` is the road's dash_along."""
    n = len(centre)
    if surface == "path" and sand is not None:
        k = np.arange(a, b + 1)
        bare = ground_drawn(sand, spans)[k % n]
        start = None
        for i, s in enumerate(np.append(bare, True)):
            if not s and start is None:
                start = i
            elif s and start is not None:
                if i - 1 > start:
                    mesh_run(
                        centre,
                        a + start,
                        a + i - 1,
                        surface,
                        spans,
                        count,
                        sink,
                        wear,
                        None,
                        lift,
                        deck,
                        cross_slope,
                        along,
                    )
                start = None
        return
    for here, kind, c, d in run_surfaces(a, b, surface, spans, n, deck):
        idxs = [k % n for k in range(c, d + 1)]
        v = None if along is None else along["trail" if here == "trail" else "road"][idxs]
        run = [(x, y, z - sink) for x, y, z in (centre[k] for k in idxs)]
        worn = None if wear is None else [wear[k] for k in idxs]
        cs = None if cross_slope is None else [float(cross_slope[k]) for k in idxs]
        path = here == "path"
        if path:
            up = [0.0] * len(idxs) if lift is None else [float(lift[k]) for k in idxs]
            run = [(x, y, z - PATH_SINK * (1 - u)) for (x, y, z), u in zip(run, up, strict=True)]
        half = (PATH_HALF if path else mi.ROAD_HALF) * 100
        bank = 0.0 if kind else BANK
        # Asphalt roads get a gentler 2.4 (~22 deg) shoulder skirt so raised coastal/desert
        # stretches (ride_05_the coast) don't read as sharp triangular levees; paths keep 1.7.
        spread = PATH_SPREAD if path else 2.4
        for piece in road_mesh.road_pieces(
            run, half, False, PIECE, bank, worn, spread, cross_slope=cs, along=v
        ):
            piece.write(f"{OUT}/road_{here}_{count[here]:03d}.gltf")
            count[here] += 1


# The raised trail through the city (make_chain's "elevated" edges): where the deck stands more
# than DECK_FILL m up, the ground keeps its own height under it (the walls and spans of
# make_features' deck_trail hold it up), and its road is built as a deck, with no shoulders.
# The deck is the 606's trail (M_Trail: concrete, rubber shoulders, a yellow dashed line), not a
# road bridge: v199 built it as one, white lane lines and all (Gemini: a wide road, not a bike
# trail), railed both sides (deck_rails) since the walls' tops stop level with it.
DECK_FILL = 1.0


def deck_rails(net, raise_by):
    """trail.json's posts, spans and lamps (cm) along the raised trail's deck, both sides."""
    posts, spans, lamps = [], [], []
    step = int(TRAIL_POST_EVERY)
    for eid, e in net.edges.items():
        if raise_by[eid] is None:
            continue
        deck = (raise_by[eid] > DECK_FILL) & ~e.bridge
        for a, b in edge_spans(deck):
            if b - a < 10:
                continue
            xyz = e.xyz[a : b + 1]
            ahead = np.gradient(xyz[:, :2], axis=0)
            ahead /= np.maximum(np.hypot(ahead[:, 0], ahead[:, 1]), 1e-6)[:, None]
            left = np.stack([ahead[:, 1], -ahead[:, 0]], 1)
            ks = [*range(0, len(xyz) - 1, step), len(xyz) - 1]
            for side in (1.0, -1.0):
                row = []
                for k in ks:
                    x, y = xyz[k, :2] + left[k] * side * DECK_RAIL
                    row.append([float(x * 100), float(y * 100), float(xyz[k, 2] * 100)])
                posts += [[*q, 0.0] for q in row]
                spans += [[*q, *r] for q, r in itertools.pairwise(row)]
            for k in range(TRAIL_LAMP_EVERY // 2, len(xyz), TRAIL_LAMP_EVERY):
                x, y = xyz[k, :2] + left[k] * (mi.ROAD_HALF + TRAIL_LAMP_OUT)
                yaw = math.degrees(math.atan2(-left[k, 1], -left[k, 0]))
                lamps.append([float(x * 100), float(y * 100), float(xyz[k, 2] * 100), yaw])
    return {"posts": posts, "spans": spans, "lamps": lamps}


# The Lakefront (make_chain's "lakefront" edges, on the bay's shore; Gemini's plan review, 30
# Nov): a promenade to REVET_IN m from the road's centre, then stepped stone down to the water,
# built by make_features' revetment(); the ground past REVET_IN on the water's side is cut
# REVET_CUT m under the road, so the bay comes up to the steps.
REVET_IN = 7.4
REVET_OUT = 40.0
REVET_CUT = 4.6
# From BEACH_FROM out to REVET_OUT the cut eases back up to the ground that was there, so land
# left past REVET_OUT (the East Lakefront's islets, the lighthouse's) meets the channel in a
# beach. A step there showed the 7 m grid as square teeth (26 Dec).
BEACH_FROM = 24.0
SCRAP_M2 = 300.0  # smaller detached pieces the cut leaves are sunk
# The lighthouse (where make_features' lighthouse_spot stands it) is 44 m from the path, its
# tower over the step: within LIGHT_KEEP m of it the cut stays a step, so the ground under it and
# its height don't move, easing into the beach by LIGHT_EASE m.
LIGHTHOUSE_AT = (3381.0, 2233.0)
LIGHT_KEEP = 10.0
LIGHT_EASE = 45.0
REVET_WALK = 1.7  # m from the road's centre: where the promenade starts (revetment()'s 1.7)


def graph_edges():
    with open(f"{PLAN}/graph.json") as f:
        return json.load(f)["edges"]


# Big Sur (make_chain's "coast" edges; the user, 23 Nov: Highway 1's cliffs, guardrails and
# turnouts; Gemini's plan review, 30 Nov): the ground on the sea's side is level with the road to
# CLIFF_IN m from its centre (the gravel shoulder and the guardrail at 6.5-7 m), then drops as a
# cliff to under the sea, over CLIFF_STEEP of the road's height (~70 degrees), its brink
# wandering CLIFF_WANDER m along the road so it isn't one ruled line. Only where the sea side
# already falls away: a point whose ground CLIFF_OUT m out is under the road by CLIFF_FALL.
CLIFF_IN = 11.5
CLIFF_OUT = 70.0
CLIFF_MAX_OUT = 260.0
CLIFF_FALL = 8.0
CLIFF_STEEP = 0.35
CLIFF_WANDER = 2.5
CLIFF_SEA = -3.0


def edge_kind(net, kind):
    """{edge id: mask per point of where it's on a `kind` edge of make_chain's graph, or None}."""
    pts = [np.asarray(e["xyz"])[:, :2] for e in graph_edges() if e.get("kind") == kind]
    if not pts:
        return dict.fromkeys(net.edges)
    tree = cKDTree(np.vstack(pts))
    out = {}
    for eid, e in net.edges.items():
        d, _ = tree.query(e.xyz[:, :2])
        # The graph's points are 10 m apart, so a point midway between two is up to 5 m from
        # either: at 4 m the mask broke every 10 m and no lakefront run reached 20 m (30 Nov).
        on = ndimage.binary_closing(d < 6.0, iterations=6) & (d < 12.0)
        out[eid] = on if on.sum() > 20 else None
    print(f"{kind} edges: {sum(v is not None for v in out.values())} of {len(out)}", flush=True)
    return out


def water_side(h, xyz):
    """+1 if the water lies to the right of the run `xyz` (most of it, 25 m out), else -1."""
    d = np.gradient(xyz[:, :2], axis=0)
    # "Right" as make_features' sweep() has it: (-dy, dx).
    right = np.column_stack([-d[:, 1], d[:, 0]]) / np.maximum(np.hypot(*d.T), 1e-6)[:, None]
    lo = [ground_at(h, *q) for q in xyz[::5, :2] + right[::5] * 25.0]
    hi = [ground_at(h, *q) for q in xyz[::5, :2] - right[::5] * 25.0]
    return 1.0 if np.mean(np.less(lo, hi)) >= 0.5 else -1.0


def drop_specks(h):
    """Sinks lone low texels of land in the water to the bed round them. The lakefront cut and
    the grading left single 7 m texels at about +1 m in the bay, and the harbour sited its quay
    blocks and market stall on one: a block floating off the sea wall (v203 feat_harbour). Only
    pieces of 1-2 texels under 2.5 m go, so sea stacks and rocks awash keep their ground."""
    land = h > 0.3
    pieces, count = ndimage.label(land)
    if not count:
        return
    sizes = ndimage.sum(np.ones(h.shape, np.int32), pieces, np.arange(1, count + 1))
    tops = ndimage.maximum(h, pieces, np.arange(1, count + 1))
    small = np.zeros(count + 1, bool)
    small[1:] = (sizes <= 2) & (tops < 2.5)
    specks = small[pieces]
    bed = ndimage.grey_erosion(np.where(land, np.inf, h), size=3)
    specks &= np.isfinite(bed)
    h[specks] = bed[specks]
    print(f"specks: {int(specks.sum())} lone land texels sunk", flush=True)


def lakefront_cut(h, xyz, gravel, cut=None, lift=None):
    """Cuts the ground on the run's water side, REVET_IN..REVET_OUT m out, to REVET_CUT m under
    the road (see REVET_IN and BEACH_FROM). Marks the promenade and steps from the road's edge
    out in `gravel`: grass and bushes grew up through the concrete (the user, 30 Nov). Marks the
    cut samples in `cut`, and adds to `lift` how far the beach stands over a plain step
    (paint_and_trees plants on the step)."""
    side = water_side(h, xyz)
    d = np.gradient(xyz[:, :2], axis=0)
    d = d / np.maximum(np.hypot(*d.T), 1e-6)[:, None]
    right = np.column_stack([-d[:, 1], d[:, 0]]) * side
    inner, outer = xyz[:, :2] + right * REVET_IN, xyz[:, :2] + right * REVET_OUT
    band = shapely.Polygon(np.vstack([inner, outer[::-1]])).buffer(0)
    x0, y0, x1, y1 = band.bounds
    c0, c1 = max(int(x0 / SPACING + HALF) - 1, 0), min(int(x1 / SPACING + HALF) + 2, RES)
    r0, r1 = max(int(y0 / SPACING + HALF) - 1, 0), min(int(y1 / SPACING + HALF) + 2, RES)
    py, px = np.meshgrid(coords(np.arange(r0, r1)), coords(np.arange(c0, c1)), indexing="ij")
    inside = shapely.contains_xy(band, px, py)
    _, k = cKDTree(xyz[:, :2]).query(np.column_stack([px[inside], py[inside]]))
    sub = h[r0:r1, c0:c1]
    floor = xyz[k, 2] - REVET_CUT
    out = shapely.distance(shapely.LineString(xyz[:, :2]), shapely.points(px[inside], py[inside]))
    rise = np.clip((out - BEACH_FROM) / (REVET_OUT - BEACH_FROM), 0.0, 1.0)
    old = sub[inside]
    beach = np.minimum(old, floor + np.maximum(old - floor, 0.0) * rise)
    step = np.where(out < REVET_OUT, np.minimum(old, floor), old)
    light = np.hypot(px[inside] - LIGHTHOUSE_AT[0], py[inside] - LIGHTHOUSE_AT[1])
    ease = np.clip((light - LIGHT_KEEP) / (LIGHT_EASE - LIGHT_KEEP), 0.0, 1.0)
    sub[inside] = step + (beach - step) * ease
    if lift is not None:
        up = lift[r0:r1, c0:c1]
        stepped = np.where(out < REVET_OUT, np.minimum(old - up[inside], floor), old - up[inside])
        up[inside] = sub[inside] - stepped
    if cut is not None:
        cut[r0:r1, c0:c1][inside] = True
    edge = xyz[:, :2] + right * REVET_WALK
    paved = shapely.Polygon(np.vstack([edge, outer[::-1]])).buffer(0)
    pin = shapely.contains_xy(paved, px, py)
    g = gravel[r0:r1, c0:c1]
    g[pin] = 1
    print(f"lakefront cut: {int(inside.sum())} samples", flush=True)
    return side


def drop_scraps(h, cut):
    """Sinks the pieces of land a lakefront cut leaves detached: any lying wholly in the cut (a
    bar of beach with no ground behind it), and any under SCRAP_M2 that touches it."""
    land = h > 0.02  # flatter than that quantizes to the sea in height.r16
    pieces, count = ndimage.label(land)
    if not count:
        return
    index = np.arange(1, count + 1)
    sizes = np.bincount(pieces.ravel(), minlength=count + 1)[1:]
    wholly = ndimage.minimum(cut, pieces, index).astype(bool)
    touches = np.zeros(count + 1, bool)
    touches[pieces[ndimage.binary_dilation(cut, iterations=2) & land]] = True
    sink = np.zeros(count + 1, bool)
    sink[1:] = wholly | (touches[1:] & (sizes * SPACING**2 < SCRAP_M2))
    scraps = sink[pieces]
    bed = ndimage.grey_erosion(np.where(land, np.inf, h), size=5)
    bed = np.where(np.isfinite(bed), bed, -1.0)
    h[scraps] = bed[scraps]
    print(
        f"scraps: {int(sink.sum())} detached pieces sunk ({int(scraps.sum())} samples)", flush=True
    )


def cliff_cut(h, xyz, gravel, road_dist=None):
    """Cuts Big Sur's cliff on the run's sea side (see CLIFF_IN) and marks its shoulder in
    `gravel` (bare Verge, no trees); returns the side and a mask of the points with a cliff.
    Extends the cut dynamically out to the actual sea (up to CLIFF_MAX_OUT) so no land dike
    or below-sea moat is left past CLIFF_OUT, and shapes a rocky toe slope into the water."""
    side = water_side(h, xyz)
    d = np.gradient(xyz[:, :2], axis=0)
    d = d / np.maximum(np.hypot(*d.T), 1e-6)[:, None]
    right = np.column_stack([-d[:, 1], d[:, 0]]) * side
    far = np.array([ground_at(h, *q) for q in xyz[:, :2] + right * CLIFF_OUT])
    falls = ndimage.binary_opening(far < xyz[:, 2] - CLIFF_FALL, iterations=10)
    if falls.sum() < 30:
        return side, falls
    # March outward along each falling point to find where the original terrain actually reaches
    # the sea floor, stopping if we approach another road. Only points that reach the sea carve a
    # sea cliff, eliminating both inland moats and sawtooth coastal dikes past CLIFF_OUT (1 Dec).
    reach = np.full(len(xyz), CLIFF_OUT, dtype=np.float64)
    steps = np.arange(CLIFF_OUT, CLIFF_MAX_OUT + 1.0, SPACING)
    sea_ok = np.zeros(len(xyz), dtype=bool)
    for i in np.nonzero(falls)[0]:
        p0, r0 = xyz[i, :2], right[i]
        found = None
        for s in steps:
            qx, qy = p0[0] + r0[0] * s, p0[1] + r0[1] * s
            if road_dist is not None and s > 20.0:
                cc = int(np.clip(round(qx / SPACING + HALF), 0, RES - 1))
                rr = int(np.clip(round(qy / SPACING + HALF), 0, RES - 1))
                if road_dist[rr, cc] < 16.0:
                    break
            if ground_at(h, qx, qy) <= CLIFF_SEA + 0.5:
                found = s
                break
        if found is not None:
            sea_ok[i] = True
            reach[i] = min(found + 21.0, CLIFF_MAX_OUT + 21.0)
    falls = ndimage.binary_opening(falls & sea_ok, iterations=6)
    if falls.sum() < 30:
        return side, falls
    reach = ndimage.gaussian_filter1d(
        ndimage.maximum_filter1d(np.where(falls, reach, CLIFF_OUT), size=15), sigma=6.0
    )
    along = np.concatenate([[0.0], np.cumsum(np.hypot(*np.diff(xyz[:, :2], axis=0).T))])
    wander = 0.6 * np.sin(along / 37.0) + 0.4 * np.sin(along / 11.0 + 1.3)
    brink = CLIFF_IN + CLIFF_WANDER * (wander + 1.0) / 2.0
    outer = xyz[:, :2] + right * reach[:, None]
    strips = [
        shapely.Polygon(np.vstack([xyz[i : j + 1, :2] + right[i : j + 1], outer[i : j + 1][::-1]]))
        for i, j in edge_spans(falls)
        if j - i > 2
    ]
    band = shapely.unary_union([p.buffer(0) for p in strips])
    x0, y0, x1, y1 = band.bounds
    c0, c1 = max(int(x0 / SPACING + HALF) - 1, 0), min(int(x1 / SPACING + HALF) + 2, RES)
    r0, r1 = max(int(y0 / SPACING + HALF) - 1, 0), min(int(y1 / SPACING + HALF) + 2, RES)
    py, px = np.meshgrid(coords(np.arange(r0, r1)), coords(np.arange(c0, c1)), indexing="ij")
    inside = shapely.contains_xy(band, px, py)
    q = np.column_stack([px[inside], py[inside]])
    dist, k = cKDTree(xyz[:, :2]).query(q)
    z = xyz[k, 2]
    # Two-stage coastal profile: steep cliff face down to a natural rocky toe (+1.2..+3.2 m),
    # then a 16-28 m coastal talus/beach slope down to CLIFF_SEA so waves lap onto a real shore.
    toe_z = 2.2 + 1.0 * np.sin(along[k] / 29.0)
    face_w = np.maximum(7.0, CLIFF_STEEP * np.maximum(z - toe_z, 4.0))
    toe_w = 22.0 + 6.0 * np.sin(along[k] / 43.0 + 0.7)
    face_end = brink[k] + face_w
    drop_face = mi.smoothstep(brink[k], face_end, dist)
    drop_toe = mi.smoothstep(face_end, face_end + toe_w, dist)
    target = (z - 0.15) + (toe_z - (z - 0.15)) * drop_face + (CLIFF_SEA - toe_z) * drop_toe
    sub = h[r0:r1, c0:c1]
    # Level the shoulder (cut or fill) to the brink; past it only ever cut, and never undercut
    # another nearby road on an adjacent peninsula. The road-distance guard protects the shoulder
    # pass too: without it a neighbouring switchback's cliff band overwrote this road's shoulder
    # with its own lower target, tearing 5-7 m holes right beside the rail (feat_coast_rails_drop).
    shoulder = dist < brink[k]
    sub_in = sub[inside]
    cut_ok = np.ones_like(shoulder)
    if road_dist is not None:
        rd_in = road_dist[r0:r1, c0:c1][inside]
        cut_ok = (rd_in >= 14.0) | (dist <= rd_in + 2.0)
    shoulder_ok = shoulder & cut_ok
    sub_in = np.where(shoulder_ok, target, np.where(cut_ok, np.minimum(sub_in, target), sub_in))
    sub[inside] = sub_in
    g = gravel[r0:r1, c0:c1]
    g[inside] = np.maximum(g[inside], shoulder_ok & (dist > mi.ROAD_HALF + 0.3))
    print(
        f"cliff cut: {int(inside.sum())} samples, {int(falls.sum())} m of cliff "
        f"(max reach {reach[falls].max():.0f} m)",
        flush=True,
    )
    return side, falls


def edge_raise(net):
    """{edge id: m over the ground per point, or None}: each road's height off its own graph.json
    edge's per-point "lift", read at the nearest place along that edge. By the edge and not by
    distance: the built road runs 4..8 m off the planned line in places, and taking only plan
    points within 6 m switched the 606 between deck and ground road every few metres (gaps in the
    deck, and scraps of tarmac in the trail, the user's "missing ground", 22 Dec)."""
    out = dict.fromkeys(net.edges)
    for i, e in enumerate(graph_edges()):
        if not e.get("lift"):
            continue
        plan_xy = np.asarray(e["xyz"], float)[:, :2]
        line = shapely.LineString(plan_xy)
        along = np.r_[0.0, np.cumsum(np.hypot(*np.diff(plan_xy, axis=0).T))]
        for eid, _fwd in net.chain[i]:
            at = shapely.line_locate_point(line, shapely.points(net.edges[eid].xyz[:, :2]))
            up = np.interp(at, along, e["lift"])
            if up.max() > 0.3:
                out[eid] = up if out[eid] is None else np.maximum(out[eid], up)
    return out


def network(plan, h):
    """road_network's roads from make_chain's graph, each edge's heights moved with the detail
    under it (the ground's detail over the plan, smoothed along the edge)."""

    def shift(xy):
        fine = ndimage.map_coordinates(
            h, [xy[:, 1] / SPACING + HALF, xy[:, 0] / SPACING + HALF], order=1, mode="nearest"
        )
        return fine - plan.at(plan.h, xy[:, 0], xy[:, 1], order=3)

    with open(f"{PLAN}/graph.json") as f:
        graph = json.load(f)
    seqs = {r[0]: r[4] for r in mc.GRAPH_ROUTES}
    net = road_network.Network(graph, seqs, shift, {ROUNDABOUT: ROUND_R}, mi.ROAD_HALF)
    net.report()
    return net


ISLAND_EVERY = 50  # m between a road's biome names in routes.json's "network"


def network_export(net, plan):
    """The roads for the game's route builder: each edge mouth to mouth at 1 m (`roads`), and
    every way across each junction (`turns`): the connector a ride takes from one road's end
    into another's, as `_route` builds it. Checked by rebuilding every ride from the pieces."""
    with open(f"{PLAN}/graph.json") as f:
        names = {n["id"]: n.get("name", n["id"]) for n in json.load(f)["nodes"]}
    names.update({k: v for k, v in mc.NODE_NAMES.items() if k in names})
    saved = {k: list(v) for k, v in net.swept.items()}

    def piece(eid, fwd):
        e = net.edges[eid]
        k0, k1 = e.span()
        return e.xyz[k0 : k1 + 1] if fwd else e.xyz[k0 : k1 + 1][::-1]

    names_of = CHAIN_NAMES

    def islands(xyz):
        """The biome's name every ISLAND_EVERY m along a road, from its start."""
        x, y = xyz[::ISLAND_EVERY, 0], xyz[::ISLAND_EVERY, 1]
        w = weights(plan, x, y)
        keys = list(w)
        best = np.array(keys)[np.argmax(np.stack([w[k] for k in keys]), axis=0)]
        return [names_of.get(str(k), str(k).title()) for k in best]

    roads = [
        {
            "id": int(eid),
            "a": e.a,
            "b": e.b,
            "xyz": piece(eid, True).round(2).tolist(),
            "islands": islands(piece(eid, True)),
        }
        for eid, e in net.edges.items()
    ]
    turns, conns = [], {}
    for node in net.nodes:
        inc = net.incident(node)
        for i, ei in inc:
            for j, ej in inc:
                if (i, ei) == (j, ej):
                    continue
                c = net.connector(node, piece(i, ei == "b"), piece(j, ej == "a"))
                conns[(i, ei, j, ej)] = c
                turns.append(
                    {
                        "node": node,
                        "from": int(i),
                        "from_end": ei,
                        "to": int(j),
                        "to_end": ej,
                        "xyz": c.round(2).tolist(),
                    }
                )
    net.swept = saved
    worst = 0.0
    for key, r in net.routes.items():
        steps = net.steps(dict((k, q) for k, *_, q in mc.GRAPH_ROUTES)[key])
        out = []
        for n, (eid, fwd) in enumerate(steps):
            nid, nfwd = steps[(n + 1) % len(steps)]
            out += [
                piece(eid, fwd),
                conns.get((eid, "b" if fwd else "a", nid, "a" if nfwd else "b"), np.zeros((0, 3))),
            ]
        xyz = np.vstack(out)
        loop = np.vstack([xyz, xyz[:1]])
        s = np.r_[0.0, np.cumsum(np.hypot(*np.diff(loop[:, :2], axis=0).T))]
        t = np.arange(0, s[-1] - 0.5, 1.0)
        line = np.column_stack([np.interp(t, s, loop[:, k]) for k in range(3)])
        n = min(len(line), len(r.line))
        worst = max(worst, float(np.abs(line[:n] - r.line[:n]).max()), abs(len(line) - len(r.line)))
    print(
        f"network: {len(roads)} roads, {len(turns)} turns, rides rebuilt within {worst:.3f} m",
        flush=True,
    )
    nodes = [
        {
            "id": k,
            "name": names.get(k, names.get(k.rsplit("_", 1)[0], k)),
            "named": k in names,
            "xyz": v.round(2).tolist(),
        }
        for k, v in net.nodes.items()
    ]
    return {"nodes": nodes, "roads": roads, "turns": turns}


def edge_spans(bridge):
    """bridge_spans for an open run, which may start or end on a bridge."""
    edges = np.flatnonzero(np.diff(np.r_[False, bridge, False].astype(np.int8)))
    return [(int(a), int(b) - 1) for a, b in zip(edges[::2], edges[1::2], strict=True)]


def edge_kinds(plan, net, routes, kinds):
    """Each edge's surface per point: the first ride along it gives it (`kinds`, per ride point);
    an edge no ride takes gets its own from its stretches."""
    out = {}
    for eid, e in net.edges.items():
        n = len(e.xyz)
        for key in routes:
            r = net.routes[key]
            on = r.edge == eid
            if on.sum() > 1:
                at, got = r.at[on], kinds[key][on]
                order = np.argsort(at)
                k = np.searchsorted(at[order], np.arange(n)).clip(0, len(at) - 1)
                out[eid] = got[order][k]
                break
        else:
            each = np.empty(n, object)
            for kind, a, b in surfaces(stretches(plan, e.xyz), n, None, e.xyz[:, 2]):
                each[a:b] = kind
            out[eid] = each
    return out


def pad_core(pad, half, step=0.5):
    """Points over a pad, a road's half inside its curb, `step` m apart, and round that core's
    edge: centres for road_distance, so the grass folds down to the curb."""
    core = pad.buffer(-half)
    if core.is_empty:
        core = pad.buffer(-half / 2)
    x0, y0, x1, y1 = pad.bounds
    gx, gy = np.meshgrid(np.arange(x0, x1, step), np.arange(y0, y1, step))
    grid = np.column_stack([gx.ravel(), gy.ravel()])
    grid = grid[shapely.contains_xy(core, grid[:, 0], grid[:, 1])]
    rim = []
    for g in getattr(core, "geoms", [core]):
        for ring in [g.exterior, *g.interiors]:
            n = max(int(ring.length / 0.25), 4)
            rim.append(
                np.array([ring.interpolate(t).coords[0] for t in np.linspace(0, ring.length, n)])
            )
    return np.vstack([grid, *rim])


def pad_ring(net, node, pad):
    """A pad's curb at 1 m, closed, on its plane: (n, 3) m."""
    ring = pad.exterior
    n = max(int(ring.length), 8)
    xy = np.array([ring.interpolate(t).coords[0] for t in np.linspace(0, ring.length, n, False)])
    return np.column_stack([xy, net.plane_z(node, xy[:, 0], xy[:, 1])])


def junction_views(net, lines):
    """feat_junction_<node>: each JUNCTION_VIEWS junction from 30 m up and 30 m out over its
    widest gap between roads; and _bike: a rider's eye 15 m before its pad on the first ride
    across it."""
    out = []
    for node in JUNCTION_VIEWS:
        if node not in net.pads:
            continue
        c = net.nodes[node]
        th = []
        for i, end in net.incident(node):
            p = net.edges[i].from_node(end)
            th.append(math.atan2(*(p[20, :2] - p[0, :2])[::-1]))
        th = np.sort(np.array(th) % (2 * math.pi))
        gaps = (np.roll(th, -1) - th) % (2 * math.pi)
        k = int(np.argmax(gaps))
        a = th[k] + gaps[k] / 2
        eye = [float(c[0] + 30 * math.cos(a)), float(c[1] + 30 * math.sin(a)), float(c[2] + 30)]
        out.append([f"feat_junction_{node.lower()}", eye, [float(c[0]), float(c[1]), float(c[2])]])
        pad = net.pads[node]
        for key, _r in net.routes.items():
            line = lines[key][0]
            onpad = shapely.contains_xy(pad, line[:, 0], line[:, 1])
            if not onpad.any():
                continue
            first = int(np.argmax(onpad))
            if first == 0:
                first = int(np.argmax(~onpad)) + int(np.argmax(onpad[np.argmax(~onpad) :]))
            out.append(
                [f"feat_junction_{node.lower()}_bike", *lane_eye(line, (first - 15) % len(line))]
            )
            break
    return out


# Harbour Town's main street (the user, 27 Nov: the sidewalks still disappointed; Gemini's plan
# A-C): the ridden lakefront road through the town, either side of the QUAY node, gets a graded
# frontage on its inland side. make_features builds its gutter, curb, sidewalk, lots and houses
# from routes.json "town"; here the ground under them is levelled to the road with a 2% fall
# toward the curb, and blends back to the hill by TOWN_BLEND, so the street no longer runs along
# an ungraded slope that swallowed the slabs (v162).
TOWN_NODE = "QUAY"
TOWN_SPAN = (-560.0, 650.0)  # m along the road from TOWN_NODE: toward URB_E (-), URB_W (+)
TOWN_FLAT = 32.0  # m from the road centre the lots stay graded
TOWN_BLEND = 48.0  # m: back to the hill
TOWN_TAPER = 60.0  # m at each end over which the grading fades along the road
TOWN_GUTTER = (1.72, 2.25)  # m from the centre: meets the 1.75 m road asphalt with no grassy ditch
TOWN_CURB = (2.25, 2.40)  # the curb, 15 cm proud
TOWN_WALK = (4.40, 6.20)  # the sidewalk, behind a 2 m parkway
TOWN_FALL = 0.02  # the cross fall, rising away from the curb
TOWN_CURB_UP = 0.15


def town_street(net, plan):
    """The road through Harbour Town at 1 m: {"xyz" (n, 3), "s" (n,) m from TOWN_NODE, "side" +1
    or -1 for the inland normal's sign (left of travel being +1)}, or None."""
    if TOWN_NODE not in net.nodes:
        return None
    arms = []
    for eid, end in net.incident(TOWN_NODE):
        p = net.edges[eid].from_node(end)
        arms.append((net.other(eid, end), p))
    if len(arms) != 2:
        return None
    # The arm toward URB_E runs back (s < 0), the other forward.
    arms.sort(key=lambda a: 0 if "URB_E" in str(a[0]) else 1)
    back, fore = arms[0][1][::-1], arms[1][1][1:]
    xyz = np.vstack([back, fore])
    s = np.concatenate([[0.0], np.cumsum(np.hypot(*np.diff(xyz[:, :2], axis=0).T))])
    s -= s[len(back) - 1]
    keep = (s >= TOWN_SPAN[0]) & (s <= TOWN_SPAN[1])
    xyz, s = xyz[keep], s[keep]
    t = np.gradient(xyz[:, :2], axis=0)
    t /= np.maximum(np.hypot(*t.T), 1e-9)[:, None]
    left = np.column_stack([-t[:, 1], t[:, 0]])
    a = plan.at(plan.inland, *(xyz[:, :2] + left * 25).T)
    b = plan.at(plan.inland, *(xyz[:, :2] - left * 25).T)
    side = 1.0 if float(np.mean(a - b)) > 0 else -1.0
    print(f"town street: {s[-1] - s[0]:.0f} m, inland {'left' if side > 0 else 'right'}")
    return {"xyz": xyz, "s": s, "side": side, "normal": left * side}


def town_lot_z(z, d):
    """The graded height `d` m inland of a road point at `z`: the curb's top, rising at the fall."""
    return z + 0.02 + TOWN_CURB_UP + TOWN_FALL * np.maximum(d - TOWN_CURB[1], 0.0)


def town_drive_z(z, d):
    """A driveway's height `d` m in: the gutter's at the curb cut, ramping across the parkway to
    the sidewalk's, then the lot's."""
    ramp = np.clip((d - TOWN_CURB[0]) / (TOWN_WALK[0] - TOWN_CURB[0]), 0.0, 1.0)
    return z + 0.02 + (town_lot_z(z, d) - z - 0.02) * ramp


def grade_town(h, town):
    """Levels the lots behind the street to town_lot_z (a few cm under, for the lawn), fading to
    the hill past TOWN_FLAT and along TOWN_TAPER at the ends, then keeps the ground under the
    gutter, curb and sidewalk."""
    xyz, s, nrm = town["xyz"], town["s"], town["normal"]
    tree = cKDTree(xyz[:, :2])
    x0, y0 = xyz[:, :2].min(0) - TOWN_BLEND - 10
    x1, y1 = xyz[:, :2].max(0) + TOWN_BLEND + 10
    c0, c1 = max(int(x0 / SPACING + HALF), 0), min(int(x1 / SPACING + HALF) + 2, RES)
    r0, r1 = max(int(y0 / SPACING + HALF), 0), min(int(y1 / SPACING + HALF) + 2, RES)
    y, x = np.meshgrid(coords(np.arange(r0, r1)), coords(np.arange(c0, c1)), indexing="ij")
    p = np.column_stack([x.ravel(), y.ravel()])
    gap, k = tree.query(p)
    d = ((p - xyz[k, :2]) * nrm[k]).sum(1)
    sk = s[k]
    w = (1 - mi.smoothstep(TOWN_FLAT, TOWN_BLEND, d)) * mi.smoothstep(2.55, 4.4, d)
    w *= mi.smoothstep(TOWN_SPAN[0], TOWN_SPAN[0] + TOWN_TAPER, sk)
    w *= mi.smoothstep(TOWN_SPAN[1], TOWN_SPAN[1] - TOWN_TAPER, sk)
    w *= gap < TOWN_BLEND + 2  # past the street's ends, nothing
    target = town_lot_z(xyz[k, 2], d) - 0.06
    sub = h[r0:r1, c0:c1]
    flat = sub.ravel()
    # Over water (the bay side, a bend's far side) the lot is left alone.
    w *= flat > 0.5
    sub[...] = (flat + (target - flat) * w).reshape(sub.shape)
    print(f"town graded: {int((w > 0.5).sum())} samples", flush=True)
    # Under the gutter and curb, and the sidewalk: keep terrain well below concrete so the 7 m
    # landscape grid never pokes a green triangle up through the dished gutter pan.
    for (a, b), up, below in (
        (TOWN_GUTTER, 0.0, 0.14),
        (TOWN_CURB, TOWN_CURB_UP, 0.10),
        ((TOWN_CURB[1], TOWN_WALK[0]), None, 0.10),  # the parkway's turf strip
        (TOWN_WALK, None, 0.10),
    ):
        for off in np.linspace(a, b, 3):
            q = xyz[:, :2] + nrm * off
            z = xyz[:, 2] + 0.02 + (up if up is not None else 0.0)
            if up is None:
                z = town_lot_z(xyz[:, 2], off)
            clear_points(h, q, z, below=below, rounds=6)


# The city (plans/city.md; the user, 27 Nov: "it's just skyscrapers on a grassy hillside"): the
# grid city.plan lays inside the 606 loop. Its ground is smoothed to a gentle grade the streets
# and blocks can sit on, blending back to the hill over CITY_BLEND inside its edge (which stands
# ROAD_CLEAR off the ridden roads, so they keep their heights); its paved ground is Verge, which
# grows nothing, and no tree stands on it. Its parks and back yards keep their grass and trees.
CITY_SMOOTH = 70.0  # m: the grade's Gaussian sigma
CITY_BLEND = 60.0  # m inside the footprint's edge
# m past a junction's pad where the grade leaves the ground alone, and where it is back in full:
# the pad's own bank reaches 2.1 m out and 0.9 m down, and smoothing sank the ground round the
# 606's roundabout to 1.5 m under its rim, so the bank hung in the air (22 Dec).
CITY_PAD_HOLD = (10.0, 30.0)


def biggest(geom):
    """A (multi)polygon's largest polygon."""
    return max(getattr(geom, "geoms", [geom]), key=lambda g: g.area)


def ground_at(h, x, y):
    """The ground's height (m) at the sample nearest (x, y)."""
    c = min(max(round(x / SPACING + HALF), 0), RES - 1)
    r = min(max(round(y / SPACING + HALF), 0), RES - 1)
    return float(h[r, c])


def city_rasters(c):
    """The city's (r0, r1, c0, c1) window and, within it, the grading weight and the paved mask
    (city.paved: its streets and lots, less parks and back yards), as float32 arrays."""
    x0, y0, x1, y1 = c["footprint"].buffer(SPACING * 4).bounds
    c0, c1 = max(int(x0 / SPACING + HALF), 0), min(int(x1 / SPACING + HALF) + 2, RES)
    r0, r1 = max(int(y0 / SPACING + HALF), 0), min(int(y1 / SPACING + HALF) + 2, RES)

    def raster(geom):
        im = Image.new("L", (c1 - c0, r1 - r0), 0)
        d = ImageDraw.Draw(im)
        polys = [geom] if geom.geom_type == "Polygon" else list(getattr(geom, "geoms", []))

        def px(ring):
            return [(x / SPACING + HALF - c0, y / SPACING + HALF - r0) for x, y in ring.coords]

        for poly in polys:
            if poly.geom_type != "Polygon" or poly.is_empty:
                continue
            d.polygon(px(poly.exterior), fill=255)
            for hole in poly.interiors:
                d.polygon(px(hole), fill=0)
        return np.asarray(im, dtype=np.float32) / 255.0

    foot = raster(c["footprint"])
    inside = ndimage.distance_transform_edt(foot > 0.5) * SPACING
    grade = mi.smoothstep(0.0, CITY_BLEND, inside).astype(np.float32)
    paved = raster(city_plan.paved(c))
    return (r0, r1, c0, c1), grade, np.clip(paved, 0.0, 1.0)


def grade_city(h, c, pads=()):
    """Smooths the ground under the city to its grade, but for round the junction `pads`
    (CITY_PAD_HOLD); returns the paved mask on the whole map (uint8, 1 where paved) for the paint
    and the trees."""
    (r0, r1, c0, c1), w, paved = city_rasters(c)
    sub = h[r0:r1, c0:c1]
    smooth = ndimage.gaussian_filter(sub, CITY_SMOOTH / SPACING, mode="nearest")
    w = w * (sub > 0.5)  # the shore is left alone
    y, x = np.meshgrid(coords(np.arange(r0, r1)), coords(np.arange(c0, c1)), indexing="ij")
    held = shapely.unary_union([shapely.Polygon(p.exterior) for p in pads])
    if not held.is_empty:
        w = w * mi.smoothstep(*CITY_PAD_HOLD, shapely.distance(shapely.points(x, y), held))
    dz = (smooth - sub) * w
    sub += dz
    full = np.zeros(h.shape, np.uint8)
    full[r0:r1, c0:c1] = paved > 0.5
    print(
        f"city graded: {int((w > 0.5).sum())} samples, moved up to {float(np.abs(dz).max()):.1f} m",
        flush=True,
    )
    return full


# The houses along the street: (kit, width, depth, door x, stoop depth, sill), each kit's front
# (door) on its local -Y. B (cargo doors) and the boathouse don't front a street.
TOWN_HOUSES = (
    ("chicago_townhouse", 8.4, 11.5, -2.10, 2.30, 0.0),
    ("chicago_townhouse", 8.4, 11.5, -2.10, 2.30, 0.0),
    ("harbour_house_a", 9.4, 6.6, -1.30, 0.0, 0.40),
    ("harbour_house_c", 11.4, 7.4, 0.0, 0.0, 0.50),
    ("harbour_house_d", 8.2, 5.8, -0.80, 0.0, 0.40),
    # The 15 m walk-ups (twin and triple shopfronts, 4-5 floors): the lakefront was one 8 m
    # three-flat after another, "repetitive" (the user and Gemini, 1 Dec QA notes).
    ("chicago_walkup_15m_4f", 15.6, 15.1, 0.0, 0.30, 0.0),
    ("chicago_walkup_15m_5f", 15.6, 15.6, 0.0, 0.30, 0.0),
)
TOWN_SETBACK = (5.0, 8.0)  # m of front lawn behind the sidewalk
TOWN_DRIVE = 3.0  # m wide
TOWN_WALK_W = 1.2


def town_lots(town, h):
    """Houses along the street's inland side, each with its front walk and (detached houses) a
    side driveway through a curb cut. Returns [lot dict] (metres; z from the graded ground)."""
    rng = np.random.default_rng(SEED + 400)
    xyz, s, nrm = town["xyz"], town["s"], town["normal"]
    tang = np.column_stack([nrm[:, 1], -nrm[:, 0]]) * town["side"]
    near = cKDTree(xyz[:, :2])
    lots = []
    at = TOWN_SPAN[0] + TOWN_TAPER + 15.0
    end = TOWN_SPAN[1] - TOWN_TAPER - 15.0

    def frame(si):
        k = int(np.clip(np.searchsorted(s, si), 0, len(s) - 1))
        return k, xyz[k], nrm[k], tang[k]

    while at < end:
        name, w, d, door_x, stoop, sill = TOWN_HOUSES[int(rng.integers(len(TOWN_HOUSES)))]
        drive = not name.startswith("chicago_")  # the detached houses'; the row has none
        # The driveway on the lot's far side of the door, a side yard of 1.5-3 m between houses.
        width = w + (TOWN_DRIVE + 1.4 if drive else 0.0) + rng.uniform(1.5, 3.0)
        mid = at + width / 2
        k, p, n, t = frame(mid)
        # The kits' fronts are Blender's -Y, which imports as UE's +Y (the glTF axes flip it), so
        # facing the street (-n) puts the kit's local +X at -t * side.
        lx = -t * town["side"]
        if abs(s[k] - mid) > 2.0:
            break
        set_back = rng.uniform(*TOWN_SETBACK)
        front = TOWN_WALK[1] + set_back
        # Off the lot's middle, away from its driveway.
        centre = p[:2] + n * (front + d / 2) - lx * ((TOWN_DRIVE + 1.4) / 2 if drive else 0.0)
        # Facing the street: the kit's +Y along -n.
        yaw = math.degrees(math.atan2(n[0], -n[1]))
        corners = [
            centre + n * (dy * d / 2) + lx * (dx * w / 2) for dx in (-1, 1) for dy in (-1, 1)
        ]
        cx, cy = np.array(corners).T
        zc = ground_z(h, cx, cy).tolist()
        base = town_lot_z(p[2], front + d / 2) - 0.06
        ok = min(zc) > 1.0 and max(abs(z - base) for z in zc) < 0.5
        # The street mustn't bend back under the lot (the far side of a bend).
        back = centre + n * (d / 2 + 2)
        gap, _ = near.query(back)
        ok &= gap > front + d - 1.0
        if ok:
            door = centre - n * (d / 2 + stoop) + lx * door_x
            # Straight out from the door to the sidewalk's back edge.
            walk_a = centre - n * (front + d / 2 - TOWN_WALK[1]) + lx * door_x
            lot = {
                "kit": name,
                "xyz": [*centre.round(2).tolist(), round(float(base), 3)],
                "yaw": round(yaw, 2),
                "w": w,
                "d": d,
                "walk": [
                    [*walk_a.round(2).tolist(), round(float(town_lot_z(p[2], TOWN_WALK[1])), 3)],
                    [*door.round(2).tolist(), round(float(base + sill), 3)],
                ],
                "drive": None,
            }
            if drive:
                off = w / 2 + 0.7 + TOWN_DRIVE / 2
                da = centre - n * (front + d / 2 - TOWN_GUTTER[1]) + lx * off
                db = centre + lx * off + n * (d * 0.1)
                lot["drive"] = [
                    [*da.round(2).tolist(), round(float(p[2] + 0.02), 3)],
                    [*db.round(2).tolist(), round(float(base + 0.05), 3)],
                ]
                k1 = min(k + 1, len(s) - 1)
                k0 = k1 - 1
                ds = (xyz[k1, :2] - xyz[k0, :2]) / max(s[k1] - s[k0], 1e-6)  # +s, unit
                c = s[k] + float((da - p[:2]) @ ds)
                lot["cut"] = [
                    round(float(c - TOWN_DRIVE / 2 - 0.6), 2),
                    round(float(c + TOWN_DRIVE / 2 + 0.6), 2),
                ]
            lots.append(lot)
        at += width
    print(f"town lots: {len(lots)}", flush=True)
    return lots


TOWN_TREE_EVERY = 13.0  # m along the parkway (Gemini: 12-15, so the facades show between)
TOWN_LAMP_EVERY = 26.0  # m, halfway between trees


def town_parkway(town, lots):
    """The parkway's street trees and lamps, (x, y, z) m at its middle, kept off the curb cuts
    and the front walks."""
    xyz, s, nrm = town["xyz"], town["s"], town["normal"]
    mid = (TOWN_CURB[1] + TOWN_WALK[0]) / 2
    cuts = [lot["cut"] for lot in lots if lot.get("cut")]
    walks = np.array([lot["walk"][0][:2] for lot in lots]).reshape(-1, 2)
    a, b = TOWN_SPAN[0] + TOWN_TAPER * 0.5, TOWN_SPAN[1] - TOWN_TAPER * 0.5
    trees, lamps = [], []
    placed = []  # s of each tree and lamp, which keep 4 m apart

    def free(si):
        k = int(np.clip(np.searchsorted(s, si), 0, len(s) - 1))
        p = xyz[k, :2] + nrm[k] * mid
        if any(c0 - 1.5 < s[k] < c1 + 1.5 for c0, c1 in cuts):
            return None
        if len(walks) and np.hypot(*(walks - p).T).min() < 2.0:
            return None
        if any(abs(s[k] - q) < 4.0 for q in placed):
            return None
        return k, p

    for every, out, phase in ((TOWN_TREE_EVERY, trees, 0.0), (TOWN_LAMP_EVERY, lamps, 0.5)):
        for si in np.arange(a + every * phase, b, every):
            # The nearest clear spot within 5 m: the drives' cuts come every lot or so.
            for shift in (0, 1, -1, 2, -2, 3, -3, 4, -4, 5, -5):
                hit = free(si + shift)
                if hit:
                    k, p = hit
                    placed.append(float(s[k]))
                    z = town_lot_z(xyz[k, 2], mid)
                    out.append([*p.round(2).tolist(), round(float(z), 3)])
                    break
    return trees, lamps


def strip_points(a, b, half, step=0.25, across=0.4):
    """Points covering a straight strip from `a` to `b` (x, y), `half` m either side, for
    road_distance's loose points: rows `across` apart, `step` along."""
    a, b = np.asarray(a[:2], float), np.asarray(b[:2], float)
    length = max(float(np.hypot(*(b - a))), 1e-6)
    u = (b - a) / length
    v = np.array([-u[1], u[0]])
    offs = np.append(np.arange(-half + 0.1, half - 0.1, across), half - 0.1)
    t = np.arange(0.0, length + step, step)
    return np.vstack([a + np.outer(t, u) + v * o for o in offs])


def town_strips(town, lots):
    """The concrete the blades fold under, as centre lines at 1 m with their half widths: the
    gutter and curb, the sidewalk, each front walk and driveway. [(xy (n, 2), half)]. Until
    27 Nov these were loose points 0.4 m apart, and offsets to them jumped row to row, which a
    3.5 m texel can't interpolate."""
    xyz, nrm = town["xyz"][:, :2], town["normal"]
    out = []
    # The parkway too: make_features lays its own turf strip there, with its own blades, over
    # ground 0-40 cm under it, whose blades would poke through it.
    for lo, hi in ((TOWN_GUTTER[0], TOWN_CURB[1]), (TOWN_CURB[1], TOWN_WALK[0]), TOWN_WALK):
        out.append((xyz + nrm * ((lo + hi) / 2), (hi - lo) / 2))
    for lot in lots:
        for key, half in (("walk", TOWN_WALK_W / 2), ("drive", TOWN_DRIVE / 2)):
            if lot[key]:
                a, b = np.asarray(lot[key][0][:2], float), np.asarray(lot[key][1][:2], float)
                n = max(int(np.ceil(np.hypot(*(b - a)))), 1) + 1
                out.append((a + np.outer(np.linspace(0.0, 1.0, n), b - a), half))
    return out


def clear_lots(h, town, lots):
    """Keeps the ground under each front walk and driveway, at town_drive_z (the walks start
    at the sidewalk, so it gives them the lot's height)."""
    xyz, nrm = town["xyz"], town["normal"]
    near = cKDTree(xyz[:, :2])
    pts = []
    for lot in lots:
        for key, half in (("walk", TOWN_WALK_W / 2), ("drive", TOWN_DRIVE / 2)):
            if lot[key]:
                pts.append(strip_points(lot[key][0], lot[key][1], half, step=1.0, across=0.6))
    if not pts:
        return
    p = np.vstack(pts)
    k = near.query(p)[1]
    d = ((p - xyz[k, :2]) * nrm[k]).sum(1)
    clear_points(h, p, town_drive_z(xyz[k, 2], d), below=0.04, rounds=6)


def main():
    os.makedirs(OUT, exist_ok=True)
    plan = Plan()
    h = ground(plan)
    raw = h.copy()  # before the roads are carved in: their cut banks are painted bare
    print(f"ground {h.min():.0f}..{h.max():.0f} m", flush=True)
    routes = plan_routes()
    net = network(plan, h)
    keys = [r["key"] for r in routes]
    lines = {k: (net.routes[k].line, net.routes[k].bridge) for k in keys}
    for k in keys:
        print(f"{k}: {len(lines[k][0]) / 1000:.1f} km, bridges {lines[k][1].sum() / 1000:.1f} km")
    cover = covering(lines)
    rides = [ride_of(r, stretches(plan, lines[r["key"]][0])) for r in routes]
    ride = {r["key"]: r for r in rides}
    # Each ride's surface per point, then each edge's from the first ride along it.
    kinds = {}
    for k in keys:
        line = lines[k][0]
        each = np.empty(len(line), object)
        for kind, a, b in surfaces(
            ride[k]["stretches"], len(line), trail_mask(plan, line), line[:, 2]
        ):
            each[a:b] = kind
        kinds[k] = each
    ekind = edge_kinds(plan, net, keys, kinds)
    halves = {}
    for eid, e in net.edges.items():
        for end, k in zip(("a", "b"), e.span(), strict=True):
            halves[(eid, end)] = PATH_HALF if ekind[eid][k] == "path" else mi.ROAD_HALF
    # The ground is laid for each pad at its full width from the mouth on, a few cm wider than the
    # tarmac: every tree's random draws follow the ground, so a changed outline moves 20,000.
    pads = net.build_pads(halves, taper=0.0)
    net.build_pads(halves)
    pad_path = {n: all(halves[(i, end)] == PATH_HALF for i, end in net.incident(n)) for n in pads}
    rings = {n: pad_ring(net, n, pads[n]) for n in pads}
    print(f"junction pads: {len(pads)}, {sum(p.area for p in pads.values()):.0f} m2", flush=True)
    raise_by = edge_raise(net)
    # Shape the valley first so the pass road keeps its own supporting bank.
    frost_gorge(h, [net.edges[i].xyz for i, _ in net.incident("FROST_BAY")])
    dist = None
    for eid, e in net.edges.items():
        d = carve(h, e.xyz, e.bridge, closed=False, raised=raise_by[eid])
        dist = d if dist is None else np.minimum(dist, d)
    for n in rings:
        core = pads[n].buffer(-mi.ROAD_HALF)
        core = core if not core.is_empty and core.geom_type == "Polygon" else pads[n].buffer(-1.0)
        if core.is_empty or core.geom_type != "Polygon":
            core = pads[n]
        ring_in = pad_ring(net, n, core)
        dist = np.minimum(dist, carve(h, ring_in, np.zeros(len(ring_in), bool)))
    lakefront, coast = edge_kind(net, "lakefront"), edge_kind(net, "coast")
    shore_runs = []  # [(xyz, water side)] for make_features' revetment
    cliff_runs = []  # [(xyz, sea side, cliff mask)] for make_features' guardrails and rock
    gravel = np.zeros(h.shape, np.uint8)  # Big Sur's shoulders and the promenade, as Verge
    shore_cut = np.zeros(h.shape, bool)
    shore_lift = np.zeros(h.shape, np.float32)
    for eid, e in net.edges.items():
        if lakefront[eid] is not None:
            for a, b in edge_spans(lakefront[eid]):
                if b - a > 20:
                    run = e.xyz[a : b + 1]
                    shore_runs.append((run, lakefront_cut(h, run, gravel, shore_cut, shore_lift)))
        if coast[eid] is not None and not e.bridge.any():
            for a, b in edge_spans(coast[eid]):
                if b - a > 60:
                    run = e.xyz[a : b + 1]
                    cliff_runs.append((run, *cliff_cut(h, run, gravel, road_dist=dist)))
    for e in net.edges.values():
        clear_road(h, e.xyz, closed=False)
    for n, ring in rings.items():
        clear_road(h, ring)
        x0, y0, x1, y1 = pads[n].buffer(0.5).bounds
        gx, gy = np.meshgrid(np.arange(x0, x1, 1.0), np.arange(y0, y1, 1.0))
        g = np.column_stack([gx.ravel(), gy.ravel()])
        g = g[shapely.contains_xy(pads[n].buffer(0.5), g[:, 0], g[:, 1])]
        clear_points(h, g, net.plane_z(n, g[:, 0], g[:, 1]))
    town = town_street(net, plan)
    lots, street_trees, street_lamps = [], [], []
    if town is not None:
        grade_town(h, town)
        lots = town_lots(town, h)
        clear_lots(h, town, lots)
        street_trees, street_lamps = town_parkway(town, lots)
    with open(f"{PLAN}/graph.json") as f:
        city = city_plan.plan(
            json.load(f),
            None if town is None else town["xyz"],
            lambda x, y: ground_at(h, x, y) < 0.5,
            lambda x, y: ground_at(h, x, y),
            pads.values(),
        )
    print(city_plan.summary(city), flush=True)
    paved = grade_city(h, city, pads.values()) | gravel
    del gravel
    # Trees go where a plain step would have them: each band draws its trees' turns, sizes and
    # kinds in order, so one more tree on a new beach changes every tree after it.
    tree_h = h - shore_lift
    del shore_lift
    drop_specks(tree_h)
    drop_specks(h)
    drop_scraps(h, shore_cut)  # after: a speck can be all that held a sliver to the shore
    stems, small = paint_and_trees(plan, h, dist, raw - h, paved, tree_h, raw - tree_h)
    stems = [t for t in stems if ground_at(h, t[1] / 100, t[2] / 100) > 1.0]  # on sunk scraps
    del paved
    del raw
    del dist
    q = np.clip(np.round(32768 + h * 100 * 128 / mi.Z_SCALE), 0, 65535).astype("<u2")
    q.tofile(f"{OUT}/height.r16")
    # make_features places on the step too; sunk scraps stay sunk.
    np.save(f"{OUT}/shore_lift.npy", np.maximum(h - tree_h, 0).astype(np.float32))
    del tree_h
    del q
    Image.fromarray(small).save(f"{OUT}/layers.png")
    # The road distance map from the edges (open), the pads' cores (loose points) and their
    # curbs (closed), each path's narrower.
    dl, narrow, sandy, closed, forest = {}, {}, {}, {}, {}
    esand = {}
    for eid, e in net.edges.items():
        key = f"edge{eid}"
        # Mouth to mouth, as its mesh: the pad's core covers the rest. The whole line ran on
        # to the node, through a roundabout's island, which then grew no grass (v163).
        k0, k1 = e.span()
        cut = slice(k0, k1 + 1)
        dl[key] = (e.xyz[cut], None if e.bridge is None else e.bridge[cut])
        narrow[key] = (ekind[eid] == "path")[cut]
        x, y = e.xyz[cut, :2].T
        forest[key] = (
            (plan.at(plan.w["forest"], x, y) > 0.6)
            & (ekind[eid][cut] == "asphalt")
            & ~e.bridge[cut]
        )
        esand[eid] = sandy_points(e.xyz, closed=False) & (ekind[eid] == "path")
        # The track's flag runs on under the path mesh: the map's texels would otherwise fade
        # the track out just where the mesh ends.
        sandy[key] = ndimage.binary_dilation(esand[eid], iterations=TRACK_LAP)[cut]
        closed[key] = False
    for n in pads:
        half = PATH_HALF if pad_path[n] else mi.ROAD_HALF
        pts = pad_core(pads[n], half)
        dl[f"pad_{n}"] = (np.column_stack([pts, np.zeros(len(pts))]), None)
        narrow[f"pad_{n}"] = np.full(len(pts), pad_path[n])
        closed[f"pad_{n}"] = None
    scales = {}
    if town is not None:
        # The street's concrete, each strip folding blades to 0.3 m past its edges.
        for k, (xy, half) in enumerate(town_strips(town, lots)):
            dl[f"town_{k}"] = (np.column_stack([xy, np.zeros(len(xy))]), None)
            closed[f"town_{k}"] = False
            scales[f"town_{k}"] = (mi.ROAD_HALF + 0.40) / (half + 0.3)
    print(f"paths on sand: {sum(int(v.sum()) for v in esand.values())} m", flush=True)
    road_distance(dl, narrow, sandy, closed, scales, forest)
    first = keys[0]
    line, bridge = lines[first]
    info = {
        "size": RES,
        "spacing": SPACING * 100,
        "z_scale": mi.Z_SCALE,
        "layers": list(LAYERS),
        "biome": "world",
        "window": None,
        "sea_cm": 0.0,
        "road_half": mi.ROAD_HALF,  # m: the road material's edge (climb_world.road_instance)
        # The world's asphalt: lighter and greyer than the woods' dark climb, with a dashed line
        # down the middle (climb_world.road_instance); the path's tarmac-free look is its own.
        # "ground blend" 1: the rim fades into the ground RVT's colour. It was 0 from 12 Nov, when
        # the RVT lagged the ground's look in a lime strip; with the olive floor (v95) the soil
        # rim alone read as a brown bank down the coast roads (ride_03, ride_05), and blend 1
        # turns it into the floor with no regression elsewhere (g3m_blend, 24 Nov).
        "road_look": {
            "darken": 0.34,
            "warm": [1.0, 1.0, 0.97],
            "line": 1.0,
            "ground blend": 0.0,
            # The kept road by the harbour (road_wear 0): blacker, with solid edge lines.
            "fresh": 0.78,
            "edge line": 1.0,
        },
        # The rider in the right lane (the user, 13 Nov), negative being right of centre.
        "keep_left": -RIDE_LANE * 100,
        # The default ride, and every ride (climb_world.track writes each as a track).
        "ride": rides[0],
        "rides": rides,
        "views": views(line, rides[0]["stretches"], plan),
    }
    centres = [net.nodes[ROUNDABOUT].copy()] if ROUNDABOUT in pads else []
    info["views"] += round_views(lines, centres, plan)
    info["views"] += junction_views(net, lines)
    fences, gates = field_fences(plan, h, lines, cover, stems)
    info["views"] += gate_views(gates)
    with open(f"{OUT}/info.json", "w") as f:
        json.dump(info, f)
    for name in os.listdir(OUT):
        if name.startswith(("road_", "far_")) and name.endswith(".gltf"):
            os.remove(f"{OUT}/{name}")
    count = {"asphalt": 0, "path": 0, "bridge": 0, "trail": 0}
    drawn = {}  # {edge id: mask of where the ground draws the path instead of a mesh}
    # Each edge once, from mouth to mouth, on its own surfaces.
    for eid, e in net.edges.items():
        k0, k1 = e.span()
        n = len(e.xyz)
        centre = [(a * 100, b * 100, c * 100 + 2) for a, b, c in e.xyz]
        wear = road_wear(plan, e.xyz, e.bridge, closed=False)
        s = np.arange(n, dtype=float)
        lift = np.zeros(n)
        cross_slope = np.zeros(n)
        # Road tangent per point (matches road_mesh.road_pieces side vector: (dy, -dx) / len)
        prev_xy = np.vstack([e.xyz[0:1, :2], e.xyz[:-1, :2]])
        next_xy = np.vstack([e.xyz[1:, :2], e.xyz[-1:, :2]])
        dxy = next_xy - prev_xy
        if k0 + 1 < n:
            dxy[k0] = e.xyz[k0 + 1, :2] - e.xyz[k0, :2]
        if k1 - 1 >= 0:
            dxy[k1] = e.xyz[k1, :2] - e.xyz[k1 - 1, :2]
        dlen = np.maximum(np.hypot(dxy[:, 0], dxy[:, 1]), 1e-6)
        side_x, side_y = dxy[:, 1] / dlen, -dxy[:, 0] / dlen
        for end, at in (("a", k0), ("b", k1)):
            node = e.a if end == "a" else e.b
            if node in pads and not pad_path[node]:
                lift = np.maximum(lift, mi.smoothstep(10.0, 0.0, np.abs(s - at)))
            if node in net.planes:
                _z0, gx, gy = net.planes[node]
                # Ease cross-slope over 12 m into the junction plane so road edges meet the pad
                # flush at every mouth (fixes 5-8 cm scissors gaps at sloped Harbor junctions).
                w_cs = mi.smoothstep(12.0, 0.0, np.abs(s - at))
                cross_slope += w_cs * (gx * side_x + gy * side_y)
        each = ekind[eid]
        runs, start = [], k0
        for k in range(k0 + 1, k1 + 1):
            if each[k] != each[start]:
                runs.append((each[start], start, k))
                start = k
        runs.append((each[start], start, k1))
        deck = None if raise_by[eid] is None else (raise_by[eid] > DECK_FILL) & ~e.bridge
        decked = e.bridge if deck is None else e.bridge | deck
        along = dash_along(
            e.xyz,
            [
                q
                for kind, a, b in runs
                for q in run_surfaces(a, b, kind, edge_spans(decked), n, deck)
            ],
        )
        for kind, a, b in runs:
            if kind == "path":
                on = drawn.setdefault(eid, np.zeros(n, bool))
                on[a : b + 1] = ground_drawn(esand[eid], edge_spans(decked))[a : b + 1]
            mesh_run(
                centre,
                a,
                b,
                kind,
                edge_spans(decked),
                count,
                0.0,
                wear,
                esand[eid],
                lift,
                deck,
                cross_slope,
                along,
            )
    # Each junction's pad.
    pad_wear, painted = {}, []
    for n in pads:
        surface = "path" if pad_path[n] else "asphalt"
        half = PATH_HALF if pad_path[n] else mi.ROAD_HALF
        wear = []  # at each mouth, in net.mouths' order
        for i, end, _, _ in net.mouths[n]:
            e = net.edges[i]
            at = e.span()[0 if end == "a" else 1]
            wear.append(road_wear(plan, e.xyz, e.bridge, closed=False)[at])
        # road_mesh.section puts tarmac 2 cm below `centre` (+2 cm), so road tarmac sits at
        # e.xyz.z + 0 cm (asphalt) or - PATH_SINK (path). Match exactly so there is no 2 cm lip.
        sink = PATH_SINK if pad_path[n] else 0.0
        pad_wear[n] = float(np.mean(wear))
        spread = PATH_SPREAD if pad_path[n] else 2.4
        mesh = net.pad_mesh(n, half, wear, sink, BANK, spread, lines=not pad_path[n])
        stem = f"road_{surface}_{count[surface]:03d}"
        mesh.write(f"{OUT}/{stem}.gltf")
        if not pad_path[n]:
            painted.append(stem)
        count[surface] += 1
    with open(f"{OUT}/pads.json", "w") as f:  # climb_world.roads builds these without Nanite
        json.dump(painted, f)
    with open(f"{OUT}/trail.json", "w") as f:
        dressing = trail_dressing(line, trail_mask(plan, line), bridge_spans(bridge))
        for key, items in deck_rails(net, raise_by).items():
            dressing[key] += items
        # Fill roundabout interior holes (shapely.Polygon(p.exterior)) so viaduct deck rails
        # running to the node centre (e.g. J606_N) are stripped across the entire roundabout pad.
        wide = unary_union([shapely.Polygon(p.exterior).buffer(1.5) for p in pads.values()])
        dressing["lamps"] = [
            q for q in dressing["lamps"] if not wide.contains(Point(q[0] / 100, q[1] / 100))
        ]
        dressing["posts"] = [
            q for q in dressing["posts"] if not wide.contains(Point(q[0] / 100, q[1] / 100))
        ]
        dressing["spans"] = [
            s
            for s in dressing["spans"]
            if not wide.contains(Point(s[0] / 100, s[1] / 100))
            and not wide.contains(Point(s[3] / 100, s[4] / 100))
        ]
        if town is not None:
            # The town's own lamps light its street; the trail's on that side would stand in
            # its parkway and lots.
            near = cKDTree(town["xyz"][:, :2])
            kept = []
            for q in dressing["lamps"]:
                gap, k = near.query([q[0] / 100, q[1] / 100])
                off = (np.array(q[:2]) / 100 - town["xyz"][k, :2]) @ town["normal"][k]
                if not (gap < TOWN_FLAT and off > 0):
                    kept.append(q)
            dressing["lamps"] = kept
            for x, y, z in street_lamps:
                k = near.query([x, y])[1]
                n = -town["normal"][k]  # the arm reaches over the street
                yaw = math.degrees(math.atan2(n[1], n[0]))
                dressing["lamps"].append([x * 100, y * 100, z * 100, yaw])
        json.dump(dressing, f)
    with open(f"{OUT}/roundabouts.json", "w") as f:
        json.dump(roundabouts(plan, centres), f)
    print(f"road pieces {count}", flush=True)
    by_ground = {k: route_ground_drawn(net.routes[k], drawn) for k in keys}
    hub_asphalt = None
    if "harbour" in lines:
        _h_line, h_bridge = lines["harbour"]
        h_mask = (kinds["harbour"] == "asphalt") & ~h_bridge
        hub_asphalt = h_mask.tolist()
    junctions = {}
    for n in pads:
        mouths = []
        for i, end, left, right in net.mouths[n]:
            e = net.edges[i]
            p = e.from_node(end)
            r = e.mouth[end]
            into = p[r - 3, :2] - p[r, :2]
            mouths.append(
                {
                    "edge": i,
                    "xyz": p[r].round(3).tolist(),
                    "yaw": round(math.degrees(math.atan2(into[1], into[0])), 2),
                    "half": halves[(i, end)],
                    "surface": ekind[i][r if end == "a" else len(p) - 1 - r],
                    "left": np.asarray(left).round(3).tolist(),
                    "right": np.asarray(right).round(3).tolist(),
                }
            )
        junctions[n] = {
            "xyz": net.nodes[n].round(3).tolist(),
            "plane": list(net.planes[n]),
            "surface": "path" if pad_path[n] else "asphalt",
            "round": n == ROUNDABOUT,
            "wear": round(pad_wear[n], 3),
            "curb": pad_ring(net, n, net.pads[n]).round(2).tolist(),
            "mouths": mouths,
        }
    with open(f"{OUT}/routes.json", "w") as f:
        json.dump(
            {
                "island": line.round(2).tolist(),
                "bridges": bridge_spans(bridge),
                # Every route at 1 m, and every road (each edge whole, each pad's curb).
                "routes": {k: v[0].round(2).tolist() for k, v in lines.items()},
                "ground_drawn": by_ground,
                "extra": [e.xyz.round(2).tolist() for e in net.edges.values()]
                + [r.round(2).tolist() for r in rings.values()]
                + (
                    []
                    if town is None
                    else [
                        np.column_stack(
                            [
                                town["xyz"][:, :2] + town["normal"] * sum(TOWN_WALK) / 2,
                                town["xyz"][:, 2],
                            ]
                        )
                        .round(2)
                        .tolist()
                    ]
                ),
                "hub_asphalt": hub_asphalt,
                # The Lakefront's runs and which side the water is (+1 right), for the steps.
                "lakefront": [
                    {"xyz": run.round(2).tolist(), "side": side} for run, side in shore_runs
                ],
                # Big Sur's cliff runs: the sea's side and which points have a cliff under them.
                "cliffs": [
                    {"xyz": run.round(2).tolist(), "side": side, "cliff": mask.astype(int).tolist()}
                    for run, side, mask in cliff_runs
                ],
                # The raised trail, for make_features' walls and spans: each deck run's points
                # (x, y, road z, m over the ground), a metre apart.
                "decks": [
                    np.column_stack([e.xyz[a : b + 1], raise_by[eid][a : b + 1]]).round(2).tolist()
                    for eid, e in net.edges.items()
                    if raise_by[eid] is not None
                    for a, b in edge_spans(raise_by[eid] > DECK_FILL * 0.8)
                    if b - a > 10
                ],
                "junctions": junctions,
                # The roads and turns the game builds custom routes from.
                "network": network_export(net, plan),
                # The city's plan for make_features: its blocks and streets, in metres.
                "city": {
                    "frame": [a.round(4).tolist() for a in city["frame"]],
                    "core": city["core"].round(2).tolist(),
                    # Its biggest piece's outline (the mainland roads cut it in pieces).
                    "footprint": np.array(biggest(city["footprint"]).exterior.coords)
                    .round(2)
                    .tolist(),
                    "blocks": [
                        {
                            "poly": np.array(b["poly"].exterior.coords).round(2).tolist(),
                            "ring": b["ring"],
                            "park": bool(b["park"]),
                            "ij": list(b["ij"]),
                            "dist": round(b["dist"], 1),
                        }
                        for b in city["blocks"]
                    ],
                    "streets": [
                        {
                            "line": t["line"].round(2).tolist(),
                            "width": t["width"],
                            "kind": t["kind"],
                        }
                        for t in city["streets"]
                    ],
                },
                "town": None
                if town is None
                else {
                    "xyz": town["xyz"].round(3).tolist(),
                    "s": town["s"].round(2).tolist(),
                    "normal": town["normal"].round(4).tolist(),
                    "gutter": TOWN_GUTTER,
                    "curb": TOWN_CURB,
                    "walk": TOWN_WALK,
                    "fall": TOWN_FALL,
                    "curb_up": TOWN_CURB_UP,
                    "walk_w": TOWN_WALK_W,
                    "drive_w": TOWN_DRIVE,
                    "lots": lots,
                    "trees": street_trees,
                    "lamps": street_lamps,
                },
            },
            f,
        )
    # Filter stems against a 2 m densified KD-tree of EVERY road edge (plus elevated decks and
    # roundabouts) so no forest tree ever stands on a road or overhangs a raised overpass.
    road_pts = [e.xyz[::2, :2] * 100.0 for e in net.edges.values() if len(e.xyz)]
    deck_pts = [
        e.xyz[a : b + 1 : 2, :2] * 100.0
        for eid, e in net.edges.items()
        if raise_by[eid] is not None
        for a, b in edge_spans(raise_by[eid] > DECK_FILL * 0.8)
        if b - a > 10
    ]
    if stems and road_pts:
        rtree = cKDTree(np.vstack(road_pts))
        txy = np.array([[t[1], t[2]] for t in stems], dtype=float)
        d_road, _ = rtree.query(txy)
        keep = d_road >= 580.0
        if deck_pts:
            d_deck, _ = cKDTree(np.vstack(deck_pts)).query(txy)
            keep &= d_deck >= 1150.0
        rb_path = f"{OUT}/roundabouts.json"
        if os.path.exists(rb_path):
            with open(rb_path) as f:
                for rb in json.load(f):
                    keep &= np.hypot(txy[:, 0] - rb["x"], txy[:, 1] - rb["y"]) >= (
                        float(rb.get("island", 1200.0)) + 1800.0
                    )
        dropped = int((~keep).sum())
        if dropped:
            stems = [t for t, ok in zip(stems, keep, strict=True) if ok]
            print(f"trees cleared off roads/decks/roundabouts: {dropped}", flush=True)
    with open(f"{OUT}/trees.json", "w") as f:
        json.dump(stems, f)
    paint_litter(canopy_map(stems))
    with open(f"{OUT}/rails.json", "w") as f:
        json.dump(fences, f)
    with open(f"{OUT}/props.json", "w") as f:
        json.dump(gates, f)
    grade = np.diff(line[:, 2])
    kinds_n = {k: sum(t[0] == k for t in stems) for k in sorted({t[0] for t in stems})}
    print(
        f"{OUT}: ground {h.min():.0f}..{h.max():.0f} m; {first} {len(line) / 1000:.1f} km,"
        f" {line[:, 2].min():.0f}..{line[:, 2].max():.0f} m, steepest"
        f" {np.abs(ndimage.uniform_filter1d(grade, 100, mode='wrap')).max() * 100:.1f}% over 100 m;"
        f" {len(stems)} trees {kinds_n}"
    )
    for r in rides:
        km = sum(m for _, m in r["stretches"]) / 1000
        print(f"ride {r['key']}: {r['title']}, {km:.1f} km, {r['stretches']}", flush=True)
    # Last, with everything written to look into: a ride with a hole in its road is a failed build.
    missing = road_cover.built_gaps(OUT)
    if missing:
        sys.exit(f"no road surface: {road_cover.describe(missing)}")
    holes = road_ground.built_holes(OUT)
    if holes:
        sys.exit(f"ground missing by the road: {road_ground.describe(holes)}")


if __name__ == "__main__":
    main()
