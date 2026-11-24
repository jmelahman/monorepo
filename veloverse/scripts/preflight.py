"""Offline pre-flight for a hub build: seconds of numpy, not a ~25 min step, to find a bad verge.

    preflight.py [SRC]   (default /workspace/ue/world_gen/ride_hub; needs numpy, scipy, pillow)

Reads the layer weights (*.r8, a 7 m sample each) and road_dist.png that make_world_level.py
wrote, and profiles each layer's mean weight by distance from the nearest road centre, split into
the green stretches and the dry ones (desert, beach). It fails (exit 1) when the green verge
isn't carpet: bare layers (Dirt, Rock, Verge, Sand, Desert) over BARE_MAX of the weight between
the tarmac's edge and VERGE_OUT m, the strip the g1 work cleared (a7981716). Run it after
make_world_level.py and before queuing a build.

The cameras: every still view in info.json and features.json is checked against the carved
heights (height.r16) and the rocks (features.json, each a column of its mesh's size, as
make_features.road_view sizes them). A sight line through the ground or a rock, or an eye under
the ground, fails; an eye over AERIAL m above the ground is listed, as no rider sees from there
(feat_tower's eye stood 150 m up, facing cliffs, in v99).
"""

import itertools
import json
import sys
from pathlib import Path

import numpy as np
from PIL import Image

DIST_NEAR = 16.0  # make_world_level.DIST_NEAR: the offsets' range in road_dist.png
ROAD_EDGE, VERGE_OUT = 3.5, 10.0  # the verge checked, in m from the road centre
BARE_MAX = 0.15
GREEN = ("Grass", "Heath", "Forest")
BARE = ("Dirt", "Rock", "Verge", "Sand", "Desert")
AERIAL = 60.0  # m over the ground below the eye: a drone's view, not a rider's
STEP = 3.5  # m between the sight line's samples (half a height sample)


def load(src):
    size = round(Path(src, "Grass.r8").stat().st_size ** 0.5)
    layers = {}
    for f in sorted(Path(src).glob("*.r8")):
        layers[f.stem] = np.fromfile(f, np.uint8).reshape(size, size).astype(np.float32) / 255
    enc = np.asarray(Image.open(Path(src, "road_dist.png")))[:size, :size]
    near = enc[..., 2] > 127
    off = (enc[..., :2].astype(np.float32) / 255 * 2 - 1) * DIST_NEAR
    dist = np.where(near, np.hypot(off[..., 0], off[..., 1]), np.inf)
    return layers, dist


def profile(layers, dist, mask, edges):
    rows = []
    for a, b in itertools.pairwise(edges):
        sel = mask & (dist >= a) & (dist < b)
        n = int(sel.sum())
        rows.append((a, b, n, {k: float(v[sel].mean()) if n else 0.0 for k, v in layers.items()}))
    return rows


def heights(src):
    info = json.loads(Path(src, "info.json").read_text())
    n = info["size"]
    q = np.fromfile(Path(src, "height.r16"), "<u2").reshape(n, n).astype(np.float32)
    return (q - 32768) * info["z_scale"] / 128 / 100, info["spacing"] / 100


def ground(h, spacing, x, y):
    """Bilinear height at (x, y) m; the origin is the grid's centre."""
    n = h.shape[0]
    c = np.clip(np.asarray(x) / spacing + (n - 1) / 2, 0, n - 1.001)
    r = np.clip(np.asarray(y) / spacing + (n - 1) / 2, 0, n - 1.001)
    c0, r0 = c.astype(int), r.astype(int)
    fc, fr = c - c0, r - r0
    top = h[r0, c0] * (1 - fc) + h[r0, c0 + 1] * fc
    bot = h[r0 + 1, c0] * (1 - fc) + h[r0 + 1, c0 + 1] * fc
    return top * (1 - fr) + bot * fr


def rocks(src):
    """[x, y, base z, size] m per rock, sized as make_features.road_view sizes them."""
    feats = json.loads(Path(src, "features.json").read_text())
    sys.path.insert(0, str(Path(__file__).parent))
    from make_features import _mesh_size  # scipy only when the cameras run

    rows = [
        [it[2] / 100, it[3] / 100, it[4] / 100, it[6] * _mesh_size(it[1])]
        for it in feats["items"]
        if it[0] in ("Cliffs", "Stacks", "Rocks")
    ]
    return np.array(rows, dtype=float).reshape(-1, 4), feats.get("views", [])


def check_view(h, spacing, rock, eye, target):
    """(height over the ground, what blocks the sight line or None)."""
    eye, target = np.asarray(eye, float), np.asarray(target, float)
    over = float(eye[2] - ground(h, spacing, eye[0], eye[1]))
    length = float(np.hypot(*(target[:2] - eye[:2])))
    if length < 1:
        return over, None
    # From 2 m past the eye to 5 m short of the target: the landmark's own ground isn't a block.
    t = np.arange(2.0, max(length - 5.0, 2.0), STEP) / length
    pts = eye + (target - eye) * t[:, None]
    under = pts[:, 2] < ground(h, spacing, pts[:, 0], pts[:, 1]) - 0.5
    # A target under the ground aims at a face (sea_cliffs looks at the cliff below the road), so
    # the line meets it short of the target: only the first 75% of such a line must be clear.
    if target[2] < ground(h, spacing, target[0], target[1]) - 1:
        under &= t < 0.75
    if under.any():
        return over, f"ground at {t[under.argmax()] * length:.0f} m"
    if len(rock):
        # The rocks across the line, each a column as tall as its size, up to 90% of the way: one
        # beside the target hides little of a wide view (`above`). Only the column's core, a
        # quarter of its size round, blocks: road_view keeps half its size clear to place a
        # camera, but a slender sea stack 7 m off sea_cliffs' line frames the cliff, not hides it.
        far = pts[t < 0.9]
        d = np.hypot(far[:, None, 0] - rock[None, :, 0], far[:, None, 1] - rock[None, :, 1])
        inside = (d < rock[None, :, 3] / 4) & (far[:, None, 2] < (rock[:, 2] + rock[:, 3])[None])
        # A rock the target stands on or in (a cliff landmark) isn't a block either.
        at_target = np.hypot(*(rock[:, :2] - target[:2]).T) < rock[:, 3] / 2 + 5
        inside &= ~at_target[None]
        if inside.any():
            i = int(inside.any(1).argmax())
            return over, f"rock {rock[inside[i].argmax(), 3]:.0f} m tall at {t[i] * length:.0f} m"
    return over, None


def cameras(src):
    h, spacing = heights(src)
    rock, feat_views = rocks(src)
    views = json.loads(Path(src, "info.json").read_text()).get("views", []) + feat_views
    ok = True
    print(f"cameras: {len(views)} views, {len(rock)} rocks")
    for name, eye, target in views:
        over, block = check_view(h, spacing, rock, eye, target)
        bad = block is not None or over < 0.3
        note = []
        if over < 0.3:
            note.append(f"eye {over:.1f} m under the ground")
        if block:
            note.append(f"sight blocked by {block}")
        if over > AERIAL and name != "above":
            note.append(f"eye {over:.0f} m up: aerial")
        if note:
            print(f"  {'FAIL' if bad else 'note'} {name}: " + "; ".join(note))
        ok &= not bad
    return ok


def main(src):
    layers, dist = load(src)
    green_w = sum(layers[k] for k in GREEN if k in layers)
    bare_w = sum(layers[k] for k in BARE if k in layers)
    # Dry where desert and sand hold most of the sample's weight; green everywhere else.
    dry = (layers.get("Desert", 0) + layers.get("Sand", 0)) > 0.5
    green = ~dry
    edges = np.arange(0, DIST_NEAR + 1, 2.0)
    names = [k for k in (*GREEN, *BARE, "Snow") if k in layers]
    ok = True
    for label, mask in (("green", green), ("dry", dry)):
        print(f"{label} stretches, mean weight by distance from the road centre:")
        print("   m       n  " + " ".join(f"{k[:6]:>6}" for k in names))
        for a, b, n, w in profile(layers, dist, mask, edges):
            print(f"{a:4.0f}-{b:<3.0f}{n:7d}  " + " ".join(f"{w[k]:6.2f}" for k in names))
    sel = green & (dist >= ROAD_EDGE) & (dist < VERGE_OUT)
    if sel.any():
        bare = float(bare_w[sel].mean())
        carpet = float(green_w[sel].mean())
        worst = float(np.percentile(bare_w[sel], 95))
        verdict = "ok" if bare <= BARE_MAX else "FAIL"
        ok &= bare <= BARE_MAX
        print(
            f"green verge {ROAD_EDGE}-{VERGE_OUT} m: carpet {carpet:.2f}, bare {bare:.2f} "
            f"(95th percentile {worst:.2f}, limit {BARE_MAX}): {verdict}"
        )
    ok &= cameras(src)
    print("PREFLIGHT " + ("OK" if ok else "FAILED"))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1] if len(sys.argv) > 1 else "/workspace/ue/world_gen/ride_hub"))
