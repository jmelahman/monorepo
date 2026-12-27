"""Finds roads of a built world with the ground missing beside or under them: a drop of more than
DEEP below the road that isn't under a deck or a bridge, or out over the sea. make_world_level
fails on one; test_road_ground.py checks a built world, as does this by itself:

    python road_ground.py [ride folder, default OC_SRC or /workspace/ue/world_gen/ride_hub]

The clearing under the roads once dug 16 m out of the Harbour-Greenwood pass (27 Dec).
"""

import json
import os
import sys
from pathlib import Path

import numpy as np
from scipy import ndimage
from scipy.spatial import cKDTree

DEEP = 2.0  # m under the road
SIDES = (-2.25, 0.0, 2.25)  # m across it
DECK = 8.0  # m: a road this near a deck may stand over anything
BRIDGE = 15.0  # m from an island bridge
SEA = 0.3  # ground under this is the sea's bed


def holes(h, spacing, roads, decks=(), bridges=()):
    """[(road, from point, to point, deepest drop, (x, y))] along `roads` ((n, 3) m each) over the
    ground `h` (metres, `spacing` m apart, centred on the origin). `decks` and `bridges` are
    (n, 2+) points the ground may fall away near."""
    half = (len(h) - 1) / 2
    near = [
        (cKDTree(np.asarray(p, float)[:, :2]), r)
        for p, r in ((decks, DECK), (bridges, BRIDGE))
        if len(p)
    ]

    def at(p):
        return ndimage.map_coordinates(h, p[:, ::-1].T / spacing + half, order=1)

    out = []
    for i, road in enumerate(roads):
        road = np.asarray(road, float)
        if len(road) < 3:
            continue
        xy, z = road[:, :2], road[:, 2]
        d = np.gradient(xy, axis=0)
        d /= np.maximum(np.linalg.norm(d, axis=1), 1e-6)[:, None]
        side = np.c_[-d[:, 1], d[:, 0]]
        drop = np.max([z - at(xy + side * o) for o in SIDES], axis=0)
        bad = (drop > DEEP) & (at(xy) >= SEA)
        for tree, r in near:
            bad &= tree.query(xy)[0] >= r
        lab, n = ndimage.label(bad)
        for k in range(1, n + 1):
            s = np.flatnonzero(lab == k)
            j = s[np.argmax(drop[s])]
            out.append(
                (i, int(s[0]), int(s[-1]), float(drop[j]), (float(xy[j, 0]), float(xy[j, 1])))
            )
    return out


def describe(found):
    return "; ".join(
        f"road {i} points {a}-{b}, {drop:.1f} m down at ({x:.0f}, {y:.0f})"
        for i, a, b, drop, (x, y) in found
    )


def built_holes(folder):
    """holes() of a ride folder as make_world_level wrote it: every road of routes.json "extra"."""
    folder = Path(folder)
    info = json.loads((folder / "info.json").read_text())
    spec = json.loads((folder / "routes.json").read_text())
    res = info["size"]
    raw = np.fromfile(folder / "height.r16", "<u2").reshape(res, res)
    h = (raw.astype(np.float32) - 32768) * info["z_scale"] / 12800
    island = spec.get("island", [])
    bridges = [p for a, b in spec.get("bridges", []) for p in island[a : b + 1]]
    decks = [p for deck in spec.get("decks", []) for p in deck]
    return holes(h, info["spacing"] / 100, spec["extra"], decks, bridges)


if __name__ == "__main__":
    src = sys.argv[1] if len(sys.argv) > 1 else os.environ.get("OC_SRC")
    found = built_holes(src or "/workspace/ue/world_gen/ride_hub")
    if found:
        sys.exit(f"ground missing by the road: {describe(found)}")
    print("no road stands over missing ground")
