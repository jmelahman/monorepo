"""Imports non-Megascans Fab city props (parked cars, street lamps, bus shelter) into
/Game/World/CityProps/<name>/ and prints each static mesh's path and bounds (in metres) so
make_features.py can place them at exact scale and ground Z.

Run via: bash scripts/ue_run.sh import_city_props.py <scratch>/<ticket>/qa/log
"""

import importlib.util
import json
import os

import unreal


def _load_scratch():
    here = os.path.dirname(os.path.abspath(__file__))
    spec = importlib.util.spec_from_file_location("scratch", os.path.join(here, "scratch.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


scratch = _load_scratch()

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


def _import_tex(src, dest_dir, name, srgb=True):
    lib = unreal.EditorAssetLibrary
    asset_path = f"{dest_dir}/{name}"
    if not lib.does_asset_exist(asset_path):
        task = unreal.AssetImportTask()
        task.filename = src
        task.destination_path = dest_dir
        task.destination_name = name
        task.replace_existing = True
        task.automated = True
        task.save = False
        unreal.AssetToolsHelpers.get_asset_tools().import_asset_tasks([task])
    tex = unreal.load_asset(asset_path)
    if tex is not None:
        tex.set_editor_property("srgb", srgb)
        if not srgb:
            tex.set_editor_property(
                "compression_settings", unreal.TextureCompressionSettings.TC_NORMALMAP
            )
        lib.save_asset(asset_path, only_if_is_dirty=False)
    return tex


def _ensure_car_master(mat_dir):
    lib = unreal.EditorAssetLibrary
    mel = unreal.MaterialEditingLibrary
    tools = unreal.AssetToolsHelpers.get_asset_tools()
    path = f"{mat_dir}/M_CityCar"
    if lib.does_asset_exist(path):
        return unreal.load_asset(path)
    mat = tools.create_asset("M_CityCar", mat_dir, unreal.Material, unreal.MaterialFactoryNew())
    tex_p = mel.create_material_expression(
        mat, unreal.MaterialExpressionTextureSampleParameter2D, -450, 0
    )
    tex_p.set_editor_property("parameter_name", "Albedo")
    tint_p = mel.create_material_expression(
        mat, unreal.MaterialExpressionVectorParameter, -450, -200
    )
    tint_p.set_editor_property("parameter_name", "Tint")
    tint_p.set_editor_property("default_value", unreal.LinearColor(0.85, 0.85, 0.85, 1.0))
    mul = mel.create_material_expression(mat, unreal.MaterialExpressionMultiply, -200, -50)
    mel.connect_material_expressions(tex_p, "RGB", mul, "A")
    mel.connect_material_expressions(tint_p, "RGB", mul, "B")
    mel.connect_material_property(mul, "", unreal.MaterialProperty.MP_BASE_COLOR)
    rough_p = mel.create_material_expression(
        mat, unreal.MaterialExpressionScalarParameter, -250, 160
    )
    rough_p.set_editor_property("parameter_name", "Roughness")
    rough_p.set_editor_property("default_value", 0.32)
    mel.connect_material_property(rough_p, "", unreal.MaterialProperty.MP_ROUGHNESS)
    metal_p = mel.create_material_expression(
        mat, unreal.MaterialExpressionScalarParameter, -250, 260
    )
    metal_p.set_editor_property("parameter_name", "Metallic")
    metal_p.set_editor_property("default_value", 0.25)
    mel.connect_material_property(metal_p, "", unreal.MaterialProperty.MP_METALLIC)
    mel.recompile_material(mat)
    lib.save_asset(path, only_if_is_dirty=False)
    return mat


def _ensure_solid_mat(mat_dir, name, color, rough, metal):
    lib = unreal.EditorAssetLibrary
    mel = unreal.MaterialEditingLibrary
    tools = unreal.AssetToolsHelpers.get_asset_tools()
    path = f"{mat_dir}/{name}"
    if lib.does_asset_exist(path):
        return unreal.load_asset(path)
    mat = tools.create_asset(name, mat_dir, unreal.Material, unreal.MaterialFactoryNew())
    c_p = mel.create_material_expression(mat, unreal.MaterialExpressionConstant3Vector, -250, 0)
    c_p.set_editor_property("constant", unreal.LinearColor(*color, 1.0))
    mel.connect_material_property(c_p, "", unreal.MaterialProperty.MP_BASE_COLOR)
    r_p = mel.create_material_expression(mat, unreal.MaterialExpressionConstant, -250, 140)
    r_p.set_editor_property("r", rough)
    mel.connect_material_property(r_p, "", unreal.MaterialProperty.MP_ROUGHNESS)
    m_p = mel.create_material_expression(mat, unreal.MaterialExpressionConstant, -250, 220)
    m_p.set_editor_property("r", metal)
    mel.connect_material_property(m_p, "", unreal.MaterialProperty.MP_METALLIC)
    mel.recompile_material(mat)
    lib.save_asset(path, only_if_is_dirty=False)
    return mat


def _make_car_mi(mat_dir, name, parent, tex, tint=(0.75, 0.75, 0.75), rough=0.30, metal=0.25):
    lib = unreal.EditorAssetLibrary
    mel = unreal.MaterialEditingLibrary
    tools = unreal.AssetToolsHelpers.get_asset_tools()
    path = f"{mat_dir}/{name}"
    mi = (
        unreal.load_asset(path)
        if lib.does_asset_exist(path)
        else tools.create_asset(
            name,
            mat_dir,
            unreal.MaterialInstanceConstant,
            unreal.MaterialInstanceConstantFactoryNew(),
        )
    )
    mi.set_editor_property("parent", parent)
    if tex is not None:
        mel.set_material_instance_texture_parameter_value(mi, "Albedo", tex)
    mel.set_material_instance_vector_parameter_value(mi, "Tint", unreal.LinearColor(*tint, 1.0))
    mel.set_material_instance_scalar_parameter_value(mi, "Roughness", rough)
    mel.set_material_instance_scalar_parameter_value(mi, "Metallic", metal)
    mel.update_material_instance(mi)
    lib.save_asset(path, only_if_is_dirty=False)
    return mi


def bind_car_materials():
    """Fixes FBX-imported parked cars that lacked embedded textures (v183 matte-white cars)."""
    lib = unreal.EditorAssetLibrary
    mat_dir = f"{ROOT}/Materials"
    classic_tex = f"{FAB}/free_american_sedans_taxi_police_classic/Texture"
    modern_tex = f"{FAB}/sedan_car/source/sedan_car_1"
    master = _ensure_car_master(mat_dir)
    glass = _ensure_solid_mat(mat_dir, "M_CityCarGlass", (0.04, 0.05, 0.07), 0.08, 0.20)
    rubber = _ensure_solid_mat(mat_dir, "M_CityCarRubber", (0.05, 0.05, 0.055), 0.75, 0.02)

    t_car = _import_tex(f"{classic_tex}/Car_color.png", mat_dir, "T_Car_color")
    t_taxi = _import_tex(f"{classic_tex}/Car_Taxi.png", mat_dir, "T_Car_Taxi")
    t_police = _import_tex(f"{classic_tex}/Car_Police.png", mat_dir, "T_Car_Police")
    t_det = _import_tex(f"{classic_tex}/Car_details.png", mat_dir, "T_Car_details")
    t_mod = _import_tex(f"{modern_tex}/sedan_car_diffuse.png", mat_dir, "T_Sedan_modern")

    car_mis = {
        "sedan_classic": _make_car_mi(
            mat_dir, "MI_CityCar_Sedan", master, t_car, (0.65, 0.68, 0.72), 0.28, 0.30
        ),
        "taxi_classic": _make_car_mi(
            mat_dir, "MI_CityCar_Taxi", master, t_taxi, (0.78, 0.72, 0.55), 0.30, 0.22
        ),
        "police_classic": _make_car_mi(
            mat_dir, "MI_CityCar_Police", master, t_police, (0.72, 0.74, 0.76), 0.28, 0.28
        ),
        "sedan_modern": _make_car_mi(
            mat_dir, "MI_CityCar_Modern", master, t_mod, (0.60, 0.64, 0.70), 0.26, 0.35
        ),
    }
    mi_det = _make_car_mi(
        mat_dir, "MI_CityCar_Details", master, t_det, (0.65, 0.65, 0.65), 0.45, 0.25
    )

    for folder, body_mi in car_mis.items():
        dest = f"{ROOT}/{folder}"
        if not lib.does_directory_exist(dest):
            continue
        for path in lib.list_assets(dest, recursive=True):
            asset = unreal.load_asset(path)
            if not isinstance(asset, unreal.StaticMesh):
                continue
            slots = asset.get_editor_property("static_materials")
            mesh_l = path.lower()
            is_wheel = "wheel" in mesh_l or "tire" in mesh_l
            for i, sm in enumerate(slots):
                sname = str(sm.material_slot_name).lower()
                if "glass" in sname or "window" in sname:
                    chosen = glass
                elif is_wheel or "tire" in sname or "wheel" in sname or "rubber" in sname:
                    chosen = rubber
                elif (
                    "detail" in sname
                    or "interior" in sname
                    or "light" in sname
                    or "number" in sname
                ):
                    chosen = mi_det
                else:
                    chosen = body_mi
                asset.set_material(i, chosen)
            lib.save_asset(path.split(".")[0], only_if_is_dirty=False)
        unreal.log(f"CITYPROPS bound PBR materials for {folder}")


def main():
    summary = {}
    for name, src in PROPS.items():
        summary[name] = import_one(name, src)
    bind_car_materials()
    out = scratch.scratch_path("qa", "city_props_bounds.json")
    os.makedirs(os.path.dirname(out), exist_ok=True)
    with open(out, "w") as f:
        json.dump(summary, f, indent=2)
    unreal.log(f"CITYPROPS wrote {out}")


if __name__ == "__main__":
    main()
