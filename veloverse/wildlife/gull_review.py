"""Daylight proof from exported FBXs and maps, not the modelling scene."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

out = Path(sys.argv[sys.argv.index("--") + 1])
scene = bpy.context.scene
scene.render.engine = "CYCLES"
scene.cycles.samples = 12
scene.cycles.use_denoising = True
scene.render.fps = 24
scene.render.resolution_x = 1584
scene.render.resolution_y = 960
scene.render.resolution_percentage = 100
bpy.ops.object.select_all(action="SELECT")
bpy.ops.object.delete()


def material(name, color):
    mat = bpy.data.materials.new(name)
    mat.use_nodes = True
    shader = mat.node_tree.nodes.get("Principled BSDF")
    shader.inputs["Base Color"].default_value = (*color, 1)
    return mat


def load(lod):
    before = set(scene.objects)
    bpy.ops.import_scene.fbx(filepath=str(out / f"Gull{lod}.fbx"))
    objects = set(scene.objects) - before
    (rig,) = [o for o in objects if o.type == "ARMATURE"]
    (obj,) = [o for o in objects if o.type == "MESH"]
    obj.data.materials[0] = plumage
    return rig, obj


plumage = material("Plumage", (0.9, 0.9, 0.9))
nodes = plumage.node_tree.nodes
link = plumage.node_tree.links.new
shader = nodes.get("Principled BSDF")
for suffix, socket in [("", "Base Color"), ("_N", "Normal"), ("_R", "Roughness")]:
    tex = nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.load(str(out / f"T_Gull{suffix}.png"))
    if suffix:
        tex.image.colorspace_settings.name = "Non-Color"
    source = tex.outputs[0]
    if suffix == "_N":
        normal = nodes.new("ShaderNodeNormalMap")
        link(source, normal.inputs["Color"])
        source = normal.outputs[0]
    link(source, shader.inputs[socket])

scene.world.use_nodes = True
world = scene.world.node_tree
sky = world.nodes.get("Background")
sky.inputs[1].default_value = 0.79
coord = world.nodes.new("ShaderNodeTexCoord")
noise = world.nodes.new("ShaderNodeTexNoise")
noise.inputs["Scale"].default_value = 3.2
noise.inputs["Detail"].default_value = 6
world.links.new(coord.outputs["Normal"], noise.inputs[0])
ramp = world.nodes.new("ShaderNodeValToRGB")
lo, hi = ramp.color_ramp.elements
lo.position, lo.color = 0.32, (0.18, 0.4, 0.71, 1)
hi.position, hi.color = 0.68, (0.86, 0.91, 0.97, 1)
world.links.new(noise.outputs[0], ramp.inputs[0])
world.links.new(ramp.outputs[0], sky.inputs[0])
bpy.ops.object.light_add(type="SUN", rotation=(0.61, 0.54, 0.3))
sun = bpy.context.object.data
sun.energy = 3.6
sun.angle = 0.11
sun.color = (1, 0.92, 0.79)
bpy.ops.object.camera_add()
camera = scene.camera = bpy.context.object
camera.data.lens = 78


def render(label, direction, distance, height=0.231):
    target = Vector((0, 0, height))
    camera.location = target + Vector(direction).normalized() * distance
    camera.rotation_euler = (target - camera.location).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / f"Gull_{label}.png")
    bpy.ops.render.render(write_still=True)


def rail():
    bpy.ops.mesh.primitive_cube_add(location=(0, 0, -0.046))
    obj = bpy.context.object
    obj.dimensions = (0.16, 18, 0.092)
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    bevel = obj.modifiers.new("Worn corners", "BEVEL")
    bevel.width = 0.009
    bevel.segments = 5
    mat = material("Oak", (0.18, 0.13, 0.09))
    obj.data.materials.append(mat)
    tree = mat.node_tree
    noise = tree.nodes.new("ShaderNodeTexNoise")
    noise.inputs["Scale"].default_value = 6
    noise.inputs["Detail"].default_value = 8
    scale = tree.nodes.new("ShaderNodeVectorMath")
    scale.operation = "MULTIPLY"
    scale.inputs[1].default_value = (15, 0.44, 21)
    tree.links.new(tree.nodes.new("ShaderNodeTexCoord").outputs["Object"], scale.inputs[0])
    tree.links.new(scale.outputs[0], noise.inputs[0])
    palette = tree.nodes.new("ShaderNodeValToRGB")
    a, b = palette.color_ramp.elements
    a.position, a.color = 0.29, (0.048, 0.041, 0.028, 1)
    b.position, b.color = 0.7, (0.41, 0.318, 0.216, 1)
    tree.links.new(noise.outputs[0], palette.inputs[0])
    tree.links.new(palette.outputs[0], tree.nodes.get("Principled BSDF").inputs[0])
    stage = [obj]
    for y in (-0.97, 0.97):
        bpy.ops.mesh.primitive_cube_add(location=(0, y, -0.894))
        post = bpy.context.object
        post.dimensions = (0.13, 0.13, 1.61)
        post.data.materials.append(mat)
        stage.append(post)
    bpy.ops.mesh.primitive_plane_add(size=750, location=(0, 0, -3))
    sea = bpy.context.object
    sea.data.materials.append(material("Harbour", (0.055, 0.166, 0.195)))
    return [*stage, sea]


rig, obj = load("")
actions = {a.name.split("|")[-1]: a for a in bpy.data.actions}


def pose(clip, frame):
    rig.animation_data.action = actions[clip]
    # FBX names the second imported armature Armature.001. Assigning the
    # action alone leaves it in bind pose when Blender cannot match its slot.
    rig.animation_data.action_slot = actions[clip].slots[0]
    scene.frame_set(frame)
    if clip == "Glide":
        mesh = obj.evaluated_get(bpy.context.evaluated_depsgraph_get())
        toes = obj.vertex_groups["toes"].index
        xs = [
            (mesh.matrix_world @ v.co).x
            for v in mesh.data.vertices
            if any(g.group == toes for g in v.groups)
        ]
        assert -0.225 < min(xs) < -0.215 and -0.164 < max(xs) < -0.154, (min(xs), max(xs))


pose("Glide", 6)
if "--lod-only" not in sys.argv:
    render("side_8m", (0.09, -1, 0.084), 8)
    render("below_8m", (0.33, -0.21, -1), 8)
    render("quarter_5m", (0.95, -0.68, 0.66), 5)
    beam = rail()
    pose("Stand", 97)
    render("rail_8m", (0.65, -1, 0.081), 8, 0.178)
    for part in beam:
        part.hide_render = True

    # Four independent snapshots from the same imported action and same viewpoint.
    for index, frame in enumerate((1, 5, 8, 12)):
        pose("Flap", frame)
        deps = bpy.context.evaluated_depsgraph_get()
        mesh = bpy.data.meshes.new_from_object(obj.evaluated_get(deps))
        copy = bpy.data.objects.new("Beat", mesh)
        scene.collection.objects.link(copy)
        copy.matrix_world = obj.matrix_world
        copy.location.y += (index - 1.5) * 1.47
    obj.hide_render = True
    scene.render.resolution_x, scene.render.resolution_y = 2304, 560
    camera.data.type = "ORTHO"
    camera.data.ortho_scale = 5.94
    render("beat", (1, 0, 0.16), 6)
    for o in scene.objects:
        if o.name.startswith("Beat"):
            o.hide_render = True
    camera.data.type = "PERSP"
    scene.render.resolution_x, scene.render.resolution_y = 1584, 960
obj.hide_render = True
rig, obj = load("_LOD1")
rig.animation_data_create()
pose("Glide", 6)
render("lod1_22m", (0.33, -0.21, -1), 22)
