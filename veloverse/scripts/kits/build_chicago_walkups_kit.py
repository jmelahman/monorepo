"""Builds the Chicago Outer-Ring Brick Walk-Ups & Rooftop Props Kit as clean, game-ready
self-contained glTF 2.0 meshes with embedded procedural PBR maps (BaseColor, Normal,
MetallicRoughness, Emissive), real-world metres, and UE5-ready pivots at ground center (Z = 0).

Assets generated:
  Brick Walk-Ups (3-5 storeys, 8 m & 15 m wide):
    1. feat_chicago_walkup_8m_3f.gltf   — 8 m x 12 m, 3-storey red-brick walk-up with shopfront,
                                          green awning, limestone trim, cornice, steel fire escape,
                                          and flat roof with stair bulkhead & HVAC plant.
    2. feat_chicago_walkup_15m_4f.gltf  — 15 m x 13.5 m, 4-storey buff-brick walk-up with twin
                                          shopfronts, burgundy awnings, limestone belt courses,
                                          steel fire escape, and rooftop mechanical plant.
    3. feat_chicago_walkup_15m_5f.gltf  — 15 m x 14 m, 5-storey red-brick corner walk-up with
                                          triple shopfronts, ornate dentil cornice, dual steel fire
                                          escapes, and rooftop stair penthouse & HVAC plant.
  Standalone Rooftop Props (pivot at Z = 0 roof-deck contact):
    4. feat_rooftop_water_tower.gltf    — Iconic timber-stave water tower on braced steel trestle.
    5. feat_rooftop_hvac_cluster.gltf   — Galvanized HVAC air-handler, fans, ductwork & condenser.
    6. feat_rooftop_billboard.gltf      — 10 m structural steel rooftop billboard frame + catwalk.

Run:
    uv run --offline -q --no-project --with numpy --with pillow python -I \
        scripts/kits/build_chicago_walkups_kit.py --out assets/chicago_walkups_kit --render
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
# Shared Architectural Sub-Assemblies for Chicago Walk-Ups
# ---------------------------------------------------------------------------------------------


def _add_walkup_window(
    k: ArchKit,
    x: float,
    y: float,
    z: float,
    normal_y: float = -1.0,
    w: float = 1.15,
    h: float = 1.75,
    lit: bool = False,
):
    """Recessed sash window with a Bedford limestone sill, keystoned lintel and dark mullions."""
    s = 1.0 if normal_y > 0 else -1.0
    glass_mat = "warm_glass_emissive" if lit else "glass_curtain"
    # Recessed glass pane
    k.box(glass_mat, (x, y + s * 0.015, z), (w - 0.14, 0.04, h - 0.14))
    # Dark iron/wood outer frame & double-hung meeting rail
    ft = 0.075
    k.box("steel_iron_railing", (x, y + s * 0.045, z + h * 0.5 - ft * 0.5), (w, 0.10, ft))
    k.box("steel_iron_railing", (x, y + s * 0.045, z - h * 0.5 + ft * 0.5), (w, 0.10, ft))
    for sx in (-1.0, 1.0):
        k.box(
            "steel_iron_railing", (x + sx * (w * 0.5 - ft * 0.5), y + s * 0.045, z), (ft, 0.10, h)
        )
    k.box("steel_iron_railing", (x, y + s * 0.05, z + 0.05), (w - 0.14, 0.04, 0.055))
    k.box("steel_iron_railing", (x, y + s * 0.05, z), (0.04, 0.04, h - 0.14))
    # Projecting Bedford limestone sill & heavy stone lintel with central keystone
    k.box("limestone_trim", (x, y + s * 0.10, z - h * 0.5 - 0.07), (w + 0.24, 0.22, 0.14))
    k.box("limestone_trim", (x, y + s * 0.08, z + h * 0.5 + 0.10), (w + 0.28, 0.18, 0.20))
    k.box("limestone_trim", (x, y + s * 0.11, z + h * 0.5 + 0.13), (0.24, 0.20, 0.28))


def _add_shopfront_bay(
    k: ArchKit,
    cx: float,
    y_front: float,
    bay_w: float,
    ground_h: float,
    awning_mat: str = "awning_fabric_green",
):
    """Ground-floor commercial storefront with cast-iron pilasters, glazed display windows,
    recessed entry door, transom, and sloped striped canvas awning with iron support arms.
    """
    # Low stone/concrete bulkhead under display glass
    k.box("limestone_trim", (cx, y_front - 0.04, 0.34), (bay_w - 0.12, 0.14, 0.68))
    # Cast-iron side pilasters & storefront cornice transom bar
    for sx in (-1.0, 1.0):
        k.box(
            "steel_iron_railing",
            (cx + sx * (bay_w * 0.5 - 0.09), y_front - 0.06, ground_h * 0.5),
            (0.18, 0.18, ground_h),
        )
    k.box("steel_iron_railing", (cx, y_front - 0.06, ground_h - 0.22), (bay_w, 0.20, 0.22))
    k.box("limestone_trim", (cx, y_front - 0.10, ground_h + 0.06), (bay_w + 0.20, 0.26, 0.20))

    # Recessed commercial display glass & warm shop interior glow
    k.box(
        "glass_curtain",
        (cx, y_front + 0.06, 0.68 + (ground_h - 1.00) * 0.5),
        (bay_w - 0.36, 0.06, ground_h - 1.00),
    )
    # Subtle warm shop interior strip behind glass
    k.box("warm_glass_emissive", (cx, y_front + 0.10, 1.55), (bay_w - 0.70, 0.04, 1.35))
    # Vertical storefront mullions framing central glass door
    for mx in (-0.52, 0.52):
        k.box(
            "steel_iron_railing",
            (cx + mx, y_front - 0.01, ground_h * 0.48),
            (0.07, 0.10, ground_h - 0.30),
        )
    # Transom horizontal bar above shop door
    k.box("steel_iron_railing", (cx, y_front - 0.01, 2.55), (bay_w - 0.36, 0.08, 0.08))

    # Sloped striped canvas awning projecting 1.35 m over the sidewalk
    aw_w = bay_w - 0.24
    aw_proj = 1.35
    aw_z_hi = ground_h - 0.35
    aw_z_lo = aw_z_hi - 0.68
    aw_zc = 0.5 * (aw_z_hi + aw_z_lo)
    aw_yc = y_front - aw_proj * 0.5
    slope_len = math.hypot(aw_proj, aw_z_hi - aw_z_lo)
    pitch_deg = math.degrees(math.atan2(aw_z_hi - aw_z_lo, aw_proj))
    k.box(awning_mat, (cx, aw_yc, aw_zc), (aw_w, slope_len, 0.06), rot=(pitch_deg, 0.0, 0.0))
    # Vertical valance skirt along front edge of awning
    k.box(awning_mat, (cx, y_front - aw_proj, aw_z_lo - 0.14), (aw_w, 0.05, 0.28))
    # Side triangular canvas gussets (approximated cleanly with thin angled side skirts)
    for sx in (-1.0, 1.0):
        ax = cx + sx * (aw_w * 0.5 - 0.025)
        k.beam(
            "steel_iron_railing",
            (ax, y_front, aw_z_lo - 0.12),
            (ax, y_front - aw_proj, aw_z_lo),
            0.04,
            0.04,
        )
        k.beam(
            "steel_iron_railing",
            (ax, y_front, aw_z_hi),
            (ax, y_front - aw_proj, aw_z_lo),
            0.04,
            0.04,
        )


def _add_fire_escape(
    k: ArchKit, cx: float, y_front: float, floor_zs: list[float], bal_w: float = 3.2
):
    """Multi-storey Chicago black steel fire escape: cantilevered balconies, railings,
    diagonal stair flights connecting storeys, and a vertical drop ladder at the bottom.
    """
    proj = 1.12
    bal_yc = y_front - proj * 0.5
    rail_h = 1.02

    for idx, fz in enumerate(floor_zs):
        # Cantilevered iron grating balcony deck + diagonal wall support brackets
        k.box("steel_iron_railing", (cx, bal_yc, fz), (bal_w, proj, 0.08))
        for bx in (-bal_w * 0.42, 0.0, bal_w * 0.42):
            k.beam(
                "steel_iron_railing",
                (cx + bx, y_front, fz - 0.65),
                (cx + bx, y_front - proj * 0.92, fz - 0.03),
                0.05,
                0.05,
            )

        # Front & side safety railings with vertical iron pickets
        ry = y_front - proj + 0.03
        k.box("steel_iron_railing", (cx, ry, fz + rail_h), (bal_w, 0.045, 0.045))
        k.box("steel_iron_railing", (cx, ry, fz + rail_h * 0.5), (bal_w, 0.03, 0.03))
        n_bars = max(8, int(bal_w / 0.18))
        for i in range(n_bars + 1):
            px = cx - bal_w * 0.5 + bal_w * (i / n_bars)
            k.box("steel_iron_railing", (px, ry, fz + rail_h * 0.5), (0.022, 0.022, rail_h))
        for sx in (-1.0, 1.0):
            rx = cx + sx * (bal_w * 0.5 - 0.02)
            k.box("steel_iron_railing", (rx, bal_yc, fz + rail_h), (0.045, proj, 0.045))
            for sy_i in range(1, 5):
                py = y_front - proj * (sy_i / 5.0)
                k.box("steel_iron_railing", (rx, py, fz + rail_h * 0.5), (0.022, 0.022, rail_h))

        # Diagonal steel stair flight ascending to the next floor
        if idx + 1 < len(floor_zs):
            z_next = floor_zs[idx + 1]
            # Alternate stair direction each storey for classic zig-zag fire escape silhouette
            dir_s = 1.0 if idx % 2 == 0 else -1.0
            x_bot = cx - dir_s * (bal_w * 0.36)
            x_top = cx + dir_s * (bal_w * 0.36)
            sy_stair = y_front - proj * 0.55
            for dy_s in (-0.24, 0.24):
                # Twin steel stringers + handrail
                k.beam(
                    "steel_iron_railing",
                    (x_bot, sy_stair + dy_s, fz + 0.04),
                    (x_top, sy_stair + dy_s, z_next),
                    0.045,
                    0.10,
                )
                k.beam(
                    "steel_iron_railing",
                    (x_bot, sy_stair + dy_s, fz + 0.90),
                    (x_top, sy_stair + dy_s, z_next + 0.90),
                    0.032,
                    0.032,
                )
            # Individual stair treads
            n_treads = 10
            for t_i in range(1, n_treads):
                t = t_i / n_treads
                tx = x_bot + (x_top - x_bot) * t
                tz = fz + (z_next - fz) * t
                k.box("steel_iron_railing", (tx, sy_stair, tz), (0.18, 0.50, 0.03))

    # Counterbalanced drop ladder hanging from the lowest balcony
    z0 = floor_zs[0]
    lx = cx + bal_w * 0.34
    ly = y_front - proj - 0.04
    for dx_l in (-0.18, 0.18):
        k.box("steel_iron_railing", (lx + dx_l, ly, z0 - 0.55), (0.032, 0.032, 2.30))
    for r_i in range(8):
        rz = z0 - 1.55 + r_i * 0.28
        k.box("steel_iron_railing", (lx, ly, rz), (0.36, 0.025, 0.025))


def _add_ornate_cornice(k: ArchKit, w: float, d: float, z_top: float):
    """Bracketed overhanging limestone/terracotta cornice crowning the front & side facades."""
    # Parapet coping around all 4 roof edges
    par_h = 0.85
    t_par = 0.34
    k.box(
        "limestone_trim",
        (0.0, -d * 0.5 + t_par * 0.5, z_top + par_h + 0.07),
        (w + 0.16, t_par + 0.12, 0.14),
    )
    k.box(
        "limestone_trim",
        (0.0, d * 0.5 - t_par * 0.5, z_top + par_h + 0.07),
        (w + 0.16, t_par + 0.12, 0.14),
    )
    for sx in (-1.0, 1.0):
        k.box(
            "limestone_trim",
            (sx * (w * 0.5 - t_par * 0.5), 0.0, z_top + par_h + 0.07),
            (t_par + 0.12, d + 0.16, 0.14),
        )

    # Deep overhanging stepped cornice crown on the front (-Y) facade
    k.box("limestone_trim", (0.0, -d * 0.5 - 0.16, z_top - 0.24), (w + 0.26, 0.38, 0.18))
    k.box("limestone_trim", (0.0, -d * 0.5 - 0.30, z_top - 0.04), (w + 0.52, 0.62, 0.24))
    # Dentil / corbel brackets underneath the cornice overhang
    n_brackets = max(6, int(w / 0.85))
    for i in range(n_brackets + 1):
        bx = -w * 0.48 + w * 0.96 * (i / n_brackets)
        k.box("limestone_trim", (bx, -d * 0.5 - 0.22, z_top - 0.36), (0.14, 0.34, 0.34))


def _add_rooftop_plant_inline(k: ArchKit, w: float, d: float, z_roof: float, large: bool = False):
    """Adds a flat tar roof, stair bulkhead penthouse, brick chimney and rooftop HVAC plant."""
    # Flat tar-and-gravel roof deck recessed inside the parapet walls
    k.box("tar_roof", (0.0, 0.0, z_roof - 0.06), (w - 0.66, d - 0.66, 0.12))

    # Brick stair-access bulkhead near the back of the roof
    bh_x = -w * 0.24
    bh_y = d * 0.22
    k.box("brick_weathered", (bh_x, bh_y, z_roof + 1.25), (2.6, 3.2, 2.50))
    k.box("limestone_trim", (bh_x, bh_y, z_roof + 2.56), (2.8, 3.4, 0.14))
    k.box("steel_iron_railing", (bh_x, bh_y - 1.62, z_roof + 1.05), (0.95, 0.06, 2.10))

    # Brick flue chimney stack
    k.box("brick_weathered", (w * 0.34, d * 0.30, z_roof + 1.10), (0.85, 0.85, 2.20))
    k.box("limestone_trim", (w * 0.34, d * 0.30, z_roof + 2.24), (0.98, 0.98, 0.12))

    # Rooftop HVAC air-handling unit(s) + exhaust ducts
    hvac_positions = [(w * 0.16, -d * 0.08)]
    if large:
        hvac_positions.append((-w * 0.18, -d * 0.14))
    for hx, hy in hvac_positions:
        k.box("steel_iron_railing", (hx, hy, z_roof + 0.08), (2.10, 1.40, 0.16))
        k.box("metal_hvac", (hx, hy, z_roof + 0.72), (1.95, 1.25, 1.12))
        # Top fan shroud
        k.cyl(
            "metal_hvac",
            (hx - 0.35, hy, z_roof + 1.28),
            (hx - 0.35, hy, z_roof + 1.48),
            0.38,
            0.36,
            seg=10,
        )
        k.cyl(
            "steel_iron_railing",
            (hx - 0.35, hy, z_roof + 1.46),
            (hx - 0.35, hy, z_roof + 1.49),
            0.32,
            0.32,
            seg=10,
        )
        # Galvanized duct elbow
        k.box("metal_hvac", (hx + 1.18, hy, z_roof + 0.65), (0.55, 0.45, 0.42))
        k.box("metal_hvac", (hx + 1.32, hy, z_roof + 0.30), (0.36, 0.42, 0.60))

    # Roof vent pipes
    for vx, vy in ((w * 0.30, -d * 0.25), (-w * 0.34, -d * 0.02)):
        k.cyl("steel_iron_railing", (vx, vy, z_roof), (vx, vy, z_roof + 0.75), 0.07, 0.07, seg=8)


def _build_walkup(
    name: str,
    w: float,
    d: float,
    storeys: int,
    brick_mat: str,
    awning_mats: list[str],
    dual_fire_escape: bool = False,
) -> ArchKit:
    k = ArchKit(name)
    ground_h = 3.80
    floor_h = 3.25
    roof_z = ground_h + (storeys - 1) * floor_h
    par_h = 0.85

    # Buried foundation plinth (-0.80 .. +0.10 m)
    k.box("concrete_abutment", (0.0, 0.0, -0.35), (w + 0.24, d + 0.24, 0.90))

    # Main brick masonry volume (z = 0.0 .. roof_z) + parapet walls around flat roof
    k.box(brick_mat, (0.0, 0.0, roof_z * 0.5), (w, d, roof_z))
    t_par = 0.34
    k.box(brick_mat, (0.0, -d * 0.5 + t_par * 0.5, roof_z + par_h * 0.5), (w, t_par, par_h))
    k.box(brick_mat, (0.0, d * 0.5 - t_par * 0.5, roof_z + par_h * 0.5), (w, t_par, par_h))
    for sx in (-1.0, 1.0):
        k.box(
            brick_mat,
            (sx * (w * 0.5 - t_par * 0.5), 0.0, roof_z + par_h * 0.5),
            (t_par, d - t_par * 2.0, par_h),
        )

    # Limestone ground-floor belt course & corner quoins
    k.box("limestone_trim", (0.0, 0.0, ground_h + 0.06), (w + 0.14, d + 0.14, 0.20))
    for sx in (-1.0, 1.0):
        for z_q in [ground_h + 0.55 + i * 0.90 for i in range(int((roof_z - ground_h) / 0.90))]:
            k.box(
                "limestone_trim", (sx * (w * 0.5 - 0.02), -d * 0.5 - 0.02, z_q), (0.36, 0.16, 0.42)
            )

    # Ground-floor commercial shopfronts with awnings
    n_shops = len(awning_mats)
    if n_shops == 1:
        _add_shopfront_bay(
            k, -0.95, -d * 0.5, bay_w=5.2, ground_h=ground_h, awning_mat=awning_mats[0]
        )
        # Residential stair entry door beside shopfront
        k.box("limestone_trim", (2.75, -d * 0.5 - 0.06, 1.45), (1.45, 0.18, 2.90))
        k.box("boards_timber", (2.75, -d * 0.5 + 0.02, 1.25), (1.05, 0.08, 2.50))
        k.box("warm_glass_emissive", (2.75, -d * 0.5 + 0.01, 2.10), (0.72, 0.05, 0.50))
    elif n_shops == 2:
        _add_shopfront_bay(
            k, -4.35, -d * 0.5, bay_w=5.5, ground_h=ground_h, awning_mat=awning_mats[0]
        )
        _add_shopfront_bay(
            k, 4.35, -d * 0.5, bay_w=5.5, ground_h=ground_h, awning_mat=awning_mats[1]
        )
        # Central limestone residential apartment vestibule
        k.box("limestone_trim", (0.0, -d * 0.5 - 0.08, 1.85), (2.50, 0.22, 3.70))
        k.box("boards_timber", (0.0, -d * 0.5 + 0.04, 1.35), (1.40, 0.08, 2.70))
        k.box("warm_glass_emissive", (0.0, -d * 0.5 + 0.02, 2.85), (1.40, 0.05, 0.55))
    else:
        for i, amat in enumerate(awning_mats):
            bx = -4.8 + i * 4.8
            _add_shopfront_bay(k, bx, -d * 0.5, bay_w=4.3, ground_h=ground_h, awning_mat=amat)

    # Upper-storey windows across front (-Y) and back (+Y)
    n_win_cols = 3 if w < 10.0 else 5
    win_xs = [-w * 0.36 + (w * 0.72) * (i / (n_win_cols - 1)) for i in range(n_win_cols)]
    floor_zs = [ground_h + fl * floor_h for fl in range(storeys - 1)]
    for fl_idx, fz in enumerate(floor_zs):
        wz = fz + 1.55
        for c_idx, wx in enumerate(win_xs):
            lit = (fl_idx + c_idx) % 3 == 1
            _add_walkup_window(k, wx, -d * 0.5, wz, normal_y=-1.0, w=1.18, h=1.82, lit=lit)
            _add_walkup_window(k, wx, d * 0.5, wz, normal_y=1.0, w=1.10, h=1.70, lit=not lit)

    # Bracketed limestone cornice
    _add_ornate_cornice(k, w, d, roof_z)

    # Front steel fire escape (spanning floors 2..N)
    fe_cx = 0.0 if w < 10.0 else -w * 0.18
    fe_w = 3.1 if w < 10.0 else 3.8
    _add_fire_escape(k, fe_cx, -d * 0.5, floor_zs, bal_w=fe_w)
    if dual_fire_escape:
        _add_fire_escape(k, w * 0.24, -d * 0.5, floor_zs, bal_w=3.2)

    # Flat roof with stair bulkhead, chimney & HVAC plant
    _add_rooftop_plant_inline(k, w, d, roof_z, large=(w >= 12.0))
    return k


def build_chicago_walkup_8m_3f() -> ArchKit:
    return _build_walkup(
        "chicago_walkup_8m_3f",
        w=8.0,
        d=12.0,
        storeys=3,
        brick_mat="brick_weathered",
        awning_mats=["awning_fabric_green"],
    )


def build_chicago_walkup_15m_4f() -> ArchKit:
    return _build_walkup(
        "chicago_walkup_15m_4f",
        w=15.0,
        d=13.5,
        storeys=4,
        brick_mat="brick_buff",
        awning_mats=["awning_fabric_burgundy", "awning_fabric_burgundy"],
    )


def build_chicago_walkup_15m_5f() -> ArchKit:
    return _build_walkup(
        "chicago_walkup_15m_5f",
        w=15.0,
        d=14.0,
        storeys=5,
        brick_mat="brick_weathered",
        awning_mats=["awning_fabric_green", "awning_fabric_burgundy", "awning_fabric_green"],
        dual_fire_escape=True,
    )


# ---------------------------------------------------------------------------------------------
# Standalone Rooftop Props (pivot at Z = 0 roof-deck contact)
# ---------------------------------------------------------------------------------------------


def build_rooftop_water_tower() -> ArchKit:
    """Iconic Chicago/NYC timber-stave rooftop water tower on a 4-legged braced steel trestle
    stand (~3.8 m wide x 9.2 m tall, pivot at Z = 0).
    """
    k = ArchKit("rooftop_water_tower")
    leg_bot = 1.65
    leg_top = 1.28
    deck_z = 4.30

    # 4 concrete/steel base pads & slightly battered structural steel trestle legs
    corners_bot = [
        (-leg_bot, -leg_bot),
        (leg_bot, -leg_bot),
        (leg_bot, leg_bot),
        (-leg_bot, leg_bot),
    ]
    corners_top = [
        (-leg_top, -leg_top),
        (leg_top, -leg_top),
        (leg_top, leg_top),
        (-leg_top, leg_top),
    ]
    for (bx, by), (tx, ty) in zip(corners_bot, corners_top, strict=True):
        k.box("concrete_abutment", (bx, by, 0.14), (0.48, 0.48, 0.28))
        k.beam("steel_riveted", (bx, by, 0.28), (tx, ty, deck_z), 0.16, 0.16)

    # Horizontal steel girts & diagonal X-bracing on all 4 trestle faces (2 tiers)
    mid_z = 2.25
    t_mid = (mid_z - 0.28) / (deck_z - 0.28)
    corners_mid = [
        (bx + (tx - bx) * t_mid, by + (ty - by) * t_mid)
        for (bx, by), (tx, ty) in zip(corners_bot, corners_top, strict=True)
    ]
    for i in range(4):
        j = (i + 1) % 4
        # Mid & top horizontal struts
        k.beam("steel_riveted", (*corners_mid[i], mid_z), (*corners_mid[j], mid_z), 0.10, 0.12)
        k.beam(
            "steel_riveted",
            (*corners_top[i], deck_z - 0.12),
            (*corners_top[j], deck_z - 0.12),
            0.12,
            0.16,
        )
        # Lower tier X-braces
        k.beam("steel_riveted", (*corners_bot[i], 0.38), (*corners_mid[j], mid_z), 0.06, 0.06)
        k.beam("steel_riveted", (*corners_bot[j], 0.38), (*corners_mid[i], mid_z), 0.06, 0.06)
        # Upper tier X-braces
        k.beam(
            "steel_riveted", (*corners_mid[i], mid_z), (*corners_top[j], deck_z - 0.15), 0.06, 0.06
        )
        k.beam(
            "steel_riveted", (*corners_mid[j], mid_z), (*corners_top[i], deck_z - 0.15), 0.06, 0.06
        )

    # Steel support grillage & timber catwalk deck (z = 4.30 m)
    for dy in (-1.10, -0.55, 0.0, 0.55, 1.10):
        k.box("steel_riveted", (0.0, dy, deck_z), (3.65, 0.12, 0.20))
    k.cyl(
        "boards_timber",
        (0.0, 0.0, deck_z + 0.10),
        (0.0, 0.0, deck_z + 0.22),
        2.10,
        2.10,
        seg=16,
        smooth=False,
    )

    # Central insulated riser pipe descending to Z = 0
    k.cyl("steel_riveted", (0.0, 0.0, 0.0), (0.0, 0.0, deck_z + 0.15), 0.24, 0.24, seg=10)

    # Vertical-stave cedar barrel tank (z = 4.52 .. 7.82 m, radius 1.62 m)
    tank_z0 = deck_z + 0.22
    tank_z1 = tank_z0 + 3.30
    k.cyl(
        "cedar_water_tower",
        (0.0, 0.0, tank_z0),
        (0.0, 0.0, tank_z1),
        1.62,
        1.58,
        seg=20,
        smooth=True,
    )

    # 8 black iron hoops cinching the cedar staves, closer near the bottom (water pressure)
    hoop_fracs = (0.06, 0.14, 0.24, 0.35, 0.48, 0.62, 0.78, 0.93)
    for f in hoop_fracs:
        hz = tank_z0 + (tank_z1 - tank_z0) * f
        hr = 1.62 - 0.04 * f + 0.025
        k.cyl(
            "steel_iron_railing",
            (0.0, 0.0, hz - 0.022),
            (0.0, 0.0, hz + 0.022),
            hr,
            hr,
            seg=20,
            cap=False,
        )

    # Conical shingled roof + copper finial spire (z = 7.82 .. 9.35 m)
    k.cyl(
        "slate_roof",
        (0.0, 0.0, tank_z1 - 0.04),
        (0.0, 0.0, tank_z1 + 1.38),
        1.88,
        0.06,
        seg=20,
        smooth=False,
    )
    k.cyl(
        "steel_iron_railing",
        (0.0, 0.0, tank_z1 + 1.35),
        (0.0, 0.0, tank_z1 + 1.72),
        0.04,
        0.012,
        seg=8,
    )

    # Steel access ladder running up the -Y side to the tank rim
    ly = -1.78
    for dx_l in (-0.20, 0.20):
        k.box("steel_iron_railing", (dx_l, ly, tank_z1 * 0.5), (0.035, 0.035, tank_z1))
    for i in range(24):
        rz = 0.30 + i * 0.31
        k.box("steel_iron_railing", (0.0, ly, rz), (0.40, 0.025, 0.025))

    return k


def build_rooftop_hvac_cluster() -> ArchKit:
    """Modular rooftop mechanical HVAC plant on steel dunnage beams (~4.6 m x 3.0 m x 1.85 m)."""
    k = ArchKit("rooftop_hvac_cluster")

    # Steel I-beam dunnage rails & sleeper pads grounded at Z = 0
    for sy in (-1.05, 1.05):
        k.box("steel_riveted", (0.0, sy, 0.14), (4.50, 0.14, 0.18))
        for sx in (-1.90, 0.0, 1.90):
            k.box("concrete_abutment", (sx, sy, 0.04), (0.36, 0.32, 0.08))

    # Primary commercial air-handling unit (AHU)
    k.box("metal_hvac", (-0.65, 0.0, 0.92), (2.60, 1.85, 1.40))
    # Dark recessed intake louver frame & service access panels
    k.box("steel_iron_railing", (-0.65, -0.94, 0.92), (1.80, 0.04, 0.92))
    # Twin rooftop exhaust fan shrouds
    for fx in (-1.20, -0.10):
        k.cyl("metal_hvac", (fx, 0.0, 1.62), (fx, 0.0, 1.86), 0.44, 0.42, seg=12)
        k.cyl("steel_iron_railing", (fx, 0.0, 1.84), (fx, 0.0, 1.87), 0.36, 0.36, seg=12)

    # Sheet-metal supply & return ductwork elbowing cleanly to the roof deck
    k.box("metal_hvac", (-2.22, -0.35, 0.88), (0.65, 0.52, 0.48))
    k.box("metal_hvac", (-2.42, -0.35, 0.42), (0.44, 0.50, 0.84))
    k.box("metal_hvac", (-2.22, 0.38, 0.78), (0.55, 0.46, 0.42))
    k.box("metal_hvac", (-2.38, 0.38, 0.38), (0.40, 0.44, 0.76))

    # Secondary twin-fan condenser unit on +X side
    k.box("metal_hvac", (1.45, 0.0, 0.72), (1.30, 1.45, 0.98))
    k.cyl("steel_iron_railing", (1.45, 0.0, 1.21), (1.45, 0.0, 1.26), 0.46, 0.46, seg=12)
    # Electrical disconnect & conduit
    k.box("steel_riveted", (0.78, -0.82, 0.78), (0.28, 0.22, 0.42))

    return k


def build_rooftop_billboard() -> ArchKit:
    """10 m wide structural steel rooftop billboard frame with rear A-frame truss bracing,
    front catwalk service platform with railing, and 4 overhead floodlight arms (Z = 0).
    """
    k = ArchKit("rooftop_billboard")
    bw = 9.6
    bh = 3.6
    z_bot = 2.35
    z_top = z_bot + bh

    # 4 rear structural A-frame steel truss bays on roof skid beams
    bay_xs = (-4.0, -1.35, 1.35, 4.0)
    for bx in bay_xs:
        # Roof skid beam grounded at Z = 0
        k.box("steel_riveted", (bx, 1.20, 0.12), (0.24, 3.10, 0.24))
        # Main vertical upright behind billboard
        k.box("steel_riveted", (bx, 0.12, z_top * 0.5), (0.18, 0.18, z_top))
        # Rear diagonal A-frame strut + mid horizontal tie
        k.beam("steel_riveted", (bx, 0.12, z_top - 0.35), (bx, 2.55, 0.18), 0.14, 0.14)
        k.beam("steel_riveted", (bx, 0.12, z_bot), (bx, 1.55, z_bot), 0.10, 0.10)
        k.beam("steel_riveted", (bx, 0.12, 0.20), (bx, 1.55, z_bot), 0.09, 0.09)

    # Cross-bracing X-ties between rear A-frame bays
    for i in range(len(bay_xs) - 1):
        x0, x1 = bay_xs[i], bay_xs[i + 1]
        k.beam("steel_riveted", (x0, 0.16, 0.25), (x1, 0.16, z_bot), 0.07, 0.07)
        k.beam("steel_riveted", (x1, 0.16, 0.25), (x0, 0.16, z_bot), 0.07, 0.07)
        k.box("steel_riveted", (0.5 * (x0 + x1), 0.16, z_bot + 0.45), (x1 - x0, 0.10, 0.12))
        k.box("steel_riveted", (0.5 * (x0 + x1), 0.16, z_top - 0.45), (x1 - x0, 0.10, 0.12))

    # Billboard display panel + steel border frame (facing -Y)
    k.box("billboard_vinyl", (0.0, -0.04, z_bot + bh * 0.5), (bw, 0.10, bh))
    # Crisp steel perimeter frame
    k.box("steel_iron_railing", (0.0, -0.08, z_top + 0.06), (bw + 0.24, 0.18, 0.14))
    k.box("steel_iron_railing", (0.0, -0.08, z_bot - 0.06), (bw + 0.24, 0.18, 0.14))
    for sx in (-1.0, 1.0):
        k.box(
            "steel_iron_railing",
            (sx * (bw * 0.5 + 0.06), -0.08, z_bot + bh * 0.5),
            (0.14, 0.18, bh + 0.24),
        )

    # Front steel maintenance catwalk + safety handrail + 4 gooseneck floodlight arms
    cat_z = z_bot - 0.25
    k.box("steel_iron_railing", (0.0, -0.62, cat_z), (bw + 0.10, 0.85, 0.06))
    k.box("steel_iron_railing", (0.0, -1.02, cat_z + 0.96), (bw + 0.10, 0.04, 0.04))
    k.box("steel_iron_railing", (0.0, -1.02, cat_z + 0.48), (bw + 0.10, 0.03, 0.03))
    for bx in (-4.6, -2.3, 0.0, 2.3, 4.6):
        k.box("steel_iron_railing", (bx, -1.02, cat_z + 0.48), (0.04, 0.04, 0.96))
        k.beam(
            "steel_iron_railing", (bx, 0.05, cat_z - 0.55), (bx, -0.96, cat_z - 0.02), 0.05, 0.05
        )
    # 4 front floodlight arms projecting out from catwalk
    for lx in (-3.4, -1.15, 1.15, 3.4):
        k.beam(
            "steel_iron_railing", (lx, -0.98, cat_z + 0.12), (lx, -1.78, cat_z + 0.36), 0.04, 0.04
        )
        k.box(
            "steel_iron_railing",
            (lx, -1.82, cat_z + 0.40),
            (0.34, 0.18, 0.16),
            rot=(-28.0, 0.0, 0.0),
        )

    return k


BUILDERS = {
    "chicago_walkup_8m_3f": build_chicago_walkup_8m_3f,
    "chicago_walkup_15m_4f": build_chicago_walkup_15m_4f,
    "chicago_walkup_15m_5f": build_chicago_walkup_15m_5f,
    "rooftop_water_tower": build_rooftop_water_tower,
    "rooftop_hvac_cluster": build_rooftop_hvac_cluster,
    "rooftop_billboard": build_rooftop_billboard,
}


def main():
    ap = argparse.ArgumentParser(
        description="Build Chicago Brick Walk-Ups & Rooftop Props glTF PBR kit"
    )
    ap.add_argument("--out", default="assets/chicago_walkups_kit")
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
            out_path, tex_size=args.tex_size, export_textures_dir=tex_dir, mat_cache=mat_cache
        )
        verts, tris, bb = kit.stats()
        print(
            f"chicago_walkups_kit: {name:24s} {verts:6d}v {tris:6d}t "
            f"X=[{bb[0]:.2f},{bb[1]:.2f}] Y=[{bb[2]:.2f},{bb[3]:.2f}] Z=[{bb[4]:.2f},{bb[5]:.2f}] "
            f"-> {out_path}",
            flush=True,
        )
        built[name] = kit
        if args.cache_out:
            os.makedirs(args.cache_out, exist_ok=True)
            shutil.copy2(out_path, os.path.join(args.cache_out, f"feat_{name}.gltf"))

    if args.render:
        walkup_views = [
            render_kit_preview(
                built["chicago_walkup_8m_3f"],
                mat_cache,
                cam_pos=(14.5, -21.0, 9.5),
                target=(0.0, 0.0, 6.2),
                label="Walk-Up 8m x 3-Storey (brick, awning, fire escape, roof plant)",
            ),
            render_kit_preview(
                built["chicago_walkup_15m_4f"],
                mat_cache,
                cam_pos=(19.5, -27.0, 11.5),
                target=(0.0, 0.0, 7.8),
                label="Walk-Up 15m x 4-Storey (buff brick, twin shopfronts, fire escape)",
            ),
            render_kit_preview(
                built["chicago_walkup_15m_5f"],
                mat_cache,
                cam_pos=(-21.0, -30.0, 14.0),
                target=(0.0, 0.0, 9.8),
                label="Walk-Up 15m x 5-Storey (triple shopfront, dual fire escapes)",
            ),
            render_kit_preview(
                built["rooftop_water_tower"],
                mat_cache,
                cam_pos=(8.5, -10.5, 6.2),
                target=(0.0, 0.0, 4.6),
                label="Rooftop Timber Water Tower on Braced Steel Stand (9.5m)",
            ),
        ]
        props_views = [
            render_kit_preview(
                built["rooftop_hvac_cluster"],
                mat_cache,
                cam_pos=(5.2, -5.8, 3.2),
                target=(0.0, 0.0, 0.8),
                label="Rooftop HVAC Cluster (AHU, fans, ductwork, condenser)",
            ),
            render_kit_preview(
                built["rooftop_billboard"],
                mat_cache,
                cam_pos=(9.5, -13.0, 5.2),
                target=(0.0, 0.0, 3.2),
                label="Rooftop Billboard Frame (10m steel truss + catwalk + lights)",
            ),
        ]
        p1 = os.path.join(args.out, "chicago_walkups_preview.png")
        p2 = os.path.join(args.out, "chicago_rooftop_props_preview.png")
        stitch_grid(walkup_views, cols=2).save(p1)
        stitch_grid(props_views, cols=2).save(p2)
        print(f"Rendered previews: {p1}, {p2}", flush=True)


if __name__ == "__main__":
    main()
