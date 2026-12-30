"""Daylight contact views from the exported files. Optional local comparison scan."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]


def material(name):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    return m.node_tree.nodes, m.node_tree.links.new, m.node_tree.nodes.get("Principled BSDF"), m


def stone(obj):
    nodes, link, p, m = material("Rock")

    def texture(name):
        tex = nodes.new("ShaderNodeTexImage")
        tex.image = bpy.data.images.load(str(out / name), check_existing=True)
        if name != "Basalt.png":
            tex.image.colorspace_settings.name = "Non-Color"
        return tex.outputs[0]

    # The metre-scale atlas gets a second, world-space mineral grain
    # at hand distance. Match the importer's centimetre-based noise.
    coord = nodes.new("ShaderNodeTexCoord")
    grit = nodes.new("ShaderNodeTexNoise")
    link(coord.outputs["Object"], grit.inputs["Vector"])
    grit.inputs["Scale"].default_value = 32
    grit.inputs["Detail"].default_value = 3
    gain = nodes.new("ShaderNodeMapRange")
    gain.inputs[3].default_value = 0.4
    gain.inputs[4].default_value = 1.6
    link(grit.outputs[0], gain.inputs[0])
    mix = nodes.new("ShaderNodeMixRGB")
    mix.blend_type = "MULTIPLY"
    mix.inputs[0].default_value = 1
    link(texture("Basalt.png"), mix.inputs[1])
    link(gain.outputs[0], mix.inputs[2])
    link(mix.outputs[0], p.inputs["Base Color"])
    normal = nodes.new("ShaderNodeNormalMap")
    link(texture("Basalt_N.png"), normal.inputs["Color"])
    link(normal.outputs[0], p.inputs["Normal"])
    channels = nodes.new("ShaderNodeSeparateColor")
    link(texture("Basalt_ORM.png"), channels.inputs[0])
    link(channels.outputs[1], p.inputs["Roughness"])
    obj.data.materials[0] = m


def stack(folder):
    bpy.ops.import_scene.fbx(filepath=str(next((folder / "mesh").glob("*.fbx"))))
    (obj,) = bpy.context.selected_objects
    nodes, link, p, m = material("Reference")
    tex = nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.load(str(folder / "D.png"))
    link(tex.outputs[0], p.inputs["Base Color"])
    p.inputs["Roughness"].default_value = 0.78
    obj.data.materials.clear()
    obj.data.materials.append(m)
    obj.scale *= 3.1
    bpy.context.view_layer.update()
    bounds = [obj.matrix_world @ Vector(v) for v in obj.bound_box]
    center = sum(bounds, Vector()) / 8
    obj.location += Vector((79 - center.x, -center.y, 3 - min(v.z for v in bounds)))
    print("stack", obj.dimensions[:])


def studio():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 5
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
    sc.view_settings.exposure = -2.53
    bpy.ops.mesh.primitive_plane_add(size=12000, location=(0, 0, 6))
    nodes, link, p, m = material("Sea")
    p.inputs["Base Color"].default_value = (0.009, 0.064, 0.092, 1)
    p.inputs["Roughness"].default_value = 0.31
    wave = nodes.new("ShaderNodeTexNoise")
    coord = nodes.new("ShaderNodeTexCoord")
    link(coord.outputs["Object"], wave.inputs["Vector"])
    wave.inputs["Scale"].default_value = 1.35
    wave.inputs["Detail"].default_value = 6
    bump = nodes.new("ShaderNodeBump")
    bump.inputs["Distance"].default_value = 0.065
    link(wave.outputs[0], bump.inputs["Height"])
    link(bump.outputs[0], p.inputs["Normal"])
    bpy.context.object.data.materials.append(m)
    bpy.context.object.name = "SeaPlane"
    bpy.ops.object.camera_add()
    sc.camera = bpy.context.object
    sc.camera.data.clip_end = 8000
    return sc


args = sys.argv[sys.argv.index("--") + 1 :]
out = Path(args[0])
bpy.ops.wm.read_factory_settings(use_empty=True)
scene = studio()
objects = []
for suffix in ("", "_LOD1", "_LOD2"):
    bpy.ops.import_scene.fbx(
        filepath=str(out / f"BasaltHeadland{suffix}.fbx"), colors_type="LINEAR"
    )
    (piece,) = bpy.context.selected_objects
    stone(piece)
    objects.append(piece)


def shoot(name, location, target, lens, level=0):
    if name not in args and "all" not in args:
        return
    for i, obj in enumerate(objects):
        obj.hide_render = i != level
    cam = scene.camera
    sky = next(n for n in scene.world.node_tree.nodes if n.type == "TEX_SKY")
    sky.sun_rotation = {"nearest": 3.98, "back": 5.50, "reverse": 0.78}.get(name, 2.36)
    cam.location = location
    cam.data.lens = lens
    cam.rotation_euler = (Vector(target) - cam.location).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / (name + ".png"))
    bpy.ops.render.render(write_still=True)


plan = Path(args[1])
scan = Path(args[2])
eyes = json.loads((out / "eyes.json").read_text())
sea = bpy.data.objects["SeaPlane"]
rock = objects[0]


def distance(eye):
    ok, point, _, _ = rock.closest_point_on_mesh(rock.matrix_world.inverted() @ Vector(eye))
    assert ok
    return (Vector(eye) - rock.matrix_world @ point).length


def landscape():
    info = json.loads((plan / "info.json").read_text())
    origin = np.array(json.loads((out / "origin.json").read_text()))
    step = info["spacing"] / 100
    n = info["size"]
    height = np.fromfile(plan / "height.r16", "<u2").reshape(n, n)
    cx, cy = np.rint(origin[:2] / step).astype(int) + n // 2
    j, i = np.mgrid[cy - 97 : cy + 97, cx - 97 : cx + 97]
    h = (height[j, i].astype(float) - 32768) * info["z_scale"] / 12800
    p = np.stack([(i - n // 2) * step, (j - n // 2) * step, h], axis=-1) - origin
    ids = np.arange(i.size).reshape(i.shape)
    a, b, c, d = ids[:-1, :-1], ids[:-1, 1:], ids[1:, 1:], ids[1:, :-1]
    mesh = bpy.data.meshes.new("Harbour")
    mesh.from_pydata(
        p.reshape(-1, 3).tolist(), [], np.stack([a, b, c, a, c, d], axis=-1).reshape(-1, 3).tolist()
    )
    mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
    land = bpy.data.objects.new("Harbour relief", mesh)
    bpy.context.collection.objects.link(land)
    nodes, link, p, m = material("Coast")
    coord = nodes.new("ShaderNodeTexCoord")
    noise = nodes.new("ShaderNodeTexNoise")
    link(coord.outputs["Object"], noise.inputs["Vector"])
    noise.inputs["Scale"].default_value = 0.28
    noise.inputs["Detail"].default_value = 8
    mix = nodes.new("ShaderNodeMixRGB")
    mix.inputs[1].default_value = (0.04, 0.042, 0.019, 1)
    mix.inputs[2].default_value = (0.25, 0.174, 0.08, 1)
    link(noise.outputs[0], mix.inputs[0])
    link(mix.outputs[0], p.inputs["Base Color"])
    mesh.materials.append(m)
    for name, eye in eyes.items():
        print(name, "closed surface", distance(eye), flush=True)
        shoot(name, eye, (-5, 0, 23), 33 if name == "nearest" else 59)
    land.hide_render = True


if any(name in args for name in (*eyes, "all")):
    landscape()
shoot("waterline", (54, -43, 7.45), (18, 0, 15), 24)
shoot("steps", (56, -24, 24), (17, 0, 10), 36)
for d, lens in [(5, 19), (15, 24), (50, 29), (300, 43)]:
    eye = Vector((-14, -28 - d, 7.55))
    for _ in range(12):
        gap = distance(eye)
        if abs(gap - d) < 0.001:
            break
        eye.y -= d - gap
    print("front", d, gap, eye[:], flush=True)
    assert abs(gap - d) < 0.001
    shoot(f"front_{d}", eye, (-14, -10, 11 if d <= 15 else 22), lens)
shoot("reverse", (105, 107, 45), (0, 0, 21), 40)
shoot("back", (0, 157, 21), (0, 0, 22), 43)
shoot("side", (134, -12, 25), (-5, 0, 21), 41)
shoot("above", (37, -51, 122), (0, 0, 14), 31)
center = sum((Vector(v) for v in rock.bound_box), Vector()) / 8
radius = max((v.co - center).length for v in rock.data.vertices)
for i, screen in enumerate((0.19, 0.078), 1):
    eye = center + Vector((0, -radius * 16 / 9 / screen, 0))
    print("switch", i, distance(eye))
    shoot(f"lod{i}", eye, center, 18, i)
sea.hide_render = True
if "underside" in args or "all" in args:
    bpy.ops.object.light_add(type="AREA", location=(0, 0, -60))
    lamp = bpy.context.object
    lamp.data.energy = 92000
    lamp.data.shape = "DISK"
    lamp.data.size = 70
    lamp.rotation_euler.x = np.pi
    shoot("underside", (36, -85, -112), (0, 0, 8), 36)
    lamp.hide_render = True
sea.hide_render = False
if "compare" in args or "all" in args:
    stack(scan)
    shoot("compare", eyes["reveal"], (24, 0, 21), 40)
