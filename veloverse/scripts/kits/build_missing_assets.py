"""Build standalone world assets and render the exported glTFs in Blender. See kits/README.md."""

import argparse
import importlib.util
import random
import sys
from math import cos, sin, tau
from pathlib import Path

import bpy
import numpy as np
from mathutils import Vector
from PIL import Image, ImageDraw

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
_spec = importlib.util.spec_from_file_location("scratch", HERE.parent / "scratch.py")
scratch = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(scratch)
from background_life import figures  # noqa: E402
from build_chicago_walkups_kit import build_rooftop_hvac_cluster, build_rooftop_water_tower  # noqa: E402
from kit_pbr import ArchKit, make_pbr_material  # noqa: E402


def spray():
    """One cutout per twig: lateral shoots with feathered, staggered tips."""
    rng = random.Random(861)
    im = Image.new("RGBA", (512, 512), (42, 79, 61, 0))
    pen = ImageDraw.Draw(im)
    pen.line((4, 256, 494, 256), (83, 61, 44), 6)
    for side in (-1, 1):
        for i in range(18):
            x = 12 + i * 26
            reach = min(205, (493 - x) * 1.4, 60 + 5 * x) * rng.uniform(0.58, 1)
            dx = min(486 - x, reach * rng.uniform(0.42, 0.83))
            dy = reach * side
            pen.line((x, 256, x + dx, 256 + dy), (58, 73, 46), 4)
            for j in range(17):
                t = j / 17
                a = x + t * dx
                b = 256 + t * dy
                f = rng.uniform(0.68, 1.15) * (0.84 + 0.32 * t)
                color = (int(76 * f), int(123 * f), int(88 * f))
                for sign in (-1, 1):
                    u = a + dx * 0.09 + sign * rng.uniform(6, 25)
                    v = b + dy * 0.09 - sign * side * 7
                    pen.line((a, b, u, v), color, 4)
                    for _ in range(5):
                        pen.line(
                            (u, v, u + rng.uniform(-9, 12), v + side * rng.uniform(2, 13)), color, 2
                        )
    mat = make_pbr_material("spruce_needles", 512)
    mat.albedo_rgb = np.asarray(im)
    mat.double_sided = True
    return mat


def tuft(leaves, root, axis, wing, lod):
    """A small hanging spray, bowed along the midrib near the observer."""
    n = tuple(axis.cross(wing).normalized())
    steps = 1 if lod else 4
    for j in range(steps):
        points = []
        uv = []
        for index, side in ((j, -1), (j + 1, -1), (j + 1, 1), (j, 1)):
            f = index / steps
            p = root + axis * f + wing * side * (1 - 0.55 * f)
            p.z -= axis.length * 0.24 * f * (1 - f)
            points.append(tuple(p))
            uv.append((f, (1 + side) / 2))
        for a, b, c in ((0, 1, 2), (0, 2, 3)):
            leaves.add_tri(points[a], points[b], points[c], n, n, n, uv[a], uv[b], uv[c])


def spruce(name, height, radius, skirt, seed, lod):
    k = ArchKit(name + ("_lod1" if lod else ""))
    k.cyl("boards_timber", (0, 0, 0), (0, 0, height), height * 0.017, 0.01, seg=8 if lod else 14)
    leaves = k.part("spruce_needles")
    rng = random.Random(seed)
    up = Vector((0, 0, 1))
    # Whorls tighten vertically at the apex. Keep the seed stream, spray anchors,
    # texture and orientations identical at both distances.
    levels = max(29, round(height * 1.8 + 10))
    for level in range(levels):
        t = 1 - (1 - level / levels) ** 1.7
        z = skirt + (height - skirt) * t
        phase = level * 2.4 + rng.uniform(-0.24, 0.24)
        count = 9 if t < 0.8 else 7
        span = radius * (1 - t) ** 0.77 * rng.uniform(0.95, 1.035)
        for i in range(count):
            angle = phase + tau * (i + rng.uniform(-0.12, 0.12)) / count
            radial = Vector((cos(angle), sin(angle), 0))
            across = up.cross(radial)
            length = span * rng.uniform(0.89, 1.04)
            rise = 0.26 * t**4 + rng.uniform(-0.23, -0.025)
            step = (height - skirt) * 1.7 * (1 - t) ** 0.41 / levels
            start = up * (z + step * ((i + 0.5) / count - 0.5 + rng.uniform(-0.16, 0.16)))
            # A dipping branch with a turned-up growing tip.
            spine = [
                start + length * (radial * f + up * (rise * f - 0.4 * f * (1 - f)))
                for f in (0, 0.33, 0.67, 1)
            ]
            if not lod:
                for j in range(3):
                    k.cyl(
                        "boards_timber",
                        spine[j],
                        spine[j + 1],
                        length * (0.016 - 0.005 * j),
                        length * (0.011 - 0.005 * j),
                        seg=5,
                        cap=False,
                    )
            for j in range(6):
                f = 0.04 + 0.164 * j
                anchor = spine[int(f * 3)].lerp(spine[int(f * 3) + 1], f * 3 % 1)
                for side in (-1, 1):
                    reach = length * (0.39 - 0.18 * f) * rng.uniform(0.8, 1.13)
                    drop = rng.uniform(0.45, 1.18) + t * min(1.8, step / reach)
                    axis = reach * (
                        radial * 0.65 + side * across * rng.uniform(0.44, 0.9) - up * drop
                    )
                    wing = (
                        axis.normalized().cross(radial + up * rng.uniform(-0.5, 0.9)).normalized()
                    )
                    tuft(leaves, anchor, axis, wing * reach * 0.53, lod)
            # Dense growing tips continue the cone above the last full branch.
            for wing in (across, up):
                tuft(
                    leaves,
                    spine[2],
                    spine[3] - spine[2] + (radial * 0.036 - up * 0.09) * length,
                    wing * 0.082 * length,
                    lod,
                )
    return k


def conifers():
    for spec in (
        ("spruce_valley", 13, 2.63, 1.85, 71),
        ("spruce_ridge", 17, 2.84, 1.98, 99),
        ("spruce_young", 7, 1.38, 1.02, 51),
    ):
        for lod in (False, True):
            yield spruce(*spec, lod)


IRON = "steel_iron_railing"
ZINC = "metal_hvac"


def rack():
    k = ArchKit("bike_rack")
    for y in (-0.8, 0, 0.8):
        for side in (-1, 1):
            x = 0.42 * side
            k.cyl(IRON, (x, y, 0), (x, y, 0.018), 0.086, seg=20)
            for i in range(3):
                a = tau * i / 3
                u, v = x + 0.059 * cos(a), y + 0.059 * sin(a)
                k.cyl(ZINC, (u, v, 0.018), (u, v, 0.03), 0.011, seg=6)
            k.cyl(IRON, (x, y, 0.018), (x, y, 0.72), 0.028)
            for i in range(8):

                def bend(j, side=side, y=y):
                    return (
                        side * (0.29 + 0.13 * cos(j * tau / 32)),
                        y,
                        0.72 + 0.13 * sin(j * tau / 32),
                    )

                k.cyl(IRON, bend(i - 0.12), bend(i + 1.12), 0.028)
        k.cyl(IRON, (-0.29, y, 0.85), (0.29, y, 0.85), 0.028)
        k.cyl(IRON, (-0.42, y, 0.5), (0.42, y, 0.5), 0.017)
    return k


def lantern():
    k = ArchKit("trail_lamp")
    for lo, hi, r, s in [
        (0, 0.09, 0.22, 0.22),
        (0.09, 0.21, 0.2, 0.15),
        (0.21, 0.68, 0.15, 0.13),
        (0.68, 0.77, 0.16, 0.10),
        (0.77, 3.62, 0.092, 0.06),
        (3.62, 3.71, 0.1, 0.1),
        (3.71, 3.94, 0.09, 0.28),
        (3.94, 3.99, 0.31, 0.31),
        (4.56, 4.62, 0.42, 0.42),
        (4.62, 4.86, 0.4, 0.065),
        (4.86, 4.99, 0.065, 0.012),
    ]:
        k.cyl(IRON, (0, 0, lo), (0, 0, hi), r, s, seg=24)
    k.cyl("warm_glass_emissive", (0, 0, 3.99), (0, 0, 4.56), 0.238, 0.324, seg=8, smooth=False)
    for i in range(8):
        x, y = cos(i * tau / 8), sin(i * tau / 8)
        k.cyl(IRON, (0.24 * x, 0.24 * y, 3.98), (0.33 * x, 0.33 * y, 4.57), 0.018)
        k.cyl(IRON, (0.143 * x, 0.143 * y, 0.21), (0.124 * x, 0.124 * y, 0.69), 0.015)
    return k


def vent():
    k = ArchKit("roof_vent")
    k.box("tar_roof", (0, 0, 0.035), (1, 1, 0.07))
    k.box(ZINC, (0, 0, 0.22), (0.78, 0.78, 0.32))
    k.box(ZINC, (0, 0, 0.38), (0.86, 0.86, 0.06))
    k.cyl(IRON, (0, 0, 0.41), (0, 0, 0.83), 0.32, seg=32)
    for i in range(5):
        z = 0.41 + i * 0.076
        k.cyl(ZINC, (0, 0, z), (0, 0, z + 0.06), 0.46, 0.33, seg=32, cap=False)
    k.cyl(ZINC, (0, 0, 0.79), (0, 0, 0.86), 0.54, seg=32)
    k.cyl(ZINC, (0, 0, 0.86), (0, 0, 0.99), 0.54, 0.16, seg=32)
    for x in (-0.34, 0.34):
        for y in (-0.34, 0.34):
            k.box(IRON, (x, y, 0.6), (0.036, 0.036, 0.4))
    return k


def city():
    yield rack()
    yield vent()
    yield lantern()
    yield build_rooftop_water_tower()
    plant = build_rooftop_hvac_cluster()
    for i in range(11):
        plant.box(ZINC, (-0.65, -0.978, 0.52 + i * 0.08), (1.74, 0.06, 0.025), rot=(24, 0, 0))
    for x, z in ((-1.2, 1.89), (-0.1, 1.89), (1.45, 1.28)):
        for i in range(8):
            plant.box(ZINC, (x, 0, z), (0.72, 0.012, 0.014), rot=(0, 0, i * 22.5))
        plant.cyl(ZINC, (x, 0, z - 0.025), (x, 0, z + 0.02), 0.095, seg=16)
    yield plant


def panel(path, size, angle):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    scene = bpy.context.scene
    scene.render.engine = "CYCLES"
    scene.cycles.samples = 12
    scene.cycles.transparent_max_bounces = 48
    scene.cycles.use_denoising = True
    scene.render.resolution_x, scene.render.resolution_y = size
    scene.render.resolution_percentage = 100
    scene.world = bpy.data.worlds.new("Sky")
    scene.world.use_nodes = True
    scene.world.node_tree.nodes["Background"].inputs[0].default_value = (0.75, 0.84, 1, 1)
    bpy.ops.import_scene.gltf(filepath=str(path))
    obj = next(o for o in scene.objects if o.type == "MESH")
    bpy.ops.object.camera_add()
    cam = scene.camera = bpy.context.object
    cam.data.type = "ORTHO"
    q = Vector(angle).to_track_quat("Z", "Y")
    cam.rotation_euler = q.to_euler()
    points = np.array([tuple(q.inverted() @ (obj.matrix_world @ v.co)) for v in obj.data.vertices])
    center = Vector((points.min(0) + points.max(0)) * 0.5)
    cam.location = q @ (center + Vector((0, 0, 40)))
    w, h = size
    dx, dy, _ = np.ptp(points, axis=0)
    cam.data.ortho_scale = max(dx / w, dy / h) * max(w, h) * 1.13
    bpy.ops.mesh.primitive_plane_add(size=2000)
    bpy.ops.object.light_add(type="SUN")
    sun = bpy.context.object
    sun.rotation_euler = Vector((0.6, 0.55, -1)).to_track_quat("-Z", "Y").to_euler()
    sun.data.energy = 3.6
    sun.data.angle = 0.18
    temp = path.with_suffix(".png")
    scene.render.filepath = str(temp)
    bpy.ops.render.render(write_still=True)
    with Image.open(temp) as image:
        result = image.convert("RGB")
    temp.unlink()
    return result


def build(out, title, kits, layout, cache, render):
    sheet = Image.new("RGB", (1600, 900), "#182833")
    for kit, (x, y, w, h, angle) in zip(kits, layout, strict=True):
        path = out / f"feat_{kit.name}.gltf"
        kit.write_gltf(str(path), tex_size=128, mat_cache=cache)
        if render:
            sheet.paste(panel(path, (w - 4, h - 40), angle), (x + 2, y + 2))
            ImageDraw.Draw(sheet).text(
                (x + 14, y + h - 31), kit.name.replace("_", " ").upper(), fill="white", font_size=19
            )
    if render:
        sheet.save(out / f"{title}.png")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", type=Path, default=Path(scratch.scratch_path("missing-assets")))
    parser.add_argument("--render", action="store_true")
    parser.add_argument("--only", choices=("conifers", "background"))
    opts = parser.parse_args(sys.argv[sys.argv.index("--") + 1 :])
    out = opts.out.resolve()
    out.mkdir(exist_ok=True, parents=True)
    layout = [
        (x, y, w, 450, (0, -1, 0.035))
        for x, w in ((0, 533), (533, 534), (1067, 533))
        for y in (0, 450)
    ]
    if opts.only != "background":
        build(out, "conifers", conifers(), layout, {"spruce_needles": spray()}, opts.render)
    if opts.only == "conifers":
        return
    if not opts.only:
        angle = (0.66, -1, 0.52)
        build(
            out,
            "street",
            city(),
            [
                (0, 0, 545, 450, angle),
                (0, 450, 545, 450, angle),
                (545, 0, 240, 900, (0.4, -1, 0.13)),
                (785, 0, 385, 900, (0.48, -1, 0.24)),
                (1170, 0, 430, 900, angle),
            ],
            {},
            opts.render,
        )

    cache = {}
    build(
        out,
        "background",
        figures(cache),
        [
            (0, 0, 700, 450, (0.42, -1, 0.16)),
            (0, 450, 700, 450, (0.65, -1, 0.16)),
            (700, 0, 450, 900, (0.68, -1, 0.1)),
            (1150, 0, 450, 900, (0.44, 1, 0.1)),
        ],
        cache,
        opts.render,
    )


if __name__ == "__main__":
    main()
