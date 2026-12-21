"""Pure-Python procedural architectural glTF 2.0 + PBR texture builder and preview renderer.

Builds clean, game-ready glTF 2.0 meshes in real-world metres with:
  - UE5-ready pivots at ground center (X=0, Y=0, Z=0 at ground grade; +X forward, +Y right, +Z up
    converted cleanly to glTF right-handed +Y-up metres with outward winding).
  - Embedded tileable procedural PBR maps (BaseColor sRGB, Tangent-Space Normal,
    MetallicRoughness [G=roughness, B=metallic], and optional Emissive map +
    KHR_materials_emissive_strength).
  - Explicit POSITION, NORMAL, TANGENT (VEC4), TEXCOORD_0 (1 UV unit = 1 metre), COLOR_0.
  - Built-in numpy+PIL perspective z-buffer preview renderer for visual QA without Blender.

Run with:
    uv run --offline -q --no-project --with numpy --with pillow python -I scripts/kits/<kit>.py
"""

from __future__ import annotations

import base64
import io
import json
import math
import os
import struct
from dataclasses import dataclass

import numpy as np
from PIL import Image, ImageDraw

# ---------------------------------------------------------------------------------------------
# Vector / Matrix math (pure Python / small tuples for fast geometry construction)
# ---------------------------------------------------------------------------------------------


def _v_sub(a, b):
    return (a[0] - b[0], a[1] - b[1], a[2] - b[2])


def _v_add(a, b):
    return (a[0] + b[0], a[1] + b[1], a[2] + b[2])


def _v_scale(a, s):
    return (a[0] * s, a[1] * s, a[2] * s)


def _v_dot(a, b):
    return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]


def _v_cross(a, b):
    return (
        a[1] * b[2] - a[2] * b[1],
        a[2] * b[0] - a[0] * b[2],
        a[0] * b[1] - a[1] * b[0],
    )


def _v_len(a):
    return math.sqrt(a[0] * a[0] + a[1] * a[1] + a[2] * a[2])


def _v_norm(a):
    ln = _v_len(a)
    if ln < 1e-8:
        return (0.0, 0.0, 1.0)
    return (a[0] / ln, a[1] / ln, a[2] / ln)


def _rot_mat(rx_deg: float, ry_deg: float, rz_deg: float):
    """Returns 3x3 rotation matrix Rz @ Ry @ Rx (intrinsic XYZ / extrinsic ZYX)."""
    cx, sx = math.cos(math.radians(rx_deg)), math.sin(math.radians(rx_deg))
    cy, sy = math.cos(math.radians(ry_deg)), math.sin(math.radians(ry_deg))
    cz, sz = math.cos(math.radians(rz_deg)), math.sin(math.radians(rz_deg))
    return (
        (cz * cy, cz * sy * sx - sz * cx, cz * sy * cx + sz * sx),
        (sz * cy, sz * sy * sx + cz * cx, sz * sy * cx - cz * sx),
        (-sy, cy * sx, cy * cx),
    )


def _mat_mul_v(m, v):
    return (
        m[0][0] * v[0] + m[0][1] * v[1] + m[0][2] * v[2],
        m[1][0] * v[0] + m[1][1] * v[1] + m[1][2] * v[2],
        m[2][0] * v[0] + m[2][1] * v[1] + m[2][2] * v[2],
    )


# ---------------------------------------------------------------------------------------------
# Procedural Seamless PBR Texture Synthesizer (BaseColor, Normal, MetallicRoughness, Emissive)
# ---------------------------------------------------------------------------------------------


def _tile_noise(size: int, freq: int, seed: int) -> np.ndarray:
    """Periodic 2D smooth value noise in [0, 1], guaranteed seamless at edges."""
    rng = np.random.default_rng(seed)
    grid = rng.random((freq, freq), dtype=np.float32)
    ys = np.linspace(0.0, freq, size, endpoint=False, dtype=np.float32)
    xs = np.linspace(0.0, freq, size, endpoint=False, dtype=np.float32)
    x0 = np.floor(xs).astype(np.int32) % freq
    y0 = np.floor(ys).astype(np.int32) % freq
    x1 = (x0 + 1) % freq
    y1 = (y0 + 1) % freq
    fx = xs - np.floor(xs)
    fy = ys - np.floor(ys)
    # Quintic smoothstep
    ux = fx * fx * fx * (fx * (fx * 6.0 - 15.0) + 10.0)
    uy = fy * fy * fy * (fy * (fy * 6.0 - 15.0) + 10.0)
    c00 = grid[np.ix_(y0, x0)]
    c10 = grid[np.ix_(y0, x1)]
    c01 = grid[np.ix_(y1, x0)]
    c11 = grid[np.ix_(y1, x1)]
    top = c00 * (1.0 - ux[None, :]) + c10 * ux[None, :]
    bot = c01 * (1.0 - ux[None, :]) + c11 * ux[None, :]
    return top * (1.0 - uy[:, None]) + bot * uy[:, None]


def _fbm(size: int, base_freq: int, octaves: int, seed: int) -> np.ndarray:
    acc = np.zeros((size, size), dtype=np.float32)
    amp = 0.5
    tot = 0.0
    freq = base_freq
    for i in range(octaves):
        acc += amp * _tile_noise(size, min(freq, size // 2), seed + i * 37)
        tot += amp
        amp *= 0.5
        freq *= 2
    return acc / max(tot, 1e-6)


def _height_to_normal(height: np.ndarray, strength: float = 2.0) -> np.ndarray:
    """Converts periodic heightfield [0,1] to tangent-space RGB normal map (uint8, +Y up)."""
    dx = (np.roll(height, -1, axis=1) - np.roll(height, 1, axis=1)) * 0.5 * strength
    dy = (np.roll(height, -1, axis=0) - np.roll(height, 1, axis=0)) * 0.5 * strength
    nx = -dx
    ny = -dy
    nz = np.ones_like(height, dtype=np.float32)
    inv = 1.0 / np.sqrt(nx * nx + ny * ny + nz * nz + 1e-8)
    rgb = np.stack(
        [
            np.clip((nx * inv) * 0.5 + 0.5, 0.0, 1.0),
            np.clip((ny * inv) * 0.5 + 0.5, 0.0, 1.0),
            np.clip((nz * inv) * 0.5 + 0.5, 0.0, 1.0),
        ],
        axis=-1,
    )
    return (rgb * 255.0).astype(np.uint8)


def _png_bytes(arr: np.ndarray) -> bytes:
    buf = io.BytesIO()
    Image.fromarray(arr).save(buf, format="PNG", optimize=True)
    return buf.getvalue()


@dataclass
class PBRMaterialSpec:
    name: str
    albedo_rgb: np.ndarray  # RGB or cutout RGBA uint8
    normal_rgb: np.ndarray  # (H, W, 3) uint8
    mr_rgb: np.ndarray  # (H, W, 3) uint8 -> R=AO(255), G=Roughness, B=Metallic
    emissive_rgb: np.ndarray | None = None
    emissive_factor: tuple[float, float, float] = (0.0, 0.0, 0.0)
    emissive_strength: float = 1.0
    preview_color: tuple[float, float, float] = (0.5, 0.5, 0.5)
    preview_rough: float = 0.7
    preview_metal: float = 0.0
    double_sided: bool = False


def make_pbr_material(name: str, size: int = 256) -> PBRMaterialSpec:
    """Synthesizes a deterministic, tileable PBR material set tailored to architectural slots."""
    y, x = np.mgrid[0:size, 0:size].astype(np.float32) / size

    if name == "steel_riveted":
        # Weathered dark charcoal-slate painted bridge steel with plate seams and subtle rivet rows
        n_fine = _fbm(size, 12, 4, 101)
        n_rust = _fbm(size, 4, 4, 107)
        streak = _fbm(size, 6, 3, 113)
        # Vertical weathering streaks
        streak = 0.65 * streak + 0.35 * np.mean(streak, axis=0, keepdims=True)
        # Plate seam lines
        seam_x = np.exp(-((np.minimum(x, 1.0 - x) * size) ** 2) / 2.2)
        seam_y = np.exp(-((np.minimum(y, 1.0 - y) * size) ** 2) / 2.2)
        seam = np.clip(seam_x + seam_y, 0.0, 1.0)
        # Rivet dimples near seams
        rivet_h = np.zeros((size, size), dtype=np.float32)
        for rx in (0.06, 0.94):
            for ry in np.linspace(0.06, 0.94, 8):
                d2 = ((x - rx) ** 2 + (y - ry) ** 2) * (size * size)
                rivet_h = np.maximum(rivet_h, np.clip(1.0 - d2 / 14.0, 0.0, 1.0))
        rust_mask = np.clip((n_rust - 0.58) * 3.0, 0.0, 0.55)
        base_col = np.array([0.19, 0.21, 0.23], dtype=np.float32)
        rust_col = np.array([0.34, 0.17, 0.10], dtype=np.float32)
        albedo = (
            base_col[None, None, :]
            * (0.82 + 0.28 * n_fine[:, :, None])
            * (1.0 - rust_mask[:, :, None])
            + rust_col[None, None, :] * rust_mask[:, :, None]
        )
        albedo *= (1.0 - 0.30 * seam[:, :, None]) * (0.88 + 0.18 * streak[:, :, None])
        height = 0.5 + 0.12 * n_fine - 0.30 * seam + 0.45 * rivet_h
        rough = np.clip(0.42 + 0.25 * n_fine + 0.35 * rust_mask + 0.2 * seam, 0.25, 0.95)
        metal = np.clip(0.82 - 0.60 * rust_mask - 0.3 * seam, 0.15, 0.92)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=3.0)

    if name == "steel_iron_railing":
        # Matte powder-coated / wrought black iron
        n = _fbm(size, 10, 4, 201)
        albedo = np.array([0.07, 0.075, 0.08], dtype=np.float32)[None, None, :] * (
            0.80 + 0.38 * n[:, :, None]
        )
        height = 0.5 + 0.14 * n
        rough = np.clip(0.38 + 0.22 * n, 0.25, 0.70)
        metal = np.full((size, size), 0.85, dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=1.5)

    if name in ("concrete_abutment", "concrete_deck", "concrete_planter"):
        # Board-formed / brushed architectural concrete with tie holes and panel joints
        seed = {"concrete_abutment": 301, "concrete_deck": 307, "concrete_planter": 313}[name]
        n1 = _fbm(size, 8, 4, seed)
        n2 = _fbm(size, 24, 3, seed + 5)
        # Subtle horizontal formwork lines
        form = np.exp(-((np.abs((y * 4.0) % 1.0 - 0.5) * size / 4.0) ** 2) / 1.6)
        seam_v = np.exp(-((np.minimum(x, 1.0 - x) * size) ** 2) / 1.8)
        # Formwork tie-rod holes
        tie = np.zeros((size, size), dtype=np.float32)
        for tx in (0.25, 0.75):
            for ty in (0.25, 0.75):
                d2 = ((x - tx) ** 2 + (y - ty) ** 2) * (size * size)
                tie = np.maximum(tie, np.clip(1.0 - d2 / 9.0, 0.0, 1.0))
        tint = {
            "concrete_abutment": np.array([0.46, 0.45, 0.42], dtype=np.float32),
            "concrete_deck": np.array([0.42, 0.41, 0.39], dtype=np.float32),
            "concrete_planter": np.array([0.50, 0.49, 0.46], dtype=np.float32),
        }[name]
        albedo = tint[None, None, :] * (0.80 + 0.28 * n1[:, :, None] + 0.08 * n2[:, :, None])
        albedo *= 1.0 - 0.16 * form[:, :, None] - 0.18 * seam_v[:, :, None] - 0.28 * tie[:, :, None]
        height = 0.5 + 0.22 * n1 + 0.12 * n2 - 0.18 * form - 0.22 * seam_v - 0.35 * tie
        rough = np.clip(0.76 + 0.18 * n1 + 0.10 * form, 0.60, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.6)

    if name == "asphalt_deck":
        # Fine aggregate dark cycling path asphalt
        n_coarse = _fbm(size, 8, 4, 401)
        n_grit = _tile_noise(size, size // 2, 409)
        base = np.array([0.13, 0.135, 0.14], dtype=np.float32)
        albedo = base[None, None, :] * (
            0.72 + 0.34 * n_coarse[:, :, None] + 0.24 * n_grit[:, :, None]
        )
        height = 0.5 + 0.18 * n_coarse + 0.25 * n_grit
        rough = np.clip(0.78 + 0.16 * n_grit, 0.65, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.8)

    if name == "brick_weathered":
        # Running-bond weathered Chicago brick masonry with recessed mortar joints
        rows = 12
        cols = 6
        ry = y * rows
        row_idx = np.floor(ry).astype(np.int32)
        fy = ry - row_idx
        rx = (x * cols + (row_idx % 2) * 0.5) % cols
        col_idx = np.floor(rx).astype(np.int32)
        fx = rx - col_idx
        # Mortar joints
        mortar_y = (fy < 0.13) | (fy > 0.94)
        mortar_x = (fx < 0.06) | (fx > 0.97)
        mortar = (mortar_y | mortar_x).astype(np.float32)
        # Per-brick color variation
        brick_hash = ((row_idx * 73 + col_idx * 151) % 29) / 29.0
        n_surf = _fbm(size, 12, 4, 503)
        n_weath = _fbm(size, 4, 3, 509)
        brick_r = 0.34 + 0.14 * brick_hash + 0.06 * n_surf
        brick_g = 0.16 + 0.06 * brick_hash + 0.04 * n_surf
        brick_b = 0.12 + 0.04 * brick_hash + 0.03 * n_surf
        brick_col = np.stack([brick_r, brick_g, brick_b], axis=-1) * (
            0.78 + 0.32 * n_weath[:, :, None]
        )
        mortar_col = np.array([0.46, 0.44, 0.40], dtype=np.float32)[None, None, :] * (
            0.85 + 0.22 * n_surf[:, :, None]
        )
        albedo = brick_col * (1.0 - mortar[:, :, None]) + mortar_col * mortar[:, :, None]
        height = (1.0 - mortar) * (0.68 + 0.22 * n_surf) + mortar * (0.20 + 0.10 * n_surf)
        rough = np.clip(0.78 + 0.14 * n_surf + 0.10 * mortar, 0.65, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=3.6)

    if name == "brick_buff":
        # Warm Chicago buff/ochre-tan common brick masonry with recessed mortar
        rows = 12
        cols = 6
        ry = y * rows
        row_idx = np.floor(ry).astype(np.int32)
        fy = ry - row_idx
        rx = (x * cols + (row_idx % 2) * 0.5) % cols
        col_idx = np.floor(rx).astype(np.int32)
        fx = rx - col_idx
        mortar = ((fy < 0.13) | (fy > 0.94) | (fx < 0.06) | (fx > 0.97)).astype(np.float32)
        brick_hash = ((row_idx * 59 + col_idx * 137) % 23) / 23.0
        n_surf = _fbm(size, 12, 4, 521)
        n_weath = _fbm(size, 4, 3, 541)
        brick_col = np.stack(
            [
                0.48 + 0.11 * brick_hash + 0.05 * n_surf,
                0.38 + 0.09 * brick_hash + 0.05 * n_surf,
                0.26 + 0.06 * brick_hash + 0.04 * n_surf,
            ],
            axis=-1,
        ) * (0.80 + 0.28 * n_weath[:, :, None])
        mortar_col = np.array([0.42, 0.40, 0.37], dtype=np.float32)[None, None, :] * (
            0.85 + 0.20 * n_surf[:, :, None]
        )
        albedo = brick_col * (1.0 - mortar[:, :, None]) + mortar_col * mortar[:, :, None]
        height = (1.0 - mortar) * (0.68 + 0.22 * n_surf) + mortar * (0.20 + 0.10 * n_surf)
        rough = np.clip(0.76 + 0.15 * n_surf + 0.10 * mortar, 0.62, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=3.4)

    if name == "limestone_trim":
        # Classic Chicago Bedford cut limestone for cornices, belt courses, quoins & sills
        n1 = _fbm(size, 6, 4, 563)
        n2 = _fbm(size, 18, 3, 571)
        seam_y = np.exp(-((np.abs((y * 2.0) % 1.0 - 0.5) * size / 2.0) ** 2) / 1.4)
        base = np.array([0.66, 0.63, 0.56], dtype=np.float32)
        albedo = base[None, None, :] * (0.84 + 0.22 * n1[:, :, None] + 0.06 * n2[:, :, None])
        albedo *= 1.0 - 0.14 * seam_y[:, :, None]
        height = 0.55 + 0.18 * n1 + 0.10 * n2 - 0.22 * seam_y
        rough = np.clip(0.72 + 0.18 * n1, 0.56, 0.92)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.2)

    if name in ("awning_fabric_green", "awning_fabric_burgundy"):
        # Striped matte woven canvas shopfront awning
        n = _fbm(size, 16, 3, 587)
        stripe = (np.floor(x * 10.0) % 2 == 0).astype(np.float32)
        if name == "awning_fabric_green":
            c_a = np.array([0.09, 0.25, 0.15], dtype=np.float32)
            c_b = np.array([0.68, 0.66, 0.58], dtype=np.float32)
        else:
            c_a = np.array([0.38, 0.09, 0.10], dtype=np.float32)
            c_b = np.array([0.66, 0.62, 0.54], dtype=np.float32)
        albedo = (
            c_a[None, None, :] * stripe[:, :, None]
            + c_b[None, None, :] * (1.0 - stripe[:, :, None])
        ) * (0.86 + 0.22 * n[:, :, None])
        weave = 0.5 + 0.18 * np.sin(x * math.pi * 64.0) * np.sin(y * math.pi * 64.0) + 0.12 * n
        rough = np.clip(0.84 + 0.10 * n, 0.72, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, weave, rough, metal, norm_strength=1.4)

    if name == "glass_curtain":
        # Architectural dark blue-slate curtain-wall glass with crisp mullion grid
        n = _fbm(size, 4, 3, 613)
        mull_x = (np.abs((x * 4.0) % 1.0 - 0.5) > 0.46).astype(np.float32)
        mull_y = (np.abs((y * 2.0) % 1.0 - 0.5) > 0.45).astype(np.float32)
        mull = np.clip(mull_x + mull_y, 0.0, 1.0)
        glass_c = np.array([0.08, 0.13, 0.18], dtype=np.float32)[None, None, :] * (
            0.80 + 0.35 * n[:, :, None]
        )
        mull_c = np.array([0.14, 0.15, 0.17], dtype=np.float32)[None, None, :]
        albedo = glass_c * (1.0 - mull[:, :, None]) + mull_c * mull[:, :, None]
        height = 0.5 * (1.0 - mull) + 0.78 * mull + 0.02 * n
        rough = np.clip(0.08 * (1.0 - mull) + 0.42 * mull, 0.05, 0.55)
        metal = np.clip(0.18 * (1.0 - mull) + 0.78 * mull, 0.10, 0.85)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=1.8)

    if name == "steel_crane_yellow":
        # Industrial safety-yellow painted crane steel with weathered edges
        n = _fbm(size, 8, 4, 631)
        n_wear = _fbm(size, 16, 3, 641)
        base = np.array([0.78, 0.55, 0.08], dtype=np.float32)
        wear = np.array([0.24, 0.22, 0.20], dtype=np.float32)
        w_mask = np.clip((n_wear - 0.68) * 3.5, 0.0, 0.45)
        albedo = base[None, None, :] * (0.84 + 0.24 * n[:, :, None]) * (
            1.0 - w_mask[:, :, None]
        ) + (wear[None, None, :] * w_mask[:, :, None])
        height = 0.5 + 0.14 * n - 0.12 * w_mask
        rough = np.clip(0.40 + 0.22 * n + 0.25 * w_mask, 0.28, 0.85)
        metal = np.clip(0.68 + 0.20 * w_mask, 0.55, 0.90)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=1.8)

    if name == "cedar_water_tower":
        # Vertical weathered cedar staves for rooftop water tanks
        staves = 16
        sx = (x * staves) % 1.0
        s_idx = np.floor(x * staves).astype(np.int32)
        seam = ((sx < 0.07) | (sx > 0.95)).astype(np.float32)
        n = _fbm(size, 8, 4, 653)
        s_var = 0.82 + 0.30 * (((s_idx * 43 + 11) % 13) / 13.0)
        base = np.array([0.32, 0.23, 0.16], dtype=np.float32)
        albedo = (
            base[None, None, :]
            * s_var[:, :, None]
            * (0.78 + 0.30 * n[:, :, None])
            * (1.0 - 0.45 * seam[:, :, None])
        )
        height = (1.0 - seam) * (0.58 + 0.24 * n) + seam * 0.14
        rough = np.clip(0.76 + 0.18 * n + 0.10 * seam, 0.60, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=3.0)

    if name == "metal_hvac":
        # Brushed galvanized sheet metal with horizontal ventilation louvers
        n = _fbm(size, 10, 4, 661)
        louver = ((np.abs((y * 12.0) % 1.0 - 0.5) < 0.16) & (x > 0.12) & (x < 0.88)).astype(
            np.float32
        )
        base = np.array([0.52, 0.54, 0.56], dtype=np.float32)
        albedo = (
            base[None, None, :] * (0.85 + 0.22 * n[:, :, None]) * (1.0 - 0.42 * louver[:, :, None])
        )
        height = 0.55 + 0.10 * n - 0.32 * louver
        rough = np.clip(0.36 + 0.18 * n + 0.22 * louver, 0.24, 0.80)
        metal = np.clip(0.84 - 0.25 * louver, 0.45, 0.92)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.6)

    if name == "tar_roof":
        # Dark weathered flat-roof tar & pea-gravel membrane
        n1 = _fbm(size, 8, 4, 673)
        n2 = _tile_noise(size, size // 2, 677)
        base = np.array([0.11, 0.115, 0.12], dtype=np.float32)
        albedo = base[None, None, :] * (0.74 + 0.36 * n1[:, :, None] + 0.20 * n2[:, :, None])
        height = 0.45 + 0.25 * n1 + 0.24 * n2
        rough = np.clip(0.82 + 0.14 * n2, 0.68, 0.98)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.8)

    if name == "billboard_vinyl":
        # Matte weathered cream/slate rooftop billboard canvas ready for decal/swap
        n = _fbm(size, 6, 3, 683)
        border = ((x < 0.04) | (x > 0.96) | (y < 0.06) | (y > 0.94)).astype(np.float32)
        panel_c = np.array([0.74, 0.72, 0.67], dtype=np.float32)[None, None, :] * (
            0.90 + 0.14 * n[:, :, None]
        )
        frame_c = np.array([0.14, 0.16, 0.18], dtype=np.float32)[None, None, :]
        albedo = panel_c * (1.0 - border[:, :, None]) + frame_c * border[:, :, None]
        height = 0.5 + 0.06 * n + 0.18 * border
        rough = np.clip(0.68 + 0.16 * n, 0.52, 0.88)
        metal = np.clip(0.05 + 0.55 * border, 0.0, 0.70)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=1.2)

    if name == "soil_mulch":
        # Rich dark garden mulch / planting soil
        n1 = _fbm(size, 10, 4, 601)
        n2 = _tile_noise(size, size // 2, 607)
        base = np.array([0.14, 0.10, 0.07], dtype=np.float32)
        albedo = base[None, None, :] * (0.70 + 0.42 * n1[:, :, None] + 0.22 * n2[:, :, None])
        height = 0.4 + 0.35 * n1 + 0.25 * n2
        rough = np.clip(0.88 + 0.10 * n2, 0.78, 0.98)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=3.4)

    if name == "stone_alpine":
        # Dry-stacked irregular alpine fieldstone / slate-grey granite blocks
        rows = 8
        ry = y * rows + 0.12 * np.sin(x * 2.0 * math.pi * 3.0)
        row_idx = np.floor(ry).astype(np.int32)
        fy = ry - row_idx
        cols = 4
        rx = (x * cols + (row_idx % 2) * 0.47 + 0.15 * np.sin(row_idx * 1.7)) % cols
        col_idx = np.floor(rx).astype(np.int32)
        fx = rx - col_idx
        gap = ((fy < 0.11) | (fx < 0.06)).astype(np.float32)
        stone_h = ((row_idx * 41 + col_idx * 97) % 19) / 19.0
        n_rock = _fbm(size, 12, 4, 701)
        s_col = np.stack(
            [
                0.32 + 0.13 * stone_h + 0.08 * n_rock,
                0.31 + 0.12 * stone_h + 0.08 * n_rock,
                0.30 + 0.11 * stone_h + 0.07 * n_rock,
            ],
            axis=-1,
        )
        m_col = np.array([0.16, 0.15, 0.14], dtype=np.float32)[None, None, :]
        albedo = s_col * (1.0 - gap[:, :, None]) + m_col * gap[:, :, None]
        height = (1.0 - gap) * (0.55 + 0.38 * n_rock) + gap * 0.12
        rough = np.clip(0.76 + 0.18 * n_rock + 0.10 * gap, 0.62, 0.96)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=4.2)

    if name in ("boards_timber", "siding_chalet", "wood_firewood"):
        # Aged alpine timber planks / logs with woodgrain streaks and plank seams
        seed = {"boards_timber": 801, "siding_chalet": 811, "wood_firewood": 821}[name]
        planks = {"boards_timber": 6, "siding_chalet": 8, "wood_firewood": 10}[name]
        n_grain = _fbm(size, 6, 4, seed)
        # Stretch grain along X
        grain = 0.55 * n_grain + 0.45 * np.sin((y * 28.0 + n_grain * 4.5) * math.pi) * 0.5 + 0.22
        py = (y * planks) % 1.0
        p_idx = np.floor(y * planks).astype(np.int32)
        seam = ((py < 0.06) | (py > 0.96)).astype(np.float32)
        p_var = 0.88 + 0.22 * (((p_idx * 53 + 7) % 11) / 11.0)
        base = {
            "boards_timber": np.array([0.21, 0.13, 0.08], dtype=np.float32),
            "siding_chalet": np.array([0.36, 0.23, 0.14], dtype=np.float32),
            "wood_firewood": np.array([0.44, 0.30, 0.18], dtype=np.float32),
        }[name]
        albedo = base[None, None, :] * p_var[:, :, None] * (0.72 + 0.38 * grain[:, :, None])
        albedo *= 1.0 - 0.45 * seam[:, :, None]
        height = (1.0 - seam) * (0.55 + 0.28 * grain) + seam * 0.15
        rough = np.clip(0.72 + 0.20 * n_grain + 0.12 * seam, 0.55, 0.95)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.8)

    if name == "slate_roof":
        # Dark Nordic slate / wood-shake roof shingles
        rows = 10
        cols = 6
        ry = y * rows
        r_idx = np.floor(ry).astype(np.int32)
        fy = ry - r_idx
        rx = (x * cols + (r_idx % 2) * 0.5) % cols
        c_idx = np.floor(rx).astype(np.int32)
        fx = rx - c_idx
        seam = ((fy < 0.09) | (fx < 0.05)).astype(np.float32)
        tile_var = 0.84 + 0.28 * (((r_idx * 31 + c_idx * 67) % 13) / 13.0)
        n = _fbm(size, 10, 4, 901)
        base = np.array([0.16, 0.18, 0.21], dtype=np.float32)
        albedo = base[None, None, :] * tile_var[:, :, None] * (0.82 + 0.25 * n[:, :, None])
        albedo *= 1.0 - 0.38 * seam[:, :, None]
        height = (1.0 - seam) * (0.45 + 0.35 * (1.0 - fy) + 0.12 * n) + seam * 0.12
        rough = np.clip(0.64 + 0.20 * n + 0.14 * seam, 0.48, 0.92)
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=3.0)

    if name == "snow_roof":
        # Crisp drifted snow with soft wind-sculpted ripples and a subtle cool blue-white albedo
        n_drift = _fbm(size, 4, 4, 1001)
        n_spark = _tile_noise(size, size // 2, 1009)
        base = np.array([0.84, 0.87, 0.92], dtype=np.float32)
        albedo = base[None, None, :] * (0.91 + 0.09 * n_drift[:, :, None])
        height = 0.4 + 0.48 * n_drift + 0.06 * n_spark
        # Snow is matte overall with tiny micro-sparkle dips in roughness
        rough = np.clip(
            0.76 + 0.12 * n_drift - 0.28 * (n_spark > 0.92).astype(np.float32), 0.38, 0.92
        )
        metal = np.zeros((size, size), dtype=np.float32)
        return _pack_pbr(name, albedo, height, rough, metal, norm_strength=2.2)

    if name == "warm_glass_emissive":
        # Dedicated emissive warm-amber dusk/evening glow window glass
        n = _fbm(size, 4, 3, 1101)
        # Warm glowing gradient: brighter amber-gold toward lower/center interior lamp
        grad = np.clip(1.05 - 0.35 * ((x - 0.5) ** 2 + (y - 0.55) ** 2) * 2.4, 0.55, 1.0)
        glow_rgb = np.stack(
            [
                np.clip(1.00 * grad * (0.94 + 0.08 * n), 0.0, 1.0),
                np.clip(0.68 * grad * (0.92 + 0.10 * n), 0.0, 1.0),
                np.clip(0.24 * grad * (0.88 + 0.12 * n), 0.0, 1.0),
            ],
            axis=-1,
        )
        height = 0.5 + 0.03 * n
        rough = np.full((size, size), 0.12, dtype=np.float32)
        metal = np.full((size, size), 0.05, dtype=np.float32)
        spec = _pack_pbr(name, glow_rgb, height, rough, metal, norm_strength=0.4)
        spec.emissive_rgb = (np.clip(glow_rgb, 0.0, 1.0) * 255.0).astype(np.uint8)
        spec.emissive_factor = (1.0, 0.68, 0.24)
        spec.emissive_strength = 3.5
        return spec

    # Fallback neutral plaster/stone
    n = _fbm(size, 8, 4, 1201)
    albedo = np.full((size, size, 3), 0.55, dtype=np.float32) * (0.85 + 0.25 * n[:, :, None])
    return _pack_pbr(
        name, albedo, 0.5 + 0.2 * n, np.full((size, size), 0.8), np.zeros((size, size))
    )


def _pack_pbr(
    name: str,
    albedo: np.ndarray,
    height: np.ndarray,
    rough: np.ndarray,
    metal: np.ndarray,
    norm_strength: float = 2.0,
) -> PBRMaterialSpec:
    albedo_u8 = (np.clip(albedo, 0.0, 1.0) * 255.0).astype(np.uint8)
    normal_u8 = _height_to_normal(height, strength=norm_strength)
    ao = np.full_like(rough, 255.0, dtype=np.float32)
    mr_u8 = np.stack(
        [
            ao,
            np.clip(rough, 0.0, 1.0) * 255.0,
            np.clip(metal, 0.0, 1.0) * 255.0,
        ],
        axis=-1,
    ).astype(np.uint8)
    mean_c = tuple(float(v) for v in np.mean(np.clip(albedo, 0.0, 1.0), axis=(0, 1)))
    return PBRMaterialSpec(
        name=name,
        albedo_rgb=albedo_u8,
        normal_rgb=normal_u8,
        mr_rgb=mr_u8,
        preview_color=mean_c,
        preview_rough=float(np.mean(rough)),
        preview_metal=float(np.mean(metal)),
    )


# ---------------------------------------------------------------------------------------------
# Architectural Mesh Builder (metres, UE axes: +X fwd, +Y right, +Z up, pivot at ground center)
# ---------------------------------------------------------------------------------------------


class _Part:
    def __init__(self):
        self.positions: list[tuple[float, float, float]] = []
        self.normals: list[tuple[float, float, float]] = []
        self.tangents: list[tuple[float, float, float, float]] = []
        self.uvs: list[tuple[float, float]] = []
        self.indices: list[int] = []

    def add_tri(self, p0, p1, p2, n0, n1, n2, uv0, uv1, uv2):
        # Compute tangent from triangle edge deltas & UVs
        e1 = _v_sub(p1, p0)
        e2 = _v_sub(p2, p0)
        du1, dv1 = uv1[0] - uv0[0], uv1[1] - uv0[1]
        du2, dv2 = uv2[0] - uv0[0], uv2[1] - uv0[1]
        det = du1 * dv2 - du2 * dv1
        if abs(det) > 1e-8:
            inv = 1.0 / det
            t = _v_norm(
                (
                    (e1[0] * dv2 - e2[0] * dv1) * inv,
                    (e1[1] * dv2 - e2[1] * dv1) * inv,
                    (e1[2] * dv2 - e2[2] * dv1) * inv,
                )
            )
            b = (
                (e2[0] * du1 - e1[0] * du2) * inv,
                (e2[1] * du1 - e1[1] * du2) * inv,
                (e2[2] * du1 - e1[2] * du2) * inv,
            )
            handed = -1.0 if _v_dot(_v_cross(n0, t), b) < 0.0 else 1.0
        else:
            # Fallback orthonormal tangent
            ref = (1.0, 0.0, 0.0) if abs(n0[0]) < 0.9 else (0.0, 1.0, 0.0)
            t = _v_norm(_v_cross(n0, ref))
            handed = 1.0

        base = len(self.positions)
        for p, n, uv in ((p0, n0, uv0), (p1, n1, uv1), (p2, n2, uv2)):
            # Gram-Schmidt orthogonalize tangent against vertex normal
            ndot = _v_dot(n, t)
            to = _v_norm(_v_sub(t, _v_scale(n, ndot)))
            self.positions.append(p)
            self.normals.append(n)
            self.tangents.append((to[0], to[1], to[2], handed))
            self.uvs.append(uv)
        self.indices.extend((base, base + 1, base + 2))


def _box_uv(p, n):
    ax, ay, az = abs(n[0]), abs(n[1]), abs(n[2])
    if az >= ax and az >= ay:
        return (p[0], p[1])
    if ax >= ay:
        return (p[1], -p[2])
    return (p[0], -p[2])


class ArchKit:
    """Clean procedural architectural mesh builder in metres (+X fwd, +Y right, +Z up)."""

    def __init__(self, name: str):
        self.name = name
        self.parts: dict[str, _Part] = {}

    def part(self, mat: str) -> _Part:
        return self.parts.setdefault(mat, _Part())

    def quad(self, mat: str, p0, p1, p2, p3, outward=None, uv_scale: float = 1.0):
        """Adds a flat quad with automatic outward orientation and metre-scale UVs."""
        n = _v_norm(_v_cross(_v_sub(p1, p0), _v_sub(p2, p0)))
        if outward is not None and _v_dot(n, outward) < 0.0:
            p0, p1, p2, p3 = p0, p3, p2, p1
            n = _v_scale(n, -1.0)
        uvs = [tuple(c / uv_scale for c in _box_uv(p, n)) for p in (p0, p1, p2, p3)]
        part = self.part(mat)
        part.add_tri(p0, p1, p2, n, n, n, uvs[0], uvs[1], uvs[2])
        part.add_tri(p0, p2, p3, n, n, n, uvs[0], uvs[2], uvs[3])

    def tri(self, mat: str, p0, p1, p2, outward=None, uv_scale: float = 1.0):
        n = _v_norm(_v_cross(_v_sub(p1, p0), _v_sub(p2, p0)))
        if outward is not None and _v_dot(n, outward) < 0.0:
            p1, p2 = p2, p1
            n = _v_scale(n, -1.0)
        uvs = [tuple(c / uv_scale for c in _box_uv(p, n)) for p in (p0, p1, p2)]
        self.part(mat).add_tri(p0, p1, p2, n, n, n, uvs[0], uvs[1], uvs[2])

    def box(
        self,
        mat: str,
        center: tuple[float, float, float],
        size: tuple[float, float, float],
        rot: tuple[float, float, float] = (0.0, 0.0, 0.0),
        uv_scale: float = 1.0,
    ):
        """Adds an oriented 6-face box with outward normals and metre UVs."""
        hx, hy, hz = size[0] * 0.5, size[1] * 0.5, size[2] * 0.5
        rmat = _rot_mat(*rot)

        def xf(pt):
            return _v_add(center, _mat_mul_v(rmat, pt))

        def xfn(n):
            return _v_norm(_mat_mul_v(rmat, n))

        # Face definitions: (normal, 4 corners CCW from outside in right-handed +Z up)
        faces = (
            ((1, 0, 0), ((hx, -hy, -hz), (hx, hy, -hz), (hx, hy, hz), (hx, -hy, hz))),
            ((-1, 0, 0), ((-hx, hy, -hz), (-hx, -hy, -hz), (-hx, -hy, hz), (-hx, hy, hz))),
            ((0, 1, 0), ((hx, hy, -hz), (-hx, hy, -hz), (-hx, hy, hz), (hx, hy, hz))),
            ((0, -1, 0), ((-hx, -hy, -hz), (hx, -hy, -hz), (hx, -hy, hz), (-hx, -hy, hz))),
            ((0, 0, 1), ((-hx, -hy, hz), (hx, -hy, hz), (hx, hy, hz), (-hx, hy, hz))),
            ((0, 0, -1), ((-hx, hy, -hz), (hx, hy, -hz), (hx, -hy, -hz), (-hx, -hy, -hz))),
        )
        for ln, corners in faces:
            pts = [xf(c) for c in corners]
            self.quad(mat, pts[0], pts[1], pts[2], pts[3], outward=xfn(ln), uv_scale=uv_scale)

    def tapered_box(
        self,
        mat: str,
        cx: float,
        cy: float,
        z0: float,
        z1: float,
        w0: float,
        d0: float,
        w1: float,
        d1: float,
        uv_scale: float = 1.0,
    ):
        """Axis-aligned frustum from z0 (w0 x d0) to z1 (w1 x d1)."""
        hx0, hy0 = w0 * 0.5, d0 * 0.5
        hx1, hy1 = w1 * 0.5, d1 * 0.5
        p = [
            (cx - hx0, cy - hy0, z0),
            (cx + hx0, cy - hy0, z0),
            (cx + hx0, cy + hy0, z0),
            (cx - hx0, cy + hy0, z0),
            (cx - hx1, cy - hy1, z1),
            (cx + hx1, cy - hy1, z1),
            (cx + hx1, cy + hy1, z1),
            (cx - hx1, cy + hy1, z1),
        ]
        self.quad(mat, p[0], p[3], p[2], p[1], outward=(0, 0, -1), uv_scale=uv_scale)
        self.quad(mat, p[4], p[5], p[6], p[7], outward=(0, 0, 1), uv_scale=uv_scale)
        self.quad(mat, p[0], p[1], p[5], p[4], outward=(0, -1, 0), uv_scale=uv_scale)
        self.quad(mat, p[1], p[2], p[6], p[5], outward=(1, 0, 0), uv_scale=uv_scale)
        self.quad(mat, p[2], p[3], p[7], p[6], outward=(0, 1, 0), uv_scale=uv_scale)
        self.quad(mat, p[3], p[0], p[4], p[7], outward=(-1, 0, 0), uv_scale=uv_scale)

    def prism_gable(
        self,
        mat: str,
        cx: float,
        cy: float,
        z_base: float,
        w: float,
        d: float,
        rise: float,
        axis: str = "X",
        uv_scale: float = 1.0,
    ):
        """Triangular gable prism running along axis 'X' or 'Y'."""
        hx, hy = w * 0.5, d * 0.5
        if axis == "X":
            p = [
                (cx - hx, cy - hy, z_base),
                (cx - hx, cy + hy, z_base),
                (cx - hx, cy, z_base + rise),
                (cx + hx, cy - hy, z_base),
                (cx + hx, cy + hy, z_base),
                (cx + hx, cy, z_base + rise),
            ]
            self.tri(mat, p[0], p[2], p[1], outward=(-1, 0, 0), uv_scale=uv_scale)
            self.tri(mat, p[3], p[4], p[5], outward=(1, 0, 0), uv_scale=uv_scale)
            self.quad(mat, p[0], p[1], p[4], p[3], outward=(0, 0, -1), uv_scale=uv_scale)
            self.quad(mat, p[1], p[2], p[5], p[4], outward=(0, 1, 1), uv_scale=uv_scale)
            self.quad(mat, p[2], p[0], p[3], p[5], outward=(0, -1, 1), uv_scale=uv_scale)
        else:
            p = [
                (cx - hx, cy - hy, z_base),
                (cx + hx, cy - hy, z_base),
                (cx, cy - hy, z_base + rise),
                (cx - hx, cy + hy, z_base),
                (cx + hx, cy + hy, z_base),
                (cx, cy + hy, z_base + rise),
            ]
            self.tri(mat, p[0], p[1], p[2], outward=(0, -1, 0), uv_scale=uv_scale)
            self.tri(mat, p[3], p[5], p[4], outward=(0, 1, 0), uv_scale=uv_scale)
            self.quad(mat, p[0], p[3], p[4], p[1], outward=(0, 0, -1), uv_scale=uv_scale)
            self.quad(mat, p[1], p[4], p[5], p[2], outward=(1, 0, 1), uv_scale=uv_scale)
            self.quad(mat, p[2], p[5], p[3], p[0], outward=(-1, 0, 1), uv_scale=uv_scale)

    def cyl(
        self,
        mat: str,
        p0: tuple[float, float, float],
        p1: tuple[float, float, float],
        r0: float,
        r1: float | None = None,
        seg: int = 10,
        cap: bool = True,
        smooth: bool = True,
        uv_scale: float = 1.0,
    ):
        """Adds a cylinder/frustum between p0 and p1 with smooth or flat normals."""
        if r1 is None:
            r1 = r0
        d = _v_sub(p1, p0)
        length = _v_len(d)
        if length < 1e-5:
            return
        axis = _v_scale(d, 1.0 / length)
        ref = (1.0, 0.0, 0.0) if abs(axis[0]) < 0.85 else (0.0, 1.0, 0.0)
        u_ax = _v_norm(_v_cross(axis, ref))
        v_ax = _v_cross(axis, u_ax)

        ring0, ring1, rads = [], [], []
        for i in range(seg):
            ang = 2.0 * math.pi * i / seg
            ca, sa = math.cos(ang), math.sin(ang)
            rad = _v_add(_v_scale(u_ax, ca), _v_scale(v_ax, sa))
            rads.append(rad)
            ring0.append(_v_add(p0, _v_scale(rad, r0)))
            ring1.append(_v_add(p1, _v_scale(rad, r1)))

        part = self.part(mat)
        circ = max(0.05, 2.0 * math.pi * max(r0, r1))
        for i in range(seg):
            j = (i + 1) % seg
            a0, b0 = ring0[i], ring0[j]
            a1, b1 = ring1[i], ring1[j]
            fn = _v_norm(_v_cross(_v_sub(b0, a0), _v_sub(a1, a0)))
            if smooth:
                n_a, n_b = rads[i], rads[j]
            else:
                n_a = n_b = fn
            u0 = (i / seg) * circ / uv_scale
            u1 = ((i + 1) / seg) * circ / uv_scale
            v0, v1 = 0.0, length / uv_scale
            part.add_tri(a0, b0, b1, n_a, n_b, n_b, (u0, v0), (u1, v0), (u1, v1))
            part.add_tri(a0, b1, a1, n_a, n_b, n_a, (u0, v0), (u1, v1), (u0, v1))

        if cap:
            n_bot = _v_scale(axis, -1.0)
            n_top = axis
            for i in range(1, seg - 1):
                if r0 > 1e-5:
                    self.tri(
                        mat, ring0[0], ring0[i + 1], ring0[i], outward=n_bot, uv_scale=uv_scale
                    )
                if r1 > 1e-5:
                    self.tri(
                        mat, ring1[0], ring1[i], ring1[i + 1], outward=n_top, uv_scale=uv_scale
                    )

    def beam(
        self,
        mat: str,
        p0: tuple[float, float, float],
        p1: tuple[float, float, float],
        w: float,
        h: float,
        uv_scale: float = 1.0,
    ):
        """Adds a rectangular structural beam oriented from p0 to p1."""
        d = _v_sub(p1, p0)
        length = _v_len(d)
        if length < 1e-5:
            return
        ax = _v_scale(d, 1.0 / length)
        up = (0.0, 0.0, 1.0) if abs(ax[2]) < 0.92 else (0.0, 1.0, 0.0)
        side = _v_norm(_v_cross(up, ax))
        ortho_up = _v_cross(ax, side)
        hw, hh = w * 0.5, h * 0.5

        def pt(base, s, u):
            return _v_add(base, _v_add(_v_scale(side, s), _v_scale(ortho_up, u)))

        a = [pt(p0, -hw, -hh), pt(p0, hw, -hh), pt(p0, hw, hh), pt(p0, -hw, hh)]
        b = [pt(p1, -hw, -hh), pt(p1, hw, -hh), pt(p1, hw, hh), pt(p1, -hw, hh)]
        self.quad(mat, a[0], a[3], a[2], a[1], outward=_v_scale(ax, -1.0), uv_scale=uv_scale)
        self.quad(mat, b[0], b[1], b[2], b[3], outward=ax, uv_scale=uv_scale)
        self.quad(mat, a[0], a[1], b[1], b[0], outward=_v_scale(ortho_up, -1.0), uv_scale=uv_scale)
        self.quad(mat, a[1], a[2], b[2], b[1], outward=side, uv_scale=uv_scale)
        self.quad(mat, a[2], a[3], b[3], b[2], outward=ortho_up, uv_scale=uv_scale)
        self.quad(mat, a[3], a[0], b[0], b[3], outward=_v_scale(side, -1.0), uv_scale=uv_scale)

    def stats(self) -> tuple[int, int, tuple[float, ...]]:
        verts = sum(len(p.positions) for p in self.parts.values())
        tris = sum(len(p.indices) // 3 for p in self.parts.values())
        all_p = [pt for p in self.parts.values() for pt in p.positions]
        xs = [p[0] for p in all_p]
        ys = [p[1] for p in all_p]
        zs = [p[2] for p in all_p]
        bbox = (min(xs), max(xs), min(ys), max(ys), min(zs), max(zs))
        return verts, tris, bbox

    def write_gltf(
        self,
        path: str,
        tex_size: int = 256,
        export_textures_dir: str | None = None,
        mat_cache: dict[str, PBRMaterialSpec] | None = None,
    ):
        """Writes a self-contained glTF 2.0 (.gltf) with embedded binary geometry & PBR PNGs."""
        blob = bytearray()
        views: list[dict] = []
        accessors: list[dict] = []
        primitives: list[dict] = []
        materials: list[dict] = []
        images: list[dict] = []
        textures: list[dict] = []
        extensions_used: set[str] = set()

        def add_buf(data, fmt, count, kind, component, target, minmax=None):
            while len(blob) % 4:
                blob.append(0)
            offset = len(blob)
            blob.extend(struct.pack(f"<{len(data)}{fmt}", *data))
            views.append(
                {
                    "buffer": 0,
                    "byteOffset": offset,
                    "byteLength": len(blob) - offset,
                    "target": target,
                }
            )
            acc = {
                "bufferView": len(views) - 1,
                "componentType": component,
                "count": count,
                "type": kind,
            }
            if minmax is not None:
                acc["min"], acc["max"] = minmax
            accessors.append(acc)
            return len(accessors) - 1

        def add_png_texture(arr: np.ndarray, tex_filename: str | None = None) -> int:
            raw = _png_bytes(arr)
            if export_textures_dir and tex_filename:
                os.makedirs(export_textures_dir, exist_ok=True)
                with open(os.path.join(export_textures_dir, tex_filename), "wb") as tf:
                    tf.write(raw)
            uri = "data:image/png;base64," + base64.b64encode(raw).decode("ascii")
            img_idx = len(images)
            images.append({"uri": uri, "mimeType": "image/png"})
            tex_idx = len(textures)
            textures.append({"sampler": 0, "source": img_idx})
            return tex_idx

        cache = mat_cache if mat_cache is not None else {}

        for mat_name, part in self.parts.items():
            if not part.indices:
                continue
            if mat_name not in cache:
                cache[mat_name] = make_pbr_material(mat_name, size=tex_size)
            mspec = cache[mat_name]

            # Convert from UE-style (+X fwd, +Y right, +Z up) metres to glTF (+X, +Y up, +Z right)
            # Same handedness-flip mapping as veloverse gltf_writer.py: (x, y, z) -> (x, z, y)
            # with triangle winding reversed so UE5's glTF importer restores outward faces!
            g_pos = [(x, z, y) for (x, y, z) in part.positions]
            g_nor = []
            for nx, ny, nz in part.normals:
                ln = math.sqrt(nx * nx + ny * ny + nz * nz) or 1.0
                g_nor.append((nx / ln, nz / ln, ny / ln))
            g_tan = []
            for tx, ty, tz, tw in part.tangents:
                ln = math.sqrt(tx * tx + ty * ty + tz * tz) or 1.0
                g_tan.append((tx / ln, tz / ln, ty / ln, -tw))

            lo = [min(p[i] for p in g_pos) for i in range(3)]
            hi = [max(p[i] for p in g_pos) for i in range(3)]
            attrs = {
                "POSITION": add_buf(
                    [c for p in g_pos for c in p], "f", len(g_pos), "VEC3", 5126, 34962, (lo, hi)
                ),
                "NORMAL": add_buf(
                    [c for n in g_nor for c in n], "f", len(g_nor), "VEC3", 5126, 34962
                ),
                "TANGENT": add_buf(
                    [c for t in g_tan for c in t], "f", len(g_tan), "VEC4", 5126, 34962
                ),
                "TEXCOORD_0": add_buf(
                    [c for uv in part.uvs for c in uv], "f", len(part.uvs), "VEC2", 5126, 34962
                ),
            }
            flipped = []
            for i in range(0, len(part.indices), 3):
                a, b, c = part.indices[i : i + 3]
                flipped.extend((a, c, b))
            idx_acc = add_buf(flipped, "I", len(flipped), "SCALAR", 5125, 34963)

            base_tex = add_png_texture(mspec.albedo_rgb, f"{mat_name}_basecolor.png")
            mr_tex = add_png_texture(mspec.mr_rgb, f"{mat_name}_metallicRoughness.png")
            nor_tex = add_png_texture(mspec.normal_rgb, f"{mat_name}_normal.png")

            gmat: dict = {
                "name": mat_name,
                "pbrMetallicRoughness": {
                    "baseColorFactor": [1.0, 1.0, 1.0, 1.0],
                    "baseColorTexture": {"index": base_tex},
                    "metallicFactor": 1.0,
                    "roughnessFactor": 1.0,
                    "metallicRoughnessTexture": {"index": mr_tex},
                },
                "normalTexture": {"index": nor_tex, "scale": 1.0},
                "doubleSided": mspec.double_sided,
            }
            if mspec.albedo_rgb.shape[2] == 4:
                gmat["alphaMode"] = "MASK"
            if mspec.emissive_rgb is not None:
                em_tex = add_png_texture(mspec.emissive_rgb, f"{mat_name}_emissive.png")
                gmat["emissiveTexture"] = {"index": em_tex}
                gmat["emissiveFactor"] = list(mspec.emissive_factor)
                if mspec.emissive_strength != 1.0:
                    gmat["extensions"] = {
                        "KHR_materials_emissive_strength": {
                            "emissiveStrength": float(mspec.emissive_strength)
                        }
                    }
                    extensions_used.add("KHR_materials_emissive_strength")

            materials.append(gmat)
            primitives.append(
                {"attributes": attrs, "indices": idx_acc, "material": len(materials) - 1}
            )

        doc: dict = {
            "asset": {"version": "2.0", "generator": "veloverse kit_pbr"},
            "scene": 0,
            "scenes": [{"name": self.name, "nodes": [0]}],
            "nodes": [{"mesh": 0, "name": self.name}],
            "meshes": [{"name": self.name, "primitives": primitives}],
            "materials": materials,
            "samplers": [
                {
                    "magFilter": 9729,
                    "minFilter": 9987,
                    "wrapS": 10497,
                    "wrapT": 10497,
                }
            ],
            "images": images,
            "textures": textures,
            "buffers": [
                {
                    "byteLength": len(blob),
                    "uri": "data:application/octet-stream;base64,"
                    + base64.b64encode(bytes(blob)).decode("ascii"),
                }
            ],
            "bufferViews": views,
            "accessors": accessors,
        }
        if extensions_used:
            doc["extensionsUsed"] = sorted(extensions_used)

        os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
        with open(path, "w") as f:
            json.dump(doc, f)


# ---------------------------------------------------------------------------------------------
# Fast Vectorized Software Perspective Preview Renderer (numpy + PIL)
# ---------------------------------------------------------------------------------------------


def render_kit_preview(
    kit: ArchKit,
    mat_cache: dict[str, PBRMaterialSpec],
    width: int = 640,
    height: int = 440,
    cam_pos: tuple[float, float, float] = (14.0, -14.0, 8.5),
    target: tuple[float, float, float] = (0.0, 0.0, 2.5),
    fov_deg: float = 38.0,
    sky_top: tuple[float, float, float] = (0.36, 0.50, 0.72),
    sky_bot: tuple[float, float, float] = (0.72, 0.78, 0.86),
    ground_col: tuple[float, float, float] = (0.34, 0.37, 0.34),
    sun_dir: tuple[float, float, float] = (0.55, -0.45, 0.70),
    dusk: bool = False,
    label: str = "",
) -> Image.Image:
    """Renders a shaded perspective preview of an ArchKit using a numpy z-buffer."""
    cam = np.array(cam_pos, dtype=np.float32)
    tgt = np.array(target, dtype=np.float32)
    fwd = tgt - cam
    fwd /= np.linalg.norm(fwd) + 1e-8
    up_ref = np.array([0.0, 0.0, 1.0], dtype=np.float32)
    right = np.cross(fwd, up_ref)
    right /= np.linalg.norm(right) + 1e-8
    up = np.cross(right, fwd)

    # Background sky gradient
    yy = np.linspace(0.0, 1.0, height, dtype=np.float32)[:, None, None]
    top_c = np.array(sky_top, dtype=np.float32)[None, None, :]
    bot_c = np.array(sky_bot, dtype=np.float32)[None, None, :]
    img = np.broadcast_to(top_c * (1.0 - yy) + bot_c * yy, (height, width, 3)).copy()
    zbuf = np.full((height, width), 1e9, dtype=np.float32)

    f_len = 0.5 * height / math.tan(math.radians(fov_deg * 0.5))
    cx_img, cy_img = width * 0.5, height * 0.5
    sdir = np.array(sun_dir, dtype=np.float32)
    sdir /= np.linalg.norm(sdir) + 1e-8

    # Add a ground plane reference disc around Z=0
    ground_pts = np.array(
        [
            [-40.0, -40.0, 0.0],
            [40.0, -40.0, 0.0],
            [40.0, 40.0, 0.0],
            [-40.0, 40.0, 0.0],
        ],
        dtype=np.float32,
    )
    ground_tris = np.array([[0, 1, 2], [0, 2, 3]], dtype=np.int32)

    def _rasterize(verts_w: np.ndarray, tris: np.ndarray, tri_colors: np.ndarray):
        rel = verts_w - cam[None, :]
        cz = rel @ fwd
        cx = rel @ right
        cy = rel @ up

        # Keep triangles fully in front of near plane
        t_cz = cz[tris]
        valid = np.all(t_cz > 0.25, axis=1)
        if not np.any(valid):
            return
        tris_v = tris[valid]
        cols_v = tri_colors[valid]
        t_cz = t_cz[valid]
        t_cx = cx[tris_v]
        t_cy = cy[tris_v]

        sx = cx_img + (t_cx / t_cz) * f_len
        sy = cy_img - (t_cy / t_cz) * f_len

        # Screen-space bounding boxes
        x0 = np.clip(np.floor(np.min(sx, axis=1)).astype(np.int32), 0, width - 1)
        x1 = np.clip(np.ceil(np.max(sx, axis=1)).astype(np.int32), 0, width - 1)
        y0 = np.clip(np.floor(np.min(sy, axis=1)).astype(np.int32), 0, height - 1)
        y1 = np.clip(np.ceil(np.max(sy, axis=1)).astype(np.int32), 0, height - 1)

        area = (sx[:, 1] - sx[:, 0]) * (sy[:, 2] - sy[:, 0]) - (sy[:, 1] - sy[:, 0]) * (
            sx[:, 2] - sx[:, 0]
        )

        for i in range(len(tris_v)):
            a = area[i]
            if abs(a) < 1e-4:
                continue
            bx0, bx1, by0, by1 = int(x0[i]), int(x1[i]), int(y0[i]), int(y1[i])
            if bx1 <= bx0 or by1 <= by0:
                continue
            px = np.arange(bx0, bx1 + 1, dtype=np.float32)[None, :] + 0.5
            py = np.arange(by0, by1 + 1, dtype=np.float32)[:, None] + 0.5
            ax0, ay0 = sx[i, 0], sy[i, 0]
            ax1, ay1 = sx[i, 1], sy[i, 1]
            ax2, ay2 = sx[i, 2], sy[i, 2]
            w0 = ((ax2 - ax1) * (py - ay1) - (ay2 - ay1) * (px - ax1)) / a
            w1 = ((ax0 - ax2) * (py - ay2) - (ay0 - ay2) * (px - ax2)) / a
            w2 = 1.0 - w0 - w1
            inside = (w0 >= -1e-4) & (w1 >= -1e-4) & (w2 >= -1e-4)
            if not np.any(inside):
                continue
            z_interp = w0 * t_cz[i, 0] + w1 * t_cz[i, 1] + w2 * t_cz[i, 2]
            sub_z = zbuf[by0 : by1 + 1, bx0 : bx1 + 1]
            mask = inside & (z_interp < sub_z)
            if np.any(mask):
                sub_z[mask] = z_interp[mask]
                img[by0 : by1 + 1, bx0 : bx1 + 1][mask] = cols_v[i]

    # Render ground plane first
    g_shade = 0.55 if dusk else 0.88
    _rasterize(
        ground_pts,
        ground_tris,
        np.tile(np.array(ground_col, dtype=np.float32) * g_shade, (2, 1)),
    )

    # Render each material part with directional sun + sky hemisphere + specular + emissive
    for mat_name, part in kit.parts.items():
        if not part.indices:
            continue
        mspec = mat_cache.get(mat_name) or make_pbr_material(mat_name, size=64)
        verts = np.array(part.positions, dtype=np.float32)
        tris = np.array(part.indices, dtype=np.int32).reshape(-1, 3)
        p0, p1, p2 = verts[tris[:, 0]], verts[tris[:, 1]], verts[tris[:, 2]]
        fn = np.cross(p1 - p0, p2 - p0)
        fn_len = np.linalg.norm(fn, axis=1, keepdims=True) + 1e-8
        fn /= fn_len

        ndotl = np.clip(fn @ sdir, 0.0, 1.0)[:, None]
        hemi = 0.5 + 0.5 * fn[:, 2:3]
        sun_col = np.array([0.85, 0.68, 0.52] if dusk else [1.10, 1.04, 0.96], dtype=np.float32)
        amb_col = np.array([0.22, 0.28, 0.44] if dusk else [0.36, 0.44, 0.56], dtype=np.float32)
        base = np.array(mspec.preview_color, dtype=np.float32)[None, :]

        # Simple Blinn-Phong specular highlight for metals/glass
        tri_c = (p0 + p1 + p2) / 3.0
        vdir = cam[None, :] - tri_c
        vdir /= np.linalg.norm(vdir, axis=1, keepdims=True) + 1e-8
        hdir = vdir + sdir[None, :]
        hdir /= np.linalg.norm(hdir, axis=1, keepdims=True) + 1e-8
        shininess = max(4.0, (1.0 - mspec.preview_rough) * 64.0)
        spec = (np.clip(np.sum(fn * hdir, axis=1, keepdims=True), 0.0, 1.0) ** shininess) * (
            0.25 + 0.65 * mspec.preview_metal
        )

        lit = base * (amb_col[None, :] * (0.45 + 0.55 * hemi) + sun_col[None, :] * ndotl * 0.92)
        lit += spec * sun_col[None, :] * 0.45
        if mspec.emissive_rgb is not None:
            em = np.array(mspec.emissive_factor, dtype=np.float32)[None, :] * (
                1.35 if dusk else 0.95
            )
            lit = np.maximum(lit, em)

        # Tone-map (Reinhard) + sRGB gamma
        lit = lit / (1.0 + 0.35 * lit)
        lit = np.clip(lit, 0.0, 1.0) ** (1.0 / 2.2)
        # Backface cull to verify outward-facing winding visually
        front = np.sum(fn * vdir, axis=1) > -0.02
        if np.any(front):
            _rasterize(verts, tris[front], lit[front].astype(np.float32))

    out = Image.fromarray((np.clip(img, 0.0, 1.0) * 255.0).astype(np.uint8), mode="RGB")
    if label:
        draw = ImageDraw.Draw(out)
        draw.rectangle([8, 8, 8 + len(label) * 7 + 16, 30], fill=(18, 22, 28))
        draw.text((16, 13), label, fill=(240, 244, 248))
    return out


def stitch_grid(images: list[Image.Image], cols: int = 2, pad: int = 8) -> Image.Image:
    if not images:
        return Image.new("RGB", (64, 64))
    w, h = images[0].size
    rows = math.ceil(len(images) / cols)
    canvas = Image.new(
        "RGB", (cols * w + (cols + 1) * pad, rows * h + (rows + 1) * pad), (20, 24, 30)
    )
    for idx, im in enumerate(images):
        r, c = divmod(idx, cols)
        canvas.paste(im, (pad + c * (w + pad), pad + r * (h + pad)))
    return canvas
