"""Ecological vegetation, ground cover, road-edge blending, and canopy/litter export for v2.1.

Root causes diagnosed in IS6 (#1508):
1. Even sprinkle:
   - scripts/v2_1/terrain.py:523-612 (masks): only 7 smooth layers (Rock, Snow, Sand, Heath,
     Desert, Forest, Grass); no Litter, Dirt, Verge, canopy.png, or road_dist.png.
   - scripts/dress_v2_1.py:123-155 (scatter): no understory, scree, boulders, reeds, or clustering.
   - scripts/oc_climb.py:1941-1988 (_grass_type) & scripts/biomes.py:304-380 (world GRASS):
     LandscapeGrassType scatters bushes/rocks uniformly by smooth painted layer weight.
2. Sparse trees in most regions (and over-packed in wet ones):
   - scripts/dress_v2_1.py:129-151 (scatter): single homogeneous uniform draw filtered by
     Forest > 100 and slope < 82; zero clustering, clearings, outliers, or treeline transition.
     Dry regions (Dune Well, Turquoise Cay, The Crown) have median 0 trees within 300 m, while
     West Shelf/Jade Gorge/Lakefront hit 2,324-2,500 (live world peak: 1,422 near / 1,424 total).
   - scripts/dress_v2_1.py:89 (CROWN): only beech/birch/pine (no windpine, snow conifers, snag).
3. Hard brown strip along every road (and wide grassless margin):
   - scripts/climb_world.py:573-581 (road_instance): INNER_SOUND reuses /Game/World/MI_WorldRoad
     whose `road half` is 1.75 m (scripts/make_world_level.py:52), while Inner Sound roads are
     HALF = 2.25 m (scripts/v2_1/roads.py:32, 278), putting SHOULDER_GRAVEL (climb_world.py:1145)
     at SHOULDER_SHARE = 1.0 across 0.50 m of flat road + 0.20 m skirt on both sides.
   - scripts/v2_1/roads.py:278 omits wear/bank (road_mesh.py:136 defaults wear=1.0 everywhere)
     and MI_WorldRoad has `ground blend` = 0.0 (make_world_level.py:2792).
   - Veloverse/Source/Veloverse/Private/RideCave.cpp:58-96 (BuildVaelCave): uses +-4 m axis-aligned
     ALandscapeProxy::AddExclusionBox around road bays because v2_1 exports no road_dist.png.
4. Bare smooth grey ground beside Jade Falls:
   - scripts/v2_1/falls.py:103-201 (headland/shoulders): bare smooth steep slopes beside JadeRock.
   - scripts/v2_1/terrain.py:578: `cliff = smooth((slope - 24) / 10)` paints bare Rock on slopes.
   - scripts/dress_v2_1.py:134: blunt 90 m radius landmark clearing removes every tree/plant near
     the cliff ends with no scree, boulders, ferns, or moss blending the rock kit into the hillside.
5. Floating river > 1 km upstream of Jade Falls:
   - scripts/v2_1/terrain.py:362 (grade): grades to terrain.jade() before falls.channel() lifts
     the upper river by up to RISE = 16 m (falls.py:19, 98-99), and alpine smoothing dips the floor.
   - scripts/v2_1/terrain.py:434 (carve): uses np.minimum only, never raising low ground to the bed.
   - scripts/v2_1/falls.py:16, 124-125: headland() stops past ~640 m from the pool (230 m up-river),
     leaving indices 0..759 (back 1091-1814 m) floating 3-16.67 m above the terrain.
"""

from __future__ import annotations

import json
import math
from collections import Counter
from pathlib import Path

import numpy as np
import shapely
from PIL import Image
from scipy import ndimage as nd
from scipy.spatial import cKDTree
from v2_1 import atlas, baths, falls
from v2_1.roads import HALF as ROAD_HALF
from v2_1.roads import metres
from v2_1.terrain import HALF as ORIGIN
from v2_1.terrain import SIZE, STEP, oasis, sample, smooth

# Canonical Inner Sound regions matching v2_1.atlas.LINK_REGIONS & MapDef.h.
REGIONS = (
    "Lakefront",
    "Turquoise Cay",
    "Dune Well",
    "Olive Steps",
    "Jade Gorge",
    "West Shelf",
    "Basalt & Steam",
    "The Crown",
)

# Horizontal crown reach (m) at scale 1.0, reusing live world tree species from climb_world.py.
CROWN = {
    "beech": 12.0,
    "birch": 10.0,
    "pine": 7.0,
    "windpine": 6.5,
    "pine_snow": 6.5,
    "windpine_snow": 6.0,
    "snag": 4.0,
}

LIVE_TREE_KINDS = tuple(CROWN)

# Budget ceiling anchored to the live world (ride_hub near=1422, near+far=1424 within 300 m).
MAX_TREES_300M = 1422
TARGET_TOTAL_TREES = 95000

# Live world road-distance texture parameters (matches make_world_level.py / oc_climb.py).
DIST_SIZE = 4096
DIST_NEAR = 28.0
CANOPY_SIGMA = 2.5  # samples (~7.2 m spread at 2.89 m/sample, matching live crown footprint)
CANOPY_GAIN = 2.1

# Exact Megascans slugs reused from scripts/biomes.py & scripts/oc_climb.py (no new assets).
UNDERSTORY_ASSETS = (
    ("shared", "fern"),
    ("shared", "lady_fern"),
    ("shared", "common_fern"),
    ("shared", "bracken_fern"),
    ("forest", "english_ivy"),
    ("forest", "wood_sorrel"),
    ("forest", "lingonberry"),
    ("shared", "lesser_periwinkle"),
    ("shared", "blackberry"),
    ("forest", "mossy_rocks"),
    ("forest", "fallen_log"),
    ("forest", "nordic_forest_ground_patch_root"),
    ("forest", "mossy_wood_stump"),
)
SCREE_ASSETS = (
    ("mountain", "volcanic_scree"),
    ("mountain", "tundra_boulder"),
    ("mountain", "limestone_rocks"),
    ("mountain", "icelandic_rock_plates"),
    ("forest", "nordic_forest_cluster_rock_medium"),
    ("forest", "nordic_forest_rock_small"),
)
RIPARIAN_ASSETS = (
    ("shared", "dense_flat_sedge"),
    ("mountain", "cotton_grass"),
    ("shared", "tundra_grass"),
    ("mountain", "dwarf_willow"),
    ("mountain", "downy_willow"),
)
MOOR_ASSETS = (
    ("mountain", "crowberry"),
    ("forest", "lingonberry"),
    ("mountain", "alpine_bearberry"),
    ("shared", "tundra_grass"),
    ("mountain", "cotton_grass"),
    ("mountain", "tundra_boulder"),
)
COASTAL_ASSETS = (
    ("coast", "bigleaf_hydrangea"),
    ("urban", "boxwood"),
    ("mountain", "crowberry"),
    ("shared", "sea_campion"),
    ("coast", "nordic_beach_rocks"),
    ("coast", "scattered_beach_rocks"),
    ("coast", "driftwood_branch_02"),
)
PALM_ASSETS = (
    ("coast", "alexandra_palm"),
    ("coast", "tropical_palm"),
    ("urban", "chinese_fan_palm"),
)
DUNE_ASSETS = (
    ("desert", "dry_grass"),
    ("desert", "dead_shrubs"),
    ("desert", "rock_sandstone"),
)
VERGE_GRASS_ASSETS = (
    ("shared", "wheat_grass"),
    ("shared", "tall_grass"),
    ("shared", "ribbon_grass"),
    ("shared", "clovers"),
    ("shared", "leafy_dandelions"),
    ("shared", "thyme"),
    ("shared", "ribwort_plantain"),
)
FALLS_ROCK_ASSETS = (
    ("mountain", "tundra_boulder"),
    ("forest", "nordic_forest_cluster_rock_medium"),
    ("forest", "mossy_rocks"),
    ("mountain", "volcanic_scree"),
    ("forest", "nordic_forest_rock_small"),
)
FALLS_PLANT_ASSETS = (
    ("shared", "fern"),
    ("shared", "lady_fern"),
    ("shared", "common_fern"),
    ("forest", "lingonberry"),
    ("shared", "bracken_fern"),
)

# Per-region ecological parameters tuned so each region reads distinctly from the saddle while
# keeping the peak 300 m tree count strictly below the live world (1,422).
REGION_CONFIG = {
    "Lakefront": dict(
        grove_radius=(16.0, 38.0),
        grove_prob=0.68,
        stems_per_grove=(10, 22),
        species_weights=dict(beech=0.52, birch=0.33, pine=0.12, snag=0.03),
        scale_range=(0.74, 1.18),
        clearing_prob=0.22,
        outlier_frac=0.09,
        max_slope=29.0,
        understory_per_tree=0.95,
    ),
    "Turquoise Cay": dict(
        # Palms only (placed via ground_cover.json); zero forest trees on the white sandbar.
        grove_radius=(12.0, 26.0),
        grove_prob=0.0,
        stems_per_grove=(0, 0),
        species_weights={},
        scale_range=(0.8, 1.15),
        clearing_prob=0.35,
        outlier_frac=0.0,
        max_slope=18.0,
        understory_per_tree=0.0,
    ),
    "Dune Well": dict(
        # Open dry dunes with small wind-pruned pine groves on raised rims; oasis gets palms.
        grove_radius=(13.0, 28.0),
        grove_prob=0.42,
        stems_per_grove=(6, 15),
        species_weights=dict(windpine=0.72, pine=0.20, snag=0.08),
        scale_range=(0.56, 0.94),
        clearing_prob=0.26,
        outlier_frac=0.14,
        max_slope=26.0,
        understory_per_tree=0.35,
    ),
    "Olive Steps": dict(
        # Terraced limestone benches: airy dry groves & hedgerow clumps along risers and folds.
        grove_radius=(15.0, 36.0),
        grove_prob=0.68,
        stems_per_grove=(10, 24),
        species_weights=dict(beech=0.36, windpine=0.38, pine=0.16, birch=0.06, snag=0.04),
        scale_range=(0.58, 1.06),
        clearing_prob=0.22,
        outlier_frac=0.12,
        max_slope=31.0,
        understory_per_tree=0.55,
    ),
    "Jade Gorge": dict(
        # Lush wet canyon woods with dense understory and clear sightline cone to the fall.
        grove_radius=(18.0, 44.0),
        grove_prob=0.84,
        stems_per_grove=(15, 32),
        species_weights=dict(beech=0.34, birch=0.30, pine=0.31, snag=0.05),
        scale_range=(0.76, 1.28),
        clearing_prob=0.15,
        outlier_frac=0.08,
        max_slope=36.0,
        understory_per_tree=1.35,
    ),
    "West Shelf": dict(
        # Big Sur cliffs: open headland grass/scrub framed by wind-sculpted cypress/pine pockets.
        grove_radius=(16.0, 38.0),
        grove_prob=0.72,
        stems_per_grove=(11, 25),
        species_weights=dict(windpine=0.54, pine=0.26, beech=0.12, birch=0.04, snag=0.04),
        scale_range=(0.64, 1.12),
        clearing_prob=0.22,
        outlier_frac=0.12,
        max_slope=33.0,
        understory_per_tree=0.75,
    ),
    "Basalt & Steam": dict(
        # Dark lava tongues interleaved with hardy conifers & lakeside birch/alder groves.
        grove_radius=(15.0, 36.0),
        grove_prob=0.68,
        stems_per_grove=(10, 23),
        species_weights=dict(pine=0.40, windpine=0.30, birch=0.20, snag=0.10),
        scale_range=(0.60, 1.08),
        clearing_prob=0.22,
        outlier_frac=0.12,
        max_slope=32.0,
        understory_per_tree=0.65,
    ),
    "The Crown": dict(
        # Alpine shoulder -> Moor Tors heath -> spruce/windpine treeline -> bare snowy summit.
        grove_radius=(15.0, 35.0),
        grove_prob=0.72,
        stems_per_grove=(10, 24),
        species_weights=dict(pine=0.50, windpine=0.36, birch=0.04, snag=0.10),
        scale_range=(0.56, 1.08),
        clearing_prob=0.20,
        outlier_frac=0.12,
        max_slope=34.0,
        understory_per_tree=0.55,
    ),
}


def _value_noise(xy: np.ndarray, scale: float, seed: int) -> np.ndarray:
    """Deterministic smooth 2D hash noise in [0, 1] at world points (m)."""
    px = xy[:, 0] / scale
    py = xy[:, 1] / scale
    ix = np.floor(px).astype(np.int64)
    iy = np.floor(py).astype(np.int64)
    fx = px - ix
    fy = py - iy
    ux = fx * fx * (3.0 - 2.0 * fx)
    uy = fy * fy * (3.0 - 2.0 * fy)

    def h(gx: np.ndarray, gy: np.ndarray) -> np.ndarray:
        n = (
            gx * np.int64(374761393)
            + gy * np.int64(668265263)
            + np.int64(seed) * np.int64(1442695041)
        )
        n = (n ^ (n >> np.int64(13))) * np.int64(1274126177)
        n = n ^ (n >> np.int64(16))
        return (n & np.int64(0xFFFFFF)).astype(np.float64) / float(0x1000000)

    n00 = h(ix, iy)
    n10 = h(ix + 1, iy)
    n01 = h(ix, iy + 1)
    n11 = h(ix + 1, iy + 1)
    return (n00 * (1 - ux) + n10 * ux) * (1 - uy) + (n01 * (1 - ux) + n11 * ux) * uy


def fbm(xy: np.ndarray, scale: float, seed: int, octaves: int = 3) -> np.ndarray:
    """Multi-octave deterministic value noise in [0, 1]."""
    total = np.zeros(len(xy), dtype=np.float64)
    amp = 0.5
    norm = 0.0
    freq = 1.0
    for i in range(octaves):
        total += amp * _value_noise(xy, scale / freq, seed + i * 97)
        norm += amp
        amp *= 0.5
        freq *= 2.0
    return total / norm


def region_index(spec: dict) -> tuple[cKDTree, np.ndarray]:
    """Build a KDTree over fitted road points mapped to canonical Inner Sound regions."""
    pts = []
    reg = []
    for road in spec["network"]["roads"]:
        key = road["key"]
        rname = atlas.LINK_REGIONS[key]
        rid = REGIONS.index(rname)
        line = np.asarray(road["xyz"], dtype=np.float64)[::10, :2]
        pts.append(line)
        reg.append(np.full(len(line), rid, dtype=np.int32))
    return cKDTree(np.vstack(pts)), np.concatenate(reg)


def classify_regions(xy: np.ndarray, reg_tree: cKDTree, reg_ids: np.ndarray) -> np.ndarray:
    """Assign each (N, 2) world metre coordinate to its nearest canonical region index."""
    if len(xy) == 0:
        return np.empty(0, dtype=np.int32)
    _, idx = reg_tree.query(xy, workers=4)
    return reg_ids[idx]


def _world_to_atlas(xy: np.ndarray) -> tuple[np.ndarray, np.ndarray]:
    return xy[:, 0] / atlas.UNIT + 300.0, xy[:, 1] / atlas.UNIT + 300.0


def _sea_exposure(xy: np.ndarray, h_grid: np.ndarray) -> np.ndarray:
    """Estimate coastal wind/sea exposure in [0, 1] from proximity to sea level."""
    west = smooth(((-2200.0) - xy[:, 0]) / 1800.0)
    north = smooth(((-2800.0) - xy[:, 1]) / 1600.0)
    low = smooth((55.0 - sample(h_grid, xy)) / 45.0)
    return np.clip(np.maximum(west * 0.85, north * 0.7) * (0.4 + 0.6 * low), 0.0, 1.0)


def _treeline_height(xy: np.ndarray, h_grid: np.ndarray, moisture: np.ndarray) -> np.ndarray:
    """Spatially varying treeline elevation (m) so Crown summit stays cleanly bare."""
    ridge_noise = fbm(xy, 420.0, seed=6101, octaves=3) - 0.5
    exposure = _sea_exposure(xy, h_grid)
    dry_pen = smooth((0.45 - moisture) / 0.35) * 32.0
    return 302.0 + 48.0 * ridge_noise - 42.0 * exposure - dry_pen


def _normalize_exclusions(exclusions, sites: dict | None = None) -> list:
    """Collect optional exclusion zones from explicit arg or sites (#1507 cay hook).

    Supported forms:
      - (x_m, y_m, radius_m) circle tuples
      - {"xyz": [x, y, ...], "radius_m": r} dicts
      - {"polygon": [[x, y], ...]} dicts
      - shapely geometries (buffered/polygon)
    """
    items = []
    if exclusions:
        items.extend(exclusions)
    if sites:
        for key in ("exclusions", "cay_exclusions", "cay"):
            val = sites.get(key)
            if isinstance(val, list):
                items.extend(val)
    geoms = []
    for item in items:
        if isinstance(item, shapely.geometry.base.BaseGeometry):
            geoms.append(item)
        elif isinstance(item, dict):
            if "polygon" in item:
                geoms.append(shapely.Polygon(item["polygon"]))
            elif "xyz" in item:
                r = float(item.get("radius_m", item.get("radius", 18.0)))
                geoms.append(shapely.Point(item["xyz"][:2]).buffer(r))
        elif isinstance(item, (tuple, list)) and len(item) == 3:
            geoms.append(shapely.Point(item[0], item[1]).buffer(float(item[2])))
    return geoms


def _build_exclusion_mask(xy: np.ndarray, geoms: list) -> np.ndarray:
    """Return boolean mask True where points lie OUTSIDE all exclusion geometries."""
    keep = np.ones(len(xy), dtype=bool)
    if not geoms or len(xy) == 0:
        return keep
    tree = shapely.STRtree(geoms)
    pts = shapely.points(xy)
    hit_pts, _ = tree.query(pts, predicate="intersects")
    if len(hit_pts):
        keep[hit_pts] = False
    return keep


def _falls_sightline_geom(sites: dict) -> tuple[np.ndarray | None, shapely.Polygon | None]:
    """Build tight cliff-kit footprint and balcony sightline cone for Jade Falls.

    Replaces the blunt 90 m circle in dress_v2_1.py:134 so trees and ferns can blend
    the sides of JadeRock1-5 while leaving the viewer's corridor to the cascade open.
    """
    wf = next((m for m in sites.get("landmarks", []) if m.get("asset") == "Waterfall"), None)
    if wf is None:
        return None, None
    pool = np.asarray(wf["xyz"][:2], dtype=np.float64)
    cone = shapely.Polygon(
        [
            (float(pool[0]) - 18.0, float(pool[1]) - 12.0),
            (float(pool[0]) + 16.0, float(pool[1]) - 12.0),
            (float(pool[0]) + 24.0, float(pool[1]) + 34.0),
            (float(pool[0]) - 36.0, float(pool[1]) + 48.0),
            (float(pool[0]) - 34.0, float(pool[1]) + 8.0),
        ]
    )
    return pool, cone


def _road_corridors(spec: dict, sites: dict) -> list:
    corridors = []
    network = spec["network"]
    for edge in network["roads"] + network["turns"]:
        p = np.asarray(edge["xyz"], dtype=np.float64)[:, :2]
        corridors.extend(shapely.LineString(p[i : i + 17]) for i in range(0, len(p) - 1, 16))
    corridors.extend(shapely.Polygon(j["curb"]) for j in spec["junctions"].values())
    for site in sites.get("bridges", []):
        if site["asset"] not in ("CliffArch", "StoneRiver"):
            continue
        a = np.radians(site["yaw_deg"])
        axis = np.array([np.cos(a), np.sin(a)])
        centre = np.array(site["xyz"][:2])
        ends = centre + np.array([[-1], [1]]) * axis * site["span_m"] / 2
        corridors.append(shapely.LineString(ends).buffer(9, cap_style="square"))
        if site["asset"] == "CliffArch":
            corridors.append(shapely.Polygon([*ends, centre - axis * 60 + axis[::-1] * [46, -46]]))
    return corridors


def _landmark_clear_geoms(sites: dict) -> list:
    """Directional clearances for landmarks instead of uniform 90 m bald circles."""
    geoms = []
    for site in sites.get("landmarks", []):
        asset = site.get("asset")
        xy = np.asarray(site["xyz"][:2], dtype=np.float64)
        if asset == "Waterfall":
            _, cone = _falls_sightline_geom(sites)
            if cone is not None:
                geoms.append(cone)
            wall = falls.cliff(step=4.0)[:, :2] + xy
            geoms.append(shapely.LineString(wall).buffer(9.0))
        elif asset == "SeaArch":
            geoms.append(shapely.Point(xy).buffer(48.0))
        elif asset == "BasaltHeadland":
            geoms.append(shapely.Point(xy).buffer(58.0))
        elif asset == "MoorTors":
            geoms.append(shapely.Point(xy).buffer(42.0))
        elif asset == "Glacier":
            geoms.append(shapely.Point(xy).buffer(65.0))
        elif asset == "Lantern Cut":
            geoms.append(shapely.Point(xy).buffer(24.0))
    return geoms


def _crater_distance_world(xy: np.ndarray) -> np.ndarray:
    ax, ay = _world_to_atlas(xy)
    return atlas.crater_distance(ax, ay)


def _cay_mask(xy: np.ndarray) -> np.ndarray:
    """True on Turquoise Cay carbonate sandbar (strictly where palms are allowed with oasis)."""
    ax, ay = _world_to_atlas(xy)
    return (ay + 0.33 * ax > 585.0) & (ax > 325.0) & (ax < 525.0) & (ay > 495.0)


def _oasis_weight(xy: np.ndarray) -> np.ndarray:
    ax, ay = _world_to_atlas(xy)
    return oasis(ax, ay)


def _species_choice(
    rng: np.random.Generator,
    weights: dict[str, float],
    alt: float,
    treeline: float,
    snow_w: float,
    exposure: float,
    is_riparian: bool = False,
) -> str:
    """Choose a live-world tree species from climate, elevation, exposure, and riparian status."""
    w = dict(weights)
    if not w:
        return "pine"
    if is_riparian and alt < 170.0:
        w["birch"] = w.get("birch", 0.0) + 0.65
        w["beech"] = w.get("beech", 0.0) + 0.25
    if exposure > 0.35:
        w["windpine"] = w.get("windpine", 0.0) + 0.65 * exposure
    high_t = float(smooth((alt - (treeline - 95.0)) / 65.0))
    if high_t > 0.05:
        for bl in ("beech", "birch"):
            if bl in w:
                w[bl] *= max(0.0, 1.0 - 1.3 * high_t)
        w["pine"] = w.get("pine", 0.0) + 0.5 * high_t
        w["windpine"] = w.get("windpine", 0.0) + 0.8 * high_t
        w["snag"] = w.get("snag", 0.0) + 0.14 * high_t
    keys = list(w.keys())
    vals = np.array([max(0.0, w[k]) for k in keys], dtype=np.float64)
    kind = "windpine" if vals.sum() <= 0 else str(rng.choice(keys, p=vals / vals.sum()))
    if kind != "snag" and (snow_w > 12.0 or alt > treeline - 55.0):
        return "windpine_snow" if kind == "windpine" else "pine_snow"
    return kind


def road_edge_width(
    xy: np.ndarray,
    slope_deg: np.ndarray,
    moisture: np.ndarray,
    sand_w: np.ndarray,
    snow_w: np.ndarray,
) -> tuple[np.ndarray, np.ndarray]:
    """Compute uneven, width-varying road edge zones outside HALF (2.25 m).

    Returns (gravel_end_m, turf_end_m) measured from road centreline:
      - gravel_end_m: ragged worn gravel/soil edge (2.38..3.35 m, never a hard uniform strip).
      - turf_end_m: short-grass transition blending into wild cover (3.4..6.9 m).
    """
    n_lo = fbm(xy, 42.0, seed=9101, octaves=3)
    n_hi = fbm(xy, 9.5, seed=9107, octaves=2)
    ragged = 0.65 * n_lo + 0.35 * n_hi
    steep = smooth((slope_deg - 16.0) / 18.0)
    wet = smooth((moisture - 0.35) / 0.45)
    bare = np.clip(np.maximum(sand_w, snow_w) / 200.0, 0.0, 1.0)
    gravel_w = (0.14 + 0.92 * ragged) * (1.0 - 0.35 * bare) + 0.18 * steep
    turf_w = gravel_w + (0.95 + 2.85 * ragged) * (0.55 + 0.45 * wet) * (1.0 - 0.70 * bare)
    return ROAD_HALF + gravel_w, ROAD_HALF + turf_w


def generate_trees(
    spec: dict,
    sites: dict,
    jade: np.ndarray,
    h: np.ndarray,
    grids: dict[str, np.ndarray],
    reg_tree: cKDTree,
    reg_ids: np.ndarray,
    road_tree: cKDTree,
    jade_tree: cKDTree,
    extra_exclusions: list,
) -> tuple[list, dict]:
    """Generate clustered groves with edges, clearings, outliers, and treeline."""
    rng = np.random.default_rng(1508)
    slope = grids["slope"].astype(np.float32) * (90.0 / 255.0)
    moisture = grids["moisture"].astype(np.float32) / 255.0
    snow_g = grids["Snow"].astype(np.float32)
    sand_g = grids["Sand"].astype(np.float32)
    desert_g = grids["Desert"].astype(np.float32)
    rock_g = grids["Rock"].astype(np.float32)
    crater_g = grids["crater_lake"].astype(np.float32)

    all_trees: list[list] = []
    grove_meta: list[dict] = []

    min_xy = -ORIGIN * STEP
    max_xy = ORIGIN * STEP
    cell = 50.0
    xs = np.arange(min_xy, max_xy, cell)
    ys = np.arange(min_xy, max_xy, cell)
    gx, gy = np.meshgrid(xs, ys)
    cand = np.column_stack([gx.ravel(), gy.ravel()])
    cand += rng.uniform(-0.44 * cell, 0.44 * cell, size=cand.shape)

    d_road = road_tree.query(cand, workers=4)[0]
    keep = (d_road > 6.5) & (d_road < 295.0)
    cand = cand[keep]
    cand_z = sample(h, cand)
    cand_lake = sample(crater_g, cand)
    cand_sand = sample(sand_g, cand)
    cand_desert = sample(desert_g, cand)
    cand_slope = sample(slope, cand)
    cand_moist = sample(moisture, cand)
    cand_rock = sample(rock_g, cand)
    cand_snow = sample(snow_g, cand)
    cand_regs = classify_regions(cand, reg_tree, reg_ids)
    cand_tl = _treeline_height(cand, h, cand_moist)
    cand_clear_noise = fbm(cand, 185.0, seed=1511, octaves=3)
    cand_clump_noise = fbm(cand, 110.0, seed=1517, octaves=2)
    cand_cay = _cay_mask(cand)
    j_dist, _j_idx = jade_tree.query(cand, workers=4)

    for i in range(len(cand)):
        cx, cy = cand[i]
        cz = float(cand_z[i])
        if cz < 3.5 or cand_lake[i] > 100 or cand_cay[i]:
            continue
        if cand_sand[i] > 110 or cand_desert[i] > 120:
            continue
        if cand_rock[i] > 210 or cand_snow[i] > 130:
            continue
        tl = float(cand_tl[i])
        if cz > tl + 20.0:
            continue

        rname = REGIONS[int(cand_regs[i])]
        cfg = REGION_CONFIG[rname]
        if cfg["grove_prob"] <= 0.0:
            continue
        if cand_slope[i] > cfg["max_slope"] + 4.0:
            continue
        if cand_clear_noise[i] < cfg["clearing_prob"]:
            continue

        moist = float(cand_moist[i])
        rock_pen = float(smooth((cand_rock[i] - 95.0) / 110.0))
        prob = cfg["grove_prob"] * (0.48 + 0.78 * cand_clump_noise[i])
        if rname in ("Jade Gorge", "Lakefront"):
            prob *= 0.70 + 0.55 * moist
        elif rname in ("Olive Steps", "Dune Well"):
            prob *= 0.52 + 0.65 * moist
        elif rname == "Basalt & Steam":
            prob *= 1.0 - 0.62 * rock_pen
        prob *= float(smooth((tl + 14.0 - cz) / 68.0))
        if rng.random() > min(0.95, prob):
            continue

        is_riparian = bool(j_dist[i] < 65.0 and cz < 190.0)
        rad = float(rng.uniform(*cfg["grove_radius"]))
        lo_n, hi_n = cfg["stems_per_grove"]
        n_stems = int(rng.integers(lo_n, hi_n + 1))
        if rname == "Basalt & Steam" and rock_pen > 0.35:
            n_stems = max(4, round(n_stems * (1.0 - 0.50 * rock_pen)))

        grove_meta.append(
            dict(x=float(cx), y=float(cy), radius=rad, region=rname, riparian=is_riparian)
        )

        # Core + feathered outer edge (Neyman-Scott cluster process with clearings).
        n_core = max(1, round(n_stems * 0.68))
        r_core = rng.rayleigh(rad * 0.44, size=n_core)
        r_edge = rng.uniform(rad * 0.48, rad * 1.25, size=n_stems - n_core)
        radii = np.clip(np.concatenate([r_core, r_edge]), 1.8, rad * 1.35)
        angles = rng.uniform(0.0, 2.0 * np.pi, size=n_stems)
        px = cx + radii * np.cos(angles)
        py = cy + radii * np.sin(angles)
        pts = np.column_stack([px, py])
        pz = sample(h, pts)
        p_slope = sample(slope, pts)
        p_moist = sample(moisture, pts)
        p_rock = sample(rock_g, pts)
        p_snow = sample(snow_g, pts)
        p_sand = sample(sand_g, pts)
        p_desert = sample(desert_g, pts)
        p_lake = sample(crater_g, pts)
        p_exp = _sea_exposure(pts, h)
        p_tl = _treeline_height(pts, h, p_moist)

        for k in range(n_stems):
            alt = float(pz[k])
            if (
                alt < 3.0
                or p_lake[k] > 100
                or p_sand[k] > 115
                or p_desert[k] > 125
                or p_rock[k] > 218
                or p_snow[k] > 140
                or p_slope[k] > cfg["max_slope"]
                or alt > float(p_tl[k]) + 24.0
            ):
                continue
            edge_t = min(1.0, float(radii[k]) / max(rad, 1.0))
            kind = _species_choice(
                rng,
                cfg["species_weights"],
                alt,
                float(p_tl[k]),
                float(p_snow[k]),
                float(p_exp[k]),
                is_riparian=is_riparian,
            )
            s_lo, s_hi = cfg["scale_range"]
            core_bonus = (1.0 - edge_t) * 0.24
            stunt = 1.0 - 0.36 * float(smooth((alt - (float(p_tl[k]) - 90.0)) / 90.0))
            sc = float(np.clip(rng.uniform(s_lo, s_hi) * (0.76 + core_bonus) * stunt, 0.42, 1.42))
            if kind == "snag":
                sc = min(sc, 0.95)
            sink = 0.35 + 0.55 * math.tan(math.radians(min(float(p_slope[k]), 42.0))) * sc
            all_trees.append(
                [
                    kind,
                    round(float(px[k]) * 100),
                    round(float(py[k]) * 100),
                    round((alt - sink) * 100),
                    int(rng.integers(360)),
                    round(sc, 2),
                ]
            )

        if rng.random() < cfg["outlier_frac"] * 3.0:
            ang = float(rng.uniform(0, 2 * np.pi))
            dist = rad * float(rng.uniform(1.45, 2.35))
            ox, oy = cx + dist * math.cos(ang), cy + dist * math.sin(ang)
            opt = np.array([[ox, oy]])
            oz = float(sample(h, opt)[0])
            oslp = float(sample(slope, opt)[0])
            osnw = float(sample(snow_g, opt)[0])
            osnd = float(sample(sand_g, opt)[0])
            odsrt = float(sample(desert_g, opt)[0])
            olake = float(sample(crater_g, opt)[0])
            omoist = float(sample(moisture, opt)[0])
            otl = float(_treeline_height(opt, h, np.array([omoist]))[0])
            oexp = float(_sea_exposure(opt, h)[0])
            if (
                oz >= 4.0
                and oz <= otl + 18.0
                and olake < 100
                and osnd < 110
                and odsrt < 120
                and osnw < 130
                and oslp <= cfg["max_slope"]
            ):
                okind = _species_choice(
                    rng,
                    cfg["species_weights"],
                    oz,
                    otl,
                    osnw,
                    oexp,
                    is_riparian=is_riparian,
                )
                osc = round(float(rng.uniform(0.55, 0.96)), 2)
                all_trees.append(
                    [
                        okind,
                        round(ox * 100),
                        round(oy * 100),
                        round((oz - 0.35) * 100),
                        int(rng.integers(360)),
                        osc,
                    ]
                )

    # Flanking groves on both Jade Falls hillside shoulders to frame the rock kit naturally.
    wf_pool, _ = _falls_sightline_geom(sites)
    if wf_pool is not None:
        for dx, dy, rad, n_st in (
            (-78, -68, 24, 18),
            (-96, -120, 26, 20),
            (68, -14, 24, 18),
            (108, -12, 28, 20),
            (148, -28, 28, 18),
            (92, 42, 22, 14),
        ):
            fx, fy = wf_pool[0] + dx, wf_pool[1] + dy
            rr = rng.rayleigh(rad * 0.48, size=n_st)
            aa = rng.uniform(0, 2 * np.pi, size=n_st)
            pts = np.column_stack([fx + rr * np.cos(aa), fy + rr * np.sin(aa)])
            pz = sample(h, pts)
            pslp = sample(slope, pts)
            for k in range(n_st):
                if pz[k] > 35.0 and pslp[k] < 44.0:
                    kind = str(rng.choice(["pine", "birch", "windpine"], p=[0.52, 0.28, 0.20]))
                    sc = round(float(rng.uniform(0.62, 1.12)), 2)
                    all_trees.append(
                        [
                            kind,
                            round(float(pts[k, 0]) * 100),
                            round(float(pts[k, 1]) * 100),
                            round((float(pz[k]) - 0.48) * 100),
                            int(rng.integers(360)),
                            sc,
                        ]
                    )

    all_trees = _filter_all_clearances(all_trees, spec, sites, jade_tree, jade, extra_exclusions)
    all_trees = _enforce_tree_budget(all_trees, spec, rng)
    return all_trees, {"groves": grove_meta}


def _filter_all_clearances(
    trees: list[list],
    spec: dict,
    sites: dict,
    jade_tree: cKDTree,
    jade: np.ndarray,
    extra_exclusions: list,
) -> list[list]:
    """Keep roads, bridges, pads, river, crater lake, cay sandbar, baths, and #1507 hooks clear."""
    if not trees:
        return []
    xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    jd, jidx = jade_tree.query(xy, workers=4)
    keep = jd > (jade[jidx, 3] / 2.0 + 4.5)
    keep &= _crater_distance_world(xy) > 10.0
    keep &= ~_cay_mask(xy)  # Turquoise Cay gets palms only, never forest trees.
    corridors = _road_corridors(spec, sites)
    reach = np.array([CROWN[r[0]] * r[5] for r in trees], dtype=np.float64) + ROAD_HALF + 0.5
    _, rd = shapely.STRtree(corridors).query_nearest(
        shapely.points(xy), return_distance=True, all_matches=False
    )
    keep &= rd > reach
    keep &= _build_exclusion_mask(xy, _landmark_clear_geoms(sites))
    keep &= _build_exclusion_mask(xy, extra_exclusions)
    out = [r for r, k in zip(trees, keep, strict=True) if k]
    return baths.clear_trees(out)


def _enforce_tree_budget(trees: list[list], spec: dict, rng: np.random.Generator) -> list[list]:
    """Cap local 300 m density so Inner Sound never exceeds the live world's peak (1,422)."""
    if not trees:
        return trees
    xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    road_pts = np.vstack(
        [np.asarray(r["xyz"], dtype=np.float64)[::25, :2] for r in spec["network"]["roads"]]
    )
    alive = np.ones(len(trees), dtype=bool)
    cap = MAX_TREES_300M - 40
    for _ in range(6):
        idx_alive = np.flatnonzero(alive)
        kt = cKDTree(xy[idx_alive])
        counts = kt.query_ball_point(road_pts, 300.0, return_length=True)
        hot = np.flatnonzero(counts > cap)
        if not len(hot):
            break
        drop_prob = np.zeros(len(idx_alive), dtype=np.float64)
        for h_i in hot:
            members = kt.query_ball_point(road_pts[h_i], 300.0)
            p = 1.0 - (cap * 0.94) / max(len(members), 1)
            drop_prob[members] = np.maximum(drop_prob[members], p)
        alive[idx_alive[rng.random(len(idx_alive)) < drop_prob]] = False
    kept = [r for r, a in zip(trees, alive, strict=True) if a]
    if len(kept) > TARGET_TOTAL_TREES:
        sel = np.sort(rng.choice(len(kept), TARGET_TOTAL_TREES, replace=False))
        kept = [kept[i] for i in sel]
    return kept


def generate_ground_cover(
    spec: dict,
    sites: dict,
    jade: np.ndarray,
    h: np.ndarray,
    grids: dict[str, np.ndarray],
    trees: list[list],
    reg_tree: cKDTree,
    reg_ids: np.ndarray,
    jade_tree: cKDTree,
    extra_exclusions: list,
) -> list[dict]:
    """Generate clustered ground-cover instances reusing live-world Megascans slugs.

    Categories: understory, scree, riparian, moor, coastal, cay_oasis (palms strictly here),
    desert_dune, verge, falls_blend.
    Row schema: {"cat", "biome", "slug", "xyz_cm": [x, y, z], "yaw", "scale"}.
    """
    rng = np.random.default_rng(1509)
    slope = grids["slope"].astype(np.float32) * (90.0 / 255.0)
    moisture = grids["moisture"].astype(np.float32) / 255.0
    rock_g = grids["Rock"].astype(np.float32)
    sand_g = grids["Sand"].astype(np.float32)
    snow_g = grids["Snow"].astype(np.float32)
    heath_g = grids["Heath"].astype(np.float32)
    desert_g = grids["Desert"].astype(np.float32)

    items: list[dict] = []

    def push(cat: str, biome: str, slug: str, x: float, y: float, z: float, sc: float):
        items.append(
            dict(
                cat=cat,
                biome=biome,
                slug=slug,
                xyz_cm=[round(x * 100), round(y * 100), round(z * 100)],
                yaw=int(rng.integers(360)),
                scale=round(float(sc), 2),
            )
        )

    # 1. Understory clustered beneath trees.
    if trees:
        t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
        t_regs = classify_regions(t_xy, reg_tree, reg_ids)
        sample_step = max(1, len(trees) // 36000)
        for idx in range(0, len(trees), sample_step):
            tx, ty = t_xy[idx]
            rname = REGIONS[int(t_regs[idx])]
            cfg = REGION_CONFIG[rname]
            n_u = int(rng.poisson(cfg["understory_per_tree"]))
            for _ in range(n_u):
                r = float(rng.uniform(1.5, 8.5))
                a = float(rng.uniform(0, 2 * np.pi))
                px, py = tx + r * math.cos(a), ty + r * math.sin(a)
                pt = np.array([[px, py]])
                if float(sample(sand_g, pt)[0]) > 120 or float(sample(snow_g, pt)[0]) > 110:
                    continue
                pz = float(sample(h, pt)[0])
                if pz < 2.0:
                    continue
                biome, slug = UNDERSTORY_ASSETS[int(rng.integers(len(UNDERSTORY_ASSETS)))]
                push("understory", biome, slug, px, py, pz, float(rng.uniform(0.72, 1.35)))

    # 2. Scree & boulders below steep rock faces.
    road_pts = np.vstack(
        [np.asarray(r["xyz"], dtype=np.float64)[::25, :2] for r in spec["network"]["roads"]]
    )
    n_scree = 680
    picks = road_pts[rng.integers(len(road_pts), size=n_scree * 4)]
    picks += rng.uniform(-165.0, 165.0, size=picks.shape)
    steep_mask = ((sample(slope, picks) > 25.0) | (sample(rock_g, picks) > 150.0)) & (
        sample(h, picks) > 6.0
    )
    for cx, cy in picks[steep_mask][:n_scree]:
        for _ in range(int(rng.integers(5, 13))):
            r = float(rng.rayleigh(8.0))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pz = float(sample(h, np.array([[px, py]]))[0])
            if pz < 1.5:
                continue
            biome, slug = SCREE_ASSETS[int(rng.integers(len(SCREE_ASSETS)))]
            push("scree", biome, slug, px, py, pz, float(rng.uniform(0.68, 1.9)))

    # 3. Jade Falls cliff blending (dense scree, boulders, ferns & moss along both shoulders).
    wf_pool, _ = _falls_sightline_geom(sites)
    if wf_pool is not None:
        wall = falls.cliff(step=4.0)[:, :2]
        scarp = falls.SCARP[:, :2]
        blend_anchors = np.vstack([wall[:16], wall[-14:], scarp[4:]]) + wf_pool
        for ax, ay in blend_anchors:
            for _ in range(int(rng.integers(10, 20))):
                r = float(rng.rayleigh(12.5))
                a = float(rng.uniform(0, 2 * np.pi))
                px, py = ax + r * math.cos(a), ay + r * math.sin(a)
                pz = float(sample(h, np.array([[px, py]]))[0])
                if pz < 42.0:
                    continue
                if rng.random() < 0.54:
                    biome, slug = FALLS_ROCK_ASSETS[int(rng.integers(len(FALLS_ROCK_ASSETS)))]
                    sc = float(rng.uniform(0.85, 2.3))
                else:
                    biome, slug = FALLS_PLANT_ASSETS[int(rng.integers(len(FALLS_PLANT_ASSETS)))]
                    sc = float(rng.uniform(0.85, 1.6))
                push("falls_blend", biome, slug, px, py, pz, sc)

    # 4. Reeds, sedges & damp shrubs (dwarf/downy willow = alder role) along water banks.
    cut = int(np.argmin(np.diff(jade[:, 2]))) + 1
    bank_pts = np.vstack([jade[: max(1, cut - 40) : 8, :2], jade[cut + 35 :: 10, :2]])
    for bx, by in bank_pts:
        if rng.random() > 0.72:
            continue
        ang = float(rng.uniform(0, 2 * np.pi))
        off = float(rng.uniform(5.0, 17.0))
        cx, cy = bx + off * math.cos(ang), by + off * math.sin(ang)
        for _ in range(int(rng.integers(4, 10))):
            r = float(rng.rayleigh(3.6))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pz = float(sample(h, np.array([[px, py]]))[0])
            if pz < 0.5:
                continue
            biome, slug = RIPARIAN_ASSETS[int(rng.integers(len(RIPARIAN_ASSETS)))]
            push("riparian", biome, slug, px, py, pz, float(rng.uniform(0.75, 1.45)))

    centre = metres([156, 87])
    for theta in np.linspace(0, 2 * np.pi, 72, endpoint=False):
        if rng.random() > 0.72:
            continue
        rad = atlas.crater_radius(theta) + 0.09
        dy = 15.0 * rad * math.sin(theta)
        dx = 22.0 * rad * math.cos(theta) - 0.35 * dy
        cx, cy = centre + atlas.UNIT * np.array([dx, dy])
        for _ in range(int(rng.integers(4, 9))):
            r = float(rng.rayleigh(3.5))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pz = float(sample(h, np.array([[px, py]]))[0])
            if pz > atlas.LAKE_LEVEL - 0.5:
                biome, slug = RIPARIAN_ASSETS[int(rng.integers(len(RIPARIAN_ASSETS)))]
                push("riparian", biome, slug, px, py, pz, float(rng.uniform(0.7, 1.35)))

    # 5. Moor heath patches (crowberry, lingonberry, cotton grass, boulders on Crown & Olive).
    moor_cand = road_pts[rng.integers(len(road_pts), size=2200)]
    moor_cand += rng.uniform(-150.0, 150.0, size=moor_cand.shape)
    m_mask = (
        (sample(heath_g, moor_cand) > 78.0)
        & (sample(snow_g, moor_cand) < 115.0)
        & (sample(h, moor_cand) > 48.0)
    )
    for cx, cy in moor_cand[m_mask][:520]:
        for _ in range(int(rng.integers(5, 11))):
            r = float(rng.rayleigh(6.8))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pt = np.array([[px, py]])
            pz = float(sample(h, pt)[0])
            if pz < 35.0 or float(sample(snow_g, pt)[0]) > 130:
                continue
            biome, slug = MOOR_ASSETS[int(rng.integers(len(MOOR_ASSETS)))]
            push("moor", biome, slug, px, py, pz, float(rng.uniform(0.7, 1.4)))

    # 6. Coastal scrub (West Shelf headlands & sheltered notches).
    ws_pts = np.vstack(
        [
            np.asarray(r["xyz"], dtype=np.float64)[::16, :2]
            for r in spec["network"]["roads"]
            if atlas.LINK_REGIONS[r["key"]] == "West Shelf"
        ]
    )
    ws_cand = ws_pts[rng.integers(len(ws_pts), size=900)] + rng.uniform(-110.0, 110.0, (900, 2))
    for cx, cy in ws_cand[sample(h, ws_cand) > 4.0][:420]:
        for _ in range(int(rng.integers(4, 10))):
            r = float(rng.rayleigh(6.0))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pz = float(sample(h, np.array([[px, py]]))[0])
            if pz < 2.0:
                continue
            biome, slug = COASTAL_ASSETS[int(rng.integers(len(COASTAL_ASSETS)))]
            push("coastal", biome, slug, px, py, pz, float(rng.uniform(0.72, 1.32)))

    # 7. PALMS: strictly on Turquoise Cay sandbar groves (with open gaps) and Dune Well oasis.
    ck_pts = np.vstack(
        [
            np.asarray(r["xyz"], dtype=np.float64)[::20, :2]
            for r in spec["network"]["roads"]
            if r["key"] == "CK"
        ]
    )
    for k, (bx, by) in enumerate(ck_pts):
        if k % 5 not in (0, 2):
            continue  # Wide open gaps west to the city and north to the ice.
        side = 1.0 if (k % 2 == 0) else -1.0
        off = float(rng.uniform(15.0, 52.0)) * side
        ang = float(rng.uniform(0, 2 * np.pi))
        cx, cy = bx + off * math.cos(ang), by + off * math.sin(ang)
        for _ in range(int(rng.integers(5, 10))):
            r = float(rng.rayleigh(6.0))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pt = np.array([[px, py]])
            pz = float(sample(h, pt)[0])
            if pz < 0.8 or not bool(_cay_mask(pt)[0]):
                continue
            biome, slug = PALM_ASSETS[int(rng.integers(len(PALM_ASSETS)))]
            push("cay_oasis", biome, slug, px, py, pz, float(rng.uniform(0.85, 1.48)))
            for _ in range(2):
                mr = float(rng.uniform(1.0, 4.5))
                ma = float(rng.uniform(0, 2 * np.pi))
                mx, my = px + mr * math.cos(ma), py + mr * math.sin(ma)
                mz = float(sample(h, np.array([[mx, my]]))[0])
                if mz > 0.6:
                    sc_m = float(rng.uniform(0.9, 1.5))
                    push("cay_oasis", "coast", "marram_grass", mx, my, mz, sc_m)

    ox, oy = 4327.0, 3091.0
    for _ in range(34):
        r = float(rng.uniform(9.0, 34.0))
        a = float(rng.uniform(0, 2 * np.pi))
        px, py = ox + r * math.cos(a), oy + r * math.sin(a)
        pz = float(sample(h, np.array([[px, py]]))[0])
        if pz > 2.0:
            biome, slug = PALM_ASSETS[int(rng.integers(len(PALM_ASSETS)))]
            push("cay_oasis", biome, slug, px, py, pz, float(rng.uniform(0.85, 1.42)))
    for _ in range(95):
        r = float(rng.uniform(13.0, 90.0))
        a = float(rng.uniform(0, 2 * np.pi))
        px, py = ox + r * math.cos(a), oy + r * math.sin(a)
        pz = float(sample(h, np.array([[px, py]]))[0])
        if pz > 2.0:
            biome, slug = ("shared", "dense_flat_sedge") if r < 35.0 else ("coast", "marram_grass")
            push("cay_oasis", biome, slug, px, py, pz, float(rng.uniform(0.85, 1.55)))

    # 8. Dry dune pocket clumps (sparse clustered dry grass/dead shrubs/sandstone, no lawn).
    dk_pts = np.vstack(
        [
            np.asarray(r["xyz"], dtype=np.float64)[::20, :2]
            for r in spec["network"]["roads"]
            if r["key"] in ("DK", "KD")
        ]
    )
    dk_cand = dk_pts[rng.integers(len(dk_pts), size=600)] + rng.uniform(-130.0, 130.0, (600, 2))
    for cx, cy in dk_cand[sample(desert_g, dk_cand) > 70.0][:220]:
        for _ in range(int(rng.integers(4, 9))):
            r = float(rng.rayleigh(5.6))
            a = float(rng.uniform(0, 2 * np.pi))
            px, py = cx + r * math.cos(a), cy + r * math.sin(a)
            pt = np.array([[px, py]])
            if float(_oasis_weight(pt)[0]) > 0.2:
                continue
            pz = float(sample(h, pt)[0])
            if pz < 1.5:
                continue
            biome, slug = DUNE_ASSETS[int(rng.integers(len(DUNE_ASSETS)))]
            push("desert_dune", biome, slug, px, py, pz, float(rng.uniform(0.75, 1.4)))

    # 9. Uneven road-edge grass/gravel transition tufts (zero growth on asphalt).
    for road in spec["network"]["roads"]:
        line = np.asarray(road["xyz"], dtype=np.float64)
        if len(line) < 6:
            continue
        tang = np.gradient(line[:, :2], axis=0)
        tang /= np.maximum(np.linalg.norm(tang, axis=1)[:, None], 1e-6)
        side = np.column_stack([-tang[:, 1], tang[:, 0]])
        for i in range(4, len(line) - 4, 12):
            for sgn in (-1.0, 1.0):
                if rng.random() > 0.68:
                    continue
                base = line[i, :2] + sgn * side[i] * (ROAD_HALF + 0.6)
                bs = float(sample(slope, base[None])[0])
                bm = float(sample(moisture, base[None])[0])
                bsnd = float(sample(sand_g, base[None])[0])
                bsnw = float(sample(snow_g, base[None])[0])
                if bsnw > 110.0:
                    continue
                g_end, t_end = road_edge_width(
                    base[None], np.array([bs]), np.array([bm]), np.array([bsnd]), np.array([bsnw])
                )
                off = float(rng.uniform(float(g_end[0]) + 0.15, float(t_end[0]) + 1.4))
                px, py = line[i, :2] + sgn * side[i] * off
                pz = float(sample(h, np.array([[px, py]]))[0])
                if pz < 1.0:
                    continue
                if bsnd > 100.0:
                    biome, slug = "coast", "marram_grass"
                elif bs > 25.0:
                    biome, slug = "forest", "nordic_forest_rock_small"
                elif bm < 0.36:
                    biome, slug = "desert", "dry_grass"
                else:
                    biome, slug = VERGE_GRASS_ASSETS[int(rng.integers(len(VERGE_GRASS_ASSETS)))]
                push("verge", biome, slug, px, py, pz, float(rng.uniform(0.6, 1.15)))

    if not items:
        return items
    xy = np.array([[it["xyz_cm"][0], it["xyz_cm"][1]] for it in items], dtype=np.float64) / 100.0
    corridors = _road_corridors(spec, sites)
    _, rd = shapely.STRtree(corridors).query_nearest(
        shapely.points(xy), return_distance=True, all_matches=False
    )
    cats = np.array([it["cat"] for it in items])
    min_rd = np.where(cats == "cay_oasis", ROAD_HALF + 2.8, ROAD_HALF + 0.55)
    keep = rd > min_rd
    keep &= _crater_distance_world(xy) > 2.5
    keep &= _build_exclusion_mask(xy, extra_exclusions)
    is_palm = np.array(["palm" in it["slug"] for it in items])
    if is_palm.any():
        allowed_palm = _cay_mask(xy) | (_oasis_weight(xy) > 0.1)
        keep &= (~is_palm) | allowed_palm
    jd, jidx = jade_tree.query(xy, workers=4)
    keep &= jd > (jade[jidx, 3] / 2.0 + np.where(cats == "riparian", 1.2, 3.0))
    b_dist = np.hypot(
        np.maximum(np.abs(xy[:, 0] - baths.CENTRE[0]) - 22.0, 0.0),
        np.maximum(np.abs(xy[:, 1] - baths.CENTRE[1] + 3.5) - 10.0, 0.0),
    )
    keep &= b_dist > 2.0
    return [it for it, k in zip(items, keep, strict=True) if k]


def refine_layers(
    out: Path, h: np.ndarray, spec: dict, sites: dict, trees: list[list]
) -> dict[str, float]:
    """Export canopy.png, Litter.r8, road_dist.png, and uneven Dirt/Grass road-edge weights."""
    info = json.loads((out / "info.json").read_text())
    layers = list(info["layers"])
    data = {
        name: np.fromfile(out / f"{name}.r8", "u1").reshape(SIZE, SIZE).astype(np.float32)
        for name in layers
    }
    slope = np.fromfile(out / "slope.r8", "u1").reshape(SIZE, SIZE).astype(np.float32) * (
        90.0 / 255.0
    )
    moisture = np.fromfile(out / "moisture.r8", "u1").reshape(SIZE, SIZE).astype(np.float32) / 255.0

    # 1. Remove lawn (Grass) from Sand/Desert beach & dune pixels and Turquoise Cay sandbar.
    if "Grass" in data and "Sand" in data and "Desert" in data:
        sand_dom = smooth((data["Sand"] - 45.0) / 70.0)
        desert_dom = smooth((data["Desert"] - 50.0) / 70.0)
        no_lawn = np.clip(np.maximum(sand_dom, desert_dom), 0.0, 1.0)
        moved = data["Grass"] * no_lawn
        data["Grass"] -= moved
        to_sand = np.where(data["Sand"] >= data["Desert"], moved, 0.0)
        data["Sand"] += to_sand
        data["Desert"] += moved - to_sand

    # 2. Blend smooth bare grey Rock beside Jade Falls shoulders into mossy Forest/Grass/scree.
    wf = next((m for m in sites.get("landmarks", []) if m.get("asset") == "Waterfall"), None)
    if wf is not None and "Rock" in data and "Forest" in data:
        px, py = wf["xyz"][:2]
        axis = (np.arange(SIZE, dtype=np.float32) - ORIGIN) * STEP
        r0 = max(0, int((py - 190.0) / STEP + ORIGIN))
        r1 = min(SIZE, int((py + 120.0) / STEP + ORIGIN))
        c0 = max(0, int((px - 170.0) / STEP + ORIGIN))
        c1 = min(SIZE, int((px + 250.0) / STEP + ORIGIN))
        gx, gy = np.meshgrid(axis[c0:c1] - px, axis[r0:r1] - py)
        dist_f = np.hypot(gx, gy)
        # Keep true near-vertical rock walls bare; soften smooth flanking slopes < 36 deg.
        soft_mask = (
            smooth((dist_f - 28.0) / 25.0)
            * smooth((185.0 - dist_f) / 60.0)
            * smooth((37.0 - slope[r0:r1, c0:c1]) / 12.0)
        )
        moved_r = data["Rock"][r0:r1, c0:c1] * soft_mask * 0.72
        data["Rock"][r0:r1, c0:c1] -= moved_r
        data["Forest"][r0:r1, c0:c1] += moved_r

    # 3. Canopy map from placed tree stems (same semantics as make_world_level.canopy_map).
    stem_grid = np.zeros((SIZE, SIZE), dtype=np.float32)
    for kind, x_cm, y_cm, _z, _yaw, scale in trees:
        if kind == "snag":
            continue
        c = round(x_cm / 100.0 / STEP + ORIGIN)
        r = round(y_cm / 100.0 / STEP + ORIGIN)
        if 0 <= r < SIZE and 0 <= c < SIZE:
            stem_grid[r, c] += max(float(scale), 0.5)
    dense = nd.gaussian_filter(stem_grid, CANOPY_SIGMA) * (2.0 * math.pi * CANOPY_SIGMA**2)
    cover = 1.0 - np.exp(-dense / CANOPY_GAIN)
    canopy_img = np.zeros((DIST_SIZE, DIST_SIZE), dtype=np.uint8)
    canopy_img[:SIZE, :SIZE] = np.rint(np.clip(cover, 0.0, 1.0) * 255.0).astype(np.uint8)
    Image.fromarray(canopy_img, "L").save(out / "canopy.png")

    # 4. Road distance map (RGBA, live-world encoding) for tight road-edge foliage/blade fold.
    road_pts = np.vstack(
        [np.asarray(r["xyz"], dtype=np.float64)[:, :2] for r in spec["network"]["roads"]]
    )
    turn_pts = [
        np.asarray(t["xyz"], dtype=np.float64)[:, :2] for t in spec["network"].get("turns", [])
    ]
    all_rpts = np.vstack([road_pts, *turn_pts]) if turn_pts else road_pts
    road_tree = cKDTree(all_rpts)
    seed = np.ones((SIZE, SIZE), dtype=bool)
    rc = np.rint(all_rpts[:, 1::-1] / STEP + ORIGIN).astype(int)
    valid = (rc[:, 0] >= 0) & (rc[:, 0] < SIZE) & (rc[:, 1] >= 0) & (rc[:, 1] < SIZE)
    seed[rc[valid, 0], rc[valid, 1]] = False
    approx_d = nd.distance_transform_edt(seed).astype(np.float32) * STEP
    rows, cols = np.nonzero(approx_d < DIST_NEAR + 2.0)
    axis = (np.arange(SIZE, dtype=np.float64) - ORIGIN) * STEP
    here = np.column_stack([axis[cols], axis[rows]])
    dists, idx = road_tree.query(here, workers=4)
    hit = dists < DIST_NEAR
    r_dist_img = np.zeros((DIST_SIZE, DIST_SIZE, 4), dtype=np.uint8)
    r_dist_img[..., :2] = 128
    r_dist_img[..., 3] = 255
    vec = all_rpts[idx[hit]] - here[hit]
    enc = np.clip(np.rint((vec / DIST_NEAR + 1.0) / 2.0 * 255.0), 0, 255).astype(np.uint8)
    r_dist_img[rows[hit], cols[hit], 0] = enc[:, 0]
    r_dist_img[rows[hit], cols[hit], 1] = enc[:, 1]
    r_dist_img[rows[hit], cols[hit], 2] = 255
    r_dist_img[rows[hit], cols[hit], 3] = np.clip(
        np.rint(dists[hit] / DIST_NEAR * 255.0), 0, 255
    ).astype(np.uint8)
    Image.fromarray(r_dist_img, "RGBA").save(out / "road_dist.png")

    # 5. Uneven worn-soil / short-grass road edge (Dirt) & forest Litter.
    g_end, t_end = road_edge_width(
        here[hit],
        slope[rows[hit], cols[hit]],
        moisture[rows[hit], cols[hit]],
        data["Sand"][rows[hit], cols[hit]],
        data["Snow"][rows[hit], cols[hit]],
    )
    edge_band = smooth((t_end - dists[hit]) / np.maximum(t_end - g_end + 0.8, 0.6))
    edge_band *= 1.0 - smooth((data["Snow"][rows[hit], cols[hit]] - 120.0) / 80.0)
    edge_band *= 1.0 - smooth((data["Sand"][rows[hit], cols[hit]] - 120.0) / 70.0)
    dirt = np.zeros((SIZE, SIZE), dtype=np.float32)
    dirt[rows[hit], cols[hit]] = np.clip(edge_band, 0.0, 0.9) * 255.0

    litter_share = smooth((cover - 0.15) / 0.30)
    road_exact = np.full((SIZE, SIZE), DIST_NEAR, dtype=np.float32)
    road_exact[rows[hit], cols[hit]] = dists[hit]
    litter = np.zeros((SIZE, SIZE), dtype=np.float32)
    for lname, gate in (
        ("Forest", litter_share),
        ("Grass", litter_share * smooth((road_exact - 4.5) / 2.5)),
    ):
        if lname in data:
            mv = data[lname] * gate
            data[lname] -= mv
            litter += mv
    d_frac = dirt / 255.0
    for lname in ("Forest", "Grass", "Heath"):
        if lname in data:
            data[lname] *= 1.0 - d_frac * 0.72
    data["Litter"] = np.clip(litter, 0.0, 255.0)
    data["Dirt"] = np.clip(dirt, 0.0, 255.0)

    out_names = [*[n for n in layers if n not in ("Litter", "Dirt")], "Dirt", "Litter"]
    stack = np.stack([np.clip(data[n], 0.0, 255.0) for n in out_names], axis=0)
    tot = np.maximum(stack.sum(axis=0), 1e-5)
    stack = np.rint(stack * (255.0 / tot)).astype(np.uint8)
    for i, name in enumerate(out_names):
        stack[i].tofile(out / f"{name}.r8")

    info["extra_layers"] = ["Dirt", "Litter"]
    info["road_maps"] = ["road_dist.png", "canopy.png"]
    (out / "info.json").write_text(json.dumps(info, separators=(",", ":")))

    return {
        "canopy_gt50_pct": round(float((cover > 0.5).mean()) * 100.0, 2),
        "litter_gt127_pct": round(float((data["Litter"] > 127).mean()) * 100.0, 2),
        "dirt_edge_gt64_pct": round(float((data["Dirt"] > 64).mean()) * 100.0, 2),
    }


def clark_evans_r(xy: np.ndarray, area_m2: float | None = None) -> float:
    """Nearest-neighbour Clark-Evans statistic R (< 1 clustered, ~1 random, > 1 regular)."""
    if len(xy) < 10:
        return 1.0
    kt = cKDTree(xy)
    d, _ = kt.query(xy, k=2, workers=4)
    obs = float(d[:, 1].mean())
    if area_m2 is None:
        hull = shapely.MultiPoint(xy[:: max(1, len(xy) // 1500)]).convex_hull
        area_m2 = max(float(hull.area), 1.0)
    exp = 0.5 / math.sqrt(len(xy) / area_m2)
    return obs / max(exp, 1e-6)


def budget_report(
    spec: dict,
    trees: list[list],
    ground_cover: list[dict],
    reg_tree: cKDTree,
    reg_ids: np.ndarray,
    live_root: Path | None = None,
) -> dict:
    """Compute per-region tree & instance counts and peak within 300 m of any road point."""
    t_xy = (
        np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
        if trees
        else np.empty((0, 2))
    )
    g_xy = (
        np.array([[it["xyz_cm"][0], it["xyz_cm"][1]] for it in ground_cover], dtype=np.float64)
        / 100.0
        if ground_cover
        else np.empty((0, 2))
    )
    t_reg = classify_regions(t_xy, reg_tree, reg_ids)
    g_reg = classify_regions(g_xy, reg_tree, reg_ids)
    t_kt = cKDTree(t_xy) if len(t_xy) else None
    g_kt = cKDTree(g_xy) if len(g_xy) else None

    per_region = {}
    road_all = [np.asarray(r["xyz"], dtype=np.float64)[::25, :2] for r in spec["network"]["roads"]]
    road_all_arr = np.vstack(road_all)

    for rid, rname in enumerate(REGIONS):
        r_pts = np.vstack(
            [
                np.asarray(r["xyz"], dtype=np.float64)[::25, :2]
                for r in spec["network"]["roads"]
                if atlas.LINK_REGIONS[r["key"]] == rname
            ]
        )
        tc = (
            t_kt.query_ball_point(r_pts, 300.0, return_length=True)
            if t_kt
            else np.zeros(len(r_pts), int)
        )
        gc = (
            g_kt.query_ball_point(r_pts, 300.0, return_length=True)
            if g_kt
            else np.zeros(len(r_pts), int)
        )
        per_region[rname] = dict(
            trees=int((t_reg == rid).sum()),
            instances=int((g_reg == rid).sum()),
            palms=int(
                sum(
                    1
                    for it, rg in zip(ground_cover, g_reg, strict=True)
                    if rg == rid and "palm" in it["slug"]
                )
            ),
            trees_300m_median=int(np.median(tc)),
            trees_300m_max=int(tc.max()),
            instances_300m_max=int(gc.max()),
            species=dict(Counter(r[0] for r, rg in zip(trees, t_reg, strict=True) if rg == rid)),
        )

    peak_trees = (
        int(t_kt.query_ball_point(road_all_arr, 300.0, return_length=True).max()) if t_kt else 0
    )
    peak_inst = (
        int(g_kt.query_ball_point(road_all_arr, 300.0, return_length=True).max()) if g_kt else 0
    )
    report = dict(
        total_trees=len(trees),
        total_instances=len(ground_cover),
        peak_trees_300m=peak_trees,
        peak_instances_300m=peak_inst,
        species_total=dict(Counter(r[0] for r in trees)),
        categories_total=dict(Counter(it["cat"] for it in ground_cover)),
        clustering_r_all=round(clark_evans_r(t_xy), 3) if len(t_xy) else 1.0,
        per_region=per_region,
    )
    if live_root is not None and (live_root / "trees.json").exists():
        lt = json.loads((live_root / "trees.json").read_text())
        far_path = live_root / "trees_far.json"
        lf = json.loads(far_path.read_text()) if far_path.exists() else []
        rr = json.loads((live_root / "routes.json").read_text())
        lrp = np.vstack(
            [np.asarray(e["xyz"], dtype=np.float64)[::25, :2] for e in rr["network"]["roads"]]
        )
        l_near_xy = np.array([[t[1], t[2]] for t in lt], dtype=np.float64) / 100.0
        l_all_xy = np.array([[t[1], t[2]] for t in lt + lf], dtype=np.float64) / 100.0
        report["live_world"] = dict(
            near_trees=len(lt),
            far_trees=len(lf),
            total_trees=len(lt) + len(lf),
            near_peak_300m=int(
                cKDTree(l_near_xy).query_ball_point(lrp, 300.0, return_length=True).max()
            ),
            total_peak_300m=int(
                cKDTree(l_all_xy).query_ball_point(lrp, 300.0, return_length=True).max()
            ),
            species_near=dict(Counter(t[0] for t in lt)),
        )
    return report


def scatter(
    out: Path,
    spec: dict,
    sites: dict,
    jade: np.ndarray,
    exclusions=None,
    update_layers: bool = True,
) -> tuple[list[list], list[dict], dict]:
    """Main entry point replacing dress_v2_1.scatter()'s single uniform tree pass."""
    layer_names = (
        "slope",
        "moisture",
        "Rock",
        "Snow",
        "Sand",
        "Heath",
        "Desert",
        "Forest",
        "Grass",
        "crater_lake",
    )
    grids = {
        name: np.fromfile(out / f"{name}.r8", "u1").reshape(SIZE, SIZE) for name in layer_names
    }
    h = (
        np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype(np.float32) - 32768.0
    ) * 0.04
    reg_tree, reg_ids = region_index(spec)
    road_tree = cKDTree(
        np.vstack([np.asarray(r["xyz"], dtype=np.float64)[:, :2] for r in spec["network"]["roads"]])
    )
    jade_tree = cKDTree(jade[:, :2])
    excl = _normalize_exclusions(exclusions, sites)

    trees, _meta = generate_trees(
        spec, sites, jade, h, grids, reg_tree, reg_ids, road_tree, jade_tree, excl
    )
    ground_cover = generate_ground_cover(
        spec, sites, jade, h, grids, trees, reg_tree, reg_ids, jade_tree, excl
    )

    (out / "trees.json").write_text(json.dumps(trees))
    (out / "ground_cover.json").write_text(json.dumps(ground_cover, separators=(",", ":")))

    layer_stats = refine_layers(out, h, spec, sites, trees) if update_layers else {}
    live_root = Path.home() / ".cache/veloverse/world_gen/ride_hub"
    report = budget_report(spec, trees, ground_cover, reg_tree, reg_ids, live_root=live_root)
    report["layer_stats"] = layer_stats
    (out / "plants_report.json").write_text(json.dumps(report, indent=2))
    print(
        f"plants: {len(trees)} trees, {len(ground_cover)} ground cover, "
        f"peak_300m={report['peak_trees_300m']}, R={report['clustering_r_all']}",
        flush=True,
    )
    return trees, ground_cover, report
