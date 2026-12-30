"""Find real road eyes and test the join against the triangulated Ride Hub plan."""

import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]
from tors import ORIGIN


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
    tree = cKDTree(verts[gap > 0])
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
    for name, group in [("centre", samples[0]), ("edge", samples[1:].reshape(-1, 3))]:
        d, _ = tree.query(group)
        eye = group[d.argmin()]
        print(name, d.min(), eye, eye + ORIGIN)
        cams[name] = eye.tolist()
    line = np.array(routes["routes"]["moor_cliffs"]) - ORIGIN + [0, 0, 1.55]
    length = np.r_[0, np.cumsum(np.linalg.norm(np.diff(line, axis=0), axis=1))]
    at = length[np.linalg.norm(line - cams["edge"], axis=1).argmin()]
    near = np.flatnonzero(abs(length - at) < 400)
    clear = np.ones(len(near), bool)
    tips = []
    for x in (-26, -2, 22):
        # Aim at the highest exposed point on each crown, two metres below its tip.
        crown = verts[abs(verts[:, 0] - x) < 5]
        tip = crown[crown[:, 2].argmax()] - [0, 0, 2]
        tips.append(tip)
        clear &= ray_margin(line[near], tip) > 0
        print("tip", tip, "edge ray clearance", ray_margin(np.array([cams["edge"]]), tip)[0])
    edges = np.unique(samples[1:].reshape(-1, 3), axis=0)
    distances, _ = tree.query(edges)
    order = distances.argsort()
    for start in range(0, len(order), 256):
        batch = order[start : start + 256]
        margins = np.stack([ray_margin(edges[batch], tip) for tip in tips], axis=1)
        visible = margins.min(axis=1) > 0
        if visible.any():
            print("nearest crown margins", margins[visible][0])
            i = batch[visible][0]
            cams["nearest"] = edges[i].tolist()
            print("nearest clear", distances[i], edges[i], edges[i] + ORIGIN)
            break
    else:
        raise ValueError("No clear road edge")
    if not clear.any():
        raise ValueError("No three-crown sightline")
    runs = np.split(near[clear], np.where(np.diff(near[clear]) > 1)[0] + 1)
    best = max(runs, key=lambda r: length[r[-1]] - length[r[0]])
    print(
        "clear stretch", length[best[-1]] - length[best[0]], "offsets", length[best[[0, -1]]] - at
    )
    for name, station in [
        ("reveal", np.mean(length[best[[0, -1]]])),
        ("minus", at - 150),
        ("plus", at + 150),
    ]:
        eye = line[abs(length - station).argmin()]
        print(
            "station",
            length[abs(length - station).argmin()],
            "margins",
            [float(ray_margin(eye[None], t)[0]) for t in tips],
        )
        cams[name] = eye.tolist()
        print(name, eye, eye + ORIGIN)
    # The nearest exposed vertex can still be hidden behind a ridge.
    for name in ("nearest", "reveal"):
        eye = np.array(cams[name])
        distance = np.linalg.norm(tree.data - eye, axis=1)
        order = distance.argsort()
        for start in range(0, len(order), 256):
            batch = order[start : start + 256]
            margin = ray_margin(tree.data[batch], eye)
            if np.any(margin > 0):
                i = batch[margin > 0][0]
                print(
                    name,
                    "terrain-visible sample",
                    distance[i],
                    tree.data[i],
                    "clearance",
                    margin[margin > 0][0],
                )
                break
        else:
            raise ValueError(f"No visible rock from {name}")
    (out / "eyes.json").write_text(json.dumps(cams, indent=2))


if __name__ == "__main__":
    measure(Path(sys.argv[1]), Path(sys.argv[2]))
