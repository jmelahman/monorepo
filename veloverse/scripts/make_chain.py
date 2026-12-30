"""Organic 2-landmass archipelago and intersecting road-graph generator for L_World.

Replaces the symmetrical 5-oval hub-and-spokes layout with two irregular, believable landmasses
separated by a winding northern sound:
  1. The Southern Mainland: Harbour City + Lakefront Trail + 606 urban loop on a sheltered south
     bay, flowing organically west into Big Sur coastal cliffs & Greenwood's forested valleys, and
     northeast onto The Moor's wind-swept highland plateau and sea cliffs.
  2. The Northern Alpine Massif: Vael's rocky alpine peaks & pine valleys joined directly by a
     high mountain pass and northern fjord road to Frostholm's snow-draped Nordic ridges & chalets,
     linked to the Mainland by two hero suspension/cable-stayed bridges.

The road network is a true node-and-edge graph (18 junctions, 26 edges) supporting rich
loops, figure-8s, cross-island shortcuts, and an urban 606 mini-loop, while emitting the
exact same schema (height.npy, weights.npz, roads.json, world.json, preview*.png/jpg) that
make_world_level.py and make_features.py consume.
"""

import itertools
import json
import math
import os
import sys

import numpy as np
from PIL import Image
from scipy import ndimage
from scipy.spatial import cKDTree

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import make_island as mi

OUT = os.environ.get("OC_CHAIN_OUT", "/workspace/ue/world_gen/hub")
EXTENT = 4064 * 7.0  # m: 28.448 km landscape (4065 samples at 7 m)
RES = 2033  # 14 m a sample; make_world_level adds finer detail
SPACING = EXTENT / (RES - 1)
STEP = 10.0  # m between road points
SEED = 42
MAP_EDGE = EXTENT / 2 - 600

BIOMES = ("town", "meadow", "forest", "heath", "mountain", "snow")
COLOURS = {
    "town": (170, 150, 140),
    "meadow": (118, 158, 78),
    "forest": (52, 98, 48),
    "heath": (148, 120, 130),
    "mountain": (122, 118, 115),
    "snow": (225, 236, 248),
}

# Global archipelago rotation (degrees): tilts the two landmasses SW->NE (`//`) so they read
# like a natural Pacific-NW / Nordic archipelago rather than two horizontal bars (`=`).
MAP_ROT_DEG = -34.0
_RCOS = math.cos(math.radians(MAP_ROT_DEG))
_RSIN = math.sin(math.radians(MAP_ROT_DEG))


# The junctions' names, as the route builder shows them: what's there, not what inspired it.
NODE_NAMES = {
    "QUAY": "Harbor Quay",
    "URB_W": "West Lakefront",
    "URB_E": "East Lakefront",
    "J606_N": "The Viaduct",
    "LOOP": "Downtown Loop",
    "NOB_HILL": "Harbor Heights",
    "BIGSUR": "Cliff Overlook",
    "GW_W": "Greenwood Fjord",
    "GW_C": "Greenwood Crossroads",
    "GW_N": "West Bridgehead",
    "MOOR_S": "South Moor Bluffs",
    "MOOR_E": "East Moor Sea Cliffs",
    "MOOR_C": "Moor Crossroads",
    "MOOR_N": "East Bridgehead",
    "VAEL_S": "Vael Bridgehead",
    "VAEL_W": "Vael West Valley",
    "PASS": "High Alpine Pass",
    "FJORD_N": "North Fjord Overlook",
    "FROST_S": "Frostholm Bridgehead",
    "FROST_VAL": "Frostholm Valley",
    "FROST_BAY": "Frostholm Pines",
    "FROST_E": "Frostholm Glacier",
}


def _rot_pt(x, y):
    """Rotate local archipelago coordinates (x, y) into world coordinates (SW->NE tilt)."""
    return (x * _RCOS - y * _RSIN, x * _RSIN + y * _RCOS)


def _unrot_xy(x, y):
    """Inverse-rotate world grids (x, y) into local archipelago coordinates."""
    return (x * _RCOS + y * _RSIN, -x * _RSIN + y * _RCOS)


# Sheltered crescent harbour bay on the south-central coast of the Mainland (local frame)
HARBOUR_BAY = ((200.0, 4850.0), (1650.0, 1150.0))
TOWN_REACH = 2400.0
PEAK_VAEL = 1120.0
PEAK_FROST = 620.0
BRIDGE_CLEAR = 11.0
# The lakefront (the user, 30 Nov: the harbor start beside the water, the water in view): these
# nodes sit this far (m) from the shore, and "lakefront" edges hug it at LAKEFRONT_IN.
SHORE_NODES = {"QUAY": 14.0, "URB_W": 14.0, "URB_E": 14.0}
LAKEFRONT_IN = 13.0
# The harbor start was "too curvy" (the user, 30 Nov: "A constant distance from the water is not
# required (though it should stay in view)"): a lakefront edge may stand up to LAKEFRONT_SLACK m
# further in than LAKEFRONT_IN, and bends no tighter than LAKEFRONT_RADIUS m.
LAKEFRONT_SLACK = 37.0
LAKEFRONT_RADIUS = 250.0
LAKEFRONT_SMOOTH = 40.0  # m: each round's smoothing of a lakefront edge
# Gentle bends on the harbour's long straights (the user, 26 Dec: "Just subtle curves ... to break
# up some of the monotony"): {edge: ((from m, to m, m to the left of travel a->b), ...)}. Each is
# one smooth swell that leaves the road as it was at both its ends, so junctions don't move. A
# lakefront road's left is inland, so its swells never push it to sea.
HARBOUR_BENDS = {
    ("QUAY", "URB_W"): ((380, 1030, 28), (1130, 1750, 24)),
    ("URB_E", "QUAY"): ((230, 850, 28), (950, 1550, 24)),
    ("URB_W", "J606_N"): ((420, 1120, -35), (1180, 1900, 35), (1960, 2580, -30)),
    ("J606_N", "URB_E"): ((250, 930, 30), (1010, 1690, -35)),
}
# The raised trail through the city (the user, 30 Nov: "a raised bike trail like the Bloomingdale
# Trail"): "elevated" edges ride DECK m over the ground, ramping down over RAMP m at a grounded
# node (3.5% at the steepest, over the ground's own fall); LIFTED nodes are on the deck, and
# every other edge leaving one ramps down from it.
DECK = 5.1
DECK_FLAT = 500.0  # m: the window the deck's level is smoothed over (see heights)
RAMP = 220.0
DECK_LEAD = 160.0  # m: the deck leaves a lakefront node square to the shore (build_edge_xy)
DECK_RADIUS = 90.0  # m: its tightest bend, turning from that lead onto its line
RAMP_HOLD = 450.0  # m: a ramp's length left to grade_fit from a grounded end (heights)
DECK_GRADE = 0.06  # the raised trail's ramps, at most (heights)
END_EASE = 150.0  # m: an edge's ends are eased back to their nodes' heights over (heights)
LIFTED = {"J606_N"}
COAST_IN = 28.0
SEA_CLIFF = (18.0, 18.0, 46.0)
CLIFF_TILT = 0.03
CORNER = 50.0

WANDER = ((180, 6), (320, 13), (520, 22), (1050, 38))
CONTOUR = {"rounds": 6, "reach": 75.0, "offset_cost": 0.12, "smooth_m": 110.0, "hold": 320.0}

# Named regions (for world.json landmarks & compatibility with make_features.py)
ISLANDS = [
    ("Harbor Isle", (200.0, 2600.0), (4200, 2800), 0, "town"),
    ("Greenwood", (-5600.0, 1400.0), (4200, 3400), -18, "forest"),
    ("Vael", (-4400.0, -5600.0), (4600, 3400), 14, "mountain"),
    ("The Moor", (5800.0, 1000.0), (4200, 3400), 22, "heath"),
    ("Frostholm", (4200.0, -5500.0), (4400, 3400), -16, "snow"),
]


def grid():
    c = (np.arange(RES, dtype=np.float32) - (RES - 1) / 2) * SPACING
    return np.meshgrid(c, c, indexing="xy")


def sample(a, xy, order=1):
    col = xy[:, 0] / SPACING + (RES - 1) / 2
    row = xy[:, 1] / SPACING + (RES - 1) / 2
    return ndimage.map_coordinates(a, [row, col], order=order, mode="nearest")


def _smin(a, b, k=0.22):
    """Smooth polynomial minimum for organic continent lobe blending."""
    h = np.clip(0.5 + 0.5 * (b - a) / k, 0.0, 1.0)
    return b * (1.0 - h) + a * h - k * h * (1.0 - h)


def _ellipse_d(x, y, cx, cy, rx, ry, deg):
    a = math.radians(deg)
    dx, dy = x - cx, y - cy
    u = dx * math.cos(a) + dy * math.sin(a)
    v = -dx * math.sin(a) + dy * math.cos(a)
    return np.hypot(u / rx, v / ry)


def _lobe_union(x, y, lobes, k=0.24):
    d = _ellipse_d(x, y, *lobes[0])
    for lobe in lobes[1:]:
        d = _smin(d, _ellipse_d(x, y, *lobe), k=k)
    return d


def terrain():
    """Organic 2-landmass heightfield, biome weights, sea cliffs, and inland distance."""
    xw, yw = grid()
    # Evaluate landmass silhouettes in the rotated `//` archipelago frame (x, y), while keeping
    # climate latitude tied to true world North (-yw)!
    x, y = _unrot_xy(xw, yw)
    # Post-Pangaea tectonic rift: build ONE organic proto-continent, then split it along a
    # jagged interlocking rift curve and pull the Northern Alpine Massif & Southern Mainland
    # apart by ~1,050 m so every headland on one shore matches a complementary cove on the other!
    rift_y = (
        -2050.0
        - 0.10 * x
        + 540.0 * np.sin(x / 2200.0 + 0.5)
        + 310.0 * np.sin(x / 980.0 - 0.9)
        + 520.0 * (mi.fbm(x, np.zeros_like(x), 1900, 3, SEED + 88) - 0.5) * 2
    )
    half_gap = 520.0  # ~1,040 m tectonic sound between interlocking jigsaw shores
    is_north = y < rift_y
    in_rift = np.abs(y - rift_y) < half_gap
    # Shift coordinates back together across the rift to evaluate the pre-split proto-continent!
    y_pre = np.where(is_north, y + half_gap, y - half_gap)

    # Multi-scale domain warp evaluated in the pre-rift frame so coastlines & ridges match across it
    wx = x + 1350 * (mi.fbm(x, y_pre, 4200, 4, SEED + 1) - 0.5) * 2
    wy = y_pre + 1350 * (mi.fbm(x, y_pre, 4200, 4, SEED + 2) - 0.5) * 2
    wx = wx + 420 * (mi.fbm(x, y_pre, 1300, 3, SEED + 3) - 0.5) * 2
    wy = wy + 420 * (mi.fbm(x, y_pre, 1300, 3, SEED + 4) - 0.5) * 2

    # Single unified proto-continent (Southern Mainland + more compact Northern Alpine Massif)
    proto_lobes = [
        # Southern Mainland lobes (Harbour, Big Sur SW peninsula, Greenwood, The Moor)
        (300.0, 2350.0, 4100.0, 2700.0, -10.0),  # Harbour & Central Coast
        (-4900.0, 4350.0, 3500.0, 2100.0, 34.0),  # Big Sur Long SW Peninsula
        (-7300.0, 1150.0, 3400.0, 3300.0, -28.0),  # Greenwood West Forest
        (-3600.0, -650.0, 3500.0, 2500.0, 14.0),  # West Rift Bridgehead
        (4600.0, 1950.0, 3300.0, 2100.0, -24.0),  # South Moor Coast
        (7600.0, -350.0, 3400.0, 3100.0, 32.0),  # East Moor Sea Cliffs
        (3800.0, -1050.0, 3200.0, 2400.0, -14.0),  # East Rift Bridgehead
        # Compact Northern Alpine Massif lobes (~25% tighter for punchier climbs)
        (-4200.0, -4000.0, 3400.0, 2450.0, 24.0),  # Vael Main Massif
        (-6100.0, -5550.0, 2200.0, 1450.0, -34.0),  # West Vael Glacier Cape
        (-150.0, -4800.0, 2800.0, 2100.0, 8.0),  # High Alpine Saddle
        (3600.0, -4900.0, 3300.0, 2400.0, -24.0),  # Frostholm Glacial Massif
        (6100.0, -4150.0, 2250.0, 1550.0, 36.0),  # East Frostholm Fjord Hook
    ]
    d_pair = _lobe_union(wx, wy, proto_lobes, k=0.30)

    # Carve sheltered Harbour Bay + organic coves/fjords into the proto-continent
    (bx, by), (brx, bry) = HARBOUR_BAY
    d_pair = d_pair + 1.85 * np.exp(
        -(((x - bx) / brx) ** 2 + ((y_pre - (by - half_gap)) / bry) ** 2)
    )
    d_pair = d_pair + 0.95 * np.exp(-(((x + 9800) / 1600) ** 2 + ((y_pre - 3050) / 1100) ** 2))
    d_pair = d_pair + 0.85 * np.exp(-(((x - 10100) / 1500) ** 2 + ((y_pre - 1850) / 1000) ** 2))
    d_pair = d_pair + 0.85 * np.exp(-(((x - 300) / 1150) ** 2 + ((y_pre + 7650) / 1500) ** 2))
    d_pair = d_pair + 0.70 * np.exp(-(((x - 7400) / 1200) ** 2 + ((y_pre + 6050) / 1000) ** 2))

    # Fine coastal detail noise (coves & headlands)
    coast_n = 0.16 * (mi.fbm(x, y_pre, 1600, 3, SEED + 11) - 0.5) * 2
    coast_n = coast_n + 0.08 * (mi.fbm(x, y_pre, 520, 3, SEED + 12) - 0.5) * 2
    d_pair = d_pair + coast_n

    # Split cleanly along the jagged tectonic rift (interlocking puzzle-piece strait!)
    land = (d_pair < 1.0) & (~in_rift) & (np.maximum(np.abs(xw), np.abs(yw)) < MAP_EDGE)
    land = ndimage.binary_fill_holes(land)

    inland = ndimage.distance_transform_edt(land) * SPACING
    offshore = ndimage.distance_transform_edt(~land) * SPACING

    # Organic biome weights (blended smoothly by geography, zero hard oval lines!)
    # Warped coordinates for natural meandering biome boundaries
    bx_w = x + 900.0 * (mi.fbm(x, y, 2800, 3, SEED + 21) - 0.5) * 2
    by_w = y + 900.0 * (mi.fbm(x, y, 2800, 3, SEED + 22) - 0.5) * 2

    # Mainland biomes: Town (Harbour), Meadow (Coast/Big Sur), Forest (Greenwood), Heath (Moor)
    dist_harb = np.hypot(x - bx, y - (by - 1500.0))
    w_town = (~is_north).astype(np.float32) * mi.smoothstep(
        TOWN_REACH * 1.15, TOWN_REACH * 0.55, dist_harb
    )
    # Greenwood dominates west (x < -1600), Moor east (x > +1800), Coast/Meadow in between & south
    w_forest_raw = mi.smoothstep(-900.0, -3200.0, bx_w) * mi.smoothstep(5400.0, 2600.0, by_w)
    w_heath_raw = mi.smoothstep(1200.0, 3400.0, bx_w) * mi.smoothstep(4800.0, 2200.0, by_w)
    w_meadow_raw = np.clip(1.0 - w_forest_raw - w_heath_raw, 0.0, 1.0)
    # Keep Big Sur southern headland coastal meadow
    bigsur_strip = mi.smoothstep(3200.0, 4400.0, by_w) * mi.smoothstep(-800.0, -2400.0, bx_w)
    w_meadow_raw = np.clip(w_meadow_raw + bigsur_strip * 0.85, 0.0, 1.0)
    w_forest_raw = w_forest_raw * (1.0 - bigsur_strip * 0.85)

    m_mask = (~is_north).astype(np.float32) * (1.0 - w_town)
    m_sum = w_forest_raw + w_heath_raw + w_meadow_raw + 1e-6
    w_forest = m_mask * w_forest_raw / m_sum
    w_heath = m_mask * w_heath_raw / m_sum
    w_meadow = m_mask * w_meadow_raw / m_sum

    # Northern Massif: true world-latitude climate zoning — the tilted NE tip (Frostholm) is
    # genuinely the northernmost Arctic-Alpine zone, while Vael forms the warmer SW alpine flank!
    n_mask = is_north.astype(np.float32)
    yw_w = yw + 900.0 * (mi.fbm(xw, yw, 2800, 3, SEED + 23) - 0.5) * 2
    snow_blend = mi.smoothstep(3400.0, 5300.0, -yw_w)
    w_mountain = n_mask * (1.0 - snow_blend)
    w_snow = n_mask * snow_blend

    weights = {
        "town": w_town,
        "meadow": w_meadow,
        "forest": w_forest,
        "heath": w_heath,
        "mountain": w_mountain,
        "snow": w_snow,
    }
    total = sum(weights.values()) + 1e-6
    weights = {k: (v / total).astype(np.float32) for k, v in weights.items()}

    # Build rich, biome-appropriate elevation
    inner = np.clip(1.0 - d_pair, 0.0, 1.0)
    rise = mi.smoothstep(0.0, 0.55, inner)
    roll = lambda w_m, a, k: a * (mi.fbm(x, y, w_m, 4, SEED + 30 + k) - 0.5) * 2  # noqa: E731

    h_town = 8.0 + 38.0 * rise * mi.fbm(x, y, 2000, 3, SEED + 40) + roll(700, 12, 1)
    h_meadow = 18.0 + 70.0 * rise * mi.fbm(x, y, 2200, 3, SEED + 41) + roll(800, 18, 2)
    h_forest = (
        28.0
        + 175.0 * rise * (0.35 + mi.fbm(x, y, 2400, 4, SEED + 42))
        + roll(850, 28, 3)
        + roll(380, 9, 4)
    )
    h_heath = (
        32.0
        + 90.0 * mi.smoothstep(0.0, 0.38, inner)
        + 36.0 * mi.fbm(x, y, 1600, 4, SEED + 43)
        + roll(750, 12, 5)
        + 10.0 * mi.ridged(x, y, 320, 3, SEED + 44) * rise
    )
    # Vael peak + ridges (scaled to compact northern massif)
    v_peak = np.exp(-(((x + 3900.0) / 1950.0) ** 2 + ((y + 4900.0) / 1700.0) ** 2))
    v_ridges = mi.ridged(x, y, 1450, 5, SEED + 45)
    h_mountain = (
        45.0
        + 145.0 * rise
        + (PEAK_VAEL - 150.0) * v_peak * (0.65 + 0.35 * v_ridges)
        + 165.0 * rise * v_ridges * (1.0 - v_peak)
        + roll(750, 18, 6)
    )
    # Frostholm peak + glacial ridges
    f_peak = np.exp(-(((x - 3500.0) / 2000.0) ** 2 + ((y + 5100.0) / 1700.0) ** 2))
    f_ridges = mi.ridged(x, y, 1500, 4, SEED + 46)
    h_snow = (
        38.0
        + 130.0 * rise
        + (PEAK_FROST - 120.0) * f_peak * (0.68 + 0.32 * f_ridges)
        + 125.0 * rise * f_ridges * (1.0 - f_peak)
        + roll(700, 16, 7)
    )

    h = (
        weights["town"] * h_town
        + weights["meadow"] * h_meadow
        + weights["forest"] * h_forest
        + weights["heath"] * h_heath
        + weights["mountain"] * h_mountain
        + weights["snow"] * h_snow
    )

    # Cliffs on Moor, Vael, Frostholm, and Big Sur southern headland; gentle beaches elsewhere
    cliffy = np.clip(weights["heath"] + weights["mountain"] + weights["snow"], 0.0, 1.0)
    cliff = np.clip(cliffy * (0.55 + 0.85 * (mi.fbm(x, y, 1400, 3, SEED + 61) - 0.5)), 0.0, 1.0)
    fall = 680.0 + (115.0 - 680.0) * cliff
    beach = 2.5 + 1.5 * mi.fbm(x, y, 400, 2, SEED + 62)
    h = beach + (np.maximum(h, 4.0) - beach) * mi.smoothstep(0.0, 1.0, inland / fall)

    # Big Sur coastal cliffs on both the SW peninsula and the SE bluffs away from Harbour Bay
    away_harb = mi.smoothstep(TOWN_REACH * 0.80, TOWN_REACH * 1.20, np.hypot(x - bx, y - by))
    bigsur_cliff = (~is_north) & land & (y > 900.0) & ((x < -1100.0) | (x > 1600.0))
    sea_cliff = bigsur_cliff.astype(np.float32) * away_harb
    run, low, high = SEA_CLIFF
    top = low + (high - low) * mi.fbm(x, y, 900, 2, SEED + 64)
    shaped = top * mi.smoothstep(0, run, inland) ** 0.6 + CLIFF_TILT * np.maximum(inland - run, 0)
    h = h + (shaped - h) * sea_cliff * mi.smoothstep(850, 350, inland)
    cliff = np.maximum(cliff, sea_cliff)

    # Hydraulic erosion (strongest on alpine massif & moor, gentle around Harbour)
    bite_w = (
        0.30 * weights["town"]
        + 0.45 * weights["meadow"]
        + 0.60 * weights["forest"]
        + 0.72 * weights["heath"]
        + 1.00 * weights["mountain"]
        + 0.85 * weights["snow"]
    )
    k = bite_w * mi.smoothstep(TOWN_REACH * 0.5, TOWN_REACH, np.hypot(x - bx, y - by)) ** 0.5
    k = k * land * mi.smoothstep(150, 700, inland)
    h = np.where(land, np.maximum(erode(h, k), 2.5), h)

    sea = -1.0 - 30.0 * mi.smoothstep(0, 1500, offshore)
    h = np.where(land, h, sea).astype(np.float32)

    # Region index for landmarks (0 Harbour, 1 Greenwood, 2 Vael, 3 Moor, 4 Frostholm)
    which = np.full(h.shape, -1, dtype=np.int8)
    b_idx = np.argmax(
        np.stack(
            [
                weights["town"] + weights["meadow"],
                weights["forest"],
                weights["mountain"],
                weights["heath"],
                weights["snow"],
            ]
        ),
        axis=0,
    )
    which = np.where(land, b_idx, -1).astype(np.int8)
    return h, land, which, weights, cliff, inland


def erode(h, strength, seed=SEED + 77, drops=1_600_000, batch=200_000, steps=48):
    rng = np.random.default_rng(seed)
    g = (h / SPACING).astype(np.float64)
    k = strength.astype(np.float64)
    n = g.shape[0]
    inertia, capacity, min_slope = 0.05, 6.0, 0.004
    deposit, cut, evaporate, gravity = 0.3, 0.35, 0.02, 4.0
    w = k.ravel() / (k.sum() + 1e-12)
    for _ in range(drops // batch):
        cell = rng.choice(n * n, batch, p=w)
        px = (cell % n + rng.random(batch)).clip(0, n - 2.001)
        py = (cell // n + rng.random(batch)).clip(0, n - 2.001)
        dx, dy = np.zeros(batch), np.zeros(batch)
        speed, water, load = np.ones(batch), np.ones(batch), np.zeros(batch)
        alive = np.ones(batch, bool)
        for _ in range(steps):
            ix, iy = px.astype(np.int64), py.astype(np.int64)
            fx, fy = px - ix, py - iy
            i00 = iy * n + ix
            flat = g.ravel()
            h00, h10, h01, h11 = flat[i00], flat[i00 + 1], flat[i00 + n], flat[i00 + n + 1]
            gx = (h10 - h00) * (1 - fy) + (h11 - h01) * fy
            gy = (h01 - h00) * (1 - fx) + (h11 - h10) * fx
            here = h00 * (1 - fx) * (1 - fy) + h10 * fx * (1 - fy) + h01 * (1 - fx) * fy
            here = here + h11 * fx * fy
            dx = dx * inertia - gx * (1 - inertia)
            dy = dy * inertia - gy * (1 - inertia)
            norm = np.hypot(dx, dy)
            alive &= norm > 1e-9
            dx, dy = dx / np.maximum(norm, 1e-9), dy / np.maximum(norm, 1e-9)
            nx, ny = px + dx, py + dy
            alive &= (nx >= 0) & (nx < n - 2.001) & (ny >= 0) & (ny < n - 2.001)
            nx, ny = nx.clip(0, n - 2.001), ny.clip(0, n - 2.001)
            jx, jy = nx.astype(np.int64), ny.astype(np.int64)
            gx2, gy2 = nx - jx, ny - jy
            j00 = jy * n + jx
            there = (
                flat[j00] * (1 - gx2) * (1 - gy2)
                + flat[j00 + 1] * gx2 * (1 - gy2)
                + flat[j00 + n] * (1 - gx2) * gy2
                + flat[j00 + n + 1] * gx2 * gy2
            )
            dh = there - here
            cap = np.maximum(-dh, min_slope) * speed * water * capacity
            kk = k.ravel()[i00]
            drop = np.where(dh > 0, np.minimum(dh, load), (load - cap) * deposit)
            drop = np.where((load > cap) | (dh > 0), drop, 0.0)
            take = np.where((load <= cap) & (dh <= 0), np.minimum((cap - load) * cut * kk, -dh), 0)
            change = np.clip(drop - take, -0.25, 0.25) * alive
            load = load - change
            corners = (i00, i00 + 1, i00 + n, i00 + n + 1)
            shares = ((1 - fx) * (1 - fy), fx * (1 - fy), (1 - fx) * fy, fx * fy)
            for c, s in zip(corners, shares, strict=True):
                np.add.at(flat, c, change * s)
            speed = np.sqrt(np.clip(speed * speed - dh * gravity, 0.0, 16.0))
            water = water * (1 - evaporate)
            px, py = nx, ny
            if not alive.any():
                break
    out = ndimage.gaussian_filter(g, 0.6) * SPACING
    moved = out - h
    print(f"erosion: cut {-moved.min():.0f} m, filled {moved.max():.0f} m at most", flush=True)
    return h + moved * (strength > 0)


# --- Road Graph (18 Junctions, 26 Intersecting Edges) ----------------------

RAW_NODES = {
    # Harbour City & 606 Urban Mini-Loop
    # The lakefront's three sit on the bay's shore (SHORE_NODES); J606_N sits where the two
    # raised legs meet near square, so the city's grid crosses both at about 90 degrees.
    "QUAY": (200.0, 3606.0),
    "URB_W": (-1650.0, 4200.0),
    "URB_E": (1950.0, 3760.0),
    "J606_N": (200.0, 2300.0),
    "LOOP": (200.0, 2950.0),
    "NOB_HILL": (-2300.0, 3450.0),
    # Big Sur & Greenwood (Mainland West) — BIGSUR pushed right onto the outer southern cape
    "BIGSUR": (-4450.0, 6250.0),
    "GW_W": (-8400.0, 2250.0),
    "GW_C": (-4300.0, 1550.0),
    "GW_N": (-3600.0, -450.0),
    # The Moor (Mainland East) — MOOR_S hugs the outer southeast Big Sur cliff coast
    "MOOR_S": (5400.0, 3650.0),
    "MOOR_E": (8450.0, 550.0),
    "MOOR_C": (4400.0, 1050.0),
    "MOOR_N": (3900.0, -1050.0),
    # Northern Alpine Massif (compact ~25% smaller for balanced 35-45 min climbing loops!)
    "VAEL_S": (-2750.0, -3050.0),
    "VAEL_W": (-5800.0, -4750.0),
    "PASS": (-150.0, -4950.0),
    "FJORD_N": (-50.0, -6650.0),
    "FROST_S": (3050.0, -3550.0),
    "FROST_VAL": (3450.0, -4550.0),
    # Leave room for the gorge to climb to the PASS-FROST_E road, 240 m above the bend.
    "FROST_BAY": (4140.0, -4550.0),
    "FROST_E": (5900.0, -4900.0),
}

# Edges: (node_a, node_b, kind, bow_m) — 100% planar road graph (every crossing is a real junction!)
GRAPH_EDGES = [
    # 606 & Harbour Urban Mini-Loop + Downtown Avenue Spine + Harbor Heights Urban Climb
    ("QUAY", "URB_W", "lakefront", 0.0),
    ("URB_W", "J606_N", "elevated", -40.0),
    ("J606_N", "URB_E", "elevated", -40.0),
    ("URB_E", "QUAY", "lakefront", 0.0),
    ("QUAY", "LOOP", "land", 0.0),
    ("LOOP", "J606_N", "land", 0.0),
    ("URB_W", "NOB_HILL", "land", -220.0),
    ("NOB_HILL", "J606_N", "land", 0.0),
    # Mainland Central Spine & Cross-Connectors (planar: no crossing edges!)
    ("J606_N", "GW_C", "land", 180.0),
    ("J606_N", "MOOR_C", "land", -180.0),
    ("GW_C", "MOOR_C", "land", -520.0),
    # Big Sur Coast & Greenwood Forest Figure-8 (wider outward coastal bow hugs the cliffs)
    ("URB_W", "BIGSUR", "coast", -950.0),
    ("BIGSUR", "GW_W", "coast", -1350.0),
    ("GW_W", "GW_N", "coast", -1650.0),
    ("GW_N", "GW_C", "land", 260.0),
    ("GW_C", "GW_W", "land", 320.0),
    ("GW_C", "BIGSUR", "land", -320.0),
    # The Moor Plateau & Eastern Big Sur Sea Cliffs
    ("URB_E", "MOOR_S", "coast", 850.0),
    ("MOOR_S", "MOOR_E", "coast", 1150.0),
    ("MOOR_E", "MOOR_N", "land", 700.0),
    ("MOOR_N", "MOOR_C", "land", -950.0),
    ("MOOR_C", "MOOR_E", "land", -340.0),
    ("MOOR_C", "MOOR_S", "land", 280.0),
    # Two Hero Bridges across the Sound (Mainland <-> Alpine Massif)
    ("GW_N", "VAEL_S", "bridge", 0.0),
    ("MOOR_N", "FROST_S", "bridge", 0.0),
    # Combined Vael + Frostholm Alpine Massif (compact bows for punchy alpine loops)
    ("VAEL_S", "VAEL_W", "land", -540.0),
    ("VAEL_W", "FJORD_N", "land", -680.0),
    ("FJORD_N", "FROST_E", "land", -650.0),
    ("FROST_E", "FROST_S", "land", -540.0),
    # Clean, non-overlapping ~3.5 km Frostholm crit circuit off FROST_S (NW of FROST_E->FROST_S)
    ("FROST_S", "FROST_VAL", "land", 0.0),
    ("FROST_VAL", "FROST_BAY", "land", 0.0),
    # Swing east of the valley approach rather than crossing it near the bridgehead.
    ("FROST_BAY", "FROST_S", "land", -260.0),
    ("VAEL_S", "PASS", "land", 300.0),
    ("PASS", "FROST_S", "land", 300.0),
    ("VAEL_W", "PASS", "land", -260.0),
    ("PASS", "FROST_E", "land", -260.0),
    ("PASS", "FJORD_N", "land", 200.0),
]

# Diverse routes built from the intersecting road graph!
# Note: "tour" MUST be first and traverse both hero bridges so make_features.py builds them.
GRAPH_ROUTES = [
    (
        "tour",
        "The Grand Tour",
        "Every region across both landmasses: Harbor, the cliff coast, Greenwood, Vael, Frostholm "
        "and the Moor.",
        ("Harbor Isle", "Greenwood", "Vael", "Frostholm", "The Moor"),
        [
            "QUAY",
            "URB_W",
            "BIGSUR",
            "GW_W",
            "GW_N",
            "VAEL_S",
            "VAEL_W",
            "PASS",
            "FJORD_N",
            "FROST_E",
            "FROST_S",
            "MOOR_N",
            "MOOR_E",
            "MOOR_S",
            "URB_E",
            "QUAY",
        ],
    ),
    (
        "urban_606",
        "Harbor & Viaduct Loop",
        "Quay to West Lakefront, across the elevated 606 Viaduct, and back along East Lakefront.",
        ("Harbor Isle",),
        ["QUAY", "URB_W", "J606_N", "URB_E", "QUAY"],
    ),
    (
        "greenwood_fig8",
        "Greenwood Forest Loop",
        "Deep forest rollers and valley intersections on the western mainland.",
        ("Greenwood",),
        ["GW_C", "BIGSUR", "GW_W", "GW_N", "GW_C"],
    ),
    (
        "moor_cliffs",
        "Moor & Sea Cliffs",
        "From East Bridgehead across the Moor plateau to South Moor and East Moor Sea Cliffs.",
        ("The Moor",),
        ["MOOR_N", "MOOR_C", "MOOR_S", "MOOR_E", "MOOR_N"],
    ),
    (
        "mainland_classic",
        "Mainland Classic",
        "Downtown, Harbor Heights, Big Sur coast, Greenwood, and the Moor in one land loop.",
        ("Harbor Isle", "Greenwood", "The Moor"),
        [
            "QUAY",
            "LOOP",
            "J606_N",
            "NOB_HILL",
            "URB_W",
            "BIGSUR",
            "GW_W",
            "GW_C",
            "MOOR_C",
            "MOOR_E",
            "MOOR_S",
            "URB_E",
            "QUAY",
        ],
    ),
    (
        "alpine_pass",
        "Vael & Frostholm Pass",
        "Downtown to Vael over the High Pass, across Frostholm, and home via East Bridge.",
        ("Harbor Isle", "Greenwood", "Vael", "Frostholm", "The Moor"),
        [
            "QUAY",
            "LOOP",
            "J606_N",
            "GW_C",
            "GW_N",
            "VAEL_S",
            "PASS",
            "FROST_E",
            "FROST_S",
            "MOOR_N",
            "MOOR_C",
            "J606_N",
            "URB_E",
            "QUAY",
        ],
    ),
    (
        "vael_high",
        "Vael Alpine Loop",
        "Granite climbs, pine valleys, and the High Pass under Vael's 1,100 m summit.",
        ("Vael",),
        ["VAEL_S", "VAEL_W", "FJORD_N", "PASS", "VAEL_S"],
    ),
    (
        "frost_round",
        "Frostholm Snow Loop",
        "Plowed winter passes and glacial fjords across Frostholm's alpine circuit.",
        ("Frostholm",),
        ["FROST_S", "PASS", "FJORD_N", "FROST_E", "FROST_S"],
    ),
]


def even(xy, closed, step=STEP):
    loop = np.vstack([xy, xy[:1]]) if closed else xy
    seg = np.linalg.norm(np.diff(loop, axis=0), axis=1)
    at = np.concatenate([[0], np.cumsum(seg)])
    return np.stack([np.interp(np.arange(0, at[-1], step), at, loop[:, k]) for k in (0, 1)], 1)


def radii(xy):
    k = int(30 / STEP)
    r = np.full(len(xy), 1e6)
    if len(xy) <= 2 * k:
        return r
    p0, p1, p2 = xy[: -2 * k], xy[k:-k], xy[2 * k :]
    u, v = p1 - p0, p2 - p1
    cross = np.abs(u[:, 0] * v[:, 1] - u[:, 1] * v[:, 0])
    sides = (
        np.linalg.norm(p1 - p0, axis=1)
        * np.linalg.norm(p2 - p1, axis=1)
        * np.linalg.norm(p2 - p0, axis=1)
    )
    r[k:-k] = sides / np.maximum(2 * cross, 1e-9)
    r[:k], r[-k:] = r[k], r[-k - 1]
    return r


def relax(xy, least=60.0, rounds=180):
    xy = xy.copy()
    for _ in range(rounds):
        r = radii(xy)
        bad = np.flatnonzero(r < least)
        bad = bad[(bad > 2) & (bad < len(xy) - 3)]
        if not len(bad):
            break
        for k in (-3, -2, -1, 0, 1, 2, 3):
            i = np.clip(bad + k, 1, len(xy) - 2)
            xy[i] += 0.5 * ((xy[i - 1] + xy[i + 1]) / 2 - xy[i])
    return xy


def snap_node_onshore(pt, inland, margin=180.0):
    """Nudge a junction node inward along inland's gradient until safely on dry land."""
    p = np.array(pt, dtype=np.float64)
    gy, gx = np.gradient(inland, SPACING)
    for _ in range(80):
        val = float(sample(inland, p[None])[0])
        if val >= margin:
            break
        g = np.array([float(sample(gx, p[None])[0]), float(sample(gy, p[None])[0])])
        norm = np.linalg.norm(g)
        if norm < 1e-6:
            break
        p = p + (g / norm) * 60.0
    return p


def snap_node_shore(pt, land, target):
    """Move a node across the shore along the signed distance (in land minus out to sea) until
    it stands `target` m inland."""
    p = np.array(pt, dtype=np.float64)
    signed = (
        ndimage.distance_transform_edt(land) - ndimage.distance_transform_edt(~land)
    ) * SPACING
    gy, gx = np.gradient(ndimage.gaussian_filter(signed, 2.0), SPACING)
    for _ in range(200):
        miss = float(sample(signed, p[None])[0]) - target
        if abs(miss) < 2.0:
            break
        g = np.array([float(sample(gx, p[None])[0]), float(sample(gy, p[None])[0])])
        g /= np.linalg.norm(g) + 1e-9
        p = p - g * np.clip(miss, -40.0, 40.0) * 0.7
    return p


def lift_profile(xy, kind, a, b):
    """Metres over the ground along an edge from node a to b: DECK along an elevated edge, eased
    to 0 over RAMP at a grounded end; for any other edge, DECK at a LIFTED end eased to 0."""
    s = np.concatenate([[0.0], np.cumsum(np.linalg.norm(np.diff(xy, axis=0), axis=1))])
    from_a, from_b = s, s[-1] - s
    if kind == "elevated":
        up = np.ones(len(xy))
        if a not in LIFTED:
            up = np.minimum(up, mi.smoothstep(0.0, RAMP, from_a))
        if b not in LIFTED:
            up = np.minimum(up, mi.smoothstep(0.0, RAMP, from_b))
    else:
        up = np.zeros(len(xy))
        if a in LIFTED:
            up = np.maximum(up, mi.smoothstep(RAMP, 0.0, from_a))
        if b in LIFTED:
            up = np.maximum(up, mi.smoothstep(RAMP, 0.0, from_b))
    return DECK * up


def spans(mask):
    """[(first, last)] index runs where `mask` holds."""
    edges = np.flatnonzero(np.diff(np.r_[False, mask, False].astype(np.int8)))
    return [(int(a), int(b) - 1) for a, b in zip(edges[::2], edges[1::2], strict=True)]


def graded_line(p0, p1, h, inland, grade, margin):
    """The cheapest line from p0 to p1 over the terrain that keeps near `grade`: a shortest path
    on the height grid (16 neighbours) where every step pays its length, and steeper steps pay
    sharply more, so a climb too steep for a straight road finds its own switchbacks. Searched
    within `margin` m of the two ends' box, on land at least 120 m from the sea."""
    from scipy.sparse import coo_matrix
    from scipy.sparse.csgraph import dijkstra

    soft = ndimage.gaussian_filter(h, 30 / SPACING)
    c0 = np.floor((np.minimum(p0, p1) - margin) / SPACING + (RES - 1) / 2).astype(int)
    c1 = np.ceil((np.maximum(p0, p1) + margin) / SPACING + (RES - 1) / 2).astype(int)
    c0, c1 = np.clip(c0, 0, RES - 1), np.clip(c1, 0, RES - 1)
    z = soft[c0[1] : c1[1] + 1, c0[0] : c1[0] + 1]
    ok = inland[c0[1] : c1[1] + 1, c0[0] : c1[0] + 1] > 120.0
    rows, cols = z.shape
    idx = np.arange(rows * cols).reshape(rows, cols)
    src, dst, w = [], [], []
    moves = [(1, 0), (0, 1), (1, 1), (1, -1), (2, 1), (1, 2), (2, -1), (1, -2)]
    for dy, dx in moves:
        ya, yb = max(0, -dy), rows - max(0, dy)
        xa, xb = max(0, -dx), cols - max(0, dx)
        a = idx[ya:yb, xa:xb]
        bb = idx[ya + dy : yb + dy, xa + dx : xb + dx]
        run = math.hypot(dx, dy) * SPACING
        rise = np.abs(z[ya + dy : yb + dy, xa + dx : xb + dx] - z[ya:yb, xa:xb])
        over = np.clip(rise / run - grade, 0.0, None)
        cost = run * (1.0 + (over * 200.0) ** 2)
        wet = ~(ok[ya:yb, xa:xb] & ok[ya + dy : yb + dy, xa + dx : xb + dx])
        cost = np.where(wet, run * 1e4, cost)
        src += [a.ravel(), bb.ravel()]
        dst += [bb.ravel(), a.ravel()]
        w += [cost.ravel(), cost.ravel()]
    graph = coo_matrix(
        (np.concatenate(w), (np.concatenate(src), np.concatenate(dst))),
        shape=(rows * cols, rows * cols),
    ).tocsr()

    def cell(p):
        cc = np.round(p / SPACING + (RES - 1) / 2).astype(int) - c0
        return int(idx[np.clip(cc[1], 0, rows - 1), np.clip(cc[0], 0, cols - 1)])

    start, goal = cell(p0), cell(p1)
    _, prev = dijkstra(graph, indices=start, return_predecessors=True)
    path = [goal]
    while path[-1] != start and prev[path[-1]] >= 0:
        path.append(int(prev[path[-1]]))
    path = np.array(path[::-1])
    yy, xx = np.divmod(path, cols)
    xy = np.stack([xx + c0[0], yy + c0[1]], 1).astype(np.float64)
    xy = (xy - (RES - 1) / 2) * SPACING
    return np.vstack([p0, xy[1:-1], p1])


def bend(xy, bends):
    """xy (10 m apart, ends kept) with HARBOUR_BENDS' swells: sin^2 along from..to."""
    if not bends:
        return xy
    s = np.r_[0.0, np.cumsum(np.hypot(*np.diff(xy, axis=0).T))]
    off = np.zeros(len(xy))
    for a, b, side in bends:
        u = np.clip((s - a) / (b - a), 0.0, 1.0)
        off += side * np.sin(math.pi * u) ** 2
    t = np.gradient(xy, axis=0)
    t /= np.linalg.norm(t, axis=1, keepdims=True) + 1e-9
    # Normals smoothed, so a wiggle already in the line isn't magnified out on the swell.
    t = ndimage.gaussian_filter1d(t, 80.0 / STEP, axis=0, mode="nearest")
    t /= np.linalg.norm(t, axis=1, keepdims=True) + 1e-9
    out = even(xy + np.stack([-t[:, 1], t[:, 0]], axis=1) * off[:, None], False)
    out[0], out[-1] = xy[0], xy[-1]
    return out


def build_edge_xy(
    p0, p1, kind, bow, h, land, inland, seed_i, shore=(False, False), switchback=None, bends=()
):
    """Builds a smooth, terrain-contoured road polyline from p0 to p1 (10 m spacing)."""
    d = p1 - p0
    length = float(np.linalg.norm(d))
    u = d / max(length, 1.0)
    n = np.array([-u[1], u[0]])
    if kind == "bridge":
        # Straight hero bridge across the strait, detecting exact shore-to-shore water span
        k = max(int(length / STEP), 4)
        xy = p0 + d * (np.arange(0, k + 1) / k)[:, None]
        wet = sample(land.astype(np.float32), xy, order=0) < 0.5
        wet_idx = np.flatnonzero(wet)
        if len(wet_idx) >= 2:
            a = max(2, int(wet_idx[0]) - 4)
            b = min(len(xy) - 3, int(wet_idx[-1]) + 4)
            bridges = [(a, b)]
            shores = [xy[int(wet_idx[0])], xy[int(wet_idx[-1])]]
        else:
            bridges, shores = [], []
        return xy, bridges, shores

    # Bowed Catmull-Rom control spine so every edge arcs naturally across the land
    mid = (p0 + p1) * 0.5 + n * bow
    q1 = p0 * 0.75 + p1 * 0.25 + n * (bow * 0.65)
    q3 = p0 * 0.25 + p1 * 0.75 + n * (bow * 0.65)
    ctrl = [p0, q1, mid, q3, p1]
    if switchback:
        xy = graded_line(p0, p1, h, inland, *switchback)
        xy = relax(ndimage.gaussian_filter1d(xy, 4.0, axis=0, mode="nearest"), least=45.0)
        xy = even(np.vstack([p0, xy[1:-1], p1]), False)
        xy[0], xy[-1] = p0, p1
        return xy, [], []
    if kind == "elevated":
        # Off the lakefront square, as a T (the user, 30 Nov: "The transition from lakeview
        # trail to the overpass trail is incorrect"): the deck left URB_W and joined URB_E
        # running back along the lakefront, a 150-170 degree hairpin. A lead point DECK_LEAD m
        # inland of a shore node turns it away from the water first.
        lead = []
        for p, on_shore in zip((p0, p1), shore, strict=True):
            if on_shore:
                gy, gx = np.gradient(inland, SPACING)
                g = np.array([float(sample(gx, p[None])[0]), float(sample(gy, p[None])[0])])
                lead.append(p + g / (np.linalg.norm(g) + 1e-9) * DECK_LEAD)
            else:
                lead.append(None)
        ctrl = [p0] + ([lead[0]] if lead[0] is not None else []) + [q1, mid, q3]
        ctrl += ([lead[1]] if lead[1] is not None else []) + [p1]
    curve = mi.catmull([q / 1000.0 for q in ctrl], False, step=STEP)
    xy = even(np.vstack([p0, curve[1:-1], p1]), False)
    xy[0], xy[-1] = p0, p1

    # Add gentle organic road wander (faded smoothly to 0 at both junction nodes)
    if kind not in ("urban", "elevated", "lakefront"):
        s = np.arange(len(xy)) * STEP
        t = np.gradient(xy, axis=0)
        t /= np.linalg.norm(t, axis=1, keepdims=True) + 1e-9
        rng = np.random.default_rng(SEED + 200 + seed_i)
        off = sum(a * np.sin(2 * math.pi * s / w + rng.uniform(0, 6.28)) for w, a in WANDER)
        off = off * mi.smoothstep(0, 380.0, np.minimum(s, s[-1] - s))
        xy = xy + np.stack([-t[:, 1], t[:, 0]], axis=1) * off[:, None]
        xy = even(np.vstack([p0, xy[1:-1], p1]), False)
        xy[0], xy[-1] = p0, p1

    # For Big Sur & Greenwood "coast" edges, pull the road tightly to the cliff edge (~22 m inland)
    # so the coastal path genuinely hugs the actual coastline everywhere instead of cutting inland.
    if kind == "elevated":  # straight as the old rail line, so the city's streets cross it square
        xy = relax(xy, least=DECK_RADIUS, rounds=120)
        xy = even(np.vstack([p0, xy[1:-1], p1]), False)
        xy[0], xy[-1] = p0, p1
        return bend(xy, bends), [], []

    if kind in ("coast", "lakefront"):
        hug = LAKEFRONT_IN if kind == "lakefront" else 22.0
        # Signed (in land, minus out to sea), so a chord across a bay is pulled back ashore:
        # inland alone is flat at 0 on the water, and the lakefront ran on kept land (30 Nov).
        offshore = ndimage.distance_transform_edt(~land) * SPACING
        inland = inland - offshore
        gy_in, gx_in = np.gradient(inland, SPACING)
        for _ in range(64):
            s = np.arange(len(xy)) * STEP
            end_fade = mi.smoothstep(0.0, 140.0, np.minimum(s, s[-1] - s))
            miss = sample(inland, xy) - hug
            if kind == "lakefront":
                miss = np.where(miss > 0, np.maximum(miss - LAKEFRONT_SLACK, 0.0), miss)
            g_in = np.stack([sample(gx_in, xy), sample(gy_in, xy)], 1)
            g_in /= np.linalg.norm(g_in, axis=1, keepdims=True) + 1e-9
            step = np.clip(miss, -40.0, 40.0) * 0.50 * end_fade
            step = ndimage.gaussian_filter1d(step, 45.0 / STEP, mode="nearest")
            xy = xy - g_in * step[:, None]
            least = LAKEFRONT_RADIUS if kind == "lakefront" else 65.0
            if kind == "lakefront":  # the relax alone left 100 m wiggles below its radius
                soft_xy = ndimage.gaussian_filter1d(
                    xy, LAKEFRONT_SMOOTH / STEP, axis=0, mode="nearest"
                )
                xy = xy + (soft_xy - xy) * end_fade[:, None]
            xy = relax(xy, least=least, rounds=80)
            xy = even(np.vstack([p0, xy[1:-1], p1]), False)
            xy[0], xy[-1] = p0, p1
        return bend(xy, bends), [], []

    # Contour-fit toward natural terrain level while staying strictly onshore
    soft = ndimage.gaussian_filter(h, 22 / SPACING)
    level = ndimage.gaussian_filter(h, 45 / SPACING)
    margin = 45.0 if kind in ("coast", "urban") else 120.0
    ok = (land & (inland > margin)).astype(np.float32)
    c = CONTOUR
    offs = np.arange(-c["reach"], c["reach"] + 1, 8.0)
    for _ in range(c["rounds"] if kind != "urban" else 2):
        t = np.gradient(xy, axis=0)
        t /= np.linalg.norm(t, axis=1, keepdims=True) + 1e-9
        norm = np.stack([-t[:, 1], t[:, 0]], axis=1)
        z = mi.smooth(sample(level, xy), 35, False)
        cost = np.empty((len(offs), len(xy)))
        for j, o in enumerate(offs):
            q = xy + norm * o
            dry = sample(ok, q, order=0) > 0.5
            cost[j] = (
                (sample(soft, q) - z) ** 2 + (o * c["offset_cost"]) ** 2 + np.where(dry, 0, 1e6)
            )
        move = offs[np.argmin(cost, axis=0)]
        move = ndimage.gaussian_filter1d(move, c["smooth_m"] / STEP, mode="nearest")
        s = np.arange(len(xy)) * STEP
        move *= mi.smoothstep(0, c["hold"], np.minimum(s, s[-1] - s))
        dry = sample(ok, xy + norm * move[:, None], order=0) > 0.5
        move = ndimage.gaussian_filter1d(np.where(dry, move, 0.0), 40 / STEP, mode="nearest")
        move = np.clip(move, -radii(xy) / 3, radii(xy) / 3)
        moved = relax(xy + norm * move[:, None])
        xy = even(np.vstack([p0, moved[1:-1], p1]), False)
        xy[0], xy[-1] = p0, p1
    return xy, [], []


def heights(h, xy, bridges, ends, max_grade=0.090, lift=None):
    """The road's heights along xy. `lift` (m per point, or None): how far it rides over the
    ground there (the raised trail and its ramps); those points are held, not graded."""
    soft = ndimage.gaussian_filter(h, 40 / SPACING)
    z = sample(soft, xy).astype(np.float64)
    if lift is not None and lift.any():
        # The deck follows the ground as the city grades it (make_world_level's CITY_SMOOTH),
        # so it stands about DECK over the streets that pass under it.
        ground = mi.smooth(sample(ndimage.gaussian_filter(h, 70 / SPACING), xy), 4, False)
        # Flatter (the user, 30 Nov): it climbed 25-28 m over 2.5 km on the ground's swells.
        # It rides a smoothed upper envelope of ground + lift, so it never drops under its
        # clearance, eased back to ground + lift down each ramp by the lift's share of DECK.
        top = ground + lift
        win = int(DECK_FLAT / STEP) | 1
        env = ndimage.maximum_filter1d(top, win, mode="nearest")
        env = ndimage.gaussian_filter1d(env, DECK_FLAT / 2 / STEP, mode="nearest")
        env = np.maximum(env, top)
        share = np.clip(lift / DECK, 0.0, 1.0)
        z = np.where(lift > 0, top + (env - top) * share, z)
    z[0], z[-1] = ends
    n = len(z)
    for a, b in bridges:
        za, zb = z[max(0, a - 1)], z[min(n - 1, b + 1)]
        t = np.linspace(0, 1, b - a + 1)
        arch = 4 * t * (1 - t) * min(14.0, (b - a) * STEP * 0.022)
        z[a : b + 1] = np.maximum(za + (zb - za) * t + arch, BRIDGE_CLEAR)
    z = mi.smooth(z, 6, False)
    z = np.maximum(z, 3.0)
    fixed = {0: ends[0] / STEP, n - 1: ends[1] / STEP}
    for a, b in bridges:
        for i in range(a, b + 1, 5):
            fixed[i] = z[i] / STEP
        fixed[b] = z[b] / STEP
    if lift is not None:
        # Only the full deck is held: its ramps are left to grade_fit, which keeps them to
        # max_grade (they climbed 8-11% up the shore's hill behind the lakefront nodes).
        # Not within RAMP_HOLD of a grounded end either: behind the lakefront nodes the hill
        # rises 12 m in 150 m, and a held deck there dropped 26 m in 200 m (30 Nov).
        s = np.arange(n) * STEP
        hold = lift > DECK * 0.95
        if lift[0] <= 0:
            hold &= s >= RAMP_HOLD
        if lift[-1] <= 0:
            hold &= s[-1] - s >= RAMP_HOLD
        for i in np.flatnonzero(hold)[::3]:
            fixed[int(i)] = z[i] / STEP
    z = mi.grade_fit(z / STEP, fixed, False, max_grade=max_grade) * STEP
    # grade_fit eases the fixed heights in one after another, so the deck's held points pulled
    # its ends off their nodes (1.5 m over the lakefront's at URB_W and URB_E, 30 Nov): meet
    # them last, eased over END_EASE.
    s = np.arange(n) * STEP
    for i, v, far in ((0, ends[0], s), (n - 1, ends[1], s[-1] - s)):
        z = z + (v - z[i]) * mi.smoothstep(END_EASE, 0.0, far)
    return z


# Each region rides its own way (the user, 1 Dec QA notes): "Frostholm can be steep climbs, Vael
# is long modest climbs, the moor is rolling hills, greenwood is short choppy, coast are windying
# ... and the harbor is mostly flat". Measured before (v211's graph): the Moor and Greenwood rode
# as one or two long climbs a road (1.2-4.6 km), and Vael's first climb was 4.2 km at 9.5%.
# Per region: the grade grade_fit keeps to, the node-to-node cap, and swells added after it as
# (wavelength m, amplitude m); grade_fit's 510 m smoothing would flatten anything shorter.
FEEL = {
    "harbour": (0.090, 0.075, ()),
    "coast": (0.090, 0.075, ((1100.0, 3.5), (480.0, 1.2))),
    # Greenwood: short, punchy 350-500 m kickers hitting 7-10% with quick dips between them.
    "greenwood": (0.115, 0.075, ((360.0, 8.5), (190.0, 3.0))),
    # The Moor: lower, gentle 3-4.5% rolling plateau swells (clearly softer than Greenwood).
    "moor": (0.050, 0.055, ((1300.0, 3.8), (700.0, 1.5))),
    # Vael: long, sustained, steady 6-7.5% Alpine tempo cols.
    "vael": (0.075, 0.085, ()),
    # Frostholm: shorter, steeper 1.0-1.6 km @ 10-14% Nordic ramps separated by alpine shelves.
    "frostholm": (0.140, 0.125, ((1200.0, 16.0), (550.0, 5.0))),
    # Frostholm Valley: gentle low-elevation winter snow rollers (<= 3.5%) without the alpine pass.
    "frostholm_valley": (0.035, 0.035, ((1200.0, 3.5),)),
    # Harbor Heights: punchy San Francisco-style urban hill rollers overlooking the bay.
    "harbour_hill": (0.115, 0.110, ((450.0, 14.0),)),
}
NODE_REGION = {
    "QUAY": "harbour", "URB_W": "harbour", "URB_E": "harbour", "J606_N": "harbour",
    "LOOP": "harbour", "NOB_HILL": "harbour_hill",
    "BIGSUR": "coast",
    "GW_W": "greenwood", "GW_C": "greenwood", "GW_N": "greenwood",
    "MOOR_S": "moor", "MOOR_E": "moor", "MOOR_C": "moor", "MOOR_N": "moor",
    "VAEL_S": "vael", "VAEL_W": "vael", "PASS": "vael",
    "FJORD_N": "frostholm", "FROST_S": "frostholm", "FROST_E": "frostholm",
    "FROST_VAL": "frostholm_valley", "FROST_BAY": "frostholm_valley",
}  # fmt: skip
# Vael's long modest climbs (the user, 1 Dec): VAEL_S -> VAEL_W climbed 399 m in 4.2 km (9.5%) on
# a bowed line. graded_line searches the terrain for a line near (grade), within (margin m) of
# its ends; offline it rides 5.5 km at 7.7% (8.3% at most), a traverse ending in a hairpin.
SWITCHBACKS = {
    ("VAEL_S", "VAEL_W"): (0.055, 1200.0),
    ("VAEL_W", "FJORD_N"): (0.062, 1200.0),
}
FEEL_EASE = 300.0  # m: the swells fade to nothing at each node, bridge and raised deck


def edge_regions(a, b, kind):
    """The regions at an edge's two ends. The cliff roads ride as the Coast all the way, except
    the Moor's own sea cliffs."""
    ra, rb = NODE_REGION.get(a, "harbour"), NODE_REGION.get(b, "harbour")
    if "frostholm_valley" in (ra, rb):
        return "frostholm_valley", "frostholm_valley"
    if kind == "coast" and "moor" not in (ra, rb):
        return "coast", "coast"
    if kind == "coast" and ra == "harbour":
        return "coast", rb
    return ra, rb


def region_feel(z, bridges, lift, regions, seed):
    """Adds each region's swells to graded heights, blended from one end's region to the other's,
    faded out near nodes, bridges and the deck, and scaled down wherever the road already climbs
    so no metre passes the steeper end's FEEL grade."""
    n = len(z)
    s = np.arange(n) * STEP
    t = s / max(s[-1], 1.0)
    rng = np.random.default_rng(seed)
    swell = np.zeros(n)
    for share, region in ((1.0 - t, regions[0]), (t, regions[1])):
        for wave, amp in FEEL[region][2]:
            # Irregular, not a sine: the wavelength wanders +-25% along the road.
            wander = 1 + 0.25 * np.sin(s / wave * 0.7 + rng.uniform(0, 6.3))
            phase = np.cumsum(2 * np.pi * STEP / (wave * wander))
            swell += share * amp * np.sin(phase + rng.uniform(0, 2 * np.pi))
    if not swell.any():
        return z
    keep = mi.smoothstep(0.0, FEEL_EASE, np.minimum(s, s[-1] - s))
    calm = np.zeros(n, bool)
    for lo, hi in bridges:
        calm[lo : hi + 1] = True
    if lift is not None:
        calm |= lift > 0
    if calm.any():
        far = ndimage.distance_transform_edt(~calm) * STEP
        keep = keep * mi.smoothstep(0.0, FEEL_EASE, far)
    cap = max(FEEL[regions[0]][0], FEEL[regions[1]][0]) - 0.01
    base = np.abs(np.gradient(z, STEP))
    room = np.clip(cap - base, 0.0, None)
    need = np.abs(np.gradient(swell, STEP)) + 1e-6
    scale = ndimage.minimum_filter1d(np.clip(room / need, 0.0, 1.0), int(400 / STEP) | 1)
    scale = mi.smooth(scale, int(150 / STEP), False)
    return z + swell * keep * scale


def landings(h, land, shores):
    x, y = grid()
    for p in shores:
        d = np.hypot(x - p[0], y - p[1])
        low = 6.5 + 0.045 * np.maximum(d - 150, 0)
        w = mi.smoothstep(2600, 900, d) * land
        h = np.where(w > 0, h + (np.minimum(h, low) - h) * w, h)
    return h.astype(np.float32)


def keep_land(land, edges):
    mark = np.zeros_like(land)
    for xy, bridges in edges:
        on = np.ones(len(xy), bool)
        for a, b in bridges:
            on[a : b + 1] = False
        rc = np.round(xy[on][:, ::-1] / SPACING + (RES - 1) / 2).astype(int)
        wet = ~land[rc[:, 0], rc[:, 1]]
        mark[rc[wet, 0], rc[wet, 1]] = True
    near = ndimage.binary_dilation(mark, iterations=int(65 / SPACING))
    added = near & ~land
    print(f"land kept under the road: {added.sum()} samples added", flush=True)
    return added


def assemble_route(node_seq, edge_map, elevated=None):
    """Stitches a closed sequence of graph nodes into a smooth route with rounded junctions.
    Returns (xyz, bridges, raised): the index spans on bridges and on the raised trail."""
    pieces, bridges, raised, turns, total = [], [], [], [], 0
    elevated = elevated or {}
    for a, b in itertools.pairwise(node_seq):
        if (a, b) in edge_map:
            xyz, br = edge_map[(a, b)]
            el = elevated.get((a, b), [])
        else:
            xyz_r, br_r = edge_map[(b, a)]
            xyz = xyz_r[::-1]
            n = len(xyz)
            br = [(n - 1 - hi, n - 1 - lo) for lo, hi in reversed(br_r)]
            el = [(n - 1 - hi, n - 1 - lo) for lo, hi in reversed(elevated.get((b, a), []))]
        seg = xyz[:-1]
        if total > 0:
            turns.append(total)
        bridges += [(lo + total, hi + total) for lo, hi in br]
        raised += [(lo + total, min(hi, len(seg) - 1) + total) for lo, hi in el]
        pieces.append(seg)
        total += len(seg)
    xyz = np.vstack(pieces)
    m = int(CORNER / STEP)
    n = len(xyz)
    for k in [*turns, 0]:
        idx = [(k + o) % n for o in range(-m, m + 1)]
        p0, p1, p2 = xyz[idx[0]], xyz[k % n], xyz[idx[-1]]
        t = np.linspace(0, 1, 2 * m + 1)[:, None]
        curve = (1 - t) ** 2 * p0 + 2 * t * (1 - t) * p1 + t**2 * p2
        for j, i in enumerate(idx):
            xyz[i] = curve[j]
    return xyz, bridges, raised


def profile_stats(xy, z):
    seg = np.linalg.norm(np.diff(np.vstack([xy, xy[:1]]), axis=0), axis=1)
    dz = np.diff(np.concatenate([z, z[:1]]))
    grade = ndimage.uniform_filter1d(dz / np.maximum(seg, 1e-6), 10, mode="wrap")
    return {
        "km": round(float(seg.sum()) / 1000, 1),
        "climb_m": round(float(np.clip(dz, 0, None).sum())),
        "top_m": round(float(z.max())),
        "steepest_100m": round(float(np.abs(grade).max()), 3),
        "over_3pct": round(float(np.mean(np.abs(grade) > 0.03)), 2),
    }


def landmarks(h, which):
    out = []
    for i, (name, centre, _, _, biome) in enumerate(ISLANDS):
        mine = np.where(which == i, h, -1e9)
        r, c = np.unravel_index(int(np.argmax(mine)), h.shape)
        top = [
            float((c - (RES - 1) / 2) * SPACING),
            float((r - (RES - 1) / 2) * SPACING),
            float(h[r, c]),
        ]
        out.append({"name": name, "biome": biome, "centre": list(_rot_pt(*centre)), "top": top})
    (bx, by), _ = HARBOUR_BAY
    hx, hy = _rot_pt(bx, by - 1400.0)
    return {"islands": out, "harbour": [round(hx, 1), round(hy, 1)]}


def preview(h, land, weights, edges, nodes):
    gy, gx = np.gradient(h, SPACING)
    shade = np.clip(0.75 + (gx + gy) * 0.7, 0.35, 1.25)
    col = sum(weights[b][..., None] * np.array(COLOURS[b], np.float32) for b in BIOMES)
    img = np.where(land[..., None], col * shade[..., None], np.array([26, 56, 94], np.float32))
    img = np.clip(img, 0, 255).astype(np.uint8)
    for xy, bridges in edges:
        rc = np.round(xy[:, ::-1] / SPACING + (RES - 1) / 2).astype(int)
        on_br = np.zeros(len(xy), bool)
        for a, b in bridges:
            on_br[a : b + 1] = True
        for (r, c), br in zip(rc, on_br, strict=True):
            img[max(r - 2, 0) : r + 3, max(c - 2, 0) : c + 3] = (
                (255, 200, 55) if br else (255, 255, 255)
            )
    # Mark intersections in warm coral so junctions read clearly on the preview map
    for pt in nodes.values():
        r = round(float(pt[1]) / SPACING + (RES - 1) / 2)
        c = round(float(pt[0]) / SPACING + (RES - 1) / 2)
        img[max(r - 5, 0) : r + 6, max(c - 5, 0) : c + 6] = (255, 105, 75)
    Image.fromarray(img).save(f"{OUT}/preview.png")
    Image.fromarray(img).resize((1024, 1024), Image.LANCZOS).save(
        f"{OUT}/preview_small.jpg", quality=90
    )


def open_greenwood_coast(h, land, which, edge_map):
    """Lower hills seaward (west/northwest) of Greenwood's coastal road (GW_W -> GW_N)
    into a gentle downward slope toward the ocean so riders get sweeping coastal views
    without altering the road's own elevation, junctions, Vael, or landward forest hills."""
    if ("GW_W", "GW_N") not in edge_map:
        return h
    xyz, _br = edge_map[("GW_W", "GW_N")]
    pts = xyz[:, :2]
    z_pts = xyz[:, 2]
    # Mainland-only mask (exclude Vael == 2 and Frostholm == 4)
    mainland = land & (which != 2) & (which != 4)
    x, y = grid()
    # Broad smooth search region around GW_W -> GW_N (no hard box edges)
    pmin = pts.min(axis=0) - 2400.0
    pmax = pts.max(axis=0) + 2400.0
    cand = mainland & (x >= pmin[0]) & (x <= pmax[0]) & (y >= pmin[1]) & (y <= pmax[1])
    rows, cols = np.nonzero(cand)
    if not len(rows):
        return h
    px = x[rows, cols]
    py = y[rows, cols]
    tree = cKDTree(pts)
    dist, idx = tree.query(np.column_stack([px, py]), workers=-1)

    # True seaward normal along GW_W -> GW_N: outward from Greenwood's interior centroid
    # (never flips inward on tight coastal bends, and fades cleanly at both ends).
    gw_inland = np.array([-3000.0, 4800.0])
    outward = pts - gw_inland[None, :]
    outward /= np.maximum(np.hypot(outward[:, 0], outward[:, 1])[:, None], 1e-6)
    vx = px - pts[idx, 0]
    vy = py - pts[idx, 1]
    signed_sea = vx * outward[idx, 0] + vy * outward[idx, 1]
    cos_sea = signed_sea / np.maximum(dist, 1.0)
    # Smoothly fade at both ends of the polyline and at outer distance so zero seams can form.
    end_w = mi.smoothstep(0.0, 30.0, np.minimum(idx, len(pts) - 1 - idx).astype(np.float32))
    dist_w = mi.smoothstep(2200.0, 1400.0, dist)
    w = mi.smoothstep(14.0, 55.0, signed_sea) * mi.smoothstep(0.15, 0.50, cos_sea) * end_w * dist_w

    cap = np.maximum(3.0, z_pts[idx] - 2.0 - 0.065 * np.maximum(signed_sea - 14.0, 0.0))
    cur = h[rows, cols]
    lowered = cur + (np.minimum(cur, cap) - cur) * w
    out = h.copy()
    out[rows, cols] = lowered
    changed = np.zeros_like(land, dtype=np.float32)
    changed[rows, cols] = w
    smooth_h = ndimage.gaussian_filter(out, 35.0 / SPACING)
    out = np.where(mainland, out + (smooth_h - out) * changed, h).astype(np.float32)
    dropped = float(np.max(cur - out[rows, cols]))
    print(f"greenwood coast opened: max hill lowered {dropped:.1f} m", flush=True)
    return out


STEM_GAP, STEM_MAX = 12.0, 80.0  # m: roads within STEM_GAP of each other this far out share a stem


def stem_split(xy_a, xy_b):
    """How far two polylines leaving one point run together (within STEM_GAP), and the last
    shared point on the first."""
    run, last = 0.0, xy_a[0]
    for i in range(1, len(xy_a)):
        near = xy_b[: min(len(xy_b), i * 3 + 50)]
        if np.min(np.linalg.norm(near - xy_a[i], axis=1)) > STEM_GAP:
            break
        run += float(np.linalg.norm(xy_a[i] - xy_a[i - 1]))
        last = xy_a[i]
    return run, last


def part_stems(nodes, raw_edges, build):
    """A node pushed onto a cape or a shore can leave two of its roads routed out to it along the
    same line, so riders ride out, turn on the spot and ride back over the same tarmac (BIGSUR's
    630 m and MOOR_S's 632 m, 4 Dec). Move such a node back to where its roads part, and route
    every road that meets it again. `build(a, b)` routes the edge (a, b) from `nodes`."""
    for _ in range(3):
        moved = False
        for k in nodes:
            legs = [
                (xy if a == k else xy[::-1])
                for (a, b), (xy, br) in raw_edges.items()
                if k in (a, b) and not br
            ]
            best = (0.0, None)
            for i in range(len(legs)):
                for j in range(i + 1, len(legs)):
                    run, at = stem_split(legs[i], legs[j])
                    best = max(best, (run, at), key=lambda r: r[0])
            if best[0] > STEM_MAX:
                print(f"stem at {k}: {best[0]:.0f} m shared, node moved to where they part")
                nodes[k] = np.asarray(best[1], dtype=np.float64)
                for a, b in [e for e in raw_edges if k in e]:
                    raw_edges[(a, b)] = build(a, b)
                moved = True
        if not moved:
            return


def main():
    os.makedirs(OUT, exist_ok=True)
    h, land, which, weights, _cliff, inland = terrain()
    print(f"terrain: {h.min():.0f}..{h.max():.0f} m, land {land.mean() * 100:.0f}%", flush=True)

    # Rotate all 18 junction nodes into the `//` world frame and snap safely onto dry land
    coastal_nodes = {"QUAY", "URB_W", "URB_E", "BIGSUR", "GW_W", "GW_N", "MOOR_S", "MOOR_E"}
    nodes = {
        k: snap_node_shore(_rot_pt(*pt), land, SHORE_NODES[k])
        if k in SHORE_NODES
        else snap_node_onshore(
            _rot_pt(*pt),
            inland,
            margin=75.0 if k in coastal_nodes else 220.0,
        )
        for k, pt in RAW_NODES.items()
    }

    # Build all 26 intersecting road edges
    raw_edges = {}
    kinds = {}
    shores_of = {}
    spec = {(a, b): (idx, kind, bow) for idx, (a, b, kind, bow) in enumerate(GRAPH_EDGES)}

    def build(a, b):
        idx, kind, bow = spec[(a, b)]
        on_shore = (a in SHORE_NODES, b in SHORE_NODES)
        xy, br, shores = build_edge_xy(
            nodes[a],
            nodes[b],
            kind,
            bow,
            h,
            land,
            inland,
            idx,
            on_shore,
            SWITCHBACKS.get((a, b)),
            HARBOUR_BENDS.get((a, b), ()),
        )
        shores_of[(a, b)] = shores
        return xy, br

    for a, b, kind, _bow in GRAPH_EDGES:
        raw_edges[(a, b)] = build(a, b)
        kinds[(a, b)] = kind
    part_stems(nodes, raw_edges, build)
    all_shores = [p for shores in shores_of.values() for p in shores]

    h = landings(h, land, all_shores)
    added = keep_land(land, list(raw_edges.values()))
    if added.any():
        h = np.where(added, np.maximum(h, 4.0), h)
        land = land | added

    # Sample smoothed node elevations once so every meeting edge shares exact XYZ at junctions,
    # then relax any over-steep node-to-node drop so grade_fit never has to dump excess climb
    # into a short ramp (Moor plateau stays <= ~10%, Vael/Frostholm alpine climbs <= ~13%).
    soft_h = ndimage.gaussian_filter(h, 40 / SPACING)
    node_z = {k: max(3.5, float(sample(soft_h, p[None])[0])) for k, p in nodes.items()}
    for k in LIFTED:
        node_z[k] += DECK
    for _ in range(16):
        for (a, b), (xy, br) in raw_edges.items():
            if br or a in LIFTED or b in LIFTED:
                continue
            edge_len = float(np.linalg.norm(np.diff(xy, axis=0), axis=1).sum())
            ra, rb = edge_regions(a, b, kinds[(a, b)])
            cap = max(FEEL[ra][1], FEEL[rb][1]) * edge_len
            if node_z[b] - node_z[a] > cap:
                node_z[b] = node_z[a] + cap
            elif node_z[a] - node_z[b] > cap:
                node_z[a] = node_z[b] + cap

    edge_map, elevated, lifts = {}, {}, {}
    for (a, b), (xy, br) in raw_edges.items():
        regions = edge_regions(a, b, kinds[(a, b)])
        lift = lift_profile(xy, kinds[(a, b)], a, b)
        grade = max(FEEL[regions[0]][0], FEEL[regions[1]][0])
        grade = DECK_GRADE if kinds[(a, b)] == "elevated" else grade
        z = heights(h, xy, br, (node_z[a], node_z[b]), max_grade=grade, lift=lift)
        if kinds[(a, b)] not in ("elevated", "lakefront"):
            z = region_feel(z, br, lift, regions, seed=len(edge_map) + 7)
        if lift.any():
            # What it actually stands over the ground: a ramp graded into the hill is road.
            ground = mi.smooth(sample(ndimage.gaussian_filter(h, 70 / SPACING), xy), 4, False)
            lift = np.where(lift > 0, np.clip(z - ground, 0.0, None), 0.0)
        edge_map[(a, b)] = (np.column_stack([xy, z]), br)
        elevated[(a, b)] = spans(lift > 0.3)
        lifts[(a, b)] = lift
        if elevated[(a, b)]:
            print(f"elevated {a}->{b}: {(lift > 0.3).sum() * STEP:.0f} m", flush=True)
        for k, (lo, hi) in enumerate(br):
            print(
                f"bridge {a}->{b} {k}: {(hi - lo) * STEP:.0f} m, "
                f"deck {z[lo : hi + 1].min():.1f}..{z[lo : hi + 1].max():.1f} m",
                flush=True,
            )

    routes, summary = [], []
    for key, title, blurb, region_names, seq in GRAPH_ROUTES:
        xyz, bridges, raised = assemble_route(seq, edge_map, elevated)
        stats = profile_stats(xyz[:, :2], xyz[:, 2])
        print(f"route {key:18s}: {stats}", flush=True)
        routes.append(
            {
                "key": key,
                "title": title,
                "blurb": blurb,
                "islands": list(region_names),
                "xyz": xyz.round(2).tolist(),
                "bridges": bridges,
                "elevated": raised,
            }
        )
        summary.append({"key": key, "title": title, **stats})

    h = open_greenwood_coast(h, land, which, edge_map)
    np.save(f"{OUT}/height.npy", h)
    np.savez_compressed(
        f"{OUT}/weights.npz", **{k: v.astype(np.float16) for k, v in weights.items()}
    )
    with open(f"{OUT}/roads.json", "w") as f:
        json.dump({"routes": routes}, f)
    # Export the 18-node / 30-edge road graph for the in-game "Add Stop" Custom Route Builder
    graph_nodes = [
        {
            "id": k,
            "name": NODE_NAMES.get(k, k),
            "xyz": [
                round(float(nodes[k][0]), 2),
                round(float(nodes[k][1]), 2),
                round(node_z[k], 2),
            ],
        }
        for k in nodes
    ]
    graph_edges = []
    for (a, b), (xyz_e, br_e) in edge_map.items():
        seg_d = np.linalg.norm(np.diff(xyz_e[:, :2], axis=0), axis=1)
        dz_e = np.diff(xyz_e[:, 2])
        graph_edges.append(
            {
                "a": a,
                "b": b,
                "km": round(float(seg_d.sum()) / 1000.0, 2),
                "climb_ab": round(float(np.clip(dz_e, 0, None).sum())),
                "climb_ba": round(float(np.clip(-dz_e, 0, None).sum())),
                "kind": kinds[(a, b)],
                "bridges": br_e,
                "elevated": elevated.get((a, b), []),
                # m over the ground per point, where any of it is raised (city.py's clearances)
                "lift": lifts[(a, b)].round(2).tolist() if elevated.get((a, b)) else [],
                "xyz": xyz_e.round(2).tolist(),
            }
        )
    with open(f"{OUT}/graph.json", "w") as f:
        json.dump({"nodes": graph_nodes, "edges": graph_edges}, f)
    info = {
        "extent_m": EXTENT,
        "res": RES,
        "spacing_m": SPACING,
        "kind": "hub",
        "islands": [
            {"name": n, "centre": list(c), "radii": list(r), "turn": t, "biome": b}
            for n, c, r, t, b in ISLANDS
        ],
        "landmarks": landmarks(h, which),
        "routes": summary,
    }
    with open(f"{OUT}/world.json", "w") as f:
        json.dump(info, f, indent=1)
    preview(h, land, weights, list(raw_edges.values()), nodes)
    print(f"{OUT}: done ({len(nodes)} junctions, {len(raw_edges)} edges, {len(routes)} routes)")


if __name__ == "__main__":
    main()
