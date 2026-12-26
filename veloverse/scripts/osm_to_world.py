"""Offline converter: open GIS source files -> Veloverse track and height files.

Reads local files (no downloads, no Unreal):
  - Roads/paths (+ optional OSM water polygons): OpenStreetMap XML (`.osm`) or Overpass JSON
    (`.json`).
  - Elevation DEM: ESRI ASCII Grid (`.asc`) or single-band GeoTIFF (`.tif`/`.tiff`, read with
    Pillow + TIFF geo tags / `.tfw` world file / `--dem-bounds`).
  - Optional building outlines: GeoJSON (`.geojson`/`.json`) with `HEIGHTROOF`/`heightroof` (ft)
    or `height` (m).
  - Optional water polygons: GeoJSON (`.geojson`/`.json`).

Writes the same core track and height schemas as `make_chain.py` (`--plan-out`) and
`make_world_level.py` (`--ride-out`):
  - Plan dir: `height.npy`, `weights.npz`, `roads.json` (10 m spacing), `graph.json`, `world.json`
  - Ride dir: `height.r16`, `info.json`, `routes.json` (1 m spacing, `network`, `junctions`),
    `report.json`, and optional `buildings.json` / `water.json`.

Coordinate frame matches `make_island.py` / Unreal:
  - X east, Y south, Z up (metres in JSON/NPY, cm in Unreal).
  - In this frame, a geographic counterclockwise loop (East -> North -> West -> South) has
    NEGATIVE signed shoelace area.

Run with:
    nix develop -c python3 scripts/osm_to_world.py --osm roads.osm --dem dem.asc \\
        --ride-out out/ride_cp --plan-out out/plan_cp --direction ccw
"""

from __future__ import annotations

import argparse
import json
import math
import os
import sys
import xml.etree.ElementTree as ET
from dataclasses import dataclass
from pathlib import Path

import numpy as np
from PIL import Image
from scipy import ndimage

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import make_island as mi

EARTH_M_PER_DEG = math.pi * 6378137.0 / 180.0
QUADS = 127
Z_SCALE = float(mi.Z_SCALE)
FT_TO_M = 0.3048
DRIVE_HIGHWAYS = frozenset(
    {
        "primary",
        "secondary",
        "tertiary",
        "unclassified",
        "residential",
        "service",
        "cycleway",
        "track",
        "road",
        "primary_link",
        "secondary_link",
        "tertiary_link",
    }
)
WORLD_LAYERS = (
    "Grass",
    "Forest",
    "Rock",
    "Snow",
    "Desert",
    "Sand",
    "Dirt",
    "Verge",
    "Heath",
    "Litter",
)
PLAN_BIOMES = ("town", "meadow", "forest", "heath", "mountain", "snow")


@dataclass
class OsmWay:
    way_id: int
    node_ids: list[int]
    tags: dict[str, str]

    @property
    def oneway(self) -> int:
        """+1 forward only, -1 reverse only, 0 bidirectional."""
        raw = self.tags.get("oneway", "").strip().lower()
        if raw in ("yes", "1", "true"):
            return 1
        if raw in ("-1", "reverse"):
            return -1
        return 0

    @property
    def is_bridge(self) -> bool:
        val = self.tags.get("bridge", "").strip().lower()
        if val and val not in ("no", "0", "false"):
            return True
        if self.is_tunnel:
            return False
        layer = _parse_int(self.tags.get("layer"))
        return layer is not None and layer > 0

    @property
    def is_tunnel(self) -> bool:
        val = self.tags.get("tunnel", "").strip().lower()
        if val and val not in ("no", "0", "false"):
            return True
        layer = _parse_int(self.tags.get("layer"))
        return layer is not None and layer < 0

    @property
    def is_water(self) -> bool:
        if len(self.node_ids) < 4 or self.node_ids[0] != self.node_ids[-1]:
            return False
        return (
            self.tags.get("natural") == "water"
            or self.tags.get("water") is not None
            or self.tags.get("landuse") == "reservoir"
        )


@dataclass
class OsmData:
    nodes: dict[int, tuple[float, float]]  # id -> (lat, lon)
    ways: list[OsmWay]


@dataclass
class DemGrid:
    values: np.ndarray  # (rows, cols) float32 metres, row 0 = north (top)
    x_min: float  # left edge/center (lon deg if is_latlon, else metres east)
    y_max: float  # top (north) edge/center (lat deg if is_latlon, else metres north)
    dx: float  # positive step east
    dy: float  # positive step south
    is_latlon: bool
    nodata: float | None = None

    def sample_world_xy(
        self, x_m: np.ndarray, y_m: np.ndarray, origin_lat: float, origin_lon: float
    ) -> np.ndarray:
        """Sample DEM bilinearly at local Unreal coords (x_east, y_south) in metres."""
        if self.is_latlon:
            lat, lon = xy_to_latlon(x_m, y_m, origin_lat, origin_lon)
            col = (lon - self.x_min) / self.dx
            row = (self.y_max - lat) / self.dy
        else:
            col = (x_m - self.x_min) / self.dx
            row = (self.y_max + y_m) / self.dy
        return ndimage.map_coordinates(self.values, [row, col], order=1, mode="nearest").astype(
            np.float64
        )


def _parse_int(value: str | None) -> int | None:
    if value is None:
        return None
    try:
        return int(value.strip())
    except ValueError:
        return None


def latlon_to_xy(
    lat: np.ndarray | float, lon: np.ndarray | float, origin_lat: float, origin_lon: float
) -> tuple[np.ndarray, np.ndarray]:
    """Equirectangular WGS84 -> Unreal local metres (X east, Y south)."""
    cos_lat = math.cos(math.radians(origin_lat))
    x = (np.asarray(lon, dtype=np.float64) - origin_lon) * cos_lat * EARTH_M_PER_DEG
    y = -(np.asarray(lat, dtype=np.float64) - origin_lat) * EARTH_M_PER_DEG
    return x, y


def xy_to_latlon(
    x_m: np.ndarray | float, y_m: np.ndarray | float, origin_lat: float, origin_lon: float
) -> tuple[np.ndarray, np.ndarray]:
    """Inverse of `latlon_to_xy`: Unreal local metres -> WGS84 (lat, lon)."""
    cos_lat = math.cos(math.radians(origin_lat))
    lat = origin_lat - np.asarray(y_m, dtype=np.float64) / EARTH_M_PER_DEG
    lon = origin_lon + np.asarray(x_m, dtype=np.float64) / (cos_lat * EARTH_M_PER_DEG)
    return lat, lon


def load_osm(path: str | Path) -> OsmData:
    """Load OpenStreetMap XML (`.osm`) or Overpass API JSON (`.json`)."""
    p = Path(path)
    text = p.read_text(encoding="utf-8")
    if p.suffix.lower() == ".json" or text.lstrip().startswith("{"):
        doc = json.loads(text)
        nodes: dict[int, tuple[float, float]] = {}
        ways: list[OsmWay] = []
        for el in doc.get("elements", []):
            kind = el.get("type")
            if kind == "node":
                nodes[int(el["id"])] = (float(el["lat"]), float(el["lon"]))
            elif kind == "way":
                tags = {str(k): str(v) for k, v in (el.get("tags") or {}).items()}
                ways.append(OsmWay(int(el["id"]), [int(n) for n in el.get("nodes", [])], tags))
        return OsmData(nodes=nodes, ways=ways)

    root = ET.fromstring(text)
    nodes = {}
    ways = []
    for elem in root:
        if elem.tag == "node":
            nodes[int(elem.attrib["id"])] = (float(elem.attrib["lat"]), float(elem.attrib["lon"]))
        elif elem.tag == "way":
            nids = [int(nd.attrib["ref"]) for nd in elem.findall("nd")]
            tags = {tg.attrib["k"]: tg.attrib["v"] for tg in elem.findall("tag")}
            ways.append(OsmWay(int(elem.attrib["id"]), nids, tags))
    return OsmData(nodes=nodes, ways=ways)


def _fill_nodata(values: np.ndarray, nodata: float | None) -> np.ndarray:
    arr = values.astype(np.float32, copy=True)
    bad = ~np.isfinite(arr)
    if nodata is not None:
        bad |= np.isclose(arr, nodata, atol=1e-4)
    if bad.any() and not bad.all():
        _, idx = ndimage.distance_transform_edt(bad, return_indices=True)
        arr[bad] = arr[idx[0][bad], idx[1][bad]]
    elif bad.all():
        raise ValueError("DEM contains only nodata/NaN values")
    return arr


def load_dem_asc(path: str | Path, crs: str = "auto") -> DemGrid:
    """Load an ESRI ASCII Grid (`.asc`) elevation raster."""
    lines = Path(path).read_text(encoding="utf-8").splitlines()
    header: dict[str, float] = {}
    data_start = 0
    for i, line in enumerate(lines):
        stripped = line.strip()
        if not stripped:
            continue
        parts = stripped.split()
        if len(parts) == 2 and parts[0].lower() in (
            "ncols",
            "nrows",
            "xllcorner",
            "xllcenter",
            "yllcorner",
            "yllcenter",
            "cellsize",
            "dx",
            "dy",
            "nodata_value",
        ):
            header[parts[0].lower()] = float(parts[1])
            data_start = i + 1
        else:
            break
    ncols = int(header["ncols"])
    nrows = int(header["nrows"])
    dx = float(header.get("dx", header.get("cellsize", 1.0)))
    dy = float(header.get("dy", header.get("cellsize", dx)))
    nodata = header.get("nodata_value")
    is_center = "xllcenter" in header
    xll = header["xllcenter"] if is_center else header["xllcorner"] + dx * 0.5
    yll = header["yllcenter"] if "yllcenter" in header else header["yllcorner"] + dy * 0.5
    y_max = yll + (nrows - 1) * dy

    raw = np.fromstring(" ".join(lines[data_start:]), sep=" ", dtype=np.float32)
    if raw.size != ncols * nrows:
        raise ValueError(f"DEM {path}: expected {ncols * nrows} values, got {raw.size}")
    values = _fill_nodata(raw.reshape(nrows, ncols), nodata)
    if crs == "auto":
        is_latlon = (-180.0 <= xll <= 180.0) and (-90.0 <= y_max <= 90.0) and (dx < 0.1)
    elif crs == "latlon":
        is_latlon = True
    elif crs == "meters":
        is_latlon = False
    else:
        raise ValueError(f"Unknown DEM CRS mode: {crs!r}")
    return DemGrid(
        values=values, x_min=xll, y_max=y_max, dx=dx, dy=dy, is_latlon=is_latlon, nodata=nodata
    )


def load_dem_tiff(
    path: str | Path, bounds: tuple[float, float, float, float] | None = None, crs: str = "auto"
) -> DemGrid:
    """Load a single-band GeoTIFF (`.tif`/`.tiff`) using Pillow without GDAL/rasterio."""
    p = Path(path)
    with Image.open(p) as img:
        values = _fill_nodata(np.asarray(img, dtype=np.float32), None)
        if values.ndim != 2:
            raise ValueError(f"DEM {p}: expected single-band 2D raster, got shape {values.shape}")
        nrows, ncols = values.shape
        tags = getattr(img, "tag_v2", {})
        scale = tags.get(33550)  # ModelPixelScaleTag
        tie = tags.get(33922)  # ModelTiepointTag
        if bounds is not None:
            x_min_edge, y_min_edge, x_max_edge, y_max_edge = bounds
            dx = (x_max_edge - x_min_edge) / max(ncols - 1, 1)
            dy = (y_max_edge - y_min_edge) / max(nrows - 1, 1)
            xll, y_max = x_min_edge, y_max_edge
        elif scale is not None and tie is not None and len(scale) >= 2 and len(tie) >= 6:
            dx, dy = float(scale[0]), float(scale[1])
            xll = float(tie[3]) - float(tie[0]) * dx + dx * 0.5
            y_max = float(tie[4]) + float(tie[1]) * dy - dy * 0.5
        else:
            tfw = p.with_suffix(".tfw")
            if not tfw.exists():
                raise ValueError(
                    f"DEM {p}: missing GeoTIFF tags and companion {tfw.name}; pass --dem-bounds"
                )
            vals = [float(v) for v in tfw.read_text(encoding="utf-8").split()[:6]]
            dx, _, _, neg_dy, xll, y_max = vals
            dy = abs(neg_dy)
    if crs == "auto":
        is_latlon = (-180.0 <= xll <= 180.0) and (-90.0 <= y_max <= 90.0) and (dx < 0.1)
    elif crs == "latlon":
        is_latlon = True
    elif crs == "meters":
        is_latlon = False
    else:
        raise ValueError(f"Unknown DEM CRS mode: {crs!r}")
    return DemGrid(values=values, x_min=xll, y_max=y_max, dx=dx, dy=dy, is_latlon=is_latlon)


def load_dem(
    path: str | Path,
    bounds: tuple[float, float, float, float] | None = None,
    crs: str = "auto",
) -> DemGrid:
    p = Path(path)
    if p.suffix.lower() in (".tif", ".tiff"):
        return load_dem_tiff(p, bounds=bounds, crs=crs)
    return load_dem_asc(p, crs=crs)


def signed_area_xy(xy: np.ndarray) -> float:
    """Twice the signed shoelace area of a closed polygon.

    In Unreal coords (X east, Y south), counterclockwise geographic winding gives a NEGATIVE value.
    """
    x, y = xy[:, 0], xy[:, 1]
    return float(np.sum(x * np.roll(y, -1) - np.roll(x, -1) * y))


def loop_winding(xy: np.ndarray) -> str:
    """Return 'ccw' or 'cw' on a map viewed from above (+Z up, X east, Y south)."""
    return "ccw" if signed_area_xy(xy) < 0.0 else "cw"


def _way_is_road(way: OsmWay, way_ids: set[int] | None, include_paths: bool) -> bool:
    if way_ids is not None:
        return way.way_id in way_ids
    hw = way.tags.get("highway", "").strip().lower()
    if not hw:
        return False
    if hw in DRIVE_HIGHWAYS:
        return True
    return include_paths and hw in ("path", "bridleway", "footway")


@dataclass
class TracedSegment:
    way: OsmWay
    node_ids: list[int]  # ordered along traversal direction (first..last)
    is_bridge: bool
    is_tunnel: bool
    was_oneway: bool


def _directed_edges(ways: list[OsmWay]) -> dict[int, list[TracedSegment]]:
    adj: dict[int, list[TracedSegment]] = {}
    for w in ways:
        if len(w.node_ids) < 2:
            continue
        ow = w.oneway
        if ow >= 0:
            seg = TracedSegment(w, list(w.node_ids), w.is_bridge, w.is_tunnel, ow == 1)
            adj.setdefault(seg.node_ids[0], []).append(seg)
        if ow <= 0:
            seg = TracedSegment(w, list(reversed(w.node_ids)), w.is_bridge, w.is_tunnel, ow == -1)
            adj.setdefault(seg.node_ids[0], []).append(seg)
    return adj


def trace_closed_loop(
    osm: OsmData,
    way_ids: set[int] | None = None,
    include_paths: bool = False,
    direction: str | None = None,
    origin: tuple[float, float] | None = None,
) -> tuple[list[TracedSegment], tuple[float, float], str]:
    """Trace the longest simple closed directed loop respecting OSM `oneway` tags.

    Returns `(segments, (origin_lat, origin_lon), winding)`.
    Raises `ValueError` if no closed loop exists or `oneway` tags contradict `direction`.
    """
    road_ways = [w for w in osm.ways if _way_is_road(w, way_ids, include_paths)]
    if not road_ways:
        raise ValueError("No matching road ways found in OSM data")

    # Fast check: self-closing single way
    used_nodes = {nid for w in road_ways for nid in w.node_ids if nid in osm.nodes}
    if not used_nodes:
        raise ValueError("Road ways reference no known nodes")
    if origin is None:
        lats = [osm.nodes[n][0] for n in used_nodes]
        lons = [osm.nodes[n][1] for n in used_nodes]
        origin = (float(np.mean(lats)), float(np.mean(lons)))

    adj = _directed_edges(road_ways)

    def seg_length_m(seg: TracedSegment) -> float:
        pts = np.array([osm.nodes[n] for n in seg.node_ids], dtype=np.float64)
        x, y = latlon_to_xy(pts[:, 0], pts[:, 1], origin[0], origin[1])
        return float(np.hypot(np.diff(x), np.diff(y)).sum())

    def cycle_xy(segs: list[TracedSegment]) -> np.ndarray:
        nids: list[int] = []
        for s in segs:
            nids.extend(s.node_ids[:-1])
        pts = np.array([osm.nodes[n] for n in nids], dtype=np.float64)
        x, y = latlon_to_xy(pts[:, 0], pts[:, 1], origin[0], origin[1])
        return np.column_stack([x, y])

    # Search simple cycles over ways (capped cleanly for large maps)
    cycles: list[tuple[float, list[TracedSegment]]] = []

    # Canonical start vertices (sorted by id for determinism); only explore junctions >= start
    # so each simple cycle is discovered once at its smallest junction id.
    def dfs(
        start: int,
        cur: int,
        visited_nodes: set[int],
        used_ways: set[int],
        path: list[TracedSegment],
    ):
        for seg in adj.get(cur, ()):
            if seg.way.way_id in used_ways:
                continue
            nxt = seg.node_ids[-1]
            # Validate internal nodes do not revisit already visited vertices
            internal = seg.node_ids[1:-1]
            if any(n in visited_nodes for n in internal):
                continue
            if nxt == start:
                cand = [*path, seg]
                length = sum(seg_length_m(s) for s in cand)
                cycles.append((length, cand))
                continue
            if nxt < start or nxt in visited_nodes or len(path) >= 200:
                continue
            used_ways.add(seg.way.way_id)
            new_vis = visited_nodes | set(internal) | {nxt}
            path.append(seg)
            dfs(start, nxt, new_vis, used_ways, path)
            path.pop()
            used_ways.remove(seg.way.way_id)

    junctions = sorted(adj.keys())
    for start in junctions:
        # Handle single-way closed loops first
        for seg in adj.get(start, ()):
            if seg.node_ids[-1] == start:
                cycles.append((seg_length_m(seg), [seg]))
        for seg in adj.get(start, ()):
            nxt = seg.node_ids[-1]
            if nxt <= start:
                continue
            internal = set(seg.node_ids[1:-1])
            dfs(start, nxt, {start, nxt} | internal, {seg.way.way_id}, [seg])

    if not cycles:
        raise ValueError("No closed directed loop found matching OSM oneway constraints")

    # Sort longest first
    cycles.sort(key=lambda item: item[0], reverse=True)

    if direction == "any":
        direction = None

    # Prefer a cycle already matching the requested direction if one exists
    if direction in ("ccw", "cw"):
        for _, cand in cycles:
            if loop_winding(cycle_xy(cand)) == direction:
                return cand, origin, direction
        # Otherwise check the longest cycle: reversible only if NO segment is one-way.
        best = cycles[0][1]
        if any(s.was_oneway for s in best):
            got = loop_winding(cycle_xy(best))
            raise ValueError(
                f"OSM oneway tags force a {got} loop, "
                f"contradicting requested --direction {direction}"
            )
        rev = [
            TracedSegment(s.way, list(reversed(s.node_ids)), s.is_bridge, s.is_tunnel, False)
            for s in reversed(best)
        ]
        return rev, origin, direction

    best = cycles[0][1]
    return best, origin, loop_winding(cycle_xy(best))


def resample_loop_with_flags(
    segs: list[TracedSegment],
    osm: OsmData,
    origin: tuple[float, float],
    step_m: float = 1.0,
) -> tuple[np.ndarray, np.ndarray, np.ndarray]:
    """Resample closed traced loop to `step_m` spacing with per-sample bridge/tunnel masks.

    Returns `(xy_m (N, 2), bridge_mask (N,), tunnel_mask (N,))`.
    """
    pts_xy: list[np.ndarray] = []
    seg_bridge: list[bool] = []
    seg_tunnel: list[bool] = []
    for seg in segs:
        ll = np.array([osm.nodes[n] for n in seg.node_ids], dtype=np.float64)
        x, y = latlon_to_xy(ll[:, 0], ll[:, 1], origin[0], origin[1])
        xy = np.column_stack([x, y])
        for i in range(len(xy) - 1):
            pts_xy.append(xy[i])
            seg_bridge.append(seg.is_bridge)
            seg_tunnel.append(seg.is_tunnel)
    xy_arr = np.asarray(pts_xy, dtype=np.float64)
    closed_xy = np.vstack([xy_arr, xy_arr[:1]])
    ds = np.hypot(np.diff(closed_xy[:, 0]), np.diff(closed_xy[:, 1]))
    s = np.r_[0.0, np.cumsum(ds)]
    total = float(s[-1])
    if total < step_m:
        raise ValueError(f"Loop too short ({total:.1f} m)")
    count = max(round(total / step_m), 4)
    t = np.linspace(0.0, total, count, endpoint=False)
    rx = np.interp(t, s, closed_xy[:, 0])
    ry = np.interp(t, s, closed_xy[:, 1])
    idx = np.clip(np.searchsorted(s, t, side="right") - 1, 0, len(seg_bridge) - 1)
    bridge = np.asarray(seg_bridge, dtype=bool)[idx]
    tunnel = np.asarray(seg_tunnel, dtype=bool)[idx]
    return np.column_stack([rx, ry]), bridge, tunnel


def closed_spans(mask: np.ndarray) -> list[tuple[int, int]]:
    """Return index spans `(start, end)` (inclusive) where `mask` is True on a closed array.

    If a run wraps past the end back into index 0, `end` may be `>= len(mask)` (use `% len(mask)`).
    """
    n = len(mask)
    if n == 0 or not mask.any():
        return []
    if mask.all():
        return [(0, n - 1)]
    # Rotate to start on a False sample so wrap-around runs stay contiguous
    offset = int(np.argmin(mask))
    rot = np.roll(mask, -offset)
    edges = np.flatnonzero(np.diff(np.r_[False, rot, False].astype(np.int8)))
    spans: list[tuple[int, int]] = []
    for a, b in zip(edges[::2], edges[1::2], strict=True):
        spans.append((int((a + offset) % n), int((b - 1 + offset) % n)))
    return spans


def _smooth_span(
    z: np.ndarray,
    spans: list[tuple[int, int]],
    pad_m: int,
    anchor_m: int,
) -> tuple[np.ndarray, list[dict[str, float | int]]]:
    """Replace elevations across each masked span with linear interpolation between stable
    median anchors outside the span (works cleanly across wraparound seams)."""
    n = len(z)
    out = z.copy()
    details: list[dict[str, float | int]] = []
    for start, end in spans:
        length = (end - start) % n + 1
        lo = (start - pad_m) % n
        hi = (end + pad_m) % n
        # Stable anchor medians just outside the padded span
        a_idx = np.array([(lo - k) % n for k in range(1, anchor_m + 1)])
        b_idx = np.array([(hi + k) % n for k in range(1, anchor_m + 1)])
        z_a = float(np.median(out[a_idx]))
        z_b = float(np.median(out[b_idx]))
        total_len = length + 2 * pad_m
        max_corr = 0.0
        for step in range(total_len):
            i = (lo + step) % n
            frac = step / max(total_len - 1, 1)
            target = z_a + (z_b - z_a) * frac
            max_corr = max(max_corr, abs(target - out[i]))
            out[i] = target
        details.append(
            {
                "start_idx": int(start),
                "end_idx": int(end),
                "length_m": int(length),
                "anchor_start_m": round(z_a, 2),
                "anchor_end_m": round(z_b, 2),
                "max_correction_m": round(max_corr, 2),
            }
        )
    return out, details


def smooth_elevations(
    z_raw: np.ndarray,
    bridge_mask: np.ndarray,
    tunnel_mask: np.ndarray,
    *,
    pad_m: int = 8,
    anchor_m: int = 8,
    max_grade: float = 0.08,
    smooth_m: int = 6,
) -> tuple[np.ndarray, dict[str, list[dict[str, float | int]]]]:
    """Smooth DEM heights over bridges/underpasses and limit maximum closed-loop grade."""
    z = z_raw.astype(np.float64, copy=True)
    b_spans = closed_spans(bridge_mask)
    t_spans = closed_spans(tunnel_mask)
    z, b_info = _smooth_span(z, b_spans, pad_m=pad_m, anchor_m=anchor_m)
    z, t_info = _smooth_span(z, t_spans, pad_m=pad_m, anchor_m=anchor_m)
    z = mi.grade_fit(z, fixed={}, closed=True, max_grade=max_grade)
    if smooth_m > 0:
        z = mi.smooth(z, min(smooth_m, max(1, len(z) // 8)), closed=True)
    return z, {"bridges": b_info, "tunnels": t_info}


def loop_metrics(xy: np.ndarray, z: np.ndarray) -> dict[str, float | str]:
    """Compute real-world cycling metrics for a closed 1 m loop."""
    closed_xy = np.vstack([xy, xy[:1]])
    ds = np.hypot(np.diff(closed_xy[:, 0]), np.diff(closed_xy[:, 1]))
    length_m = float(ds.sum())
    dz_1m = np.diff(np.r_[z, z[:1]])
    climb_1m = float(np.clip(dz_1m, 0.0, None).sum())
    grade_1m = np.abs(dz_1m / np.maximum(ds, 1e-6))
    win = min(100, max(1, len(z) // 4))
    grade_100 = ndimage.uniform_filter1d(dz_1m / np.maximum(ds, 1e-6), win, mode="wrap")
    # 10 m sampled climb matches RideMenu::SurveyRoutes()
    idx_10 = np.arange(0, len(z), 10)
    z_10 = np.r_[z[idx_10], z[0]]
    climb_10m = float(np.clip(np.diff(z_10), 0.0, None).sum())
    uphill = grade_100[grade_100 >= 0.01]
    return {
        "winding": loop_winding(xy),
        "length_m": round(length_m, 1),
        "km": round(length_m / 1000.0, 3),
        "climb_1m_m": round(climb_1m, 1),
        "climb_10m_m": round(climb_10m, 1),
        "min_z_m": round(float(z.min()), 2),
        "max_z_m": round(float(z.max()), 2),
        "max_grade_1m_pct": round(float(grade_1m.max() * 100.0), 2),
        "max_grade_100m_pct": round(float(np.abs(grade_100).max() * 100.0), 2),
        "avg_uphill_pct": round(float(uphill.mean() * 100.0), 2) if uphill.size else 0.0,
    }


def _extract_polygon_rings_xy(
    geom: dict, origin_lat: float, origin_lon: float
) -> list[list[list[float]]]:
    """Convert GeoJSON Polygon/MultiPolygon coordinates ([lon, lat]) to local Unreal [x, y] m."""
    gtype = geom.get("type")
    coords = geom.get("coordinates") or []
    polys = [coords] if gtype == "Polygon" else coords if gtype == "MultiPolygon" else []
    out: list[list[list[float]]] = []
    for poly in polys:
        if not poly:
            continue
        ring = np.asarray(poly[0], dtype=np.float64)
        if ring.ndim != 2 or ring.shape[0] < 3:
            continue
        x, y = latlon_to_xy(ring[:, 1], ring[:, 0], origin_lat, origin_lon)
        out.append(np.column_stack([x, y]).round(2).tolist())
    return out


def extract_buildings(
    path: str | Path, origin_lat: float, origin_lon: float, extent_m: float
) -> list[dict]:
    """Read NYC Building Footprints GeoJSON and return local polygons with `height_m`."""
    doc = json.loads(Path(path).read_text(encoding="utf-8"))
    half = extent_m * 0.5
    out: list[dict] = []
    for feat in doc.get("features", []):
        props = feat.get("properties") or {}
        geom = feat.get("geometry") or {}
        h_ft = props.get("HEIGHTROOF") or props.get("heightroof")
        h_m = props.get("height")
        if h_ft is not None:
            height_m = float(h_ft) * FT_TO_M
        elif h_m is not None:
            height_m = float(h_m)
        else:
            height_m = 18.0
        for ring in _extract_polygon_rings_xy(geom, origin_lat, origin_lon):
            arr = np.asarray(ring, dtype=np.float64)
            cx, cy = float(arr[:, 0].mean()), float(arr[:, 1].mean())
            if abs(cx) > half or abs(cy) > half:
                continue
            out.append(
                {
                    "bin": props.get("BIN") or props.get("bin"),
                    "height_m": round(height_m, 2),
                    "polygon": ring,
                }
            )
    return out


def extract_water(
    osm: OsmData,
    origin_lat: float,
    origin_lon: float,
    dem: DemGrid,
    water_geojson: str | Path | None = None,
) -> list[dict]:
    """Extract water polygons from OSM `natural=water` ways and optional GeoJSON."""
    out: list[dict] = []
    for w in osm.ways:
        if not w.is_water:
            continue
        pts = np.array([osm.nodes[n] for n in w.node_ids if n in osm.nodes], dtype=np.float64)
        if len(pts) < 4:
            continue
        x, y = latlon_to_xy(pts[:, 0], pts[:, 1], origin_lat, origin_lon)
        z = float(np.median(dem.sample_world_xy(x, y, origin_lat, origin_lon)))
        out.append(
            {
                "name": w.tags.get("name", f"water_{w.way_id}"),
                "surface_z_m": round(z, 2),
                "polygon": np.column_stack([x, y]).round(2).tolist(),
            }
        )
    if water_geojson:
        doc = json.loads(Path(water_geojson).read_text(encoding="utf-8"))
        for i, feat in enumerate(doc.get("features", [])):
            props = feat.get("properties") or {}
            geom = feat.get("geometry") or {}
            for ring in _extract_polygon_rings_xy(geom, origin_lat, origin_lon):
                arr = np.asarray(ring, dtype=np.float64)
                z = float(
                    np.median(dem.sample_world_xy(arr[:, 0], arr[:, 1], origin_lat, origin_lon))
                )
                out.append(
                    {
                        "name": props.get("NAME") or props.get("name") or f"water_geojson_{i}",
                        "surface_z_m": round(z, 2),
                        "polygon": ring,
                    }
                )
    return out


def resample_height_grid(
    dem: DemGrid, res: int, extent_m: float, origin_lat: float, origin_lon: float
) -> np.ndarray:
    """Resample DEM onto a square `(res, res)` world grid (row 0 north = -Y, col 0 west = -X)."""
    coords = (np.arange(res, dtype=np.float64) - (res - 1) * 0.5) * (extent_m / (res - 1))
    x, y = np.meshgrid(coords, coords, indexing="xy")
    return dem.sample_world_xy(x, y, origin_lat, origin_lon).astype(np.float32)


def encode_height_r16(h_m: np.ndarray, z_scale: float = Z_SCALE) -> np.ndarray:
    """Encode metres to Unreal 16-bit landscape heightmap (`<u2`)."""
    return np.clip(np.round(32768.0 + h_m * 100.0 * 128.0 / z_scale), 0, 65535).astype("<u2")


def _spans_to_pairs(spans: list[tuple[int, int]], n: int) -> list[list[int]]:
    out: list[list[int]] = []
    for a, b in spans:
        if a <= b:
            out.append([int(a), int(b)])
        else:
            out.append([int(a), int(n - 1)])
            out.append([0, int(b)])
    return out


def _downsample_loop(xyz: np.ndarray, every: int) -> np.ndarray:
    return xyz[::every]


def _default_views(xyz: np.ndarray, region_name: str) -> list:
    n = len(xyz)
    k0 = 0
    k_ahead = min(30, max(1, n - 1))
    slug = region_name.lower().replace(" ", "_")
    views = []
    for name, k in (("start", k0), (f"ride_00_{slug}", n // 4), ("mid", n // 2)):
        p = xyz[k % n]
        q = xyz[(k + k_ahead) % n]
        views.append(
            [
                name,
                [round(float(p[0]), 2), round(float(p[1]), 2), round(float(p[2] + 1.6), 2)],
                [round(float(q[0]), 2), round(float(q[1]), 2), round(float(q[2] + 1.2), 2)],
            ]
        )
    return views


def _validate_res(res: int, label: str) -> None:
    if res < QUADS + 1 or (res - 1) % QUADS != 0:
        raise ValueError(f"{label} ({res}) must equal N * {QUADS} + 1 (e.g. 255, 509, 1017, 2033)")


def convert(
    *,
    osm_path: str | Path,
    dem_path: str | Path,
    ride_out: str | Path,
    plan_out: str | Path | None = None,
    route_key: str = "full_loop",
    title: str = "Central Park Loop",
    blurb: str = "Full Park Drive loop from open data.",
    region_name: str = "Central Park",
    biome: str = "world",
    direction: str = "ccw",
    res: int = 1017,
    plan_res: int = 509,
    extent_m: float = 7112.0,
    z_scale: float = Z_SCALE,
    road_half: float = 4.0,
    keep_left_cm: float = -70.0,
    max_grade: float = 0.08,
    pad_m: int = 8,
    anchor_m: int = 8,
    smooth_m: int = 6,
    dem_crs: str = "auto",
    dem_bounds: tuple[float, float, float, float] | None = None,
    way_ids: set[int] | None = None,
    include_paths: bool = False,
    origin: tuple[float, float] | None = None,
    buildings_path: str | Path | None = None,
    water_geojson: str | Path | None = None,
    expected_km: float | None = None,
    expected_climb_m: float | None = None,
    tolerance_pct: float = 10.0,
) -> dict:
    """Run the offline conversion and return the validation report dict."""
    _validate_res(res, "--res")
    osm = load_osm(osm_path)
    dem = load_dem(dem_path, bounds=dem_bounds, crs=dem_crs)
    segs, origin_ll, winding = trace_closed_loop(
        osm, way_ids=way_ids, include_paths=include_paths, direction=direction, origin=origin
    )
    xy, bridge_mask, tunnel_mask = resample_loop_with_flags(segs, osm, origin_ll, step_m=1.0)
    z_raw = dem.sample_world_xy(xy[:, 0], xy[:, 1], origin_ll[0], origin_ll[1])
    z_smooth, smooth_info = smooth_elevations(
        z_raw,
        bridge_mask,
        tunnel_mask,
        pad_m=pad_m,
        anchor_m=anchor_m,
        max_grade=max_grade,
        smooth_m=smooth_m,
    )
    xyz_1m = np.column_stack([xy, z_smooth])
    metrics = loop_metrics(xy, z_smooth)
    n = len(xyz_1m)
    bridges_1m = _spans_to_pairs(closed_spans(bridge_mask), n)
    tunnels_1m = _spans_to_pairs(closed_spans(tunnel_mask), n)

    # Validate against optional expected length/climb tolerances
    checks: dict[str, bool] = {}
    if expected_km is not None:
        err = abs(metrics["km"] - expected_km) / max(expected_km, 1e-6) * 100.0
        checks["length_ok"] = err <= tolerance_pct
    if expected_climb_m is not None:
        err = abs(metrics["climb_1m_m"] - expected_climb_m) / max(expected_climb_m, 1e-6) * 100.0
        checks["climb_ok"] = err <= tolerance_pct

    # Resample height grid for ride dir
    ride_dir = Path(ride_out)
    ride_dir.mkdir(parents=True, exist_ok=True)
    h_ride = resample_height_grid(dem, res, extent_m, origin_ll[0], origin_ll[1])
    encode_height_r16(h_ride, z_scale).tofile(ride_dir / "height.r16")

    spacing_m = extent_m / (res - 1)
    ride_entry = {
        "key": route_key,
        "title": title,
        "blurb": blurb,
        "closed": True,
        "stretches": [[region_name, round(metrics["length_m"])]],
        "start": region_name,
    }
    info = {
        "size": res,
        "spacing": spacing_m * 100.0,
        "z_scale": z_scale,
        "layers": list(WORLD_LAYERS),
        "biome": biome,
        "window": None,
        "sea_cm": 0.0,
        "road_half": road_half,
        "road_look": {
            "darken": 0.34,
            "warm": [1.0, 1.0, 0.97],
            "line": 1.0,
            "ground blend": 0.0,
            "fresh": 0.78,
            "edge line": 1.0,
        },
        "keep_left": keep_left_cm,
        "origin_lat": round(origin_ll[0], 6),
        "origin_lon": round(origin_ll[1], 6),
        "ride": ride_entry,
        "rides": [ride_entry],
        "views": _default_views(xyz_1m, region_name),
    }
    (ride_dir / "info.json").write_text(json.dumps(info, indent=1), encoding="utf-8")

    # Minimal 1-node, 1-loop road network matching make_world_level.py / climb_world.py schema
    islands_every = 50
    island_tags = [region_name] * max(1, (n + islands_every - 1) // islands_every)
    net = {
        "nodes": [
            {
                "id": "START",
                "name": f"{region_name} Start",
                "named": True,
                "xyz": xyz_1m[0].round(2).tolist(),
            }
        ],
        "roads": [
            {
                "id": 0,
                "a": "START",
                "b": "START",
                "xyz": xyz_1m.round(2).tolist(),
                "islands": island_tags,
            }
        ],
        "turns": [],
    }
    routes_doc = {
        "island": xyz_1m.round(2).tolist(),
        "bridges": bridges_1m,
        "tunnels": tunnels_1m,
        "routes": {route_key: xyz_1m.round(2).tolist()},
        "ground_drawn": {route_key: []},
        "extra": [],
        "junctions": {},
        "network": net,
    }
    (ride_dir / "routes.json").write_text(json.dumps(routes_doc), encoding="utf-8")

    # Optional skyline buildings & water bodies
    water = extract_water(osm, origin_ll[0], origin_ll[1], dem, water_geojson)
    if water:
        (ride_dir / "water.json").write_text(json.dumps(water, indent=1), encoding="utf-8")
    buildings = (
        extract_buildings(buildings_path, origin_ll[0], origin_ll[1], extent_m)
        if buildings_path
        else []
    )
    if buildings:
        (ride_dir / "buildings.json").write_text(json.dumps(buildings, indent=1), encoding="utf-8")

    # Optional plan dir matching make_chain.py output schema
    if plan_out is not None:
        pdir = Path(plan_out)
        pdir.mkdir(parents=True, exist_ok=True)
        h_plan = resample_height_grid(dem, plan_res, extent_m, origin_ll[0], origin_ll[1])
        np.save(pdir / "height.npy", h_plan)
        zeros = np.zeros((plan_res, plan_res), dtype=np.float16)
        weights = {
            k: (np.ones((plan_res, plan_res), dtype=np.float16) if k == "meadow" else zeros)
            for k in PLAN_BIOMES
        }
        np.savez_compressed(pdir / "weights.npz", **weights)
        xyz_10m = _downsample_loop(xyz_1m, 10)
        b_10m = [[a // 10, min(b // 10, len(xyz_10m) - 1)] for a, b in bridges_1m]
        t_10m = [[a // 10, min(b // 10, len(xyz_10m) - 1)] for a, b in tunnels_1m]
        (pdir / "roads.json").write_text(
            json.dumps(
                {
                    "routes": [
                        {
                            "key": route_key,
                            "title": title,
                            "blurb": blurb,
                            "islands": [region_name],
                            "xyz": xyz_10m.round(2).tolist(),
                            "bridges": b_10m,
                            "elevated": [],
                            "tunnels": t_10m,
                        }
                    ]
                }
            ),
            encoding="utf-8",
        )
        dz_10 = np.diff(np.r_[xyz_10m[:, 2], xyz_10m[0, 2]])
        (pdir / "graph.json").write_text(
            json.dumps(
                {
                    "nodes": [
                        {
                            "id": "START",
                            "name": f"{region_name} Start",
                            "xyz": xyz_10m[0].round(2).tolist(),
                        }
                    ],
                    "edges": [
                        {
                            "a": "START",
                            "b": "START",
                            "km": round(metrics["km"], 2),
                            "climb_ab": round(float(np.clip(dz_10, 0.0, None).sum())),
                            "climb_ba": round(float(np.clip(-dz_10, 0.0, None).sum())),
                            "kind": "land",
                            "bridges": b_10m,
                            "elevated": [],
                            "lift": [],
                            "xyz": xyz_10m.round(2).tolist(),
                        }
                    ],
                }
            ),
            encoding="utf-8",
        )
        (pdir / "world.json").write_text(
            json.dumps(
                {
                    "extent_m": extent_m,
                    "res": plan_res,
                    "spacing_m": extent_m / (plan_res - 1),
                    "kind": "osm",
                    "origin_lat": round(origin_ll[0], 6),
                    "origin_lon": round(origin_ll[1], 6),
                    "islands": [
                        {
                            "name": region_name,
                            "centre": [0.0, 0.0],
                            "radii": [extent_m * 0.5, extent_m * 0.5],
                            "turn": 0,
                            "biome": "meadow",
                        }
                    ],
                    "landmarks": {"islands": [], "harbour": [0.0, 0.0]},
                    "routes": [
                        {
                            "key": route_key,
                            "title": title,
                            "km": round(metrics["km"], 2),
                            "climb_m": round(metrics["climb_1m_m"]),
                            "top_m": round(metrics["max_z_m"]),
                        }
                    ],
                },
                indent=1,
            ),
            encoding="utf-8",
        )

    report = {
        "origin_lat": round(origin_ll[0], 6),
        "origin_lon": round(origin_ll[1], 6),
        "expected_direction": direction,
        "winding": winding,
        "metrics": metrics,
        "smoothing": smooth_info,
        "bridges_count": len(bridges_1m),
        "tunnels_count": len(tunnels_1m),
        "water_count": len(water),
        "buildings_count": len(buildings),
        "checks": checks,
    }
    (ride_dir / "report.json").write_text(json.dumps(report, indent=1), encoding="utf-8")
    return report


def _parse_bounds(raw: str | None) -> tuple[float, float, float, float] | None:
    if not raw:
        return None
    parts = [float(x.strip()) for x in raw.split(",")]
    if len(parts) != 4:
        raise ValueError("--dem-bounds must be xmin,ymin,xmax,ymax")
    return (parts[0], parts[1], parts[2], parts[3])


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--osm", required=True, help="Local .osm XML or Overpass .json file")
    parser.add_argument("--dem", required=True, help="Local .asc or .tif DEM file")
    parser.add_argument(
        "--ride-out", required=True, help="Output ride dir (make_world_level schema)"
    )
    parser.add_argument("--plan-out", help="Optional output plan dir (make_chain schema)")
    parser.add_argument("--route-key", default="full_loop")
    parser.add_argument("--title", default="Central Park Loop")
    parser.add_argument("--blurb", default="Full Park Drive loop from open data.")
    parser.add_argument("--region", default="Central Park")
    parser.add_argument("--biome", default="world")
    parser.add_argument("--direction", choices=("ccw", "cw", "any"), default="ccw")
    parser.add_argument("--res", type=int, default=1017, help="Ride heightmap samples (N*127 + 1)")
    parser.add_argument("--plan-res", type=int, default=509)
    parser.add_argument("--extent-m", type=float, default=7112.0)
    parser.add_argument("--z-scale", type=float, default=Z_SCALE)
    parser.add_argument("--road-half", type=float, default=4.0)
    parser.add_argument("--keep-left-cm", type=float, default=-70.0)
    parser.add_argument("--max-grade", type=float, default=0.08)
    parser.add_argument("--pad-m", type=int, default=8)
    parser.add_argument("--anchor-m", type=int, default=8)
    parser.add_argument("--smooth-m", type=int, default=6)
    parser.add_argument("--dem-crs", choices=("auto", "latlon", "meters"), default="auto")
    parser.add_argument("--dem-bounds", help="xmin,ymin,xmax,ymax for untagged GeoTIFFs")
    parser.add_argument("--way-ids", help="Comma-separated OSM way ids to include")
    parser.add_argument("--include-paths", action="store_true")
    parser.add_argument("--origin", help="lat,lon origin (default: mean of loop nodes)")
    parser.add_argument("--buildings", help="Optional NYC Building Footprints GeoJSON")
    parser.add_argument("--water-geojson", help="Optional hydrography GeoJSON")
    parser.add_argument("--expected-km", type=float)
    parser.add_argument("--expected-climb-m", type=float)
    parser.add_argument("--tolerance-pct", type=float, default=10.0)
    args = parser.parse_args(argv)

    way_ids = {int(x) for x in args.way_ids.split(",") if x.strip()} if args.way_ids else None
    origin = None
    if args.origin:
        lat_s, lon_s = args.origin.split(",")
        origin = (float(lat_s), float(lon_s))
    direction = None if args.direction == "any" else args.direction

    report = convert(
        osm_path=args.osm,
        dem_path=args.dem,
        ride_out=args.ride_out,
        plan_out=args.plan_out,
        route_key=args.route_key,
        title=args.title,
        blurb=args.blurb,
        region_name=args.region,
        biome=args.biome,
        direction=direction or "any",
        res=args.res,
        plan_res=args.plan_res,
        extent_m=args.extent_m,
        z_scale=args.z_scale,
        road_half=args.road_half,
        keep_left_cm=args.keep_left_cm,
        max_grade=args.max_grade,
        pad_m=args.pad_m,
        anchor_m=args.anchor_m,
        smooth_m=args.smooth_m,
        dem_crs=args.dem_crs,
        dem_bounds=_parse_bounds(args.dem_bounds),
        way_ids=way_ids,
        include_paths=args.include_paths,
        origin=origin,
        buildings_path=args.buildings,
        water_geojson=args.water_geojson,
        expected_km=args.expected_km,
        expected_climb_m=args.expected_climb_m,
        tolerance_pct=args.tolerance_pct,
    )
    print(json.dumps(report, indent=2))
    if any(not ok for ok in report["checks"].values()):
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
