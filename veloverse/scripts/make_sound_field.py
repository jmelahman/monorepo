"""Generate VeloverseUE/Content/Audio/sound_field.bin: a compact 2D spatial sound field
for directional & proximity-based ocean surf, harbor water, forest wind, and 3D birdsong.

Reads /workspace/ue/world_gen/ride_hub/{height.r16, canopy.png, info.json} and writes
a 768x768 6-byte-per-texel binary grid (~3.5 MB) encoding:
  [0] uint8 OceanDist   : distance to nearest sea-level water (0..510 m in 2 m steps)
  [1] int8  OceanDirX   : unit vector X toward nearest water (-127..127)
  [2] int8  OceanDirY   : unit vector Y toward nearest water (-127..127)
  [3] uint8 ForestProx  : local tree-canopy proximity (0..255)
  [4] int8  ForestDirX  : vector X toward denser nearby trees (-127..127)
  [5] int8  ForestDirY  : vector Y toward denser nearby trees (-127..127)
"""

from __future__ import annotations

import json
import os
import struct

import numpy as np
from PIL import Image
from scipy import ndimage

WORLD_DIR = "/workspace/ue/world_gen/ride_hub"
OUT_PATHS = [
    "/workspace/.claude/worktrees/verge/veloverse/VeloverseUE/Content/Audio/sound_field.bin",
    "/workspace/ue/VeloverseUE/Content/Audio/sound_field.bin",
]
GRID_N = 768
MAX_OCEAN_DIST_M = 510.0


def main() -> None:
    with open(os.path.join(WORLD_DIR, "info.json"), encoding="utf-8") as f:
        info = json.load(f)
    res = int(info["size"])
    spacing_cm = float(info["spacing"])
    spacing_m = spacing_cm / 100.0
    half_cm = (res - 1) * spacing_cm * 0.5
    extent_cm = (res - 1) * spacing_cm

    # 1. Exact sea-level water mask from height.r16 (q <= 32768 => h <= 0 m)
    raw_h = np.fromfile(os.path.join(WORLD_DIR, "height.r16"), dtype="<u2").reshape(res, res)
    is_land = raw_h > 32768

    # Exact Euclidean distance transform (in grid cells) + index of nearest water cell
    dist_cells, indices = ndimage.distance_transform_edt(is_land, return_indices=True)

    # Sample indices for the 768x768 output grid covering [0, res-1]
    coords = np.linspace(0, res - 1, GRID_N)
    rr_i = np.round(coords).astype(np.int32)
    cc_i = np.round(coords).astype(np.int32)
    rr_grid, cc_grid = np.meshgrid(rr_i, cc_i, indexing="ij")

    ocean_dist_m = dist_cells[rr_grid, cc_grid] * spacing_m
    near_r = indices[0][rr_grid, cc_grid]
    near_c = indices[1][rr_grid, cc_grid]

    dy = (near_r - rr_grid).astype(np.float32)
    dx = (near_c - cc_grid).astype(np.float32)
    mag = np.hypot(dx, dy)
    valid = mag > 1e-3
    ocean_dir_x = np.where(valid, dx / np.maximum(mag, 1e-3), 0.0)
    ocean_dir_y = np.where(valid, dy / np.maximum(mag, 1e-3), 0.0)

    # 2. Tree canopy proximity & direction from canopy.png (exact placed tree crowns)
    canopy_img = np.asarray(Image.open(os.path.join(WORLD_DIR, "canopy.png")), dtype=np.float32)
    canopy = canopy_img[:res, :res] / 255.0

    # Downsample canopy smoothly to GRID_N x GRID_N (~37 m per texel)
    cell_m = (extent_cm / 100.0) / (GRID_N - 1)
    # Pre-blur slightly before subsampling to avoid aliasing narrow tree belts
    canopy_pre = ndimage.gaussian_filter(canopy, sigma=(cell_m / spacing_m) * 0.45)
    canopy_grid = canopy_pre[rr_grid, cc_grid]

    # Local forest proximity (~65 m radius): strong next to trees, 0 in open moor/desert/town
    prox_blur = ndimage.gaussian_filter(canopy_grid, sigma=65.0 / cell_m)
    forest_prox = np.clip(prox_blur * 2.4, 0.0, 1.0)

    # Direction toward nearby denser trees (~95 m radius gradient)
    dir_blur = ndimage.gaussian_filter(canopy_grid, sigma=95.0 / cell_m)
    grad_y, grad_x = np.gradient(dir_blur)
    # Soft-normalize: at a forest edge gradient is strong (~0.15+), inside uniform forest it's ~0
    g_mag = np.hypot(grad_x, grad_y)
    g_scale = np.tanh(g_mag * 10.0) / np.maximum(g_mag, 1e-6)
    forest_dir_x = np.clip(grad_x * g_scale, -1.0, 1.0)
    forest_dir_y = np.clip(grad_y * g_scale, -1.0, 1.0)

    # Pack 6 bytes per texel
    buf = np.empty((GRID_N, GRID_N, 6), dtype=np.uint8)
    buf[:, :, 0] = np.clip(np.round(ocean_dist_m * (255.0 / MAX_OCEAN_DIST_M)), 0, 255).astype(
        np.uint8
    )
    buf[:, :, 1] = np.clip(np.round(ocean_dir_x * 127.0), -127, 127).astype(np.int8).view(np.uint8)
    buf[:, :, 2] = np.clip(np.round(ocean_dir_y * 127.0), -127, 127).astype(np.int8).view(np.uint8)
    buf[:, :, 3] = np.clip(np.round(forest_prox * 255.0), 0, 255).astype(np.uint8)
    buf[:, :, 4] = np.clip(np.round(forest_dir_x * 127.0), -127, 127).astype(np.int8).view(np.uint8)
    buf[:, :, 5] = np.clip(np.round(forest_dir_y * 127.0), -127, 127).astype(np.int8).view(np.uint8)

    header = struct.pack("<4sIIfff", b"VSF1", GRID_N, GRID_N, -half_cm, -half_cm, extent_cm)
    payload = header + buf.tobytes()

    for path in OUT_PATHS:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(payload)
        print(f"wrote {path} ({len(payload) / (1024 * 1024):.2f} MB)")

    # Quick sanity report on land cells
    land_g = is_land[rr_grid, cc_grid]
    near_ocean_pct = float((ocean_dist_m[land_g] < 250.0).mean()) * 100.0
    forest_pct = float((forest_prox[land_g] > 0.25).mean()) * 100.0
    print(
        f"sound_field stats (land): {near_ocean_pct:.1f}% within 250m of water, "
        f"{forest_pct:.1f}% near forest canopy"
    )


if __name__ == "__main__":
    main()
