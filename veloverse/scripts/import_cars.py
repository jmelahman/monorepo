"""Harbour cars: --check DIR offline, then OC_STAGE=import and assign. See cars/README.md."""

import hashlib
import importlib.util
import json
import math
import os
import sys
from pathlib import Path

FOLDER = "/Game/World/CityProps/HarbourCars"
CARS = ("Saloon", "Taxi", "Hatch", "Estate", "Van")
BODY = ["Trim", "Paint", "Glass", "Head", "Tail"]
LEVELS = ("", "_LOD1", "_LOD2")


def check_mesh(folder, name, item, wheel):
    limit = 6000 if wheel else 45000
    for suffix in LEVELS:
        stem = name + suffix
        file = stem + ".fbx"
        data = (folder / file).read_bytes()
        if (
            not data.startswith(b"Kaydara FBX Binary  \x00\x1a\x00")
            or hashlib.sha256(data).hexdigest() != item["sha256"][file]
        ):
            raise ValueError(f"{stem}: invalid or stale binary FBX")
        mesh = item[stem]
        if mesh["slots"] != (["Wheel"] if wheel else BODY):
            raise ValueError(f"{stem}: wrong slots")
        n = mesh["triangles"]
        if type(n) is not int or not 0 < n <= limit:
            raise ValueError(f"{stem}: triangle budget or LOD order")
        limit = n - 1
        width, length, height = mesh["size_m"]
        if not all(math.isfinite(d) and d > 0 for d in (width, length, height)):
            raise ValueError(f"{stem}: invalid dimensions")
        if wheel:
            if width > 0.25 or not 0.55 < height < 0.8 or abs(length - height) > 0.005:
                raise ValueError(f"{stem}: invalid wheel size")
            if any(abs(z - height / 2) > 0.001 for _, _, z in item["hub_m"]):
                raise ValueError(f"{stem}: tyre does not meet road")
        elif not (1.6 < width <= 2.2 and 3.9 <= length <= (4.1 if name == "Hatch" else 4.86)):
            raise ValueError(f"{stem}: outside vehicle envelope")


def preflight(src):
    """Validate every export before either pass touches Content. Geometry: cars/check.py."""
    fleet = {}
    atlas = None
    for index, name in enumerate(CARS):
        folder = src / name
        image = (folder / "Registrations.png").read_bytes()
        if not image.startswith(
            b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x02\x00\x00\x00\x04\x00"
        ) or (atlas is not None and image != atlas):
            raise ValueError(f"{name}: expected shared 512 x 1024 registration atlas")
        atlas = image
        item = json.loads((folder / "stats.json").read_text())
        if hashlib.sha256(image).hexdigest() != item["sha256"]["Registrations.png"]:
            raise ValueError(f"{name}: stale registration atlas")
        wheel = ("Saloon" if name == "Taxi" else name) + "Wheel"
        if item["car"] != name or item["wheel"] != wheel or item["plate"] != index:
            raise ValueError(f"{name}: wrong variant, wheel or plate")
        if len(item["tint"]) != 3 or not all(0 <= v <= 1 for v in item["tint"]):
            raise ValueError(f"{name}: invalid Tint")
        hubs = item["hub_m"]
        if len(hubs) != 4 or not all(
            0.65 < abs(x) < 0.95 and 1 < abs(y) < 1.65 and 0.27 < z < 0.4 for x, y, z in hubs
        ):
            raise ValueError(f"{name}: invalid hubs")
        track, rear, radius = hubs[0]
        front = hubs[1][1]
        if not (
            track < 0
            and rear < 0 < front
            and hubs == [[x, y, radius] for x in (track, -track) for y in (rear, front)]
        ):
            raise ValueError(f"{name}: asymmetric hubs or axle order")
        check_mesh(folder, name, item, False)
        check_mesh(folder, wheel, item, True)
        for level, (suffix, limit) in enumerate(zip(LEVELS, (69000, 18000, 6000), strict=True)):
            rim = item[wheel + suffix]
            if name == "Taxi" and rim != fleet["Saloon"][wheel + suffix]:
                raise ValueError("Taxi: wheel differs from Saloon")
            total = item[name + suffix]["triangles"] + 4 * rim["triangles"]
            if total > limit or total != item["assembled_triangles"][f"LOD{level}"]:
                raise ValueError(f"{name} LOD{level}: assembled triangle budget or total")
        fleet[name] = item
    return fleet


def meshes(fleet):
    for name, item in fleet.items():
        yield name, name
        if name != "Taxi":
            yield name, item["wheel"]


def import_stage(src, fleet):
    # Import the shared wheel and atlas only once. Interchange can finish writing
    # section names after this script returns, so bind materials in the next pass.
    lib.import_file(str(src / "Saloon" / "Registrations.png"), FOLDER)
    for owner, stem in meshes(fleet):
        task = unreal.AssetImportTask()
        task.filename = str(src / owner / (stem + ".fbx"))
        task.destination_path = FOLDER
        task.automated = task.replace_existing = task.save = True
        options = unreal.FbxImportUI()
        options.import_materials = options.import_textures = options.import_as_skeletal = False
        data = options.static_mesh_import_data
        data.set_editor_property(
            "vertex_color_import_option", unreal.VertexColorImportOption.REPLACE
        )
        data.set_editor_property("auto_generate_collision", False)
        data.set_editor_property(
            "normal_import_method", unreal.FBXNormalImportMethod.FBXNIM_IMPORT_NORMALS
        )
        task.options = options
        lib.tools.import_asset_tasks([task])
        if not isinstance(unreal.load_asset(f"{FOLDER}/{stem}"), unreal.StaticMesh):
            raise RuntimeError(f"Failed to import {stem}")
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)


# Calibrated linear PBR parked-car palette (selected via PerInstanceRandom on HISM parked cars;
# moving StaticMeshComponents override InstanceVary=0 and use Tint; Taxi keeps InstanceVary=0).
PARKED_PALETTE = (
    (0.028, 0.030, 0.035),  # charcoal
    (0.038, 0.080, 0.145),  # slate blue
    (0.400, 0.420, 0.440),  # silver
    (0.320, 0.025, 0.020),  # deep crimson
    (0.026, 0.088, 0.052),  # forest green
    (0.620, 0.610, 0.580),  # pearl white
    (0.260, 0.210, 0.140),  # warm bronze
    (0.018, 0.038, 0.095),  # midnight navy
)


def master(slot, atlas):
    g = lib.Graph("M_Car_" + slot, FOLDER)
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    if slot == "Paint":
        r = g.node(unreal.MaterialExpressionPerInstanceRandom)
        palette = g.const(PARKED_PALETTE[0])
        for i, col in enumerate(PARKED_PALETTE[1:], 1):
            mask = g.saturate(g.mul(g.add(r, -i / len(PARKED_PALETTE)), 1000.0))
            palette = g.lerp(palette, g.const(col), mask)
        colour = g.lerp(
            g.param("Tint", (0.1, 0.18, 0.22)),
            palette,
            g.param("InstanceVary", 0.0),
        )
        g.output(colour=colour, metallic=0.58, rough=0.248)
    elif slot == "Glass":
        g.material.set_editor_property("blend_mode", unreal.BlendMode.BLEND_TRANSLUCENT)
        g.material.set_editor_property("shading_model", unreal.MaterialShadingModel.MSM_UNLIT)
        g.output(emissive=(0.035, 0.058, 0.068), opacity=0.32)
        return g.finish(two_sided=True)
    elif slot in ("Head", "Tail"):
        colour = g.const((0.75, 0.89, 1) if slot == "Head" else (0.53, 0.005, 0.009))
        strength = g.param("Strength", 1.5 if slot == "Head" else 0.48)
        g.output(colour=colour, rough=0.2, emissive=g.mul(colour, strength))
    else:
        vertex = g.node(unreal.MaterialExpressionVertexColor)
        rough = g.link(vertex, g.node(unreal.MaterialExpressionSaturate), pin_a="A")
        colour = vertex
        if slot == "Trim":
            # Unreal flips FBX V. Only the two plates have nonzero U.
            # On moving StaticMeshComponents PerInstanceRandom is 0 -> PlateIndex wins verbatim.
            # On parked HISMs frac(r * 8) uses the bits below the 8-band paint choice so plates
            # vary across all 8 atlas entries independently of parked paint colour.
            uv = g.node(unreal.MaterialExpressionTextureCoordinate)
            r = g.node(unreal.MaterialExpressionPerInstanceRandom)
            sub_r = g.link(
                g.mul(r, float(len(PARKED_PALETTE))), g.node(unreal.MaterialExpressionFrac)
            )
            inst_plate = g.link(g.mul(sub_r, 8.0), g.node(unreal.MaterialExpressionFloor))
            v = g.mul(g.add(g.param("PlateIndex", 0.0), inst_plate), 1 / 8)
            shift = g.op(unreal.MaterialExpressionAppendVector, g.const(0), v)
            plate = g.sample(atlas, g.add(uv, shift))
            colour = g.lerp(vertex, plate, g.saturate(g.mul(g.mask(uv, "r"), 100)))
        metal = g.saturate(g.add(g.mul(rough, -100), 32))
        g.output(colour=colour, rough=rough, metallic=metal)
    return g.finish()


def assign_stage(src, fleet):
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    atlas = unreal.load_asset(FOLDER + "/Registrations")
    if not isinstance(atlas, unreal.Texture):
        raise RuntimeError("Missing registration texture; run import first")
    masters = {key: master(key, atlas) for key in [*BODY, "Wheel"]}
    for owner, stem in meshes(fleet):
        mesh = unreal.load_asset(f"{FOLDER}/{stem}")
        if not isinstance(mesh, unreal.StaticMesh):
            raise RuntimeError(f"Missing {stem}; run import first")
        for i, suffix in enumerate(LEVELS[1:], 1):
            file = str(src / owner / (stem + suffix + ".fbx"))
            if editor.import_lod(mesh, i, file) != i:
                raise RuntimeError(f"Cannot import {file}")
        if editor.get_lod_count(mesh) != 3:
            raise RuntimeError(f"{stem}: missing LODs")
        # Use each part's own radius so wheels do not drop out before the body.
        radius = mesh.get_bounds().sphere_radius / 100
        if not editor.set_lod_screen_sizes(mesh, [1.0, radius / 12, radius / 36]):
            raise RuntimeError(f"{stem}: failed to set LOD thresholds")
        item = fleet[owner]
        materials = masters.copy()
        if stem == owner:
            materials["Paint"] = lib.instance(
                "MI_" + stem + "_Paint",
                masters["Paint"],
                FOLDER,
                scalars={"InstanceVary": 0.0 if stem == "Taxi" else 1.0},
                vectors={"Tint": [*item["tint"], 1.0]},
            )
            materials["Trim"] = lib.instance(
                "MI_" + stem + "_Trim",
                masters["Trim"],
                FOLDER,
                scalars={"PlateIndex": float(item["plate"])},
            )
        slots = [str(s.material_slot_name) for s in mesh.get_editor_property("static_materials")]
        if sorted(slots) != sorted(item[stem]["slots"]):
            raise RuntimeError(f"{stem}: unexpected slots {slots}")
        for i, key in enumerate(slots):
            mesh.set_material(i, materials[key])
        lib.assets.save_loaded_asset(mesh, False)
        unreal.log(f"CARS {stem}: {slots}, three LODs")


if __name__ == "__main__":
    if "--check" in sys.argv:
        fleet = preflight(Path(sys.argv[sys.argv.index("--check") + 1]))
        print(f"Checked {len(fleet)} cars, {len(list(meshes(fleet)))} unique meshes x 3 LODs")
    else:
        import unreal

        src = Path(os.environ.get("OC_CARS", "/workspace/ue/fab_prep/cars"))
        fleet = preflight(src)
        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        stage = os.environ["OC_STAGE"]
        try:
            if stage == "import":
                import_stage(src, fleet)
            elif stage == "assign":
                assign_stage(src, fleet)
            else:
                raise ValueError(f"Unknown OC_STAGE {stage}")
        finally:
            if os.environ.get("OC_EDITOR"):
                unreal.SystemLibrary.quit_editor()
