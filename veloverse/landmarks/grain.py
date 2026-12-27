"""Generate one non-repeating 80 m mineral field for all three projections."""

import sys
from pathlib import Path

import numpy as np  # ty: ignore[unresolved-import]
from PIL import Image  # ty: ignore[unresolved-import]
from scipy.ndimage import zoom  # ty: ignore[unresolved-import]

N = 4096
rng = np.random.default_rng(983)


def noise(scale, aspect=1):
    size = round(N / scale)
    a = rng.standard_normal((size * aspect, size), dtype=np.float32)
    return zoom(a, (N / a.shape[0], N / size), order=1)


def generate():
    y, x = np.ogrid[:N, :N]
    warp = noise(46) * 3 + noise(13) * 1.4 + noise(4) * 0.87
    fine = noise(1)
    mineral = noise(85) * 0.45 + noise(26) * 0.5 + noise(9) * 0.55 + noise(3) * 0.61 + 0.39 * fine
    stain = noise(130) + 0.4 * mineral
    iron = noise(47, 3) + 0.36 * noise(12, 2)
    tone = 121 + 24 * mineral + 8 * stain + 10 * iron + 10 * noise(17, 4)
    # Broken joints, with light calcite lips and fine dark centres.
    for coord, scale in (
        (x + 0.29 * y, 97),
        (y - 0.085 * x, 58),
        (x - 0.53 * y, 39),
        (y + 0.06 * x, 17),
    ):
        # Unequal spacing within each fracture family, truncated by weathering.
        cuts = np.cumsum(rng.uniform(0.28, 1.85, round(20000 / scale))) * scale - 3600
        pos = coord + warp + noise(scale * 2) * scale * 0.18
        near = np.searchsorted(cuts, pos)
        dist = np.minimum(pos - cuts[near - 1], cuts[near] - pos)
        strength = np.clip(0.25 + 0.86 * noise(scale) + 0.33 * mineral, 0, 1)
        tone += strength * (18 * np.exp(-abs(dist - 2)) - 81 * np.exp(-dist * 0.94))
    tone += np.clip(iron + fine * 0.55 - 1.18, 0, 1) * 66
    tone += np.sign(noise(7) + fine * 0.29) * 10 + np.sign(noise(21, 2) + 0.24 * mineral) * 9
    return (
        np.stack((tone + 11 * iron + 6, tone - 13, tone - 27 - 8 * iron), axis=-1)
        .clip(15, 226)
        .astype("uint8")
    )


if __name__ == "__main__":
    out = Path(sys.argv[1])
    out.mkdir(parents=True, exist_ok=True)
    Image.fromarray(generate()).save(out / "Grain.png")
