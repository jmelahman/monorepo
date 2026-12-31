# /// script
# requires-python = ">=3.11"
# dependencies = [
#   "numpy>=1.26",
#   "pillow>=10.0",
# ]
# ///

from __future__ import annotations

import argparse
from pathlib import Path
import struct
import zlib
import numpy as np
from PIL import Image


def star_colors_from_temp(rng: np.random.Generator, n: int) -> np.ndarray:
    """Approximate RGB weights across O/B/A/F/G/K/M star classes."""
    palette = np.array(
        [
            [0.62, 0.76, 1.00],  # hot blue-white
            [0.80, 0.88, 1.00],  # blue-white
            [0.98, 0.98, 1.00],  # white
            [1.00, 0.95, 0.84],  # yellow-white
            [1.00, 0.82, 0.62],  # warm orange
        ],
        dtype=np.float32,
    )
    probs = np.array([0.08, 0.22, 0.38, 0.20, 0.12], dtype=np.float32)
    idx = rng.choice(len(palette), size=n, p=probs)
    return palette[idx]


def sample_directions_with_galactic_band(
    rng: np.random.Generator,
    n: int,
    band_tilt_rad: float = 0.55,
    band_width_rad: float = 0.22,
    band_boost: float = 3.5,
) -> np.ndarray:
    """Sample unit vectors with higher star density along a tilted great circle."""
    batch = max(n * 2, 100_000)
    dirs_list: list[np.ndarray] = []
    collected = 0

    normal = np.array(
        [np.sin(band_tilt_rad), np.cos(band_tilt_rad), 0.0],
        dtype=np.float32,
    )
    normal /= np.linalg.norm(normal)

    while collected < n:
        v = rng.normal(size=(batch, 3)).astype(np.float32)
        v /= np.linalg.norm(v, axis=1, keepdims=True) + 1e-8

        lat = np.arcsin(np.clip(np.abs(v @ normal), 0.0, 1.0))
        weight = 1.0 + band_boost * np.exp(-0.5 * (lat / band_width_rad) ** 2)
        accept = rng.random(batch, dtype=np.float32) < (weight / (1.0 + band_boost))

        kept = v[accept]
        need = n - collected
        if len(kept) > need:
            kept = kept[:need]
        dirs_list.append(kept)
        collected += len(kept)

    return np.vstack(dirs_list)


def splat_gaussian_stars(
    canvas: np.ndarray,
    dirs: np.ndarray,
    colors: np.ndarray,
    intensities: np.ndarray,
    radii_px: np.ndarray,
) -> None:
    """Splat anti-aliased stars onto an equirectangular canvas with horizontal wrap."""
    h, w, _ = canvas.shape

    x = dirs[:, 0]
    y = dirs[:, 1]
    z = dirs[:, 2]

    lon = np.arctan2(y, x)  # [-pi, pi]
    lat = np.arcsin(np.clip(z, -1.0, 1.0))  # [-pi/2, pi/2]

    u = (lon + np.pi) / (2.0 * np.pi) * w
    v = (0.5 - lat / np.pi) * h

    chunk = 25_000
    for start in range(0, len(dirs), chunk):
        end = min(start + chunk, len(dirs))
        cu = u[start:end]
        cv = v[start:end]
        cc = colors[start:end] * intensities[start:end, None]
        cr = radii_px[start:end]

        max_r = int(np.ceil(np.max(cr)))
        max_r = max(1, min(max_r, 3))

        iu0 = np.floor(cu).astype(np.int32)
        iv0 = np.floor(cv).astype(np.int32)

        for dv in range(-max_r, max_r + 1):
            pv = iv0 + dv
            valid_v = (pv >= 0) & (pv < h)
            if not np.any(valid_v):
                continue
            for du in range(-max_r, max_r + 1):
                pu = (iu0 + du) % w
                du_f = (iu0 + du) - cu
                dv_f = pv - cv
                sigma = np.maximum(cr * 0.45, 0.55)
                kernel = np.exp(-0.5 * (du_f * du_f + dv_f * dv_f) / (sigma * sigma))
                weight = np.where(valid_v, kernel, 0.0).astype(np.float32)

                for ch in range(3):
                    np.add.at(
                        canvas[:, :, ch],
                        (pv[valid_v], pu[valid_v]),
                        cc[valid_v, ch] * weight[valid_v],
                    )


def build_sky(
    width: int,
    height: int,
    stars: int,
    seed: int,
    band_strength: float,
) -> np.ndarray:
    rng = np.random.default_rng(seed)
    sky = np.zeros((height, width, 3), dtype=np.float32)

    # 1. Soft Milky Way dust/glow band (low-res grid upsampled smoothly via PIL).
    glow_w, glow_h = 1024, 512
    yy, xx = np.mgrid[0:glow_h, 0:glow_w].astype(np.float32)
    lon = (xx / glow_w) * 2.0 * np.pi - np.pi
    lat = (0.5 - yy / glow_h) * np.pi

    dirs_grid = np.stack(
        [np.cos(lat) * np.cos(lon), np.cos(lat) * np.sin(lon), np.sin(lat)],
        axis=-1,
    )
    normal = np.array([np.sin(0.55), np.cos(0.55), 0.0], dtype=np.float32)
    normal /= np.linalg.norm(normal)
    band_dist = np.abs(dirs_grid @ normal)
    band_mask = np.exp(-0.5 * (band_dist / 0.18) ** 2)

    noise = rng.normal(0.0, 1.0, (glow_h, glow_w)).astype(np.float32)
    noise_img = Image.fromarray(np.clip((noise * 0.25 + 0.5) * 255, 0, 255).astype(np.uint8))
    noise_img = noise_img.resize((width, height), Image.Resampling.BICUBIC)
    mottle = np.asarray(noise_img, dtype=np.float32) / 255.0

    band_full = (
        np.asarray(
            Image.fromarray(np.clip(band_mask * 255, 0, 255).astype(np.uint8)).resize(
                (width, height), Image.Resampling.BICUBIC
            ),
            dtype=np.float32,
        )
        / 255.0
    )

    glow = (band_full * (0.4 + 1.2 * mottle)) * band_strength
    sky[:, :, 0] += glow * 0.045
    sky[:, :, 1] += glow * 0.050
    sky[:, :, 2] += glow * 0.085

    # 2. Background faint star dust (fast point splats).
    dust_count = stars * 3
    dust_dirs = sample_directions_with_galactic_band(rng, dust_count, band_boost=5.0)
    dust_colors = star_colors_from_temp(rng, dust_count)
    dust_mag = (rng.random(dust_count, dtype=np.float32) ** 5.0) * 0.35

    d_lon = np.arctan2(dust_dirs[:, 1], dust_dirs[:, 0])
    d_lat = np.arcsin(np.clip(dust_dirs[:, 2], -1.0, 1.0))
    px = np.clip(((d_lon + np.pi) / (2.0 * np.pi) * width).astype(np.int32), 0, width - 1)
    py = np.clip(((0.5 - d_lat / np.pi) * height).astype(np.int32), 0, height - 1)
    for ch in range(3):
        np.add.at(sky[:, :, ch], (py, px), dust_colors[:, ch] * dust_mag)

    # 3. Crisp hero & mid-magnitude stars with sub-pixel Gaussian splatting.
    star_dirs = sample_directions_with_galactic_band(rng, stars, band_boost=2.5)
    star_colors = star_colors_from_temp(rng, stars)
    u_mag = rng.random(stars, dtype=np.float32)
    intensities = (u_mag ** 6.0) * 8.0 + 0.05
    radii_px = np.where(
        intensities > 2.5, 1.6, np.where(intensities > 0.8, 1.1, 0.75)
    ).astype(np.float32)

    splat_gaussian_stars(sky, star_dirs, star_colors, intensities, radii_px)
    return sky


def _write_png16_rgb(path: Path, arr: np.ndarray) -> None:
    """Write an RGB uint16 array as a PNG using only the standard library."""
    h, w, c = arr.shape
    assert c == 3 and arr.dtype == np.uint16
    raw = np.ascontiguousarray(arr, dtype=">u2").tobytes()
    stride = w * 6
    scanlines = b"".join(
        b"\x00" + raw[i * stride : (i + 1) * stride] for i in range(h)
    )

    def chunk(tag: bytes, data: bytes) -> bytes:
        crc = zlib.crc32(tag + data) & 0xFFFFFFFF
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", crc)

    ihdr = struct.pack(">IIBBBBB", w, h, 16, 2, 0, 0, 0)  # 16-bit truecolor RGB
    idat = zlib.compress(scanlines, level=6)
    png_bytes = (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", ihdr)
        + chunk(b"IDAT", idat)
        + chunk(b"IEND", b"")
    )
    path.write_bytes(png_bytes)


def save_outputs(sky: np.ndarray, out_prefix: Path, exposure: float = 1.0) -> None:
    out_prefix.parent.mkdir(parents=True, exist_ok=True)
    hdr = np.maximum(sky * exposure, 0.0)

    # Filmic-ish gentle roll-off for SDR exports while keeping dark blacks deep.
    sdr = hdr / (1.0 + 0.35 * hdr)
    sdr = np.clip(sdr, 0.0, 1.0)

    # 16-bit PNG (better dark-sky gradients than 8-bit).
    png16 = np.round(sdr * 65535.0).astype(np.uint16)
    png16_path = out_prefix.with_name(f"{out_prefix.name}_16bit.png")
    _write_png16_rgb(png16_path, png16)

    # 8-bit PNG preview.
    png8 = np.round(sdr * 255.0).astype(np.uint8)
    Image.fromarray(png8, mode="RGB").save(
        out_prefix.with_name(f"{out_prefix.name}_preview.png")
    )

    # Optional EXR if OpenEXR bindings are installed.
    try:
        import Imath  # type: ignore
        import OpenEXR  # type: ignore

        h, w, _ = hdr.shape
        exr_path = str(out_prefix.with_suffix(".exr"))
        header = OpenEXR.Header(w, h)
        half_chan = Imath.Channel(Imath.PixelType(Imath.PixelType.HALF))
        header["channels"] = {"R": half_chan, "G": half_chan, "B": half_chan}
        exr = OpenEXR.OutputFile(exr_path, header)
        exr.writePixels(
            {
                "R": hdr[:, :, 0].astype(np.float16).tobytes(),
                "G": hdr[:, :, 1].astype(np.float16).tobytes(),
                "B": hdr[:, :, 2].astype(np.float16).tobytes(),
            }
        )
        exr.close()
        print(f"Wrote {exr_path}")
    except ImportError:
        print(
            "OpenEXR not installed; skipped .exr (16-bit PNG and preview PNG written)."
        )


def main() -> None:
    parser = argparse.ArgumentParser(
        description="Generate an 8K equirectangular night sky."
    )
    parser.add_argument("--width", type=int, default=8192)
    parser.add_argument("--height", type=int, default=4096)
    parser.add_argument("--stars", type=int, default=35_000)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--band-strength", type=float, default=0.8)
    parser.add_argument("--exposure", type=float, default=1.0)
    parser.add_argument("--out", type=Path, default=Path("night_sky_8k"))
    args = parser.parse_args()

    sky = build_sky(
        width=args.width,
        height=args.height,
        stars=args.stars,
        seed=args.seed,
        band_strength=args.band_strength,
    )
    save_outputs(sky, args.out, exposure=args.exposure)
    print(f"Done: {args.width}x{args.height} saved under {args.out}")


if __name__ == "__main__":
    main()
