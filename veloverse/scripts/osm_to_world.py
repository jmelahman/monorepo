"""Offline converter: open GIS source files -> Veloverse track and height files.

Reads local files (no downloads, no Unreal):
  - Roads/paths + water polygons & multipolygon relations: OpenStreetMap XML (`.osm`) or Overpass
    API JSON (`.json`). Respects `oneway:bicycle` ahead of `oneway`, and splits ways at every node
    shared with another road way before routing.
  - Elevation DEM: ESRI ASCII Grid (`.asc`) or single-band GeoTIFF (`.tif`/`.tiff`, reading
    GeoTIFF `GeoKeyDirectoryTag` 34735 / tiepoint / scale tags, `.tfw` world file, or
    `--dem-bounds`). Supports `epsg:4326`, `epsg:4269`, `epsg:26918` (NAD83 / UTM 18N m),
    `epsg:32618` (WGS84 / UTM 18N m), `epsg:2263` (NAD83 / NY Long Island ftUS), and explicit
    `local_meters` for synthetic local grids. Refuses unknown CRSs. Vertical units (`meters`, `ft`,
    `ftus`) are converted to metres explicitly; `epsg:2263` requires `--dem-z-unit` or GeoTIFF key
    4099 (`VerticalUnitsGeoKey`).
  - Optional building outlines: GeoJSON (`.geojson`/`.json`) with `HEIGHTROOF`/`heightroof` (ft)
    or `height` (m).
  - Optional water polygons: GeoJSON (`.geojson`/`.json`).

Writes the same core track and height schemas as `make_chain.py` (`--plan-out`) and
`make_world_level.py` (`--ride-out`):
  - Plan dir: `height.npy`, `weights.npz`, `roads.json` (10 m spacing), `graph.json`, `world.json`
  - Ride dir: `height.r16`, `info.json`, `routes.json` (1 m spacing, `network`, `junctions`),
    `report.json` (including landscape out-of-bounds / nodata fill shares), and optional
    `buildings.json` / `water.json`.

Coordinate frame matches `make_island.py` / Unreal:
  - X east, Y south, Z up (metres in JSON/NPY, cm in Unreal).
  - In this frame, a geographic counterclockwise loop (East -> North -> West -> South) has
    NEGATIVE signed shoelace area.

Run with:
    nix develop -c python3 scripts/osm_to_world.py --osm roads.osm --dem dem.tif \\
        --dem-crs epsg:2263 --dem-z-unit ftus --name "West Drive,East Drive" \\
        --ride-out out/ride_cp --plan-out out/plan_cp --direction ccw
"""

from __future__ import annotations

import argparse
import heapq
import json
import math
import os
import sys
import xml.etree.ElementTree as ET
from dataclasses import dataclass, field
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
FTUS_TO_M = 1200.0 / 3937.0

# Ellipsoids (USGS PP 1395 / EPSG registry)
_WGS84 = (6378137.0, 298.257223563)
_GRS80 = (6378137.0, 298.257222101)  # NAD83

SUPPORTED_CRS = frozenset(
    {"epsg:4326", "epsg:4269", "epsg:26918", "epsg:32618", "epsg:2263", "local_meters"}
)
VERTICAL_UNIT_FACTORS = {
    "meters": 1.0,
    "m": 1.0,
    "ft": FT_TO_M,
    "feet": FT_TO_M,
    "ftus": FTUS_TO_M,
    "us_ft": FTUS_TO_M,
}
GEOTIFF_LINEAR_UNITS = {
    9001: "meters",
    9002: "ft",
    9003: "ftus",
}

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


# ---------------------------------------------------------------------------
# Coordinate projections (Snyder, USGS Professional Paper 1395)
# ---------------------------------------------------------------------------


def _utm_meridional_arc(phi: np.ndarray, a: float, e2: float) -> np.ndarray:
    e4 = e2 * e2
    e6 = e4 * e2
    return a * (
        (1.0 - e2 / 4.0 - 3.0 * e4 / 64.0 - 5.0 * e6 / 256.0) * phi
        - (3.0 * e2 / 8.0 + 3.0 * e4 / 32.0 + 45.0 * e6 / 1024.0) * np.sin(2.0 * phi)
        + (15.0 * e4 / 256.0 + 45.0 * e6 / 1024.0) * np.sin(4.0 * phi)
        - (35.0 * e6 / 3072.0) * np.sin(6.0 * phi)
    )


def latlon_to_utm18n(
    lat: np.ndarray | float, lon: np.ndarray | float, *, nad83: bool = True
) -> tuple[np.ndarray, np.ndarray]:
    """Convert WGS84/NAD83 (lat, lon deg) to UTM zone 18N (Easting, Northing metres).

    Formulas: Snyder, USGS PP 1395, Transverse Mercator ellipsoidal equations (pp. 61-64).
    Central meridian -75 deg, k0 = 0.9996, FE = 500000 m, FN = 0 m.
    """
    a, inv_f = _GRS80 if nad83 else _WGS84
    f = 1.0 / inv_f
    e2 = f * (2.0 - f)
    ep2 = e2 / (1.0 - e2)
    k0 = 0.9996
    lon0 = math.radians(-75.0)

    phi = np.radians(np.asarray(lat, dtype=np.float64))
    lam = np.radians(np.asarray(lon, dtype=np.float64))
    sin_p = np.sin(phi)
    cos_p = np.cos(phi)
    tan_p = np.tan(phi)

    n_rad = a / np.sqrt(1.0 - e2 * sin_p * sin_p)
    t_val = tan_p * tan_p
    c_val = ep2 * cos_p * cos_p
    a_val = (lam - lon0) * cos_p
    m_val = _utm_meridional_arc(phi, a, e2)

    a2 = a_val * a_val
    a3 = a2 * a_val
    a4 = a3 * a_val
    a5 = a4 * a_val
    a6 = a5 * a_val

    easting = 500000.0 + k0 * n_rad * (
        a_val
        + (1.0 - t_val + c_val) * a3 / 6.0
        + (5.0 - 18.0 * t_val + t_val * t_val + 72.0 * c_val - 58.0 * ep2) * a5 / 120.0
    )
    northing = k0 * (
        m_val
        + n_rad
        * tan_p
        * (
            a2 / 2.0
            + (5.0 - t_val + 9.0 * c_val + 4.0 * c_val * c_val) * a4 / 24.0
            + (61.0 - 58.0 * t_val + t_val * t_val + 600.0 * c_val - 330.0 * ep2) * a6 / 720.0
        )
    )
    return easting, northing


def utm18n_to_latlon(
    easting: np.ndarray | float, northing: np.ndarray | float, *, nad83: bool = True
) -> tuple[np.ndarray, np.ndarray]:
    """Inverse of `latlon_to_utm18n` (Snyder, USGS PP 1395, pp. 63-64)."""
    a, inv_f = _GRS80 if nad83 else _WGS84
    f = 1.0 / inv_f
    e2 = f * (2.0 - f)
    ep2 = e2 / (1.0 - e2)
    e4 = e2 * e2
    e6 = e4 * e2
    e1 = (1.0 - math.sqrt(1.0 - e2)) / (1.0 + math.sqrt(1.0 - e2))
    k0 = 0.9996
    lon0 = math.radians(-75.0)

    e_val = np.asarray(easting, dtype=np.float64) - 500000.0
    n_val = np.asarray(northing, dtype=np.float64)
    m_val = n_val / k0
    mu = m_val / (a * (1.0 - e2 / 4.0 - 3.0 * e4 / 64.0 - 5.0 * e6 / 256.0))
    phi1 = (
        mu
        + (3.0 * e1 / 2.0 - 27.0 * e1**3 / 32.0) * np.sin(2.0 * mu)
        + (21.0 * e1**2 / 16.0 - 55.0 * e1**4 / 32.0) * np.sin(4.0 * mu)
        + (151.0 * e1**3 / 96.0) * np.sin(6.0 * mu)
        + (1097.0 * e1**4 / 512.0) * np.sin(8.0 * mu)
    )
    sin_p1 = np.sin(phi1)
    cos_p1 = np.cos(phi1)
    tan_p1 = np.tan(phi1)
    c1 = ep2 * cos_p1 * cos_p1
    t1 = tan_p1 * tan_p1
    n1 = a / np.sqrt(1.0 - e2 * sin_p1 * sin_p1)
    r1 = a * (1.0 - e2) / np.power(1.0 - e2 * sin_p1 * sin_p1, 1.5)
    d = e_val / (n1 * k0)

    d2 = d * d
    d3 = d2 * d
    d4 = d3 * d
    d5 = d4 * d
    d6 = d5 * d

    phi = phi1 - (n1 * tan_p1 / r1) * (
        d2 / 2.0
        - (5.0 + 3.0 * t1 + 10.0 * c1 - 4.0 * c1 * c1 - 9.0 * ep2) * d4 / 24.0
        + (61.0 + 90.0 * t1 + 298.0 * c1 + 45.0 * t1 * t1 - 252.0 * ep2 - 3.0 * c1 * c1)
        * d6
        / 720.0
    )
    lam = (
        lon0
        + (
            d
            - (1.0 + 2.0 * t1 + c1) * d3 / 6.0
            + (5.0 - 2.0 * c1 + 28.0 * t1 - 3.0 * c1 * c1 + 8.0 * ep2 + 24.0 * t1 * t1) * d5 / 120.0
        )
        / cos_p1
    )
    return np.degrees(phi), np.degrees(lam)


def _lcc2263_constants() -> tuple[float, float, float, float, float, float, float]:
    """Constants for EPSG:2263 (NAD83 / New York Long Island, zone 3104, US survey feet)."""
    a, inv_f = _GRS80
    f = 1.0 / inv_f
    e2 = f * (2.0 - f)
    e = math.sqrt(e2)
    phi0 = math.radians(40.0 + 10.0 / 60.0)  # 40°10'N
    lam0 = math.radians(-74.0)  # 74°00'W
    phi1 = math.radians(41.0 + 2.0 / 60.0)  # 41°02'N
    phi2 = math.radians(40.0 + 40.0 / 60.0)  # 40°40'N
    fe_m = 984250.0 * FTUS_TO_M  # exactly 300000.0 m

    def m_fn(phi: float) -> float:
        return math.cos(phi) / math.sqrt(1.0 - e2 * math.sin(phi) ** 2)

    def t_fn(phi: float) -> float:
        es = e * math.sin(phi)
        return math.tan(math.pi / 4.0 - phi / 2.0) / (((1.0 - es) / (1.0 + es)) ** (e / 2.0))

    m1, m2 = m_fn(phi1), m_fn(phi2)
    t0, t1, t2 = t_fn(phi0), t_fn(phi1), t_fn(phi2)
    n = (math.log(m1) - math.log(m2)) / (math.log(t1) - math.log(t2))
    big_f = m1 / (n * (t1**n))
    rho0 = a * big_f * (t0**n)
    return a, e, lam0, fe_m, n, big_f, rho0


_LCC2263 = _lcc2263_constants()


def latlon_to_epsg2263(
    lat: np.ndarray | float, lon: np.ndarray | float
) -> tuple[np.ndarray, np.ndarray]:
    """Convert NAD83/WGS84 (lat, lon deg) to EPSG:2263 (Easting, Northing in US survey feet).

    Formulas: Snyder, USGS PP 1395, Lambert Conformal Conic 2SP (pp. 107-109).
    Parameters: SPCS83 NY Long Island zone 3104 (lat0 40°10'N, lon0 74°00'W,
    parallels 40°40'N and 41°02'N, FE 984250 ftUS, FN 0 ftUS).
    """
    a, e, lam0, fe_m, n, big_f, rho0 = _LCC2263
    phi = np.radians(np.asarray(lat, dtype=np.float64))
    lam = np.radians(np.asarray(lon, dtype=np.float64))
    es = e * np.sin(phi)
    t_val = np.tan(math.pi / 4.0 - phi / 2.0) / np.power((1.0 - es) / (1.0 + es), e / 2.0)
    rho = a * big_f * np.power(t_val, n)
    theta = n * (lam - lam0)
    e_m = fe_m + rho * np.sin(theta)
    n_m = rho0 - rho * np.cos(theta)
    return e_m / FTUS_TO_M, n_m / FTUS_TO_M


def epsg2263_to_latlon(
    easting_ftus: np.ndarray | float, northing_ftus: np.ndarray | float
) -> tuple[np.ndarray, np.ndarray]:
    """Inverse of `latlon_to_epsg2263` (Snyder, USGS PP 1395, pp. 109)."""
    a, e, lam0, fe_m, n, big_f, rho0 = _LCC2263
    dx = np.asarray(easting_ftus, dtype=np.float64) * FTUS_TO_M - fe_m
    dy = rho0 - np.asarray(northing_ftus, dtype=np.float64) * FTUS_TO_M
    rho = np.hypot(dx, dy)
    theta = np.arctan2(dx, dy)
    t_val = np.power(rho / (a * big_f), 1.0 / n)
    lam = lam0 + theta / n
    phi = math.pi / 2.0 - 2.0 * np.arctan(t_val)
    for _ in range(8):
        es = e * np.sin(phi)
        phi = math.pi / 2.0 - 2.0 * np.arctan(t_val * np.power((1.0 - es) / (1.0 + es), e / 2.0))
    return np.degrees(phi), np.degrees(lam)


def project_latlon(
    lat: np.ndarray | float, lon: np.ndarray | float, crs: str
) -> tuple[np.ndarray, np.ndarray]:
    """Convert WGS84/NAD83 (lat, lon) into the target CRS's native (x, y) units."""
    c = crs.lower()
    if c in ("epsg:4326", "epsg:4269"):
        return np.asarray(lon, dtype=np.float64), np.asarray(lat, dtype=np.float64)
    if c == "epsg:26918":
        return latlon_to_utm18n(lat, lon, nad83=True)
    if c == "epsg:32618":
        return latlon_to_utm18n(lat, lon, nad83=False)
    if c == "epsg:2263":
        return latlon_to_epsg2263(lat, lon)
    raise ValueError(f"Unsupported CRS {crs!r}; supported: {', '.join(sorted(SUPPORTED_CRS))}")


def unproject_to_latlon(
    x: np.ndarray | float, y: np.ndarray | float, crs: str
) -> tuple[np.ndarray, np.ndarray]:
    """Convert native CRS (x, y) to (lat, lon)."""
    c = crs.lower()
    if c in ("epsg:4326", "epsg:4269"):
        return np.asarray(y, dtype=np.float64), np.asarray(x, dtype=np.float64)
    if c == "epsg:26918":
        return utm18n_to_latlon(x, y, nad83=True)
    if c == "epsg:32618":
        return utm18n_to_latlon(x, y, nad83=False)
    if c == "epsg:2263":
        return epsg2263_to_latlon(x, y)
    raise ValueError(f"Unsupported CRS {crs!r}; supported: {', '.join(sorted(SUPPORTED_CRS))}")


# ---------------------------------------------------------------------------
# OSM data model & parsing (ways + multipolygon relations)
# ---------------------------------------------------------------------------


@dataclass
class OsmWay:
    way_id: int
    node_ids: list[int]
    tags: dict[str, str]

    @property
    def oneway(self) -> int:
        """Bike-aware oneway: `+1` forward only, `-1` reverse only, `0` bidirectional.

        Checks `oneway:bicycle` ahead of `oneway`.
        """
        bike_raw = self.tags.get("oneway:bicycle", "").strip().lower()
        if bike_raw:
            if bike_raw in ("yes", "1", "true"):
                return 1
            if bike_raw in ("-1", "reverse"):
                return -1
            if bike_raw in ("no", "0", "false"):
                return 0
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
class OsmRelation:
    rel_id: int
    members: list[tuple[str, int, str]]  # (type, ref, role)
    tags: dict[str, str]

    @property
    def is_water_multipolygon(self) -> bool:
        if self.tags.get("type") != "multipolygon":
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
    relations: list[OsmRelation] = field(default_factory=list)


@dataclass
class DemGrid:
    values: np.ndarray  # (rows, cols) float32 metres, row 0 = north (top)
    nodata_mask: np.ndarray  # (rows, cols) bool, True where source pixel was nodata/NaN
    x_min: float  # pixel center of column 0 (native CRS units)
    y_max: float  # pixel center of row 0 (native CRS units)
    dx: float  # positive step east (native CRS units)
    dy: float  # positive step south (native CRS units)
    crs: str  # epsg:4326, epsg:4269, epsg:26918, epsg:32618, epsg:2263, or local_meters
    z_unit: str = "meters"
    nodata: float | None = None

    @property
    def nrows(self) -> int:
        return int(self.values.shape[0])

    @property
    def ncols(self) -> int:
        return int(self.values.shape[1])

    @property
    def bounds_native(self) -> tuple[float, float, float, float]:
        """(x_min, y_min, x_max, y_max) across pixel centres in native CRS units."""
        x_max = self.x_min + (self.ncols - 1) * self.dx
        y_min = self.y_max - (self.nrows - 1) * self.dy
        return (self.x_min, y_min, x_max, self.y_max)

    def _to_native_xy(
        self, x_m: np.ndarray, y_m: np.ndarray, origin_lat: float, origin_lon: float
    ) -> tuple[np.ndarray, np.ndarray]:
        if self.crs == "local_meters":
            return np.asarray(x_m, dtype=np.float64), -np.asarray(y_m, dtype=np.float64)
        lat, lon = xy_to_latlon(x_m, y_m, origin_lat, origin_lon)
        return project_latlon(lat, lon, self.crs)

    def filled_world_xy(
        self, x_m: np.ndarray, y_m: np.ndarray, origin_lat: float, origin_lon: float
    ) -> np.ndarray:
        """True where the nearest DEM pixel to a local point is nodata or there is none."""
        nx, ny = self._to_native_xy(x_m, y_m, origin_lat, origin_lon)
        col = np.round((nx - self.x_min) / self.dx).astype(np.int64)
        row = np.round((self.y_max - ny) / self.dy).astype(np.int64)
        inside = (col >= 0) & (col < self.ncols) & (row >= 0) & (row < self.nrows)
        out = ~inside
        out[inside] = self.nodata_mask[row[inside], col[inside]]
        return out

    def sample_world_xy(
        self,
        x_m: np.ndarray,
        y_m: np.ndarray,
        origin_lat: float,
        origin_lon: float,
        *,
        allow_outside: bool = False,
        allow_nodata: bool = False,
        label: str = "points",
    ) -> tuple[np.ndarray, dict[str, float | int]]:
        """Sample DEM bilinearly at Unreal local metres `(x_east, y_south)`.

        Raises `ValueError` with raster and query bounds if any sample falls outside the raster
        (unless `allow_outside=True`) or touches a nodata pixel (unless `allow_nodata=True`).
        Returns `(heights_m, stats)`.
        """
        nx, ny = self._to_native_xy(x_m, y_m, origin_lat, origin_lon)
        col = (nx - self.x_min) / self.dx
        row = (self.y_max - ny) / self.dy

        outside = (col < 0.0) | (col > self.ncols - 1.0) | (row < 0.0) | (row > self.nrows - 1.0)
        n_out = int(outside.sum())
        if n_out and not allow_outside:
            rb = self.bounds_native
            qb = (float(nx.min()), float(ny.min()), float(nx.max()), float(ny.max()))
            raise ValueError(
                f"{label}: {n_out} of {nx.size} points fall outside DEM bounds "
                f"(CRS={self.crs}); query bounds={_fmt_bounds(qb)}, raster bounds={_fmt_bounds(rb)}"
            )

        # Bilinear footprint nodata check on the 4 surrounding pixels
        col_c = np.clip(col, 0.0, self.ncols - 1.0)
        row_c = np.clip(row, 0.0, self.nrows - 1.0)
        r0 = np.floor(row_c).astype(np.int64)
        c0 = np.floor(col_c).astype(np.int64)
        r1 = np.minimum(r0 + 1, self.nrows - 1)
        c1 = np.minimum(c0 + 1, self.ncols - 1)
        hit_nodata = ~outside & (
            self.nodata_mask[r0, c0]
            | self.nodata_mask[r0, c1]
            | self.nodata_mask[r1, c0]
            | self.nodata_mask[r1, c1]
        )
        n_nd = int(hit_nodata.sum())
        if n_nd and not allow_nodata:
            rb = self.bounds_native
            qb = (
                float(nx[hit_nodata].min()),
                float(ny[hit_nodata].min()),
                float(nx[hit_nodata].max()),
                float(ny[hit_nodata].max()),
            )
            raise ValueError(
                f"{label}: {n_nd} of {nx.size} points touch DEM nodata "
                f"(CRS={self.crs}); nodata hit bounds={_fmt_bounds(qb)}, "
                f"raster bounds={_fmt_bounds(rb)}"
            )

        heights = ndimage.map_coordinates(
            self.values, [row_c, col_c], order=1, mode="nearest"
        ).astype(np.float64)
        total = max(int(nx.size), 1)
        stats: dict[str, float | int] = {
            "total": int(nx.size),
            "outside_count": n_out,
            "outside_pct": round(100.0 * n_out / total, 2),
            "nodata_count": n_nd,
            "nodata_pct": round(100.0 * n_nd / total, 2),
            "filled_pct": round(100.0 * (n_out + n_nd) / total, 2),
        }
        return heights, stats


def _fmt_bounds(b: tuple[float, float, float, float]) -> str:
    return f"({b[0]:.4f}, {b[1]:.4f}, {b[2]:.4f}, {b[3]:.4f})"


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
    """Load OpenStreetMap XML (`.osm`) or Overpass API JSON (`.json`) including relations."""
    p = Path(path)
    text = p.read_text(encoding="utf-8")
    nodes: dict[int, tuple[float, float]] = {}
    ways: list[OsmWay] = []
    relations: list[OsmRelation] = []
    if p.suffix.lower() == ".json" or text.lstrip().startswith("{"):
        doc = json.loads(text)
        for el in doc.get("elements", []):
            kind = el.get("type")
            if kind == "node":
                nodes[int(el["id"])] = (float(el["lat"]), float(el["lon"]))
            elif kind == "way":
                tags = {str(k): str(v) for k, v in (el.get("tags") or {}).items()}
                ways.append(OsmWay(int(el["id"]), [int(n) for n in el.get("nodes", [])], tags))
            elif kind == "relation":
                tags = {str(k): str(v) for k, v in (el.get("tags") or {}).items()}
                members = [
                    (str(m.get("type", "")), int(m["ref"]), str(m.get("role", "")))
                    for m in el.get("members", [])
                    if "ref" in m
                ]
                relations.append(OsmRelation(int(el["id"]), members, tags))
        return OsmData(nodes=nodes, ways=ways, relations=relations)

    root = ET.fromstring(text)
    for elem in root:
        if elem.tag == "node":
            nodes[int(elem.attrib["id"])] = (float(elem.attrib["lat"]), float(elem.attrib["lon"]))
        elif elem.tag == "way":
            nids = [int(nd.attrib["ref"]) for nd in elem.findall("nd")]
            tags = {tg.attrib["k"]: tg.attrib["v"] for tg in elem.findall("tag")}
            ways.append(OsmWay(int(elem.attrib["id"]), nids, tags))
        elif elem.tag == "relation":
            members = [
                (m.attrib.get("type", ""), int(m.attrib["ref"]), m.attrib.get("role", ""))
                for m in elem.findall("member")
                if "ref" in m.attrib
            ]
            tags = {tg.attrib["k"]: tg.attrib["v"] for tg in elem.findall("tag")}
            relations.append(OsmRelation(int(elem.attrib["id"]), members, tags))
    return OsmData(nodes=nodes, ways=ways, relations=relations)


def _prepare_dem_array(
    values: np.ndarray, nodata: float | None, z_unit: str
) -> tuple[np.ndarray, np.ndarray]:
    """Return `(filled_metres_float32, raw_nodata_mask)`."""
    arr = values.astype(np.float32, copy=True)
    bad = ~np.isfinite(arr)
    if nodata is not None:
        bad |= np.isclose(arr, nodata, atol=1e-4)
    if bad.all():
        raise ValueError("DEM contains only nodata/NaN values")
    factor = VERTICAL_UNIT_FACTORS.get(z_unit.lower())
    if factor is None:
        raise ValueError(f"Unsupported vertical unit {z_unit!r}; use one of: meters, ft, ftus")
    filled = arr.copy()
    if bad.any():
        _, idx = ndimage.distance_transform_edt(bad, return_indices=True)
        filled[bad] = filled[idx[0][bad], idx[1][bad]]
    filled *= np.float32(factor)
    return filled, bad


def _resolve_crs_and_z_unit(
    detected_crs: str | None,
    detected_z_unit: str | None,
    requested_crs: str,
    requested_z_unit: str,
    path: Path,
) -> tuple[str, str]:
    crs_req = requested_crs.lower()
    if crs_req == "auto":
        if not detected_crs:
            raise ValueError(
                f"DEM {path}: could not determine CRS from file metadata; "
                f"pass --dem-crs ({', '.join(sorted(SUPPORTED_CRS))})"
            )
        crs = detected_crs.lower()
    else:
        crs = crs_req
    if crs not in SUPPORTED_CRS:
        raise ValueError(
            f"DEM {path}: unsupported CRS {crs!r}; supported: {', '.join(sorted(SUPPORTED_CRS))}"
        )

    z_req = requested_z_unit.lower()
    if z_req == "auto":
        if detected_z_unit:
            z_unit = detected_z_unit
        elif crs == "epsg:2263":
            raise ValueError(
                f"DEM {path}: EPSG:2263 heights may be in US survey feet or metres; "
                "specify --dem-z-unit (meters, ft, or ftus) or embed VerticalUnitsGeoKey (4099)"
            )
        else:
            z_unit = "meters"
    else:
        z_unit = z_req
    if z_unit not in VERTICAL_UNIT_FACTORS:
        raise ValueError(
            f"DEM {path}: unsupported vertical unit {z_unit!r}; use meters, ft, or ftus"
        )
    return crs, z_unit


def parse_geotiff_keys(tags: dict) -> tuple[str | None, str | None]:
    """Read `GeoKeyDirectoryTag` (34735) for EPSG CRS and vertical linear unit."""
    raw = tags.get(34735)
    if not raw or len(raw) < 4:
        return None, None
    num_keys = int(raw[3])
    keys: dict[int, int] = {}
    for i in range(num_keys):
        base = 4 + i * 4
        if base + 3 >= len(raw):
            break
        key_id, loc, count, val = (int(raw[base + j]) for j in range(4))
        if loc == 0 and count == 1:
            keys[key_id] = val
    crs: str | None = None
    proj_epsg = keys.get(3072)  # ProjectedCSTypeGeoKey
    geo_epsg = keys.get(2048)  # GeographicTypeGeoKey
    if proj_epsg and proj_epsg not in (0, 32767):
        crs = f"epsg:{proj_epsg}"
    elif geo_epsg and geo_epsg not in (0, 32767):
        crs = f"epsg:{geo_epsg}"
    v_unit_code = keys.get(4099)  # VerticalUnitsGeoKey
    z_unit = GEOTIFF_LINEAR_UNITS.get(v_unit_code) if v_unit_code else None
    return crs, z_unit


def load_dem_asc(
    path: str | Path,
    crs: str = "auto",
    z_unit: str = "auto",
) -> DemGrid:
    """Load an ESRI ASCII Grid (`.asc`) elevation raster."""
    p = Path(path)
    lines = p.read_text(encoding="utf-8").splitlines()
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

    detected_crs = (
        "epsg:4326"
        if crs.lower() == "auto"
        and (-180.0 <= xll <= 180.0)
        and (-90.0 <= y_max <= 90.0)
        and (dx < 0.1)
        else None
    )
    resolved_crs, resolved_z = _resolve_crs_and_z_unit(detected_crs, None, crs, z_unit, p)

    raw = np.fromstring(" ".join(lines[data_start:]), sep=" ", dtype=np.float32)
    if raw.size != ncols * nrows:
        raise ValueError(f"DEM {p}: expected {ncols * nrows} values, got {raw.size}")
    values, nodata_mask = _prepare_dem_array(raw.reshape(nrows, ncols), nodata, resolved_z)
    return DemGrid(
        values=values,
        nodata_mask=nodata_mask,
        x_min=xll,
        y_max=y_max,
        dx=dx,
        dy=dy,
        crs=resolved_crs,
        z_unit=resolved_z,
        nodata=nodata,
    )


def load_dem_tiff(
    path: str | Path,
    bounds: tuple[float, float, float, float] | None = None,
    crs: str = "auto",
    z_unit: str = "auto",
) -> DemGrid:
    """Load a single-band GeoTIFF (`.tif`/`.tiff`) using Pillow without GDAL/rasterio."""
    p = Path(path)
    # A 1 m USGS tile is 10012 px square, over Pillow's default decompression-bomb warning.
    Image.MAX_IMAGE_PIXELS = max(Image.MAX_IMAGE_PIXELS or 0, 200_000_000)
    with Image.open(p) as img:
        raw = np.asarray(img, dtype=np.float32)
        if raw.ndim != 2:
            raise ValueError(f"DEM {p}: expected single-band 2D raster, got shape {raw.shape}")
        nrows, ncols = raw.shape
        tags = getattr(img, "tag_v2", {})
        detected_crs, detected_z = parse_geotiff_keys(tags)
        nodata_tag = tags.get(42113)  # GDAL_NODATA ASCII tag
        nodata = float(str(nodata_tag).strip().rstrip("\x00")) if nodata_tag else None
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

    resolved_crs, resolved_z = _resolve_crs_and_z_unit(detected_crs, detected_z, crs, z_unit, p)
    values, nodata_mask = _prepare_dem_array(raw, nodata, resolved_z)
    return DemGrid(
        values=values,
        nodata_mask=nodata_mask,
        x_min=xll,
        y_max=y_max,
        dx=dx,
        dy=dy,
        crs=resolved_crs,
        z_unit=resolved_z,
        nodata=nodata,
    )


def load_dem(
    path: str | Path,
    bounds: tuple[float, float, float, float] | None = None,
    crs: str = "auto",
    z_unit: str = "auto",
) -> DemGrid:
    p = Path(path)
    if p.suffix.lower() in (".tif", ".tiff"):
        return load_dem_tiff(p, bounds=bounds, crs=crs, z_unit=z_unit)
    return load_dem_asc(p, crs=crs, z_unit=z_unit)


# ---------------------------------------------------------------------------
# Way splitting & fast directed loop tracing
# ---------------------------------------------------------------------------


def signed_area_xy(xy: np.ndarray) -> float:
    """Twice the signed shoelace area of a closed polygon.

    In Unreal coords (X east, Y south), counterclockwise geographic winding gives a NEGATIVE value.
    """
    x, y = xy[:, 0], xy[:, 1]
    return float(np.sum(x * np.roll(y, -1) - np.roll(x, -1) * y))


def loop_winding(xy: np.ndarray) -> str:
    """Return 'ccw' or 'cw' on a map viewed from above (+Z up, X east, Y south)."""
    return "ccw" if signed_area_xy(xy) < 0.0 else "cw"


def _way_matches_selector(
    way: OsmWay,
    way_ids: set[int] | None,
    name_filters: list[str] | None,
    include_paths: bool,
    highways: set[str] | None = None,
    extra_way_ids: set[int] | None = None,
) -> bool:
    if way_ids is not None:
        return way.way_id in way_ids
    if extra_way_ids and way.way_id in extra_way_ids:
        return True
    hw = way.tags.get("highway", "").strip().lower()
    if not hw:
        return False
    if highways:
        is_road = hw in highways
    else:
        is_road = hw in DRIVE_HIGHWAYS or (include_paths and hw in ("path", "bridleway", "footway"))
    if not is_road:
        return False
    if name_filters:
        wname = way.tags.get("name", "").lower()
        return any(f in wname for f in name_filters)
    return True


def split_ways_at_shared_nodes(ways: list[OsmWay]) -> list[OsmWay]:
    """Split every way at any internal node shared with another way (or repeated in itself)."""
    node_count: dict[int, int] = {}
    for w in ways:
        for nid in w.node_ids:
            node_count[nid] = node_count.get(nid, 0) + 1

    out: list[OsmWay] = []
    for w in ways:
        nids = w.node_ids
        if len(nids) < 2:
            continue
        start = 0
        for i in range(1, len(nids) - 1):
            if node_count.get(nids[i], 0) > 1:
                out.append(OsmWay(w.way_id, nids[start : i + 1], w.tags))
                start = i
        out.append(OsmWay(w.way_id, nids[start:], w.tags))
    return out


@dataclass
class TracedSegment:
    way: OsmWay
    node_ids: list[int]  # ordered along traversal direction (first..last)
    is_bridge: bool
    is_tunnel: bool
    was_oneway: bool


def _build_directed_adj(ways: list[OsmWay]) -> dict[int, list[TracedSegment]]:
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


def _seg_length_m(
    seg: TracedSegment, nodes: dict[int, tuple[float, float]], origin: tuple[float, float]
) -> float:
    pts = np.array([nodes[n] for n in seg.node_ids], dtype=np.float64)
    x, y = latlon_to_xy(pts[:, 0], pts[:, 1], origin[0], origin[1])
    return float(np.hypot(np.diff(x), np.diff(y)).sum())


def _cycle_xy(
    segs: list[TracedSegment], nodes: dict[int, tuple[float, float]], origin: tuple[float, float]
) -> np.ndarray:
    nids: list[int] = []
    for s in segs:
        nids.extend(s.node_ids[:-1])
    pts = np.array([nodes[n] for n in nids], dtype=np.float64)
    x, y = latlon_to_xy(pts[:, 0], pts[:, 1], origin[0], origin[1])
    return np.column_stack([x, y])


def _shortest_path_directed(
    adj: dict[int, list[TracedSegment]],
    seg_len: dict[int, float],
    start: int,
    goal: int,
) -> list[TracedSegment]:
    """Dijkstra shortest path over directed segments (O((V+E) log V))."""
    if start == goal:
        return []
    dist: dict[int, float] = {start: 0.0}
    prev: dict[int, tuple[int, TracedSegment]] = {}
    heap: list[tuple[float, int]] = [(0.0, start)]
    while heap:
        d, u = heapq.heappop(heap)
        if d > dist.get(u, math.inf):
            continue
        if u == goal:
            break
        for seg in adj.get(u, ()):
            v = seg.node_ids[-1]
            nd = d + seg_len[id(seg)]
            if nd < dist.get(v, math.inf):
                dist[v] = nd
                prev[v] = (u, seg)
                heapq.heappush(heap, (nd, v))
    if goal not in prev:
        raise ValueError(
            f"No directed path respecting oneway tags from node {start} to node {goal}"
        )
    path: list[TracedSegment] = []
    cur = goal
    while cur != start:
        u, seg = prev[cur]
        path.append(seg)
        cur = u
    path.reverse()
    return path


def _snap_waypoints(
    waypoints: list[tuple[float, float]],
    nodes: dict[int, tuple[float, float]],
    candidate_ids: set[int],
    origin: tuple[float, float],
) -> list[int]:
    cids = sorted(candidate_ids)
    pts = np.array([nodes[n] for n in cids], dtype=np.float64)
    cx, cy = latlon_to_xy(pts[:, 0], pts[:, 1], origin[0], origin[1])
    snapped: list[int] = []
    for lat, lon in waypoints:
        wx, wy = latlon_to_xy(lat, lon, origin[0], origin[1])
        d2 = (cx - wx) ** 2 + (cy - wy) ** 2
        snapped.append(cids[int(np.argmin(d2))])
    return snapped


def _trace_unambiguous_cycle(
    adj: dict[int, list[TracedSegment]], all_ways: list[OsmWay]
) -> list[TracedSegment]:
    """Trace a single closed directed cycle in O(E) without exponential enumeration."""
    # Collect unique junction vertices touched by these ways
    nodes_set = {w.node_ids[0] for w in all_ways} | {w.node_ids[-1] for w in all_ways}
    start = min(nodes_set)
    # Try each outgoing segment from start (usually 1 for one-way, 2 for two-way)
    for first in adj.get(start, ()):
        path = [first]
        used_seg_keys = {frozenset((first.node_ids[0], first.node_ids[-1], first.way.way_id))}
        cur = first.node_ids[-1]
        while cur != start:
            options = [
                s
                for s in adj.get(cur, ())
                if frozenset((s.node_ids[0], s.node_ids[-1], s.way.way_id)) not in used_seg_keys
            ]
            if not options:
                break
            if len(options) > 1:
                raise ValueError(
                    f"Ambiguous branch at OSM node {cur} ({len(options)} outgoing segments); "
                    "pass --way-ids, --name, or --waypoints to select the loop"
                )
            nxt = options[0]
            path.append(nxt)
            used_seg_keys.add(frozenset((nxt.node_ids[0], nxt.node_ids[-1], nxt.way.way_id)))
            cur = nxt.node_ids[-1]
        if cur == start and path:
            return path
    raise ValueError("Selected ways do not form a closed directed loop respecting oneway tags")


def trace_closed_loop(
    osm: OsmData,
    way_ids: set[int] | None = None,
    name_filters: list[str] | None = None,
    waypoints: list[tuple[float, float]] | None = None,
    include_paths: bool = False,
    direction: str | None = None,
    origin: tuple[float, float] | None = None,
    highways: set[str] | None = None,
    extra_way_ids: set[int] | None = None,
) -> tuple[list[TracedSegment], tuple[float, float], str]:
    """Select and trace a closed directed loop respecting `oneway:bicycle` ahead of `oneway`.

    Selection modes (fast, polynomial time):
      - `waypoints`: ordered (lat, lon) points connected by directed Dijkstra shortest paths.
      - `way_ids` / `name_filters`: filter ways, split at shared nodes, trace the loop in O(E).
      - None of the above: succeeds only if the road ways form a single unambiguous loop;
        otherwise refuses and asks for `--way-ids`, `--name`, or `--waypoints`.
    """
    norm_names = [s.strip().lower() for s in name_filters if s.strip()] if name_filters else None
    raw_roads = [
        w
        for w in osm.ways
        if _way_matches_selector(w, way_ids, norm_names, include_paths, highways, extra_way_ids)
    ]
    if not raw_roads:
        raise ValueError("No matching road ways found in OSM data")

    # Always split ways at shared nodes (item 3)
    split_roads = split_ways_at_shared_nodes(raw_roads)
    used_nodes = {nid for w in split_roads for nid in w.node_ids if nid in osm.nodes}
    if not used_nodes:
        raise ValueError("Road ways reference no known nodes")
    if origin is None:
        lats = [osm.nodes[n][0] for n in used_nodes]
        lons = [osm.nodes[n][1] for n in used_nodes]
        origin = (float(np.mean(lats)), float(np.mean(lons)))

    adj = _build_directed_adj(split_roads)

    if waypoints:
        if len(waypoints) < 2:
            raise ValueError("--waypoints requires at least 2 lat,lon points")
        seg_len = {
            id(seg): _seg_length_m(seg, osm.nodes, origin) for segs in adj.values() for seg in segs
        }
        snapped = _snap_waypoints(waypoints, osm.nodes, set(adj.keys()), origin)
        loop: list[TracedSegment] = []
        for i in range(len(snapped)):
            a, b = snapped[i], snapped[(i + 1) % len(snapped)]
            loop.extend(_shortest_path_directed(adj, seg_len, a, b))
        if not loop:
            raise ValueError("Waypoints collapsed to an empty loop")
    else:
        loop = _trace_unambiguous_cycle(adj, split_roads)

    got_dir = loop_winding(_cycle_xy(loop, osm.nodes, origin))
    if direction == "any":
        direction = None
    if direction in ("ccw", "cw") and got_dir != direction:
        if any(s.was_oneway for s in loop):
            raise ValueError(
                f"OSM oneway/oneway:bicycle tags force a {got_dir} loop, "
                f"contradicting requested --direction {direction}"
            )
        loop = [
            TracedSegment(s.way, list(reversed(s.node_ids)), s.is_bridge, s.is_tunnel, False)
            for s in reversed(loop)
        ]
        got_dir = direction

    return loop, origin, got_dir


def resample_loop_with_flags(
    segs: list[TracedSegment],
    osm: OsmData,
    origin: tuple[float, float],
    step_m: float = 1.0,
) -> tuple[np.ndarray, np.ndarray, np.ndarray]:
    """Resample closed traced loop to `step_m` spacing with per-sample bridge/tunnel masks."""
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
    """Return index spans `(start, end)` (inclusive) where `mask` is True on a closed array."""
    n = len(mask)
    if n == 0 or not mask.any():
        return []
    if mask.all():
        return [(0, n - 1)]
    offset = int(np.argmin(mask))
    rot = np.roll(mask, -offset)
    edges = np.flatnonzero(np.diff(np.r_[False, rot, False].astype(np.int8)))
    return [
        (int((a + offset) % n), int((b - 1 + offset) % n))
        for a, b in zip(edges[::2], edges[1::2], strict=True)
    ]


def _smooth_span(
    z: np.ndarray,
    spans: list[tuple[int, int]],
    pad_m: int,
    anchor_m: int,
) -> tuple[np.ndarray, list[dict[str, float | int]]]:
    n = len(z)
    out = z.copy()
    details: list[dict[str, float | int]] = []
    for start, end in spans:
        length = (end - start) % n + 1
        lo = (start - pad_m) % n
        hi = (end + pad_m) % n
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
    z, b_info = _smooth_span(z, closed_spans(bridge_mask), pad_m=pad_m, anchor_m=anchor_m)
    z, t_info = _smooth_span(z, closed_spans(tunnel_mask), pad_m=pad_m, anchor_m=anchor_m)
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


# ---------------------------------------------------------------------------
# Buildings & water (including multipolygon relations with inner island rings)
# ---------------------------------------------------------------------------


def _extract_polygon_rings_xy(
    geom: dict, origin_lat: float, origin_lon: float
) -> list[tuple[list[list[float]], list[list[list[float]]]]]:
    """Return `[(outer_ring_xy, [hole_ring_xy, ...]), ...]` in local metres."""
    gtype = geom.get("type")
    coords = geom.get("coordinates") or []
    polys = [coords] if gtype == "Polygon" else coords if gtype == "MultiPolygon" else []
    out: list[tuple[list[list[float]], list[list[list[float]]]]] = []
    for poly in polys:
        if not poly:
            continue
        outer = np.asarray(poly[0], dtype=np.float64)
        if outer.ndim != 2 or outer.shape[0] < 3:
            continue
        ox, oy = latlon_to_xy(outer[:, 1], outer[:, 0], origin_lat, origin_lon)
        holes: list[list[list[float]]] = []
        for hole_raw in poly[1:]:
            h = np.asarray(hole_raw, dtype=np.float64)
            if h.ndim == 2 and h.shape[0] >= 3:
                hx, hy = latlon_to_xy(h[:, 1], h[:, 0], origin_lat, origin_lon)
                holes.append(np.column_stack([hx, hy]).round(2).tolist())
        out.append((np.column_stack([ox, oy]).round(2).tolist(), holes))
    return out


def _stitch_rings(way_node_lists: list[list[int]]) -> list[list[int]]:
    """Stitch fragmented OSM way node sequences sharing endpoints into closed rings."""
    remaining = [list(w) for w in way_node_lists if len(w) >= 2]
    rings: list[list[int]] = []
    while remaining:
        ring = remaining.pop(0)
        progressed = True
        while ring[0] != ring[-1] and progressed:
            progressed = False
            for idx, seg in enumerate(remaining):
                if seg[0] == ring[-1]:
                    ring.extend(seg[1:])
                    remaining.pop(idx)
                    progressed = True
                    break
                if seg[-1] == ring[-1]:
                    ring.extend(reversed(seg[:-1]))
                    remaining.pop(idx)
                    progressed = True
                    break
                if seg[-1] == ring[0]:
                    ring = seg[:-1] + ring
                    remaining.pop(idx)
                    progressed = True
                    break
                if seg[0] == ring[0]:
                    ring = list(reversed(seg[1:])) + ring
                    remaining.pop(idx)
                    progressed = True
                    break
        if len(ring) >= 4 and ring[0] == ring[-1]:
            rings.append(ring)
    return rings


def _point_in_ring(px: float, py: float, ring: np.ndarray) -> bool:
    """Ray-casting point-in-polygon check."""
    inside = False
    n = len(ring)
    j = n - 1
    for i in range(n):
        xi, yi = float(ring[i, 0]), float(ring[i, 1])
        xj, yj = float(ring[j, 0]), float(ring[j, 1])
        if ((yi > py) != (yj > py)) and (px < (xj - xi) * (py - yi) / (yj - yi + 1e-18) + xi):
            inside = not inside
        j = i
    return inside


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
        h_ft = next(
            (props[k] for k in ("HEIGHTROOF", "heightroof", "height_roof") if props.get(k)), None
        )
        ground_ft = props.get("ground_elevation") or props.get("GROUNDELEV")
        h_m = props.get("height")
        if h_ft is not None:
            height_m = float(h_ft) * FT_TO_M
        elif h_m is not None:
            height_m = float(h_m)
        else:
            height_m = 18.0
        for ring, _holes in _extract_polygon_rings_xy(geom, origin_lat, origin_lon):
            arr = np.asarray(ring, dtype=np.float64)
            cx, cy = float(arr[:, 0].mean()), float(arr[:, 1].mean())
            if abs(cx) > half or abs(cy) > half:
                continue
            building = {
                "bin": props.get("BIN") or props.get("bin"),
                "height_m": round(height_m, 2),
                "polygon": ring,
            }
            if ground_ft not in (None, ""):
                building["ground_m"] = round(float(ground_ft) * FT_TO_M, 2)
            out.append(building)
    return out


def _ring_xy_from_nodes(
    nids: list[int], osm: OsmData, origin_lat: float, origin_lon: float
) -> np.ndarray | None:
    pts = [osm.nodes[n] for n in nids if n in osm.nodes]
    if len(pts) < 4:
        return None
    arr = np.asarray(pts, dtype=np.float64)
    x, y = latlon_to_xy(arr[:, 0], arr[:, 1], origin_lat, origin_lon)
    return np.column_stack([x, y])


def extract_water(
    osm: OsmData,
    origin_lat: float,
    origin_lon: float,
    dem: DemGrid,
    water_geojson: str | Path | None = None,
) -> list[dict]:
    """Extract water polygons from OSM closed ways, OSM multipolygon relations (keeping inner
    rings as `holes`), and optional GeoJSON."""
    out: list[dict] = []
    way_map = {w.way_id: w for w in osm.ways}
    claimed_way_ids: set[int] = set()

    # 1. Multipolygon water relations (e.g. The Reservoir, The Lake with islands)
    for rel in osm.relations:
        if not rel.is_water_multipolygon:
            continue
        outer_ways: list[list[int]] = []
        inner_ways: list[list[int]] = []
        for mtype, mref, role in rel.members:
            if mtype != "way":
                continue
            w = way_map.get(mref)
            if w is None:
                continue
            claimed_way_ids.add(mref)
            if role == "inner":
                inner_ways.append(w.node_ids)
            else:
                outer_ways.append(w.node_ids)
        outer_rings = [
            r
            for nids in _stitch_rings(outer_ways)
            if (r := _ring_xy_from_nodes(nids, osm, origin_lat, origin_lon)) is not None
        ]
        inner_rings = [
            r
            for nids in _stitch_rings(inner_ways)
            if (r := _ring_xy_from_nodes(nids, osm, origin_lat, origin_lon)) is not None
        ]
        holes_by_outer: list[list[list[list[float]]]] = [[] for _ in outer_rings]
        for inner in inner_rings:
            # Assign each inner island ring to the smallest enclosing outer ring
            best_idx = None
            best_area = math.inf
            pt = inner[0]
            for i, outer in enumerate(outer_rings):
                if _point_in_ring(float(pt[0]), float(pt[1]), outer):
                    area = abs(signed_area_xy(outer))
                    if area < best_area:
                        best_area = area
                        best_idx = i
            if best_idx is not None:
                holes_by_outer[best_idx].append(inner.round(2).tolist())
        name = rel.tags.get("name", f"water_rel_{rel.rel_id}")
        for outer, holes in zip(outer_rings, holes_by_outer, strict=True):
            zs, _ = dem.sample_world_xy(
                outer[:, 0],
                outer[:, 1],
                origin_lat,
                origin_lon,
                allow_outside=True,
                allow_nodata=True,
                label=f"water {name}",
            )
            out.append(
                {
                    "name": name,
                    "surface_z_m": round(float(np.median(zs)), 2),
                    "polygon": outer.round(2).tolist(),
                    "holes": holes,
                }
            )

    # 2. Standalone closed water ways not already part of a multipolygon relation
    for w in osm.ways:
        if w.way_id in claimed_way_ids or not w.is_water:
            continue
        ring = _ring_xy_from_nodes(w.node_ids, osm, origin_lat, origin_lon)
        if ring is None:
            continue
        name = w.tags.get("name", f"water_{w.way_id}")
        zs, _ = dem.sample_world_xy(
            ring[:, 0],
            ring[:, 1],
            origin_lat,
            origin_lon,
            allow_outside=True,
            allow_nodata=True,
            label=f"water {name}",
        )
        out.append(
            {
                "name": name,
                "surface_z_m": round(float(np.median(zs)), 2),
                "polygon": ring.round(2).tolist(),
                "holes": [],
            }
        )

    # 3. Optional hydrography GeoJSON
    if water_geojson:
        doc = json.loads(Path(water_geojson).read_text(encoding="utf-8"))
        for i, feat in enumerate(doc.get("features", [])):
            props = feat.get("properties") or {}
            geom = feat.get("geometry") or {}
            name = props.get("NAME") or props.get("name") or f"water_geojson_{i}"
            for ring, holes in _extract_polygon_rings_xy(geom, origin_lat, origin_lon):
                arr = np.asarray(ring, dtype=np.float64)
                zs, _ = dem.sample_world_xy(
                    arr[:, 0],
                    arr[:, 1],
                    origin_lat,
                    origin_lon,
                    allow_outside=True,
                    allow_nodata=True,
                    label=f"water {name}",
                )
                out.append(
                    {
                        "name": name,
                        "surface_z_m": round(float(np.median(zs)), 2),
                        "polygon": ring,
                        "holes": holes,
                    }
                )
    return out


# ---------------------------------------------------------------------------
# Grid export & CLI
# ---------------------------------------------------------------------------


def resample_height_grid(
    dem: DemGrid, res: int, extent_m: float, origin_lat: float, origin_lon: float
) -> tuple[np.ndarray, dict[str, float | int]]:
    """Resample DEM onto a square `(res, res)` world grid (row 0 north = -Y, col 0 west = -X).

    Allows margin outside raster / nodata for the wider landscape and returns fill statistics.
    """
    coords = (np.arange(res, dtype=np.float64) - (res - 1) * 0.5) * (extent_m / (res - 1))
    x, y = np.meshgrid(coords, coords, indexing="xy")
    heights, stats = dem.sample_world_xy(
        x, y, origin_lat, origin_lon, allow_outside=True, allow_nodata=True, label="landscape"
    )
    return heights.astype(np.float32), stats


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


def _default_views(xyz: np.ndarray, region_name: str) -> list:
    n = len(xyz)
    k_ahead = min(30, max(1, n - 1))
    slug = region_name.lower().replace(" ", "_")
    views = []
    for name, k in (("start", 0), (f"ride_00_{slug}", n // 4), ("mid", n // 2)):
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
    dem_z_unit: str = "auto",
    dem_bounds: tuple[float, float, float, float] | None = None,
    way_ids: set[int] | None = None,
    name_filters: list[str] | None = None,
    waypoints: list[tuple[float, float]] | None = None,
    include_paths: bool = False,
    origin: tuple[float, float] | None = None,
    highways: set[str] | None = None,
    extra_way_ids: set[int] | None = None,
    start: tuple[float, float] | None = None,
    buildings_path: str | Path | None = None,
    water_geojson: str | Path | None = None,
    expected_km: float | None = None,
    expected_climb_m: float | None = None,
    tolerance_pct: float = 10.0,
) -> dict:
    """Run the offline conversion and return the validation report dict."""
    _validate_res(res, "--res")
    osm = load_osm(osm_path)
    dem = load_dem(dem_path, bounds=dem_bounds, crs=dem_crs, z_unit=dem_z_unit)
    segs, origin_ll, winding = trace_closed_loop(
        osm,
        way_ids=way_ids,
        name_filters=name_filters,
        waypoints=waypoints,
        include_paths=include_paths,
        direction=direction,
        origin=origin,
        highways=highways,
        extra_way_ids=extra_way_ids,
    )
    xy, bridge_mask, tunnel_mask = resample_loop_with_flags(segs, osm, origin_ll, step_m=1.0)
    if start is not None:
        sx, sy = latlon_to_xy(start[0], start[1], origin_ll[0], origin_ll[1])
        first = int(np.argmin(np.hypot(xy[:, 0] - sx, xy[:, 1] - sy)))
        xy, bridge_mask, tunnel_mask = (
            np.roll(a, -first, axis=0) for a in (xy, bridge_mask, tunnel_mask)
        )
    # Loop samples MUST fall strictly inside DEM bounds and NOT touch nodata.
    z_raw, _ = dem.sample_world_xy(
        xy[:, 0],
        xy[:, 1],
        origin_ll[0],
        origin_ll[1],
        allow_outside=False,
        allow_nodata=False,
        label="loop",
    )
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

    checks: dict[str, bool] = {}
    if expected_km is not None:
        err = abs(metrics["km"] - expected_km) / max(expected_km, 1e-6) * 100.0
        checks["length_ok"] = err <= tolerance_pct
    if expected_climb_m is not None:
        err = abs(metrics["climb_1m_m"] - expected_climb_m) / max(expected_climb_m, 1e-6) * 100.0
        checks["climb_ok"] = err <= tolerance_pct

    ride_dir = Path(ride_out)
    ride_dir.mkdir(parents=True, exist_ok=True)
    h_ride, landscape_stats = resample_height_grid(dem, res, extent_m, origin_ll[0], origin_ll[1])
    encode_height_r16(h_ride, z_scale).tofile(ride_dir / "height.r16")
    # 255 where height.r16 is filled in: outside the DEM, or its nodata (open water).
    filled = dem.filled_world_xy(
        *np.meshgrid(*2 * [np.linspace(-extent_m / 2, extent_m / 2, res)]),
        origin_ll[0],
        origin_ll[1],
    )
    (filled * np.uint8(255)).tofile(ride_dir / "nodata.r8")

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

    water = extract_water(osm, origin_ll[0], origin_ll[1], dem, water_geojson)
    if water:
        (ride_dir / "water.json").write_text(json.dumps(water, indent=1), encoding="utf-8")
    buildings = (
        extract_buildings(buildings_path, origin_ll[0], origin_ll[1], extent_m)
        if buildings_path
        else []
    )
    if buildings:
        (ride_dir / "buildings.json").write_text(json.dumps(buildings), encoding="utf-8")

    if plan_out is not None:
        pdir = Path(plan_out)
        pdir.mkdir(parents=True, exist_ok=True)
        h_plan, _ = resample_height_grid(dem, plan_res, extent_m, origin_ll[0], origin_ll[1])
        np.save(pdir / "height.npy", h_plan)
        zeros = np.zeros((plan_res, plan_res), dtype=np.float16)
        weights = {
            k: (np.ones((plan_res, plan_res), dtype=np.float16) if k == "meadow" else zeros)
            for k in PLAN_BIOMES
        }
        np.savez_compressed(pdir / "weights.npz", **weights)
        xyz_10m = xyz_1m[::10]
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
        "dem_crs": dem.crs,
        "dem_z_unit": dem.z_unit,
        "dem_bounds_native": [round(v, 4) for v in dem.bounds_native],
        "landscape_fill": landscape_stats,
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


def _parse_waypoints(raw: str | None) -> list[tuple[float, float]] | None:
    if not raw:
        return None
    pts: list[tuple[float, float]] = []
    for item in raw.split(";"):
        item = item.strip()
        if not item:
            continue
        lat_s, lon_s = item.split(",")
        pts.append((float(lat_s.strip()), float(lon_s.strip())))
    return pts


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
    parser.add_argument(
        "--dem-crs",
        default="auto",
        help=f"DEM CRS: auto or one of {', '.join(sorted(SUPPORTED_CRS))}",
    )
    parser.add_argument(
        "--dem-z-unit",
        default="auto",
        help="DEM vertical unit: auto, meters, ft, or ftus",
    )
    parser.add_argument("--dem-bounds", help="xmin,ymin,xmax,ymax for untagged GeoTIFFs")
    parser.add_argument("--way-ids", help="Comma-separated OSM way ids to include")
    parser.add_argument(
        "--name",
        dest="name_filters",
        help="Comma-separated road name filters (e.g. 'West Drive,East Drive')",
    )
    parser.add_argument(
        "--waypoints",
        help="Semicolon-separated ordered lat,lon waypoints (shortest paths between them)",
    )
    parser.add_argument("--include-paths", action="store_true")
    parser.add_argument("--origin", help="lat,lon origin (default: mean of loop nodes)")
    parser.add_argument(
        "--highways", help="Comma-separated highway classes to use instead of the road defaults"
    )
    parser.add_argument("--extra-way-ids", help="OSM way ids to add to the selected ways")
    parser.add_argument("--start", help="lat,lon: start the loop at its nearest point")
    parser.add_argument("--buildings", help="Optional NYC Building Footprints GeoJSON")
    parser.add_argument("--water-geojson", help="Optional hydrography GeoJSON")
    parser.add_argument("--expected-km", type=float)
    parser.add_argument("--expected-climb-m", type=float)
    parser.add_argument("--tolerance-pct", type=float, default=10.0)
    args = parser.parse_args(argv)

    way_ids = {int(x) for x in args.way_ids.split(",") if x.strip()} if args.way_ids else None
    name_filters = (
        [x.strip() for x in args.name_filters.split(",") if x.strip()]
        if args.name_filters
        else None
    )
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
        dem_z_unit=args.dem_z_unit,
        dem_bounds=_parse_bounds(args.dem_bounds),
        way_ids=way_ids,
        name_filters=name_filters,
        waypoints=_parse_waypoints(args.waypoints),
        include_paths=args.include_paths,
        origin=origin,
        highways=set(args.highways.split(",")) if args.highways else None,
        extra_way_ids=(
            {int(x) for x in args.extra_way_ids.split(",")} if args.extra_way_ids else None
        ),
        start=tuple(float(v) for v in args.start.split(",")) if args.start else None,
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
