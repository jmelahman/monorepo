"""Optional siting check against the carved Ride Hub plan. No editor required."""

import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from scipy.spatial import cKDTree  # ty: ignore[unresolved-import]

ORIGIN = np.array([1640.48, -5832.77, 171.5])
C, S = np.cos(np.deg2rad(225)), np.sin(np.deg2rad(225))
AXES = np.array([[S, C, 0], [-C, S, 0], [0, 0, 1]])


def measure(out, plan):
    info = json.loads((plan / "info.json").read_text())
    roads = json.loads((plan / "routes.json").read_text())
    n = info["size"]
    heights = (
        (np.fromfile(plan / "height.r16", "<u2").reshape(n, n).astype(float) - 32768)
        * info["z_scale"]
        / 12800
    )
    points = np.load(out / "target.npz")["points"].reshape(-1, 3)
    masks = np.load(out / "facies.npy").reshape(-1, 4)
    world = points @ AXES.T + ORIGIN
    grid = world[:, :2] * 100 / info["spacing"] + (n - 1) / 2
    i, j = grid.astype(int).T
    u, v = (grid - grid.astype(int)).T
    # Match Ground.surface's triangle split, not a bilinear approximation.
    floor = heights[j, i] * (1 - np.maximum(u, v)) + heights[j + 1, i + 1] * np.minimum(u, v)
    floor += np.where(u >= v, heights[j, i + 1], heights[j + 1, i]) * abs(u - v)
    above = world[:, 2] - floor
    print("Minimum cover over closure (m)", -above[points[:, 2] <= 3.1].max())
    assert np.all(above[points[:, 2] <= 3.1] < 0)
    eyes = []
    for route in [*roads["routes"].values(), *roads["extra"], roads["island"]]:
        xyz = np.array(route)
        tangent = np.gradient(xyz[:, :2], axis=0)
        side = np.column_stack((-tangent[:, 1], tangent[:, 0], np.zeros(len(xyz))))
        side /= np.maximum(np.linalg.norm(side, axis=1, keepdims=True), 1e-8)
        near = np.linalg.norm(xyz - ORIGIN, axis=1) < 400
        eyes.append(
            np.stack(
                [
                    xyz[near] + side[near] * offset + [0, 0, 1.55]
                    for offset in (0, info["road_half"], -info["road_half"])
                ]
            )
        )
    samples = np.concatenate(eyes, axis=1)
    for name, mask in [
        ("till", above > 0),
        ("ice", (above > 0) & (masks[:, 0] > 0.8)),
        ("wall", (above > 0) & (masks[:, 0] > 0.8) & (masks[:, 3] < 0.2)),
    ]:
        tree = cKDTree(world[mask])
        for group in (samples[0], samples[1:].reshape(-1, 3)):
            distances, _ = tree.query(group)
            eye = group[distances.argmin()]
            print(name, distances.min(), "eye", eye, "local", (eye - ORIGIN) @ AXES)


if __name__ == "__main__":
    measure(Path(sys.argv[1]), Path(sys.argv[2]))
