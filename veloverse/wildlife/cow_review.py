"""Compare exported Highland coats from the rider's angles and measure bare hide.

Run in Blender with -- OUT SOURCE STEM [--coverage] [--lod1] [--clip NAME]
[--views rear,side]. SOURCE is only read. Coverage paints locks green, hide and tail red
and other parts blue.
"""

import sys
from math import pi
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from bpy_extras.object_utils import world_to_camera_view  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).parents[2]))

from veloverse.wildlife.fauna import args, out, scene
from veloverse.wildlife.field import aim, stage

# Label, angle, eye height. The last is a rider on a road just above the pasture.
VIEWS = (
    ("rear", -pi / 2, 1.55),
    ("rearquarter", -0.85, 1.55),
    ("side", 0, 1.55),
    ("front", 0.95, 1.55),
    ("above", -1.27, 2.7),
)


def dress(slot, source, coverage):
    """Rebuild the masked materials that FBX does not carry."""
    name = slot.material.name.split(".")[0]
    hair = name.endswith("Hair")
    mat = bpy.data.materials.new("Review" + name)
    mat.use_nodes = True
    nodes, wire = mat.node_tree.nodes, mat.node_tree.links.new
    shader = nodes.get("Principled BSDF")

    def texture(suffix):
        node = nodes.new("ShaderNodeTexImage")
        node.image = bpy.data.images.load(str(source / f"T_{name}{suffix}.png"))
        if suffix:
            node.image.colorspace_settings.name = "Non-Color"
        return node.outputs

    def maths(kind, a, b):
        node = nodes.new("ShaderNodeMath")
        node.operation = kind
        for socket, value in zip(node.inputs, (a, b), strict=False):
            if isinstance(value, (int, float)):
                socket.default_value = value
            else:
                wire(value, socket)
        return node.outputs[0]

    colour = texture("")
    wire(colour[0], shader.inputs["Base Color"])
    wire(texture("_R")[0], shader.inputs["Roughness"])
    bump = nodes.new("ShaderNodeNormalMap")
    wire(texture("_N")[0], bump.inputs["Color"])
    wire(bump.outputs[0], shader.inputs["Normal"])
    if coverage:
        paint = nodes.new("ShaderNodeCombineColor")
        if hair:
            paint.inputs[1].default_value = 1
        else:
            uv = nodes.new("ShaderNodeSeparateXYZ")
            wire(nodes.new("ShaderNodeTexCoord").outputs["UV"], uv.inputs[0])
            u, v = uv.outputs[0], uv.outputs[1]
            hide = maths("LESS_THAN", v, 0.75)
            tail = maths("LESS_THAN", maths("ABSOLUTE", maths("SUBTRACT", u, 0.299), 0), 0.099)
            tail = maths("MULTIPLY", tail, maths("LESS_THAN", v, 0.875))
            red = maths("MAXIMUM", hide, tail)
            wire(red, paint.inputs[0])
            wire(maths("SUBTRACT", 1, red), paint.inputs[2])
        shader.inputs["Base Color"].default_value = (0, 0, 0, 1)
        for link in list(shader.inputs["Base Color"].links):
            mat.node_tree.links.remove(link)
        shader.inputs["Specular IOR Level"].default_value = 0
        wire(paint.outputs[0], shader.inputs["Emission Color"])
        shader.inputs["Emission Strength"].default_value = 1
    if hair:
        wire(maths("GREATER_THAN", colour[1], 0.31), shader.inputs["Alpha"])
    slot.material = mat


def bare(cam, path, floor):
    """Share of coat pixels showing hide or tail skin above the floor height."""
    image = bpy.data.images.load(str(path))
    w, h = image.size
    pixels = np.empty(w * h * 4, dtype=np.float32)
    image.pixels.foreach_get(pixels)
    row = int(h * world_to_camera_view(scene, cam, Vector((-0.8, 0, floor))).y)
    rgba = pixels.reshape(h, w, 4)[row:]
    red, green = ((rgba[:, :, i] > 0.5) & (rgba[:, :, 3] > 0.5) for i in (0, 1))
    red &= ~green
    return red.sum() / max(1, (red | green).sum())


def review(source, stem):
    coverage = "--coverage" in args
    lod = "--lod1" in args
    clip = args[args.index("--clip") + 1] if "--clip" in args else None
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.object.delete()
    bpy.ops.import_scene.fbx(filepath=str(source / f"{stem}{'_LOD1' if lod else ''}.fbx"))
    (rig,) = [o for o in scene.objects if o.type == "ARMATURE"]
    (obj,) = [o for o in scene.objects if o.type == "MESH"]
    if clip:
        (rig.animation_data.action,) = [a for a in bpy.data.actions if a.name.endswith(clip)]
        scene.frame_set(20)
    else:
        rig.data.pose_position = "REST"
    for slot in obj.material_slots:
        dress(slot, source, coverage)
    if coverage:
        scene.world.use_nodes = True
        scene.world.node_tree.nodes.get("Background").inputs[1].default_value = 0
        bpy.ops.object.camera_add()
        cam = scene.camera = bpy.context.object
        cam.data.lens = 50
        scene.render.engine = "CYCLES"
        scene.cycles.samples = 4
        scene.cycles.transparent_max_bounces = 48
        scene.render.resolution_x, scene.render.resolution_y = 1296, 864
        scene.render.film_transparent = True
        scene.view_settings.view_transform = "Standard"
    else:
        cam = stage()
    bpy.context.view_layer.update()
    height = min(1.02, obj.dimensions.z * 0.49)
    tag = stem + ("_lod1" if lod else "") + (f"_{clip}" if clip else "")
    wanted = args[args.index("--views") + 1].split(",") if "--views" in args else None
    for label, angle, eye in VIEWS:
        if wanted and label not in wanted:
            continue
        for distance in (15,) if lod else (5, 12):
            aim(cam, height, distance, angle, eye)
            path = out / f"{tag}_{label}_{distance}m{'_cover' if coverage else ''}.png"
            scene.render.filepath = str(path)
            bpy.ops.render.render(write_still=True)
            if coverage:
                share = bare(cam, path, obj.dimensions.z * 0.45)
                print(f"BARE {tag} {label} {distance} m: {share:.1%}")


if __name__ == "__main__":
    review(Path(args[1]), args[2])
