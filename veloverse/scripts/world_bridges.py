"""Install signature crossings during road dressing or patch just the six roads and two girders."""

import json
import os
import sys
import tempfile
from pathlib import Path

import unreal

sys.path.append(str(Path(__file__).parent))
import sound_approaches as banks
from import_east_sound import kit as east
from import_west_sound import kit as west

LEVEL = "/Game/World/L_World"
ROOT = "/Game/World/Bridges"
SITES = ((east, banks.EAST, 53886, 54018), (west, banks.WEST, 26493, 27795))


def check(kit):
    mesh = unreal.load_asset(kit.folder + "/" + kit.stem)
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    if not mesh or editor.get_lod_count(mesh) != 3:
        raise RuntimeError("Import all LODs of " + kit.stem)
    for i, slot in enumerate(mesh.get_editor_property("static_materials")):
        label = str(slot.material_slot_name)
        if mesh.get_material(i).get_name() != "M_" + kit.stem + "_" + label:
            raise RuntimeError("Bad material: " + label)
    for name in kit.maps:
        if name.endswith("_N") and not unreal.load_asset(
            kit.folder + "/" + name
        ).get_editor_property("flip_green_channel"):
            raise RuntimeError("Wrong normal map: " + name)
    unreal.log(f"Verified {kit.stem}: three LODs, materials and normal maps")
    return mesh


def place(lib, src):
    road = unreal.load_asset("/Game/World/MI_WorldRoad")
    for kit, site, _, _ in SITES:
        actor = lib.mesh_actor(
            check(kit),
            tuple(x * 100 for x in site[:3]),
            site[3],
            label=kit.stem,
            folder="Road/Signature",
        )
        actor.set_editor_property("is_spatially_loaded", False)
    with tempfile.TemporaryDirectory() as tmp:
        banks.build(src, tmp)
        for path in sorted(Path(tmp).glob("*.gltf")):
            mesh = next(
                m
                for m in lib.import_file(str(path), ROOT + "/Approaches")
                if isinstance(m, unreal.StaticMesh)
            )
            editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
            settings = mesh.get_editor_property("nanite_settings")
            settings.set_editor_property("enabled", False)
            editor.set_nanite_settings(mesh, settings, True)
            unreal.log(f"Approach {path.stem}: {mesh.get_bounding_box()}")
            for i, slot in enumerate(mesh.get_editor_property("static_materials")):
                label = str(slot.material_slot_name)
                mat = (
                    road
                    if path.stem.startswith("road_asphalt")
                    else unreal.load_asset(east.folder + "/M_EastSound_" + label)
                )
                if not mat:
                    raise RuntimeError("Unknown approach material " + label)
                mesh.set_material(i, mat)
            lib.assets.save_loaded_asset(mesh, False)
            actor = lib.mesh_actor(mesh, label=path.stem, folder="Road/Signature")
            actor.set_editor_property("is_spatially_loaded", False)


def probe(world, src):
    tour = json.loads((Path(src) / "routes.json").read_text())["island"]

    def trace(x, y, top, bottom):
        return unreal.SystemLibrary.line_trace_single(
            world,
            unreal.Vector(x * 100, y * 100, top * 100),
            unreal.Vector(x * 100, y * 100, bottom * 100),
            unreal.TraceTypeQuery.TRACE_TYPE_QUERY1,
            True,
            [],
            unreal.DrawDebugTrace.NONE,
            True,
        )

    failed = False
    for kit, site, a, b in SITES:
        misses = []
        for i in range(a - 4, b + 5):
            x, y, z = tour[i]
            for lateral in (-1.55, 0, 1.55):
                dx, dy, _ = banks.plan(site, 0, lateral, 0)
                u, v = x + dx - site[0], y + dy - site[1]
                hit = trace(u, v, z + 2.5, z - 0.2)
                if not hit or abs(hit.to_tuple()[4].z / 100 - z) > 0.025:
                    misses.append((i, lateral, hit.to_tuple()[4].z if hit else None))
        unreal.log(f"{kit.stem} deck and clearance: {len(misses)} misses: {misses[:24]}")
        if misses:
            failed = True
    if failed:
        raise RuntimeError("Deck trace mismatch")


def main():
    import ue_lib as lib

    src = os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub")
    utils = unreal.EditorLoadingAndSavingUtils
    world = unreal.get_editor_subsystem(unreal.UnrealEditorSubsystem).get_editor_world()
    if world.get_path_name().split(".")[0] != LEVEL:
        world = utils.load_map(LEVEL)
    if not world or world.get_path_name().split(".")[0] != LEVEL:
        raise RuntimeError("Not Ride Hub")
    wp = unreal.WorldPartitionBlueprintLibrary
    original = {*banks.OLD, "Bridges_SM_feat_bridge_0", "Bridges_SM_feat_bridge_1"}
    installed = {
        "EastSound",
        "WestSound",
        "road_bridge_EastBanks",
        "road_bridge_WestWings",
        *(n + "_Sound" for n in banks.BANKS),
    }
    labels = original | installed
    descs = [d for d in wp.get_actor_descs() if str(d.label) in labels]
    unreal.log(f"Sound actors: {[str(d.label) for d in descs]}")
    if {str(d.label) for d in descs} not in (original, installed) or len(descs) not in (8, 6):
        raise RuntimeError("Unexpected bridge actor set")
    wp.load_actors([d.guid for d in descs])
    old = [a for a in lib.actors.get_all_level_actors() if a.get_actor_label() in labels]
    if len(old) != len(descs):
        raise RuntimeError("Could not load all old spans")
    for actor in old:
        if not lib.actors.destroy_actor(actor):
            raise RuntimeError("Could not remove old span")
    place(lib, src)
    probe(world, src)
    if not utils.save_dirty_packages(True, False):
        raise RuntimeError("Could not save bridge actors")
    unreal.log("Saved Sound bridges")


if __name__ == "__main__":
    main()
