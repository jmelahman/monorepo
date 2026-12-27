"""Check the actual FBX geometry and measure surface drift in metres."""

import json
import sys
from pathlib import Path

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

out = Path(sys.argv[sys.argv.index("--") + 1])
stats = json.loads((out / "stats.json").read_text())
for level, limit in enumerate((60000, 15000, 4000)):
    stem = "SeaArch" + (f"_LOD{level}" if level else "")
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.ops.import_scene.fbx(filepath=str(out / (stem + ".fbx")), colors_type="LINEAR")
    (obj,) = bpy.context.scene.objects
    mesh = obj.data
    assert not mesh.validate()
    info = stats[stem]
    assert obj.location.length < 1e-5
    assert [m.name for m in mesh.materials] == info["slots"]
    assert len(mesh.loop_triangles) == info["triangles"] <= limit
    assert all(abs(x - y) < 0.001 for x, y in zip(obj.dimensions, info["size_m"], strict=True))
    assert len(mesh.uv_layers) == 3
    assert all(0 < min(v.uv) <= max(v.uv) < 1 for layer in mesh.uv_layers for v in layer.data)
    assert all(abs(sum(c.color[:3]) - 1) < 0.01 for c in mesh.color_attributes["Stone"].data)
    bm = bmesh.new()
    bm.from_mesh(mesh)
    bm.transform(obj.matrix_world)
    print(
        stem,
        len(bm.faces),
        obj.dimensions[:],
        min(v.co.z for v in bm.verts),
        sum(not e.is_manifold for e in bm.edges),
        len(bm.verts) - len(bm.edges) + len(bm.faces),
    )
    assert abs(min(v.co.z for v in bm.verts)) < 0.001
    assert all(e.is_manifold and e.is_contiguous for e in bm.edges)
    assert all(v.is_manifold for v in bm.verts)
    assert bm.calc_volume(signed=True) > 0
    queue = [next(iter(bm.verts))]
    while queue:
        v = queue.pop()
        if not v.tag:
            v.tag = True
            queue.extend(e.other_vert(v) for e in v.link_edges)
    assert all(v.tag for v in bm.verts)
    tree = BVHTree.FromBMesh(bm)
    assert tree.ray_cast((0, -40, 9), (0, 1, 0))[0] is None
    assert tree.ray_cast((0, 0, 9), (0, 0, 1))[0] is not None
    if level == 0:
        reference = [v.co.copy() for v in bm.verts]
    else:
        drift = sorted(tree.find_nearest(p)[3] for p in reference)
        print("p99/max", drift[int(0.99 * len(drift))], drift[-1])
        assert drift[int(0.99 * len(drift))] < (0.12 if level == 1 else 0.32)
        assert drift[-1] < (0.4 if level == 1 else 0.65)
    bm.free()
