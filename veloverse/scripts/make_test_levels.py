"""Small test-level sources for fast visual iteration: one biome/feature of the hub world.

Reads the generated hub source (OC_SRC, default /workspace/ue/world_gen/ride_hub) and writes
three small sources with only the landscape, roads, trees, rails, props and features around one
fixed view each:

- snow:   ride_04_frostholm, snowy road, rocks and pines
- gravel: ride_03_vael, the alpine dirt path and meadow
- street: feat_city_avenue, the downtown avenue

Each landscape is COMPONENTS (8 by default) 127-quad components a side, centred on the view and
aligned to the world's component grid, so world positions stay identical and the shared world
materials (MI_WorldGround, MI_WorldRoad, grass types, feature kits) work unchanged. Written to
OC_TEST_OUT (default /workspace/ue/world_gen/ride_test_levels/<name>).

    uv run -q --no-project python -I scripts/make_test_levels.py
    uv run -q --no-project python -I scripts/make_test_levels.py snow street
"""

import json
import os
import shutil
import sys

BASE = os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub")
OUT = os.environ.get("OC_TEST_OUT", "/workspace/ue/world_gen/ride_test_levels")
QUADS = 127
COMPONENTS = 8
MARGIN_CM = 500.0

# The view each test level centres on. The view name must exist in the hub's info.json or
# features.json; its eye and target are copied into the test source unchanged.
TEST_LEVELS = {
    "snow": {"view": "ride_04_frostholm", "components": COMPONENTS},
    "gravel": {"view": "ride_03_vael", "components": COMPONENTS},
    "street": {"view": "feat_city_avenue", "components": COMPONENTS},
}


def _load_json(path):
    with open(path) as f:
        return json.load(f)


def _views(base):
    views = list((base.get("info") or {}).get("views") or [])
    views += list((base.get("features") or {}).get("views") or [])
    return {v[0]: v for v in views}


def window_for_view(info, view, components=COMPONENTS):
    """[row, col, full_size] of the cropped grid and the cropped side, centred on the view's eye
    and aligned to the hub's component grid. The cropped side is components * QUADS + 1, so it
    is whole components too."""
    size = int(info["size"])
    spacing = float(info["spacing"])
    n = int(components) * QUADS + 1
    max_component = (size - 1) // QUADS - int(components)
    if max_component < 0:
        raise ValueError(f"components={components} is larger than the {size} source")
    half = (size - 1) / 2.0
    eye = view[1]
    # Sample index of the eye, then the component start whose window centres on it.
    col = float(eye[0]) * 100.0 / spacing + half
    row = float(eye[1]) * 100.0 / spacing + half
    cc = round((col - (n - 1) / 2.0) / QUADS)
    rr = round((row - (n - 1) / 2.0) / QUADS)
    cc = min(max(cc, 0), max_component)
    rr = min(max(rr, 0), max_component)
    return [rr * QUADS, cc * QUADS, size]


def world_bounds_cm(info, window, n=None):
    """(x0, y0, x1, y1) of the cropped landscape in world cm. `info` is the full hub info;
    `n` is the cropped side (defaults to info's size for an uncropped map)."""
    size = int(window[2])
    r0, c0 = int(window[0]), int(window[1])
    n = int(n or info["size"])
    spacing = float(info["spacing"])
    half = (size - 1) / 2.0
    x0 = (c0 - half) * spacing
    y0 = (r0 - half) * spacing
    return x0, y0, x0 + (n - 1) * spacing, y0 + (n - 1) * spacing


def _inside(x, y, bounds, margin=0.0):
    x0, y0, x1, y1 = bounds
    return x0 - margin <= x <= x1 + margin and y0 - margin <= y <= y1 + margin


def crop_plane(src, dst, width, height, r0, c0, n, bytes_per_sample):
    row_bytes = n * bytes_per_sample
    with open(src, "rb") as f, open(dst, "wb") as out:
        for row in range(r0, r0 + n):
            if row >= height:
                raise ValueError(f"{src}: row {row} past {height}")
            f.seek((row * width + c0) * bytes_per_sample)
            out.write(f.read(row_bytes))


def _gltf_bounds_cm(path):
    """(x0, y0, x1, y1) cm of a gltf's positions, or None when it has no bounds."""
    with open(path) as f:
        doc = json.load(f)
    lo_hi = []
    for a in doc.get("accessors", []):
        if len(a.get("min") or ()) == 3 and len(a.get("max") or ()) == 3:
            lo_hi.append((a["min"], a["max"]))
    if not lo_hi:
        return None
    # glTF is metres, +Y up: world x is gltf x, world y is gltf z.
    x0 = min(v[0][0] for v in lo_hi) * 100.0
    x1 = max(v[1][0] for v in lo_hi) * 100.0
    y0 = min(v[0][2] for v in lo_hi) * 100.0
    y1 = max(v[1][2] for v in lo_hi) * 100.0
    return x0, y0, x1, y1


def _intersects(a, b, margin=0.0):
    return not (
        a[2] < b[0] - margin or a[0] > b[2] + margin or a[3] < b[1] - margin or a[1] > b[3] + margin
    )


def _copy_roads(base, out, bounds):
    kept = 0
    for name in sorted(os.listdir(base)):
        if not (name.startswith("road_") and name.endswith(".gltf")):
            continue
        box = _gltf_bounds_cm(f"{base}/{name}")
        if box is None or _intersects(box, bounds, 1200.0):
            shutil.copy2(f"{base}/{name}", f"{out}/{name}")
            kept += 1
    return kept


def _filter_features(base, bounds, spec=None):
    if spec is None:
        spec = _load_json(f"{base}/features.json")
    x0, y0, x1, y1 = bounds
    x0 -= MARGIN_CM
    x1 += MARGIN_CM
    y0 -= MARGIN_CM
    y1 += MARGIN_CM

    def inside(x, y):
        return x0 <= x <= x1 and y0 <= y <= y1

    items = [it for it in spec.get("items", []) if inside(float(it[2]), float(it[3]))]
    spin = [it for it in spec.get("spin", []) if inside(float(it[1]), float(it[2]))]
    used = {it[1] for it in items} | {it[0] for it in spin}
    used_groups = {it[0] for it in items}
    meshes = {k: v for k, v in spec.get("meshes", {}).items() if k in used}
    for key, source in meshes.items():
        if source.startswith("gltf:"):
            gltf = source[5:]
            name = f"feat_{gltf}.gltf"
            if not os.path.exists(f"{base}/{name}"):
                raise FileNotFoundError(f"features.json mesh {key} wants {base}/{name}")
    groups = {k: v for k, v in spec.get("groups", {}).items() if k in used_groups}
    clear = [c for c in spec.get("clear", []) if inside(float(c[0]) * 100, float(c[1]) * 100)]
    return {
        "paints": spec.get("paints", {}),
        "textures": spec.get("textures", {}),
        "clear": clear,
        "meshes": meshes,
        "groups": groups,
        "items": items,
        "spin": spin,
        "views": [],
    }


def _filter_rails(base, bounds):
    if not os.path.exists(f"{base}/rails.json"):
        return []
    runs = _load_json(f"{base}/rails.json")
    kept = []
    for run in runs:
        if any(_inside(p[0], p[1], bounds, 200.0) for p in run):
            kept.append(run)
    return kept


def _filter_props(base, bounds):
    if not os.path.exists(f"{base}/props.json"):
        return []
    items = _load_json(f"{base}/props.json")
    return [it for it in items if _inside(float(it[1]), float(it[2]), bounds, 200.0)]


def _filter_roundabouts(base, bounds):
    if not os.path.exists(f"{base}/roundabouts.json"):
        return []
    items = _load_json(f"{base}/roundabouts.json")
    return [it for it in items if _inside(float(it["x"]), float(it["y"]), bounds, 2000.0)]


def _filter_trail(base, bounds):
    if not os.path.exists(f"{base}/trail.json"):
        return None
    trail = _load_json(f"{base}/trail.json")
    posts = [p for p in trail.get("posts", []) if _inside(p[0], p[1], bounds, 200.0)]
    spans = []
    for s in trail.get("spans", []):
        if _inside(s[0], s[1], bounds, 200.0) or _inside(s[3], s[4], bounds, 200.0):
            spans.append(s)
    lamps = [p for p in trail.get("lamps", []) if _inside(p[0], p[1], bounds, 200.0)]
    if not (posts or spans or lamps):
        return None
    return {"posts": posts, "spans": spans, "lamps": lamps}


def _filter_routes(base, bounds):
    if not os.path.exists(f"{base}/routes.json"):
        return {"island": []}
    island = _load_json(f"{base}/routes.json").get("island", [])
    x0, y0, x1, y1 = (v / 100.0 for v in bounds)
    return {"island": [p for p in island if x0 <= p[0] <= x1 and y0 <= p[1] <= y1]}


def make_level(name, base=BASE, out_root=OUT):
    spec = TEST_LEVELS[name]
    info = _load_json(f"{base}/info.json")
    features_src = _load_json(f"{base}/features.json")
    views = _views({"info": info, "features": features_src})
    if spec["view"] not in views:
        raise KeyError(f"{spec['view']} not in {base} views")
    view = views[spec["view"]]
    window = window_for_view(info, view, spec["components"])
    r0, c0, full = window
    n = spec["components"] * QUADS + 1
    bounds = world_bounds_cm(info, window, n)
    out = os.path.join(out_root, name)
    os.makedirs(out, exist_ok=True)
    # Clear previous generated data (keep the directory itself).
    for entry in os.listdir(out):
        p = os.path.join(out, entry)
        if os.path.isdir(p):
            shutil.rmtree(p)
        else:
            os.remove(p)
    # Landscape: height and each layer, cropped to the window.
    crop_plane(f"{base}/height.r16", f"{out}/height.r16", full, full, r0, c0, n, 2)
    for layer in info["layers"]:
        crop_plane(f"{base}/{layer}.r8", f"{out}/{layer}.r8", full, full, r0, c0, n, 1)
    # Shared road fold maps are tiny and read by _road_look; keep them so clear values match.
    for name in ("road_dist.png", "road_fine.png", "road_town.png", "road_town.json"):
        if os.path.exists(f"{base}/{name}"):
            shutil.copy2(f"{base}/{name}", f"{out}/{name}")
    # Trees and far trees.
    for fname in ("trees.json", "trees_far.json"):
        path = f"{base}/{fname}"
        if not os.path.exists(path):
            with open(f"{out}/{fname}", "w") as f:
                json.dump([], f)
            continue
        stems = _load_json(path)
        kept = [t for t in stems if _inside(float(t[1]), float(t[2]), bounds)]
        with open(f"{out}/{fname}", "w") as f:
            json.dump(kept, f, separators=(",", ":"))
    # Rails, props, roundabouts, trail.
    with open(f"{out}/rails.json", "w") as f:
        json.dump(_filter_rails(base, bounds), f, separators=(",", ":"))
    with open(f"{out}/props.json", "w") as f:
        json.dump(_filter_props(base, bounds), f, separators=(",", ":"))
    with open(f"{out}/roundabouts.json", "w") as f:
        json.dump(_filter_roundabouts(base, bounds), f, separators=(",", ":"))
    trail = _filter_trail(base, bounds)
    if trail is not None:
        with open(f"{out}/trail.json", "w") as f:
            json.dump(trail, f, separators=(",", ":"))
    with open(f"{out}/routes.json", "w") as f:
        json.dump(_filter_routes(base, bounds), f, separators=(",", ":"))
    roads = _copy_roads(base, out, bounds)
    features = _filter_features(base, bounds, features_src)
    with open(f"{out}/features.json", "w") as f:
        json.dump(features, f, separators=(",", ":"))
    for source in features["meshes"].values():
        if source.startswith("gltf:"):
            gltf = source[5:]
            fname = f"feat_{gltf}.gltf"
            shutil.copy2(f"{base}/{fname}", f"{out}/{fname}")
    # The test level's info: cropped grid side, crop window and the chosen view.
    test_info = dict(info)
    test_info["size"] = n
    test_info["window"] = window
    test_info["views"] = [view]
    # routes/track data are not built for test levels; keep only the one ride's name fields.
    with open(f"{out}/info.json", "w") as f:
        json.dump(test_info, f, indent=1)
    return {
        "name": name,
        "out": out,
        "size": n,
        "window": window,
        "bounds_cm": bounds,
        "roads": roads,
        "features_items": len(features["items"]),
        "features_meshes": len(features["meshes"]),
        "view": view[0],
        "stems": len(_load_json(f"{out}/trees.json")),
    }


def main(argv=None):
    names = list(argv if argv is not None else sys.argv[1:])
    if not names:
        names = list(TEST_LEVELS)
    for name in names:
        if name not in TEST_LEVELS:
            raise SystemExit(f"unknown test level {name!r}: choose from {sorted(TEST_LEVELS)}")
        summary = make_level(name)
        print(
            f"{name}: {summary['size']} samples, window {summary['window']}, "
            f"{summary['stems']} trees, {summary['roads']} roads, "
            f"{summary['features_items']} feature items / {summary['features_meshes']} meshes, "
            f"view {summary['view']} -> {summary['out']}"
        )


if __name__ == "__main__":
    main()
