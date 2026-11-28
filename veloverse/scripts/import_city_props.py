"""Imports non-Megascans Fab city props (parked cars, street lamps, bus shelter) into
/Game/World/CityProps/<name>/ and prints each static mesh's path and bounds (in metres) so
make_features.py can place them at exact scale and ground Z.

Run via: bash scripts/ue_run.sh import_city_props.py /workspace/ue/out/qa/import_city_props.log
"""

import json
import os

import unreal

FAB = "/workspace/ue/fab/urban"
ROOT = "/Game/World/CityProps"
PROPS = {
    "lamp_post_light": f"{FAB}/lamp_post_light/scene.gltf",
    "old_street_lamp": f"{FAB}/old_street_lamp/old_street_lamp.fbx",
    "bus_stop": f"{FAB}/bus_stop_with_lods/Bus_stop.fbx",
    "sedan_classic": f"{FAB}/free_american_sedans_taxi_police_classic/Assets/Car.fbx",
    "taxi_classic": f"{FAB}/free_american_sedans_taxi_police_classic/Assets/Taxi.fbx",
    "police_classic": f"{FAB}/free_american_sedans_taxi_police_classic/Assets/Police.fbx",
    "sedan_modern": f"{FAB}/sedan_car/source/sedan_car_1/sedan_car_1.fbx",
}


def import_one(name, src):
    if not os.path.isfile(src):
        unreal.log_warning(f"CITYPROPS missing {src}")
        return None
    dest = f"{ROOT}/{name}"
    lib = unreal.EditorAssetLibrary
    tools = unreal.AssetToolsHelpers.get_asset_tools()
    if not lib.does_directory_exist(dest):
        task = unreal.AssetImportTask()
        task.filename = src
        task.destination_path = dest
        task.destination_name = f"SM_{name}"
        task.replace_existing = True
        task.automated = True
        task.save = False
        tools.import_asset_tasks([task])
        lib.save_directory(dest, only_if_is_dirty=True, recursive=True)
    meshes = []
    for path in lib.list_assets(dest, recursive=True):
        asset = unreal.load_asset(path)
        if isinstance(asset, unreal.StaticMesh):
            b = asset.get_bounding_box()
            sz = (
                round((b.max.x - b.min.x) / 100.0, 3),
                round((b.max.y - b.min.y) / 100.0, 3),
                round((b.max.z - b.min.z) / 100.0, 3),
            )
            meshes.append(
                {
                    "path": asset.get_path_name().split(".")[0],
                    "size_m": sz,
                    "z_min_m": round(b.min.z / 100.0, 3),
                    "mats": len(asset.get_editor_property("static_materials")),
                }
            )
    unreal.log(f"CITYPROPS {name}: {json.dumps(meshes)}")
    return meshes


def main():
    summary = {}
    for name, src in PROPS.items():
        summary[name] = import_one(name, src)
    out = "/workspace/ue/out/qa/city_props_bounds.json"
    os.makedirs(os.path.dirname(out), exist_ok=True)
    with open(out, "w") as f:
        json.dump(summary, f, indent=2)
    unreal.log(f"CITYPROPS wrote {out}")


if __name__ == "__main__":
    main()
