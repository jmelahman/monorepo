"""Sample (never rewrite) Ride Hub and make seamless 2K stone and asphalt PBR sets."""

import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[import-not-found]
from PIL import Image  # ty: ignore[import-not-found]
from scipy.ndimage import gaussian_filter  # ty: ignore[import-not-found]

out, hub = map(Path, sys.argv[1:])
info = json.loads((hub / "info.json").read_text())
r = json.loads((hub / "routes.json").read_text())
road = np.array(r["island"][53886:54019])
assert [53462, 54381] in r["bridges"] and info["road_half"] == 1.75
assert np.allclose(road[66], [2036.81, -3514.18, 19.95])
axis = (road[-1, :2] - road[0, :2]) / 132
assert np.max(abs(road[:, :2] - road[66, :2] - np.arange(-66, 67)[:, None] * axis)) < 0.015
n = info["size"]
h = np.fromfile(hub / "height.r16", "<u2").reshape(n, n)
# Include all cell corners around each footing (max horizontal radius 5.5 m).
for x, y, z in road[6:-6:24]:
    i, j = np.floor(np.array([x, y]) * 100 / info["spacing"]).astype(int) + n // 2
    bed = (h[j - 1 : j + 3, i - 1 : i + 3].astype(float) - 32768) * info["z_scale"] / 12800
    print(x, y, z, bed.min(), bed.max())
    assert bed.min() > road[66, 2] - 28 and bed.max() < 0
(out / "profile.json").write_text(json.dumps(road.tolist()))

rng = np.random.default_rng(1441)
N = 2048
y, x = np.mgrid[:N, :N].astype("f") / N


def noise(scale):
    a = gaussian_filter(rng.standard_normal(x.shape, dtype="f"), scale, mode="wrap")
    return a / a.std()


grain = noise(0.6)
pits = noise(2)
vein = noise(9)
cloud = noise(44)
rock = grain * 0.058 + pits * 0.055 + vein * 0.05 + cloud * 0.06


def write(name, c, relief, rough, ao):
    dy, dx = np.gradient(relief)
    normal = np.stack((-dx, -dy, np.ones_like(x)), 2)
    normal /= np.linalg.norm(normal, axis=2, keepdims=True)
    for suffix, data in [
        ("", c),
        ("_N", normal * 0.5 + 0.5),
        ("_ORM", np.stack((ao, rough, np.zeros_like(x)), 2)),
    ]:
        Image.fromarray(
            np.clip(data, 0, 255).astype("uint8")
            if not suffix
            else np.clip(data * 255, 0, 255).astype("uint8")
        ).save(out / (name + suffix + ".png"))


# Ten coursed lifts per 4 m; vary joint position, block colour and erosion.
v = (y + 0.0009 * vein + 0.00045 * pits) * 10
row = np.floor(v).astype(int) % 10
u = (x + 0.001 * vein + 0.0004 * pits) * 5 + rng.random(10)[row]
tone = rng.normal(1, 0.105, (10, 5))[row, np.floor(u).astype(int) % 5]
dist = np.minimum(abs((u + 0.5) % 1 - 0.5) * 0.8, abs((v + 0.5) % 1 - 0.5) * 0.4)
edge = np.clip((dist - 0.005) / 0.016, 0, 1)
damp = np.clip(0.28 * cloud + 0.2 * vein - 0.25, 0, 1)
colour = (tone * (1 + rock) * (0.58 + 0.42 * edge))[:, :, None] * [151, 137, 117] - damp[
    :, :, None
] * [29, 18, 24]
write("Ashlar", colour, rock * 2 + edge * 4, 0.78 + rock, 0.66 + 0.34 * edge)
write("Tide", colour * [0.46, 0.53, 0.49], rock * 2 + edge * 4, 0.42 + rock, 0.66 + 0.34 * edge)
write(
    "Freestone", (1 + rock)[:, :, None] * [192, 171, 137], rock * 2, 0.76 + rock, 0.94 + rock * 0.4
)
write(
    "Macadam",
    (1 + grain * 0.22 + pits * 0.1 + cloud * 0.045)[:, :, None] * [64, 65, 66],
    grain * 0.24 + pits * 0.16,
    0.81 + rock,
    0.91 + grain * 0.06,
)
