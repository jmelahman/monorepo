"""Check the actual FBX geometry and measure surface drift in metres."""

import json
import sys
from pathlib import Path

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

out = Path(sys.argv[sys.argv.index("--") + 1])
stats = json.loads((out / "geometry.json").read_text())
for level, limit in enumerate((100000, 20000, 5000)):
    stem = "BasaltHeadland" + (f"_LOD{level}" if level else "")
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
    assert len(mesh.uv_layers) == 1
    assert all(
        -0.001 <= min(v.uv) <= max(v.uv) <= 1.001 for layer in mesh.uv_layers for v in layer.data
    )
    mesh.calc_tangents()
    bm = bmesh.new()
    bm.from_mesh(mesh)
    bm.transform(obj.matrix_world)
    bm.normal_update()
    print(
        stem,
        len(bm.faces),
        obj.dimensions[:],
        min(v.co.z for v in bm.verts),
        sum(not e.is_manifold for e in bm.edges),
        len(bm.verts) - len(bm.edges) + len(bm.faces),
    )
    assert abs(min(v.co.z for v in bm.verts)) < 0.001
    # The same solid must extend well below the tide line at every LOD.
    sea = stats["sea_level_m"]
    assert sea == 6 and max(v.co.z for v in bm.verts) > sea + 38
    assert any(max(v.co.z for v in f.verts) < 0.01 and f.normal.z < -0.99 for f in bm.faces)
    assert all(e.is_manifold and e.is_contiguous for e in bm.edges)
    assert all(v.is_manifold for v in bm.verts)
    assert len(bm.verts) - len(bm.edges) + len(bm.faces) == 2
    assert bm.calc_volume(signed=True) > 0
    queue = [next(iter(bm.verts))]
    while queue:
        v = queue.pop()
        if not v.tag:
            v.tag = True
            queue.extend(e.other_vert(v) for e in v.link_edges)
    assert all(v.tag for v in bm.verts)
    tree = BVHTree.FromBMesh(bm)
    assert not tree.overlap(tree), "self-intersecting mesh"
    if level == 0:
        reference = [v.co.copy() for v in bm.verts]
    else:
        drift = sorted(tree.find_nearest(p)[3] for p in reference)
        print("p99/max", drift[int(0.99 * len(drift))], drift[-1])
        assert drift[int(0.99 * len(drift))] < (0.4 if level == 1 else 1.5)
        assert drift[-1] < (1.5 if level == 1 else 2.8)
    bm.free()
