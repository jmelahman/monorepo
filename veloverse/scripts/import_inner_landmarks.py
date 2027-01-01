"""Import Inner Sound landmark copies into /Game/World_v2/Landmarks (two-pass).

Run in separate full editor sessions via scripts/ue_run.sh with OC_EDITOR=1:
  OC_STAGE=import  OC_INNER_LANDMARKS=<dir>  scripts/ue_run.sh scripts/import_inner_landmarks.py LOG
  OC_STAGE=assign  OC_INNER_LANDMARKS=<dir>  scripts/ue_run.sh scripts/import_inner_landmarks.py LOG

Never modifies /Game/World/Landmarks (live world assets stay untouched).
SeaArch_IS keeps the exact live triangle count (59,800) and layers repeated
close rock-grain detail colour and normal tilt using UVDetail (UV1), matching
the pattern in import_jade_falls.py (e97b3c1a3).
"""

import hashlib
import importlib.util
import json
import os
import sys
from pathlib import Path

ROOT = "/Game/World_v2/Landmarks"
SPECS = (
    ("sea_arch_is", "SeaArch_IS", ("Stone", "Stone_N", "Stone_ORM"), "M_SeaArch_IS", 59800),
    (
        "moor_tors_is",
        "MoorTors_IS",
        ("Granite", "Granite_N", "Granite_ORM"),
        "M_MoorTors_IS",
        94300,
    ),
)
# Clean middle of the granite atlas for repeated close rock grain (matches import_jade_falls.py).
GRAIN_SCAN = "coast/granite_cliff_rivav/T_granite_cliff_rivav"
GRAIN_BOX = ((0.12, 0.72), (0.12, 0.6))
GRAIN_MEAN = 0.142


def preflight(src_root: Path) -> None:
    for subdir, stem, maps, _, max_tris in SPECS:
        src = src_root / subdir
        stats = json.loads((src / "stats.json").read_text())
        for name in (*maps, stem, f"{stem}_LOD1", f"{stem}_LOD2"):
            ext = ".png" if name in maps else ".fbx"
            file = src / f"{name}{ext}"
            data = file.read_bytes()
            if hashlib.sha256(data).hexdigest() != stats["sha256"][file.name]:
                raise ValueError(f"Hash mismatch for {file}")
        prev = max_tris + 1
        for suffix in ("", "_LOD1", "_LOD2"):
            info = stats[f"{stem}{suffix}"]
            if (
                info["boundary_edges"] != 0
                or info["non_manifold_edges"] != 0
                or info["inward_polys"] != 0
                or info["bad_tangents"] != 0
                or info["bad_normals"] != 0
                or not 0 < info["triangles"] < prev
            ):
                raise ValueError(f"Invalid mesh audit for {stem}{suffix}: {info}")
            prev = info["triangles"]


def import_stage(lib, src_root: Path) -> None:
    for subdir, stem, maps, _, _ in SPECS:
        src = src_root / subdir
        folder = f"{ROOT}/{stem}"
        for name in maps:
            lib.import_file(str(src / f"{name}.png"), folder)
        task = unreal.AssetImportTask()
        task.filename = str(src / f"{stem}.fbx")
        task.destination_path = folder
        task.automated = task.replace_existing = task.save = True
        options = unreal.FbxImportUI()
        options.import_materials = options.import_textures = options.import_as_skeletal = False
        data = options.static_mesh_import_data
        data.set_editor_property("auto_generate_collision", False)
        data.set_editor_property("generate_lightmap_u_vs", False)
        data.set_editor_property(
            "normal_import_method", unreal.FBXNormalImportMethod.FBXNIM_IMPORT_NORMALS
        )
        task.options = options
        lib.tools.import_asset_tasks([task])
        lib.assets.save_directory(folder, only_if_is_dirty=True, recursive=True)


def _detail_grain(g, repeat: float = 1.0):
    """Repeated walk over the clean middle of the granite atlas using UV1 (UVDetail).

    Follows import_jade_falls.grain(): non-tiling scan folds back at each edge and
    flips the tangent normal tilt to match, adding crisp close-range grain at 6-30 m.
    """
    colour, bump = (unreal.load_asset(f"/Game/Megascans/{GRAIN_SCAN}_{k}") for k in "DN")
    if not colour or not bump:
        return None
    uv = g.node(
        unreal.MaterialExpressionTextureCoordinate,
        coordinate_index=1,
        u_tiling=repeat,
        v_tiling=repeat,
    )
    where, turn = (g.node(unreal.MaterialExpressionAppendVector) for _ in range(2))
    for channel, pin, (low, wide) in zip("rg", "AB", GRAIN_BOX, strict=True):
        part = g.link(g.mask(uv, channel), g.node(unreal.MaterialExpressionFrac))
        centred = g.add(g.mul(part, 2.0), -1.0)
        fold = g.link(centred, g.node(unreal.MaterialExpressionAbs))
        g.link(g.add(g.mul(fold, wide), low), where, pin)
        steep = g.saturate(g.add(g.mul(centred, 1000.0), 0.5))
        g.link(g.add(g.mul(steep, 2.0), -1.0), turn, pin)
    shade = g.add(g.mul(g.mask(g.sample(colour, where), "g"), 0.26 / GRAIN_MEAN), 0.74)
    tilt = g.mul(g.mul(g.mask(g.sample(bump, where, "normal"), "rg"), turn), 0.9)
    flat = g.node(unreal.MaterialExpressionAppendVector)
    g.link(tilt, flat, "A")
    g.link(g.const(0.0), flat, "B")
    return shade, flat


def assign_stage(lib, src_root: Path) -> None:
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    for subdir, stem, maps, mat_name, _ in SPECS:
        src = src_root / subdir
        folder = f"{ROOT}/{stem}"
        mesh = unreal.load_asset(f"{folder}/{stem}")
        colour, normal, orm = [unreal.load_asset(f"{folder}/{n}") for n in maps]
        if not isinstance(mesh, unreal.StaticMesh) or not all(
            isinstance(t, unreal.Texture) for t in (colour, normal, orm)
        ):
            raise RuntimeError(f"Missing {stem} or maps; run import stage first")
        for tex, comp in (
            (normal, unreal.TextureCompressionSettings.TC_NORMALMAP),
            (orm, unreal.TextureCompressionSettings.TC_MASKS),
        ):
            tex.set_editor_property("compression_settings", comp)
            tex.set_editor_property("srgb", False)
            lib.assets.save_loaded_asset(tex, False)
        normal.set_editor_property("flip_green_channel", True)
        lib.assets.save_loaded_asset(normal, False)
        for i, suffix in enumerate(("_LOD1", "_LOD2"), 1):
            if editor.import_lod(mesh, i, str(src / f"{stem}{suffix}.fbx")) != i:
                raise RuntimeError(f"Cannot import {stem}{suffix}")
        if editor.get_lod_count(mesh) != 3 or not editor.set_lod_screen_sizes(
            mesh, [1.0, 0.19, 0.078]
        ):
            raise RuntimeError(f"Could not set LOD screen sizes on {stem}")
        g = lib.Graph(mat_name, folder)
        masks = g.sample(orm, kind="masks")
        base_col = g.sample(colour)
        base_norm = g.sample(normal, kind="normal")
        if stem == "SeaArch_IS":
            detail = _detail_grain(g, repeat=0.5)
            if detail is not None:
                speck, tilt = detail
                base_col = g.mul(base_col, speck)
                base_norm = g.add(g.mask(base_norm, "rgb"), tilt)
        g.output(
            colour=base_col,
            normal=base_norm,
            ao=g.mask(masks, "r"),
            rough=g.mask(masks, "g"),
        )
        mesh.set_material(0, g.finish())
        lib.assets.save_loaded_asset(mesh, False)


if __name__ == "__main__":
    if "--check" in sys.argv:
        preflight(Path(sys.argv[sys.argv.index("--check") + 1]))
        print("Checked Inner Sound landmark copies, LODs and maps")
    else:
        import unreal  # ty: ignore[unresolved-import]

        src_root = Path(os.environ["OC_INNER_LANDMARKS"])
        preflight(src_root)
        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        {"import": import_stage, "assign": assign_stage}[os.environ["OC_STAGE"]](lib, src_root)
