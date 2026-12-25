"""Imports the people on foot (rider/build_walkers.py) into /Game/Rider/Walkers.

    OC_STAGE=import bash scripts/ue_run.sh import_walkers.py walkers_import.log
    OC_STAGE=assign bash scripts/ue_run.sh import_walkers.py walkers_assign.log

Two stages, as import_rider.py, because Interchange rewrites a mesh's slots after import returns.
The export is regenerated, not committed: OC_WALKERS names its folder (default
/workspace/ue/fab_prep/walkers). Only /Game/Rider/Walkers is written; the import stage empties it
first, once every file of the export has been checked.

Each person lands as SK_Walker_<name> with two draws: MI_Walker_<name>_Body (skin, clothes, shoes
and eyes in one atlas) and _Hair (hair, brows and lashes, masked). RideWorldLife loads them by
name and poses them itself, so there are no animations.
"""

import importlib.util
import os

import unreal

here = os.path.dirname(os.path.abspath(globals().get("__file__") or "/workspace/ue/scripts/x.py"))
spec = importlib.util.spec_from_file_location("ue_lib", os.path.join(here, "ue_lib.py"))
lib = importlib.util.module_from_spec(spec)
spec.loader.exec_module(lib)

SRC = os.environ.get("OC_WALKERS", "/workspace/ue/fab_prep/walkers")
FOLDER = "/Game/Rider/Walkers"
STAGE = os.environ.get("OC_STAGE", "import")
PEOPLE = ("jacket", "jumper", "skirt", "coat")  # RideWorldLife.cpp's Outfits
# Suffix: (file's suffix, largest size drawn). Cloth folds are soft, so half size does for them.
TEXTURES = {
    "Body_D": ("Body_BaseColor", 2048),
    "Body_N": ("Body_Normal", 1024),
    "Hair_D": ("Hair_BaseColor", 1024),
}
LODS = 3  # the full mesh, then what the engine's reduction makes for people further off


def log(message):
    unreal.log(f"WALKERS {message}")


def run_import(filename, name=None):
    task = unreal.AssetImportTask()
    task.filename = filename
    task.destination_path = FOLDER
    if name:
        task.destination_name = name
    task.replace_existing = True
    task.automated = True
    task.save = False
    lib.tools.import_asset_tasks([task])


def import_stage():
    files = [f"{SRC}/walker_{who}.fbx" for who in PEOPLE]
    files += [f"{SRC}/T_{who}_{suffix}.png" for who in PEOPLE for suffix, _ in TEXTURES.values()]
    for path in files:
        if not os.path.isfile(path) or not os.path.getsize(path):
            raise RuntimeError(f"missing or empty export: {path}")
    if lib.assets.does_directory_exist(FOLDER):
        lib.assets.delete_directory(FOLDER)
    for who in PEOPLE:
        for kind, (suffix, size) in TEXTURES.items():
            name = f"T_Walker_{who}_{kind}"
            run_import(f"{SRC}/T_{who}_{suffix}.png", name)
            tex = unreal.load_asset(f"{FOLDER}/{name}")
            if not isinstance(tex, unreal.Texture):
                raise RuntimeError(f"could not import {name}")
            tex.set_editor_property("max_texture_size", size)
            tex.set_editor_property("srgb", kind.endswith("_D"))
            if kind.endswith("_N"):
                tex.set_editor_property("flip_green_channel", True)  # Blender's are OpenGL (Y+)
                tex.set_editor_property(
                    "compression_settings", unreal.TextureCompressionSettings.TC_NORMALMAP
                )
            lib.assets.save_loaded_asset(tex, False)
        run_import(f"{SRC}/walker_{who}.fbx")
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        log(f"imported {path} ({type(unreal.load_asset(path)).__name__})")


def master(name, hair):
    """Cloth and skin, or cut-out hair. Two-sided: a skirt and an open coat show their insides."""
    g = lib.Graph(name, FOLDER)
    d = g.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-900, parameter_name="D")
    d.set_editor_property("texture", unreal.load_asset("/Engine/EngineResources/DefaultTexture"))
    wires = {"colour": g.mask(d, "rgb"), "rough": g.param("Rough", 0.55 if hair else 0.8)}
    if hair:
        wires["opacity_mask"] = g.mask(d, "a")
    else:
        n = g.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-900, parameter_name="N")
        n.set_editor_property("sampler_type", unreal.MaterialSamplerType.SAMPLERTYPE_NORMAL)
        n.set_editor_property("texture", unreal.load_asset("/Engine/EngineMaterials/DefaultNormal"))
        wires["normal"] = g.mask(n, "rgb")
    g.output(**wires, specular=0.3)
    g.material.set_editor_property("used_with_skeletal_mesh", True)
    g.material.set_editor_property("two_sided", True)
    if hair:
        g.material.set_editor_property("blend_mode", unreal.BlendMode.BLEND_MASKED)
        g.material.set_editor_property("opacity_mask_clip_value", 0.4)
    return g.finish()


def assign_stage():
    masters = {"Body": master("M_Walker", False), "Hair": master("M_WalkerHair", True)}
    ours = {f"{FOLDER}/{m.get_name()}" for m in masters.values()}
    mis = {}
    for who in PEOPLE:
        for part, parent in masters.items():
            kinds = ("D", "N") if part == "Body" else ("D",)
            name = f"MI_Walker_{who}_{part}"
            textures = {k: unreal.load_asset(f"{FOLDER}/T_Walker_{who}_{part}_{k}") for k in kinds}
            if not all(textures.values()):
                raise RuntimeError(f"{name}: a texture is missing; run the import stage first")
            mis[who, part] = lib.instance(name, parent, FOLDER, textures=textures)
            ours |= {f"{FOLDER}/{name}"}
            ours |= {f"{FOLDER}/T_Walker_{who}_{part}_{k}" for k in kinds}
    meshes, stray = {}, []
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        asset = unreal.load_asset(path)
        bare = path.split(".")[0]
        if isinstance(asset, unreal.SkeletalMesh):
            low = bare.rsplit("/", 1)[-1].lower()
            who = [w for w in PEOPLE if low in (f"walker_{w}", f"sk_walker_{w}")]
            if len(who) != 1 or who[0] in meshes:
                raise RuntimeError(f"whose mesh is {bare}?")
            meshes[who[0]] = (bare, asset)
        elif bare not in ours and isinstance(asset, (unreal.MaterialInterface, unreal.Texture)):
            stray.append(path)  # what Interchange made from the FBX's own materials
    if set(meshes) != set(PEOPLE):
        raise RuntimeError(f"expected {PEOPLE}, found {sorted(meshes)}")
    editor = unreal.get_editor_subsystem(unreal.SkeletalMeshEditorSubsystem)
    for who, (bare, mesh) in meshes.items():
        slots = []
        for s in mesh.get_editor_property("materials"):
            label = str(s.material_slot_name)
            part = next((p for p in masters if label.startswith(f"M_{p}")), None)
            if part is None:
                raise RuntimeError(f"{bare}: unknown slot {label}")
            s.set_editor_property("material_interface", mis[who, part])
            slots.append(s)
        mesh.set_editor_property("materials", slots)
        if not editor.regenerate_lod(mesh, LODS, False, False):
            log(f"{who}: no reduced LODs were made")  # drawn whole at every distance, no worse
        lib.assets.save_loaded_asset(mesh, False)
        new = f"{FOLDER}/SK_Walker_{who}"
        if bare != new and not lib.assets.rename_asset(bare, new):
            raise RuntimeError(f"could not move {bare} to {new}")
    for path in stray:
        lib.assets.delete_asset(path)
    lib.assets.save_directory(FOLDER, only_if_is_dirty=False, recursive=True)
    for who in PEOPLE:
        mesh = unreal.load_asset(f"{FOLDER}/SK_Walker_{who}")
        e, c = mesh.get_bounds().box_extent, mesh.get_bounds().origin
        verts = [editor.get_num_verts(mesh, i) for i in range(editor.get_lod_count(mesh))]
        log(
            f"{who}: size ({2 * e.x:.1f}, {2 * e.y:.1f}, {2 * e.z:.1f}) feet {c.z - e.z:.1f} "
            f"slots {len(mesh.get_editor_property('materials'))} vertices by LOD {verts}"
        )
    log(f"assigned, {len(stray)} strays removed")


if STAGE == "import":
    import_stage()
elif STAGE == "assign":
    assign_stage()
else:
    raise RuntimeError(f"unknown OC_STAGE {STAGE}")
