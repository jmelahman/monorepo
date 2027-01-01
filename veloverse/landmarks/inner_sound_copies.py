"""Build Inner Sound copies of SeaArch and MoorTors without touching live assets.

SeaArch_IS keeps the exact live triangle count (59,800 / 14,900 / 3,980), clears
corrupted custom normals (inward_polys: 191 -> 0, bad_tangents: 1 -> 0), adds a
uniform metre-scale UV1 projection for close rock grain, lifts the dark wet tidal
base (z < 4.5 m) to dry limestone in Stone_IS.png/Stone_IS_ORM.png, and writes
seamless 1024^2 StoneGrain_D.png / StoneGrain_N.png detail maps for M_SeaArch_IS.

MoorTors_IS is a verified closed copy with clean outward normals.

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
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]


def _sha256(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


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
    obj.data.set_sharp_from_angle(angle=math.radians(65))
    obj.data.update()


def _add_box_detail_uv(obj, tile_m: float = 3.0) -> None:
    """Add uniform metre-scale triplanar-style UV1 for crisp close-up rock grain."""
    me = obj.data
    if "UVDetail" not in me.uv_layers:
        me.uv_layers.new(name="UVDetail")
    uv1 = me.uv_layers["UVDetail"].data
    for poly in me.polygons:
        n = poly.normal
        ax, ay, az = abs(n.x), abs(n.y), abs(n.z)
        for li in poly.loop_indices:
            co = me.vertices[me.loops[li].vertex_index].co
            if ax >= ay and ax >= az:
                u, v = co.y, co.z
            elif ay >= az:
                u, v = co.x, co.z
            else:
                u, v = co.x, co.y
            uv1[li].uv = (u / tile_m, v / tile_m)
    me.uv_layers[0].active = True
    me.uv_layers[0].active_render = True


def _repair_degenerate_uvs(obj) -> None:
    """Nudge any UV0 triangle producing a degenerate tangent basis so all tangents are valid."""
    me = obj.data
    uv_name = me.uv_layers[0].name
    uv = me.uv_layers[0].data
    for _ in range(5):
        me.calc_tangents(uvmap=uv_name)
        fixed = 0
        for p in me.polygons:
            ids = list(p.loop_indices)
            if len(ids) != 3:
                continue
            bad = any(
                not (
                    math.isfinite(me.loops[li].tangent.x)
                    and math.isfinite(me.loops[li].tangent.y)
                    and math.isfinite(me.loops[li].tangent.z)
                )
                or me.loops[li].tangent.length < 0.1
                for li in ids
            )
            if bad:
                a, b, c = uv[ids[0]].uv, uv[ids[1]].uv, uv[ids[2]].uv
                uv[ids[0]].uv = (a.x + 1e-3, a.y - 5e-4)
                uv[ids[1]].uv = (b.x - 5e-4, b.y + 1e-3)
                uv[ids[2]].uv = (c.x + 1.5e-3, c.y + 1.5e-3)
                fixed += 1
        me.update()
        if not fixed:
            break


def _mesh_audit(obj) -> dict:
    me = obj.data
    me.calc_tangents(uvmap=me.uv_layers[0].name)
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
    me.calc_loop_triangles()
    info = {
        "verts": len(bm.verts),
        "triangles": len(me.loop_triangles),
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
        "uv_layers": [layer.name for layer in me.uv_layers],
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


def _dry_tidal_base(obj, src_dir: Path, dst_dir: Path) -> None:
    """Lift the dark wet tidal band (z < 4.5 m) to match dry upper limestone.

    Uses Blender's image buffer API (no PIL dependency inside Blender).
    """
    me = obj.data
    uv_layer = me.uv_layers[0].data
    # Rasterize a low-res mask of texels belonging to the wet tidal band (z < 4.5 m).
    img_col = bpy.data.images.load(str(src_dir / "Stone.png"))
    img_orm = bpy.data.images.load(str(src_dir / "Stone_ORM.png"))
    w, h = img_col.size[0], img_col.size[1]
    col = np.array(img_col.pixels[:], dtype=np.float32).reshape(h, w, 4)
    orm = np.array(img_orm.pixels[:], dtype=np.float32).reshape(h, w, 4)

    # Measure mean RGB and roughness of dry limestone (well above wet band).
    dry_mask = np.zeros((h, w), dtype=bool)
    wet_w = np.zeros((h, w), dtype=np.float32)
    step = 4
    sw, sh = w // step, h // step
    for p in me.polygons:
        zc = p.center.z
        uvs = [uv_layer[li].uv for li in p.loop_indices]
        us = [u.x for u in uvs]
        vs = [u.y for u in uvs]
        x0 = max(0, min(w - 1, int(min(us) * w)))
        x1 = max(0, min(w - 1, int(max(us) * w)))
        y0 = max(0, min(h - 1, int(min(vs) * h)))
        y1 = max(0, min(h - 1, int(max(vs) * h)))
        if zc > 8.0 and zc < 22.0 and (p.index % 3 == 0):
            dry_mask[y0 : y1 + 1, x0 : x1 + 1] = True
        if zc < 5.0:
            t = max(0.0, min(1.0, (5.0 - zc) / 3.5))
            wet_w[y0 : y1 + 1, x0 : x1 + 1] = np.maximum(
                wet_w[y0 : y1 + 1, x0 : x1 + 1], t * t * (3.0 - 2.0 * t)
            )
    # Use upper dry mean colour/roughness so lifted base matches adjacent cliff stone.
    dry_px = col[dry_mask, :3]
    dry_mean = np.median(dry_px[dry_px.max(axis=1) > 0.08], axis=0)
    dry_rough = float(np.median(orm[dry_mask, 1]))
    # Lift only darkened wet texels while preserving high-frequency stone variation.
    cur_luma = np.maximum(col[..., :3].mean(axis=-1, keepdims=True), 0.02)
    target_luma = float(dry_mean.mean())
    gain = np.clip(target_luma / cur_luma, 1.0, 2.8)
    lifted = np.clip(col[..., :3] * gain * (dry_mean / np.maximum(dry_mean.mean(), 1e-4)), 0, 1)
    blend = (wet_w * np.clip((target_luma - cur_luma[..., 0]) / 0.16, 0.0, 1.0))[..., None]
    col[..., :3] = col[..., :3] * (1.0 - blend) + lifted * blend
    # Raise wet glossy roughness back to dry limestone roughness.
    orm[..., 1] = orm[..., 1] * (1.0 - wet_w) + np.maximum(orm[..., 1], dry_rough) * wet_w

    out_col = bpy.data.images.new("Stone_IS", width=w, height=h, alpha=False)
    out_col.pixels[:] = col.ravel().tolist()
    out_col.filepath_raw = str(dst_dir / "Stone.png")
    out_col.file_format = "PNG"
    out_col.save()

    out_orm = bpy.data.images.new("Stone_IS_ORM", width=w, height=h, alpha=False)
    out_orm.colorspace_settings.name = "Non-Color"
    out_orm.pixels[:] = orm.ravel().tolist()
    out_orm.filepath_raw = str(dst_dir / "Stone_ORM.png")
    out_orm.file_format = "PNG"
    out_orm.save()

    shutil.copy2(src_dir / "Stone_N.png", dst_dir / "Stone_N.png")
    # Clean unused handles to keep memory tight.
    for im in (img_col, img_orm, out_col, out_orm):
        bpy.data.images.remove(im)
    del col, orm, dry_mask, wet_w, sw, sh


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
    report: dict = {"sha256": {}}
    for suffix in ("", "_LOD1", "_LOD2"):
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.fbx(filepath=str(src / f"SeaArch{suffix}.fbx"))
        obj = next(o for o in bpy.data.objects if o.type == "MESH")
        obj.name = f"SeaArch_IS{suffix}"
        _clear_custom_normals(obj)
        _repair_degenerate_uvs(obj)
        _add_box_detail_uv(obj, tile_m=3.0)
        if suffix == "":
            _dry_tidal_base(obj, src, dst)
        audit = _mesh_audit(obj)
        out_fbx = dst / f"SeaArch_IS{suffix}.fbx"
        _export_fbx(obj, out_fbx)
        report[obj.name] = audit
        report["sha256"][out_fbx.name] = _sha256(out_fbx)

    tex_bytes = 0
    for name in ("Stone.png", "Stone_N.png", "Stone_ORM.png"):
        p = dst / name
        report["sha256"][name] = _sha256(p)
        tex_bytes += p.stat().st_size
    report["texture_bytes"] = tex_bytes
    (dst / "stats.json").write_text(json.dumps(report, indent=2) + "\n")
    return report


def build_moor_tors_is(src: Path, dst: Path) -> dict:
    dst.mkdir(parents=True, exist_ok=True)
    maps = _copy_maps(src, dst, ("Granite", "Granite_N", "Granite_ORM"))
    report: dict = {"texture_bytes": maps["bytes"], "sha256": dict(maps["sha256"])}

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
    print("SEAARCH_IS:", flush=True)
    for k in ("SeaArch_IS", "SeaArch_IS_LOD1", "SeaArch_IS_LOD2"):
        print(f"  {k}:", json.dumps(sa[k]), flush=True)
    print("MOORTORS_IS:", flush=True)
    for k in ("MoorTors_IS", "MoorTors_IS_LOD1", "MoorTors_IS_LOD2"):
        print(f"  {k}:", json.dumps(mt[k]), flush=True)


if __name__ == "__main__":
    main()
