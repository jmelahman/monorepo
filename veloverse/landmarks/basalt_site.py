"""Find real road eyes and test the join against the triangulated Ride Hub plan."""

import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from basalt import ORIGIN, SEA
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]


def terrain(plan):
    info = json.loads((plan / "info.json").read_text())
    n = info["size"]
    height = np.fromfile(plan / "height.r16", "<u2").reshape(n, n).astype(float)
    return (height - 32768) * info["z_scale"] / 12800, info["spacing"] / 100, info["road_half"]


def measure(out, plan):
    height, step, half = terrain(plan)
    routes = json.loads((plan / "routes.json").read_text())

    def clearance(local):
        p = local + ORIGIN
        g = p[..., :2] / step + len(height) // 2
        i, j = np.moveaxis(g.astype(int), -1, 0)
        u, v = np.moveaxis(g - g.astype(int), -1, 0)
        h = height[j, i] * (1 - np.maximum(u, v)) + height[j + 1, i + 1] * np.minimum(u, v)
        return p[..., 2] - h - np.where(u >= v, height[j, i + 1], height[j + 1, i]) * abs(u - v)

    def ray_margin(eyes, target):
        # Linear between crossings of a grid edge or the u=v diagonal.
        # Test those breakpoints, including the endpoints, even at grazing angles.
        def grid(p):
            x, y = ((p + ORIGIN)[..., :2] / step).T
            return np.stack((x, y, x - y), axis=-1)

        delta = grid(eyes) - grid(target)
        extent = int(np.ceil(abs(delta).max())) + 1
        lines = np.floor(grid(target))[:, None] + np.arange(-extent, extent + 1)
        t = (lines - grid(target)[:, None]) / np.where(delta == 0, 1, delta)[:, :, None]
        t = np.clip(t.reshape(len(eyes), -1), 0, 1)
        return clearance(target + (eyes - target)[:, None] * t[..., None]).min(axis=1)

    verts = np.unique(np.load(out / "target.npz")["points"].reshape(-1, 3), axis=0)
    gap = clearance(verts)
    cover = -gap[verts[:, 2] < 1.5].max()
    print("minimum base cover", cover)
    assert cover > 0
    tree = cKDTree(verts[(gap > 0) & (verts[:, 2] > SEA)])
    eyes = []
    for line in [*routes["routes"].values(), *routes["extra"], routes["island"]]:
        a = np.array(line) - ORIGIN + [0, 0, 1.55]
        dx, dy = np.gradient(a[:, :2], axis=0).T
        side = np.stack([-dy, dx, np.zeros(len(a))], axis=1)
        side *= half / np.maximum(1e-7, np.linalg.norm(side, axis=1, keepdims=True))
        near = np.linalg.norm(a, axis=1) < 450
        eyes.append(np.stack([a[near], (a + side)[near], (a - side)[near]]))
    samples = np.concatenate(eyes, axis=1)
    cams = {}
    edges = np.unique(samples[1:].reshape(-1, 3), axis=0)
    distance, _ = tree.query(edges)
    print("closest edge", distance.min(), edges[distance.argmin()] + ORIGIN)
    # Test a shoulder beneath the highest crown, the secondary stack
    # and an outer wave-cut step independently against the terrain.
    targets = []
    for x in (-16, 9, 35):
        part = tree.data[abs(tree.data[:, 0] - x) < 5]
        targets.append(part[part[:, 2].argmax()] - [0, 0, 1])

    def check(group):
        return np.stack([ray_margin(group, t) for t in targets], axis=1)

    order = distance.argsort()
    for batch in np.array_split(order, 1 + len(order) // 160):
        margin = check(edges[batch])
        clear = margin.min(axis=1) > 0
        if clear.any():
            cams["nearest"] = edges[batch[clear][0]]
            print("clear edge", distance[batch[clear][0]], margin[clear][0])
            break
    else:
        raise ValueError("No unblocked road edge")
    tour = np.array(routes["routes"]["tour"])
    stations = np.r_[0, np.linalg.norm(np.diff(tour, axis=0), axis=1).cumsum()]
    # Approaching along the turnout bend, look past the existing cliff
    # at (700,5292) rather than through it.
    k = np.linalg.norm(tour[:, :2] - [789, 5172], axis=1).argmin()
    cams["reveal"] = tour[k] - ORIGIN + [0, 0, 1.55]
    print("tour station", stations[k], "road", tour[k])
    for name, eye in cams.items():
        margin = check(eye[None])[0]
        print(name, eye + ORIGIN, "margins", margin)
        assert margin.min() > 0
        order = np.linalg.norm(tree.data - eye, axis=1).argsort()
        for batch in np.array_split(order, 1 + len(order) // 256):
            clear = ray_margin(tree.data[batch], eye) > 0
            if clear.any():
                print(
                    "nearest terrain-visible sample",
                    np.linalg.norm(tree.data[batch[clear][0]] - eye),
                )
                break
        else:
            raise ValueError(f"No visible vertices from {name}")
    (out / "origin.json").write_text(json.dumps(ORIGIN.tolist()))
    (out / "eyes.json").write_text(json.dumps({k: v.tolist() for k, v in cams.items()}, indent=2))


if __name__ == "__main__":
    measure(Path(sys.argv[1]), Path(sys.argv[2]))
