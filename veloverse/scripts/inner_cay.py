"""Place the surveyed cay groups without modifying source kits or the live landscape."""

import json
from collections import defaultdict
from pathlib import Path

import unreal  # ty: ignore[unresolved-import]
from import_jade_falls import out_of_field
from inner_city import load

FOLDER = "Features/Cay"


def place(lib, src):
    src = Path(src)
    schedule = json.loads((src / "cay.json").read_text())
    root = "/Game/World/Features/"
    paints = {
        "spring": load("/Game/World_v2/Baths/M_Spring"),
        "bark": load("/Game/ModernCityEnvironment01/Materials/MI_Palm_Bark"),
        "warm_glass": load(root + "M_FeatureWarmGlass"),
        "promenade": load(root + "M_FeaturePromenade"),
        "concrete": load(root + "M_FeatureConcrete"),
    }
    for name in ("white", "wood", "steel", "glass", "copper", "deck", "navy", "red", "green"):
        paints[name] = load(root + "MI_Feature_" + name)
    for name in ("boards", "clay", "ochre", "plaster", "siding", "slate", "stone"):
        paints[name] = load(root + "M_Feature_" + name)

    def slots(mesh, key):
        palette = {}
        if key.startswith("harbour_house"):
            palette = dict(siding="plaster", slate="clay", stone="plaster")
            if key.endswith(("_a", "_d")):
                palette["boards"] = "white"
        if key == "lighthouse":
            palette["red"] = "navy"
        result = {}
        for i, slot in enumerate(mesh.get_editor_property("static_materials")):
            name = str(slot.get_editor_property("material_slot_name"))
            for paint in sorted(paints, key=len, reverse=True):
                if name == paint or name.startswith(paint + "_") or name.endswith("_" + paint):
                    result[i] = paints[palette.get(paint, paint)]
                    break
        return result

    paving = next(
        asset
        for asset in lib.import_file(str(src / "Cay.gltf"), "/Game/World_v2/Cay")
        if isinstance(asset, unreal.StaticMesh)
    )
    lib.assets.save_loaded_asset(paving, False)
    actor = lib.mesh_actor(paving, label="Cay strand", folder=FOLDER, materials=slots(paving, ""))
    actor.set_actor_enable_collision(False)
    actor.set_editor_property("is_spatially_loaded", False)
    out_of_field(actor)
    yield 5

    groups = defaultdict(list)
    for row in schedule["items"]:
        groups[row["mesh"]].append(row)
    for key, rows in groups.items():
        mesh = load(schedule["paths"].get(key, key))
        overrides = slots(mesh, key) if key in schedule["paths"] else {}
        instances = lib.Instances(FOLDER)
        for row in rows:
            instances.add(mesh, [v * 100 for v in row["xyz"]], row["yaw"], row["scale"])
        small = any(tag in key for tag in ("grass", "reed", "rush", "Bench", "Lamp", "CafeTable"))
        instances.commit(
            cull=24000 if small else None,
            materials={mesh.get_path_name(): overrides},
            wpo=12000,
            always_loaded=key == "lighthouse" or "palm" in key,
        )
        yield 1
