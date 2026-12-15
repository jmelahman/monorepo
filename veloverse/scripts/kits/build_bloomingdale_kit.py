"""Builds the 606 / Bloomingdale Trail Elevated Architectural Kit as clean, game-ready
self-contained glTF 2.0 meshes with embedded procedural PBR maps (BaseColor, Normal,
MetallicRoughness), real-world metres, and UE5-ready pivots at ground center (Z = 0).

Assets generated:
  1. feat_606_overpass_span.gltf           — 14 m riveted steel-girder overpass bridge span
                                             (5 m wide trail deck at Z = 4.0 m) with black iron
                                             safety railings & cast-concrete street abutments.
  2. feat_606_retaining_wall_concrete.gltf — 6 m x 4 m modular cast-concrete embankment retaining
                                             wall with black iron railing & integrated planter box.
  3. feat_606_retaining_wall_brick.gltf    — 6 m x 4 m modular weathered-brick & concrete retaining
                                             wall with black iron railing & integrated planter box.
  4. feat_606_planter_box.gltf             — 3.2 m modular concrete trail planter box with soil bed
                                             and integrated timber cyclist bench.

Run:
    uv run --offline -q --no-project --with numpy --with pillow python -I \
        scripts/kits/build_bloomingdale_kit.py --out assets/bloomingdale_kit --render
"""

from __future__ import annotations

import argparse
import os
import shutil
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
if HERE not in sys.path:
    sys.path.insert(0, HERE)

from kit_pbr import ArchKit, render_kit_preview, stitch_grid  # noqa: E402


def _add_iron_railing(
    k: ArchKit,
    x0: float,
    x1: float,
    y: float,
    z_base: float,
    height: float = 1.12,
    post_spacing: float = 1.75,
    picket_spacing: float = 0.17,
):
    """Adds a Chicago 606 style black wrought-iron safety railing running along X."""
    length = x1 - x0
    xc = 0.5 * (x0 + x1)
    # Top cap handrail (slightly wider flat bar), upper & lower horizontal rails
    k.box("steel_iron_railing", (xc, y, z_base + height), (length + 0.04, 0.065, 0.045))
    k.box("steel_iron_railing", (xc, y, z_base + height - 0.14), (length, 0.040, 0.032))
    k.box("steel_iron_railing", (xc, y, z_base + 0.10), (length, 0.042, 0.036))

    # Heavy square stanchion posts
    n_spans = max(1, round(length / post_spacing))
    for i in range(n_spans + 1):
        px = x0 + length * (i / n_spans)
        k.box("steel_iron_railing", (px, y, z_base + height * 0.5), (0.070, 0.070, height))
        # Base mounting flange plate
        k.box("steel_iron_railing", (px, y, z_base + 0.015), (0.14, 0.14, 0.03))

    # Vertical iron pickets between bottom and upper rail
    n_pickets = max(2, int(length / picket_spacing))
    picket_h = height - 0.24
    picket_zc = z_base + 0.10 + picket_h * 0.5
    for i in range(1, n_pickets):
        px = x0 + length * (i / n_pickets)
        k.box("steel_iron_railing", (px, y, picket_zc), (0.022, 0.022, picket_h))


def _add_rivet_line(k: ArchKit, p0, p1, count: int, r: float = 0.022, normal_y: float = 1.0):
    """Adds a crisp row of low-poly 3D structural rivet heads projecting along +-Y."""
    for i in range(count):
        t = (i + 0.5) / count
        rx = p0[0] + (p1[0] - p0[0]) * t
        ry = p0[1] + (p1[1] - p0[1]) * t
        rz = p0[2] + (p1[2] - p0[2]) * t
        k.cyl(
            "steel_riveted",
            (rx, ry, rz),
            (rx, ry + normal_y * 0.026, rz),
            r,
            r * 0.72,
            seg=6,
            smooth=False,
        )


def build_606_overpass_span() -> ArchKit:
    """Riveted steel-girder overpass bridge span (~14 m clear span x 5 m wide trail deck)
    with black iron safety railings and cast-concrete street abutments.

    Pivot at (0, 0, 0): street grade center directly beneath the center of the bridge span.
    Trail deck surface sits at Z = 4.00 m (matching the 4 m embankment retaining walls).
    """
    k = ArchKit("606_overpass_span")

    span_len = 14.0  # clear span between abutment faces (x = -7.0 .. +7.0 m)
    deck_w = 5.0  # trail deck width (y = -2.5 .. +2.5 m)
    deck_z = 4.00  # trail surface elevation above street grade
    girder_y = deck_w * 0.5 + 0.22  # y = +-2.72 m (flanking through-plate girders)
    girder_len = span_len + 1.20  # girders seat 0.60 m onto each concrete abutment bridge seat

    # 1. Poured concrete bridge deck slab + cycling asphalt wearing surface + curbs
    # Subdivide longitudinally into 4 clean bays for crisp vertex/LOD/culling behavior
    total_deck_len = span_len + 3.6
    n_deck_segs = 4
    seg_dx = total_deck_len / n_deck_segs
    for i in range(n_deck_segs):
        xc = -total_deck_len * 0.5 + (i + 0.5) * seg_dx
        # Concrete structural deck slab (z = 3.66 .. 3.94 m)
        k.box("concrete_deck", (xc, 0.0, deck_z - 0.20), (seg_dx, deck_w + 0.20, 0.28))
        # Asphalt cycling surface (z = 3.94 .. 4.00 m)
        k.box("asphalt_deck", (xc, 0.0, deck_z - 0.03), (seg_dx, deck_w - 0.36, 0.06))
        # Raised concrete edge curbs flanking the asphalt trail
        for sy in (-1.0, 1.0):
            k.box(
                "concrete_deck",
                (xc, sy * (deck_w * 0.5 - 0.09), deck_z + 0.04),
                (seg_dx, 0.22, 0.12),
            )

    # 2. Twin Riveted Through-Plate Steel Girders (y = +-2.72 m, z = 3.12 .. 4.62 m)
    web_bot = 3.16
    web_top = 4.56
    web_h = web_top - web_bot
    web_zc = 0.5 * (web_bot + web_top)

    for sy in (-1.0, 1.0):
        gy = sy * girder_y
        # Main vertical steel web plate
        k.box("steel_riveted", (0.0, gy, web_zc), (girder_len, 0.09, web_h))
        # Heavy top and bottom flange plates (double-layered riveted cover plates)
        k.box("steel_riveted", (0.0, gy, web_top + 0.035), (girder_len + 0.08, 0.44, 0.07))
        k.box("steel_riveted", (0.0, gy, web_top + 0.085), (girder_len * 0.72, 0.38, 0.04))
        k.box("steel_riveted", (0.0, gy, web_bot - 0.035), (girder_len + 0.08, 0.46, 0.07))
        k.box("steel_riveted", (0.0, gy, web_bot - 0.085), (girder_len * 0.72, 0.40, 0.04))

        # Vertical T-stiffener ribs along outer & inner faces (every 1.75 m across 14 m span)
        n_bays = 8
        for i in range(n_bays + 1):
            sx = -span_len * 0.5 + span_len * (i / n_bays)
            # Outer & inner stiffener flanges
            k.box("steel_riveted", (sx, gy + sy * 0.14, web_zc), (0.12, 0.20, web_h - 0.02))
            k.box("steel_riveted", (sx, gy - sy * 0.12, web_zc), (0.10, 0.16, web_h - 0.02))
            # Rivet rows on outer stiffener face
            _add_rivet_line(
                k,
                (sx, gy + sy * 0.24, web_bot + 0.12),
                (sx, gy + sy * 0.24, web_top - 0.12),
                count=6,
                r=0.022,
                normal_y=sy,
            )

        # Heavy bolted splice plates at center (x = 0) and quarter-spans (x = +-3.5 m)
        for sp_x in (-3.5, 0.0, 3.5):
            k.box("steel_riveted", (sp_x, gy + sy * 0.065, web_zc), (0.58, 0.05, web_h - 0.16))
            for row_dx in (-0.18, 0.0, 0.18):
                _add_rivet_line(
                    k,
                    (sp_x + row_dx, gy + sy * 0.09, web_bot + 0.16),
                    (sp_x + row_dx, gy + sy * 0.09, web_top - 0.16),
                    count=5,
                    r=0.020,
                    normal_y=sy,
                )

        # Horizontal rivet rows along upper & lower flange angles (outer web face)
        for rz in (web_bot + 0.08, web_top - 0.08):
            _add_rivet_line(
                k,
                (-span_len * 0.48, gy + sy * 0.048, rz),
                (span_len * 0.48, gy + sy * 0.048, rz),
                count=28,
                r=0.021,
                normal_y=sy,
            )

        # Angled end gusset knee-plates at girder ends
        for ex in (-1.0, 1.0):
            k.box(
                "steel_riveted",
                (ex * (girder_len * 0.5 - 0.10), gy, web_zc),
                (0.20, 0.36, web_h),
            )

    # 3. Underside Transverse Floor Cross-Beams & Longitudinal Stringers
    beam_z = web_bot + 0.18
    for i in range(9):
        bx = -span_len * 0.5 + span_len * (i / 8.0)
        # Cross I-beam web + bottom flange
        k.box("steel_riveted", (bx, 0.0, beam_z), (0.14, deck_w + 0.24, 0.34))
        k.box("steel_riveted", (bx, 0.0, beam_z - 0.18), (0.28, deck_w + 0.28, 0.05))
    # Longitudinal under-deck stringers
    for str_y in (-1.5, 0.0, 1.5):
        k.box("steel_riveted", (0.0, str_y, beam_z + 0.10), (span_len + 0.2, 0.14, 0.24))

    # 4. Black Iron Safety Railings along both sides of the bridge deck
    # Mounted cleanly on top of the through-plate girders & continuing across the abutments
    for sy in (-1.0, 1.0):
        ry = sy * (deck_w * 0.5 + 0.02)
        _add_iron_railing(
            k,
            x0=-(span_len * 0.5 + 1.70),
            x1=(span_len * 0.5 + 1.70),
            y=ry,
            z_base=deck_z + 0.06,
            height=1.14,
            post_spacing=1.75,
            picket_spacing=0.17,
        )

    # 5. Cast-in-Place Concrete Street Abutments & Flared Wing Walls (grounded at Z = 0.0)
    for sx in (-1.0, 1.0):
        # Main abutment stem wall (x = +-7.0 .. +-8.8 m, buried footing to Z = -0.8 m)
        abut_inner_x = sx * (span_len * 0.5)
        abut_cx = sx * (span_len * 0.5 + 0.90)
        abut_w = 1.80
        abut_d = deck_w + 1.25  # 6.25 m wide across street face

        # Buried foundation spread footing (-0.80 .. +0.25 m)
        k.box("concrete_abutment", (abut_cx, 0.0, -0.275), (abut_w + 0.55, abut_d + 0.65, 1.05))
        # Lower abutment stem up to bridge seat (z = 0.25 .. 2.95 m)
        k.box("concrete_abutment", (abut_cx, 0.0, 1.60), (abut_w, abut_d, 2.70))
        # Bridge seat shelf cap (z = 2.95 .. 3.06 m)
        k.box("concrete_abutment", (abut_cx, 0.0, 3.005), (abut_w + 0.14, abut_d + 0.16, 0.11))
        # Backwall rising behind girder ends to trail deck level (z = 3.06 .. 4.05 m)
        back_cx = sx * (span_len * 0.5 + 1.32)
        k.box("concrete_abutment", (back_cx, 0.0, 3.555), (0.96, abut_d, 0.99))

        # Steel bearing pads under each girder seat
        for sy in (-1.0, 1.0):
            k.box(
                "steel_iron_railing",
                (sx * (span_len * 0.5 + 0.36), sy * girder_y, 3.09),
                (0.46, 0.54, 0.10),
            )

        # Architectural recessed street-face pilaster framing on abutment face
        face_x = abut_inner_x + sx * 0.04
        for sy in (-1.0, 1.0):
            k.box(
                "concrete_abutment",
                (face_x, sy * (abut_d * 0.5 - 0.35), 1.60),
                (0.18, 0.65, 2.70),
            )
            # Corner end pier columns flanking the railing
            k.box(
                "concrete_abutment",
                (sx * (span_len * 0.5 + 0.32), sy * (abut_d * 0.5 - 0.22), 3.65),
                (0.68, 0.58, 1.38),
            )
            k.box(
                "concrete_planter",
                (sx * (span_len * 0.5 + 0.32), sy * (abut_d * 0.5 - 0.22), 4.39),
                (0.78, 0.68, 0.12),
            )

        # Flared 30-deg concrete wing walls transitioning smoothly into 4 m embankment walls
        for sy in (-1.0, 1.0):
            wx = sx * (span_len * 0.5 + 1.55)
            wy = sy * (abut_d * 0.5 + 0.38)
            k.box(
                "concrete_abutment",
                (wx, wy, 2.00),
                (1.65, 0.55, 4.00),
                rot=(0.0, 0.0, sx * sy * 22.0),
            )
            # Wing wall coping stone
            k.box(
                "concrete_planter",
                (wx, wy, 4.08),
                (1.72, 0.66, 0.16),
                rot=(0.0, 0.0, sx * sy * 22.0),
            )

    return k


def _build_retaining_wall_base(name: str, brick: bool) -> ArchKit:
    """Builds a 6.0 m x 4.0 m modular embankment retaining wall segment with black iron
    top railing and an integrated concrete trail planter box.

    Pivot at (0, 0, 0): ground center of the 6 m segment.
      - X: -3.0 .. +3.0 m (tiles cleanly end-to-end along the trail embankment)
      - Y: -0.45 .. +0.45 m (street-facing battered face toward -Y, embankment/trail toward +Y)
      - Z: 0.0 .. +4.0 m (wall coping at Z = 4.0 m, buried footing to -0.6 m)
    """
    k = ArchKit(name)
    seg_len = 6.0
    wall_h = 4.0

    # Buried spread footing (-0.60 .. +0.18 m)
    k.box("concrete_abutment", (0.0, 0.10, -0.21), (seg_len, 1.35, 0.78))

    if brick:
        # Heavy concrete base plinth (z = 0.0 .. 0.85 m)
        k.tapered_box("concrete_abutment", 0.0, 0.06, 0.0, 0.85, seg_len, 0.92, seg_len, 0.82)
        k.box("concrete_planter", (0.0, -0.34, 0.88), (seg_len, 0.14, 0.10))

        # Main weathered-brick embankment wall (inset slightly inside the concrete end pilasters)
        k.tapered_box(
            "brick_weathered", 0.0, 0.10, 0.85, 3.72, seg_len - 0.64, 0.76, seg_len - 0.64, 0.58
        )

        # Concrete end pilasters & center pier dividing two recessed brick bays
        for px in (-2.84, 0.0, 2.84):
            pw = 0.32 if abs(px) > 1.0 else 0.40
            k.tapered_box("concrete_abutment", px, 0.04, 0.85, 3.78, pw, 0.86, pw, 0.72)

        # Subtle brick belt course bands inside the two bays
        for bx in (-1.42, 1.42):
            k.box("concrete_planter", (bx, -0.28, 3.55), (2.36, 0.10, 0.12))
            k.box("brick_weathered", (bx, -0.26, 2.22), (2.20, 0.08, 2.30))

        # Heavy overhanging concrete cornice coping (z = 3.72 .. 4.08 m)
        k.box("concrete_planter", (0.0, 0.06, 3.90), (seg_len + 0.02, 0.78, 0.36))
    else:
        # Battered cast-concrete retaining wall (z = 0.0 .. 3.84 m)
        k.tapered_box("concrete_abutment", 0.0, 0.06, 0.0, 3.84, seg_len, 0.90, seg_len, 0.58)

        # End pilasters at modular segment joints (x = +-2.82 m) & center pilaster
        for px in (-2.82, 0.0, 2.82):
            pw = 0.36 if abs(px) > 1.0 else 0.44
            k.tapered_box("concrete_abutment", px, 0.02, 0.0, 3.88, pw, 0.98, pw, 0.68)

        # Horizontal board-formed architectural reveal strips on street face (-Y)
        for rz in (1.10, 2.25, 3.30):
            y_face = -0.39 + (rz / 3.84) * 0.16
            k.box("concrete_deck", (0.0, y_face, rz), (seg_len - 0.10, 0.05, 0.07))

        # Drainage weep-hole pipes near the base
        for wx in (-1.50, 1.50):
            k.cyl("steel_iron_railing", (wx, -0.44, 0.42), (wx, -0.28, 0.42), 0.055, 0.055, seg=8)

        # Chamfered concrete coping cap (z = 3.84 .. 4.06 m)
        k.box("concrete_planter", (0.0, 0.06, 3.95), (seg_len + 0.02, 0.76, 0.22))

    # Black wrought-iron safety railing along the top outer edge (z = 4.06 .. 5.18 m)
    _add_iron_railing(
        k,
        x0=-seg_len * 0.5 + 0.06,
        x1=seg_len * 0.5 - 0.06,
        y=-0.20,
        z_base=4.06,
        height=1.12,
        post_spacing=1.96,
        picket_spacing=0.17,
    )

    # Integrated concrete trailside planter box (sits flush on the trail deck side +Y at Z = 4.0 m)
    p_len = 2.80
    p_w = 0.92
    p_h = 0.72
    p_yc = 0.78  # sits right behind the wall coping along the elevated trail edge
    p_z0 = wall_h - 0.04
    # Outer concrete planter shell
    wall_t = 0.12
    k.box("concrete_planter", (0.0, p_yc, p_z0 + 0.10), (p_len, p_w, 0.20))
    # Front/back planter walls
    k.box(
        "concrete_planter",
        (0.0, p_yc - p_w * 0.5 + wall_t * 0.5, p_z0 + p_h * 0.5),
        (p_len, wall_t, p_h),
    )
    k.box(
        "concrete_planter",
        (0.0, p_yc + p_w * 0.5 - wall_t * 0.5, p_z0 + p_h * 0.5),
        (p_len, wall_t, p_h),
    )
    # Left/right planter walls
    for sx in (-1.0, 1.0):
        k.box(
            "concrete_planter",
            (sx * (p_len * 0.5 - wall_t * 0.5), p_yc, p_z0 + p_h * 0.5),
            (wall_t, p_w - wall_t * 2.0, p_h),
        )
    # Overhanging chamfered concrete coping lip around planter top
    lip_z = p_z0 + p_h + 0.04
    k.box("concrete_planter", (0.0, p_yc - p_w * 0.5 + 0.04, lip_z), (p_len + 0.08, 0.18, 0.08))
    k.box("concrete_planter", (0.0, p_yc + p_w * 0.5 - 0.04, lip_z), (p_len + 0.08, 0.18, 0.08))
    for sx in (-1.0, 1.0):
        k.box(
            "concrete_planter",
            (sx * (p_len * 0.5 - 0.04), p_yc, lip_z),
            (0.18, p_w - 0.24, 0.08),
        )
    # Dark soil / mulch bed inside planter
    k.box(
        "soil_mulch",
        (0.0, p_yc, p_z0 + p_h - 0.14),
        (p_len - wall_t * 2.05, p_w - wall_t * 2.05, 0.16),
    )
    # Subtle brick accent band on the brick-wall planter front
    if brick:
        k.box(
            "brick_weathered",
            (0.0, p_yc + p_w * 0.5 + 0.01, p_z0 + p_h * 0.48),
            (p_len - 0.24, 0.04, p_h - 0.24),
        )

    return k


def build_606_retaining_wall_concrete() -> ArchKit:
    return _build_retaining_wall_base("606_retaining_wall_concrete", brick=False)


def build_606_retaining_wall_brick() -> ArchKit:
    return _build_retaining_wall_base("606_retaining_wall_brick", brick=True)


def build_606_planter_box() -> ArchKit:
    """Standalone modular concrete trail planter box with soil bed and integrated cedar bench.
    Dimensions: 3.2 m x 1.15 m x 0.78 m, pivot at ground center (0, 0, 0).
    """
    k = ArchKit("606_planter_box")
    p_len = 3.20
    p_w = 1.05
    p_h = 0.74
    wall_t = 0.13

    # Recessed shadow-gap concrete base plinth (z = 0.0 .. 0.12 m)
    k.box("concrete_abutment", (0.0, 0.0, 0.06), (p_len - 0.14, p_w - 0.14, 0.12))
    # Main planter body walls (z = 0.10 .. 0.74 m)
    bh = p_h - 0.10
    bzc = 0.10 + bh * 0.5
    k.box("concrete_planter", (0.0, -p_w * 0.5 + wall_t * 0.5, bzc), (p_len, wall_t, bh))
    k.box("concrete_planter", (0.0, p_w * 0.5 - wall_t * 0.5, bzc), (p_len, wall_t, bh))
    for sx in (-1.0, 1.0):
        k.box(
            "concrete_planter",
            (sx * (p_len * 0.5 - wall_t * 0.5), 0.0, bzc),
            (wall_t, p_w - wall_t * 2.0, bh),
        )

    # Overhanging chamfered coping cap (z = 0.74 .. 0.81 m)
    k.box("concrete_planter", (0.0, -p_w * 0.5 + 0.05, p_h + 0.035), (p_len + 0.08, 0.18, 0.07))
    k.box("concrete_planter", (0.0, p_w * 0.5 - 0.05, p_h + 0.035), (p_len + 0.08, 0.18, 0.07))
    for sx in (-1.0, 1.0):
        k.box(
            "concrete_planter",
            (sx * (p_len * 0.5 - 0.05), 0.0, p_h + 0.035),
            (0.18, p_w - 0.24, 0.07),
        )

    # Rich dark garden mulch bed inside
    k.box("soil_mulch", (0.0, 0.0, p_h - 0.14), (p_len - wall_t * 2.05, p_w - wall_t * 2.05, 0.18))

    # Integrated trailside cedar-slat bench cantilevered off the -Y face (seat height 0.46 m)
    bench_len = 2.40
    bench_y = -p_w * 0.5 - 0.24
    # Steel cantilevered support brackets
    for bx in (-0.95, 0.0, 0.95):
        k.box("steel_iron_railing", (bx, -p_w * 0.5 - 0.22, 0.41), (0.06, 0.46, 0.05))
        k.beam(
            "steel_iron_railing",
            (bx, -p_w * 0.5, 0.18),
            (bx, -p_w * 0.5 - 0.36, 0.41),
            w=0.05,
            h=0.05,
        )
    # 5 warm timber seat slats
    for i in range(5):
        sy = bench_y - 0.16 + i * 0.082
        k.box("siding_chalet", (0.0, sy, 0.455), (bench_len, 0.064, 0.038))

    return k


BUILDERS = {
    "606_overpass_span": build_606_overpass_span,
    "606_retaining_wall_concrete": build_606_retaining_wall_concrete,
    "606_retaining_wall_brick": build_606_retaining_wall_brick,
    "606_planter_box": build_606_planter_box,
}


def main():
    ap = argparse.ArgumentParser(description="Build 606 / Bloomingdale Trail Elevated glTF PBR kit")
    ap.add_argument("--out", default="assets/bloomingdale_kit")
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
            f"bloomingdale_kit: {name:28s} {verts:6d}v {tris:6d}t "
            f"X=[{bb[0]:.2f},{bb[1]:.2f}] Y=[{bb[2]:.2f},{bb[3]:.2f}] Z=[{bb[4]:.2f},{bb[5]:.2f}] "
            f"-> {out_path}",
            flush=True,
        )
        built[name] = kit
        if args.cache_out:
            os.makedirs(args.cache_out, exist_ok=True)
            shutil.copy2(out_path, os.path.join(args.cache_out, f"feat_{name}.gltf"))

    if args.render:
        views = [
            render_kit_preview(
                built["606_overpass_span"],
                mat_cache,
                cam_pos=(15.5, -16.0, 7.2),
                target=(0.0, 0.0, 3.0),
                label="606 Overpass Span (14m x 5m deck, steel girders & abutments)",
            ),
            render_kit_preview(
                built["606_overpass_span"],
                mat_cache,
                cam_pos=(12.5, -3.2, 6.4),
                target=(-2.0, 0.0, 4.1),
                label="606 Overpass - Trail Deck & Iron Railing View",
            ),
            render_kit_preview(
                built["606_retaining_wall_concrete"],
                mat_cache,
                cam_pos=(6.4, -7.2, 4.4),
                target=(0.0, 0.2, 2.4),
                label="606 Retaining Wall Concrete (6m x 4m + planter)",
            ),
            render_kit_preview(
                built["606_retaining_wall_brick"],
                mat_cache,
                cam_pos=(6.4, -7.2, 4.4),
                target=(0.0, 0.2, 2.4),
                label="606 Retaining Wall Weathered Brick (6m x 4m + planter)",
            ),
        ]
        # Add standalone planter box preview too
        views_2 = [
            render_kit_preview(
                built["606_planter_box"],
                mat_cache,
                cam_pos=(3.6, -4.0, 2.2),
                target=(0.0, 0.0, 0.45),
                label="606 Standalone Concrete Planter Box + Bench (3.2m)",
            )
        ]
        sheet = stitch_grid(views, cols=2)
        prev_path = os.path.join(args.out, "bloomingdale_kit_preview.png")
        sheet.save(prev_path)
        planter_path = os.path.join(args.out, "bloomingdale_planter_preview.png")
        views_2[0].save(planter_path)
        print(f"Rendered previews: {prev_path}, {planter_path}", flush=True)


if __name__ == "__main__":
    main()
