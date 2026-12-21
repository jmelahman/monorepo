"""Imports only a rider fit's four animation takes (import_rider.py's takes, from another bike's
bars) into their own folder, beside the shared rider.

    OC_RIDER_FBX=<the fit's export folder> OC_TAKES_DEST=/Game/Rider/Takes_Endurance_Male \
        bash scripts/ue_run.sh import_rider_takes.py takes_endurance_male.log

The mesh, textures and materials that share the FBX are dropped: the takes play on the body's
mesh (RidePawn's URiderAnim), and their skeleton is pointed at the shared rider's
(/Game/Rider/Body/rider_Skeleton) so the bone trees are one. The destination folder is deleted
first, so it must not be one of the live folders.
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


def import_stage():
    if FOLDER in LIVE:
        raise RuntimeError(f"refusing to replace the live folder {FOLDER}")
    if not os.path.isfile(f"{SRC}/rider.fbx") or not os.path.getsize(f"{SRC}/rider.fbx"):
        raise RuntimeError(f"missing or empty rider export: {SRC}/rider.fbx")
    if lib.assets.does_directory_exist(FOLDER):
        lib.assets.delete_directory(FOLDER)
    task = unreal.AssetImportTask()
    task.filename = f"{SRC}/rider.fbx"
    task.destination_path = FOLDER
    task.automated = True
    task.replace_existing = True
    task.save = False
    lib.tools.import_asset_tasks([task])
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        log(f"imported {path} ({type(unreal.load_asset(path)).__name__})")


def assign_stage():
    takes, skeleton, stray = {}, None, []
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        asset = unreal.load_asset(path)
        bare = path.split(".")[0]
        if isinstance(asset, unreal.AnimSequence):
            takes[bare] = asset
        elif isinstance(asset, unreal.Skeleton):
            skeleton = bare
        elif isinstance(
            asset,
            (unreal.SkeletalMesh, unreal.PhysicsAsset, unreal.MaterialInterface, unreal.Texture),
        ):
            stray.append(path)
    named = {}
    for path, _seq in takes.items():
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
    shared = unreal.load_asset(SHARED_SKELETON)
    if isinstance(shared, unreal.Skeleton) and skeleton and skeleton != SHARED_SKELETON:
        # One bone tree: the takes play on the shared body's mesh, so they belong to its
        # skeleton, not to the copy this import made.
        moved = True
        for path in named.values():
            try:
                unreal.load_asset(path).set_editor_property("skeleton", shared)
            except Exception as ex:  # log and keep the import's own skeleton
                log(f"could not reassign {path} to {SHARED_SKELETON}: {ex}")
                moved = False
        if moved:
            stray.append(skeleton)
            log(f"takes reassigned to {SHARED_SKELETON}")
    for path in stray:
        lib.assets.delete_asset(path)
    for old, new in named.items():
        if old != f"{FOLDER}/{new}" and not lib.assets.rename_asset(old, f"{FOLDER}/{new}"):
            raise RuntimeError(f"could not move {old} to {FOLDER}/{new}")
    lib.assets.save_directory(FOLDER, only_if_is_dirty=False, recursive=True)
    for name in sorted(named):
        log(f"{name} {unreal.load_asset(f'{FOLDER}/{name}').get_play_length():.3f} s")
    keep = len(named) + (1 if skeleton and skeleton not in stray else 0)
    log(f"{len(named)} takes, {len(stray)} strays removed, {keep} assets kept")


if STAGE == "import":
    import_stage()
elif STAGE == "assign":
    assign_stage()
else:
    raise RuntimeError(f"unknown OC_STAGE {STAGE}")
