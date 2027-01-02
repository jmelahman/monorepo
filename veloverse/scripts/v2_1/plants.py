"""Ecological vegetation, ground cover, canopy/litter, and road-edge export for Inner Sound.

Replaces the uniform random scatter with domain-warped multi-scale stands (large forests,
copses, glades, lone outliers) shaped by terrain folds, gorge walls, streams, lee slopes,
moisture, elevation, sea exposure, and region. Reuses only live-world tree species and
Megascans slugs, keeps palms on Turquoise Cay and the Dune Well oasis, restricts snow
conifers to painted snow, keeps litter strictly inside closed stands with soft broken edges,
exports live-world-format road_dist.png and canopy.png, snapshots base layers so repeated
dress runs are byte-identical, and enforces the live-world tree budget as a hard check.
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
from v2_1 import atlas, baths, city, falls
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

# Budget ceiling anchored to the live world (ride_hub near=1422, near+far=1424 within 300 m).
MAX_TREES_300M = 1422
MAX_TOTAL_TREES = 98843
WINTER_SNOW = 20  # matches make_world_level.WINTER_SNOW
WINTER_REACH = 3  # grid samples (~8.7 m) around stem

# Forest-paint-driven dense regions (Dune Well, Crown, Olive Steps, Cay stay on round-4 rules).
FOREST_DRIVEN_REGIONS = ("Jade Gorge", "Basalt & Steam", "West Shelf", "Lakefront")
FOREST_TARGET_PCT = {
    "Jade Gorge": 75.0,
    "Basalt & Steam": 70.0,
    "West Shelf": 70.0,
    "Lakefront": 50.0,
}
# Exact BEFORE stem counts on Forest>100 within 150 m of a road (Lakefront outside city).
BEFORE_FOREST_150M = {
    "Jade Gorge": 19453,
    "Basalt & Steam": 12897,
    "West Shelf": 24118,
    "Lakefront": 12272,
}

# Live-world texture dimensions and encoding.
DIST_SIZE = 4096
DIST_NEAR = 28.0
CANOPY_SIGMA = 1.6  # ~4.6 m at 2.89 m/sample: closed stands sum high, lone trees stay low
CANOPY_GAIN = 2.0
BASE_LAYERS_DIR = "base_layers"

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

# Per-region ecological parameters tuned for multi-scale woodland following terrain, keeping
# total trees near 86k-94k and peak 300 m strictly under live world (1,422) without random caps.
REGION_CONFIG = {
    "Lakefront": dict(
        base_prob=0.22,
        stand_boost=0.46,
        copse_boost=0.22,
        lone_prob=0.025,
        species_weights=dict(beech=0.52, birch=0.33, pine=0.12, snag=0.03),
        scale_range=(0.74, 1.20),
        max_slope=29.0,
        understory_per_tree=0.95,
    ),
    "Turquoise Cay": dict(
        # Palms only (placed via ground_cover.json); zero forest trees on the white sandbar.
        base_prob=0.0,
        stand_boost=0.0,
        copse_boost=0.0,
        lone_prob=0.0,
        species_weights={},
        scale_range=(0.8, 1.15),
        max_slope=18.0,
        understory_per_tree=0.0,
    ),
    "Dune Well": dict(
        # Open dry dunes with sparse wind-pruned pine copses on raised rims; oasis gets palms.
        base_prob=0.03,
        stand_boost=0.14,
        copse_boost=0.14,
        lone_prob=0.012,
        species_weights=dict(windpine=0.72, pine=0.20, snag=0.08),
        scale_range=(0.56, 0.94),
        max_slope=26.0,
        understory_per_tree=0.35,
    ),
    "Olive Steps": dict(
        # Terraced limestone benches: bands along risers and damp folds with open benches.
        base_prob=0.11,
        stand_boost=0.36,
        copse_boost=0.20,
        lone_prob=0.024,
        species_weights=dict(beech=0.36, windpine=0.38, pine=0.16, birch=0.06, snag=0.04),
        scale_range=(0.58, 1.06),
        max_slope=31.0,
        understory_per_tree=0.55,
    ),
    "Jade Gorge": dict(
        # Dense canyon woods following gorge walls and stream lines, with irregular glades.
        base_prob=0.29,
        stand_boost=0.52,
        copse_boost=0.20,
        lone_prob=0.022,
        species_weights=dict(beech=0.34, birch=0.30, pine=0.31, snag=0.05),
        scale_range=(0.76, 1.30),
        max_slope=38.0,
        understory_per_tree=1.35,
    ),
    "West Shelf": dict(
        # Big Sur coastal folds: real forest inside valleys & lee slopes, open headland tops.
        base_prob=0.16,
        stand_boost=0.46,
        copse_boost=0.22,
        lone_prob=0.026,
        species_weights=dict(windpine=0.54, pine=0.26, beech=0.12, birch=0.04, snag=0.04),
        scale_range=(0.64, 1.14),
        max_slope=34.0,
        understory_per_tree=0.75,
    ),
    "Basalt & Steam": dict(
        # Dark lava tongues interleaved with hardy conifers and restored lakeside wood.
        base_prob=0.14,
        stand_boost=0.40,
        copse_boost=0.22,
        lone_prob=0.024,
        species_weights=dict(pine=0.40, windpine=0.28, birch=0.22, snag=0.10),
        scale_range=(0.60, 1.10),
        max_slope=32.0,
        understory_per_tree=0.65,
    ),
    "The Crown": dict(
        # Spruce/windpine ascending lower shoulders & gullies; bare moorland & snowy summit above.
        base_prob=0.14,
        stand_boost=0.42,
        copse_boost=0.18,
        lone_prob=0.022,
        species_weights=dict(pine=0.50, windpine=0.36, birch=0.04, snag=0.10),
        scale_range=(0.56, 1.08),
        max_slope=34.0,
        understory_per_tree=0.55,
    ),
}


def oasis_centre_m() -> tuple[float, float]:
    """Derive the Dune Well oasis spring centre directly from terrain.oasis on the atlas grid."""
    w = oasis(atlas.X, atlas.Y)
    best = w >= float(w.max()) - 1e-6
    ax = float(atlas.X[best].mean())
    ay = float(atlas.Y[best].mean())
    xy = metres([ax, ay])
    return float(xy[0]), float(xy[1])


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


def _warped_xy(xy: np.ndarray, warp_scale: float = 110.0, amp: float = 48.0) -> np.ndarray:
    """Domain-warp coordinates so stand edges and glades curve organically with no grid look."""
    wx = (fbm(xy, warp_scale, seed=4101, octaves=2) - 0.5) * 2.0 * amp
    wy = (fbm(xy, warp_scale, seed=4117, octaves=2) - 0.5) * 2.0 * amp
    return np.column_stack([xy[:, 0] + wx, xy[:, 1] + wy])


def region_index(spec: dict) -> tuple[cKDTree, np.ndarray]:
    """Build a KDTree over fitted road points mapped to canonical Inner Sound regions."""
    pts = []
    reg = []
    for road in spec["network"]["roads"]:
        key = road["key"]
        rid = REGIONS.index(atlas.LINK_REGIONS[key])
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
    """Collect optional exclusion zones from explicit arg or sites (#1507 cay hook)."""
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
    hit_pts, _ = tree.query(shapely.points(xy), predicate="intersects")
    if len(hit_pts):
        keep[hit_pts] = False
    return keep


def _falls_sightline_geom(sites: dict) -> tuple[np.ndarray | None, shapely.Polygon | None]:
    """Tight cliff-kit footprint and balcony sightline cone for Jade Falls."""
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
    snow_near_w: float,
    exposure: float,
    is_riparian: bool = False,
) -> str:
    """Choose a live-world species; snow conifers ONLY where nearby ground is painted snow."""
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
    if kind != "snag" and snow_near_w >= WINTER_SNOW:
        return "windpine_snow" if kind == "windpine" else "pine_snow"
    return kind


def road_edge_width(
    xy: np.ndarray,
    slope_deg: np.ndarray,
    moisture: np.ndarray,
    sand_w: np.ndarray,
    snow_w: np.ndarray,
) -> tuple[np.ndarray, np.ndarray]:
    """Compute uneven, width-varying road edge zones outside HALF (2.25 m)."""
    n_lo = fbm(xy, 42.0, seed=9101, octaves=3)
    n_hi = fbm(xy, 9.5, seed=9107, octaves=2)
    ragged = 0.65 * n_lo + 0.35 * n_hi
    steep = smooth((slope_deg - 16.0) / 18.0)
    wet = smooth((moisture - 0.35) / 0.45)
    bare = np.clip(np.maximum(sand_w, snow_w) / 200.0, 0.0, 1.0)
    gravel_w = (0.14 + 0.92 * ragged) * (1.0 - 0.35 * bare) + 0.18 * steep
    turf_w = gravel_w + (0.95 + 2.85 * ragged) * (0.55 + 0.45 * wet) * (1.0 - 0.70 * bare)
    return ROAD_HALF + gravel_w, ROAD_HALF + turf_w


def _topographic_fold(h: np.ndarray) -> np.ndarray:
    """Positive in sheltered concave gullies/folds/valleys, negative on exposed ridge crests."""
    coarse = nd.gaussian_filter(h[::4, ::4].astype(np.float32), 8)
    mean_h = nd.zoom(coarse, SIZE / len(coarse), order=1)
    return np.tanh((mean_h - h) / 5.5)


def _lee_exposure(h: np.ndarray) -> np.ndarray:
    """1.0 on sheltered east/south-facing lee slopes, 0.0 on exposed west-facing cliff fronts."""
    _gy, gx = np.gradient(h.astype(np.float32), STEP)
    return smooth((0.15 - gx) / 0.35)


def _load_base_grids(out: Path, info: dict) -> dict[str, np.ndarray]:
    """Read immutable base layer grids so repeated dress_v2_1 runs stay byte-identical."""
    layers = list(info["layers"])
    base_dir = out / BASE_LAYERS_DIR
    # Refresh snapshot only when make_v2_1 rewrote info.json (i.e. extra_layers absent).
    refresh = "extra_layers" not in info or not all((base_dir / f"{n}.r8").exists() for n in layers)
    if refresh:
        base_dir.mkdir(parents=True, exist_ok=True)
        for name in layers:
            raw = (out / f"{name}.r8").read_bytes()
            (base_dir / f"{name}.r8").write_bytes(raw)
    grids = {
        name: np.fromfile(base_dir / f"{name}.r8", "u1").reshape(SIZE, SIZE) for name in layers
    }
    for aux in ("slope", "moisture", "crater_lake"):
        grids[aux] = np.fromfile(out / f"{aux}.r8", "u1").reshape(SIZE, SIZE)
    return grids


def _road_visibility_grid(
    h: np.ndarray,
    spec: dict,
    stride: int = 8,
    eye_h: float = 4.0,
    tree_h: float = 12.0,
    max_dist: float = 950.0,
) -> tuple[np.ndarray, int]:
    """Coarse [0, 1] line-of-sight grid marking slopes visible from roads, climbs, or switchbacks.

    Tests terrain clearance from each active cell to its nearest road viewpoints and to the
    highest nearby road viewpoints (so overlooks like climbs and switchbacks see valley slopes).
    """
    h_c = h[::stride, ::stride].astype(np.float32)
    ch, cw = h_c.shape
    c_step = STEP * stride
    # Build spaced viewpoints along every road (~120 m apart).
    vp_list = []
    for road in spec["network"]["roads"]:
        pts = np.asarray(road["xyz"], dtype=np.float64)
        if len(pts) == 0:
            continue
        vp_list.append(pts[::120, :3])
    vps = np.vstack(vp_list)
    vp_xy = vps[:, :2]
    vp_z = vps[:, 2] + eye_h
    vp_kt = cKDTree(vp_xy)

    # Also track the highest ~30% of viewpoints so elevated climbs contribute overlooks.
    hi_thresh = float(np.percentile(vp_z, 65))
    hi_idx = np.flatnonzero(vp_z >= hi_thresh)
    hi_kt = cKDTree(vp_xy[hi_idx]) if len(hi_idx) else None

    axis_c = (np.arange(ch, dtype=np.float64) * stride - ORIGIN) * STEP
    gx, gy = np.meshgrid(axis_c, axis_c)
    cells = np.column_stack([gx.ravel(), gy.ravel()])
    d_vp, nn_idx = vp_kt.query(cells, k=min(4, len(vps)), workers=4)
    if d_vp.ndim == 1:
        d_vp = d_vp[:, None]
        nn_idx = nn_idx[:, None]
    active = d_vp[:, 0] <= max_dist
    vis_flat = np.zeros(len(cells), dtype=np.float32)
    act_i = np.flatnonzero(active)
    if len(act_i):
        p_xy = cells[act_i]
        p_z = sample(h, p_xy).astype(np.float32) + tree_h
        cand_vp = nn_idx[act_i]  # (M, K)
        if hi_kt is not None:
            hd, h_loc = hi_kt.query(p_xy, k=1, workers=4)
            hi_g = np.where(hd <= max_dist, hi_idx[h_loc], cand_vp[:, 0])
            cand_vp = np.column_stack([cand_vp, hi_g])
        # Vectorized ray clearance check across 9 interior sample fractions.
        fracs = np.linspace(0.1, 0.9, 9, dtype=np.float32)
        seen = np.zeros(len(act_i), dtype=bool)
        for k_col in range(cand_vp.shape[1]):
            vi = cand_vp[:, k_col]
            d_seg = np.hypot(p_xy[:, 0] - vp_xy[vi, 0], p_xy[:, 1] - vp_xy[vi, 1])
            ok = (~seen) & (d_seg <= max_dist)
            if not ok.any():
                continue
            oi = np.flatnonzero(ok)
            v_ok = vi[oi]
            vx, vy, vz = vp_xy[v_ok, 0], vp_xy[v_ok, 1], vp_z[v_ok]
            px, py, pz = p_xy[oi, 0], p_xy[oi, 1], p_z[oi]
            blocked = np.zeros(len(oi), dtype=bool)
            for f in fracs:
                sx = vx + (px - vx) * f
                sy = vy + (py - vy) * f
                lz = vz + (pz - vz) * f + 1.5
                cc = np.clip(np.rint(sx / c_step + ORIGIN / stride).astype(np.int32), 0, cw - 1)
                rr = np.clip(np.rint(sy / c_step + ORIGIN / stride).astype(np.int32), 0, ch - 1)
                blocked |= h_c[rr, cc] > lz
            seen[oi[~blocked]] = True
        vis_flat[act_i] = seen.astype(np.float32)
    vis_c = nd.gaussian_filter(vis_flat.reshape(ch, cw), sigma=1.2)
    return np.clip(vis_c, 0.0, 1.0), stride


def _sample_coarse(grid: np.ndarray, xy: np.ndarray, stride: int) -> np.ndarray:
    """Bilinear sample from a strided landscape grid at (N, 2) world metre coordinates."""
    if len(xy) == 0:
        return np.empty(0, dtype=np.float32)
    gx = xy[:, 0] / (STEP * stride) + ORIGIN / stride
    gy = xy[:, 1] / (STEP * stride) + ORIGIN / stride
    return nd.map_coordinates(grid, [gy, gx], order=1, mode="nearest").astype(np.float32)


def _glade_factor_at(xy: np.ndarray, forest_w: np.ndarray) -> np.ndarray:
    """Continuous [0, 1] glade openness with soft ~18-24 m feathered meadow edges."""
    if len(xy) == 0:
        return np.zeros(0, dtype=np.float32)
    w_xy = _warped_xy(xy, warp_scale=75.0, amp=30.0)
    g_noise = fbm(w_xy, 130.0, seed=5501, octaves=3)
    edge_n = fbm(xy, 22.0, seed=5521, octaves=2)
    g_val = g_noise + 0.14 * (edge_n - 0.5)
    # Soft fade across ~0.09 noise width (~16-24 m); ~18-22% of Forest>100 opens into glades.
    openness = smooth((0.415 - g_val) / 0.09)
    gate = smooth((forest_w - 65.0) / 35.0)
    return np.clip(openness * gate, 0.0, 1.0).astype(np.float32)


def _glade_mask_at(xy: np.ndarray, forest_w: np.ndarray) -> np.ndarray:
    """Boolean mask inside organic meadow glades (~19% of forested ground)."""
    return _glade_factor_at(xy, forest_w) > 0.5


def _basalt_lake_window_lines(spec: dict) -> list[shapely.LineString]:
    """Three framed scenic glade window centrelines from NS toward the crater lake shore."""
    ns = next((r for r in spec["network"]["roads"] if r["key"] == "NS"), None)
    if ns is None:
        return []
    line = np.asarray(ns["xyz"], dtype=np.float64)[:, :2]
    cd = _crater_distance_world(line)
    near = np.flatnonzero(cd < 210.0)
    if len(near) < 10:
        return []
    lake_centre = metres([156, 87])
    segs = []
    # Three distinct spaced openings (~52 m wide) framing the lake with closed forest between.
    for frac in (0.16, 0.50, 0.84):
        p = line[near[int(frac * (len(near) - 1))]]
        to_lake = lake_centre - p
        to_lake /= max(np.linalg.norm(to_lake), 1e-6)
        end = p + to_lake * 240.0
        segs.append(shapely.LineString([p, end]))
    return segs


def _basalt_lake_window_factor(xy: np.ndarray, spec: dict) -> np.ndarray:
    """Soft [0, 1] opening factor for the 3 framed Basalt lake-view windows."""
    segs = _basalt_lake_window_lines(spec)
    if not segs or len(xy) == 0:
        return np.zeros(len(xy), dtype=np.float32)
    pts = shapely.points(xy)
    d = np.full(len(xy), 999.0, dtype=np.float64)
    for seg in segs:
        d = np.minimum(d, shapely.distance(pts, seg))
    return smooth((34.0 - d) / 16.0).astype(np.float32)


def _basalt_lake_windows(spec: dict) -> list:
    """Three framed scenic glade windows from NS toward the crater lake shore."""
    return [seg.buffer(26.0) for seg in _basalt_lake_window_lines(spec)]


def _prune_unseen_for_budget(
    trees: list[list],
    spec: dict,
    road_tree: cKDTree,
    vis_grid: np.ndarray,
    vis_stride: int,
    cap_300m: int = MAX_TREES_300M - 16,
) -> list[list]:
    """Deterministically thin over-budget 300 m pockets without cutting straight ribbon edges.

    Combines gradual 90-280 m road distance, road line-of-sight visibility, and organic patch
    noise so slopes visible from climbs/switchbacks survive while unseen outer woods thin softly.
    """
    if not trees:
        return trees
    xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    d_road = road_tree.query(xy, workers=4)[0]
    vis = _sample_coarse(vis_grid, xy, vis_stride)
    patch = fbm(xy, 95.0, seed=7103, octaves=2)
    # Deterministic per-tree hash jitter in [0, 1] to spread thinning smoothly.
    h_jitter = _value_noise(xy * 3.7, 1.0, seed=7121)
    # Higher drop_score = thinned earlier inside over-budget 300 m pockets.
    dist_t = np.clip((d_road - 85.0) / 185.0, 0.0, 1.4)
    drop_score = dist_t + 0.72 * (1.0 - vis) + 0.85 * patch + 0.40 * h_jitter
    # Keep immediate roadside verge trees strongly protected inside 35 m.
    drop_score -= 0.55 * smooth((42.0 - d_road) / 28.0)

    road_pts = np.vstack(
        [np.asarray(r["xyz"], dtype=np.float64)[::25, :2] for r in spec["network"]["roads"]]
    )
    alive = np.ones(len(trees), dtype=bool)
    for _ in range(18):
        idx_alive = np.flatnonzero(alive)
        kt = cKDTree(xy[idx_alive])
        counts = kt.query_ball_point(road_pts, 300.0, return_length=True)
        hot = np.flatnonzero(counts > cap_300m)
        if not len(hot):
            break
        to_drop: set[int] = set()
        for h_i in hot:
            members = kt.query_ball_point(road_pts[h_i], 300.0)
            excess = len(members) - cap_300m
            if excess <= 0:
                continue
            global_m = idx_alive[members]
            order = np.lexsort((global_m, -drop_score[global_m]))
            for gi in global_m[order[:excess]]:
                to_drop.add(int(gi))
        if not to_drop:
            break
        for gi in to_drop:
            alive[gi] = False
    return [r for r, a in zip(trees, alive, strict=True) if a]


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
    city_polys: list,
) -> tuple[list[list], dict]:
    """Generate trees in two ecological passes:

    1. Keep Dune Well, The Crown, and Olive Steps on the multi-scale round-4 rules.
    2. Fill Forest.r8 in Jade Gorge, Basalt & Steam, West Shelf, and Lakefront at BEFORE's
       closed-stand interior spacing (~5.5 m), with frayed 10-20 m edges, 15-25% organic glades
       (also painted meadow Grass in refine_layers), and 3 framed lake windows along NS.
    """
    rng = np.random.default_rng(1508)
    slope = grids["slope"].astype(np.float32) * (90.0 / 255.0)
    moisture = grids["moisture"].astype(np.float32) / 255.0
    snow_g = grids["Snow"].astype(np.float32)
    snow_near = nd.maximum_filter(snow_g, size=2 * WINTER_REACH + 1)
    sand_g = grids["Sand"].astype(np.float32)
    desert_g = grids["Desert"].astype(np.float32)
    rock_g = grids["Rock"].astype(np.float32)
    forest_g = grids["Forest"].astype(np.float32)
    crater_g = grids["crater_lake"].astype(np.float32)
    fold_g = _topographic_fold(h)
    lee_g = _lee_exposure(h)
    vis_grid, vis_stride = _road_visibility_grid(h, spec)

    min_xy = -ORIGIN * STEP
    max_xy = ORIGIN * STEP
    all_trees: list[list] = []

    # --- Pass A: Dune Well, The Crown, Olive Steps (unchanged round-4 ecology) ---
    cell_a = 8.0
    xs = np.arange(min_xy, max_xy, cell_a)
    ys = np.arange(min_xy, max_xy, cell_a)
    gx, gy = np.meshgrid(xs, ys)
    cand = np.column_stack([gx.ravel(), gy.ravel()])
    cand += rng.uniform(-0.48 * cell_a, 0.48 * cell_a, size=cand.shape)
    d_road = road_tree.query(cand, workers=4)[0]
    cand = cand[(d_road > 6.0) & (d_road < 292.0)]
    regs = classify_regions(cand, reg_tree, reg_ids)
    keep_a = np.isin(regs, [REGIONS.index(r) for r in ("Dune Well", "The Crown", "Olive Steps")])
    cand = cand[keep_a]
    regs = regs[keep_a]

    alt = sample(h, cand)
    slp = sample(slope, cand)
    moist = sample(moisture, cand)
    rock = sample(rock_g, cand)
    snow_w = sample(snow_g, cand)
    snow_n = sample(snow_near, cand)
    sand = sample(sand_g, cand)
    desert = sample(desert_g, cand)
    lake = sample(crater_g, cand)
    fold = sample(fold_g, cand)
    exp = _sea_exposure(cand, h)
    tl = _treeline_height(cand, h, moist)
    j_dist, _ = jade_tree.query(cand, workers=4)
    c_dist = _crater_distance_world(cand)

    w_macro = _warped_xy(cand, warp_scale=130.0, amp=58.0)
    stand_field = fbm(w_macro, 230.0, seed=2101, octaves=3)
    glade_field = fbm(_warped_xy(cand, warp_scale=70.0, amp=26.0), 105.0, seed=2203, octaves=3)
    copse_field = fbm(cand, 42.0, seed=2309, octaves=2)
    edge_ragged = fbm(cand, 19.0, seed=2411, octaves=2)
    large_stand = smooth((stand_field + 0.14 * (edge_ragged - 0.5) - 0.44) / 0.19)
    glade_cut = smooth((glade_field - 0.34) / 0.14)
    small_copse = smooth((copse_field + 0.18 * (edge_ragged - 0.5) - 0.59) / 0.12)
    fold_aff = smooth((fold + 0.12) / 0.45)
    stream_band = smooth((150.0 - j_dist) / 110.0)

    probs = np.zeros(len(cand), dtype=np.float64)
    max_slp = np.zeros(len(cand), dtype=np.float64)
    for rname in ("Dune Well", "Olive Steps", "The Crown"):
        rid = REGIONS.index(rname)
        m = regs == rid
        if not m.any():
            continue
        cfg = REGION_CONFIG[rname]
        max_slp[m] = cfg["max_slope"]
        terrain_mod = 0.72 + 0.55 * fold_aff[m]
        if rname == "Olive Steps":
            riser = smooth((slp[m] - 7.0) / 14.0) * smooth((32.0 - slp[m]) / 10.0)
            terrain_mod = 0.46 + 0.62 * riser + 0.45 * fold_aff[m]
        elif rname == "The Crown":
            terrain_mod = 0.52 + 0.52 * fold_aff[m] + 0.25 * stream_band[m]
        stand_p = (cfg["base_prob"] + cfg["stand_boost"] * large_stand[m]) * glade_cut[m]
        copse_p = cfg["copse_boost"] * small_copse[m]
        raw_p = (stand_p * terrain_mod) + copse_p * (0.6 + 0.4 * fold_aff[m]) + cfg["lone_prob"]
        raw_p *= 0.62 + 0.55 * moist[m]
        raw_p *= smooth((tl[m] + 18.0 - alt[m]) / 70.0)
        probs[m] = np.clip(raw_p * 0.58, 0.0, 0.68)

    valid_a = (
        (alt >= 3.2)
        & (lake < 100.0)
        & (~_cay_mask(cand))
        & (sand < 115.0)
        & (desert < 125.0)
        & (rock < 200.0)
        & (snow_w < 145.0)
        & (slp <= max_slp)
        & (alt <= tl + 22.0)
    )
    picked_a = np.flatnonzero(valid_a & (rng.random(len(cand)) < probs))
    for i in picked_a:
        cx, cy = float(cand[i, 0]), float(cand[i, 1])
        cz = float(alt[i])
        rname = REGIONS[int(regs[i])]
        cfg = REGION_CONFIG[rname]
        is_riparian = bool((j_dist[i] < 65.0 and cz < 190.0) or (c_dist[i] < 60.0))
        kind = _species_choice(
            rng,
            cfg["species_weights"],
            cz,
            float(tl[i]),
            float(snow_n[i]),
            float(exp[i]),
            is_riparian=is_riparian,
        )
        s_lo, s_hi = cfg["scale_range"]
        interior = float(large_stand[i] * glade_cut[i])
        stunt = 1.0 - 0.36 * float(smooth((cz - (float(tl[i]) - 90.0)) / 90.0))
        sc = float(np.clip(rng.uniform(s_lo, s_hi) * (0.76 + 0.28 * interior) * stunt, 0.42, 1.42))
        if kind == "snag":
            sc = min(sc, 0.95)
        sink = 0.35 + 0.55 * math.tan(math.radians(min(float(slp[i]), 42.0))) * sc
        all_trees.append(
            [
                kind,
                round(cx * 100),
                round(cy * 100),
                round((cz - sink) * 100),
                int(rng.integers(360)),
                round(sc, 2),
            ]
        )

    # --- Pass B: Forest-paint-driven closed stands in Jade, Basalt, West Shelf, Lakefront ---
    # Fill Forest.r8 well past 150 m (out to 620 m on visible slopes) with a gradual organic
    # taper from 120 to 260 m boosted by road line-of-sight, so stands end where the paint or
    # land ends instead of forming a sharp ribbon parallel to the road.
    rng_b = np.random.default_rng(1518)
    cell_b = 8.4
    xs_b = np.arange(min_xy, max_xy, cell_b)
    ys_b = np.arange(min_xy, max_xy, cell_b)
    gxb, gyb = np.meshgrid(xs_b, ys_b)
    cb = np.column_stack([gxb.ravel(), gyb.ravel()])
    cb += rng_b.uniform(-0.48 * cell_b, 0.48 * cell_b, size=cb.shape)
    db_road = road_tree.query(cb, workers=4)[0]
    cb = cb[(db_road > 6.5) & (db_road < 620.0)]
    fw_pre = sample(forest_g, cb)
    keep_fw = fw_pre > 22.0
    cb = cb[keep_fw]
    reg_b = classify_regions(cb, reg_tree, reg_ids)
    keep_b = np.isin(reg_b, [REGIONS.index(r) for r in FOREST_DRIVEN_REGIONS])
    cb = cb[keep_b]
    reg_b = reg_b[keep_b]
    db_road = road_tree.query(cb, workers=4)[0]

    alt_b = sample(h, cb)
    slp_b = sample(slope, cb)
    moist_b = sample(moisture, cb)
    rock_b = sample(rock_g, cb)
    snow_wb = sample(snow_g, cb)
    snow_nb = sample(snow_near, cb)
    sand_b = sample(sand_g, cb)
    desert_b = sample(desert_g, cb)
    lake_b = sample(crater_g, cb)
    fw_b = sample(forest_g, cb)
    lee_b = sample(lee_g, cb)
    vis_b = _sample_coarse(vis_grid, cb, vis_stride)
    exp_b = _sea_exposure(cb, h)
    tl_b = _treeline_height(cb, h, moist_b)
    jb_dist, _ = jade_tree.query(cb, workers=4)
    cb_dist = _crater_distance_world(cb)

    # Frayed forest edges (10-20 m domain-warped boundary around Forest.r8).
    fray_noise = fbm(_warped_xy(cb, warp_scale=28.0, amp=11.0), 34.0, seed=6203, octaves=2)
    forest_edge = smooth((fw_b + 58.0 * (fray_noise - 0.5) - 72.0) / 52.0)
    glade_f = _glade_factor_at(cb, fw_b)
    # 3 framed scenic windows along NS toward the crater lake (soft edges).
    win_f = _basalt_lake_window_factor(cb, spec)

    # Strict forest-paint + no-rock rule so trees fill dark forest floor, not bare rock.
    valid_b = (
        (alt_b >= 3.2)
        & (lake_b < 100.0)
        & (~_cay_mask(cb))
        & (sand_b < 95.0)
        & (desert_b < 95.0)
        & (rock_b < 155.0)
        & (snow_wb < 130.0)
        & (slp_b <= 36.0)
        & (alt_b <= tl_b + 20.0)
    )
    # Gradual 120 -> 260 m taper with warped edge and line-of-sight boost for visible slopes.
    taper_warp = fbm(_warped_xy(cb, warp_scale=85.0, amp=35.0), 140.0, seed=6251, octaves=2)
    d_eff = db_road + 70.0 * (taper_warp - 0.5)
    near_taper = 0.72 * (1.0 - smooth((d_eff - 115.0) / 145.0))
    far_floor = 0.08 * smooth((560.0 - d_eff) / 250.0)
    vis_boost = 0.31 * vis_b * smooth((540.0 - d_eff) / 260.0)
    dist_weight = np.clip(np.maximum(near_taper + far_floor, vis_boost), 0.0, 0.74)
    # Soft fade inside glades & lake windows (no harsh boolean cuts).
    prob_b = forest_edge * dist_weight * (1.0 - glade_f) * (1.0 - win_f)
    # Rare lone outlier just off forest edge on sheltered grass/lee slopes.
    outlier_b = (fw_b > 22.0) & (fw_b <= 72.0) & (lee_b > 0.35) & (fbm(cb, 26.0, 6299, 2) > 0.72)
    prob_b = np.where(
        outlier_b, np.maximum(prob_b, 0.18 * smooth((420.0 - db_road) / 220.0)), prob_b
    )
    picked_b = np.flatnonzero(valid_b & (rng_b.random(len(cb)) < prob_b))

    for i in picked_b:
        cx, cy = float(cb[i, 0]), float(cb[i, 1])
        cz = float(alt_b[i])
        rname = REGIONS[int(reg_b[i])]
        cfg = REGION_CONFIG[rname]
        is_riparian = bool((jb_dist[i] < 65.0 and cz < 190.0) or (cb_dist[i] < 60.0))
        kind = _species_choice(
            rng_b,
            cfg["species_weights"],
            cz,
            float(tl_b[i]),
            float(snow_nb[i]),
            float(exp_b[i]),
            is_riparian=is_riparian,
        )
        s_lo, s_hi = cfg["scale_range"]
        interior = float(forest_edge[i])
        stunt = 1.0 - 0.34 * float(smooth((cz - (float(tl_b[i]) - 90.0)) / 90.0))
        sc = float(
            np.clip(rng_b.uniform(s_lo, s_hi) * (0.78 + 0.26 * interior) * stunt, 0.44, 1.42)
        )
        if kind == "snag":
            sc = min(sc, 0.95)
        sink = 0.35 + 0.55 * math.tan(math.radians(min(float(slp_b[i]), 42.0))) * sc
        all_trees.append(
            [
                kind,
                round(cx * 100),
                round(cy * 100),
                round((cz - sink) * 100),
                int(rng_b.integers(360)),
                round(sc, 2),
            ]
        )

    # Flanking groves on both Jade Falls hillside shoulders to blend the rock kit into the hills.
    wf_pool, _ = _falls_sightline_geom(sites)
    if wf_pool is not None:
        for dx, dy, rad, n_st in (
            (-78, -68, 24, 16),
            (-96, -120, 26, 18),
            (68, -14, 24, 16),
            (108, -12, 28, 18),
            (148, -28, 28, 16),
            (92, 42, 22, 12),
        ):
            fx, fy = wf_pool[0] + dx, wf_pool[1] + dy
            rr = rng.rayleigh(rad * 0.48, size=n_st)
            aa = rng.uniform(0, 2 * np.pi, size=n_st)
            pts = np.column_stack([fx + rr * np.cos(aa), fy + rr * np.sin(aa)])
            pz = sample(h, pts)
            pslp = sample(slope, pts)
            psnw = sample(snow_near, pts)
            for k in range(n_st):
                if pz[k] > 35.0 and pslp[k] < 44.0:
                    kind = str(rng.choice(["pine", "birch", "windpine"], p=[0.52, 0.28, 0.20]))
                    if psnw[k] >= WINTER_SNOW:
                        kind = "windpine_snow" if kind == "windpine" else "pine_snow"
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

    all_trees = _filter_all_clearances(
        all_trees, spec, sites, jade_tree, jade, extra_exclusions, city_polys
    )
    if all_trees and "Verge" in grids:
        xy = np.array([row[1:3] for row in all_trees]) / 100
        dry = sample(grids["Verge"], xy)
        all_trees = [row for row, w in zip(all_trees, dry, strict=True) if not w]
    # Deterministic visibility + patch pruning for 300 m peak cap (no straight ribbon cuts).
    all_trees = _prune_unseen_for_budget(all_trees, spec, road_tree, vis_grid, vis_stride)
    validate_budget(all_trees, spec)
    return all_trees, {"woodland_mode": "forest_paint_los_taper_soft_edges"}


def validate_budget(trees: list[list], spec: dict) -> int:
    """Hard failing check: generator must stay within live-world budget without random drops."""
    if len(trees) > MAX_TOTAL_TREES:
        raise ValueError(
            f"Tree count {len(trees)} exceeds budget cap {MAX_TOTAL_TREES}; tune region density"
        )
    if not trees:
        return 0
    xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    road_pts = np.vstack(
        [np.asarray(r["xyz"], dtype=np.float64)[::25, :2] for r in spec["network"]["roads"]]
    )
    peak = int(cKDTree(xy).query_ball_point(road_pts, 300.0, return_length=True).max())
    if peak > MAX_TREES_300M:
        raise ValueError(
            f"Peak 300 m tree count {peak} exceeds live-world cap {MAX_TREES_300M}; tune density"
        )
    return peak


def city_footprints(h: np.ndarray, spec: dict) -> list:
    """Collect Lakefront city's exact footprints from city.py without modifying city.py."""

    class _FootprintPlan(city.Plan):
        def __init__(self, height, route_spec):
            super().__init__(height, route_spec)
            self.footprints = []

        def add(self, key, xy, z, yaw=0, scale=1, span=None):
            sc = (scale,) * 3 if np.isscalar(scale) else scale
            sp = city.KIT[key][1:3] if span is None else span
            pos = self.origin + xy
            centre = pos + city.axes(yaw)[0] * sp[0] / 2 if key.startswith("pier_") else pos
            self.footprints.append(city.footprint(centre, yaw, *(np.array(sp) * sc[:2])))
            if key in ("606_retaining_wall_brick", "606_planter_box"):
                wall = key == "606_retaining_wall_brick"
                bed = xy + city.axes(yaw)[1] * (0.78 if wall else 0)
                self.footprints.append(city.footprint(self.origin + bed, yaw, 2.61, 0.828))

        def slab(self, xy, z, w, d, depth=0.85, yaw=0, paint="concrete"):
            self.footprints.append(city.footprint(self.origin + xy, yaw, w, d))

    plan = _FootprintPlan(h, spec)
    plan.blocks()
    plan.trails()
    plan.park()
    plan.marina()
    return plan.footprints


def _filter_all_clearances(
    trees: list[list],
    spec: dict,
    sites: dict,
    jade_tree: cKDTree,
    jade: np.ndarray,
    extra_exclusions: list,
    city_polys: list,
) -> list[list]:
    """Keep roads, bridges, pads, river, lake, cay, baths, city footprints, and #1507 clear."""
    if not trees:
        return []
    xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    jd, jidx = jade_tree.query(xy, workers=4)
    keep = jd > (jade[jidx, 3] / 2.0 + 4.5)
    keep &= _crater_distance_world(xy) > 10.0
    keep &= ~_cay_mask(xy)
    corridors = _road_corridors(spec, sites)
    reach = np.array([CROWN[r[0]] * r[5] for r in trees], dtype=np.float64) + ROAD_HALF + 0.5
    _, rd = shapely.STRtree(corridors).query_nearest(
        shapely.points(xy), return_distance=True, all_matches=False
    )
    keep &= rd > reach
    if city_polys:
        crown = np.array([CROWN[r[0]] * r[5] for r in trees], dtype=np.float64)
        _, cd = shapely.STRtree(city_polys).query_nearest(
            shapely.points(xy), return_distance=True, all_matches=False
        )
        keep &= cd > crown
    keep &= _build_exclusion_mask(xy, _landmark_clear_geoms(sites))
    keep &= _build_exclusion_mask(xy, extra_exclusions)
    out = [r for r, k in zip(trees, keep, strict=True) if k]
    return baths.clear_trees(out)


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
    city_polys: list,
) -> list[dict]:
    """Generate clustered ground-cover instances reusing live-world Megascans slugs."""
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
            continue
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

    ox, oy = oasis_centre_m()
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

    # 8. Dry dune pocket clumps.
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

    # 9. Uneven road-edge grass/gravel transition tufts.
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
    if "Verge" in grids:
        # Managed sand has its own surveyed palms, marram and wet margins.
        keep &= sample(grids["Verge"], xy) == 0
    keep &= _crater_distance_world(xy) > 2.5
    keep &= _build_exclusion_mask(xy, extra_exclusions)
    if city_polys:
        keep &= _build_exclusion_mask(xy, city_polys)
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
    out: Path,
    info: dict,
    base_grids: dict[str, np.ndarray],
    spec: dict,
    sites: dict,
    trees: list,
    h: np.ndarray | None = None,
) -> dict[str, float]:
    """Write idempotent Dirt/Litter/updated layers, canopy.png, and road_dist.png from base."""
    layers = list(info["layers"])
    data = {name: base_grids[name].astype(np.float32).copy() for name in layers}
    slope = base_grids["slope"].astype(np.float32) * (90.0 / 255.0)
    moisture = base_grids["moisture"].astype(np.float32) / 255.0
    if h is None:
        h = (
            np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype(np.float32) - 32768.0
        ) * 0.04

    # 1. Remove lawn (Grass) from Sand/Desert beach & dune pixels.
    if "Grass" in data and "Sand" in data and "Desert" in data:
        sand_dom = smooth((data["Sand"] - 45.0) / 70.0)
        desert_dom = smooth((data["Desert"] - 50.0) / 70.0)
        no_lawn = np.clip(np.maximum(sand_dom, desert_dom), 0.0, 1.0)
        moved = data["Grass"] * no_lawn
        data["Grass"] -= moved
        to_sand = np.where(data["Sand"] >= data["Desert"], moved, 0.0)
        data["Sand"] += to_sand
        data["Desert"] += moved - to_sand

    # 2. Blend smooth bare grey Rock beside Jade Falls shoulders into mossy Forest/scree.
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
        soft_mask = (
            smooth((dist_f - 28.0) / 25.0)
            * smooth((185.0 - dist_f) / 60.0)
            * smooth((37.0 - slope[r0:r1, c0:c1]) / 12.0)
        )
        moved_r = data["Rock"][r0:r1, c0:c1] * soft_mask * 0.72
        data["Rock"][r0:r1, c0:c1] -= moved_r
        data["Forest"][r0:r1, c0:c1] += moved_r

    # 2b. Paint meadow (Grass) into organic glades and Basalt lake-view windows with soft edges.
    if "Forest" in data and "Grass" in data:
        fr_r, fr_c = np.nonzero(data["Forest"] > 50.0)
        if len(fr_r):
            axis_g = (np.arange(SIZE, dtype=np.float32) - ORIGIN) * STEP
            g_xy = np.column_stack([axis_g[fr_c], axis_g[fr_r]])
            open_f = _glade_factor_at(g_xy, data["Forest"][fr_r, fr_c])
            win_f = _basalt_lake_window_factor(g_xy, spec)
            soft_open = np.maximum(open_f, win_f)
            mv_g = data["Forest"][fr_r, fr_c] * (soft_open * 0.96)
            data["Forest"][fr_r, fr_c] -= mv_g
            data["Grass"][fr_r, fr_c] += mv_g

    # 3. Canopy map & soft-edged bare-forest repaint (no dark floor left empty past ~15 m).
    stem_grid = np.zeros((SIZE, SIZE), dtype=np.float32)
    stem_mask = np.zeros((SIZE, SIZE), dtype=bool)
    for kind, x_cm, y_cm, _z, _yaw, scale in trees:
        c = round(x_cm / 100.0 / STEP + ORIGIN)
        r = round(y_cm / 100.0 / STEP + ORIGIN)
        if 0 <= r < SIZE and 0 <= c < SIZE:
            stem_mask[r, c] = True
            if kind != "snag":
                stem_grid[r, c] += max(float(scale), 0.5)

    # Repaint remaining bare Forest weight smoothly into meadow (Grass) or Heath so no dark
    # forest floor sits empty outside actual stands or beyond the thinned outer fringe.
    if "Forest" in data and "Grass" in data and "Heath" in data and stem_mask.any():
        d_stem = nd.distance_transform_edt(~stem_mask).astype(np.float32) * STEP
        bf_r, bf_c = np.nonzero((data["Forest"] > 20.0) & (d_stem > 5.5))
        if len(bf_r):
            axis_b = (np.arange(SIZE, dtype=np.float32) - ORIGIN) * STEP
            b_xy = np.column_stack([axis_b[bf_c], axis_b[bf_r]])
            edge_n = (fbm(b_xy, 28.0, seed=7309, octaves=2) - 0.5) * 4.5
            bare_t = smooth((d_stem[bf_r, bf_c] + edge_n - 8.0) / 5.5)
            h_loc = h[bf_r, bf_c]
            m_loc = moisture[bf_r, bf_c]
            s_loc = slope[bf_r, bf_c]
            heath_share = np.clip(
                0.55 * smooth((h_loc - 125.0) / 110.0)
                + 0.35 * smooth((0.48 - m_loc) / 0.25)
                + 0.25 * smooth((s_loc - 18.0) / 14.0),
                0.0,
                0.85,
            )
            mv_f = data["Forest"][bf_r, bf_c] * bare_t
            data["Forest"][bf_r, bf_c] -= mv_f
            data["Heath"][bf_r, bf_c] += mv_f * heath_share
            data["Grass"][bf_r, bf_c] += mv_f * (1.0 - heath_share)

    dense = nd.gaussian_filter(stem_grid, CANOPY_SIGMA) * (2.0 * math.pi * CANOPY_SIGMA**2)
    cover = 1.0 - np.exp(-dense / CANOPY_GAIN)
    canopy_img = np.zeros((DIST_SIZE, DIST_SIZE), dtype=np.uint8)
    canopy_img[:SIZE, :SIZE] = np.rint(np.clip(cover, 0.0, 1.0) * 255.0).astype(np.uint8)
    Image.fromarray(canopy_img, "L").save(out / "canopy.png")

    # Local multi-tree stand gate: a lone tree scores well under 0.5 -> zero litter underneath.
    stand_sigma = 4.2
    local_stems = nd.gaussian_filter(stem_grid, stand_sigma) * (2.0 * math.pi * stand_sigma**2)
    stand_gate = smooth((local_stems - 3.2) / 3.2)
    # Break litter edges organically with deterministic multi-scale noise (no hard dark rings).
    axis_f = (np.arange(SIZE, dtype=np.float32) - ORIGIN) * STEP
    rows_l, cols_l = np.nonzero((cover > 0.28) & (stand_gate > 0.02))
    litter_share = np.zeros((SIZE, SIZE), dtype=np.float32)
    if len(rows_l):
        l_xy = np.column_stack([axis_f[cols_l], axis_f[rows_l]])
        l_noise = fbm(l_xy, 24.0, seed=7717, octaves=2)
        raw_l = cover[rows_l, cols_l] * stand_gate[rows_l, cols_l] * (0.55 + 0.85 * l_noise)
        litter_share[rows_l, cols_l] = smooth((raw_l - 0.34) / 0.44) * 0.80

    # 4. Road distance map (RGBA, live-world encoding).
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
    if "Verge" in data:
        edge_band *= 1.0 - data["Verge"][rows[hit], cols[hit]] / 255.0
    dirt = np.zeros((SIZE, SIZE), dtype=np.float32)
    dirt[rows[hit], cols[hit]] = np.clip(edge_band, 0.0, 0.9) * 255.0

    road_exact = np.full((SIZE, SIZE), DIST_NEAR, dtype=np.float32)
    road_exact[rows[hit], cols[hit]] = dists[hit]
    litter = np.zeros((SIZE, SIZE), dtype=np.float32)
    for lname, gate in (
        ("Forest", litter_share),
        ("Grass", litter_share * smooth((road_exact - 4.8) / 2.6)),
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

    # Record extra_layers deterministically without mutating base info["layers"].
    info_out = dict(info)
    info_out["extra_layers"] = ["Dirt", "Litter"]
    info_out["road_maps"] = ["road_dist.png", "canopy.png"]
    (out / "info.json").write_text(json.dumps(info_out, separators=(",", ":")))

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


def bare_forest_report(
    final_forest: np.ndarray,
    trees: list[list],
    reg_tree: cKDTree,
    reg_ids: np.ndarray,
    stride: int = 3,
) -> dict[str, float]:
    """Percent of final Forest.r8 > 100 pixels with no tree stem within 15 m per region."""
    stem_mask = np.zeros((SIZE, SIZE), dtype=bool)
    for _kind, x_cm, y_cm, _z, _yaw, _scale in trees:
        c = round(x_cm / 100.0 / STEP + ORIGIN)
        r = round(y_cm / 100.0 / STEP + ORIGIN)
        if 0 <= r < SIZE and 0 <= c < SIZE:
            stem_mask[r, c] = True
    d_stem = nd.distance_transform_edt(~stem_mask).astype(np.float32) * STEP
    fr_r, fr_c = np.nonzero(final_forest[::stride, ::stride] > 100)
    fr_r *= stride
    fr_c *= stride
    axis = (np.arange(SIZE, dtype=np.float64) - ORIGIN) * STEP
    xy = np.column_stack([axis[fr_c], axis[fr_r]])
    regs = classify_regions(xy, reg_tree, reg_ids)
    bare = d_stem[fr_r, fr_c] > 15.0
    out = {}
    for rname in FOREST_DRIVEN_REGIONS:
        rid = REGIONS.index(rname)
        m = regs == rid
        out[rname] = round(float(bare[m].mean() * 100.0), 2) if m.any() else 0.0
    return out


def forest_target_report(
    spec: dict,
    trees: list[list],
    base_forest: np.ndarray,
    reg_tree: cKDTree,
    reg_ids: np.ndarray,
    city_polys: list,
) -> dict:
    """Measure forest-paint stems within 150 m of a road vs BEFORE targets."""
    xy = (
        np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
        if trees
        else np.empty((0, 2))
    )
    road_pts = np.vstack(
        [np.asarray(r["xyz"], dtype=np.float64)[:, :2] for r in spec["network"]["roads"]]
    )
    d_r = cKDTree(road_pts).query(xy, workers=4)[0] if len(xy) else np.empty(0)
    fw = sample(base_forest, xy) if len(xy) else np.empty(0)
    regs = classify_regions(xy, reg_tree, reg_ids)
    out_city = np.ones(len(xy), dtype=bool)
    if city_polys and len(xy):
        _, cd = shapely.STRtree(city_polys).query_nearest(
            shapely.points(xy), return_distance=True, all_matches=False
        )
        out_city = cd > 0.0
    out = {}
    for rname in FOREST_DRIVEN_REGIONS:
        rid = REGIONS.index(rname)
        m = (regs == rid) & (fw > 100) & (d_r <= 150.0)
        if rname == "Lakefront":
            m &= out_city
        count = int(m.sum())
        before = BEFORE_FOREST_150M[rname]
        pct = round(100.0 * count / before, 1) if before else 0.0
        pts_r = xy[m]
        nn = float(cKDTree(pts_r).query(pts_r, k=2)[0][:, 1].mean()) if len(pts_r) > 2 else 0.0
        out[rname] = dict(
            count_150m=count,
            before_150m=before,
            pct_of_before=pct,
            target_pct=FOREST_TARGET_PCT[rname],
            mean_nn_m=round(nn, 2),
        )
    return out


def budget_report(
    spec: dict,
    trees: list[list],
    ground_cover: list[dict],
    reg_tree: cKDTree,
    reg_ids: np.ndarray,
    live_root: Path | None = None,
    forest_targets: dict | None = None,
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
        forest_targets=forest_targets or {},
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
    info = json.loads((out / "info.json").read_text())
    grids = _load_base_grids(out, info)
    h = (
        np.fromfile(out / "height.r16", "<u2").reshape(SIZE, SIZE).astype(np.float32) - 32768.0
    ) * 0.04
    reg_tree, reg_ids = region_index(spec)
    road_tree = cKDTree(
        np.vstack([np.asarray(r["xyz"], dtype=np.float64)[:, :2] for r in spec["network"]["roads"]])
    )
    jade_tree = cKDTree(jade[:, :2])
    excl = _normalize_exclusions(exclusions, sites)
    city_polys = city_footprints(h, spec)

    trees, _meta = generate_trees(
        spec, sites, jade, h, grids, reg_tree, reg_ids, road_tree, jade_tree, excl, city_polys
    )
    ground_cover = generate_ground_cover(
        spec, sites, jade, h, grids, trees, reg_tree, reg_ids, jade_tree, excl, city_polys
    )

    (out / "trees.json").write_text(json.dumps(trees))
    (out / "ground_cover.json").write_text(json.dumps(ground_cover, separators=(",", ":")))

    layer_stats = refine_layers(out, info, grids, spec, sites, trees, h=h) if update_layers else {}
    ftargets = forest_target_report(spec, trees, grids["Forest"], reg_tree, reg_ids, city_polys)
    final_forest = (
        np.fromfile(out / "Forest.r8", "u1").reshape(SIZE, SIZE)
        if update_layers
        else grids["Forest"]
    )
    bare_15m = bare_forest_report(final_forest, trees, reg_tree, reg_ids)
    # Distance-band summary to monitor smooth 120-260+ m tapering.
    t_xy = (
        np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
        if trees
        else np.empty((0, 2))
    )
    d_rt = road_tree.query(t_xy, workers=4)[0] if len(t_xy) else np.empty(0)
    band_edges = ((0, 60), (60, 120), (120, 150), (150, 200), (200, 260), (260, 400), (400, 999))
    dist_bands = {f"{lo}-{hi}": int(((d_rt >= lo) & (d_rt < hi)).sum()) for lo, hi in band_edges}
    live_root = Path.home() / ".cache/veloverse/world_gen/ride_hub"
    report = budget_report(
        spec,
        trees,
        ground_cover,
        reg_tree,
        reg_ids,
        live_root=live_root,
        forest_targets=ftargets,
    )
    report["layer_stats"] = layer_stats
    report["forest_bare_15m_pct"] = bare_15m
    report["distance_bands_m"] = dist_bands
    (out / "plants_report.json").write_text(json.dumps(report, indent=2))
    print(
        f"plants: {len(trees)} trees, {len(ground_cover)} ground cover, "
        f"peak_300m={report['peak_trees_300m']}, R={report['clustering_r_all']}",
        flush=True,
    )
    return trees, ground_cover, report
