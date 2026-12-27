"""Optional local STACKS scan: extract front-facing samples for the relief bake."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]

out, folder = map(Path, sys.argv[sys.argv.index("--") + 1 :])
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.import_scene.fbx(filepath=str(next((folder / "mesh").glob("*.fbx"))))
(obj,) = bpy.context.selected_objects
mesh = obj.data
vertices = np.empty((len(mesh.vertices), 3), "f")
mesh.vertices.foreach_get("co", vertices.ravel())
points = vertices @ np.array(obj.matrix_world.to_3x3(), "f").T * 3.1
uv = np.empty((len(mesh.loops), 2), "f")
mesh.uv_layers.active.data.foreach_get("uv", uv.ravel())
indices = np.empty(len(uv), "i")
mesh.loops.foreach_get("vertex_index", indices)
coords = np.empty((len(points), 2), "f")
coords[indices] = uv
print(points.shape, np.ptp(points, axis=0))
np.savez(out / "samples.npz", points=points, uv=coords)
