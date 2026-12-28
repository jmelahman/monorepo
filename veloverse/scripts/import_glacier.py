"""Glacier asset only. See landmarks/glacier.md for two-pass editor import."""

import hashlib
import importlib.util
import json
import os
import sys
from pathlib import Path

FOLDER = "/Game/World/Landmarks/Glacier"
STEMS = ("Glacier", "Glacier_LOD1", "Glacier_LOD2")


SLOTS = ("Firn", "Terminus")
MAPS = tuple(slot + suffix for slot in SLOTS for suffix in ("", "_N", "_ORM"))


def preflight(src):
    stats = json.loads((src / "stats.json").read_text())

    def checked(name, header):
        data = (src / name).read_bytes()
        if not data.startswith(header) or hashlib.sha256(data).hexdigest() != stats["sha256"][name]:
            raise ValueError(f"Stale or invalid {name}")
        return len(data)

    size = sum(
        checked(name + ".png", b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR\0\0\x10\0\0\0\x10\0")
        for name in MAPS
    )
    if (
        size != stats["texture_bytes"]
        or stats["source_triangles"] != stats["Glacier"]["triangles"] * 256
    ):
        raise ValueError("Inconsistent glacier bake")
    previous = 100001
    for stem, budget in zip(STEMS, (100000, 20000, 5000), strict=True):
        checked(stem + ".fbx", b"Kaydara FBX Binary  \x00\x1a\x00")
        info = stats[stem]
        count = info["triangles"]
        if type(count) is not int or not 0 < count < previous or count > budget:
            raise ValueError(f"{stem}: triangle budget or LOD order")
        previous = count
        x, y, z = info["size_m"]
        if info["slots"] != list(SLOTS) or not (160 < x < 171 and 315 < y < 322 and 105 < z < 130):
            raise ValueError(f"{stem}: wrong slots or scale")


def import_stage(src):
    for name in MAPS:
        lib.import_file(str(src / (name + ".png")), FOLDER)
    task = unreal.AssetImportTask()
    task.filename = str(src / "Glacier.fbx")
    task.destination_path = FOLDER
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
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)


def assign_stage(src):
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    mesh = unreal.load_asset(FOLDER + "/Glacier")
    if (
        not isinstance(mesh, unreal.StaticMesh)
        or len(mesh.get_editor_property("static_materials")) != 2
    ):
        raise RuntimeError("Expected the two-slot glacier mesh")
    for i, stem in enumerate(STEMS[1:], 1):
        if editor.import_lod(mesh, i, str(src / (stem + ".fbx"))) != i:
            raise RuntimeError(f"Cannot import {stem}")
    if editor.get_lod_count(mesh) != 3 or not editor.set_lod_screen_sizes(mesh, [1.0, 0.19, 0.078]):
        raise RuntimeError("Could not set up glacier LODs")
    for slot, label in enumerate(SLOTS):
        material = make_material(label)
        mesh.set_material(slot, material)
    lib.assets.save_loaded_asset(mesh, False)


def make_material(label):
    colour, normal, orm = [
        unreal.load_asset(FOLDER + "/" + name) for name in (label, label + "_N", label + "_ORM")
    ]
    if not all(isinstance(tex, unreal.Texture) for tex in (colour, normal, orm)):
        raise RuntimeError("Missing glacier or maps; run import first")
    for texture, compression in (
        (normal, unreal.TextureCompressionSettings.TC_NORMALMAP),
        (orm, unreal.TextureCompressionSettings.TC_MASKS),
    ):
        texture.set_editor_property("compression_settings", compression)
        texture.set_editor_property("srgb", False)
        lib.assets.save_loaded_asset(texture, False)
    # Blender and the atlas bake use OpenGL tangent Y.
    normal.set_editor_property("flip_green_channel", True)
    lib.assets.save_loaded_asset(normal, False)
    g = lib.Graph("M_Glacier_" + label, FOLDER)
    masks = g.sample(orm, kind="masks")
    g.output(
        colour=g.sample(colour),
        normal=g.sample(normal, kind="normal"),
        ao=g.mask(masks, "r"),
        rough=g.mask(masks, "g"),
    )
    return g.finish()


if __name__ == "__main__":
    if "--check" in sys.argv:
        preflight(Path(sys.argv[sys.argv.index("--check") + 1]))
        print("Checked glacier, three LODs and baked maps")
    else:
        import unreal

        src = Path(os.environ["OC_GLACIER"])
        preflight(src)
        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        {"import": import_stage, "assign": assign_stage}[os.environ["OC_STAGE"]](src)
