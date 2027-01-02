"""Generate and verify Veloverse/Content/Audio/sound_field.bin: a compact 2D spatial sound field
for directional & proximity-based ocean surf, harbor water, forest wind, and 3D birdsong.

Reads world_gen/ride_hub/{height.r16, canopy.png, info.json} in the cache and writes
a 768x768 6-byte-per-texel binary grid (~3.5 MB) encoding:
  [0] uint8 OceanDist   : distance to nearest sea-level water (0..510 m in 2 m steps)
  [1] int8  OceanDirX   : unit vector X toward nearest water (-127..127)
  [2] int8  OceanDirY   : unit vector Y toward nearest water (-127..127)
  [3] uint8 ForestProx  : local tree-canopy proximity (0..255)
  [4] int8  ForestDirX  : vector X toward denser nearby trees (-127..127)
  [5] int8  ForestDirY  : vector Y toward denser nearby trees (-127..127)

`--inner-sound` writes the same grid for Inner Sound from world_gen/v2_1, with canopy taken from
trees.json.

Writes a sidecar stamp (`sound_field.stamp.json`) beside the output holding SHA-256 hashes of the
inputs and the generated binary so freshness checks compare content rather than file times.
`--check` and `--record-stamp` use only the Python standard library (so they run inside `vv` and on
the host without numpy/scipy).
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import pathlib
import shlex
import struct
import sys
import tempfile

_HERE = os.path.dirname(os.path.abspath(__file__))
if _HERE not in sys.path:
    sys.path.insert(0, _HERE)

from cache_dir import ue_dir  # noqa: E402

INPUT_FILES = ("height.r16", "canopy.png", "info.json")
# Inner Sound (world_gen/v2_1) has no canopy.png: its crowns come from the placed trees.
INNER_INPUT_FILES = ("height.r16", "trees.json", "info.json")
INNER_FIELD = "inner_sound_field.bin"
# Crown radius in metres at scale 1, as CROWN in dress_v2_1.py.
CROWN_M = {"beech": 12.0, "birch": 10.0, "pine": 7.0}


def input_files(src: str | os.PathLike[str]) -> tuple[str, ...]:
    return INNER_INPUT_FILES if pathlib.Path(src).name == "v2_1" else INPUT_FILES


STAMP_VERSION = 1
MAGIC = b"VSF1"
GRID_N = 768
MAX_OCEAN_DIST_M = 510.0


def default_ue_dir() -> str:
    """The UE workspace root: $OC_UE_DIR, /workspace/ue inside vv, else ~/.cache/veloverse."""
    if os.environ.get("OC_UE_DIR"):
        return os.environ["OC_UE_DIR"]
    if os.environ.get("VV_SANDBOX") == "1" or os.path.isdir("/workspace/ue"):
        return "/workspace/ue"
    return ue_dir()


def default_src(ue: str | None = None) -> str:
    return os.environ.get("OC_SRC") or os.path.join(ue or default_ue_dir(), "world_gen", "ride_hub")


def default_out(ue: str | None = None) -> str:
    return os.environ.get("OC_SOUND_FIELD") or os.path.join(
        ue or default_ue_dir(), "Veloverse", "Content", "Audio", "sound_field.bin"
    )


WORLD_DIR = default_src()
OUT_PATH = default_out()


def stamp_path(field_path: str | os.PathLike[str]) -> str:
    """Sidecar hash stamp stored next to `field_path` (e.g. sound_field.stamp.json)."""
    return str(pathlib.Path(field_path).with_suffix(".stamp.json"))


def sha256_file(path: str | os.PathLike[str]) -> str:
    digest = hashlib.sha256()
    with open(path, "rb") as f:
        while chunk := f.read(1 << 20):
            digest.update(chunk)
    return digest.hexdigest()


def input_hashes(src: str | os.PathLike[str]) -> tuple[dict[str, str], list[str]]:
    """SHA-256 of each required world input file in `src`, and a list of any missing names."""
    hashes: dict[str, str] = {}
    missing: list[str] = []
    for name in input_files(src):
        path = os.path.join(src, name)
        if os.path.isfile(path):
            hashes[name] = sha256_file(path)
        else:
            missing.append(name)
    return hashes, missing


def _is_default_hub_src(src: str) -> bool:
    parts = pathlib.Path(os.path.abspath(src)).parts
    return len(parts) >= 2 and parts[-2] == "world_gen" and parts[-1] == "ride_hub"


def fix_command(src: str | None = None) -> str:
    """Exact command that regenerates sound_field.bin and its hash stamp."""
    base = "nix develop -c python3 scripts/make_sound_field.py"
    if src and not _is_default_hub_src(src):
        return f"OC_SRC={shlex.quote(os.path.abspath(src))} {base}"
    return base


def stale_message(reason: str, src: str | None = None) -> str:
    """The one plain stale-field error message shared by oc.py and packaging."""
    return (
        f"sound_field.bin is older than the world data ({reason}): "
        f"run `{fix_command(src)}` from veloverse/"
    )


def check_fresh(src: str | os.PathLike[str], out: str | os.PathLike[str]) -> str | None:
    """Return None when `out` matches `src`'s input content hashes, else the plain stale message."""
    src_str = str(src)
    out_str = str(out)
    hashes, missing = input_hashes(src_str)
    if missing:
        return stale_message(f"missing {', '.join(missing)} in {src_str}", src_str)
    if not os.path.isfile(out_str):
        return stale_message(f"{out_str} is missing", src_str)
    stamp = stamp_path(out_str)
    if not os.path.isfile(stamp):
        return stale_message(f"missing input hash stamp {stamp}", src_str)
    try:
        with open(stamp, encoding="utf-8") as f:
            data = json.load(f)
    except (OSError, ValueError):
        return stale_message(f"unreadable stamp {stamp}", src_str)
    if (
        not isinstance(data, dict)
        or data.get("version") != STAMP_VERSION
        or not isinstance(data.get("inputs"), dict)
        or not isinstance(data.get("field_sha256"), str)
    ):
        return stale_message(f"unreadable stamp {stamp}", src_str)
    if sha256_file(out_str) != data["field_sha256"]:
        return stale_message("sound_field.bin does not match its stamp", src_str)
    changed = [name for name in input_files(src_str) if data["inputs"].get(name) != hashes[name]]
    if changed:
        return stale_message(f"{', '.join(changed)} changed in {src_str}", src_str)
    return None


def _atomic_write_bytes(path: str, payload: bytes) -> None:
    parent = os.path.dirname(os.path.abspath(path))
    os.makedirs(parent, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".sound_field.", dir=parent)
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(payload)
        os.chmod(tmp, 0o644)
        os.replace(tmp, path)
    except BaseException:
        if os.path.exists(tmp):
            os.unlink(tmp)
        raise


def record_stamp(
    src: str | os.PathLike[str],
    out: str | os.PathLike[str],
    *,
    hashes: dict[str, str] | None = None,
    field_sha256: str | None = None,
) -> str:
    """Write `sound_field.stamp.json` beside `out` for `src`'s current input content hashes."""
    src_str = str(src)
    out_str = str(out)
    if hashes is None:
        hashes, missing = input_hashes(src_str)
        if missing:
            raise FileNotFoundError(f"missing {', '.join(missing)} in {src_str}")
    if not os.path.isfile(out_str):
        raise FileNotFoundError(f"missing sound field {out_str}")
    with open(out_str, "rb") as f:
        magic = f.read(4)
    if magic != MAGIC:
        raise ValueError(f"{out_str} is not a VSF1 sound field")
    digest = field_sha256 or sha256_file(out_str)
    payload = (
        json.dumps(
            {
                "version": STAMP_VERSION,
                "field_sha256": digest,
                "inputs": {k: hashes[k] for k in input_files(src_str)},
            },
            indent=2,
            sort_keys=True,
        )
        + "\n"
    ).encode("utf-8")
    stamp = stamp_path(out_str)
    _atomic_write_bytes(stamp, payload)
    return stamp


def tree_canopy(path: str, grid_n: int, cell_m: float, half_cm: float):
    """Share of each texel under a placed crown. Rows are [kind, x_cm, y_cm, z, yaw, scale]."""
    import numpy as np

    with open(path, encoding="utf-8") as f:
        trees = json.load(f)
    area = np.zeros((grid_n, grid_n), dtype=np.float32)
    if trees:
        x = np.array([row[1] for row in trees])
        y = np.array([row[2] for row in trees])
        crown = np.array([np.pi * (CROWN_M[row[0]] * row[5]) ** 2 for row in trees])
        cols = np.clip(np.rint((x + half_cm) / (cell_m * 100)), 0, grid_n - 1).astype(int)
        rows = np.clip(np.rint((y + half_cm) / (cell_m * 100)), 0, grid_n - 1).astype(int)
        np.add.at(area, (rows, cols), crown)
    return np.clip(area / cell_m**2, 0.0, 1.0)


def generate(
    src: str | os.PathLike[str],
    out: str | os.PathLike[str],
    *,
    grid_n: int = GRID_N,
) -> str:
    """Build `out` from `src` and record its input-hash stamp beside it."""
    import numpy as np
    from PIL import Image
    from scipy import ndimage

    src_str = str(src)
    out_str = str(out)
    hashes, missing = input_hashes(src_str)
    if missing:
        raise FileNotFoundError(f"missing {', '.join(missing)} in {src_str}")

    with open(os.path.join(src_str, "info.json"), encoding="utf-8") as f:
        info = json.load(f)
    res = int(info["size"])
    spacing_cm = float(info["spacing"])
    spacing_m = spacing_cm / 100.0
    half_cm = (res - 1) * spacing_cm * 0.5
    extent_cm = (res - 1) * spacing_cm

    # 1. Exact sea-level water mask from height.r16 (q <= 32768 => h <= 0 m)
    raw_h = np.fromfile(os.path.join(src_str, "height.r16"), dtype="<u2").reshape(res, res)
    is_land = raw_h > 32768

    # Exact Euclidean distance transform (in grid cells) + index of nearest water cell
    dist_cells, indices = ndimage.distance_transform_edt(is_land, return_indices=True)

    # Sample indices for the grid_n x grid_n output grid covering [0, res-1]
    coords = np.linspace(0, res - 1, grid_n)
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
    # Downsample canopy smoothly to grid_n x grid_n (~37 m per texel)
    cell_m = (extent_cm / 100.0) / (grid_n - 1)
    if "trees.json" in input_files(src_str):
        canopy_grid = tree_canopy(os.path.join(src_str, "trees.json"), grid_n, cell_m, half_cm)
    else:
        canopy_img = np.asarray(Image.open(os.path.join(src_str, "canopy.png")), dtype=np.float32)
        canopy = canopy_img[:res, :res] / 255.0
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
    buf = np.empty((grid_n, grid_n, 6), dtype=np.uint8)
    buf[:, :, 0] = np.clip(np.round(ocean_dist_m * (255.0 / MAX_OCEAN_DIST_M)), 0, 255).astype(
        np.uint8
    )
    buf[:, :, 1] = np.clip(np.round(ocean_dir_x * 127.0), -127, 127).astype(np.int8).view(np.uint8)
    buf[:, :, 2] = np.clip(np.round(ocean_dir_y * 127.0), -127, 127).astype(np.int8).view(np.uint8)
    buf[:, :, 3] = np.clip(np.round(forest_prox * 255.0), 0, 255).astype(np.uint8)
    buf[:, :, 4] = np.clip(np.round(forest_dir_x * 127.0), -127, 127).astype(np.int8).view(np.uint8)
    buf[:, :, 5] = np.clip(np.round(forest_dir_y * 127.0), -127, 127).astype(np.int8).view(np.uint8)

    header = struct.pack("<4sIIfff", MAGIC, grid_n, grid_n, -half_cm, -half_cm, extent_cm)
    payload = header + buf.tobytes()

    _atomic_write_bytes(out_str, payload)
    field_sha = hashlib.sha256(payload).hexdigest()
    stamp = record_stamp(src_str, out_str, hashes=hashes, field_sha256=field_sha)
    print(f"wrote {out_str} ({len(payload) / (1024 * 1024):.2f} MB)")
    print(f"wrote {stamp}")

    # Quick sanity report on land cells
    land_g = is_land[rr_grid, cc_grid]
    if land_g.any():
        near_ocean_pct = float((ocean_dist_m[land_g] < 250.0).mean()) * 100.0
        forest_pct = float((forest_prox[land_g] > 0.25).mean()) * 100.0
    else:
        near_ocean_pct = 0.0
        forest_pct = 0.0
    print(
        f"sound_field stats (land): {near_ocean_pct:.1f}% within 250m of water, "
        f"{forest_pct:.1f}% near forest canopy"
    )
    return out_str


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Generate or verify Content/Audio/sound_field.bin")
    parser.add_argument(
        "--src",
        help="world_gen source directory (default: $OC_SRC or <ue>/world_gen/ride_hub)",
    )
    parser.add_argument(
        "--out",
        help="sound_field.bin path (default: $OC_SOUND_FIELD or Content/Audio/sound_field.bin)",
    )
    parser.add_argument(
        "--inner-sound",
        action="store_true",
        help=f"Inner Sound's field: <ue>/world_gen/v2_1 to Content/Audio/{INNER_FIELD}",
    )
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument(
        "--check",
        action="store_true",
        help="check sound_field.bin and its stamp against the source content hashes",
    )
    mode.add_argument(
        "--record-stamp",
        action="store_true",
        help="write sound_field.stamp.json for an existing valid sound_field.bin",
    )
    args = parser.parse_args(argv)
    if args.inner_sound:
        src = args.src or os.path.join(default_ue_dir(), "world_gen", "v2_1")
        out = args.out or os.path.join(
            default_ue_dir(), "Veloverse", "Content", "Audio", INNER_FIELD
        )
    else:
        src = args.src or default_src()
        out = args.out or default_out()

    if args.check:
        why = check_fresh(src, out)
        if why:
            print(why, file=sys.stderr)
            return 1
        return 0
    if args.record_stamp:
        try:
            stamp = record_stamp(src, out)
        except (OSError, ValueError) as exc:
            print(f"error: {exc}", file=sys.stderr)
            return 1
        print(f"stamped {out} -> {stamp}")
        return 0
    generate(src, out)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
