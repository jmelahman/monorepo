"""Builds the Chicago Skyline Working-City & Hero Landmark Kit as clean, game-ready
self-contained glTF 2.0 meshes with embedded procedural PBR maps (BaseColor, Normal,
MetallicRoughness, Emissive), real-world metres, and UE5-ready pivots at ground center (Z = 0).

Assets generated:
  1. feat_tower_crane.gltf          — 72 m tall working-city lattice tower crane with 4-chord
                                      braced mast, operator cab, cathead apex, pendant cables,
                                      48 m triangular lattice jib, trolley/hook, and concrete
                                      counterweight slabs on the 16 m counter-jib.
  2. feat_landmark_spire_tower.gltf — 280 m stepped-top landmark skyscraper with limestone
                                      colonnade base, multi-tiered Art Deco / Neo-Gothic setbacks,
                                      dark reflective curtain glass, crown lantern collar, and a
                                      slender tapered broadcast spire breaking up flat skylines.
  3. feat_skyline_podium_base.gltf  — 3-4 storey (15.5 m) glazed commercial podium (38 m x 30 m)
                                      with double-height curtain-wall lobby, cantilevered entrance
                                      canopy, and setback roof terrace to sit under existing towers.

Run:
    uv run --offline -q --no-project --with numpy --with pillow python -I \
        scripts/kits/build_chicago_skyline_props.py --out assets/chicago_skyline_props --render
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


def build_tower_crane() -> ArchKit:
    """72 m tall working-city lattice tower crane (pivot at ground center Z = 0):
    - Concrete ballast base (5.6 m x 5.6 m)
    - 4-chord open lattice mast (2.2 m x 2.2 m, Z = 1.6 .. 62.0 m)
    - Slewing ring, glazed operator cab, tapered cathead apex (to Z = 72.0 m)
    - 48 m triangular lattice working jib (+X) with trolley & hanging hook block
    - 16 m counter-jib (-X) with hoist machinery house & concrete counterweight slabs
    """
    k = ArchKit("tower_crane")
    crane_mat = "steel_crane_yellow"

    # 1. Buried spread footing + cast-concrete ballast base blocks
    k.box("concrete_abutment", (0.0, 0.0, -0.35), (6.2, 6.2, 0.90))
    k.box("concrete_abutment", (0.0, 0.0, 0.85), (5.2, 5.2, 1.50))
    # Cruciform steel anchor frame on top of ballast
    k.box(crane_mat, (0.0, 0.0, 1.68), (4.2, 0.65, 0.28))
    k.box(crane_mat, (0.0, 0.0, 1.68), (0.65, 4.2, 0.28))

    # 2. 4-Chord Open Steel Lattice Mast (z = 1.6 .. 62.0 m, 25 bays of 2.4 m)
    mh = 1.05  # half-width -> 2.10 m square mast
    z_mast_bot = 1.60
    n_bays = 25
    bay_h = 2.40
    z_mast_top = z_mast_bot + n_bays * bay_h  # 61.60 m

    # 4 continuous corner chords
    for sx in (-mh, mh):
        for sy in (-mh, mh):
            k.box(
                crane_mat,
                (sx, sy, 0.5 * (z_mast_bot + z_mast_top)),
                (0.16, 0.16, z_mast_top - z_mast_bot),
            )

    # Horizontal battens & alternating diagonal lattice braces on all 4 faces
    for b in range(n_bays):
        z0 = z_mast_bot + b * bay_h
        z1 = z0 + bay_h
        # Horizontal ring at top of bay
        k.box(crane_mat, (0.0, -mh, z1), (mh * 2.0, 0.10, 0.10))
        k.box(crane_mat, (0.0, mh, z1), (mh * 2.0, 0.10, 0.10))
        k.box(crane_mat, (-mh, 0.0, z1), (0.10, mh * 2.0, 0.10))
        k.box(crane_mat, (mh, 0.0, z1), (0.10, mh * 2.0, 0.10))
        # Diagonals on all 4 faces, alternating per bay, as a Pratt/Warren lattice
        s = 1.0 if b % 2 == 0 else -1.0
        k.beam(crane_mat, (-s * mh, -mh, z0), (s * mh, -mh, z1), 0.08, 0.08)
        k.beam(crane_mat, (s * mh, mh, z0), (-s * mh, mh, z1), 0.08, 0.08)
        k.beam(crane_mat, (-mh, -s * mh, z0), (-mh, s * mh, z1), 0.08, 0.08)
        k.beam(crane_mat, (mh, s * mh, z0), (mh, -s * mh, z1), 0.08, 0.08)

    # 3. Slewing Ring Turntable & Glazed Operator Cab (side-mounted at +Y)
    k.cyl(
        "steel_riveted", (0.0, 0.0, z_mast_top), (0.0, 0.0, z_mast_top + 0.90), 1.45, 1.45, seg=14
    )
    cab_y = mh + 1.05
    cab_z = z_mast_top - 0.55
    k.box(crane_mat, (0.35, cab_y, cab_z), (2.40, 1.55, 2.35))
    k.box("glass_curtain", (1.56, cab_y, cab_z + 0.15), (0.08, 1.35, 1.75))
    k.box("glass_curtain", (0.55, cab_y + 0.78, cab_z + 0.15), (1.85, 0.08, 1.65))
    k.box("warm_glass_emissive", (1.42, cab_y, cab_z - 0.10), (0.12, 1.05, 0.55))

    # 4. Tapered Triangular Cathead / Tower Apex (z = 62.5 .. 72.2 m)
    z_apex_bot = z_mast_top + 0.90
    z_apex_top = 72.20
    for sx in (-mh, mh):
        for sy in (-mh, mh):
            k.beam(crane_mat, (sx, sy, z_apex_bot), (0.0, 0.0, z_apex_top), 0.15, 0.15)
    # Apex horizontal collar & warning beacon
    k.box(crane_mat, (0.0, 0.0, z_apex_bot + 3.8), (1.35, 1.35, 0.16))
    k.box("steel_riveted", (0.0, 0.0, z_apex_top), (0.55, 0.55, 0.55))
    k.cyl(
        "warm_glass_emissive",
        (0.0, 0.0, z_apex_top + 0.28),
        (0.0, 0.0, z_apex_top + 0.65),
        0.14,
        0.12,
        seg=8,
    )

    # 5. Triangular Lattice Working Jib (+X, 48.0 m long, z = 62.5 .. 64.9 m)
    jib_len = 48.0
    jib_z0 = z_apex_bot + 0.15
    jib_h = 2.25
    jib_hw = 0.95
    # Bottom twin chords + single top ridge chord
    for sy in (-jib_hw, jib_hw):
        k.box(crane_mat, (jib_len * 0.5, sy, jib_z0), (jib_len, 0.14, 0.14))
    k.box(crane_mat, (jib_len * 0.5, 0.0, jib_z0 + jib_h), (jib_len - 1.2, 0.16, 0.16))
    # Triangular lattice ribs along the 48 m jib (20 bays of 2.4 m)
    n_jbays = 20
    jb = jib_len / n_jbays
    for i in range(n_jbays):
        x0 = i * jb
        x1 = (i + 1) * jb
        xm = 0.5 * (x0 + x1)
        # Bottom cross-strut
        k.box(crane_mat, (x1, 0.0, jib_z0), (0.10, jib_hw * 2.0, 0.10))
        # Slanted triangular web diagonals on both sides of jib
        for sy in (-jib_hw, jib_hw):
            k.beam(crane_mat, (x0, sy, jib_z0), (xm, 0.0, jib_z0 + jib_h), 0.08, 0.08)
            k.beam(crane_mat, (x1, sy, jib_z0), (xm, 0.0, jib_z0 + jib_h), 0.08, 0.08)

    # Jib trolley carriage, steel hoist cables, and weighted hook block at x = 28 m
    tx = 28.0
    k.box("steel_riveted", (tx, 0.0, jib_z0 - 0.35), (2.2, 1.4, 0.55))
    hook_z = 44.0
    for dy_c in (-0.32, 0.32):
        k.cyl(
            "steel_iron_railing",
            (tx, dy_c, jib_z0 - 0.55),
            (tx, dy_c, hook_z + 0.95),
            0.028,
            0.028,
            seg=6,
        )
    k.box(crane_mat, (tx, 0.0, hook_z + 0.55), (0.68, 0.88, 0.95))
    k.cyl(
        "steel_iron_railing", (tx, 0.0, hook_z + 0.08), (tx, 0.0, hook_z - 0.65), 0.10, 0.07, seg=8
    )

    # 6. Counter-Jib (-X, 16.0 m long) + Machinery House + Concrete Counterweight Slabs
    cj_len = 16.0
    for sy in (-1.05, 1.05):
        k.box(crane_mat, (-cj_len * 0.5, sy, jib_z0 + 0.15), (cj_len, 0.16, 0.32))
    for i in range(1, 9):
        cx = -i * 2.0
        k.box(crane_mat, (cx, 0.0, jib_z0 + 0.15), (0.14, 2.10, 0.24))
    # Winch / hoist machinery housing
    k.box("steel_riveted", (-5.5, 0.0, jib_z0 + 1.05), (3.6, 1.95, 1.55))
    # 5 heavy precast concrete counterweight slabs stacked at counter-jib tail
    for i in range(5):
        wx = -10.2 - i * 1.12
        k.box("concrete_abutment", (wx, 0.0, jib_z0 + 1.45), (0.92, 2.55, 2.85))

    # 7. Steel Pendant Tie-Cables from Cathead Apex to Jib & Counter-Jib
    for target_x in (19.0, 36.0, -14.8):
        for sy in (-0.35, 0.35):
            k.cyl(
                "steel_iron_railing",
                (0.0, sy * 0.4, z_apex_top - 0.15),
                (target_x, sy, jib_z0 + (jib_h if target_x > 0 else 0.45)),
                0.045,
                0.045,
                seg=6,
            )

    return k


def build_landmark_spire_tower() -> ArchKit:
    """280 m tall Chicago Art Deco / Neo-Gothic stepped-top landmark skyscraper with spire:
    - Buried foundation (-8 .. 0 m) + limestone colonnade lobby base (0 .. 18 m)
    - 5 crisp stepped setbacks (95 m, 165 m, 208 m, 232 m, 244 m)
    - Limestone vertical piers framing dark reflective curtain glass & spandrel floor bands
    - Subtle illuminated crown lantern collar + slender tapered spire reaching Z = 280.0 m
    """
    k = ArchKit("landmark_spire_tower")

    # Buried foundation (-8.0 .. 0.0 m) + stepped granite plaza plinth
    k.box("concrete_abutment", (0.0, 0.0, -4.0), (42.0, 42.0, 8.0))
    k.box("limestone_trim", (0.0, 0.0, 0.9), (40.5, 40.5, 1.8))

    # Ground-level monumental limestone & dark glass colonnade base (z = 1.8 .. 18.0 m)
    k.box("glass_curtain", (0.0, 0.0, 9.9), (37.2, 37.2, 16.2))
    # Tall limestone colonnade piers around all 4 sides of the lobby
    for pos in (-18.0, -12.0, -6.0, 0.0, 6.0, 12.0, 18.0):
        for s in (-1.0, 1.0):
            k.box("limestone_trim", (pos, s * 18.9, 9.9), (1.6, 1.6, 16.2))
            k.box("limestone_trim", (s * 18.9, pos, 9.9), (1.6, 1.6, 16.2))
    k.box("limestone_trim", (0.0, 0.0, 18.4), (39.6, 39.6, 1.6))

    # Multi-tiered stepped tower setbacks: (z0, z1, width, depth, n_piers)
    tiers = [
        (19.2, 96.0, 36.0, 36.0, 7),
        (96.0, 164.0, 29.6, 29.6, 5),
        (164.0, 208.0, 22.8, 22.8, 5),
        (208.0, 232.0, 16.0, 16.0, 3),
        (232.0, 244.0, 10.6, 10.6, 3),
    ]

    for t_idx, (z0, z1, tw, td, n_piers) in enumerate(tiers):
        h = z1 - z0
        zc = 0.5 * (z0 + z1)
        # Dark blue-slate reflective curtain glass core
        k.box("glass_curtain", (0.0, 0.0, zc), (tw, td, h))

        # Pronounced limestone corner piers & vertical mullion ribs
        for i in range(n_piers):
            frac = -0.5 + i / (n_piers - 1)
            pw = 1.45 if i in (0, n_piers - 1) else 0.85
            k.box("limestone_trim", (frac * tw, -td * 0.5 - 0.20, zc), (pw, 0.75, h + 0.6))
            k.box("limestone_trim", (frac * tw, td * 0.5 + 0.20, zc), (pw, 0.75, h + 0.6))
            k.box("limestone_trim", (-tw * 0.5 - 0.20, frac * td, zc), (0.75, pw, h + 0.6))
            k.box("limestone_trim", (tw * 0.5 + 0.20, frac * td, zc), (0.75, pw, h + 0.6))

        # Mechanical dark-steel spandrel belt mid-tier & limestone parapet crown cap at setback
        if h > 35.0:
            k.box("steel_riveted", (0.0, 0.0, zc), (tw + 0.55, td + 0.55, 2.8))
        k.box("limestone_trim", (0.0, 0.0, z1 - 0.65), (tw + 0.90, td + 0.90, 1.5))

        # Subtle architectural corner crown fins rising slightly above each setback terrace
        for sx in (-1.0, 1.0):
            for sy in (-1.0, 1.0):
                k.box("limestone_trim", (sx * tw * 0.5, sy * td * 0.5, z1 + 1.4), (1.7, 1.7, 3.2))

        # Tasteful warm-lit crown accent collar only on upper two setback lantern tiers
        if t_idx >= 3:
            k.box("warm_glass_emissive", (0.0, 0.0, z1 - 2.3), (tw + 0.18, td + 0.18, 1.1))

    # Tapered Art Deco pyramidal lantern pedestal (z = 244 .. 254 m)
    k.tapered_box("limestone_trim", 0.0, 0.0, 244.0, 252.0, 9.6, 9.6, 4.4, 4.4)
    k.tapered_box("steel_riveted", 0.0, 0.0, 252.0, 256.0, 4.2, 4.2, 2.2, 2.2)

    # Slender multi-stage broadcast & architectural spire reaching Z = 280.0 m
    k.cyl("steel_riveted", (0.0, 0.0, 255.8), (0.0, 0.0, 266.0), 1.05, 0.58, seg=10)
    k.cyl("limestone_trim", (0.0, 0.0, 266.0), (0.0, 0.0, 275.0), 0.55, 0.26, seg=10)
    k.cyl("limestone_trim", (0.0, 0.0, 275.0), (0.0, 0.0, 280.0), 0.24, 0.06, seg=8)
    # Aviation obstruction beacon at spire tip
    k.box("warm_glass_emissive", (0.0, 0.0, 280.25), (0.42, 0.42, 0.42))

    return k


def build_skyline_podium_base() -> ArchKit:
    """3-4 storey (15.5 m) glazed commercial podium base (38 m x 30 m) designed to sit
    cleanly underneath existing skyline towers:
      - Buried concrete foundation (-4 .. 0 m) + raised street plaza plinth with entry stairs
      - Double-height structural curtain-wall glass lobby (z = 0.6 .. 12.2 m) with limestone
        colonnade piers, dark steel mullions, and cantilevered steel-and-glass entrance canopy
      - 4th-storey setback terrace deck (z = 12.2 .. 15.5 m) with glass balustrade & roof deck
    """
    k = ArchKit("skyline_podium_base")
    w, d = 38.0, 30.0

    # Buried foundation (-4.0 .. 0.0 m) + raised granite/limestone plaza plinth (0.0 .. 0.65 m)
    k.box("concrete_abutment", (0.0, 0.0, -2.0), (w + 2.0, d + 2.0, 4.0))
    k.box("limestone_trim", (0.0, 0.0, 0.325), (w + 1.4, d + 1.4, 0.65))
    # Broad front plaza entrance steps (-Y face)
    k.box("limestone_trim", (0.0, -d * 0.5 - 1.05, 0.22), (12.0, 0.90, 0.44))
    k.box("limestone_trim", (0.0, -d * 0.5 - 1.80, 0.11), (12.6, 0.70, 0.22))

    # 3-Storey Glazed Curtain-Wall Atrium Base (z = 0.65 .. 12.20 m)
    z0, z1 = 0.65, 12.20
    h = z1 - z0
    zc = 0.5 * (z0 + z1)
    k.box("glass_curtain", (0.0, 0.0, zc), (w - 0.6, d - 0.6, h))

    # Subtle recessed warm-amber lobby glow behind the lower ground-floor glass
    k.box("warm_glass_emissive", (0.0, -d * 0.5 + 0.55, 3.20), (w - 6.0, 0.12, 4.20))

    # Structural limestone & dark steel colonnade piers around all 4 facades
    n_x = 9
    for i in range(n_x):
        px = -w * 0.5 + w * (i / (n_x - 1))
        pw = 1.25 if i in (0, n_x - 1) else 0.72
        for sy in (-1.0, 1.0):
            k.box("limestone_trim", (px, sy * (d * 0.5), zc), (pw, 0.95, h))
    n_y = 7
    for i in range(1, n_y - 1):
        py = -d * 0.5 + d * (i / (n_y - 1))
        for sx in (-1.0, 1.0):
            k.box("limestone_trim", (sx * (w * 0.5), py, zc), (0.95, 0.72, h))

    # Horizontal steel floor spandrel bands (floors 2 & 3) + heavy limestone cornice cap
    for fz in (5.2, 8.7):
        k.box("steel_riveted", (0.0, 0.0, fz), (w + 0.18, d + 0.18, 0.58))
    k.box("limestone_trim", (0.0, 0.0, z1 + 0.35), (w + 0.85, d + 0.85, 0.75))

    # Cantilevered Steel-and-Glass Main Entrance Canopy on -Y Street Facade (z = 4.65 m)
    can_w = 10.6
    can_d = 3.20
    can_yc = -d * 0.5 - can_d * 0.5
    k.box("steel_riveted", (0.0, can_yc, 4.65), (can_w, can_d, 0.24))
    k.box("glass_curtain", (0.0, can_yc, 4.78), (can_w - 0.5, can_d - 0.4, 0.08))
    # Diagonal steel tension rods suspending the entrance canopy
    for rx in (-4.4, -1.5, 1.5, 4.4):
        k.cyl(
            "steel_iron_railing",
            (rx, -d * 0.5 - 0.15, 7.60),
            (rx, -d * 0.5 - can_d + 0.35, 4.76),
            0.045,
            0.045,
            seg=6,
        )
    # Revolving-door entry frame under canopy
    for dx in (-2.4, 2.4):
        k.box("steel_iron_railing", (dx, -d * 0.5 - 0.20, 2.40), (0.22, 0.65, 3.50))

    # 4th-Storey Setback Glass Terrace & Flat Tower-Seat Roof Deck (z = 12.55 .. 15.55 m)
    tw, td = w - 3.6, d - 3.6
    k.box("glass_curtain", (0.0, 0.0, 14.05), (tw, td, 3.00))
    k.box("steel_riveted", (0.0, 0.0, 15.40), (tw + 0.40, td + 0.40, 0.45))
    k.box("tar_roof", (0.0, 0.0, 15.60), (tw - 0.30, td - 0.30, 0.10))

    # Perimeter glass-and-steel safety balustrade around the 4th-floor setback terrace
    bal_z = 13.15
    k.box("glass_curtain", (0.0, -d * 0.5 + 0.15, bal_z), (w - 0.4, 0.08, 1.15))
    k.box("glass_curtain", (0.0, d * 0.5 - 0.15, bal_z), (w - 0.4, 0.08, 1.15))
    k.box("steel_riveted", (0.0, -d * 0.5 + 0.15, bal_z + 0.60), (w - 0.3, 0.14, 0.08))
    k.box("steel_riveted", (0.0, d * 0.5 - 0.15, bal_z + 0.60), (w - 0.3, 0.14, 0.08))
    for sx in (-1.0, 1.0):
        k.box("glass_curtain", (sx * (w * 0.5 - 0.15), 0.0, bal_z), (0.08, d - 0.4, 1.15))
        k.box("steel_riveted", (sx * (w * 0.5 - 0.15), 0.0, bal_z + 0.60), (0.14, d - 0.3, 0.08))

    return k


BUILDERS = {
    "tower_crane": build_tower_crane,
    "landmark_spire_tower": build_landmark_spire_tower,
    "skyline_podium_base": build_skyline_podium_base,
}


def main():
    ap = argparse.ArgumentParser(
        description="Build Chicago Tower Crane, Landmark Spire & Podium Base glTF PBR kit"
    )
    ap.add_argument("--out", default="assets/chicago_skyline_props")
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
            f"chicago_skyline_props: {name:24s} {verts:6d}v {tris:6d}t "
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
                built["tower_crane"],
                mat_cache,
                cam_pos=(56.0, -95.0, 48.0),
                target=(12.0, 0.0, 42.0),
                label="Working-City Lattice Tower Crane (72m mast, 48m jib)",
            ),
            render_kit_preview(
                built["landmark_spire_tower"],
                mat_cache,
                cam_pos=(160.0, -340.0, 145.0),
                target=(0.0, 0.0, 140.0),
                label="Landmark Stepped-Top Spire Tower (280m)",
            ),
            render_kit_preview(
                built["skyline_podium_base"],
                mat_cache,
                cam_pos=(36.0, -48.0, 18.0),
                target=(0.0, 0.0, 7.5),
                label="Glazed Tower Podium Base (38m x 30m x 15.5m, 3-4 storeys)",
            ),
            render_kit_preview(
                built["landmark_spire_tower"],
                mat_cache,
                cam_pos=(-150.0, -310.0, 185.0),
                target=(0.0, 0.0, 175.0),
                sky_top=(0.12, 0.18, 0.34),
                sky_bot=(0.38, 0.36, 0.48),
                dusk=True,
                label="Landmark Spire Tower - Dusk Crown & Spire Silhouette",
            ),
        ]
        prev = os.path.join(args.out, "chicago_skyline_props_preview.png")
        stitch_grid(views, cols=2).save(prev)
        print(f"Rendered preview: {prev}", flush=True)


if __name__ == "__main__":
    main()
