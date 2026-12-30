"""Closed basalt mesh, padded UV atlas and shared collapse chain."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parent))
from sea_arch import export, unwrap


def create(name, p, faces, label):
    mesh = bpy.data.meshes.new(name)
    mesh.from_pydata(p, [], faces)
    mesh.update()
    obj = bpy.data.objects.new(name, mesh)
    bpy.context.collection.objects.link(obj)
    bpy.ops.object.select_all(action="DESELECT")
    obj.select_set(True)
    bpy.context.view_layer.objects.active = obj
    mesh.materials.append(bpy.data.materials.get(label) or bpy.data.materials.new(label))
    return obj


out = Path(sys.argv[-1])
bpy.ops.wm.read_factory_settings(use_empty=True)
source = np.load(out / "source.npz")
obj = create("BasaltHeadland", source["points"].tolist(), source["faces"].tolist(), "Basalt")
stats = {"sea_level_m": 6, "columns": json.loads((out / "columns.json").read_text())}
for level, budget in enumerate((100000, 19600, 4990)):
    if level:
        mod = obj.modifiers.new("Collapse", "DECIMATE")
        mod.ratio = budget / len(obj.data.loop_triangles)
        mod.use_collapse_triangulate = True
        bpy.ops.object.modifier_apply(modifier=mod.name)
        obj.name = f"BasaltHeadland_LOD{level}"
    mesh = obj.data
    for v in mesh.vertices:
        if v.co.z < 0.1:
            v.co.z = 0
    mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
    mesh.set_sharp_from_angle(angle=0.52)
    mesh.update()
    if not level:
        unwrap(obj, out)
    entry = export(out, obj)
    entry["slots"] = [m.name for m in mesh.materials]
    stats[obj.name] = entry
    print(obj.name, stats[obj.name], flush=True)
(out / "geometry.json").write_text(json.dumps(stats, indent=2))
