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

    def texture(name):
        tex = nodes.new("ShaderNodeTexImage")
        tex.image = bpy.data.images.load(str(out / name), check_existing=True)
        if name != "Stone.png":
            tex.image.colorspace_settings.name = "Non-Color"
        return tex.outputs[0]

    link(texture("Stone.png"), p.inputs["Base Color"])
    normal = nodes.new("ShaderNodeNormalMap")
    link(texture("Stone_N.png"), normal.inputs["Color"])
    link(normal.outputs[0], p.inputs["Normal"])
    channels = nodes.new("ShaderNodeSeparateColor")
    link(texture("Stone_ORM.png"), channels.inputs[0])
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
    obj.location += Vector((56 - center.x, -center.y, 1 - min(v.z for v in bounds)))
    print("stack", obj.dimensions[:])


def studio():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 6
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


for dist in (117, 50, 300):
    road = dist == 117
    z = 17.57 if road else 4.55
    for name, (x, y) in {"front": (0, -1), "back": (0, 1), "side": (1, 0)}.items():
        label = name + ("_road" if road else f"_{dist}")
        if label in args or "all" in args:
            shoot(
                label,
                (x * dist, y * dist, z),
                (0, 0, 17),
                18 if dist == 50 else 35,
                1 if dist == 300 else 0,
            )
    if "all" in args or "soffit" in args:
        # Low grazing view up the passage, framing its ceiling at each range.
        shoot(
            f"soffit_{dist}",
            (-0.28 * dist, -0.96 * dist, 4.55),
            (1, 0, 16),
            dist * 0.63,  # Telephoto: projected size still calls for LOD0.
        )
if "all" in args or "under" in args:
    shoot("under", (1, -5, 4.55), (0, 1, 18), 16)
    shoot("mouth", (0, -15, 4.55), (1, 1, 12), 19)
if "all" in args or "nearest" in args:
    shoot("nearest", (-50.79, -129.8, 19.31), (0, 0, 17), 35)
if "all" in args or "lod" in args:
    # Projected sphere diameter at 90 degrees horizontal FOV.
    # UE projects along the larger of the two projection scales.
    mesh = objects[0]
    center = sum((Vector(p) for p in mesh.bound_box), Vector()) / 8
    radius = max((v.co - center).length for v in mesh.data.vertices)
    projection = scene.render.resolution_x / scene.render.resolution_y
    for level, screen in enumerate((0.19, 0.078), 1):
        distance = radius * projection / screen
        print(f"LOD{level} switch estimate: {distance:.1f} m")
        shoot(f"lod{level}", (0, -distance, 4.55), (0, 0, 17), 18, level)
if "compare" in args:
    stack(Path(args[-1]))
    shoot("compare", (20, -117, 17.57), (20, 0, 17), 30)
    shoot("compare_50", (20, -50, 4.55), (20, 0, 15), 12)
