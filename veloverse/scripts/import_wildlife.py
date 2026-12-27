"""Two editor passes (import, assign); or --check DIR outside Unreal. See wildlife/README.md."""

import importlib.util
import json
import os
import sys
from pathlib import Path

FOLDER = "/Game/Wildlife"
ANIMALS = {
    **dict.fromkeys(("EweChalk", "EwePeat", "LambChalk", "LambPeat"), ("Graze", "Look", "Step")),
    "Cow": ("Graze", "Look", "Chew", "Walk"),
}


def materials(name):
    return [name, name + "Hair"]


def textures(name):
    return [f"T_{part}{suffix}.png" for part in materials(name) for suffix in ("", "_N", "_R")]


def preflight(src):
    stats = {}
    for name, clips in ANIMALS.items():
        for file in [f"{name}.fbx", f"{name}_LOD1.fbx", f"{name}_LOD2.fbx", *textures(name)]:
            header = b"Kaydara FBX Binary" if file.endswith(".fbx") else b"\x89PNG\r\n\x1a\n"
            with (src / file).open("rb") as stream:
                if stream.read(len(header)) != header:
                    raise ValueError(f"Invalid export: {file}")
                if file.endswith(".png"):
                    # Blender emits RGBA8, including the actual lock cutout in A.
                    ihdr = stream.read(18)
                    if ihdr[4:] != b"IHDR" + (2048).to_bytes(4, "big") * 2 + bytes([8, 6]):
                        raise ValueError(f"Expected 2K RGBA texture: {file}")
        item = json.loads((src / f"{name}.json").read_text())
        full, mid, far = item["triangles"]
        budget = 35000 if name == "Cow" else 20000
        cards = item.get("cards", [])
        if (
            item.get("materials") != materials(name)
            or len(cards) != 3
            or not (cards[0] > cards[1] > cards[2] == 0)
        ):
            raise ValueError(f"{name}: invalid material slots or card levels")
        if not 0 < far < mid < full <= budget or not 1 <= item["bones"] <= 12:
            raise ValueError(f"{name}: unexpected mesh budget")
        if set(item["clips"]) != set(clips) or min(item["clips"].values()) <= 0:
            raise ValueError(f"{name}: incorrect takes")
        stats[name] = item
    return stats


def import_stage(src):
    for name in ANIMALS:
        folder = f"{FOLDER}/{name}"
        if lib.assets.does_directory_exist(folder) and not lib.assets.delete_directory(folder):
            raise RuntimeError(f"Cannot replace {folder}")
        for file in (*textures(name), f"{name}.fbx"):
            task = unreal.AssetImportTask()
            task.filename = str(src / file)
            task.destination_path = folder
            task.automated = True
            task.replace_existing = True
            task.save = True
            lib.tools.import_asset_tasks([task])
        lib.assets.save_directory(folder, only_if_is_dirty=True, recursive=True)


def rename(asset, folder, name):
    path = asset.get_path_name().split(".")[0]
    target = f"{folder}/{name}"
    if path != target and not lib.assets.rename_asset(path, target):
        raise RuntimeError(f"Cannot rename {path} to {target}")


def material(folder, part):
    graph = lib.Graph("M_" + part, folder)
    samples = []
    for suffix, kind in (("", "colour"), ("_N", "normal"), ("_R", "masks")):
        tex = unreal.load_asset(f"{folder}/T_{part}{suffix}")
        if not isinstance(tex, unreal.Texture):
            raise RuntimeError(f"Missing texture {part}{suffix}")
        if suffix:
            settings = unreal.TextureCompressionSettings
            tex.set_editor_property(
                "compression_settings",
                settings.TC_NORMALMAP if suffix == "_N" else settings.TC_MASKS,
            )
            tex.set_editor_property("srgb", False)
            if suffix == "_N":
                tex.set_editor_property("flip_green_channel", True)
            lib.assets.save_loaded_asset(tex, False)
        samples.append(graph.sample(tex, kind=kind))
    colour, normal, rough = samples
    graph.material.set_editor_property("blend_mode", unreal.BlendMode.BLEND_MASKED)
    graph.output(
        colour=graph.mask(colour, "rgb"),
        normal=normal,
        rough=graph.mask(rough, "r"),
        opacity_mask=graph.mask(colour, "a"),
        specular=0.24,
    )
    return graph.finish(two_sided=True, opacity_mask_clip_value=0.31, used_with_skeletal_mesh=True)


def assign_stage(src, stats):
    editor = unreal.get_editor_subsystem(unreal.SkeletalMeshEditorSubsystem)
    for name, item in stats.items():
        folder = f"{FOLDER}/{name}"
        assets = [unreal.load_asset(p) for p in lib.assets.list_assets(folder, recursive=True)]
        meshes = [a for a in assets if isinstance(a, unreal.SkeletalMesh)]
        takes = [a for a in assets if isinstance(a, unreal.AnimSequence)]
        texture = unreal.load_asset(f"{folder}/T_{name}")
        if (
            len(meshes) != 1
            or len(takes) != len(item["clips"])
            or not isinstance(texture, unreal.Texture)
        ):
            raise RuntimeError(f"Incomplete import: {folder}")
        mesh = meshes[0]
        for clip, frames in item["clips"].items():
            matches = [a for a in takes if a.get_name().lower().endswith(clip.lower())]
            if len(matches) != 1 or abs(matches[0].get_play_length() - frames / 24) > 0.05:
                raise RuntimeError(f"{name}: missing or wrong duration: {clip}")
            rename(matches[0], folder, f"A_{name}_{clip}")
        for lod in (1, 2):
            file = str(src / f"{name}_LOD{lod}.fbx")
            if editor.import_lod(mesh, lod, file) != lod:
                raise RuntimeError(f"Failed to import {file}")
        verts = [editor.get_num_verts(mesh, i) for i in range(editor.get_lod_count(mesh))]
        if len(verts) != 3 or not verts[0] > verts[1] > verts[2] > 0:
            raise RuntimeError(f"{name}: unexpected LODs {verts}")
        mats = {part.lower(): material(folder, part) for part in item["materials"]}
        slots = mesh.get_editor_property("materials")
        if len(slots) != len(mats):
            raise RuntimeError(f"{name}: wrong slot count")
        for slot in slots:
            key = str(slot.get_editor_property("material_slot_name")).lower()
            slot.set_editor_property("material_interface", mats.pop(key))
        mesh.set_editor_property("materials", slots)
        lib.assets.save_loaded_asset(mesh, False)
        rename(mesh, folder, f"SK_{name}")
        unreal.log(f"WILDLIFE {name}: vertices {verts}, clips {item['clips']}")
    lib.assets.save_directory(FOLDER, only_if_is_dirty=False, recursive=True)


if __name__ == "__main__":
    if "--check" in sys.argv:
        print(f"Checked {len(preflight(Path(sys.argv[sys.argv.index('--check') + 1])))} animals")
    else:
        import unreal

        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        src = Path(os.environ.get("OC_WILDLIFE", "/workspace/ue/fab_prep/wildlife"))
        stats = preflight(src)
        stage = os.environ["OC_STAGE"]
        if stage == "import":
            import_stage(src)
        elif stage == "assign":
            assign_stage(src, stats)
        else:
            raise ValueError(f"Unknown OC_STAGE {stage}")
