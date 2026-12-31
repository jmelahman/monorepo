"""Cycles contact review, from the shipped FBX and maps. No world assets are written."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

args = sys.argv[sys.argv.index("--") + 1 :]
out = Path(args[0])
west = "--west" in args
cliff = "--cliff" in args
river = "--river" in args
stone = "--stone" in args
if stone:
    stem, water_z = "StoneRiver", -5
elif river:
    stem, water_z = "RiverTruss", -5
elif cliff:
    stem, water_z = "CliffArch", -22
elif west:
    stem, water_z = "WestSound", -19.22
else:
    stem, water_z = "EastSound", -19.95
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.import_scene.fbx(filepath=str(out / (stem + ".fbx")))
(obj,) = bpy.context.scene.objects
scene = bpy.context.scene
scene.render.engine = "CYCLES"
scene.cycles.samples = 12
scene.cycles.max_bounces = 4
scene.cycles.use_denoising = True
scene.render.resolution_x = 1920
scene.render.resolution_y = 1080
scene.render.resolution_percentage = 100
scene.world = bpy.data.worlds.new("Sound")
scene.world.use_nodes = True
sky = scene.world.node_tree.nodes["Background"]
nodes = scene.world.node_tree.nodes
link = scene.world.node_tree.links.new
dirn = nodes.new("ShaderNodeTexCoord")
sep = nodes.new("ShaderNodeSeparateXYZ")
link(dirn.outputs["Normal"], sep.inputs[0])
gradient = nodes.new("ShaderNodeValToRGB")
invert = nodes.new("ShaderNodeMath")
invert.operation = "MULTIPLY"
invert.inputs[1].default_value = -1
link(sep.outputs[2], invert.inputs[0])
link(invert.outputs[0], gradient.inputs[0])
gradient.color_ramp.elements[1].position = 0.32
link(gradient.outputs[0], sky.inputs[0])


def shader(m):
    m.use_nodes = True
    return m.node_tree.nodes.new, m.node_tree.links.new, m.node_tree.nodes["Principled BSDF"].inputs


for m in obj.data.materials:
    new, link, p = shader(m)
    if m.name == "Beacon":
        p["Base Color"].default_value = (1, 0.01, 0.004, 1)
        p["Emission Color"].default_value = (1, 0.01, 0.004, 1)
        p["Emission Strength"].default_value = 35
        continue
    if m.name in ["Iron", "Brass", "Lantern"]:
        p["Base Color"].default_value = {
            "Iron": (0.024, 0.047, 0.049, 1),
            "Brass": (0.56, 0.29, 0.086, 1),
            "Lantern": (0.94, 0.65, 0.34, 1),
        }[m.name]
        p["Metallic"].default_value = 0.78 if m.name != "Lantern" else 0
        p["Roughness"].default_value = 0.32
        if m.name == "Lantern":
            p["Emission Color"].default_value = (1, 0.43, 0.11, 1)
            emission = p["Emission Strength"]
        continue

    def tex(suffix, new=new, m=m):
        t = new("ShaderNodeTexImage")
        t.image = bpy.data.images.load(str(out / (m.name + suffix + ".png")))
        if suffix:
            t.image.colorspace_settings.name = "Non-Color"
        return t.outputs[0]

    link(tex(""), p["Base Color"])
    normal = new("ShaderNodeNormalMap")
    link(tex("_N"), normal.inputs["Color"])
    link(normal.outputs[0], p["Normal"])
    split = new("ShaderNodeSeparateColor")
    link(tex("_ORM"), split.inputs[0])
    link(split.outputs[2], p["Metallic"])
    link(split.outputs[1], p["Roughness"])

bpy.ops.mesh.primitive_plane_add(size=12000, location=(0, 0, water_z))
sea = bpy.context.object
water = bpy.data.materials.new("Water")
sea.data.materials.append(water)
new, link, p = shader(water)
p["Base Color"].default_value = (0.009, 0.057, 0.075, 1)
p["Roughness"].default_value = 0.18
p["IOR"].default_value = 1.34
noise = new("ShaderNodeTexNoise")
noise.inputs["Scale"].default_value = 0.65
noise.inputs["Detail"].default_value = 5
coord = new("ShaderNodeTexCoord")
link(coord.outputs["Object"], noise.inputs[0])
bump = new("ShaderNodeBump")
bump.inputs["Distance"].default_value = 0.085
link(noise.outputs[0], bump.inputs["Height"])
link(bump.outputs[0], p["Normal"])


def aim(o, target):
    o.rotation_euler = (Vector(target) - o.location).to_track_quat("-Z", "Y").to_euler()


bpy.ops.object.light_add(type="SUN", location=(-40, -65, 42))
sun = bpy.context.object
aim(sun, (0, 0, 0))
sun.data.angle = 0.075
sun.data.color = (1, 0.82, 0.62)
lamps = []
profile = json.loads((out / "profile.json").read_text())
if river or cliff or stone:
    if stone:
        stations = (-9.9, -4.95, 0, 4.95, 9.9)
        offset, height, power = 2.53, 0.48, 6
    elif river:
        stations = (-9.6, -3.2, 3.2, 9.6)
        offset, height, power = 2.06, 2.12, 115
    else:
        stations = range(-42, 43, 6)
        offset, height, power = 2.42, 1.12, 36
    for x in stations:
        for s in (-1, 1):
            bpy.ops.object.light_add(type="POINT", location=(x, s * offset, height))
            light = bpy.context.object.data
            light.color = (1, 0.46, 0.14)
            light.shadow_soft_size = 0.14
            lamps.append((light, power))
elif west:
    for x in range(-600, 601, 30):
        for side in (-1, 1):
            if abs(x) == 330:
                for face in (-1, 1):
                    for height in (0, 30, 62):
                        bpy.ops.object.light_add(
                            type="SPOT", location=(x + face * 5.2, 6 * side, height)
                        )
                        wash = bpy.context.object
                        aim(wash, (x + face * 3, 6 * side, height + 13))
                        wash.data.spot_size = 0.94
                        wash.data.spot_blend = 0.88
                        wash.data.color = (1, 0.44, 0.22)
                        lamps.append((wash.data, 10000))
                continue
            bpy.ops.object.light_add(
                type="POINT", location=(x, 2.54 * side, profile[x + 651][2] - 19.22 + 3.22)
            )
            light = bpy.context.object.data
            light.color = (1, 0.56, 0.29)
            light.shadow_soft_size = 0.15
            lamps.append((light, 520))
else:
    for x in range(-60, 61, 24):
        for s in [-1, 1]:
            bpy.ops.object.light_add(
                type="POINT", location=(x, s * 2.64, profile[x + 66][2] - 19.95 + 3.78)
            )
            light = bpy.context.object.data
            light.color = (1, 0.46, 0.14)
            light.shadow_soft_size = 0.42
            lamps.append((light, 620))
            bpy.ops.object.light_add(type="SPOT", location=(x, s * 3.84, -1.69))
            wash = bpy.context.object
            aim(wash, (x, s * 3.29, -8))
            wash.data.spot_size = 1.46
            wash.data.spot_blend = 0.85
            wash.data.color = (1, 0.51, 0.2)
            wash.data.shadow_soft_size = 0.23
            lamps.append((wash.data, 410))
bpy.ops.object.camera_add()
cam = scene.camera = bpy.context.object
if west:
    cam.data.clip_end = 10000
views = (
    [
        ("day", (-908, -445, 173), (-338, 0, 12), 39),
        ("dusk", (-518, -164, 17), (-312, 0, 31), 36),
        ("ride", (-368, -0.85, profile[283][2] - 19.22 + 1.35), (-330, 0, 1.7), 23),
        ("lit", (-353, -0.78, profile[298][2] - 19.22 + 1.35), (-330, 0, 3.6), 19),
        ("soffit", (-381, -6, -16), (-346, 0, -7), 26),
    ]
    if west
    else [
        ("day", (-76, -118, 12), (-6, 0, -8), 35),
        ("dusk", (-57, -48, -13), (-19, 0, -7), 32),
        ("lit", (-63, -1.27, 1.12), (-41, 1, 1.12), 24),
        ("ride", (-56, -1.1, 1.25), (-22, -0.1, 0.64), 26),
        ("soffit", (0, -9, -18), (10, 1, -7), 22),
    ]
)
if stone:
    views = [
        ("day", (-13, -31, 4), (-0.9, 0, -1.55), 36),
        ("dusk", (8, -32, -1), (0.5, 0, -1.65), 37),
        ("ride", (-8.9, -0.65, 1.43), (0, -3.5, 0.21), 19),
        ("lit", (-7.2, -1.2, 1.26), (-2, -2.9, 0.32), 24),
        ("soffit", (-5.6, -6.5, -4.45), (0.5, 0, -1.95), 21),
    ]
elif river:
    views = [
        ("day", (-17, -24, 6), (-1, 0, -1.25), 35),
        ("dusk", (-16, -18, 1.8), (-2, 0, -1.05), 27),
        ("ride", (-9.9, -0.6, 1.43), (-1.8, 0.04, 1.66), 20),
        ("lit", (-6, -1.1, 1.42), (1, 0.12, 1.72), 18),
        ("soffit", (-6, -5, -4.3), (0.4, 0, -0.6), 21),
    ]
elif cliff:
    views = [
        ("day", (-52, -101, 12), (-6, 0, -8), 35),
        ("dusk", (-57, -73, -10), (-12, 0, -8), 30),
        ("ride", (-44, -0.72, 1.42), (-24, 0, 0.55), 25),
        ("lit", (-43, -1.4, 1.41), (-28, 0.5, 0.58), 22),
        ("soffit", (-32, -5, -17), (-15, 0, -6), 21),
    ]
for name, eye, target, lens in views:
    if name not in args:
        continue
    dark = name in ("dusk", "lit")
    sun.data.energy = 0.19 if dark else 4.2
    sky.inputs[1].default_value = 0.31 if dark else 0.85
    horizon, zenith = gradient.color_ramp.elements
    horizon.color = (0.91, 0.48, 0.35, 1) if dark else (0.88, 0.93, 1, 1)
    zenith.color = (0.055, 0.1, 0.31, 1) if dark else (0.19, 0.43, 0.8, 1)
    emission.default_value = 24 if dark else 0.12
    for light, power in lamps:
        light.energy = power if dark else 0
    cam.location = eye
    aim(cam, target)
    cam.data.lens = lens
    scene.render.filepath = str(out / (name + ".png"))
    bpy.ops.render.render(write_still=True)
