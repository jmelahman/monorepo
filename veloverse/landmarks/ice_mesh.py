"""Collapse, unwrap and export the continuous ice and till shell."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]


def unwrap(obj, out):
    # Give the nearest apron, fallen ice and free face their own atlas.
    # This split only changes density. Both sides evaluate the same fields.
    mesh = obj.data
    for face in mesh.polygons:
        face.material_index = int(face.center.y < -5 and face.center.z > 6)
    for slot in range(2):
        bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.mesh.select_mode(type="FACE")
        bpy.ops.mesh.select_all(action="DESELECT")
        obj.active_material_index = slot
        bpy.ops.object.material_slot_select()
        bpy.ops.uv.smart_project(
            angle_limit=1.04,
            island_margin=0.094,
            margin_method="ADD",
            rotate_method="AXIS_ALIGNED_Y",
        )
        bpy.ops.object.mode_set(mode="OBJECT")
    np.save(out / "slots.npy", np.array([f.material_index for f in mesh.polygons]))
    mesh = obj.data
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
    """Relax only folded lips at crevasses, never the entire front."""
    import bmesh  # ty: ignore[unresolved-import]
    from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

    bm = bmesh.new()
    bm.from_mesh(mesh)
    bm.faces.ensure_lookup_table()
    for step in range(45):
        tree = BVHTree.FromBMesh(bm)
        overlaps = tree.overlap(tree)
        if not overlaps:
            break
        verts = {v for i, _ in overlaps for v in bm.faces[i].verts}
        for _ in range(min(3, 1 + step // 6)):
            verts.update([e.other_vert(v) for v in verts for e in v.link_edges])
        verts = {v for v in verts if v.co.z > 1}
        for _ in range(2):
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


out = Path(sys.argv[-1])
source = np.load(out / "tongue.npz")
bpy.ops.wm.read_factory_settings(use_empty=True)
mesh = bpy.data.meshes.new("Tongue")
mesh.from_pydata(source["points"].tolist(), [], source["quads"].tolist() + source["floor"].tolist())
mesh.update()
obj = bpy.data.objects.new("Glacier", mesh)
bpy.context.collection.objects.link(obj)
obj.select_set(True)
bpy.context.view_layer.objects.active = obj
mesh.materials.append(bpy.data.materials.new("Firn"))
mesh.materials.append(bpy.data.materials.new("Terminus"))
attr = mesh.attributes.new("facies", "FLOAT_COLOR", "POINT")
masks = np.zeros((len(mesh.vertices), 4), "f")
masks[: len(source["masks"])] = source["masks"]
attr.data.foreach_set("color", masks.ravel())
stats = {}
for level, budget in enumerate([79800, 19800, 4980]):
    obj.name = "Glacier" + (f"_LOD{level}" if level else "")
    mod = obj.modifiers.new("Collapse", "DECIMATE")
    mod.ratio = budget / len(obj.data.loop_triangles)
    mod.use_collapse_triangulate = True
    bpy.ops.object.modifier_apply(modifier=mod.name)
    mesh = obj.data
    for v in mesh.vertices:
        v.co.z = max(v.co.z, 0)
    untangle(mesh)
    mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
    mesh.update()
    if not level:
        unwrap(obj, out)
        attr = mesh.attributes["facies"]
        mask = np.empty((len(mesh.vertices), 4), "f")
        attr.data.foreach_get("color", mask.ravel())
        indices = np.empty(len(mesh.loops), "i")
        mesh.loops.foreach_get("vertex_index", indices)
        np.save(out / "facies.npy", mask[indices].reshape(-1, 3, 4))
        mesh.attributes.remove(attr)
    bpy.ops.export_scene.fbx(
        filepath=str(out / (obj.name + ".fbx")),
        use_selection=True,
        axis_forward="Y",
        axis_up="Z",
        apply_scale_options="FBX_SCALE_ALL",
        mesh_smooth_type="FACE",
        bake_anim=False,
        colors_type="LINEAR",
    )
    stats[obj.name] = dict(
        triangles=len(mesh.loop_triangles), size_m=list(obj.dimensions), slots=["Firn", "Terminus"]
    )
    print(stats, flush=True)
(out / "geometry.json").write_text(json.dumps(stats, indent=2) + "\n")
