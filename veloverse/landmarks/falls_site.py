"""Road-eye, terrain closure and viewshed check against the carved Vael plan."""

import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]
from waterfall import AXES, ORIGIN, water


def measure(out, plan):
    info = json.loads((plan / "info.json").read_text())
    routes = json.loads((plan / "routes.json").read_text())
    n = info["size"]
    height = (
        (np.fromfile(plan / "height.r16", "<u2").reshape(n, n).astype(float) - 32768)
        * info["z_scale"]
        / 12800
    )

    def clearance(local):
        p = local @ AXES.T + ORIGIN
        g = p[..., :2] * 100 / info["spacing"] + (n - 1) / 2
        i, j = np.moveaxis(g.astype(int), -1, 0)
        u, v = np.moveaxis(g - g.astype(int), -1, 0)
        floor = height[j, i] * (1 - np.maximum(u, v)) + height[j + 1, i + 1] * np.minimum(u, v)
        floor += np.where(u >= v, height[j, i + 1], height[j + 1, i]) * abs(u - v)
        return p[..., 2] - floor

    rock = np.load(out / "target.npz")["points"].reshape(-1, 3)
    spray = np.array(water(0)[0])
    ends = clearance(spray[spray[:, 1] > 94])
    print("minimum feeder cover", -ends.max())
    assert ends.max() < 0
    cover = -clearance(rock[rock[:, 2] < 2.2]).min()
    print("closure minimum cover", -clearance(rock[rock[:, 2] < 2.2]).max(), "max", cover)
    assert clearance(rock[rock[:, 2] < 2.2]).max() < 0

    def visible(eyes):
        # Landscape occlusion only. Sample all drops, including the lower
        # one so an eye that just clears the crest isn't selected.
        clear = np.ones(len(eyes), bool)
        for target in [[-4, 2, 55], [-4, 12, 80], [-5, -11, 33]]:
            rays = (
                eyes[:, None, :]
                + (target - eyes[:, None, :]) * np.arange(0.005, 1, 0.005)[None, :, None]
            )
            clear &= clearance(rays).min(axis=1) > 0
        return clear

    eyes = []
    for line in [*routes["routes"].values(), *routes["extra"], routes["island"]]:
        a = np.array(line)
        tangent = np.gradient(a[:, :2], axis=0)
        side = np.column_stack((-tangent[:, 1], tangent[:, 0], np.zeros(len(a))))
        side /= np.maximum(1e-8, np.linalg.norm(side, axis=1, keepdims=True))
        near = np.linalg.norm(a - ORIGIN, axis=1) < 400
        eyes.append(
            np.stack(
                [
                    (a[near] + side[near] * off + [0, 0, 1.55] - ORIGIN) @ AXES
                    for off in (0, info["road_half"], -info["road_half"])
                ]
            )
        )
    samples = np.concatenate(eyes, axis=1)
    cameras = {}
    edges = samples[1:].reshape(-1, 3)
    for name, points in [
        ("rock", rock),
        ("pool", spray[spray[:, 1] < -16]),
        ("fall", spray[spray[:, 2] > 27]),
    ]:
        tree = cKDTree(points[clearance(points) > 0])
        for group in (samples[0], edges):
            d, _ = tree.query(group)
            eye = group[d.argmin()]
            print(name, d.min(), eye, eye @ AXES.T + ORIGIN)
            if name == "rock" and group is edges:
                cameras["road"] = eye.tolist()
                # Check nearest candidates first and bound ray storage even
                # when many routes share this road.
                unique = np.unique(edges, axis=0)
                distances, _ = tree.query(unique)
                order = distances.argsort()
                for start in range(0, len(order), 256):
                    batch = order[start : start + 256]
                    good = batch[visible(unique[batch])]
                    if len(good):
                        eye = unique[good[0]]
                        cameras["nearest_clear"] = eye.tolist()
                        print("nearest_clear", distances[good[0]], eye, eye @ AXES.T + ORIGIN)
                        break
                else:
                    raise ValueError("No clear road edge view")
    line = np.array(routes["routes"]["vael_high"])
    local = (line + np.array([0, 0, 1.55]) - ORIGIN) @ AXES
    length = np.r_[0, np.cumsum(np.linalg.norm(np.diff(line, axis=0), axis=1))]
    index = np.linalg.norm(local - cameras["road"], axis=1).argmin()

    for offset, label in [(-150, "road_minus_150"), (150, "road_plus_150")]:
        i = abs(length - length[index] - offset).argmin()
        cameras[label] = local[i].tolist()
        print(label, i, local[i], line[i] + [0, 0, 1.55])
    # March from eye to the drops. Landscape occlusion only.
    ids = np.where(abs(length - length[index]) < 240)[0]
    clear = visible(local[ids])
    runs = np.split(ids[clear], np.where(np.diff(ids[clear]) > 1)[0] + 1)
    if not clear.any():
        raise ValueError("No complete view throughout the bend")
    best = max(runs, key=lambda run: length[run[-1]] - length[run[0]])
    # Centre the review on the longest uninterrupted view, independent of route sampling.
    middle = (length[best[0]] + length[best[-1]]) / 2
    cameras["approach"] = local[best[np.argmin(abs(length[best] - middle))]].tolist()
    print("visible", best[0], best[-1], length[best[-1]] - length[best[0]])
    (out / "eyes.json").write_text(json.dumps(cameras, indent=2))


if __name__ == "__main__":
    measure(Path(sys.argv[1]), Path(sys.argv[2]))
