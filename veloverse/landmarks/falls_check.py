"""Check the actual FBX geometry and measure surface drift in metres."""

import json
import sys
from pathlib import Path

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

out = Path(sys.argv[sys.argv.index("--") + 1])
stats = json.loads((out / "geometry.json").read_text())
for level, limit in enumerate((83000, 16500, 4050)):
    stem = "FallsRock" + (f"_LOD{level}" if level else "")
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
    assert not tree.overlap(tree), "self-intersecting mesh"
    if level == 0:
        reference = [v.co.copy() for v in bm.verts]
    else:
        drift = sorted(tree.find_nearest(p)[3] for p in reference)
        print("p99/max", drift[int(0.99 * len(drift))], drift[-1])
        assert drift[int(0.99 * len(drift))] < (0.59 if level == 1 else 1.41)
        assert drift[-1] < (5 if level == 1 else 9)
    bm.free()

for level, limit in enumerate((100000, 20000, 5000)):
    suffix = f"_LOD{level}" if level else ""
    stem = "FallsWater" + suffix
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.ops.import_scene.fbx(filepath=str(out / (stem + ".fbx")))
    (obj,) = bpy.context.scene.objects
    mesh = obj.data
    assert not mesh.validate() and obj.location.length < 1e-5
    assert [m.name for m in mesh.materials] == ["Cascade"]
    assert len(mesh.loop_triangles) == stats[stem]["triangles"]
    assert len(mesh.loop_triangles) + stats["FallsRock" + suffix]["triangles"] <= limit
    assert all(
        abs(x - y) < 0.001 for x, y in zip(obj.dimensions, stats[stem]["size_m"], strict=True)
    )
    assert len(mesh.uv_layers) == 1
    layer = mesh.uv_layers.active.data
    # In Blender +V points upstream. FBX to Unreal reverses V.
    pool = mist = 0
    for f in mesh.polygons:
        a, b, c = [layer[i].uv for i in f.loop_indices]
        assert f.area > 0 and abs((b - a).cross(c - a)) > 1e-9
        if a.x > 0.786:
            assert min(a.x, b.x, c.x) > 0.786
            pool += 1
        elif a.x > 0.71:
            assert min(a.x, b.x, c.x) > 0.71 and max(a.x, b.x, c.x) < 0.786
            mist += 1
        else:
            assert max(a.x, b.x, c.x) < 0.7
            i, j, k = f.vertices
            if abs(mesh.vertices[i].co.z - mesh.vertices[j].co.z) > 3:
                assert (a.y - b.y) * (mesh.vertices[i].co.z - mesh.vertices[j].co.z) > 0
    assert pool and mist and pool + mist < len(mesh.polygons)
    print(stem, len(mesh.polygons), "pool", pool, "mist", mist)
