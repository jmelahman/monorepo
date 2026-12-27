"""Daylight contact views from the exported files. Optional local comparison scan."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]


def material(name):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    return m.node_tree.nodes, m.node_tree.links.new, m.node_tree.nodes.get("Principled BSDF"), m


def stone(obj):
    nodes, link, p, m = material("Rock")
    col = nodes.new("ShaderNodeVertexColor")
    col.layer_name = "Stone"
    ch = nodes.new("ShaderNodeSeparateColor")
    link(col.outputs["Color"], ch.inputs[0])
    image = bpy.data.images.load(str(out / "Grain.png"), check_existing=True)

    def mix(a, b, op):
        node = nodes.new("ShaderNodeMixRGB")
        node.blend_type = op
        node.inputs[0].default_value = 1
        link(a, node.inputs[1])
        link(b, node.inputs[2])
        return node.outputs[0]

    total = None
    for i, layer in enumerate(obj.data.uv_layers):
        uv = nodes.new("ShaderNodeUVMap")
        uv.uv_map = layer.name
        sample = nodes.new("ShaderNodeTexImage")
        sample.image = image
        link(uv.outputs[0], sample.inputs[0])
        shade = mix(sample.outputs[0], ch.outputs[i], "MULTIPLY")
        total = shade if total is None else mix(total, shade, "ADD")
    link(mix(total, col.outputs["Alpha"], "MULTIPLY"), p.inputs["Base Color"])
    p.inputs["Roughness"].default_value = 0.76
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
    obj.location += Vector((56 - center.x, -center.y, 1 - min(v.z for v in bounds)))
    print("stack", obj.dimensions[:])


def studio():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 6
    sc.cycles.use_denoising = True
    sc.render.resolution_x = 1200
    sc.render.resolution_y = 750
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
    sc.view_settings.exposure = -1.8
    bpy.ops.mesh.primitive_plane_add(size=12000, location=(0, 0, 3))
    nodes, link, p, m = material("Sea")
    p.inputs["Base Color"].default_value = (0.009, 0.064, 0.092, 1)
    p.inputs["Roughness"].default_value = 0.31
    wave = nodes.new("ShaderNodeTexNoise")
    wave.inputs["Scale"].default_value = 14000
    bump = nodes.new("ShaderNodeBump")
    bump.inputs["Distance"].default_value = 0.12
    link(wave.outputs[0], bump.inputs["Height"])
    link(bump.outputs[0], p.inputs["Normal"])
    bpy.context.object.data.materials.append(m)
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
    bpy.ops.import_scene.fbx(filepath=str(out / f"SeaArch{suffix}.fbx"), colors_type="LINEAR")
    (arch,) = bpy.context.selected_objects
    stone(arch)
    objects.append(arch)


def shoot(name, location, target, lens, level=0):
    for i, obj in enumerate(objects):
        obj.hide_render = i != level
    cam = scene.camera
    sky = next(n for n in scene.world.node_tree.nodes if n.type == "TEX_SKY")
    sky.sun_rotation = 0.78 if name.startswith("back") else 2.36
    cam.location = location
    cam.data.lens = lens
    cam.rotation_euler = (Vector(target) - cam.location).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / (name + ".png"))
    bpy.ops.render.render(write_still=True)


for dist in (139.52, 50, 150, 300):
    road = dist == 139.52
    z = 17.57 if road else 4.55
    for name, (x, y) in {"front": (0, -1), "back": (0, 1), "side": (1, 0)}.items():
        label = name + ("_road" if road else f"_{dist}")
        if label in args or "all" in args:
            shoot(
                label,
                (x * dist, y * dist, z),
                (0, 0, 17),
                19 if dist == 50 else 35,
                1 if dist == 300 else 0,
            )
if "all" in args or "under" in args:
    shoot("under", (1, -5, 4.55), (0, 1, 18), 16)
    shoot("mouth", (0, -15, 4.55), (1, 1, 12), 19)
if "all" in args or "nearest" in args:
    shoot("nearest", (-45.9, -130.85, 19.14), (0, 0, 17), 35)
if "all" in args or "lod" in args:
    shoot("lod2", (0, -650, 4.55), (0, 0, 17), 35, 2)
if "compare" in args:
    stack(Path(args[-1]))
    shoot("compare", (20, -134, 17.57), (20, 0, 17), 35)
