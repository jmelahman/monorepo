"""Standing adult review only: blender -b -P wildlife/cow_review.py -- OUT [--clay] [--draft]."""

import sys
from math import cos, pi, sin
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parents[2]))
from veloverse.wildlife.fauna import args, out, scene
from veloverse.wildlife.highland import Highland

bpy.ops.object.select_all(action="SELECT")
bpy.ops.object.delete()
if "--clay" in args:
    cow = Highland()
    prefix = "clay"
else:
    from veloverse.wildlife.cow_groom import CoatedCow

    cow = CoatedCow()
    prefix = "coat"
cow.skin()
print("Parts", cow.parts, "triangles", len(cow.obj.data.loop_triangles))
scene.render.engine = "CYCLES"
draft = "--draft" in args
scene.cycles.samples = 10 if draft else 28
scene.cycles.transparent_max_bounces = 48
scene.cycles.use_denoising = True
scene.render.resolution_x, scene.render.resolution_y = 1728, 1152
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
bpy.ops.mesh.primitive_plane_add(size=400)
ground = bpy.data.materials.new("Ground")
ground.use_nodes = True
ground.node_tree.nodes.get("Principled BSDF").inputs[0].default_value = (0.22, 0.225, 0.21, 1)
bpy.context.object.data.materials.append(ground)
bpy.ops.object.camera_add()
cam = scene.camera = bpy.context.object
views = [("side", 0), ("front", pi / 2), ("quarter", 0.76)]
for distance in [5] if prefix == "clay" else [3, 5]:
    for label, angle in views:
        if prefix == "clay" and not draft and label != "side":
            continue
        target = Vector((0.18, 0, 0.801))
        rise = 0.21 if prefix == "clay" else 0.749
        cam.location = target + Vector((sin(angle) * distance, -cos(angle) * distance, rise))
        cam.rotation_euler = (target - cam.location).to_track_quat("-Z", "Y").to_euler()
        # Fit all horn tips and hooves with a margin at the stated camera position.
        bpy.context.view_layer.update()
        view = cam.matrix_world.inverted()
        extent = max(max(abs(p.x), abs(p.y) * 1.5) / -p.z for p in (view @ v for v in cow.points))
        cam.data.lens = 15.72 / extent
        scene.render.filepath = str(out / f"{prefix}_{label}_{distance}m.png")
        bpy.ops.render.render(write_still=True)
