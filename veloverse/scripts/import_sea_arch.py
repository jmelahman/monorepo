"""Sea arch asset only. See landmarks/README.md for two-pass editor import."""

import hashlib
import importlib.util
import json
import os
import sys
from pathlib import Path

FOLDER = "/Game/World/Landmarks/SeaArch"
STEMS = ("SeaArch", "SeaArch_LOD1", "SeaArch_LOD2")


def preflight(src):
    stats = json.loads((src / "stats.json").read_text())

    def checked(name, header):
        data = (src / name).read_bytes()
        if not data.startswith(header) or hashlib.sha256(data).hexdigest() != stats["sha256"][name]:
            raise ValueError(f"Stale or invalid {name}")
        return len(data)

    size = checked("Grain.png", b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR\0\0\x10\0\0\0\x10\0")
    if size != stats["texture_bytes"] or stats["texture_span_m"] != 80 or stats["sea_level_m"] != 3:
        raise ValueError("Inconsistent grain or water level")
    previous = 60001
    for stem, budget in zip(STEMS, (60000, 15000, 4000), strict=True):
        checked(stem + ".fbx", b"Kaydara FBX Binary  \x00\x1a\x00")
        info = stats[stem]
        count = info["triangles"]
        if type(count) is not int or not 0 < count < previous or count > budget:
            raise ValueError(f"{stem}: triangle budget or LOD order")
        previous = count
        x, y, z = info["size_m"]
        if info["slots"] != ["Limestone"] or not (60 < x < 70 and 28 < y < 35 and 32 < z < 38):
            raise ValueError(f"{stem}: wrong slots or scale")


def import_stage(src):
    lib.import_file(str(src / "Grain.png"), FOLDER)
    task = unreal.AssetImportTask()
    task.filename = str(src / "SeaArch.fbx")
    task.destination_path = FOLDER
    task.automated = task.replace_existing = task.save = True
    options = unreal.FbxImportUI()
    options.import_materials = options.import_textures = options.import_as_skeletal = False
    data = options.static_mesh_import_data
    data.set_editor_property("vertex_color_import_option", unreal.VertexColorImportOption.REPLACE)
    data.set_editor_property("auto_generate_collision", False)
    data.set_editor_property("generate_lightmap_u_vs", False)
    data.set_editor_property(
        "normal_import_method", unreal.FBXNormalImportMethod.FBXNIM_IMPORT_NORMALS
    )
    task.options = options
    lib.tools.import_asset_tasks([task])
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)


def assign_stage(src):
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    mesh = unreal.load_asset(FOLDER + "/SeaArch")
    grain = unreal.load_asset(FOLDER + "/Grain")
    if not isinstance(mesh, unreal.StaticMesh) or not isinstance(grain, unreal.Texture):
        raise RuntimeError("Missing sea arch or grain; run import first")
    for i, stem in enumerate(STEMS[1:], 1):
        if editor.import_lod(mesh, i, str(src / (stem + ".fbx"))) != i:
            raise RuntimeError(f"Cannot import {stem}")
    if editor.get_lod_count(mesh) != 3 or not editor.set_lod_screen_sizes(mesh, [1.0, 0.19, 0.078]):
        raise RuntimeError("Could not set up sea arch LODs")
    g = lib.Graph("M_SeaArch", FOLDER)
    vertex = g.node(unreal.MaterialExpressionVertexColor)
    tone = g.link(vertex, g.node(unreal.MaterialExpressionSaturate), pin_a="A")
    planes = []
    for i, c in enumerate("rgb"):
        uv = g.node(unreal.MaterialExpressionTextureCoordinate, coordinate_index=i)
        planes.append(g.mul(g.sample(grain, uv), g.mask(vertex, c)))
    g.output(colour=g.mul(g.add(g.add(*planes[:2]), planes[2]), tone), rough=0.76)
    mesh.set_material(0, g.finish())
    lib.assets.save_loaded_asset(mesh, False)


if __name__ == "__main__":
    if "--check" in sys.argv:
        preflight(Path(sys.argv[sys.argv.index("--check") + 1]))
        print("Checked sea arch, three LODs and grain")
    else:
        import unreal

        src = Path(os.environ["OC_SEA_ARCH"])
        preflight(src)
        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        {"import": import_stage, "assign": assign_stage}[os.environ["OC_STAGE"]](src)
