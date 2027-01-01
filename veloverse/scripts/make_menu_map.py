"""Draws the island map the route screen shows: a hillshaded relief of the world's heightmap,
cropped to the land, and beside it how world positions land on it.

    Content/Menu/map.jpg    the picture, 1232 px wide
    Content/Menu/map.json   {"width", "height", "scale", "x0", "y0", "labels"}: a point at world
                            (x, y) cm is at (x * scale + x0, y * scale + y0) px, and each island's
                            name sits at its labels entry, in px
    Content/Menu/SourceSerif4-Semibold.ttf and SourceSerif-OFL.txt, Inter-*.ttf and Inter-OFL.txt
                            the titles' serif, the sans for everything else, and their
                            licences, copied from Veloverse/Fonts
    Content/Menu/Lucide.ttf and Lucide-LICENSE.txt
                            the icons' font, cut to the glyphs RideMenuStyle.h's Icons use

The game reads both at run time (DirectoriesToAlwaysStageAsNonUFS in DefaultGame.ini packages
them). Run with uv run --with numpy --with pillow python -I scripts/make_menu_map.py

A town map (OC_HUB a source with no "tour" ride, e.g. Central Park's level_cp) is cropped to its
rides instead of to the land, has its water (the Sand layer) painted as water and no labels, and is
written as OC_MENU_STEM.jpg and .json (map by default).
"""

import json
import os
import shutil
import sys

import numpy as np
from PIL import Image

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import oc_map

HUB = os.environ.get("OC_HUB") or "/workspace/ue/world_gen/ride_hub"
OUT = os.environ.get("OC_MENU") or oc_map.default_menu_out()
WIDTH = 1232
STEM = os.environ.get("OC_MENU_STEM") or "map"
TOWN_PAD_M = 250  # ground kept round a town map's rides
WATER = np.array([0x1B, 0x3C, 0x4E], np.float32)
LAKE_CELLS = 170  # smaller patches of a town map's water layer are ball diamonds
PAD = 120  # heightmap pixels of sea kept round the land
COAST = "The Coast"
FONTS = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "Veloverse", "Fonts")


# Slightly exaggerated biome palette for the satellite map: unmistakable per-region identity
# (glacial Frostholm, emerald Greenwood, heather-purple Moor, alpine-slate Vael, warm Harbour
# beaches and urban footprint) while keeping contrast so route lines and white pins pop.
BIOME_COLOURS = {
    "Snow": np.array([0xD8, 0xE6, 0xF2], np.float32),
    "Forest": np.array([0x22, 0x5A, 0x33], np.float32),
    "Litter": np.array([0x1D, 0x4A, 0x2A], np.float32),
    "Heath": np.array([0x6E, 0x4B, 0x7E], np.float32),
    "Rock": np.array([0x82, 0x86, 0x8C], np.float32),
    "Grass": np.array([0x47, 0x75, 0x3C], np.float32),
    "Dirt": np.array([0x66, 0x62, 0x5A], np.float32),
    "Verge": np.array([0x5A, 0x65, 0x4B], np.float32),
    "Sand": np.array([0xC8, 0xB2, 0x7C], np.float32),
    "Desert": np.array([0xB4, 0x9B, 0x72], np.float32),
}


def load_biomes(hub, n, r0, r1, c0, c1):
    """Blend the landscape's .r8 biome weight maps into an RGB albedo for the cropped land."""
    total = np.zeros((r1 - r0, c1 - c0), np.float32)
    rgb = np.zeros((r1 - r0, c1 - c0, 3), np.float32)
    for name, col in BIOME_COLOURS.items():
        path = os.path.join(hub, f"{name}.r8")
        if not os.path.exists(path):
            continue
        w = np.fromfile(path, np.uint8).reshape(n, n)[r0:r1, c0:c1].astype(np.float32) / 255.0
        # Slight power curve boosts dominant biome purity so regions read cleanly at menu scale.
        w = w**0.85
        rgb += w[..., None] * col
        total += w
    return rgb / np.maximum(total[..., None], 1e-4), total


def lakes(mask, least=LAKE_CELLS):
    """The mask without its connected patches of under `least` cells."""
    out, seen = np.zeros_like(mask), np.zeros_like(mask)
    for start in zip(*np.nonzero(mask), strict=True):
        if seen[start]:
            continue
        seen[start] = True
        patch = [start]
        for r, c in patch:  # grows as it goes: a flood fill
            for cell in ((r - 1, c), (r + 1, c), (r, c - 1), (r, c + 1)):
                inside = 0 <= cell[0] < mask.shape[0] and 0 <= cell[1] < mask.shape[1]
                if inside and mask[cell] and not seen[cell]:
                    seen[cell] = True
                    patch.append(cell)
        if len(patch) >= least:
            out[tuple(np.array(patch).T)] = True
    return out


def relief(height, spacing_m, biome_rgb=None, biome_w=None):
    """Land shaded with biome albedos + subtle alpine peak lift and NW hillshade; the sea
    darkens from coastal teal to deep navy."""
    gy, gx = np.gradient(height, spacing_m)
    azimuth, altitude = np.radians(315), np.radians(40)
    slope = np.arctan(np.hypot(gx, gy))
    aspect = np.arctan2(-gx, gy)
    shade = np.sin(altitude) * np.cos(slope)
    shade += np.cos(altitude) * np.sin(slope) * np.cos(azimuth - aspect)
    shade = np.clip(shade, 0, 1)[..., None]

    t = np.clip(height / 800, 0, 1)[..., None] ** 0.6
    low = np.array([0x3E, 0x52, 0x3F], np.float32)
    high = np.array([0xC9, 0xC2, 0xB2], np.float32)
    base = low * (1 - t) + high * t
    if biome_rgb is not None and biome_w is not None:
        has_w = np.clip(biome_w, 0, 1)[..., None]
        base = base * (1 - has_w) + biome_rgb * has_w
        # Subtle alpine snow-dusting on the highest Vael/Frostholm ridges (>380 m).
        ridge = np.clip((height - 380.0) / 220.0, 0, 1)[..., None] * 0.45
        base = base * (1 - ridge) + np.array([0xDF, 0xEA, 0xF4], np.float32) * ridge

    land = base * (0.48 + 0.70 * shade)
    depth = np.clip(-height / 28, 0, 1)[..., None]
    shallow = np.array([0x1B, 0x3C, 0x4E], np.float32)
    deep = np.array([0x0B, 0x17, 0x22], np.float32)
    sea = shallow * (1 - depth) + deep * depth
    return np.where((height > 0.5)[..., None], land, sea)


def _load_source_json(hub, preferred, fallback):
    path = os.path.join(hub, preferred)
    if not os.path.exists(path):
        path = os.path.join(hub, fallback)
    with open(path) as f:
        return json.load(f)


def main():
    info = _load_source_json(HUB, "ride_info.json", "info.json")
    routes = _load_source_json(HUB, "ride_routes.json", "routes.json")["routes"]
    n, spacing_m = info["size"], info["spacing"] / 100
    raw = np.fromfile(os.path.join(HUB, "height.r16"), "<u2").reshape(n, n).astype(np.float32)
    height = (raw - 32768) * info["z_scale"] / 128 / 100
    rides = {r["key"]: r for r in info["rides"]}
    is_inner_sound = info.get("asset_root") == "/Game/World_v2"
    town = "tour" not in rides and not is_inner_sound
    if town:  # the land runs to the edge: crop to the rides
        ridden = np.concatenate([np.array(routes[k])[:, :2] for k in rides])
        cells = ridden / spacing_m + (n - 1) / 2
        pad = round(TOWN_PAD_M / spacing_m)
        (c_low, r_low), (c_high, r_high) = cells.min(0).astype(int), cells.max(0).astype(int)
        rows, cols, margin = np.array([r_low, r_high]), np.array([c_low, c_high]), pad
    else:
        (rows, cols), margin = np.where(height > 0.5), PAD
    r0, r1 = max(rows.min() - margin, 0), min(rows.max() + margin, n - 1)
    c0, c1 = max(cols.min() - margin, 0), min(cols.max() + margin, n - 1)
    biome_rgb, biome_w = load_biomes(HUB, n, r0, r1, c0, c1)
    picture = relief(height[r0:r1, c0:c1], spacing_m, biome_rgb, biome_w)
    if town:
        water = np.fromfile(os.path.join(HUB, "Sand.r8"), np.uint8).reshape(n, n)[r0:r1, c0:c1]
        wet = lakes(water > 127)
        picture = np.where(wet[..., None], WATER, picture)
    else:
        crater_path = os.path.join(HUB, "crater_lake.r8")
        if os.path.exists(crater_path):
            crater = np.fromfile(crater_path, np.uint8).reshape(n, n)[r0:r1, c0:c1]
            picture = np.where((crater > 127)[..., None], WATER, picture)
    tall = round(WIDTH * (r1 - r0) / (c1 - c0))
    image = Image.fromarray(np.clip(picture, 0, 255).astype(np.uint8))
    image = image.resize((WIDTH, tall), Image.LANCZOS)

    # The heightmap's centre is the world's origin; routes.json is in metres.
    px = WIDTH / (c1 - c0)
    scale = px / (100 * spacing_m)
    x0 = ((n - 1) / 2 - c0) * px
    y0 = ((n - 1) / 2 - r0) * px

    labels = {}
    if not town and "tour" in rides:
        # Each island's label goes at the middle of the grand tour's stretch on it.
        tour = np.array(routes["tour"])[:, :2] * 100
        along = np.concatenate([[0], np.cumsum(np.hypot(*np.diff(tour, axis=0).T))])
        stretches = rides["tour"]["stretches"]
        stretch_scale = along[-1] / max(sum(length for _, length in stretches), 1)
        done = 0.0
        for name, length in stretches:
            a = np.searchsorted(along, done * stretch_scale)
            b = max(np.searchsorted(along, (done + length) * stretch_scale), a + 1)
            done += length
            if name != COAST and name not in labels:
                x, y = tour[a:b].mean(0)
                labels[name] = [round(x * scale + x0, 1), round(y * scale + y0, 1)]
    elif not town:
        # Place each region's label at the centroid of all route segments passing through it.
        samples: dict[str, list[np.ndarray]] = {}
        for key, ride in rides.items():
            pts = np.array(routes.get(key, ()), np.float64)
            if len(pts) < 2:
                continue
            pts_cm = pts[:, :2] * 100
            along = np.concatenate([[0], np.cumsum(np.hypot(*np.diff(pts_cm, axis=0).T))])
            stretches = ride.get("stretches") or []
            if not stretches:
                continue
            stretch_scale = along[-1] / max(sum(length for _, length in stretches), 1)
            done = 0.0
            for name, length in stretches:
                a = np.searchsorted(along, done * stretch_scale)
                b = max(np.searchsorted(along, (done + length) * stretch_scale), a + 1)
                done += length
                samples.setdefault(name, []).append(pts_cm[a:b])
        for name, chunks in samples.items():
            x, y = np.concatenate(chunks).mean(0)
            labels[name] = [round(float(x * scale + x0), 1), round(float(y * scale + y0), 1)]

    os.makedirs(OUT, exist_ok=True)
    image.save(os.path.join(OUT, f"{STEM}.jpg"), quality=88)
    meta = {"width": WIDTH, "height": tall, "scale": scale, "x0": x0, "y0": y0, "labels": labels}
    with open(os.path.join(OUT, f"{STEM}.json"), "w") as f:
        json.dump(meta, f, indent=1)
    sans = [f"Inter-{w}.ttf" for w in ("Regular", "Medium", "Bold", "Black")]
    for name in [
        "SourceSerif4-Semibold.ttf",
        "SourceSerif-OFL.txt",
        *sans,
        "Inter-OFL.txt",
        "Lucide.ttf",
        "Lucide-LICENSE.txt",
    ]:
        dst = os.path.join(OUT, name)
        if STEM == "map" or not os.path.exists(dst):
            shutil.copyfile(os.path.join(FONTS, name), dst)
    print(f"wrote {OUT}/{STEM}.jpg ({WIDTH}x{tall}) and {STEM}.json, labels {sorted(labels)}")


if __name__ == "__main__":
    main()
