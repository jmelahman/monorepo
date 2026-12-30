"""EastSound asset only. See bridges/README.md for two-pass editor import."""

import hashlib
import importlib.util
import json
import os
import sys
from pathlib import Path

FOLDER = "/Game/World/Bridges/EastSound"
STEMS = ("EastSound", "EastSound_LOD1", "EastSound_LOD2")


SLOTS = ("Ashlar", "Freestone", "Macadam", "Iron", "Brass", "Lantern", "Tide")
MAPS = tuple(slot + suffix for slot in (*SLOTS[:3], "Tide") for suffix in ("", "_N", "_ORM"))


def preflight(src):
    stats = json.loads((src / "geometry.json").read_text())

    def checked(name, header):
        data = (src / name).read_bytes()
        if not data.startswith(header) or hashlib.sha256(data).hexdigest() != stats["sha256"][name]:
            raise ValueError(f"Stale or invalid {name}")
        return len(data)

    for name in MAPS:
        checked(name + ".png", b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR\0\0\x08\0\0\0\x08\0\x08\x02")
    checked("profile.json", b"[[")
    profile = json.loads((src / "profile.json").read_text())
    if len(profile) != 133 or profile[66] != [2036.81, -3514.18, 19.95]:
        raise ValueError("Wrong East Sound alignment")
    previous = 100001
    for stem, budget in zip(STEMS, (60000, 40000, 18000), strict=True):
        checked(stem + ".fbx", b"Kaydara FBX Binary  \x00\x1a\x00")
        info = stats[stem]
        count = info["triangles"]
        if type(count) is not int or not 0 < count < previous or count > budget:
            raise ValueError(f"{stem}: triangle budget or LOD order")
        previous = count
        x, y, z = info["size"]
        if info["slots"] != list(SLOTS) or not (
            132 <= x < 132.1 and 10.19 < y < 10.21 and 32.74 < z < 32.76
        ):
            raise ValueError(f"{stem}: wrong slots or scale")


def import_stage(src):
    for name in MAPS:
        lib.import_file(str(src / (name + ".png")), FOLDER)
    task = unreal.AssetImportTask()
    task.filename = str(src / "EastSound.fbx")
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
    mesh = unreal.load_asset(FOLDER + "/EastSound")
    if not isinstance(mesh, unreal.StaticMesh):
        raise RuntimeError("Missing East Sound static mesh")
    labels = [str(slot.material_slot_name) for slot in mesh.get_editor_property("static_materials")]
    if sorted(labels) != sorted(SLOTS):
        raise RuntimeError(f"Unexpected East Sound materials: {labels}")
    for i, stem in enumerate(STEMS[1:], 1):
        if editor.import_lod(mesh, i, str(src / (stem + ".fbx"))) != i:
            raise RuntimeError(f"Cannot import {stem}")
    if editor.get_lod_count(mesh) != 3 or not editor.set_lod_screen_sizes(mesh, [1.0, 0.19, 0.078]):
        raise RuntimeError("Could not set up East Sound LODs")
    for slot, label in enumerate(labels):
        material = make_material(label)
        mesh.set_material(slot, material)
    lib.assets.save_loaded_asset(mesh, False)


def make_material(label):
    g = lib.Graph("M_EastSound_" + label, FOLDER, in_place=True)
    if label in ("Iron", "Brass"):
        g.output(
            colour=(0.024, 0.047, 0.049) if label == "Iron" else (0.56, 0.29, 0.086),
            rough=0.32,
            metallic=0.78,
        )
        return g.finish()
    if label == "Lantern":
        g.output(
            colour=(0.94, 0.65, 0.34),
            rough=0.32,
            emissive=g.mul(g.const((1, 0.43, 0.11)), g.param("Glow", 0.12)),
        )
        return g.finish()
    colour, normal, orm = [
        unreal.load_asset(FOLDER + "/" + name) for name in (label, label + "_N", label + "_ORM")
    ]
    if not all(isinstance(tex, unreal.Texture) for tex in (colour, normal, orm)):
        raise RuntimeError("Missing East Sound or maps; run import first")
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
        print("Checked East Sound, three LODs and baked maps")
    else:
        import unreal

        src = Path(os.environ["OC_EAST_SOUND"])
        preflight(src)
        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        {"import": import_stage, "assign": assign_stage}[os.environ["OC_STAGE"]](src)
