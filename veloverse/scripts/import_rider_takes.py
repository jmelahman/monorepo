"""Imports only a rider fit's four animation takes (import_rider.py's takes, from another bike's
bars) into their own folder, beside the shared rider.

    OC_RIDER_FBX=<the fit's export folder> OC_TAKES_DEST=/Game/Rider/Takes_Endurance_Male \
        bash scripts/ue_run.sh import_rider_takes.py takes_endurance_male.log

Only the animations are imported: an Interchange pipeline override hands the takes the body's
skeleton (/Game/Rider/Body/rider_Skeleton, or OC_TAKES_SKELETON), since they play on that body's
mesh (RidePawn's URiderAnim) and AnimSequence.skeleton can't be set from Python afterwards. The
assign stage gives the takes their names and fails if any is on another skeleton. The body's
skeleton is never saved. The destination folder is deleted first, so it must not be one of the
live folders.
"""

import importlib.util
import os

import unreal

here = os.path.dirname(os.path.abspath(globals().get("__file__") or "/workspace/ue/scripts/x.py"))
spec = importlib.util.spec_from_file_location("ue_lib", os.path.join(here, "ue_lib.py"))
lib = importlib.util.module_from_spec(spec)
spec.loader.exec_module(lib)

SRC = os.environ.get("OC_RIDER_FBX", "/workspace/ue/fab_prep/rider")
FOLDER = os.environ["OC_TAKES_DEST"]
STAGE = os.environ.get("OC_STAGE", "import")
# The takes play on a body's mesh, so they belong to that body's skeleton: the male's by
# default, the female's (/Game/Rider/Body_Female/rider_Skeleton) for her fits.
SHARED_SKELETON = os.environ.get("OC_TAKES_SKELETON", "/Game/Rider/Body/rider_Skeleton")
LIVE = ("/Game/Rider/Body", "/Game/Rider/Body_Female", "/Game/Rider/Bike")


def log(message):
    unreal.log(f"TAKES {message}")


def animation_only(skeleton):
    """Import options: the default FBX pipeline, taking only the animations, onto `skeleton`."""
    # Interchange runs a duplicate of this object; the engine's asset is never saved.
    pipeline = unreal.load_asset("/Interchange/Pipelines/DefaultFBXOBJAssetsPipeline")
    common = pipeline.get_editor_property("common_skeletal_meshes_and_animations_properties")
    common.set_editor_property("import_only_animations", True)
    common.set_editor_property("skeleton", skeleton)
    common.set_editor_property("add_curve_metadata_to_skeleton", False)
    materials = pipeline.get_editor_property("material_pipeline")
    materials.set_editor_property("import_materials", False)
    materials.get_editor_property("texture_pipeline").set_editor_property("import_textures", False)
    options = unreal.InterchangePipelineStackOverride()
    options.add_pipeline(pipeline)
    return options


def import_stage():
    if FOLDER in LIVE:
        raise RuntimeError(f"refusing to replace the live folder {FOLDER}")
    if not os.path.isfile(f"{SRC}/rider.fbx") or not os.path.getsize(f"{SRC}/rider.fbx"):
        raise RuntimeError(f"missing or empty rider export: {SRC}/rider.fbx")
    skeleton = unreal.load_asset(SHARED_SKELETON)
    if not isinstance(skeleton, unreal.Skeleton):
        raise RuntimeError(f"no skeleton at {SHARED_SKELETON}")
    if lib.assets.does_directory_exist(FOLDER):
        lib.assets.delete_directory(FOLDER)
    task = unreal.AssetImportTask()
    task.filename = f"{SRC}/rider.fbx"
    task.destination_path = FOLDER
    task.automated = True
    task.replace_existing = True
    task.save = False
    task.options = animation_only(skeleton)
    lib.tools.import_asset_tasks([task])
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        log(f"imported {path} ({type(unreal.load_asset(path)).__name__})")


def assign_stage():
    takes, stray = [], []
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        if isinstance(unreal.load_asset(path), unreal.AnimSequence):
            takes.append(path.split(".")[0])
        else:
            stray.append(path)
    named = {}
    for path in takes:
        low = path.rsplit("/", 1)[-1].lower()
        if "cockpit" in low:
            name = "A_Rider_Cockpit"
        elif "pedal" in low:
            kind = "Easy" if "easy" in low else "Hard" if "hard" in low else ""
            name = f"A_Rider_Pedal_{kind}" if kind else "A_Rider_Pedal"
        else:
            continue
        if name in named:
            raise RuntimeError(f"two takes for {name}: {named[name]} and {path}")
        named[name] = path
    expected = {"A_Rider_Pedal", "A_Rider_Pedal_Easy", "A_Rider_Pedal_Hard", "A_Rider_Cockpit"}
    if missing := expected.difference(named):
        raise RuntimeError(f"missing rider takes: {sorted(missing)}")
    for path in named.values():
        skeleton = unreal.load_asset(path).get_editor_property("skeleton")
        found = skeleton.get_path_name().split(".")[0] if skeleton else None
        if found != SHARED_SKELETON:
            raise RuntimeError(f"{path} is on skeleton {found}, not {SHARED_SKELETON}")
    for path in stray:
        lib.assets.delete_asset(path)
    for name, path in named.items():
        new = f"{FOLDER}/{name}"
        if path != new and not lib.assets.rename_asset(path, new):
            raise RuntimeError(f"could not move {path} to {new}")
    lib.assets.save_directory(FOLDER, only_if_is_dirty=False, recursive=True)
    for name in sorted(named):
        log(f"{name} {unreal.load_asset(f'{FOLDER}/{name}').get_play_length():.3f} s")
    log(f"{len(named)} takes on {SHARED_SKELETON}, {len(stray)} strays removed")


if STAGE == "import":
    import_stage()
elif STAGE == "assign":
    assign_stage()
else:
    raise RuntimeError(f"unknown OC_STAGE {STAGE}")
