"""Rigged adult study, separate from the production exporter until visual approval.

    blender -b --factory-startup --python-exit-code 1 -P wildlife/cow_review.py -- OUT

Use an empty study directory, not the FBX folder. Default: six LOD0 views and
two 2K colour/normal/roughness sets. --clay: uncoated anatomy. --draft: smaller
previews. --lod1/--lod2: reduced views. --levels: verify all three and write
standing_levels.json without rendering.
"""

import json
import sys
from math import cos, sin
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parents[2]))
from veloverse.wildlife.cow_groom import CoatedCow
from veloverse.wildlife.fauna import args, out, scene
from veloverse.wildlife.highland import Highland

bpy.ops.object.select_all(action="SELECT")
bpy.ops.object.delete()
if "--clay" in args:
    if set(args).intersection(("--levels", "--lod1", "--lod2")):
        raise ValueError("Clay is an anatomy review, not a coat LOD")
    cow = Highland()
    prefix = "clay"
else:
    cow = CoatedCow()
    prefix = "coat"
cow.skin()
if "--levels" in args:
    assert isinstance(cow, CoatedCow)
    levels = [cow.counts()]
    for level in (1, 2):
        cow.reduce(level)
        levels.append(cow.counts())
    assert 35000 >= levels[0]["triangles"] > levels[1]["triangles"] > levels[2]["triangles"]
    assert levels[0]["cards"] > levels[1]["cards"] > levels[2]["cards"] == 0
    print(levels)
    (out / "standing_levels.json").write_text(json.dumps(levels, indent=2) + "\n")
else:
    print("Standing triangles", len(cow.obj.data.loop_triangles))
    if "--lod1" in args or "--lod2" in args:
        assert isinstance(cow, CoatedCow)
        cow.reduce(1)
        if "--lod2" in args:
            cow.reduce(2)
        prefix += "_lod2" if "--lod2" in args else "_lod1"
    scene.render.engine = "CYCLES"
    draft = "--draft" in args
    scene.cycles.samples = 4 if draft else 18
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

    def shot(label, distance, angle):
        target = Vector((0.16, 0, 0.75))
        cam.location = target + Vector((sin(angle) * distance, -cos(angle) * distance, 0.8))
        cam.rotation_euler = (target - cam.location).to_track_quat("-Z", "Y").to_euler()
        scene.render.filepath = str(out / f"{prefix}_{label}_{distance}m.png")
        bpy.ops.render.render(write_still=True)

    shot("side", 5, 0)
    if prefix != "clay":
        for distance in (5, 12, 25):
            shot("quarter", distance, 0.76)
        cow.animate()
        for clip, frame, angle in (("Graze", 1, 0.4), ("Walk", 11, 0.18)):
            cow.rig.animation_data.action = bpy.data.actions[clip]
            scene.frame_set(frame)
            obj = cow.obj.evaluated_get(bpy.context.evaluated_depsgraph_get())
            lowest = min(v.co.z for v in obj.data.vertices)
            print(clip, frame, "minimum height", lowest)
            assert -0.02 < lowest < 0.001, (clip, lowest)
            shot(clip.lower(), 5, angle)
