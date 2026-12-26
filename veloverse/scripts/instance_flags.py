"""Every material drawn on instances in the level or its landscape grass has the instancing usage
flag, bar ue_lib.KNOWN_UNFLAGGED, which only warns; and every material drawn on a Nanite mesh there,
instanced or not, has the Nanite usage flag. Run scripts/instance_flags.sh. OC_FIX=1 first
sets the flag on the fence's timber materials (climb_world.timber_material). OC_LEVEL picks the
level."""

import importlib.util
import os
import sys

import unreal

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import oc_map  # noqa: E402

LEVEL = oc_map.resolve_level(os.environ.get("OC_LEVEL") or os.environ.get("OC_MAP"))
FENCE = ("/Game/Climb/Rail/M_FenceRail", "/Game/Climb/Rail/M_FencePost")


def _lib():
    spec = importlib.util.spec_from_file_location("ue_lib", os.path.join(HERE, "ue_lib.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def fix():
    assets = unreal.EditorAssetLibrary
    for path in FENCE:
        material = unreal.load_asset(path)
        if material.get_editor_property("used_with_instanced_static_meshes"):
            continue
        material.set_editor_property("used_with_instanced_static_meshes", True)
        unreal.MaterialEditingLibrary.recompile_material(material)
        if not assets.save_loaded_asset(material, False):
            raise RuntimeError(f"could not save {path}")
        unreal.log(f"OC instance flags: set on {path}")


def check():
    lib = _lib()
    unreal.EditorLoadingAndSavingUtils.load_map(LEVEL)
    world_partition = getattr(unreal, "WorldPartitionBlueprintLibrary", None)
    if world_partition is not None:
        world_partition.load_actors([d.guid for d in world_partition.get_actor_descs()])
    missing = {}
    nanite = {}
    components = 0
    actors = unreal.get_editor_subsystem(unreal.EditorActorSubsystem).get_all_level_actors()
    for actor in actors:
        for component in actor.get_components_by_class(unreal.StaticMeshComponent):
            mesh = component.get_editor_property("static_mesh")
            instanced = isinstance(component, unreal.InstancedStaticMeshComponent)
            if mesh is None or (instanced and component.get_instance_count() == 0):
                continue
            overrides = dict(enumerate(component.get_materials()))
            for name in lib.nanite_unflagged(mesh, overrides):
                nanite.setdefault(name, set()).add(mesh.get_name())
            if not instanced:
                continue
            components += 1
            for name in lib.unflagged(mesh, overrides):
                missing.setdefault(name, set()).add(mesh.get_name())
    registry = unreal.AssetRegistryHelpers.get_asset_registry()
    grass_types = registry.get_assets(
        unreal.ARFilter(
            class_paths=[unreal.TopLevelAssetPath("/Script/Landscape", "LandscapeGrassType")],
            package_paths=["/Game"],
            recursive_paths=True,
        )
    )
    varieties = 0
    for data in grass_types:
        grass = unreal.load_asset(str(data.package_name))
        for variety in grass.get_editor_property("grass_varieties"):
            mesh = variety.get_editor_property("grass_mesh")
            if mesh is None:
                continue
            varieties += 1
            overrides = dict(enumerate(variety.get_editor_property("override_materials")))
            for name in lib.unflagged(mesh, overrides):
                missing.setdefault(name, set()).add(mesh.get_name())
            for name in lib.nanite_unflagged(mesh, overrides):
                nanite.setdefault(name, set()).add(mesh.get_name())
    for name, meshes in sorted(nanite.items()):
        unreal.log_error(f"OC instance flags: {name} lacks Nanite's, on {sorted(meshes)[:5]}")
    for name, meshes in sorted(missing.items()):
        report = unreal.log_warning if name in lib.KNOWN_UNFLAGGED else unreal.log_error
        report(f"OC instance flags: {name} lacks it, on {sorted(meshes)[:5]}")
    unreal.log(f"OC instance flags: {components} components, {varieties} grass varieties")
    if not components or not varieties:
        raise RuntimeError(f"OC instance flags: nothing to check in {LEVEL}")
    if not nanite and not set(missing) - lib.KNOWN_UNFLAGGED:
        unreal.log(f"OC instance flags: ok, {len(missing)} known gaps")


if os.environ.get("OC_FIX") == "1":
    fix()
check()
