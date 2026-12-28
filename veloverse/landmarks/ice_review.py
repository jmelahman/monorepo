"""Daylight contact views from the exported files. Optional local comparison scan."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]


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
bpy.ops.wm.read_factory_settings(use_empty=True)
scene = studio()
objects = []
for suffix in ("", "_LOD1", "_LOD2"):
    bpy.ops.import_scene.fbx(filepath=str(out / f"Glacier{suffix}.fbx"), colors_type="LINEAR")
    (obj,) = bpy.context.selected_objects
    for slot, label in enumerate(("Firn", "Terminus")):
        shader(obj, slot, label)
    objects.append(obj)


def shoot(name, location, target, lens, level=0):
    if name not in args and "all" not in args:
        return
    for i, obj in enumerate(objects):
        obj.hide_render = i != level
    cam = scene.camera
    cam.location = location
    cam.data.lens = lens
    cam.rotation_euler = (Vector(target) - cam.location).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / (name + ".png"))
    bpy.ops.render.render(write_still=True)


bpy.ops.mesh.primitive_plane_add(size=12000, location=(0, 0, 13))
ground = bpy.context.object
nodes, link, p, m = material("Snow")
p.inputs["Base Color"].default_value = (0.59, 0.65, 0.74, 1)
p.inputs["Roughness"].default_value = 0.9
ground.data.materials.append(m)
for d, lens in [(50, 16), (128, 28), (150, 32), (300, 43), (1000, 50)]:
    shoot(
        f"front_{d}", (-20 if d == 50 else 0, -20 - d, 24 if d == 50 else 20.55), (0, -12, 36), lens
    )
shoot("above", (-233, -244, 260), (0, 68, 54), 29)
shoot("left", (-312, 32, 39), (0, 74, 53), 28)
shoot("right", (312, 32, 39), (0, 74, 53), 28)
shoot("back", (0, 382, 225), (0, 111, 65), 30)
shoot("crevasse", (-24, -6, 76), (-11.45, 13.27, 42), 30)
for level, screen in enumerate((0.19, 0.078), 1):
    mesh = objects[0]
    center = sum((Vector(p) for p in mesh.bound_box), Vector()) / 8
    radius = max((v.co - center).length for v in mesh.data.vertices)
    distance = radius * 16 / 9 / screen
    print("switch", level, distance)
    shoot(f"lod{level}", center + Vector((0, -distance, 0)), center, 18, level)


def comparison(root):
    # Frostholm landscape palette and snow scan (biomes.py); the cliff
    # is the unmodified Huge Icelandic Volcanic Cliff from the snow list.
    tex = nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.load(str(root / "snow_pile_xgxhcjxqx" / "D.png"))
    mapping = nodes.new("ShaderNodeVectorMath")
    mapping.operation = "SCALE"
    mapping.inputs["Scale"].default_value = 1 / 5.2
    link(nodes.new("ShaderNodeTexCoord").outputs["Object"], mapping.inputs[0])
    drift = nodes.new("ShaderNodeTexNoise")
    drift.inputs["Scale"].default_value = 0.45
    link(mapping.outputs[0], drift.inputs[0])
    warp = nodes.new("ShaderNodeVectorMath")
    warp.operation = "ADD"
    link(mapping.outputs[0], warp.inputs[0])
    link(drift.outputs["Color"], warp.inputs[1])
    link(warp.outputs[0], tex.inputs[0])
    tint = nodes.new("ShaderNodeVectorMath")
    tint.operation = "MULTIPLY"
    tint.inputs[1].default_value = (0.82, 0.88, 0.97)
    link(tex.outputs[0], tint.inputs[0])
    link(tint.outputs[0], p.inputs["Base Color"])
    cliff = root / "huge_icelandic_volcanic_cliff"
    bpy.ops.import_scene.fbx(filepath=str(next((cliff / "mesh").glob("*.fbx"))))
    (ref,) = bpy.context.selected_objects
    n, connect, b, mat = material("Icelandic")
    diffuse = n.new("ShaderNodeTexImage")
    diffuse.image = bpy.data.images.load(str(cliff / "D.png"))
    connect(diffuse.outputs[0], b.inputs["Base Color"])
    b.inputs["Roughness"].default_value = 0.84
    ref.data.materials.clear()
    ref.data.materials.append(mat)
    ref.scale *= 2.9
    bpy.context.view_layer.update()
    bounds = [ref.matrix_world @ Vector(v) for v in ref.bound_box]
    mid = sum(bounds, Vector()) / 8
    ref.location += Vector((78 - mid.x, -32 - mid.y, 7 - min(v.z for v in bounds)))
    shoot("compare", (3.852, -192.950, 25.65), (16, -7, 31), 31)
    ref.hide_render = True


if "compare" in args or "all" in args:
    comparison(Path.home() / ".cache/veloverse/fab_prep/mountain")


def valley(plan):
    import numpy as np  # ty: ignore[unresolved-import]

    h = (np.fromfile(plan / "height.r16", "<u2").reshape(4065, 4065).astype(float) - 32768) * 0.04
    yy, xx = np.mgrid[1070:1330, 2120:2420]
    x = (xx - 2032) * 7 - 1640.48
    y = (yy - 2032) * 7 + 5832.77
    c, s = np.cos(np.deg2rad(225)), np.sin(np.deg2rad(225))
    points = np.stack((x * s - y * c, x * c + y * s, h[yy, xx] - 171.5), axis=-1)
    ids = np.arange(xx.size).reshape(xx.shape)
    a, b, d, e = ids[:-1, :-1], ids[:-1, 1:], ids[1:, 1:], ids[1:, :-1]
    faces = np.stack([a, b, d, a, d, e], axis=-1).reshape(-1, 3)
    mesh = bpy.data.meshes.new("Plan")
    mesh.from_pydata(points.reshape(-1, 3).tolist(), [], faces.tolist())
    mesh.polygons.foreach_set("use_smooth", np.ones(len(faces), bool))
    land = bpy.data.objects.new("Heightfield", mesh)
    bpy.context.collection.objects.link(land)
    mesh.materials.append(m)
    ground.hide_render = True
    shoot("road", (3.852, -192.950, 25.65), (0, 0, 31), 37)
    shoot("bend", (-51, -194.44, 31), (0, 0, 31), 37)
    shoot("road_minus_150", (-133.820, -151.187, 40.70), (0, 0, 38), 37)
    shoot("road_plus_150", (151.469, -204.686, 11.42), (0, 0, 38), 37)
    shoot("join", (-177, -225, 274), (0, 68, 53), 30)
    shoot("headwall", (-57, 300, 267), (-9, 108, 72), 31)


if any(
    v in args
    for v in ("road", "road_minus_150", "road_plus_150", "bend", "join", "headwall", "all")
):
    valley(Path.home() / ".cache/veloverse/world_gen/ride_hub")
