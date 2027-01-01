"""Build Inner Sound copies of SeaArch and MoorTors without touching live assets.

Run from veloverse/:
    nix develop -c blender -b --factory-startup --python-exit-code 1 \
        -P landmarks/inner_sound_copies.py -- <live_scratch_root> <out_dir>
"""

import hashlib
import json
import math
import shutil
import sys
from pathlib import Path

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]


def _sha256(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def _rock_relief(x: np.ndarray, y: np.ndarray, z: np.ndarray) -> np.ndarray:
    """Real multi-scale dipping limestone strata & angular cross-joint relief (metres).

    Shares the dip orientation of landmarks/sea_arch.py so the carved vault strata
    continue the outer headland bedding instead of fighting it.
    """
    bed = (
        z
        - 0.19 * x
        + 0.09 * y
        + 0.27 * np.sin(0.31 * x + 0.15 * y)
        + 0.11 * np.sin(0.68 * y - 0.39 * x)
    )
    # Unequal hard/soft bedding ledges (sharp steps at bed partings).
    hard_beds = 0.16 * np.tanh(
        5.0 * np.sin(bed * 2.15 + 0.45 * np.sin(bed * 0.72))
    ) + 0.08 * np.sin(bed * 5.2 + 0.6 * np.sin(x * 0.8 + y * 0.5))
    # Cross joints and offset vertical fractures across the arch soffit.
    strike = x + 0.19 * y + 0.095 * z
    across = y - 0.33 * x + 0.17 * z
    joint_a = np.abs(((strike + 0.35 * np.sin(bed * 1.1)) % 2.4) - 1.2)
    joint_b = np.abs(((across + 0.25 * np.sin(bed * 0.9)) % 3.1) - 1.55)
    fissures = -0.14 * np.maximum(0.0, 1.0 - joint_a / 0.22) ** 2
    fissures -= 0.09 * np.maximum(0.0, 1.0 - joint_b / 0.26) ** 2
    # Medium rock chips and coarse spalling (deterministic trig lattice, no smoothing).
    chips = (
        0.07 * np.sin(1.9 * x + 1.1 * y + 0.7 * z) * np.cos(1.3 * y - 0.8 * z)
        + 0.04 * np.sin(4.1 * x - 3.3 * y + 2.7 * z)
        + 0.025 * np.cos(6.7 * x + 5.1 * y - 4.9 * z)
    )
    return hard_beds + fissures + chips


def _clear_custom_normals(obj) -> None:
    """Drop corrupted custom split normals and recompute clean outward normals."""
    bpy.context.view_layer.objects.active = obj
    bpy.ops.object.mode_set(mode="OBJECT")
    if obj.data.has_custom_normals:
        bpy.ops.mesh.customdata_custom_splitnormals_clear()
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    bmesh.ops.recalc_face_normals(bm, faces=list(bm.faces))
    bm.to_mesh(obj.data)
    bm.free()
    obj.data.polygons.foreach_set("use_smooth", np.ones(len(obj.data.polygons), dtype=bool))
    obj.data.update()


def _mesh_audit(obj) -> dict:
    me = obj.data
    me.calc_tangents()
    bm = bmesh.new()
    bm.from_mesh(me)
    bm.faces.ensure_lookup_table()
    boundary = sum(1 for e in bm.edges if e.is_boundary)
    nonman = sum(1 for e in bm.edges if not e.is_manifold)
    tiny = sum(1 for f in bm.faces if f.calc_area() < 1e-6)
    vol = float(bm.calc_volume(signed=True))
    bvh = BVHTree.FromBMesh(bm, epsilon=0.0)
    overlaps = 0
    for a, b in bvh.overlap(bvh):
        if a >= b:
            continue
        if any(v in bm.faces[b].verts for v in bm.faces[a].verts):
            continue
        overlaps += 1
    inward = 0
    if me.has_custom_normals:
        for p in me.polygons:
            if any(p.normal.dot(me.loops[li].normal) < 0.0 for li in p.loop_indices):
                inward += 1
    bad_t = sum(
        1
        for loop in me.loops
        if not (
            math.isfinite(loop.tangent.x)
            and math.isfinite(loop.tangent.y)
            and math.isfinite(loop.tangent.z)
        )
        or loop.tangent.length < 0.1
    )
    bad_n = sum(
        1
        for loop in me.loops
        if not (
            math.isfinite(loop.normal.x)
            and math.isfinite(loop.normal.y)
            and math.isfinite(loop.normal.z)
        )
        or loop.normal.length < 0.1
    )
    xs = [v.co.x for v in bm.verts]
    ys = [v.co.y for v in bm.verts]
    zs = [v.co.z for v in bm.verts]
    info = {
        "verts": len(bm.verts),
        "triangles": len(me.loop_triangles) if me.loop_triangles else len(bm.faces),
        "faces": len(bm.faces),
        "boundary_edges": boundary,
        "non_manifold_edges": nonman,
        "non_adj_overlaps": overlaps,
        "tiny_faces": tiny,
        "inward_polys": inward,
        "bad_tangents": bad_t,
        "bad_normals": bad_n,
        "signed_volume_m3": round(vol, 2),
        "size_m": [
            round(max(xs) - min(xs), 3),
            round(max(ys) - min(ys), 3),
            round(max(zs) - min(zs), 3),
        ],
        "slots": [m.name for m in me.materials if m],
    }
    bm.free()
    return info


def _export_fbx(obj, path: Path) -> None:
    bpy.ops.object.select_all(action="DESELECT")
    obj.select_set(True)
    bpy.context.view_layer.objects.active = obj
    bpy.ops.export_scene.fbx(
        filepath=str(path),
        use_selection=True,
        axis_forward="Y",
        axis_up="Z",
        apply_scale_options="FBX_SCALE_ALL",
        mesh_smooth_type="FACE",
        bake_anim=False,
        colors_type="LINEAR",
    )


def _refine_sea_arch_vault(obj) -> dict:
    """Adaptively refine & carve real rock strata on the near-rider arch vault.

    Simplifies only far exterior triangles slightly so total LOD0 draw cost stays
    close to today's 59,800 triangles while the vault itself gets 4-8x denser rock.
    """
    me = obj.data
    me.calc_loop_triangles()
    before_tris = len(me.loop_triangles)

    # Identify near-rider vault/soffit/inner-wall faces (local 1x coords, opening along Y).
    bm = bmesh.new()
    bm.from_mesh(me)
    bm.faces.ensure_lookup_table()
    bm.verts.ensure_lookup_table()

    def vault_weight(p: Vector) -> float:
        # Inner wave-cut vault & low soffit walls (local 1x coords, opening along Y).
        dx = max(0.0, abs(p.x - 1.5) - 9.0)
        dy = max(0.0, abs(p.y) - 12.0)
        dz = max(0.0, p.z - 18.0, 2.5 - p.z)
        d = math.sqrt(dx * dx + dy * dy + dz * dz)
        t = max(0.0, min(1.0, 1.0 - d / 4.0))
        return t * t * (3.0 - 2.0 * t)

    def is_inner_vault_face(p: Vector, n: Vector) -> bool:
        if vault_weight(p) < 0.55:
            return False
        radial = Vector((p.x - 1.5, 0.0, p.z - 7.5))
        if radial.length < 1e-4:
            return True
        return n.dot(radial.normalized()) < 0.2

    vault_before = sum(1 for f in bm.faces if is_inner_vault_face(f.calc_center_median(), f.normal))
    bm.to_mesh(me)
    bm.free()

    # Subdivide only the largest inner vault/soffit faces (real geometry, no smoothing).
    bpy.context.view_layer.objects.active = obj
    bpy.ops.object.mode_set(mode="OBJECT")
    me = obj.data
    me.polygons.foreach_set("select", np.zeros(len(me.polygons), dtype=bool))
    sel = [is_inner_vault_face(p.center, p.normal) and p.area > 0.35 for p in me.polygons]
    me.polygons.foreach_set("select", sel)
    bpy.ops.object.mode_set(mode="EDIT")
    bpy.ops.mesh.subdivide(number_cuts=1, smoothness=0.0)
    bpy.ops.mesh.select_all(action="SELECT")
    bpy.ops.mesh.quads_convert_to_tris(quad_method="BEAUTY", ngon_method="BEAUTY")
    bpy.ops.object.mode_set(mode="OBJECT")

    # Compute safe displacement cap from shortest incident edge so creases never fold.
    bm_cap = bmesh.new()
    bm_cap.from_mesh(obj.data)
    bm_cap.verts.ensure_lookup_table()
    edge_cap = np.array(
        [min((e.calc_length() for e in v.link_edges), default=0.0) * 0.30 for v in bm_cap.verts],
        dtype=np.float32,
    )
    bm_cap.free()

    # Displace refined vault vertices with real bedding ledges & angular fracture relief.
    me = obj.data
    n_verts = len(me.vertices)
    coords = np.empty((n_verts, 3), dtype=np.float32)
    norms = np.empty((n_verts, 3), dtype=np.float32)
    me.vertices.foreach_get("co", coords.ravel())
    me.vertices.foreach_get("normal", norms.ravel())

    weights = np.array([vault_weight(Vector(c)) for c in coords], dtype=np.float32)
    relief = _rock_relief(coords[:, 0], coords[:, 1], coords[:, 2])
    lim = np.minimum(edge_cap, 0.14)
    disp = np.clip(relief * 0.65, -lim, lim * 0.35) * weights
    coords += norms * disp[:, None]
    coords[:, 2] = np.maximum(coords[:, 2], 0.0)
    me.vertices.foreach_set("co", coords.ravel())
    me.update()

    # Trim only far exterior faces to keep total LOD0 draw cost close to today's 59.8k.
    target_tris = 68000
    me.calc_loop_triangles()
    cur_tris = len(me.loop_triangles)
    if cur_tris > target_tris:
        vg_far = obj.vertex_groups.new(name="far_ext")
        far_verts = 0
        for v in me.vertices:
            if vault_weight(v.co) < 0.05:
                vg_far.add([v.index], 1.0, "REPLACE")
                far_verts += 1
        # Estimate ratio strictly on far_ext so vault faces remain untouched.
        excess = cur_tris - target_tris
        far_tris_est = max(1, int(cur_tris * far_verts / max(1, len(me.vertices))))
        ratio = max(0.32, min(0.95, (far_tris_est - excess) / far_tris_est))
        mod = obj.modifiers.new("TrimFar", "DECIMATE")
        mod.ratio = ratio
        mod.vertex_group = "far_ext"
        mod.use_collapse_triangulate = True
        bpy.context.view_layer.objects.active = obj
        bpy.ops.object.modifier_apply(modifier=mod.name)
        if "far_ext" in obj.vertex_groups:
            obj.vertex_groups.remove(obj.vertex_groups["far_ext"])

    _clear_custom_normals(obj)
    me = obj.data
    me.calc_loop_triangles()
    bm2 = bmesh.new()
    bm2.from_mesh(me)
    vault_after = sum(1 for f in bm2.faces if is_inner_vault_face(f.calc_center_median(), f.normal))
    bm2.free()
    return {
        "before_triangles": before_tris,
        "after_triangles": len(me.loop_triangles),
        "vault_faces_before": vault_before,
        "vault_faces_after": vault_after,
    }


def _copy_maps(src_dir: Path, dst_dir: Path, stems: tuple[str, ...]) -> dict:
    hashes = {}
    total = 0
    for s in stems:
        name = f"{s}.png"
        shutil.copy2(src_dir / name, dst_dir / name)
        hashes[name] = _sha256(dst_dir / name)
        total += (dst_dir / name).stat().st_size
    return {"bytes": total, "sha256": hashes}


def build_sea_arch_is(src: Path, dst: Path) -> dict:
    dst.mkdir(parents=True, exist_ok=True)
    maps = _copy_maps(src, dst, ("Stone", "Stone_N", "Stone_ORM"))
    report = {"texture_bytes": maps["bytes"], "sha256": dict(maps["sha256"])}

    for suffix in ("", "_LOD1", "_LOD2"):
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.fbx(filepath=str(src / f"SeaArch{suffix}.fbx"))
        obj = next(o for o in bpy.data.objects if o.type == "MESH")
        obj.name = f"SeaArch_IS{suffix}"
        if suffix == "":
            report["vault_refinement"] = _refine_sea_arch_vault(obj)
        else:
            _clear_custom_normals(obj)
        audit = _mesh_audit(obj)
        out_fbx = dst / f"SeaArch_IS{suffix}.fbx"
        _export_fbx(obj, out_fbx)
        report[obj.name] = audit
        report["sha256"][out_fbx.name] = _sha256(out_fbx)

    (dst / "stats.json").write_text(json.dumps(report, indent=2) + "\n")
    return report


def build_moor_tors_is(src: Path, dst: Path) -> dict:
    dst.mkdir(parents=True, exist_ok=True)
    maps = _copy_maps(src, dst, ("Granite", "Granite_N", "Granite_ORM"))
    report = {"texture_bytes": maps["bytes"], "sha256": dict(maps["sha256"])}

    for suffix in ("", "_LOD1", "_LOD2"):
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.fbx(filepath=str(src / f"MoorTors{suffix}.fbx"))
        obj = next(o for o in bpy.data.objects if o.type == "MESH")
        obj.name = f"MoorTors_IS{suffix}"
        _clear_custom_normals(obj)
        audit = _mesh_audit(obj)
        out_fbx = dst / f"MoorTors_IS{suffix}.fbx"
        _export_fbx(obj, out_fbx)
        report[obj.name] = audit
        report["sha256"][out_fbx.name] = _sha256(out_fbx)

    (dst / "stats.json").write_text(json.dumps(report, indent=2) + "\n")
    return report


def main() -> None:
    args = sys.argv[sys.argv.index("--") + 1 :]
    live_root = Path(args[0])
    out_root = Path(args[1])
    sa = build_sea_arch_is(live_root / "v2/final", out_root / "sea_arch_is")
    mt = build_moor_tors_is(live_root / "tors/jointed", out_root / "moor_tors_is")
    print("SEAARCH_IS:", json.dumps(sa["vault_refinement"]), flush=True)
    for k in ("SeaArch_IS", "SeaArch_IS_LOD1", "SeaArch_IS_LOD2"):
        print(f"  {k}:", json.dumps(sa[k]), flush=True)
    print("MOORTORS_IS:", flush=True)
    for k in ("MoorTors_IS", "MoorTors_IS_LOD1", "MoorTors_IS_LOD2"):
        print(f"  {k}:", json.dumps(mt[k]), flush=True)


if __name__ == "__main__":
    main()
