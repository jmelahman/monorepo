"""Imports the rider's bottle and cage (bike/build_bottle.py) into /Game/Rider/Bottle.

    OC_STAGE=import bash scripts/ue_run.sh import_bottle.py bottle_import.log
    OC_STAGE=assign bash scripts/ue_run.sh import_bottle.py bottle_assign.log

Two stages, as import_bike_parts.py. The FBX is regenerated, not committed: OC_BOTTLE_FBX names its
folder (default /workspace/ue/fab_prep/bottle). Every bike carries the same two: RidePawn stands
SM_Bottle in SM_Cage on the down tube, or puts it in the rider's hand (RiderMoments.h).
The import stage deletes /Game/Rider/Bottle first.
"""

import importlib.util
import os

import unreal

here = os.path.dirname(os.path.abspath(globals().get("__file__") or "/workspace/ue/scripts/x.py"))
spec = importlib.util.spec_from_file_location("ue_lib", os.path.join(here, "ue_lib.py"))
lib = importlib.util.module_from_spec(spec)
spec.loader.exec_module(lib)

FBX = os.environ.get("OC_BOTTLE_FBX", "/workspace/ue/fab_prep/bottle") + "/bottle.fbx"
FOLDER = "/Game/Rider/Bottle"
STAGE = os.environ.get("OC_STAGE", "import")
# Part: its size in cm, to catch a wrong scale or axis.
PARTS = {"Bottle": (7.2, 7.2, 20.0), "Cage": (11.4, 8.1, 8.6)}
# Slot: (linear colour, roughness), from build_bottle.py's COLOURS.
SLOTS = {
    "M_BottleBody": ((0.72, 0.75, 0.78), 0.38),
    "M_BottleLid": ((0.80, 0.16, 0.03), 0.42),
    "M_BottleSpout": ((0.03, 0.03, 0.032), 0.5),
    "M_BottleCage": ((0.016, 0.016, 0.017), 0.45),
}


def import_stage():
    if not os.path.isfile(FBX) or not os.path.getsize(FBX):
        raise RuntimeError(f"missing or empty {FBX}")
    if lib.assets.does_directory_exist(FOLDER):
        lib.assets.delete_directory(FOLDER)
    task = unreal.AssetImportTask()
    task.filename = FBX
    task.destination_path = FOLDER
    task.automated = True
    task.replace_existing = True
    task.save = False
    lib.tools.import_asset_tasks([task])
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        unreal.log(f"BOTTLE imported {path}")


def assign_stage():
    g = lib.Graph("M_RiderBottle", FOLDER)
    g.output(g.param("Colour", (0.5, 0.5, 0.5)), rough=g.param("Rough", 0.5), specular=0.5)
    g.material.set_editor_property("used_with_nanite", True)
    master = g.finish()
    looks = {
        slot: lib.instance(
            f"MI_{slot[2:]}",
            master,
            FOLDER,
            scalars={"Rough": rough},
            vectors={"Colour": (*colour, 1.0)},
        )
        for slot, (colour, rough) in SLOTS.items()
    }
    keep = {m.get_path_name().split(".")[0] for m in looks.values()} | {f"{FOLDER}/M_RiderBottle"}
    found, stray = set(), []
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        bare, asset = path.split(".")[0], unreal.load_asset(path)
        if isinstance(asset, unreal.StaticMesh):
            name = asset.get_name()
            part = next((p for p in PARTS if name == p or name.endswith(f"_{p}")), None)
            if part is None:
                raise RuntimeError(f"{path} is no part of the bottle")
            slots = []
            for s in asset.get_editor_property("static_materials"):
                label = str(s.material_slot_name)
                look = next((looks[k] for k in looks if label.startswith(k)), None)
                if look is None:
                    raise RuntimeError(f"{path}: no material for slot {label}")
                slots.append(unreal.StaticMaterial(look, s.material_slot_name, s.uv_channel_data))
            asset.set_editor_property("static_materials", slots)
            nanite = asset.get_editor_property("nanite_settings")
            nanite.set_editor_property("enabled", True)
            asset.set_editor_property("nanite_settings", nanite)
            lib.assets.save_loaded_asset(asset, False)
            final = f"{FOLDER}/SM_{part}"
            if bare != final and not lib.assets.rename_asset(bare, final):
                raise RuntimeError(f"could not move {bare} to {final}")
            box = unreal.load_asset(final).get_bounding_box()
            low, size = box.min, box.max - box.min
            unreal.log(
                f"BOTTLE {part} from ({low.x:.1f}, {low.y:.1f}, {low.z:.1f}) "
                f"size ({size.x:.1f}, {size.y:.1f}, {size.z:.1f}), {len(slots)} slots"
            )
            got = (size.x, size.y, size.z)
            if any(abs(a - b) > 0.6 for a, b in zip(got, PARTS[part], strict=True)):
                raise RuntimeError(f"{part} is {got} cm, not {PARTS[part]}")
            found.add(part)
        elif bare not in keep and isinstance(asset, (unreal.MaterialInterface, unreal.Texture)):
            stray.append(path)  # what Interchange made from the FBX's own materials
    for path in stray:
        lib.assets.delete_asset(path)
    lib.assets.save_directory(FOLDER, only_if_is_dirty=False, recursive=True)
    if found != set(PARTS):
        raise RuntimeError(f"bottle parts missing: {set(PARTS) - found}")
    unreal.log(f"BOTTLE assigned {len(found)} parts, {len(stray)} strays removed")


if STAGE == "import":
    import_stage()
elif STAGE == "assign":
    assign_stage()
else:
    raise RuntimeError(f"unknown OC_STAGE {STAGE}")
