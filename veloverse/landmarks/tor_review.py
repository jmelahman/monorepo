"""Daylight FBX review on the Moor relief and beside the existing outcrop."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parent))
from tors import ORIGIN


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
    sky.sun_rotation = 5.50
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
eyes = json.loads((out / "eyes.json").read_text())
bpy.ops.wm.read_factory_settings(use_empty=True)
scene = studio()
objects = []
for suffix in ("", "_LOD1", "_LOD2"):
    bpy.ops.import_scene.fbx(filepath=str(out / ("MoorTors" + suffix + ".fbx")))
    (obj,) = bpy.context.selected_objects
    shader(obj, 0, "Granite")
    objects.append(obj)


def shoot(name, eye, target, lens, level=0):
    if name not in args and "all" not in args:
        return
    for i, obj in enumerate(objects):
        obj.hide_render = i != level
    cam = scene.camera
    cam.location = eye
    cam.data.lens = lens
    cam.rotation_euler = (Vector(target) - Vector(eye)).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / (name + ".png"))
    bpy.ops.render.render(write_still=True)


def heath(obj, rock=False):
    nodes, link, p, m = material("Upland")
    coord = nodes.new("ShaderNodeTexCoord")
    geo = nodes.new("ShaderNodeNewGeometry")
    normal = nodes.new("ShaderNodeSeparateXYZ")
    link(geo.outputs["Normal"], normal.inputs[0])

    def noise(scale):
        n = nodes.new("ShaderNodeTexNoise")
        n.inputs["Scale"].default_value = scale
        n.inputs["Detail"].default_value = 5
        link(coord.outputs["Object"], n.inputs["Vector"])
        return n.outputs[0]

    def mix(a, b, f):
        node = nodes.new("ShaderNodeMixRGB")
        link(f, node.inputs[0])
        for i, v in enumerate([a, b], 1):
            if isinstance(v, tuple):
                node.inputs[i].default_value = (*v, 1)
            else:
                link(v, node.inputs[i])
        return node.outputs[0]

    growth = nodes.new("ShaderNodeMapRange")
    growth.inputs[1].default_value = 0.78 if rock else 0.49
    growth.inputs[2].default_value = 0.90 if rock else 0.73
    link(normal.outputs[2], growth.inputs[0])
    grit = noise(2.6)
    stone = mix((0.072, 0.065, 0.056), (0.32, 0.285, 0.24), grit)
    turf = mix((0.042, 0.046, 0.016), (0.28, 0.186, 0.063), noise(0.14))
    turf = mix(turf, (0.055, 0.061, 0.023), noise(0.94))
    link(mix(stone, turf, growth.outputs[0]), p.inputs["Base Color"])
    bump = nodes.new("ShaderNodeBump")
    bump.inputs["Distance"].default_value = 0.065
    link(grit, bump.inputs["Height"])
    link(bump.outputs[0], p.inputs["Normal"])
    p.inputs["Roughness"].default_value = 0.89
    obj.data.materials.clear()
    obj.data.materials.append(m)


def terrain(reference=False):
    info = json.loads((plan / "info.json").read_text())
    n = info["size"]
    spacing = info["spacing"] / 100
    h = (
        (np.fromfile(plan / "height.r16", "<u2").reshape(n, n).astype(float) - 32768)
        * info["z_scale"]
        / 12800
    )
    origin = np.array([5960.0, -4462.0, 120.0]) if reference else ORIGIN
    cx, cy = np.rint(origin[:2] / spacing).astype(int) + n // 2
    radius = 18 if reference else 155
    j, i = np.mgrid[cy - radius : cy + radius, cx - radius : cx + radius]
    pts = np.stack([(i - n // 2) * spacing, (j - n // 2) * spacing, h[j, i]], axis=-1) - origin
    if reference:
        # Sink the cut edges of the original hill under the comparison stage.
        x, y = pts[:, :, :2].transpose(2, 0, 1)
        rim = np.maximum(abs(x - 26) - 59, abs(y + 15) - 54)
        pts[:, :, 2] -= np.clip(rim, 0, 22) * 3
    ids = np.arange(i.size).reshape(i.shape)
    a, b, c, d = ids[:-1, :-1], ids[:-1, 1:], ids[1:, 1:], ids[1:, :-1]
    mesh = bpy.data.meshes.new("Ground")
    mesh.from_pydata(
        pts.reshape(-1, 3).tolist(),
        [],
        np.stack([a, b, c, a, c, d], axis=-1).reshape(-1, 3).tolist(),
    )
    mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
    land = bpy.data.objects.new("Moor plan", mesh)
    bpy.context.collection.objects.link(land)
    heath(land)
    if reference:
        return land
    for name, eye in eyes.items():
        rock = objects[0]
        ok, point, _, _ = rock.closest_point_on_mesh(rock.matrix_world.inverted() @ Vector(eye))
        assert ok
        point = rock.matrix_world @ point
        print(
            name, "distance to closed FBX", (Vector(eye) - point).length, "at", point[:], flush=True
        )
        shoot(name, eye, (0, 0, 21), 43)
    shoot("join", (84, 103, 102), (0, 0, 9), 41)
    shoot("reverse", (-75, -93, 66), (0, 0, 13), 36)
    land.hide_render = True


if any(t in args for t in (*eyes, "join", "reverse", "all")):
    terrain()
bpy.ops.mesh.primitive_plane_add(size=6000, location=(0, 0, 8))
floor = bpy.context.object
heath(floor)
if any(t in args for t in ("compare", "compare_near", "all")):
    # The writer maps plan Y to glTF Z. Blender maps Z to -Y.
    bpy.ops.import_scene.gltf(filepath=str(plan / "feat_moor_outcrop.gltf"))
    (ref,) = [o for o in bpy.context.selected_objects if o.type == "MESH"]
    ref.rotation_mode = "XYZ"
    ref.scale.y *= -1
    bpy.context.view_layer.update()
    hill = terrain(reference=True)
    ref.location = hill.location = (-98, -15, 11)
    ref.rotation_euler.z = hill.rotation_euler.z = np.pi
    heath(ref, True)
    floor.rotation_euler.x = -0.15
    shoot("compare", eyes["reveal"], (-42, 0, 20), 30)
    shoot("compare_near", eyes["nearest"], (-46, 0, 19), 28)
    floor.rotation_euler.x = 0
    ref.hide_render = hill.hide_render = True
for d, lens in [(5, 19), (15, 24), (50, 24), (150, 40), (300, 44)]:
    # Measure to the actual FBX, not the nominal toe or the pivot.
    eye = Vector((-4, 24 + d, 9.55))
    rock = objects[0]
    for _ in range(5):
        ok, point, _, _ = rock.closest_point_on_mesh(rock.matrix_world.inverted() @ eye)
        assert ok
        distance = (eye - rock.matrix_world @ point).length
        if abs(d - distance) < 0.001:
            break
        eye.y += d - distance
    assert abs(d - distance) < 0.001
    print("front", d, "measured", distance, "eye", eye[:], flush=True)
    shoot(f"front_{d}", eye, (-4, 12, 16 if d < 50 else 23), lens)
shoot("back", (0, -145, 10), (0, 0, 22), 44)
shoot("side", (112, 20, 12), (0, 0, 20), 41)
shoot("west", (-128, -12, 15), (0, 0, 20), 42)
shoot("above", (35, 74, 89), (0, 0, 12), 32)
shoot("crown", (-20, 38, 43), (-4, 7, 32), 43)
floor.location.z = 0
shoot("base", (85, -113, 24), (0, 0, 18), 41)
floor.location.z = 8
center = sum((Vector(v) for v in objects[0].bound_box), Vector()) / 8
radius = max((v.co - center).length for v in objects[0].data.vertices)
for level, screen in enumerate((0.19, 0.078), 1):
    d = radius * 16 / 9 / screen
    print("switch", level, d, flush=True)
    shoot(f"lod{level}", center + Vector((0, d, 0)), center, 18, level)
floor.hide_render = True
shoot("underside", (-41, 52, -102), (0, 0, 9), 36)
