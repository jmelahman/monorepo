"""Collapse the continuous granite shell and export independent cascade meshes."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parent))
from waterfall import water


def unwrap(obj, out):
    mesh = obj.data
    # Spend the atlas on exposed rock rather than the floor or buried flanks.
    covered = np.array(
        [f.center.z < 8 or f.center.y > 66 or abs(f.center.x) > 38 for f in mesh.polygons]
    )
    for small in [False, True]:
        bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.mesh.select_mode(type="FACE")
        bpy.ops.mesh.select_all(action="DESELECT")
        bpy.ops.object.mode_set(mode="OBJECT")
        mesh.polygons.foreach_set("select", covered == small)
        bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.uv.smart_project(angle_limit=1.06, island_margin=0.045, margin_method="ADD")
        bpy.ops.object.mode_set(mode="OBJECT")
    for face in mesh.polygons:
        if covered[face.index]:
            for k in face.loop_indices:
                mesh.uv_layers.active.data[k].uv *= 0.18
    bpy.ops.object.mode_set(mode="EDIT")
    bpy.ops.mesh.select_all(action="SELECT")
    bpy.ops.uv.select_all(action="SELECT")
    bpy.ops.uv.pack_islands(rotate=True, margin_method="ADD", margin=0.00040, shape_method="CONVEX")
    bpy.ops.object.mode_set(mode="OBJECT")
    mesh.calc_tangents()

    def corners(items, key, n):
        buf = np.empty((len(items), n), "f")
        items.foreach_get(key, buf.ravel())
        return buf.reshape(-1, 3, n)

    ids = np.empty(len(mesh.loops), "i")
    mesh.loops.foreach_get("vertex_index", ids)
    points = np.array([v.co[:] for v in mesh.vertices], "f")[ids].reshape(-1, 3, 3)
    np.savez(
        out / "target.npz",
        points=points,
        uv=corners(mesh.uv_layers.active.data, "uv", 2),
        normals=corners(mesh.loops, "normal", 3),
        tangent=corners(mesh.loops, "tangent", 3),
        sign=corners(mesh.loops, "bitangent_sign", 1),
    )


def untangle(mesh):
    """Relax only folded arrises at joints, never the entire front."""
    import bmesh  # ty: ignore[unresolved-import]
    from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

    bm = bmesh.new()
    bm.from_mesh(mesh)
    bm.faces.ensure_lookup_table()
    coarse = len(bm.faces) < 6000
    for step in range(45):
        tree = BVHTree.FromBMesh(bm)
        overlaps = tree.overlap(tree)
        if not overlaps:
            break
        verts = {v for i, _ in overlaps for v in bm.faces[i].verts}
        for _ in range(min(3, int(not coarse) + step // 6)):
            verts.update([e.other_vert(v) for v in verts for e in v.link_edges])
        verts = {v for v in verts if v.co.z > 1}
        for _ in range(1 if coarse else 2):
            bmesh.ops.smooth_vert(
                bm,
                verts=list(verts),
                factor=0.58,
                use_axis_x=True,
                use_axis_y=True,
                use_axis_z=True,
            )
    print("remaining overlaps", len(overlaps), flush=True)
    bm.to_mesh(mesh)
    bm.free()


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


def export(obj, name):
    obj.name = name
    mesh = obj.data
    bpy.ops.export_scene.fbx(
        filepath=str(out / (name + ".fbx")),
        use_selection=True,
        axis_forward="Y",
        axis_up="Z",
        apply_scale_options="FBX_SCALE_ALL",
        mesh_smooth_type="FACE",
        bake_anim=False,
    )
    stats[name] = dict(
        triangles=len(mesh.loop_triangles),
        size_m=list(obj.dimensions),
        slots=[mesh.materials[0].name],
    )
    print(name, stats[name], flush=True)


def cliff():
    grid = np.load(out / "rock.npy")
    pts = grid.reshape(-1, 3)
    ids = np.arange(len(pts)).reshape(grid.shape[:2])
    ring = np.concatenate([ids[0, :-1], ids[:-1, -1], ids[-1, :0:-1], ids[:0:-1, 0]])
    bottom = len(pts) + np.arange(len(ring))
    pts = np.vstack([pts, pts[ring] * [1, 1, 0], [[0, 0, 0]]])
    faces = np.stack([ids[:-1, :-1], ids[:-1, 1:], ids[1:, 1:], ids[1:, :-1]], axis=-1).reshape(
        -1, 4
    )
    walls = np.column_stack([ring, bottom, np.roll(bottom, -1), np.roll(ring, -1)])
    floor = np.column_stack([bottom, np.full_like(bottom, len(pts) - 1), np.roll(bottom, -1)])
    obj = create(
        "FallsRock", pts.tolist(), np.vstack([faces, walls]).tolist() + floor.tolist(), "Granite"
    )
    for level, budget in enumerate([82800, 16400, 4030]):
        mod = obj.modifiers.new("Collapse", "DECIMATE")
        mod.ratio = budget / len(obj.data.loop_triangles)
        mod.use_collapse_triangulate = True
        bpy.ops.object.modifier_apply(modifier=mod.name)
        mesh = obj.data
        for v in mesh.vertices:
            if v.co.z < 0.2:
                v.co.z = 0
        untangle(mesh)
        mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
        mesh.update()
        if not level:
            unwrap(obj, out)
        export(obj, "FallsRock" + suffix[level])


def cascade():
    for level in range(3):
        points, faces, uv = water(level)
        obj = create("FallsWater", points, faces, "Cascade")
        mesh = obj.data
        layer = mesh.uv_layers.new()
        for loop in mesh.loops:
            layer.data[loop.index].uv = uv[loop.vertex_index]
        mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
        mesh.update()
        bpy.context.view_layer.update()
        export(obj, "FallsWater" + suffix[level])


out = Path(sys.argv[-1])
suffix = ["", "_LOD1", "_LOD2"]
bpy.ops.wm.read_factory_settings(use_empty=True)
if "--water-only" in sys.argv:
    stats = json.loads((out / "geometry.json").read_text())
else:
    stats = {}
    cliff()
cascade()
(out / "geometry.json").write_text(json.dumps(stats, indent=2) + "\n")
