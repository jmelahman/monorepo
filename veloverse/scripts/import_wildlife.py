"""Two editor passes (import, assign); or --check DIR outside Unreal. See wildlife/README.md."""

import importlib.util
import json
import os
import sys
from pathlib import Path

FOLDER = "/Game/Wildlife"
ANIMALS = {
    **dict.fromkeys(("EweChalk", "EwePeat", "LambChalk", "LambPeat"), ("Graze", "Look", "Step")),
    **dict.fromkeys(("Gull", "Crow"), ("Glide", "Bank", "Flap", "Stand")),
    **dict.fromkeys(("Cow", "Calf"), ("Graze", "Look", "Chew")),
    **dict.fromkeys(("Stag", "Hind"), ("Graze", "Alert", "Walk")),
}


def preflight(src):
    stats = {}
    for name, clips in ANIMALS.items():
        for file in [f"{name}.fbx", f"{name}_LOD1.fbx", f"{name}_LOD2.fbx", f"T_{name}.png"]:
            header = b"Kaydara FBX Binary" if file.endswith(".fbx") else b"\x89PNG\r\n\x1a\n"
            with (src / file).open("rb") as stream:
                if stream.read(len(header)) != header:
                    raise ValueError(f"Invalid export: {file}")
        item = json.loads((src / f"{name}.json").read_text())
        full, mid, far = item["triangles"]
        if not 0 < far < mid < full <= 25000 or not 1 <= item["bones"] <= 12:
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
        for file in (f"T_{name}.png", f"{name}.fbx"):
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


def assign_stage(src, stats):
    editor = unreal.get_editor_subsystem(unreal.SkeletalMeshEditorSubsystem)
    graph = lib.Graph("M_Wildlife", FOLDER)
    d = graph.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-900, parameter_name="D")
    d.set_editor_property("texture", unreal.load_asset("/Engine/EngineResources/DefaultTexture"))
    graph.output(colour=graph.mask(d, "rgb"), rough=0.83, specular=0.24)
    graph.material.set_editor_property("used_with_skeletal_mesh", True)
    master = graph.finish()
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
        mat = lib.instance(f"MI_{name}", master, folder, textures={"D": texture})
        slots = mesh.get_editor_property("materials")
        for slot in slots:
            slot.set_editor_property("material_interface", mat)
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
