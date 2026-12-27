"""Daylight portraits at rider eye height, without exporting the stage."""

from math import cos, sin

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]
from veloverse.wildlife.fauna import args, out, scene


def stage():
    """Sun, sky, pasture and a 50 mm camera. The caller removes the added objects."""
    scene.render.engine = "CYCLES"
    draft = "--draft" in args
    scene.cycles.samples = 3 if draft else 10
    scene.cycles.transparent_max_bounces = 48
    scene.cycles.use_denoising = True
    scene.render.resolution_x, scene.render.resolution_y = 1296, 864
    scene.render.resolution_percentage = 60 if draft else 100
    scene.world.use_nodes = True
    sky = scene.world.node_tree.nodes.get("Background")
    sky.inputs[0].default_value = (0.72, 0.81, 1, 1)
    sky.inputs[1].default_value = 0.59
    bpy.ops.object.light_add(type="SUN", rotation=(0.73, 0.57, 0.19))
    sun = bpy.context.object.data
    sun.energy = 3.3
    sun.angle = 0.175
    sun.color = (1, 0.886, 0.738)
    bpy.ops.mesh.primitive_plane_add(size=600)
    ground = bpy.data.materials.new("Pasture")
    ground.use_nodes = True
    nodes, links = ground.node_tree.nodes, ground.node_tree.links
    noise = nodes.new("ShaderNodeTexNoise")
    noise.inputs["Scale"].default_value = 2.7
    noise.inputs["Detail"].default_value = 7
    links.new(nodes.new("ShaderNodeTexCoord").outputs["Object"], noise.inputs[0])
    palette = nodes.new("ShaderNodeValToRGB")
    lo, hi = palette.color_ramp.elements
    lo.position, lo.color = 0.28, (0.033, 0.052, 0.012, 1)
    hi.position, hi.color = 0.71, (0.246, 0.292, 0.086, 1)
    links.new(noise.outputs[0], palette.inputs[0])
    links.new(palette.outputs[0], nodes.get("Principled BSDF").inputs[0])
    bpy.context.object.data.materials.append(ground)

    # Short blades for hoof contact and scale. Thin out towards the horizon.
    rng = np.random.default_rng(12)
    n = 150000
    roots = rng.normal(0, (2.5, 2.5, 0), (n, 3))
    angle = rng.uniform(0, 6.283, n)
    width = 0.005 * np.column_stack((np.sin(angle), np.cos(angle), np.zeros(n)))
    tip = rng.normal((0.009, 0, 0.044), (0.018, 0.018, 0.015), (n, 3))
    mesh = bpy.data.meshes.new("Sward")
    mesh.from_pydata(
        np.concatenate((roots - width, roots + width, roots + tip)).tolist(),
        [],
        np.arange(3 * n).reshape(3, n).T.tolist(),
    )
    for color in ((0.129, 0.205, 0.043), (0.235, 0.26, 0.066), (0.072, 0.134, 0.021)):
        mat = bpy.data.materials.new("Blade")
        mat.use_nodes = True
        mat.node_tree.nodes.get("Principled BSDF").inputs[0].default_value = (*color, 1)
        mesh.materials.append(mat)
    mesh.polygons.foreach_set("material_index", rng.integers(0, 3, n, dtype=np.int32))
    scene.collection.objects.link(bpy.data.objects.new("Grass", mesh))
    bpy.ops.object.camera_add()
    cam = scene.camera = bpy.context.object
    cam.data.lens = 50

    return cam


def aim(cam, height, distance, angle, eye=1.55):
    """Frame the animal. Angle 0 is its right side, pi / 2 the front, -pi / 2 the rear."""
    target = Vector((0.1, 0, height))
    cam.location = target + Vector((sin(angle) * distance, -cos(angle) * distance, eye - height))
    cam.rotation_euler = (target - cam.location).to_track_quat("-Z", "Y").to_euler()


def portraits(animal, level):
    before = set(scene.objects)
    prefix = animal.name
    cam = stage()

    def shot(label, distance, angle):
        aim(cam, height, distance, angle)
        scene.render.filepath = str(out / f"{prefix}_{label}_{distance}m.png")
        bpy.ops.render.render(write_still=True)

    height = min(1.02, animal.obj.dimensions.z * 0.49)
    if level:
        shot(f"lod{level}", animal.switches_m[level - 1], 0.76)
    else:
        for distance in (5, 12):
            shot("quarter", distance, 0.76)
        if prefix == "Calf":
            shot("side", 5, 0)
        clip = "Step" if "Step" in animal.clips else "Walk"
        animal.rig.animation_data.action = bpy.data.actions[clip]
        scene.frame_set(1 + animal.clips[clip] // 4)
        shot(clip.lower(), 5, 0.29)
        if "Lie" in animal.clips:
            animal.rig.animation_data.action = bpy.data.actions["Lie"]
            scene.frame_set(1 + animal.clips["Lie"] // 4)
            height = 0.28
            shot("lie", 5, 0.59)
        animal.rig.animation_data.action = None
        for b in animal.rig.pose.bones:
            b.matrix_basis.identity()
    for obj in set(scene.objects) - before:
        bpy.data.objects.remove(obj, do_unlink=True)
    bpy.context.view_layer.objects.active = animal.obj
    animal.obj.select_set(True)
    animal.rig.select_set(True)
    bpy.context.view_layer.update()
