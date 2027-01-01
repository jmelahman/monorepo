"""Place the offline Lakefront schedule; never reimport or edit the live kits."""

import json
from collections import defaultdict
from pathlib import Path

import unreal  # ty: ignore[unresolved-import]


def load(path):
    asset = unreal.load_asset(path)
    if not asset:
        raise RuntimeError(f"Lakefront: missing {path}")
    return asset


def place(lib, src):
    data = json.loads((Path(src) / "lakefront.json").read_text())
    paints = dict(
        concrete="M_FeatureConcrete",
        asphalt="M_FeatureAsphalt",
        promenade="M_FeaturePromenade",
        warm_glass="M_FeatureWarmGlass",
        guardrail="M_FeatureGuardrail",
    )
    for name in [
        "line",
        "line_old",
        "cable",
        "steel",
        "glass",
        "white",
        "wood",
        "copper",
        "deck",
        "navy",
        "red",
        "green",
    ]:
        paints[name] = "MI_Feature_" + name
    for name in ["boards", "clay", "ochre", "plaster", "siding", "slate", "stone"]:
        paints[name] = "M_Feature_" + name
    materials = {k: load("/Game/World/Features/" + v) for k, v in paints.items()}

    def slots(mesh):
        result = {}
        for i, m in enumerate(mesh.get_editor_property("static_materials")):
            name = str(m.get_editor_property("material_slot_name"))
            # Live glTF slots can carry a prefix or suffix. Prefer warm_glass
            # over glass and line_old over line when both would match.
            for paint in sorted(materials, key=len, reverse=True):
                if name == paint or name.startswith(f"{paint}_") or name.endswith(f"_{paint}"):
                    result[i] = materials[paint]
                    break
        return result

    paving = next(
        a
        for a in lib.import_file(str(Path(src) / "Lakefront.gltf"), "/Game/World_v2/Lakefront")
        if isinstance(a, unreal.StaticMesh)
    )
    lib.assets.save_loaded_asset(paving, False)
    actor = lib.mesh_actor(
        paving, label="Lakefront paving", folder="Features/Lakefront", materials=slots(paving)
    )
    actor.set_actor_enable_collision(False)
    actor.set_editor_property("is_spatially_loaded", False)
    yield 5

    groups = defaultdict(list)
    for row in data["items"]:
        groups[row["mesh"]].append(row)
    for key, rows in groups.items():
        mesh = load(data["paths"].get(key, key))
        overrides = {}
        if key in data["paths"] and not key.startswith("606_"):
            overrides = slots(mesh)
        if "guardrail_kit" in key:
            overrides = dict.fromkeys(
                range(len(mesh.get_editor_property("static_materials"))), materials["guardrail"]
            )
        instances = lib.Instances("Features/Lakefront")
        for row in rows:
            instances.add(mesh, [v * 100 for v in row["xyz"]], row["yaw"], row["scale"])
        small = any(
            token in key
            for token in (
                "SM_TP2_",
                "CafeTable",
                "boxwood",
                "Lamp_",
                "planter_box",
                "harbour_cargo",
                "/HarbourCars/",
                "guardrail_kit",
            )
        )
        instances.commit(
            cull=35000 if small else None,
            materials={mesh.get_path_name(): overrides},
            wpo=15000,
            always_loaded=key.startswith(("skyline_", "landmark_", "lighthouse")),
        )
        yield 1
