"""Dump the scans the Jade falls kit is cut from as plain arrays. See landmarks/jade_falls.md.

blender -b --factory-startup -P landmarks/jade_scans.py -- OUT
"""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]

SCANS = {"coast/granite_cliff_rivav": 0, "mountain/tundra_boulder": 1200}
ROOT = Path.home() / ".cache/veloverse/fab_prep"


def dump(name, triangles, out):
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.ops.import_scene.fbx(filepath=str(next((ROOT / name / "mesh").glob("*.fbx"))))
    obj = max((o for o in bpy.data.objects if o.type == "MESH"), key=lambda o: len(o.data.polygons))
    if triangles:
        mod = obj.modifiers.new("fewer", "DECIMATE")
        mod.ratio = triangles / len(obj.data.polygons)
        bpy.context.view_layer.objects.active = obj
        bpy.ops.object.modifier_apply(modifier="fewer")
    mesh = obj.data
    mesh.calc_loop_triangles()

    def read(items, key, width, kind):
        data = np.empty(len(items) * width, kind)
        items.foreach_get(key, data)
        return data.reshape(-1, width)

    world = np.array(obj.matrix_world)
    points = read(mesh.vertices, "co", 3, "f") @ world[:3, :3].T + world[:3, 3]
    faces = read(mesh.loop_triangles, "vertices", 3, "i")
    uv = read(mesh.uv_layers[0].data, "uv", 2, "f")[read(mesh.loop_triangles, "loops", 3, "i")]
    np.savez(out / f"{Path(name).name}.npz", v=points, f=faces, uv=uv)
    print("Dumped", name, len(faces), "triangles")


for scan, count in SCANS.items():
    dump(scan, count, Path(sys.argv[-1]))
