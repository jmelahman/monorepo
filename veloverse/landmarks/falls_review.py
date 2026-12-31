"""Daylight FBX review, including terrain occlusion and a dry cliff."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parent))
from waterfall import AXES, ORIGIN, POOL


def material(name):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    return m.node_tree.nodes, m.node_tree.links.new, m.node_tree.nodes.get("Principled BSDF"), m


def shader(obj, slot, label):
    nodes, link, p, m = material(label + "Surface")

    def texture(name):
        tex = nodes.new("ShaderNodeTexImage")
        tex.image = bpy.data.images.load(str(out / name), check_existing=True)
        if name != label + ".png":
            tex.image.colorspace_settings.name = "Non-Color"
        return tex.outputs[0]

    link(texture(label + ".png"), p.inputs["Base Color"])
    normal = nodes.new("ShaderNodeNormalMap")
    link(texture(label + "_N.png"), normal.inputs["Color"])
    link(normal.outputs[0], p.inputs["Normal"])
    channels = nodes.new("ShaderNodeSeparateColor")
    link(texture(label + "_ORM.png"), channels.inputs[0])
    link(channels.outputs[1], p.inputs["Roughness"])
    obj.data.materials[slot] = m


def studio():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 5
    sc.cycles.transparent_max_bounces = 32
    sc.cycles.use_denoising = True
    sc.render.resolution_x = 1920
    sc.render.resolution_y = 1080
    sc.render.resolution_percentage = 100
    sc.world = bpy.data.worlds.new("Day")
    sc.world.use_nodes = True
    nodes = sc.world.node_tree.nodes
    sky = nodes.new("ShaderNodeTexSky")
    sky.sun_elevation = 0.59
    sky.sun_rotation = 2.36
    sky.sun_size = 0.038
    bg = nodes.get("Background")
    sc.world.node_tree.links.new(sky.outputs[0], bg.inputs[0])
    bg.inputs[1].default_value = 0.26
    sc.view_settings.look = "AgX - Medium High Contrast"
    sc.view_settings.exposure = -2.35
    bpy.ops.object.camera_add()
    sc.camera = bpy.context.object
    sc.camera.data.clip_end = 8000
    return sc


args = sys.argv[sys.argv.index("--") + 1 :]
out = Path(args[0])
plan = Path(args[1])
scan = Path.home() / ".cache/veloverse/fab_prep/coast/granite_cliff_rivav"
bpy.ops.wm.read_factory_settings(use_empty=True)
scene = studio()
objects = []
for suffix in ("", "_LOD1", "_LOD2"):
    pair = []
    for name in ["FallsRock", "FallsWater"]:
        bpy.ops.import_scene.fbx(filepath=str(out / (name + suffix + ".fbx")))
        (obj,) = bpy.context.selected_objects
        pair.append(obj)
        if name == "FallsRock":
            shader(obj, 0, "Granite")
        else:
            nodes, link, p, m = material("Spray")
            tex = nodes.new("ShaderNodeTexImage")
            tex.image = bpy.data.images.load(str(out / "Cascade.png"), check_existing=True)
            link(tex.outputs[0], p.inputs["Base Color"])
            link(tex.outputs["Alpha"], p.inputs["Alpha"])
            normal = nodes.new("ShaderNodeNormalMap")
            ripples = nodes.new("ShaderNodeTexImage")
            ripples.image = bpy.data.images.load(str(out / "Cascade_N.png"), check_existing=True)
            ripples.image.colorspace_settings.name = "Non-Color"
            link(ripples.outputs[0], normal.inputs["Color"])
            link(normal.outputs[0], p.inputs["Normal"])
            p.inputs["Roughness"].default_value = 0.19
            obj.data.materials[0] = m
    objects.append(pair)


def shoot(name, eye, target, lens, level=0):
    if name not in args and "all" not in args:
        return
    for i, (rock, water) in enumerate(objects):
        rock.hide_render = i != level
        water.hide_render = i != level or name == "dry"
    cam = scene.camera
    cam.location = eye
    cam.data.lens = lens
    cam.rotation_euler = (Vector(target) - Vector(eye)).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / (name + ".png"))
    bpy.ops.render.render(write_still=True)


bpy.ops.mesh.primitive_plane_add(size=10000, location=(0, 0, 5))
floor = bpy.context.object
nodes, link, p, m = material("Earth")
p.inputs["Base Color"].default_value = (0.125, 0.113, 0.08, 1)
floor.data.materials.append(m)
# Close diagnostics are 1.55 m above basin datum, not possible road positions.
for d, lens, height in [(5, 21, 28), (15, 19, 33), (50, 15, 49)]:
    shoot(f"front_{d}", (-5, -16 - d, POOL + 1.55), (-5, -16, height), lens)
for d, lens in [(150, 28), (300, 42), (1000, 55)]:
    shoot(f"front_{d}", (-5, -16 - d, 6.55), (-3, 2, 49), lens)
shoot("left", (-222, 8, 32), (0, 12, 48), 32)
shoot("right", (222, 8, 32), (0, 12, 48), 32)
shoot("above", (-136, -160, 183), (0, 12, 52), 37)
shoot("back", (0, 258, 149), (0, 25, 48), 35)
shoot("lip", (-25, -13, 104), (-4, 13, 77), 28)
shoot("basin", (10, -49, 36), (-4, -16, 27), 31)
for level, screen in enumerate((0.19, 0.078), 1):
    rock = objects[0][0]
    center = sum((Vector(p) for p in rock.bound_box), Vector()) / 8
    radius = max((v.co - center).length for v in rock.data.vertices)
    d = radius * 16 / 9 / screen
    print("switch", level, d, flush=True)
    shoot(f"lod{level}", center + Vector((0, -d, 0)), center, 18, level)

eyes = json.loads((out / "eyes.json").read_text())
if "compare" in args or "all" in args:
    bpy.ops.import_scene.fbx(filepath=str(next((scan / "mesh").glob("*.fbx"))))
    (ref,) = bpy.context.selected_objects
    nodes, link, p, m = material("Vael")
    tex = nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.load(str(scan / "D.png"))
    link(tex.outputs[0], p.inputs["Base Color"])
    ref.data.materials.clear()
    ref.data.materials.append(m)
    ref.scale *= 2.5
    bpy.context.view_layer.update()
    box = [ref.matrix_world @ Vector(v) for v in ref.bound_box]
    mid = sum(box, Vector()) / 8
    ref.location += Vector((73 - mid.x, -6 - mid.y, 4 - min(v.z for v in box)))
    shoot("compare", eyes["nearest_clear"], (21, 4, 48), 27)
    ref.hide_render = True


def valley():
    info = json.loads((plan / "info.json").read_text())
    n = info["size"]
    step = info["spacing"] / 100
    h = (
        (np.fromfile(plan / "height.r16", "<u2").reshape(n, n).astype(float) - 32768)
        * info["z_scale"]
        / 12800
    )
    j, i = np.mgrid[1440:1730, 950:1260]
    pts = (np.stack([(i - n // 2) * step, (j - n // 2) * step, h[j, i]], axis=-1) - ORIGIN) @ AXES
    ids = np.arange(i.size).reshape(i.shape)
    a, b, c, d = ids[:-1, :-1], ids[:-1, 1:], ids[1:, 1:], ids[1:, :-1]
    mesh = bpy.data.meshes.new("Ground")
    mesh.from_pydata(
        pts.reshape(-1, 3).tolist(),
        [],
        np.stack([a, b, c, a, c, d], axis=-1).reshape(-1, 3).tolist(),
    )
    mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
    land = bpy.data.objects.new("Vael plan", mesh)
    bpy.context.collection.objects.link(land)
    nodes, link, p, m = material("Slope")
    uv = nodes.new("ShaderNodeTexCoord")
    scale = nodes.new("ShaderNodeVectorMath")
    scale.operation = "SCALE"
    scale.inputs["Scale"].default_value = 0.041
    link(uv.outputs["Object"], scale.inputs[0])
    tex = nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.load(str(scan / "D.png"), check_existing=True)
    tex.projection = "BOX"
    tex.projection_blend = 0.36
    link(scale.outputs[0], tex.inputs[0])
    mix = nodes.new("ShaderNodeMixRGB")
    mix.inputs[2].default_value = (0.097, 0.118, 0.037, 1)
    link(tex.outputs[0], mix.inputs[1])
    separate = nodes.new("ShaderNodeSeparateXYZ")
    link(nodes.new("ShaderNodeNewGeometry").outputs["Normal"], separate.inputs[0])
    ramp = nodes.new("ShaderNodeMapRange")
    ramp.inputs[1].default_value = 0.57
    ramp.inputs[2].default_value = 0.94
    link(separate.outputs[2], ramp.inputs[0])
    link(ramp.outputs[0], mix.inputs[0])
    link(mix.outputs[0], p.inputs["Base Color"])
    mesh.materials.append(m)
    floor.hide_render = True
    for name, eye in eyes.items():
        shoot(name, eye, (-4, 3, 52), 29 if name in ("road", "nearest_clear", "approach") else 35)
    shoot("dry", eyes["approach"], (-4, 3, 52), 29)
    shoot("join", (-105, -147, 198), (0, 10, 58), 32)
    shoot("headwall", (-6, 100, 218), (-6, 46, 83), 34)


if any(v in args for v in (*eyes, "dry", "join", "headwall", "all")):
    valley()
