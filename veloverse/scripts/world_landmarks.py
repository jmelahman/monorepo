"""Ride Hub natural landmarks. Run directly in a fresh full editor or during feature dress."""

import importlib.util
from pathlib import Path

import unreal

LEVEL = "/Game/World/L_World"
ROOT = "/Game/World/Landmarks"
# Plan metres, yaw of Blender +X, normal maps in material slot order.
FALLS = (-6532, -3160, 332)
SITES = (
    ("SeaArch", "SeaArch", (970, 4900, -3), -90, ("Stone",)),
    ("Glacier", "Glacier", (1640.48, -5832.77, 171.5), 135, ("Firn", "Terminus")),
    ("VaelFalls", "FallsRock", FALLS, -50, ("Granite",)),
    ("VaelFalls", "FallsWater", FALLS, -50, ("Cascade",)),
    ("MoorTors", "MoorTors", (5264, -574, 131), 0, ("Granite",)),
    ("BasaltHeadland", "BasaltHeadland", (704, 5365, -6), 0, ("Basalt",)),
)


def checked_meshes():
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    meshes = {}
    for folder, name, _, _, maps in SITES:
        path = f"{ROOT}/{folder}"
        mesh = unreal.load_asset(f"{path}/{name}")
        if not mesh or editor.get_lod_count(mesh) != 3:
            raise RuntimeError(f"Expected three LODs on {name}; run import_landmarks first")
        for i, label in enumerate(maps):
            tex = unreal.load_asset(f"{path}/{label}_N")
            mat = mesh.get_material(i)
            if not mat or not mat.get_path_name().startswith(path + "/M_"):
                raise RuntimeError(f"Missing {name} material {i}")
            if not tex or not tex.get_editor_property("flip_green_channel"):
                raise RuntimeError(f"Bad normal map: {path}/{label}_N")
            unreal.log(f"{name}: {mat.get_name()} {label}_N green flipped")
        bounds = mesh.get_bounding_box()
        unreal.log(f"{name}: 3 LODs, bounds {bounds.min} to {bounds.max}")
        meshes[name] = mesh
    return meshes


def place(lib):
    meshes = checked_meshes()
    # FBX handedness: the long uphill tail uniquely identifies which plan axis
    # Interchange reflected. Undo it before rotating the site, including water.
    box = meshes["Glacier"].get_bounding_box()
    if abs(box.min.y + 24050) < 5:
        scale = (1, -1, 1)
    elif abs(box.max.y - 24050) < 5:
        scale = (-1, 1, 1)
    else:
        raise RuntimeError("Unexpected glacier axes or units")
    for _, name, pivot, yaw, _ in SITES:
        actor = lib.mesh_actor(
            meshes[name],
            tuple(v * 100 for v in pivot),
            yaw,
            scale,
            label="Natural_" + name,
            folder="Features/Landmarks",
        )
        unreal.log(f"Placed {name}: {actor.get_actor_bounds(False)}")


def main():
    spec = importlib.util.spec_from_file_location("ue_lib", Path(__file__).with_name("ue_lib.py"))
    lib = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(lib)
    utils = unreal.EditorLoadingAndSavingUtils
    world = unreal.UnrealEditorSubsystem().get_editor_world()
    if world.get_path_name().split(".")[0] != LEVEL:
        world = utils.load_map(LEVEL)
    if not world or world.get_path_name().split(".")[0] != LEVEL:
        raise RuntimeError("Could not open Ride Hub")
    labels = {"Natural_" + row[1] for row in SITES}
    wp = unreal.WorldPartitionBlueprintLibrary
    old = [d.guid for d in wp.get_actor_descs() if str(d.label) in labels]
    if old:
        wp.load_actors(old)
        for actor in lib.actors.get_all_level_actors():
            if actor.get_actor_label() in labels and not lib.actors.destroy_actor(actor):
                raise RuntimeError("Could not replace " + actor.get_actor_label())
    place(lib)
    if not utils.save_dirty_packages(True, False):
        raise RuntimeError("Could not save landmark actors")
    unreal.log("Saved Ride Hub landmarks")


if __name__ == "__main__":
    main()
