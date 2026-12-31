"""Sample (never rewrite) Ride Hub and make seamless 2K bridge PBR sets."""

import json
import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from PIL import Image  # ty: ignore[unresolved-import]
from scipy.ndimage import gaussian_filter  # ty: ignore[unresolved-import]

out = Path(sys.argv[1])
cliff = sys.argv[2:] == ["--cliff"]
river = sys.argv[2:] == ["--river"]
stone = sys.argv[2:] == ["--stone"]
west = sys.argv[3:] == ["--west"]
if cliff or river or stone:
    half, elevation = (10, 5) if river or stone else (48, 22)
    profile = [[x, 0, elevation] for x in range(-half, half + 1)]
    (out / "profile.json").write_text(json.dumps(profile))
else:
    hub = Path(sys.argv[2])
    info = json.loads((hub / "info.json").read_text())
    r = json.loads((hub / "routes.json").read_text())
    start, end = (26493, 27795) if west else (53886, 54018)
    road = np.array(r["island"][start : end + 1])
    span = [start, end] if west else [53462, 54381]
    assert span in r["bridges"] and info["road_half"] == 1.75
    mid = (end - start) // 2
    assert road[mid].tolist() == ([-3649.15, 189.90, 19.22] if west else [2036.81, -3514.18, 19.95])
    axis = (road[-1, :2] - road[0, :2]) / (end - start)
    assert (
        np.max(abs(road[:, :2] - road[mid, :2] - np.arange(-mid, mid + 1)[:, None] * axis)) < 0.015
    )
    n = info["size"]
    h = np.fromfile(hub / "height.r16", "<u2").reshape(n, n)
    # Cover the projected footprint and all bordering heightfield cells.
    radius = 3 if west else 1
    for x, y, z in road[[321, 981]] if west else road[6:-6:24]:
        i, j = np.floor(np.array([x, y]) * 100 / info["spacing"]).astype(int) + n // 2
        bed = (
            (h[j - radius : j + radius + 2, i - radius : i + radius + 2].astype(float) - 32768)
            * info["z_scale"]
            / 12800
        )
        print(x, y, z, bed.min(), bed.max())
        assert bed.min() > road[mid, 2] - (26 if west else 28) and bed.max() < 0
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


def write(name, c, relief, rough, ao, metal=0):
    dy, dx = np.gradient(relief)
    normal = np.stack((-dx, -dy, np.ones_like(x)), 2)
    normal /= np.linalg.norm(normal, axis=2, keepdims=True)
    for suffix, data in [
        ("", c),
        ("_N", normal * 0.5 + 0.5),
        ("_ORM", np.stack((ao, rough, np.full_like(x, metal)), 2)),
    ]:
        Image.fromarray(
            np.clip(data, 0, 255).astype("uint8")
            if not suffix
            else np.clip(data * 255, 0, 255).astype("uint8")
        ).save(out / (name + suffix + ".png"))


if cliff:
    # Formwork seams and tie sockets, exposed sand and salt bloom.
    seam = np.minimum(abs((x * 2 + 0.5) % 1 - 0.5) * 2, abs((y * 4 + 0.5) % 1 - 0.5))
    joint = np.clip(1 - seam * 140, 0, 1)
    tie = np.clip(2 - np.hypot(x * 4 % 1 - 0.5, y * 4 % 1 - 0.5) * 95, 0, 1)
    cast = rock - joint * 0.18 - tie * 0.48
    write(
        "Concrete",
        (1 + cast)[:, :, None] * [182, 175, 159],
        cast * 1.7,
        0.76 + rock,
        0.94 + cast * 0.5,
    )
    write(
        "Zinc",
        (1 + rock * 0.75)[:, :, None] * [156, 168, 173],
        grain * 0.046,
        0.42 + rock,
        0.98 + grain * 0.01,
        0.83,
    )
elif west:
    # Subtle orange peel in the enamel, darker mill scale on the deck steel.
    for name, tint, rough in [
        ("Vermilion", [183, 55, 34], 0.38),
        ("Marine", [42, 66, 76], 0.44),
        ("Ivory", [219, 210, 184], 0.42),
    ]:
        write(
            name,
            (1 + rock * 0.32)[:, :, None] * tint,
            grain * 0.048 + pits * 0.04,
            rough + 0.42 * rock,
            0.98 + grain * 0.015,
        )
    write(
        "Concrete",
        (1 + rock)[:, :, None] * [157, 152, 140],
        rock * 1.6,
        0.78 + rock,
        0.93 + rock * 0.4,
    )
else:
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
    if river:
        # Along-board fibres and wider rippled growth rings, worn silver on the ridges.
        fibres = gaussian_filter(grain, (1, 29), mode="wrap")
        fibres /= fibres.std()
        bend = gaussian_filter(pits, (17, 83), mode="wrap")
        rings = np.sin(2 * np.pi * (y * 126 + 0.54 * bend / bend.std() + 0.05 * vein))
        wood = 0.11 * fibres + 0.065 * rings + 0.055 * cloud + 0.055 * grain
        salt = np.clip(0.35 * cloud + 0.17 * fibres, 0, 1)
        write(
            "Cedar",
            (1 + wood)[:, :, None] * [144, 92, 55] + salt[:, :, None] * [14, 35, 48],
            wood * 1.45,
            0.72 + wood * 0.48,
            0.94 + wood * 0.29,
        )
    else:
        write(
            "Tide",
            colour * [0.46, 0.53, 0.49],
            rock * 2 + edge * 4,
            0.42 + rock,
            0.66 + 0.34 * edge,
        )
        write(
            "Freestone",
            (1 + rock)[:, :, None] * [192, 171, 137],
            rock * 2,
            0.76 + rock,
            0.94 + rock * 0.4,
        )
write(
    "Macadam",
    (1 + grain * 0.22 + pits * 0.1 + cloud * 0.045)[:, :, None] * [64, 65, 66],
    grain * 0.24 + pits * 0.16,
    0.81 + rock,
    0.91 + grain * 0.06,
)
