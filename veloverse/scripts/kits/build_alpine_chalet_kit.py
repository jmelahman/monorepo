"""Builds the Nordic / Alpine Winter Chalets Architectural Kit (Snow Island hamlet) as clean,
game-ready self-contained glTF 2.0 meshes with embedded procedural PBR maps (BaseColor, Normal,
MetallicRoughness, Emissive), real-world metres, and UE5-ready pivots at ground center (Z = 0).

Assets generated:
  1. feat_alpine_chalet_a.gltf — Two-storey timber-and-stone alpine chalet (~9.6 m x 7.4 m) with
                                 carved timber balcony, steep 46-deg snow-laden roof, overhanging
                                 eaves, stone chimney, stacked firewood rack, and dedicated
                                 emissive warm-amber window material slot (`warm_glass_emissive`).
  2. feat_alpine_chalet_b.gltf — Grand Nordic mountain lodge chalet (~10.8 m x 8.2 m) with
                                 wrap-around covered porch, steep 52-deg snow-laden roof with two
                                 snow-capped dormers, exterior stone fireplace chimney, covered
                                 woodshed packed with firewood, and warm-amber emissive windows.
  3. feat_alpine_chalet_c.gltf — Cozy single-storey alpine woodcutter cottage (~7.4 m x 5.8 m)
                                 with stone plinth, dark-trimmed timber walls, steep 48-deg
                                 snow-laden roof, corner stone chimney, side-eave firewood pile,
                                 and shuttered warm-amber emissive windows.

Run:
    uv run --offline -q --no-project --with numpy --with pillow python -I \
        scripts/kits/build_alpine_chalet_kit.py --out assets/alpine_chalet_kit --render
"""

from __future__ import annotations

import argparse
import math
import os
import shutil
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from kit_pbr import ArchKit, render_kit_preview, stitch_grid  # noqa: E402

# ---------------------------------------------------------------------------------------------
# Shared Nordic / Alpine Architectural Sub-Assemblies
# ---------------------------------------------------------------------------------------------


def _add_snow_roof(
    k: ArchKit,
    cx: float,
    cy: float,
    z_eave: float,
    w: float,
    d: float,
    pitch_deg: float,
    over_x: float = 0.85,
    over_y: float = 0.90,
    deck_thick: float = 0.18,
    snow_thick: float = 0.32,
) -> float:
    """Adds a steep pitched Nordic roof with deep overhanging eaves, exposed heavy purlins,
    rafter tails, carved bargeboards, and a thick sculpted snow blanket with rounded snow
    cornices along the eaves. Returns ridge_z.
    """
    pitch = math.radians(pitch_deg)
    rise = (d * 0.5) * math.tan(pitch)
    span_y = d * 0.5 + over_y
    slope_len = span_y / math.cos(pitch)
    full_x = w + 2.0 * over_x
    ridge_z = z_eave + rise

    for sy in (-1.0, 1.0):
        mid_y = cy + sy * (span_y * 0.5)
        mid_z = ridge_z - (span_y * 0.5) * math.tan(pitch) + deck_thick * 0.5 / math.cos(pitch)
        rot_x = -sy * pitch_deg

        # Dark slate/shingle structural roof deck
        k.box(
            "slate_roof", (cx, mid_y, mid_z), (full_x, slope_len, deck_thick), rot=(rot_x, 0.0, 0.0)
        )

        # Thick sculpted snow blanket resting on top of the roof slope
        sn_off = deck_thick * 0.5 + snow_thick * 0.48
        sn_y = mid_y + sy * sn_off * math.sin(pitch)
        sn_z = mid_z + sn_off * math.cos(pitch)
        k.box(
            "snow_roof",
            (cx, sn_y, sn_z),
            (full_x + 0.16, slope_len + 0.14, snow_thick),
            rot=(rot_x, 0.0, 0.0),
        )
        # Soft rounded overhanging snow cornice lip along the eave edge
        eave_y = cy + sy * (span_y + 0.08)
        eave_z = ridge_z - (span_y + 0.08) * math.tan(pitch) + snow_thick * 0.35
        k.cyl(
            "snow_roof",
            (cx - full_x * 0.5 - 0.06, eave_y, eave_z),
            (cx + full_x * 0.5 + 0.06, eave_y, eave_z),
            snow_thick * 0.44,
            snow_thick * 0.44,
            seg=8,
            smooth=True,
        )

        # Exposed timber eave fascia board
        ey = cy + sy * span_y
        ez = ridge_z - span_y * math.tan(pitch)
        k.box("boards_timber", (cx, ey, ez - 0.03), (full_x + 0.04, 0.08, 0.24))

        # Exposed heavy timber rafter tails under the overhanging eave
        n_rafters = max(5, int(full_x / 0.90))
        for i in range(n_rafters + 1):
            rx = cx - full_x * 0.48 + full_x * 0.96 * (i / n_rafters)
            k.box(
                "boards_timber",
                (rx, cy + sy * (d * 0.5 + over_y * 0.45), ez + 0.06),
                (0.11, over_y * 1.05, 0.16),
                rot=(rot_x, 0.0, 0.0),
            )

        # Heavy gable bargeboards at both ends
        for sx in (-1.0, 1.0):
            gx = cx + sx * (full_x * 0.5 - 0.04)
            k.box(
                "boards_timber",
                (gx, mid_y, mid_z - 0.04),
                (0.10, slope_len + 0.12, 0.28),
                rot=(rot_x, 0.0, 0.0),
            )

        # Exposed projecting timber purlin beams at gable ends (classic alpine chalet detail)
        for frac in (0.35, 0.70):
            py = cy + sy * (d * 0.5 * frac)
            pz = ridge_z - (d * 0.5 * frac) * math.tan(pitch) - 0.14
            k.box("boards_timber", (cx, py, pz), (full_x + 0.24, 0.18, 0.20))

    # Heavy ridge beam & rounded snow-capped ridge crest
    k.box("boards_timber", (cx, cy, ridge_z - 0.06), (full_x + 0.34, 0.22, 0.24))
    k.cyl(
        "snow_roof",
        (cx - full_x * 0.5 - 0.08, cy, ridge_z + deck_thick * 0.65 + snow_thick * 0.55),
        (cx + full_x * 0.5 + 0.08, cy, ridge_z + deck_thick * 0.65 + snow_thick * 0.55),
        snow_thick * 0.58,
        snow_thick * 0.58,
        seg=8,
        smooth=True,
    )
    return ridge_z


def _add_emissive_window(
    k: ArchKit,
    x: float,
    y: float,
    z: float,
    normal_axis: str = "-Y",
    w: float = 1.05,
    h: float = 1.25,
    shutters: bool = True,
    snow_sill: bool = True,
):
    """Recessed mullioned alpine window with dark timber frame, stone sill, optional shutters,
    snow-dusted sill, and the dedicated emissive warm-amber glass slot (`warm_glass_emissive`).
    """
    # Orientation helper for -Y, +Y, -X, +X walls
    if normal_axis in ("-Y", "+Y"):
        s = 1.0 if normal_axis == "+Y" else -1.0
        # Glowing warm-amber window pane (dedicated material slot!)
        k.box("warm_glass_emissive", (x, y + s * 0.02, z), (w - 0.14, 0.04, h - 0.14))
        # Dark timber perimeter frame
        ft = 0.09
        k.box("boards_timber", (x, y + s * 0.05, z + h * 0.5 - ft * 0.5), (w, 0.12, ft))
        k.box("boards_timber", (x, y + s * 0.05, z - h * 0.5 + ft * 0.5), (w, 0.12, ft))
        for sx in (-1.0, 1.0):
            k.box("boards_timber", (x + sx * (w * 0.5 - ft * 0.5), y + s * 0.05, z), (ft, 0.12, h))
        # Crisp wooden cross-mullions in front of the warm-amber glass
        k.box("boards_timber", (x, y + s * 0.055, z), (0.045, 0.04, h - 0.14))
        k.box("boards_timber", (x, y + s * 0.055, z + h * 0.08), (w - 0.14, 0.04, 0.045))
        # Heavy stone sill & carved timber lintel
        k.box("stone_alpine", (x, y + s * 0.10, z - h * 0.5 - 0.06), (w + 0.24, 0.24, 0.12))
        k.box("boards_timber", (x, y + s * 0.08, z + h * 0.5 + 0.08), (w + 0.30, 0.18, 0.14))
        if snow_sill:
            k.box("snow_roof", (x, y + s * 0.14, z - h * 0.5 + 0.02), (w + 0.20, 0.14, 0.07))
        if shutters:
            sw = w * 0.44
            for sx in (-1.0, 1.0):
                k.box(
                    "boards_timber",
                    (x + sx * (w * 0.5 + sw * 0.5 + 0.03), y + s * 0.055, z),
                    (sw, 0.05, h),
                )
    else:
        s = 1.0 if normal_axis == "+X" else -1.0
        k.box("warm_glass_emissive", (x + s * 0.02, y, z), (0.04, w - 0.14, h - 0.14))
        ft = 0.09
        k.box("boards_timber", (x + s * 0.05, y, z + h * 0.5 - ft * 0.5), (0.12, w, ft))
        k.box("boards_timber", (x + s * 0.05, y, z - h * 0.5 + ft * 0.5), (0.12, w, ft))
        for sy in (-1.0, 1.0):
            k.box("boards_timber", (x + s * 0.05, y + sy * (w * 0.5 - ft * 0.5), z), (0.12, ft, h))
        k.box("boards_timber", (x + s * 0.055, y, z), (0.04, 0.045, h - 0.14))
        k.box("boards_timber", (x + s * 0.055, y, z + h * 0.08), (0.04, w - 0.14, 0.045))
        k.box("stone_alpine", (x + s * 0.10, y, z - h * 0.5 - 0.06), (0.24, w + 0.24, 0.12))
        k.box("boards_timber", (x + s * 0.08, y, z + h * 0.5 + 0.08), (0.18, w + 0.30, 0.14))
        if snow_sill:
            k.box("snow_roof", (x + s * 0.14, y, z - h * 0.5 + 0.02), (0.14, w + 0.20, 0.07))
        if shutters:
            sw = w * 0.44
            for sy in (-1.0, 1.0):
                k.box(
                    "boards_timber",
                    (x + s * 0.055, y + sy * (w * 0.5 + sw * 0.5 + 0.03), z),
                    (0.05, sw, h),
                )


def _add_alpine_door(k: ArchKit, x: float, y: float, z_floor: float, normal_y: float = -1.0):
    """Heavy plank alpine entrance door with stone threshold stoop and wrought-iron hinges."""
    s = 1.0 if normal_y > 0 else -1.0
    w, h = 1.15, 2.15
    # Stone entry stoop + snow-dusted edge
    k.box("stone_alpine", (x, y + s * 0.34, z_floor - 0.08), (w + 0.70, 0.80, 0.22))
    # Heavy timber jambs & lintel
    k.box("boards_timber", (x, y + s * 0.07, z_floor + h + 0.10), (w + 0.38, 0.22, 0.20))
    for sx in (-1.0, 1.0):
        k.box(
            "boards_timber",
            (x + sx * (w * 0.5 + 0.07), y + s * 0.06, z_floor + h * 0.5),
            (0.14, 0.18, h),
        )
    # Plank door leaf
    k.box("siding_chalet", (x, y + s * 0.01, z_floor + h * 0.5), (w, 0.09, h))
    # Cross timber braces & black iron strap hinges + handle
    k.box("boards_timber", (x, y + s * 0.06, z_floor + h * 0.78), (w - 0.08, 0.04, 0.12))
    k.box("boards_timber", (x, y + s * 0.06, z_floor + h * 0.22), (w - 0.08, 0.04, 0.12))
    k.box(
        "steel_iron_railing",
        (x - w * 0.22, y + s * 0.075, z_floor + h * 0.78),
        (0.48, 0.025, 0.045),
    )
    k.box(
        "steel_iron_railing",
        (x - w * 0.22, y + s * 0.075, z_floor + h * 0.22),
        (0.48, 0.025, 0.045),
    )
    k.box(
        "steel_iron_railing", (x + w * 0.34, y + s * 0.085, z_floor + h * 0.46), (0.05, 0.08, 0.18)
    )
    # Small warm-amber vision pane in upper door
    k.box("warm_glass_emissive", (x, y + s * 0.06, z_floor + h * 0.64), (0.34, 0.03, 0.38))


def _add_stone_chimney(
    k: ArchKit, x: float, y: float, z_bot: float, z_top: float, w: float = 1.05, d: float = 0.92
):
    """Tapered alpine fieldstone chimney with corbelled stone cap, snow crown, and flue pots."""
    k.tapered_box("stone_alpine", x, y, z_bot, z_top, w, d, w * 0.84, d * 0.84)
    # Corbelled stone cap + snow cap around flue
    k.box("stone_alpine", (x, y, z_top + 0.09), (w * 0.98, d * 0.98, 0.18))
    k.box("snow_roof", (x, y, z_top + 0.22), (w * 0.94, d * 0.94, 0.09))
    # Twin dark iron / stone flue pots
    for sx in (-0.20, 0.20):
        k.cyl(
            "steel_iron_railing",
            (x + sx, y, z_top + 0.18),
            (x + sx, y, z_top + 0.58),
            0.12,
            0.10,
            seg=8,
        )


def _add_stacked_firewood(
    k: ArchKit,
    cx: float,
    cy: float,
    z_base: float,
    length: float = 2.2,
    depth: float = 0.56,
    rows: int = 5,
    along_axis: str = "X",
    snow_top: bool = True,
):
    """Timber firewood rack packed with individually modeled stacked firewood logs."""
    # Timber end uprights & base rails
    r_log = 0.082
    rack_h = rows * (r_log * 1.85) + 0.22
    if along_axis == "X":
        for sx in (-1.0, 1.0):
            px = cx + sx * (length * 0.5 + 0.05)
            k.box(
                "boards_timber",
                (px, cy - depth * 0.35, z_base + rack_h * 0.5),
                (0.08, 0.08, rack_h),
            )
            k.box(
                "boards_timber",
                (px, cy + depth * 0.35, z_base + rack_h * 0.5),
                (0.08, 0.08, rack_h),
            )
        k.box("boards_timber", (cx, cy - depth * 0.32, z_base + 0.05), (length + 0.16, 0.08, 0.08))
        k.box("boards_timber", (cx, cy + depth * 0.32, z_base + 0.05), (length + 0.16, 0.08, 0.08))
        # Stacked firewood logs oriented along Y (ends visible along X)
        for row in range(rows):
            lz = z_base + 0.12 + row * (r_log * 1.72)
            n_logs = max(4, int((length - 0.12) / (r_log * 2.05)) - (row % 2))
            span = (n_logs - 1) * (r_log * 2.02)
            for i in range(n_logs):
                lx = cx - span * 0.5 + i * (r_log * 2.02)
                # Slight deterministic length jitter so pile looks handcrafted
                jit = ((row * 13 + i * 7) % 5 - 2) * 0.015
                k.cyl(
                    "wood_firewood",
                    (lx, cy - depth * 0.5 - jit, lz),
                    (lx, cy + depth * 0.5 + jit, lz),
                    r_log,
                    r_log * 0.94,
                    seg=6,
                    smooth=False,
                )
        if snow_top:
            k.box(
                "snow_roof",
                (cx, cy, z_base + 0.12 + rows * (r_log * 1.72) + 0.02),
                (length - 0.06, depth * 0.92, 0.09),
            )
    else:
        for sy in (-1.0, 1.0):
            py = cy + sy * (length * 0.5 + 0.05)
            k.box(
                "boards_timber",
                (cx - depth * 0.35, py, z_base + rack_h * 0.5),
                (0.08, 0.08, rack_h),
            )
            k.box(
                "boards_timber",
                (cx + depth * 0.35, py, z_base + rack_h * 0.5),
                (0.08, 0.08, rack_h),
            )
        k.box("boards_timber", (cx - depth * 0.32, cy, z_base + 0.05), (0.08, length + 0.16, 0.08))
        k.box("boards_timber", (cx + depth * 0.32, cy, z_base + 0.05), (0.08, length + 0.16, 0.08))
        for row in range(rows):
            lz = z_base + 0.12 + row * (r_log * 1.72)
            n_logs = max(4, int((length - 0.12) / (r_log * 2.05)) - (row % 2))
            span = (n_logs - 1) * (r_log * 2.02)
            for i in range(n_logs):
                ly = cy - span * 0.5 + i * (r_log * 2.02)
                jit = ((row * 11 + i * 5) % 5 - 2) * 0.015
                k.cyl(
                    "wood_firewood",
                    (cx - depth * 0.5 - jit, ly, lz),
                    (cx + depth * 0.5 + jit, ly, lz),
                    r_log,
                    r_log * 0.94,
                    seg=6,
                    smooth=False,
                )
        if snow_top:
            k.box(
                "snow_roof",
                (cx, cy, z_base + 0.12 + rows * (r_log * 1.72) + 0.02),
                (depth * 0.92, length - 0.06, 0.09),
            )


# ---------------------------------------------------------------------------------------------
# 3 Distinct Nordic / Alpine Winter Chalets
# ---------------------------------------------------------------------------------------------


def build_alpine_chalet_a() -> ArchKit:
    """Classic two-storey timber-and-stone alpine chalet (~9.6 m x 7.4 m, ridge ~8.4 m):
    dry-stacked stone ground floor, jettied warm timber upper storey, carved front timber
    balcony, steep 46-deg snow-laden roof with deep eaves, stone chimney, side-eave stacked
    firewood rack, and warm-amber emissive mullioned windows.
    """
    k = ArchKit("alpine_chalet_a")
    w, d = 9.2, 7.0

    # 1. Buried fieldstone foundation (-0.90 .. +0.35 m), ground floor masonry (0.35 .. 2.75 m)
    k.box("stone_alpine", (0.0, 0.0, -0.275), (w + 0.42, d + 0.42, 1.25))
    k.box("stone_alpine", (0.0, 0.0, 1.55), (w, d, 2.40))
    # Corner stone quoins
    for sx in (-1.0, 1.0):
        for sy in (-1.0, 1.0):
            k.box("stone_alpine", (sx * w * 0.5, sy * d * 0.5, 1.55), (0.36, 0.36, 2.42))

    # 2. Jettied upper timber storey (z = 2.75 .. 5.05 m) + gable attic
    uw, ud = w + 0.24, d + 0.44
    k.box("siding_chalet", (0.0, 0.0, 3.90), (uw, ud, 2.30))
    rise = (ud * 0.5) * math.tan(math.radians(46.0))
    k.prism_gable("siding_chalet", 0.0, 0.0, 5.05, uw, ud, rise, axis="X")

    # Heavy dark timber floor belt & cantilevered corbel beams under jetty
    k.box("boards_timber", (0.0, 0.0, 2.76), (uw + 0.14, ud + 0.14, 0.22))
    for i in range(7):
        bx = -w * 0.44 + w * 0.88 * (i / 6.0)
        for sy in (-1.0, 1.0):
            k.box("boards_timber", (bx, sy * (d * 0.5 + 0.15), 2.58), (0.16, 0.40, 0.22))
    # Corner timber log framing posts on upper storey
    for sx in (-1.0, 1.0):
        for sy in (-1.0, 1.0):
            k.box("boards_timber", (sx * uw * 0.5, sy * ud * 0.5, 3.90), (0.24, 0.24, 2.32))

    # 3. Carved Front Alpine Timber Balcony (-Y face, z = 2.78 m)
    bal_d = 1.20
    bal_w = uw - 0.60
    bal_yc = -ud * 0.5 - bal_d * 0.5
    k.box("boards_timber", (0.0, bal_yc, 2.78), (bal_w, bal_d, 0.16))
    # Cantilevered balcony support joists
    for bx in (-3.6, -1.8, 0.0, 1.8, 3.6):
        k.box("boards_timber", (bx, bal_yc + 0.10, 2.60), (0.15, bal_d + 0.35, 0.20))
    # Balcony railing & carved flat balusters + snow dusting on top rail
    rail_y = -ud * 0.5 - bal_d + 0.08
    k.box("boards_timber", (0.0, rail_y, 3.78), (bal_w, 0.12, 0.10))
    k.box("snow_roof", (0.0, rail_y, 3.86), (bal_w + 0.04, 0.14, 0.07))
    k.box("boards_timber", (0.0, rail_y, 2.98), (bal_w, 0.09, 0.08))
    for bx in (-bal_w * 0.48, -bal_w * 0.16, bal_w * 0.16, bal_w * 0.48):
        k.box("boards_timber", (bx, rail_y, 3.32), (0.13, 0.13, 0.96))
    n_bal = 22
    for i in range(n_bal + 1):
        bx = -bal_w * 0.46 + bal_w * 0.92 * (i / n_bal)
        k.box("siding_chalet", (bx, rail_y, 3.38), (0.11, 0.04, 0.72))
    # Side balcony rails
    for sx in (-1.0, 1.0):
        rx = sx * (bal_w * 0.5 - 0.06)
        k.box("boards_timber", (rx, bal_yc, 3.78), (0.10, bal_d, 0.10))
        k.box("snow_roof", (rx, bal_yc, 3.86), (0.12, bal_d, 0.07))

    # 4. Steep 46-deg Snow-Laden Pitched Roof with Deep Overhanging Eaves
    ridge_z = _add_snow_roof(
        k, 0.0, 0.0, 5.05, uw, ud, pitch_deg=46.0, over_x=0.90, over_y=1.05, snow_thick=0.34
    )

    # 5. Tall Alpine Fieldstone Chimney rising through roof slope
    _add_stone_chimney(k, x=w * 0.30, y=0.75, z_bot=4.40, z_top=ridge_z + 1.15, w=1.10, d=0.96)

    # 6. Stacked Firewood Rack tucked beneath the deep +X gable overhang
    _add_stacked_firewood(
        k, cx=w * 0.5 + 0.40, cy=-0.40, z_base=0.0, length=2.40, depth=0.58, rows=5, along_axis="Y"
    )

    # 7. Entrance Door & Warm-Amber Emissive Windows (front, back, and gable ends)
    _add_alpine_door(k, -1.60, -d * 0.5, 0.35, normal_y=-1.0)
    _add_emissive_window(k, 1.65, -d * 0.5, 1.65, "-Y", w=1.20, h=1.25, shutters=True)
    # Upper storey balcony windows
    for wx in (-2.70, 0.0, 2.70):
        _add_emissive_window(k, wx, -ud * 0.5, 3.95, "-Y", w=1.05, h=1.28, shutters=True)
    # Back (+Y) windows
    for wx in (-2.40, 2.40):
        _add_emissive_window(k, wx, d * 0.5, 1.65, "+Y", w=1.05, h=1.20, shutters=True)
        _add_emissive_window(k, wx, ud * 0.5, 3.95, "+Y", w=1.05, h=1.25, shutters=True)
    # Gable attic & side windows
    for sx, axis in ((-1.0, "-X"), (1.0, "+X")):
        _add_emissive_window(k, sx * uw * 0.5, 0.0, 6.25, axis, w=0.95, h=1.15, shutters=False)
        _add_emissive_window(k, sx * uw * 0.5, -1.10, 3.95, axis, w=0.95, h=1.20, shutters=True)

    return k


def build_alpine_chalet_b() -> ArchKit:
    """Grand Nordic mountain lodge chalet (~10.8 m x 8.2 m, ridge ~8.9 m):
    battered stone base, wrap-around covered timber porch with knee-braced posts, steep 52-deg
    snow-laden roof with two snow-capped dormers, exterior gable stone fireplace chimney breast,
    covered woodshed alcove packed with firewood, and glowing warm-amber windows.
    """
    k = ArchKit("alpine_chalet_b")
    w, d = 10.4, 7.6

    # 1. Buried stone foundation (-0.95 .. +0.42 m) + stone ground storey (0.42 .. 2.90 m)
    k.box("stone_alpine", (0.0, 0.0, -0.265), (w + 0.50, d + 0.50, 1.37))
    k.box("stone_alpine", (0.0, 0.0, 1.66), (w, d, 2.48))

    # 2. Timber upper floor (z = 2.90 .. 4.35 m) + steep 52-deg gable attic
    uw, ud = w + 0.16, d + 0.24
    k.box("siding_chalet", (0.0, 0.0, 3.625), (uw, ud, 1.45))
    pitch_deg = 50.0
    rise = (ud * 0.5) * math.tan(math.radians(pitch_deg))
    k.prism_gable("siding_chalet", 0.0, 0.0, 4.35, uw, ud, rise, axis="X")
    k.box("boards_timber", (0.0, 0.0, 2.92), (uw + 0.14, ud + 0.14, 0.22))

    # 3. Covered Front Timber Porch (-Y face, extending 1.85 m forward)
    porch_d = 1.85
    porch_yc = -d * 0.5 - porch_d * 0.5
    # Raised stone porch deck + timber steps
    k.box("stone_alpine", (0.0, porch_yc, -0.22), (w + 0.20, porch_d + 0.20, 1.24))
    k.box("boards_timber", (0.0, porch_yc, 0.44), (w + 0.06, porch_d + 0.06, 0.10))
    # Front stone steps
    k.box("stone_alpine", (0.0, -d * 0.5 - porch_d - 0.34, 0.20), (2.40, 0.56, 0.24))
    k.box("stone_alpine", (0.0, -d * 0.5 - porch_d - 0.72, 0.06), (2.50, 0.46, 0.16))

    # Heavy timber porch posts with diagonal knee braces & railing
    post_y = -d * 0.5 - porch_d + 0.16
    post_xs = (-4.80, -1.60, 1.60, 4.80)
    for px in post_xs:
        k.box("stone_alpine", (px, post_y, 0.62), (0.34, 0.34, 0.28))
        k.box("boards_timber", (px, post_y, 1.90), (0.20, 0.20, 2.35))
        # Knee braces
        for sdir in (-1.0, 1.0):
            if (px < -4.0 and sdir < 0) or (px > 4.0 and sdir > 0):
                continue
            k.beam(
                "boards_timber", (px, post_y, 2.55), (px + sdir * 0.52, post_y, 3.02), 0.11, 0.11
            )
    # Porch header beam + snow-laden lean-to porch roof
    k.box("boards_timber", (0.0, post_y, 3.06), (w + 0.30, 0.22, 0.22))
    k.box(
        "slate_roof",
        (0.0, porch_yc - 0.10, 3.45),
        (w + 0.85, porch_d + 0.65, 0.14),
        rot=(18.0, 0.0, 0.0),
    )
    k.box(
        "snow_roof",
        (0.0, porch_yc - 0.14, 3.66),
        (w + 0.96, porch_d + 0.72, 0.26),
        rot=(18.0, 0.0, 0.0),
    )

    # Porch timber railings (left & right of central entry stairs)
    for x0, x1 in ((-4.70, -1.70), (1.70, 4.70)):
        xc = 0.5 * (x0 + x1)
        rl = x1 - x0
        k.box("boards_timber", (xc, post_y, 1.32), (rl, 0.10, 0.09))
        k.box("snow_roof", (xc, post_y, 1.39), (rl, 0.12, 0.06))
        k.box("boards_timber", (xc, post_y, 0.66), (rl, 0.08, 0.07))
        for i in range(9):
            bx = x0 + rl * (i + 0.5) / 9.0
            k.box("siding_chalet", (bx, post_y, 0.99), (0.08, 0.04, 0.60))

    # 4. Steep 50-deg Snow-Laden Main Roof
    ridge_z = _add_snow_roof(
        k, 0.0, 0.0, 4.35, uw, ud, pitch_deg=pitch_deg, over_x=0.95, over_y=0.95, snow_thick=0.36
    )

    # 5. Two Snow-Capped Dormer Windows on the Front (-Y) Roof Slope
    for dx in (-2.55, 2.55):
        dw, dd, dh = 1.72, 1.45, 1.32
        dz = 5.05
        dy = -ud * 0.5 + 1.05
        k.box("siding_chalet", (dx, dy, dz + dh * 0.5), (dw, dd, dh))
        k.prism_gable("siding_chalet", dx, dy, dz + dh, dw, dd, 0.72, axis="Y")
        # Mini snow-laden pitched roof on dormer
        for sx in (-1.0, 1.0):
            k.box(
                "slate_roof",
                (dx + sx * 0.50, dy - 0.14, dz + dh + 0.38),
                (1.18, dd + 0.55, 0.12),
                rot=(0.0, sx * 38.0, 0.0),
            )
            k.box(
                "snow_roof",
                (dx + sx * 0.54, dy - 0.16, dz + dh + 0.56),
                (1.24, dd + 0.64, 0.22),
                rot=(0.0, sx * 38.0, 0.0),
            )
        _add_emissive_window(
            k, dx, dy - dd * 0.5, dz + dh * 0.52, "-Y", w=1.04, h=0.98, shutters=False
        )

    # 6. Monumental Exterior Stone Fireplace Chimney Breast on -X Gable End
    chim_x = -w * 0.5 - 0.48
    k.tapered_box("stone_alpine", chim_x, 0.0, -0.80, 4.60, 1.30, 2.15, 1.15, 1.55)
    _add_stone_chimney(k, x=chim_x + 0.05, y=0.0, z_bot=4.55, z_top=ridge_z + 1.05, w=1.10, d=1.20)

    # 7. Covered Woodshed Alcove packed with Stacked Firewood on +X Side
    ws_x = w * 0.5 + 0.58
    k.box("boards_timber", (ws_x + 0.38, -1.65, 1.15), (0.14, 0.14, 2.30))
    k.box("boards_timber", (ws_x + 0.38, 1.65, 1.15), (0.14, 0.14, 2.30))
    k.box("slate_roof", (ws_x, 0.0, 2.40), (1.35, 3.60, 0.12), rot=(0.0, 20.0, 0.0))
    k.box("snow_roof", (ws_x + 0.04, 0.0, 2.58), (1.42, 3.70, 0.22), rot=(0.0, 20.0, 0.0))
    _add_stacked_firewood(
        k,
        cx=ws_x - 0.06,
        cy=0.0,
        z_base=0.0,
        length=2.90,
        depth=0.68,
        rows=6,
        along_axis="Y",
        snow_top=False,
    )

    # 8. Entrance Door & Warm-Amber Emissive Windows
    _add_alpine_door(k, 0.0, -d * 0.5, 0.42, normal_y=-1.0)
    for wx in (-3.10, 3.10):
        _add_emissive_window(k, wx, -d * 0.5, 1.75, "-Y", w=1.25, h=1.30, shutters=True)
    # Back (+Y) windows
    for wx in (-3.0, 0.0, 3.0):
        _add_emissive_window(k, wx, d * 0.5, 1.75, "+Y", w=1.15, h=1.25, shutters=True)
    # Grand +X gable upper windows
    _add_emissive_window(k, uw * 0.5, -1.15, 5.45, "+X", w=1.05, h=1.35, shutters=False)
    _add_emissive_window(k, uw * 0.5, 1.15, 5.45, "+X", w=1.05, h=1.35, shutters=False)
    _add_emissive_window(k, uw * 0.5, 0.0, 7.15, "+X", w=0.95, h=1.05, shutters=False)

    return k


def build_alpine_chalet_c() -> ArchKit:
    """Cozy single-storey alpine woodcutter cottage (~7.4 m x 5.8 m, ridge ~6.2 m):
    dry-stone plinth, warm timber plank walls with dark corner posts, steep 48-deg snow-laden
    roof with deep eaves, stone corner chimney, side-eave firewood pile, and shuttered
    warm-amber emissive windows.
    """
    k = ArchKit("alpine_chalet_c")
    w, d = 7.2, 5.6

    # 1. Buried fieldstone foundation (-0.85 .. +0.85 m)
    k.box("stone_alpine", (0.0, 0.0, 0.0), (w + 0.34, d + 0.34, 1.70))
    # Timber cabin walls (z = 0.85 .. 3.05 m) + steep 48-deg gable ends
    k.box("siding_chalet", (0.0, 0.0, 1.95), (w, d, 2.20))
    pitch_deg = 48.0
    rise = (d * 0.5) * math.tan(math.radians(pitch_deg))
    k.prism_gable("siding_chalet", 0.0, 0.0, 3.05, w, d, rise, axis="X")

    # Heavy dark corner timber framing & horizontal log sill
    k.box("boards_timber", (0.0, 0.0, 0.88), (w + 0.16, d + 0.16, 0.18))
    for sx in (-1.0, 1.0):
        for sy in (-1.0, 1.0):
            k.box("boards_timber", (sx * w * 0.5, sy * d * 0.5, 1.95), (0.24, 0.24, 2.24))

    # 2. Steep 48-deg Snow-Laden Pitched Roof with Deep Overhanging Eaves
    ridge_z = _add_snow_roof(
        k, 0.0, 0.0, 3.05, w, d, pitch_deg=pitch_deg, over_x=0.85, over_y=0.90, snow_thick=0.34
    )

    # 3. Covered Front Entry Stoop with Snow-Capped Gable Canopy
    k.box("stone_alpine", (-1.10, -d * 0.5 - 0.65, 0.08), (2.20, 1.30, 0.70))
    for sx in (-0.88, 0.88):
        k.box("boards_timber", (-1.10 + sx, -d * 0.5 - 1.12, 1.55), (0.15, 0.15, 2.24))
    for sx in (-1.0, 1.0):
        k.box(
            "slate_roof",
            (-1.10 + sx * 0.58, -d * 0.5 - 0.65, 2.95),
            (1.36, 1.60, 0.12),
            rot=(0.0, sx * 34.0, 0.0),
        )
        k.box(
            "snow_roof",
            (-1.10 + sx * 0.62, -d * 0.5 - 0.68, 3.12),
            (1.42, 1.68, 0.20),
            rot=(0.0, sx * 34.0, 0.0),
        )

    # 4. Corner Stone Chimney rising cleanly above the snowy roof
    _add_stone_chimney(k, x=-w * 0.30, y=d * 0.22, z_bot=2.80, z_top=ridge_z + 1.05, w=0.96, d=0.88)

    # 5. Stacked Firewood Pile tucked under the deep +X eave
    _add_stacked_firewood(
        k, cx=w * 0.5 + 0.38, cy=0.10, z_base=0.0, length=2.20, depth=0.56, rows=5, along_axis="Y"
    )

    # 6. Entrance Door & Warm-Amber Emissive Windows
    _add_alpine_door(k, -1.10, -d * 0.5, 0.35, normal_y=-1.0)
    _add_emissive_window(k, 1.65, -d * 0.5, 1.92, "-Y", w=1.18, h=1.18, shutters=True)
    # Back (+Y) windows
    for wx in (-1.65, 1.65):
        _add_emissive_window(k, wx, d * 0.5, 1.92, "+Y", w=1.02, h=1.15, shutters=True)
    # Gable attic & side windows
    for sx, axis in ((-1.0, "-X"), (1.0, "+X")):
        _add_emissive_window(k, sx * w * 0.5, 0.0, 4.18, axis, w=0.88, h=1.02, shutters=False)
    _add_emissive_window(k, -w * 0.5, -0.45, 1.92, "-X", w=1.00, h=1.15, shutters=True)

    return k


BUILDERS = {
    "alpine_chalet_a": build_alpine_chalet_a,
    "alpine_chalet_b": build_alpine_chalet_b,
    "alpine_chalet_c": build_alpine_chalet_c,
}


def main():
    ap = argparse.ArgumentParser(description="Build Nordic / Alpine Winter Chalets glTF PBR kit")
    ap.add_argument("--out", default="assets/alpine_chalet_kit")
    ap.add_argument("--cache-out", default="")
    ap.add_argument("--tex-size", type=int, default=256)
    ap.add_argument("--render", action="store_true")
    args = ap.parse_args()

    os.makedirs(args.out, exist_ok=True)
    tex_dir = os.path.join(args.out, "textures")
    mat_cache = {}
    built: dict[str, ArchKit] = {}

    for name, fn in BUILDERS.items():
        kit = fn()
        out_path = os.path.join(args.out, f"feat_{name}.gltf")
        kit.write_gltf(
            out_path,
            tex_size=args.tex_size,
            export_textures_dir=tex_dir,
            mat_cache=mat_cache,
        )
        verts, tris, bb = kit.stats()
        print(
            f"alpine_chalet_kit: {name:20s} {verts:6d}v {tris:6d}t "
            f"X=[{bb[0]:.2f},{bb[1]:.2f}] Y=[{bb[2]:.2f},{bb[3]:.2f}] Z=[{bb[4]:.2f},{bb[5]:.2f}] "
            f"-> {out_path}",
            flush=True,
        )
        built[name] = kit
        if args.cache_out:
            os.makedirs(args.cache_out, exist_ok=True)
            shutil.copy2(out_path, os.path.join(args.cache_out, f"feat_{name}.gltf"))

    if args.render:
        # Render both winter daylight and alpine dusk (showcasing warm-amber emissive windows!)
        views = [
            render_kit_preview(
                built["alpine_chalet_a"],
                mat_cache,
                cam_pos=(14.5, -16.0, 7.2),
                target=(0.0, 0.0, 4.2),
                sky_top=(0.10, 0.15, 0.28),
                sky_bot=(0.30, 0.34, 0.48),
                ground_col=(0.76, 0.80, 0.88),
                dusk=True,
                label="Alpine Chalet A - Dusk Glow (2-storey + balcony + firewood)",
            ),
            render_kit_preview(
                built["alpine_chalet_b"],
                mat_cache,
                cam_pos=(-16.0, -17.0, 7.6),
                target=(0.0, 0.0, 4.4),
                sky_top=(0.10, 0.15, 0.28),
                sky_bot=(0.30, 0.34, 0.48),
                ground_col=(0.76, 0.80, 0.88),
                dusk=True,
                label="Alpine Chalet B - Dusk Glow (Lodge + dormers + porch + chimney)",
            ),
            render_kit_preview(
                built["alpine_chalet_c"],
                mat_cache,
                cam_pos=(12.0, -13.0, 5.4),
                target=(0.0, 0.0, 3.2),
                sky_top=(0.10, 0.15, 0.28),
                sky_bot=(0.30, 0.34, 0.48),
                ground_col=(0.76, 0.80, 0.88),
                dusk=True,
                label="Alpine Chalet C - Dusk Glow (Woodcutter cottage + firewood)",
            ),
            render_kit_preview(
                built["alpine_chalet_b"],
                mat_cache,
                cam_pos=(16.5, -15.5, 7.2),
                target=(0.0, 0.0, 4.2),
                sky_top=(0.34, 0.52, 0.78),
                sky_bot=(0.78, 0.84, 0.92),
                ground_col=(0.82, 0.85, 0.90),
                dusk=False,
                label="Alpine Chalet B - Daylight + Woodshed Firewood View",
            ),
        ]
        sheet = stitch_grid(views, cols=2)
        prev_path = os.path.join(args.out, "alpine_chalet_kit_preview.png")
        sheet.save(prev_path)
        print(f"Rendered preview: {prev_path}", flush=True)


if __name__ == "__main__":
    main()
