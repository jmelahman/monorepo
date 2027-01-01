"""Builds /Game/Climb/L_Hero from the archived alpine climb's output: the climb's hero stretch, a
kilometre of mountain road on a wooded flank. 2 km of landscape at a metre a sample, painted and
grassed with the island's ground material, the road, guard rail on the drop side, beech and
spruce, and the ride up and back down as the level's ride track.

Run after the archived climb generator and megascans.py:
    OC_EDITOR=1 bash scripts/ue_run.sh climb_world.py climb_world.log

OC_STAGE picks what to build, so a change rebuilds only its part:
- all (default): everything, the level made afresh (saved after each part; tight on memory, so
  ground then dress, as two runs, is the safer way to a whole build);
- ground: the ground and road materials and the landscape in a fresh level, nothing on it;
- dress: the saved level's road, rails, trees and ride track, cleared and placed again from
  the climb plan's output. The ground and its materials are kept, so it runs in minutes:
    OC_STAGE=dress OC_EDITOR=1 bash scripts/ue_run.sh climb_world.py climb_dress.log
- stills: only the stills, from the saved level;
- feet: no level, only each tree mesh's trunk foot logged (tree_foot), to check the packs.
Every stage but ground ends by rendering stills from fixed cameras along the road to OC_STILLS
(default the shared scratch root keyed by ticket), so each run ends in pictures.

The ground is island_world.py's material, built afresh here as the level's own (M_ClimbGround on
L_Hero) with only the grass this stretch grows: the island's grass types load every biome's scans,
and building their meshes (1.5-3 GB each, the rocks, trunks and cacti) together gets the editor
killed for memory.

Trees: OC_SPRUCE and OC_BEECH name the meshes. By default they are the static copies in
/Game/Climb/Trees if `oc.py static-trees` made them, else the vegetation plugin's sample trees. A
static mesh goes into one instanced component for every tree of its kind. A skeletal one (the
plugin's Nanite-assembly trees) can't be instanced, so it is placed as an actor per tree, only
within OC_NEAR metres of the road (default 60); beyond that there are none.
"""

import contextlib
import hashlib
import importlib.util
import json
import math
import os
import random
import sys
import traceback

import unreal


def sibling(name, library=False):
    here = os.path.dirname(
        os.path.abspath(globals().get("__file__") or "/workspace/ue/scripts/climb_world.py")
    )
    if here not in sys.path:  # the editor lacks it, and route_regions imports cache_dir
        sys.path.append(here)
    spec = importlib.util.spec_from_file_location(name, os.path.join(here, f"{name}.py"))
    module = importlib.util.module_from_spec(spec)
    module.OC_LIBRARY = library  # island_world.py then skips its main()
    spec.loader.exec_module(module)
    return module


lib = sibling("ue_lib")
island = sibling("island_world", library=True)
route_regions = sibling("route_regions")
oc_map = sibling("oc_map")
assets, actors = lib.assets, lib.actors

SRC = os.environ.get("OC_SRC", "/workspace/ue/world_gen/climb")
STAGE = os.environ.get("OC_STAGE") or "all"
# oc.py build-level --no-stills: the dress stage ends without its stills, for a step whose look
# shoots them again with the fog and post put back (build-level drops them).
STILLS_TOO = True
# A dress stage of only these groups (ONLY_GROUPS), or None for all of it: `oc.py build-level
# --stage dress --only trees` rebuilds the trees and leaves the roads and features standing.
ONLY = None
STILLS = sibling("scratch").stills_dir(name="stills")
SHOTS = (0.08, 0.3, 0.5, 0.72, 0.95)  # fractions of the way up, for the road-level stills
FOLDER = "/Game/Climb"
_LEVEL_ENV = os.environ.get("OC_LEVEL") or os.environ.get("OC_MAP")
LEVEL = oc_map.resolve_level(_LEVEL_ENV) if _LEVEL_ENV else f"{FOLDER}/L_Hero"
# Small test levels (/Game/World/L_Test_Snow etc, make_test_levels.py) crop the hub and share
# its production materials and feature kits, so building or looking at one compiles and bakes
# nothing: they load M_WorldGround/MI_WorldGround/MI_WorldRoad and every saved prop material.
TEST = LEVEL.rsplit("/", 1)[-1].startswith("L_Test_")
# The ride track's folder: RidePawn loads <the level's folder>/Ride/DA_RideTrack.
RIDE = f"{LEVEL.rsplit('/', 1)[0]}/Ride"
# A source with its own "asset_root" (make_cp_level.py): its road meshes go there, and the shared
# materials in FOLDER are loaded as saved, never rebuilt from this source.
OWN = oc_map.asset_root(SRC, LEVEL)
INNER_SOUND = LEVEL == "/Game/World_v2/L_World_v2"
if INNER_SOUND and OWN != "/Game/World_v2":
    raise RuntimeError("Inner Sound requires the isolated v2_1 export")
ROADS = f"{OWN or FOLDER}/Road"
# The level's own ground material, named as oc_climb._ground_names does: L_Hero keeps
# /Game/Climb/M_ClimbGround, another level gets M_<name>Ground in its folder (L_World's is
# /Game/World/M_WorldGround), so one level's build never re-bakes another's ground.
if LEVEL.lower() == f"{FOLDER}/L_Hero".lower():
    GROUND, MATERIAL, INSTANCE = FOLDER, "M_ClimbGround", "MI_ClimbGround"
elif TEST or INNER_SOUND:
    GROUND, MATERIAL, INSTANCE = "/Game/World", "M_WorldGround", "MI_WorldGround"
else:
    _stem = LEVEL.rsplit("/", 1)[1].removeprefix("L_")
    GROUND, MATERIAL, INSTANCE = LEVEL.rsplit("/", 1)[0], f"M_{_stem}Ground", f"MI_{_stem}Ground"
# Its road's instance beside it, MI_ClimbRoad or MI_<name>Road: the shared M_ClimbRoad at the
# level's road width.
ROAD_INSTANCE = INSTANCE.removesuffix("Ground") + "Road"
QUADS = 127
GRID = 4  # components a side per streaming proxy
PVE = "/ProceduralVegetationEditor/SampleAssets/StarterContent"
# The plugin's skeletal trees, and their static Nanite copies (made by `oc.py static-trees`).
PVE_TREES = {
    "spruce": f"{PVE}/ConiferTree_01/PVE_Conifer_01",
    "beech": f"{PVE}/DeciduousTree_01/PVE_Deciduous_Tree_01",
}
STATIC_TREES = {kind: f"/Game/Climb/Trees/SM_{kind}" for kind in PVE_TREES}


def tree_mesh(kind):
    """OC_SPRUCE / OC_BEECH if set, else the static copy if it exists, else the skeletal tree."""
    chosen = os.environ.get(f"OC_{kind.upper()}")
    if chosen:
        return chosen
    static = STATIC_TREES[kind]
    return static if unreal.EditorAssetLibrary.does_asset_exist(static) else PVE_TREES[kind]


# The real trees import_trees.py brings into /Game/Trees/<kind> (14 Nov), each scaled to this
# height in cm before the stem's own scale: the Fab packs come at whatever size they were made.
# A kind with no meshes there falls back to a PVE tree's static bake ("spruce" is the old climb's
# name for the pine), a snow kind to its green kind first; the snag has no stand-in and is left out.
REAL_TREES = "/Game/Trees"
TREE_HEIGHT = {
    "beech": 2000.0,
    "birch": 1700.0,
    "pine": 2000.0,
    "windpine": 1200.0,
    "pine_snow": 1800.0,
    "windpine_snow": 1100.0,
    "snag": 800.0,
}
TREE_FALLBACK = {
    "beech": "beech",
    "birch": "beech",
    "pine": "spruce",
    "windpine": "spruce",
    "pine_snow": "spruce",
    "windpine_snow": "spruce",
}
TREE_ALIAS = {"spruce": "pine"}
SEPARATE_TREES = {"birch"}

# Real Fab trees (DZ_Trees Nanite + ANGRY_MESH Winter): pivot Z=0 is the ground collar with an
# underground root skirt (minZ -0.1 to -1.9 m), so base=0.0 and foot=(0.0, 0.0) plants them flush
# on slopes without lifting the root skirt out of the ground.
FAB_TREES = {
    "pine": (
        [f"/Game/DZ_Assets/DZ_Trees/Meshes/Fir/SM_Fir_{i}" for i in (1, 3, 5, 7, 9)]
        + [f"/Game/DZ_Assets/DZ_Trees/Meshes/Pine/SM_Pine_{i}" for i in (1, 3, 5, 7, 9)]
    ),
    "windpine": (
        [
            f"/Game/DZ_Assets/DZ_Trees/Meshes/Monterey_Cypress/SM_Monterey_Cypress_{i}"
            for i in (1, 3, 5, 7)
        ]
        + [f"/Game/DZ_Assets/DZ_Trees/Meshes/Monterey_Pine/SM_Monterey_Pine_{i}" for i in (1, 3, 5)]
        + [f"/Game/DZ_Assets/DZ_Trees/Meshes/Torrey_Pine/SM_Torrey_Pine_{i}" for i in (1, 3, 5)]
    ),
    "beech": (
        [f"/Game/DZ_Assets/DZ_Trees/Meshes/Oak/SM_Oak_{i}" for i in (1, 4, 8, 12, 16)]
        + [f"/Game/DZ_Assets/DZ_Trees/Meshes/Maple/SM_Maple_{i}" for i in (2, 6, 10, 14, 18)]
    ),
    "birch": [f"/Game/DZ_Assets/DZ_Trees/Meshes/Maple/SM_Maple_{i}" for i in (1, 5, 9, 13, 17)],
    "pine_snow": [
        f"/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Trees/SM_Tree_{g}_{i:02d}"
        for g in ("A", "B", "C")
        for i in (1, 3, 5)
    ],
    "windpine_snow": [
        f"/Game/ANGRY_MESH/NaturePack_WinterEnvironment/Meshes/Trees/SM_Tree_{g}_{i:02d}"
        for g in ("A", "C")
        for i in (2, 4, 6)
    ],
}


def tree_foot(group):
    """Where the trunk meets the ground in the meshes' own frame (cm, before scale): the median
    of the trunk's vertices in its lowest metre. A pack's trees sit wherever the pack put them
    (the birch pack's five stand metres apart in one frame), so placed by their origin they stood
    metres off their stems, in the road or floating over a slope (the user, 15 Nov)."""
    bark = [
        m
        for m in group
        if any(
            k in str(n).lower()
            for n in m.get_editor_property("static_materials")
            for k in ("bark", "trunk")
        )
    ] or group
    xs, ys = [], []
    for mesh in bark:
        bottom = mesh.get_bounding_box().min.z
        for section in range(mesh.get_num_sections(0)):
            verts = unreal.ProceduralMeshLibrary.get_section_from_static_mesh(mesh, 0, section)[0]
            for v in verts:
                if v.z < bottom + 100.0:
                    xs.append(v.x)
                    ys.append(v.y)
    if not xs:
        boxes = [m.get_bounding_box() for m in bark]
        return (
            (min(b.min.x for b in boxes) + max(b.max.x for b in boxes)) / 2,
            (min(b.min.y for b in boxes) + max(b.max.y for b in boxes)) / 2,
        )
    xs.sort()
    ys.sort()
    return xs[len(xs) // 2], ys[len(ys) // 2]


def at_foot(x, y, z, yaw, size, foot, base):
    """The mesh's origin that puts its trunk's foot (tree_foot) at the stem (x, y) and its lowest
    point at z."""
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    fx, fy = foot[0] * size, foot[1] * size
    return (x - (fx * c - fy * s), y - (fx * s + fy * c), z - base * size)


def tree_variants():
    """{kind: [(meshes, scale, base, foot)]}: each kind's trees, as the parts placed together (a
    pack's trunk and leaves are meshes of their own in one frame; the birch pack's are five
    trees), the scale that makes one TREE_HEIGHT tall, the height (cm, before scale) of its
    lowest point, so its foot lands on the stem, and where its trunk stands (tree_foot)."""
    out = {}
    for kind, tall in TREE_HEIGHT.items():
        found = []
        for path in FAB_TREES.get(kind, ()):
            if not unreal.EditorAssetLibrary.does_asset_exist(path):
                continue
            mesh = unreal.load_asset(path)
            if isinstance(mesh, unreal.StaticMesh) and mesh.get_editor_property("static_materials"):
                b = mesh.get_bounding_box()
                above = max(b.max.z, 100.0)
                found.append(([mesh], tall / above, 0.0, (0.0, 0.0)))
        if found:
            out[kind] = found
            names = [m.get_name() for m in found[0][0]]
            log(f"{kind}: {len(found)} Fab trees, e.g. {names} at x{found[0][1]:.2f}")
            continue
        folder = f"{REAL_TREES}/{kind}"
        parts = []
        if unreal.EditorAssetLibrary.does_directory_exist(folder):
            for path in unreal.EditorAssetLibrary.list_assets(folder, recursive=False):
                mesh = unreal.load_asset(path)
                # A part with no material (the pine pack's flat helper) isn't drawn.
                if isinstance(mesh, unreal.StaticMesh) and mesh.get_editor_property(
                    "static_materials"
                ):
                    parts.append(mesh)
        groups = [[m] for m in parts] if kind in SEPARATE_TREES else [parts] if parts else []
        for group in groups:
            boxes = [m.get_bounding_box() for m in group]
            low, high = min(b.min.z for b in boxes), max(b.max.z for b in boxes)
            foot = tree_foot(group)
            found.append((group, tall / max(high - low, 1.0), low, foot))
            log(
                f"tree {kind} {[m.get_name() for m in group]}: "
                f"foot ({foot[0]:.0f}, {foot[1]:.0f}) cm base {low:.0f} "
                f"x{tall / max(high - low, 1.0):.2f}"
            )
        if found:
            out[kind] = found
            names = [m.get_name() for m in found[0][0]]
            log(f"{kind}: {len(found)} real trees, e.g. {names} at x{found[0][1]:.2f}")
        elif kind.removesuffix("_snow") in out:
            # No winter pack: the snow kinds take the green ones' Fab trees.
            out[kind] = out[kind.removesuffix("_snow")]
            log(f"{kind}: no real tree, using {kind.removesuffix('_snow')}'s")
        elif kind in TREE_FALLBACK:
            path = tree_mesh(TREE_FALLBACK[kind])
            mesh = unreal.load_asset(path)
            if mesh is None:
                raise RuntimeError(f"no {kind} mesh at {path}")
            if not isinstance(mesh, unreal.StaticMesh):
                # Skeletal PVE trees overflow the GPU skinning buffer (AGENTS.md).
                raise RuntimeError(f"{kind} would fall back to skeletal {path}: run static-trees")
            out[kind] = [([mesh], 1.0, 0.0, (0.0, 0.0))]
            log(f"{kind}: no real tree, {path} ({type(mesh).__name__})")
    return out


def pick_tree(variants, kind, x, y):
    """The stem's meshes, scale factor and base, or None for a kind with no mesh."""
    choice = variants.get(TREE_ALIAS.get(kind, kind))
    if not choice:
        return None
    return choice[int(abs(x * 0.37 + y * 0.61)) % len(choice)]


NEAR = float(os.environ.get("OC_NEAR") or "60") * 100.0
TREE_CULL = 200000.0  # cm: instanced trees past this aren't drawn (the map is 2 km across)
# Past this the trees' wind (M_Tree_Bark and M_Tree_Leaf's world position offset) isn't
# evaluated; the materials fade it out before then, from 80 to 140 m, so nothing snaps still.
TREE_WIND_TO = 15000.0  # cm
FAR_CULL = (
    320000.0  # cm: far forest seen to 3.2 km (past that, coarse terrain LOD makes trees float)
)
RAIL_HEIGHT = 85.0  # cm, the fence rail's middle above the path
# Grass per layer, as island_world.GRASS: grasses and flowers in the verges and clearings, ferns
# under the trees. No rocks, trunks or logs yet: their scans are the ones too big to build.
GRASS = {
    "Grass": island.GRASS["Grass"],
    "Forest": tuple(row for row in island.GRASS["Forest"] if "fern" in row[1] or "grass" in row[1]),
}


def log(message):
    unreal.log(f"CLIMB {message}")


def _saved(path):
    """The existing shared material a test level or an OWN source reuses, else None."""
    if not (TEST or OWN):
        return None
    return unreal.load_asset(path) if assets.does_asset_exist(path) else None


def _landscape_origin(info):
    """(origin x, origin y, half extent) in cm of the landscape, honouring info.json's crop
    window [r0, c0, full_size]: a test level keeps the hub's world positions."""
    spacing = float(info["spacing"])
    window = info.get("window")
    if window:
        r0, c0, full = (int(v) for v in window)
        half = (full - 1) * spacing / 2.0
        ox, oy = -half + c0 * spacing, -half + r0 * spacing
    else:
        half = (int(info["size"]) - 1) * spacing / 2.0
        ox, oy = -half, -half
    return ox, oy, (int(info["size"]) - 1) * spacing / 2.0


# The island's rock (stony soil) renders red-brown on the cut banks and its dirt (gravel on soil
# with dirt road) as yellow sand on the shoulders: a mountain road's are grey granite and gravel.
SURFACES = {
    "Rock": ("mountain", "granite_rocky_ground", (0.85, 0.85, 0.85)),
    "Dirt": ("shared", "gravel", (0.8, 0.8, 0.8)),
}
MIXES = {"Rock": ("forest", "rocky_forest_path", "patches", 12.0)}


def landscape_loaded():
    """Whether a loaded landscape draws with this level's ground material, directly or through an
    instance. (The empty startup map has a landscape of its own, which a rebuild doesn't touch.)"""
    for actor in unreal.EditorActorSubsystem().get_all_level_actors():
        if not isinstance(actor, unreal.LandscapeProxy):
            continue
        material = actor.get_editor_property("landscape_material")
        while material is not None:
            if material.get_name() == MATERIAL:
                return True
            if not isinstance(material, unreal.MaterialInstance):
                break
            material = material.get_editor_property("parent")
    return False


def ground_material():
    """The level's ground material (MATERIAL), rebuilt with this climb's surfaces; the saved
    grass types are reused (building them takes over ten minutes, on one core) unless OC_REBUILD
    is set.

    Only with no landscape loaded: under one, the editor recompiled every section's material in
    one frame for six minutes and the Radeon driver lost the device (twice). To recolour, use
    tune(), which compiles nothing."""
    if TEST or INNER_SOUND:
        raise RuntimeError(f"{LEVEL} is a test level: it reuses the hub's {GROUND}/{MATERIAL}")
    if landscape_loaded():
        raise RuntimeError(
            "ground_material: a landscape using it is loaded; rebuilding under it crashes the GPU. "
            "Restart the server (quit.py; ue_serve.sh brings it back on the empty map) first."
        )
    island.FOLDER = FOLDER
    island.GRASS = GRASS
    island.SURFACES.update(SURFACES)
    island.MIXES.pop("Dirt", None)
    island.MIXES.update(MIXES)
    grass = {}
    for layer in GRASS:
        saved = unreal.load_asset(f"{FOLDER}/Grass/GT_{layer}")
        grass[layer] = (
            saved
            if saved and (OWN or not os.environ.get("OC_REBUILD"))
            else island.grass_type(layer)
        )
    island.FOLDER = GROUND  # the material goes in the level's folder; its grass stays shared
    try:
        return island.Ground(MATERIAL).build(grass)
    finally:
        island.FOLDER = FOLDER


def ground_instance(parent):
    """INSTANCE, the landscape's material: MATERIAL with its tints set by tune()."""
    path = f"{GROUND}/{INSTANCE}"
    mi = unreal.load_asset(path)
    if TEST or INNER_SOUND:
        if mi is None:
            raise RuntimeError(f"no shared production ground instance {path}")
        return mi
    if mi is None:
        mi = unreal.AssetToolsHelpers.get_asset_tools().create_asset(
            INSTANCE,
            GROUND,
            unreal.MaterialInstanceConstant,
            unreal.MaterialInstanceConstantFactoryNew(),
        )
    if mi.get_editor_property("parent") != parent:
        unreal.MaterialEditingLibrary.set_material_instance_parent(mi, parent)
    unreal.EditorAssetLibrary.save_loaded_asset(mi, False)
    return mi


def tune(tints):
    """Recolours the ground's surfaces on INSTANCE, e.g. tune({"Dirt": (0.6, 0.62, 0.65)}),
    keys being SURFACES' layers (or "<layer> mix" for a MIXES surface). Parameters only: nothing
    compiles, so it's safe, and quick, with the level open."""
    mi = unreal.load_asset(f"{GROUND}/{INSTANCE}")
    for name, rgb in tints.items():
        unreal.MaterialEditingLibrary.set_material_instance_vector_parameter_value(
            mi, f"{name} tint", unreal.LinearColor(*rgb, 1.0)
        )
    unreal.MaterialEditingLibrary.update_material_instance(mi)
    unreal.EditorAssetLibrary.save_loaded_asset(mi, False)
    log(f"tuned {tints}")
    return mi


def materials():
    """The ground, its grass and the road, island_world.py's made in this folder. Saved ones are
    reused unless OC_REBUILD is set."""
    island.FOLDER = FOLDER
    ground = unreal.load_asset(f"{GROUND}/{MATERIAL}")
    road = unreal.load_asset(f"{FOLDER}/Road/M_ClimbRoad")
    if ground and road and (TEST or OWN or not os.environ.get("OC_REBUILD")):
        log("materials: reusing the saved ones")
        return ground_instance(ground), road
    return ground_instance(ground_material()), road_material()


def _layer_names(info):
    """Base paint layers plus any extra layers written by dress_v2_1 (World_v2 only)."""
    names = list(info["layers"])
    if INNER_SOUND:
        for extra in info.get("extra_layers", []):
            if extra not in names:
                names.append(extra)
    return names


def landscape(world, ground):
    with open(f"{SRC}/info.json") as f:
        info = json.load(f)
    size, spacing, z_scale = info["size"], info["spacing"], info["z_scale"]
    names = _layer_names(info)
    if (size - 1) % QUADS:
        raise RuntimeError(f"{size} samples a side isn't whole components of {QUADS} quads")
    comps = (size - 1) // QUADS
    layers = [
        unreal.WorldBuilderLibrary.make_layer_info(f"{FOLDER}/Layers/LI_{n}", n) for n in names
    ]
    ox, oy, _extent = _landscape_origin(info)
    land = unreal.WorldBuilderLibrary.make_landscape(
        world,
        f"{SRC}/height.r16",
        comps,
        comps,
        QUADS,
        unreal.Vector(ox, oy, 0),
        unreal.Vector(spacing, spacing, z_scale),
        ground,
        layers,
        [f"{SRC}/{n}.r8" for n in names],
        GRID,
    )
    if not land:
        raise RuntimeError("no landscape")
    log(f"landscape: {comps}x{comps} components of {QUADS} quads at {spacing:.0f} cm")


def patch_landscape(world, dry_run):
    """Bring the open level's landscape to SRC's heights and weights, writing only the components
    that differ, and save only their proxies: the whole import (landscape()) needs a fresh level.
    Every landscape proxy must be loaded. A dry run logs what differs and changes nothing."""
    with open(f"{SRC}/info.json") as f:
        names = _layer_names(json.load(f))
    layers = [unreal.load_asset(f"{FOLDER}/Layers/LI_{n}") for n in names]
    missing = [n for n, info in zip(names, layers, strict=True) if info is None]
    if missing:
        raise RuntimeError(f"no layer info for {missing}")
    changed = unreal.WorldBuilderLibrary.patch_landscape(
        world, f"{SRC}/height.r16", layers, [f"{SRC}/{n}.r8" for n in names], dry_run
    )
    if changed is None:
        raise RuntimeError("the landscape could not be compared: see the log")
    if dry_run:
        return []
    yield 60  # the renderer catches up with the new heights before they are saved
    packages = [a.get_package() for a in changed]
    if packages and not unreal.EditorLoadingAndSavingUtils.save_packages(packages, True):
        raise RuntimeError("could not save the patched landscape")
    log(f"landscape: patched and saved {len(packages)} proxies")
    return packages


# The ground's colour as a runtime virtual texture, shared by the levels (only the world's has a
# volume, so only its landscape writes it): the road's and path's edges fade into it.
GROUND_RVT = f"{FOLDER}/RVT_Ground"
# 2^12 tiles of 256 texels: about 5.5 cm a texel over the world's 57 km landscape.
RVT_TILES, RVT_TILE_SIZE = 12, 4


def ground_rvt():
    """GROUND_RVT, made once (base colour only; its pages render on demand where sampled)."""
    rvt = unreal.load_asset(GROUND_RVT)
    if rvt is None:
        folder, name = GROUND_RVT.rsplit("/", 1)
        rvt = unreal.AssetToolsHelpers.get_asset_tools().create_asset(
            name, folder, unreal.RuntimeVirtualTexture, unreal.RuntimeVirtualTextureFactory()
        )
    rvt.set_editor_property("material_type", unreal.RuntimeVirtualTextureMaterialType.BASE_COLOR)
    rvt.set_editor_property("tile_count", RVT_TILES)
    rvt.set_editor_property("tile_size", RVT_TILE_SIZE)
    rvt.set_editor_property("adaptive", True)
    unreal.EditorAssetLibrary.save_loaded_asset(rvt, False)
    return rvt


def _rvt_colour(g):
    """The ground's colour here, from GROUND_RVT (black where no volume covers it)."""
    sample = g.node(unreal.MaterialExpressionRuntimeVirtualTextureSample)
    sample.set_editor_property("virtual_texture", ground_rvt())
    sample.set_editor_property("material_type", unreal.RuntimeVirtualTextureMaterialType.BASE_COLOR)
    sample.set_editor_property("adaptive", True)
    return g.link(
        sample,
        g.node(unreal.MaterialExpressionComponentMask, r=True, g=True, b=True),
        "",
        "BaseColor",
    )


def rvt_volume():
    """The world's landscape writes GROUND_RVT: a volume over its bounds, in the Road folder so the
    dress stage clears and places it with the road."""
    land = next(
        (a for a in actors.get_all_level_actors() if isinstance(a, unreal.LandscapeProxy)), None
    )
    if land is None:
        raise RuntimeError("rvt_volume: no landscape")
    rvt = ground_rvt()
    for proxy in actors.get_all_level_actors():
        if isinstance(proxy, unreal.LandscapeProxy):
            proxy.set_editor_property("runtime_virtual_textures", [rvt])
            # Root ALandscape MUST stay always-loaded (holds material & grass types), while
            # ALandscapeStreamingProxy tiles stay spatially loaded so startup RAM stays low.
            with contextlib.suppress(Exception):
                is_tile = isinstance(proxy, unreal.LandscapeStreamingProxy)
                proxy.set_editor_property("is_spatially_loaded", is_tile)
    # From the source, not the actor: under world partition the landscape's own bounds are empty.
    with open(f"{SRC}/info.json") as f:
        info = json.load(f)
    ox, oy, half = _landscape_origin(info)
    low, tall = -50000.0, 300000.0  # cm: below the sea floor to above the peaks
    extent = unreal.Vector(half, half, tall / 2)
    volume = actors.spawn_actor_from_class(
        unreal.RuntimeVirtualTextureVolume, unreal.Vector(ox, oy, low)
    )
    volume.set_actor_label("RVT_Ground")
    volume.set_folder_path("Road")
    volume.set_actor_scale3d(extent * 2.0)  # the volume's box is the unit cube from its origin
    component = volume.get_editor_property("virtual_texture_component")
    component.set_editor_property("virtual_texture", rvt)
    log(f"ground RVT over {extent.x * 2 / 100000:.1f} km")
    return volume


def road_instance(parent, name=ROAD_INSTANCE):
    """ROAD_INSTANCE, the level's road material: `parent` at this road's half width (info.json's
    road_half, m; the climb's path when it has none) and its road_look, scalars and colours by
    parameter name (the world's lighter asphalt with a centre line). Inner Sound gets an isolated
    child under /Game/World_v2 so the live world's /Game/World/MI_WorldRoad stays intact."""
    if INNER_SOUND:
        inner = sibling("inner_sound")
        with open(f"{SRC}/info.json") as f:
            info = json.load(f)
        spec = inner.road_material_spec(info)
        base = parent or _saved(spec["parent"])
        if base is None:
            raise RuntimeError(f"no shared road parent material {spec['parent']}")
        return lib.instance(
            spec["name"],
            base,
            spec["folder"],
            scalars=spec["scalars"],
            vectors=spec["vectors"],
        )
    if TEST:
        saved = _saved(f"{GROUND}/{ROAD_INSTANCE}")
        if saved is None:
            raise RuntimeError(f"no shared production road instance {GROUND}/{ROAD_INSTANCE}")
        return saved
    with open(f"{SRC}/info.json") as f:
        info = json.load(f)
    scalars = {"road half": float(info.get("road_half", ROAD_HALF))}
    vectors = {}
    for key, value in info.get("road_look", {}).items():
        (vectors if isinstance(value, list) else scalars)[key] = value
    return lib.instance(name, parent, GROUND, scalars=scalars, vectors=vectors)


def whole_fallback(nanite):
    """Sets a road's Nanite settings to keep every triangle in its fallback. Traces hit the
    fallback, not what is drawn, and the bike stands where they hit: cut down to 2 % by default,
    it put the tyres up to 22 cm off the road (scripts/road_touch.py checks it)."""
    nanite.set_editor_property("generate_fallback", unreal.NaniteGenerateFallback.ENABLED)
    nanite.set_editor_property("fallback_target", unreal.NaniteFallbackTarget.PERCENT_TRIANGLES)
    nanite.set_editor_property("fallback_percent_triangles", 1.0)


def roads(material, path=None, trail=None):
    """The road pieces: road_path_*.gltf in `path` (the remote country's dirt path),
    road_trail_*.gltf in `trail` (the town's bike trail), the rest in the level's road instance
    of `material`. The painted junction pads (pads.json) go without Nanite: their edge lines are
    drawn by u across flat ground, which it simplified to 256 triangles, and the lines jogged."""
    material = road_instance(material)
    painted = set()
    if os.path.exists(f"{SRC}/pads.json"):
        with open(f"{SRC}/pads.json") as f:
            painted = set(json.load(f))
    count = 0
    # Check before importing any piece so commandlet runs fail right away instead of after imports.
    editor = None if TEST else lib.editor_subsystem(unreal.StaticMeshEditorSubsystem)
    crossings = sibling("world_bridges") if LEVEL == "/Game/World/L_World" else None
    for name in sorted(os.listdir(SRC)):
        if crossings and name.removesuffix(".gltf") in crossings.banks.OLD:
            continue
        if INNER_SOUND and name.startswith(("road_WA_", "road_CR_")):
            continue  # approaches end at the FBX abutments
        if not (
            name.endswith(".gltf")
            and (name.startswith("road_") or (INNER_SOUND and name.startswith("approach_")))
        ):
            continue
        surface = path if (path is not None and name.startswith("road_path_")) else material
        if trail is not None and name.startswith("road_trail_"):
            surface = trail
        stem = name[:-5]
        mesh = None
        if TEST:
            # The hub's road pieces are already imported: place those, without reimporting.
            mesh = unreal.load_asset(f"{ROADS}/{stem}/StaticMeshes/SM_{stem}")
        if mesh is None:
            task = unreal.AssetImportTask()
            task.filename = f"{SRC}/{name}"
            task.destination_path = ROADS
            task.destination_name = f"SM_{stem}"
            task.replace_existing = True
            task.automated = True
            task.save = False
            lib.tools.import_asset_tasks([task])
            mesh = next(
                a
                for a in map(unreal.load_asset, task.get_editor_property("imported_object_paths"))
                if isinstance(a, unreal.StaticMesh)
            )
            nanite = mesh.get_editor_property("nanite_settings")
            nanite.set_editor_property("enabled", stem not in painted)
            whole_fallback(nanite)
            # Applied, so the mesh is rebuilt: set as a property alone it kept the old triangles.
            if editor is None:
                editor = lib.editor_subsystem(unreal.StaticMeshEditorSubsystem)
            editor.set_nanite_settings(mesh, nanite, True)
            assets.save_loaded_asset(mesh, False)
        actor = lib.mesh_actor(mesh, label=stem, folder="Road", materials={0: surface})
        # Hundreds of metres long, a piece's distance field has steps of 4-7 m, which bury Medium's
        # light probes beside it: the rock by the Inner Sound falls went dark blue.
        actor.static_mesh_component.set_editor_property("affect_distance_field_lighting", False)
        if path is not None:
            # The world's road stands on an earth bank (road_mesh.section): cast, the low sun
            # laid the tarmac's shadow down the bank's far side as a dark stripe.
            actor.static_mesh_component.set_editor_property("cast_shadow", False)
        count += 1
        if INNER_SOUND and count % 6 == 0:
            yield 3
    if crossings:
        crossings.place(lib, SRC)
    log(f"roads: {count} pieces")


def _listed(name):
    """Whether the source's `name` (rails.json, props.json) lists anything."""
    path = f"{SRC}/{name}"
    if not os.path.exists(path):
        return False
    with open(path) as f:
        return bool(json.load(f))


def dressing_materials():
    """The rails' and props' materials, built before the level loads, and only when the source has
    any: compiled with the world open, the third of them crashed the Vulkan RHI (a descriptor
    assert) every time on 11 Nov. Returns (timber, posts, logs), None where unused."""
    fence, stacks = _listed("rails.json"), _listed("props.json")
    timber = rail_material() if fence or stacks else None
    return timber, post_material() if fence else None, log_material() if stacks else None


def _has_paths():
    """Whether the source has dirt-path pieces (the world's remote stretches)."""
    return any(n.startswith("road_path_") and n.endswith(".gltf") for n in os.listdir(SRC))


def road_points():
    """The road's centreline every 5 m, in cm, for distances to it."""
    with open(f"{SRC}/routes.json") as f:
        ride = json.load(f)["island"]
    half = ride[: len(ride) // 2 + 1]
    return [(x * 100, y * 100) for x, y, _z in half[::5]]


def sea_level():
    """info.json's sea_cm: set for a biome with a sea (the climb preset's SHAPES), else None."""
    with open(f"{SRC}/info.json") as f:
        return json.load(f).get("sea_cm")


def sea_material():
    """Deep Atlantic-to-turquoise coastal water under drifting wind waves, with animated
    breaking shoreline surf foam driven by SRC/shore_dist.png (when present)."""
    if sea_level() is None:
        return None
    # An OWN source's water is its own copy: the shared one foams along L_World's shore map.
    folder = f"{OWN or FOLDER}/Sea"
    saved = _saved(f"{folder}/M_ClimbSea")
    if saved is not None and not INNER_SOUND:
        return saved
    # Inner Sound's own copy is rebuilt each time, in place: its shore map follows the terrain.
    g = lib.Graph("M_ClimbSea", folder, in_place=INNER_SOUND)
    tex = lib.texture(
        "T_SeaWaves_N", "normal", source=f"{lib.TEXTURES}/T_SeaWaves_N.png", folder=folder
    )
    time = g.node(unreal.MaterialExpressionTime)
    # (tile cm, drift in tiles a second along x and y, weight): a broad swell, the main chop and
    # a fine ripple, each a little off the others' heading so their patterns never lock.
    layers = (
        (7300.0, (0.004, 0.0015), 0.6),
        (1800.0, (0.06, 0.02), 1.0),
        (470.0, (0.07, 0.045), 0.55),
    )
    slopes = None
    for i, (tile, drift, weight) in enumerate(layers):
        speed = g.node(unreal.MaterialExpressionConstant2Vector, r=drift[0], g=drift[1])
        uv = g.add(g.world_uv(tile, (0.37 * i, 0.61 * i)), g.mul(time, speed))
        xy = g.mul(g.mask(g.sample(tex, uv, "normal"), "rg"), weight)
        slopes = xy if slopes is None else g.add(slopes, xy)
    slopes = g.mul(slopes, g.param("Sea waves", 1.0))
    wp = g.node(unreal.MaterialExpressionWorldPosition)
    camera = g.node(unreal.MaterialExpressionCameraPositionWS)
    far = g.op(unreal.MaterialExpressionDistance, wp, camera)
    # Full chop to 150 m, a fifth of it by 1.2 km: far off the sea reads as sky, not texture.
    calm = g.lerp(g.const(1.0), g.const(0.2), g.saturate(g.mul(g.add(far, -15000.0), 1.0 / 105000)))
    slopes = g.mul(slopes, calm)
    # Low and Medium have no Lumen reflections: the near-mirror sea reflects the sky light's
    # cubemap and half-res SSR through every wave, as hard white stripes (Low) or glitter (Medium;
    # the user's QA, 4 Dec: "water looks poor on lower quality", out/qa/zc1_water). There the waves
    # are calmer and the surface a little rougher, so the sky spreads into a sheen. Material quality
    # follows the shading tier: Low is 0, Medium 2, High and Epic 1.
    slopes = g.mul(slopes, _by_quality(g, 1.0, low=0.3, medium=0.4))
    normal = g.link(
        g.op(unreal.MaterialExpressionAppendVector, slopes, g.const(1.0)),
        g.node(unreal.MaterialExpressionNormalize),
    )
    swell = g.world_noise(0.0015, 0.0, 1.0, 3)
    deep_col = g.lerp(g.const((0.006, 0.020, 0.040)), g.const((0.011, 0.036, 0.058)), swell)
    colour = deep_col
    rough = g.lerp(g.const(0.04), g.const(0.11), swell)

    shore_png = f"{SRC}/shore_dist.png"
    if os.path.exists(shore_png):
        shore_tex = next(
            a for a in lib.import_file(shore_png, folder) if isinstance(a, unreal.Texture)
        )
        shore_tex.set_editor_property("srgb", False)
        shore_tex.set_editor_property(
            "compression_settings", unreal.TextureCompressionSettings.TC_MASKS
        )
        shore_tex.set_editor_property("never_stream", True)
        assets.save_loaded_asset(shore_tex, False)
        with open(f"{SRC}/info.json") as f:
            info = json.load(f)
        spacing, half = info["spacing"], (info["size"] - 1) / 2
        texel = (half + 0.5) / 4096.0
        shift = g.node(unreal.MaterialExpressionConstant2Vector, r=texel, g=texel)
        size = g.const(float(spacing * 4096.0))
        uv_shore = g.add(g.op(unreal.MaterialExpressionDivide, g.mask(wp, "rg"), size), shift)
        sh = g.sample(shore_tex, uv_shore, "masks")
        sh.set_editor_property(
            "sampler_source", unreal.SamplerSourceMode.SSM_CLAMP_WORLD_GROUP_SETTINGS
        )
        # R = distance offshore (0..45 m -> 0..1), G = depth (0..6 m -> 0..1)
        shore_d = g.mask(sh, "r")
        depth = g.mask(sh, "g")
        # Shallow turquoise near beaches/coves transitioning smoothly to deep Atlantic blue
        # Turquoise only in the first metre or so: the lake off the sea wall is 1-2 m deep in
        # shore_dist (G about 0.2), and at depth x 1.4 read cyan for hundreds of metres (v203
        # feat_harbour, Gemini). The shallows a little less saturated, too. Blue over green:
        # at G = B the Greenwood shore's broad shallows read green-teal (the user, 1 Dec; the
        # v214 sea there sampled G/B 0.87). Now G/B 0.68, the deep sea's own lean.
        # Cooler steel-blue Lake Michigan / Pacific shallows (less cyan/turquoise)
        shallow_col = g.const((0.016, 0.052, 0.082))
        colour = g.lerp(shallow_col, deep_col, g.saturate(g.mul(depth, 5.0)))
        # Calm rolling white breaking surf hugging the shoreline (MaterialExpressionSine has
        # period=1.0, so keep time & spatial frequency low to avoid strobe/TSR flashing).
        foam_noise = g.world_noise(0.008, 0.0, 1.0, 3)
        fine_noise = g.world_noise(0.035, 0.0, 1.0, 2)
        wave_phase = g.add(g.mul(shore_d, 3.5), g.mul(time, -0.14))
        wave_crest = g.saturate(
            g.add(g.mul(g.link(wave_phase, g.node(unreal.MaterialExpressionSine)), 0.5), 0.5)
        )
        # Direct shoreline edge band + gentle rolling surf lines broken by organic foam noise
        edge_band = g.saturate(g.mul(g.add(g.const(0.18), g.mul(shore_d, -1.0)), 6.0))
        surf_band = g.mul(
            g.saturate(g.mul(g.add(g.const(0.36), g.mul(shore_d, -1.0)), 3.4)),
            g.mul(wave_crest, wave_crest),
        )
        foam_raw = g.op(unreal.MaterialExpressionMax, edge_band, g.mul(surf_band, 0.78))
        foam = g.saturate(
            g.mul(
                g.add(
                    g.mul(foam_raw, g.add(g.mul(foam_noise, 0.7), 0.45)), g.mul(fine_noise, -0.25)
                ),
                1.55,
            )
        )
        foam = _harbour_foam(g, wp, folder, foam, foam_noise, fine_noise)
        foam_col = g.const((0.78, 0.82, 0.85))
        colour = g.lerp(colour, foam_col, foam)
        rough = g.lerp(rough, g.const(0.78), foam)

    rough = g.add(rough, _by_quality(g, 0.0, low=0.14, medium=0.12))
    g.output(colour, normal=normal, rough=rough, specular=0.5)
    if OWN:  # its lakes are feature meshes, placed as instances
        g.material.set_editor_property("used_with_instanced_static_meshes", True)
    return g.finish()


def _harbour_foam(g, wp, folder, foam, foam_noise, fine_noise):
    """`foam` with the lakefront's replaced by a thin, broken line at the water's edge, from
    SRC/harbour_foam.png (harbour_foam.py; when present). shore_dist's foam, 8-16 m wide on a
    7 m grid, filled the channel between the steps and the islets."""
    png = f"{SRC}/harbour_foam.png"
    if not os.path.exists(png):
        return foam
    tex = next(a for a in lib.import_file(png, folder) if isinstance(a, unreal.Texture))
    tex.set_editor_property("srgb", False)
    tex.set_editor_property("compression_settings", unreal.TextureCompressionSettings.TC_MASKS)
    tex.set_editor_property("never_stream", True)
    assets.save_loaded_asset(tex, False)
    with open(f"{SRC}/harbour_foam.json") as f:
        meta = json.load(f)
    origin = g.node(
        unreal.MaterialExpressionConstant2Vector,
        r=meta["origin_m"][0] * 100,
        g=meta["origin_m"][1] * 100,
    )
    uv = g.op(
        unreal.MaterialExpressionDivide,
        g.op(unreal.MaterialExpressionSubtract, g.mask(wp, "rg"), origin),
        g.const(meta["side_m"] * 100),
    )
    sample = g.sample(tex, uv, "masks")
    # Clamped: past the map's edge its weight (G) is 0.
    sample.set_editor_property(
        "sampler_source", unreal.SamplerSourceMode.SSM_CLAMP_WORLD_GROUP_SETTINGS
    )
    metres = g.add(g.mul(g.mask(sample, "r"), meta["far_m"] - meta["near_m"]), meta["near_m"])
    # The line reaches 0-3 m out in a channel and a little further into open water, wandering
    # every 5 m, and breaks into patches every 9 m or so.
    wander = g.world_noise(0.002, -1.5, 1.5, 2)
    width = g.add(g.add(g.mul(g.mask(sample, "b"), 2.5), 1.5), wander)
    line = g.saturate(g.mul(g.add(width, g.mul(metres, -1.0)), 1.0 / 1.5))
    patches = g.saturate(g.add(g.world_noise(0.0011, -0.8, 1.6, 2), 0.3))
    # Lace, not a solid shape: the two noises open holes in it and it stays part see-through.
    lace = g.saturate(g.add(g.add(g.mul(foam_noise, 0.7), g.mul(fine_noise, 1.3)), -0.55))
    thin = g.mul(g.mul(g.mul(line, patches), lace), 0.85)
    return g.lerp(foam, thin, g.mask(sample, "g"))


def _by_quality(g, high, low, medium):
    """A constant that differs by material quality level (High and Epic take `high`)."""
    switch = g.node(unreal.MaterialExpressionQualitySwitch)
    g.link(g.const(high), switch, "Default")
    g.link(g.const(low), switch, "Low")
    g.link(g.const(medium), switch, "Medium")
    return switch


def far_files():
    return sorted(n for n in os.listdir(SRC) if n.startswith("far_") and n.endswith(".gltf"))


def far_material():
    """The far horizon's ground: the plan's colours from its vertices. None without a
    horizon (only a window of the world plan has one)."""
    if not far_files():
        return None
    g = lib.Graph("M_ClimbFar", f"{FOLDER}/Far")
    vertex = g.node(unreal.MaterialExpressionVertexColor)
    # Alpha is roughness: matte land, a glossy sea that mirrors the sky as the near sea does.
    rough = g.link(vertex, g.node(unreal.MaterialExpressionMultiply, const_b=1.0), "A", "A")
    g.output(g.mask(vertex, "rgb"), rough=rough, specular=0.4)
    return g.finish(two_sided=True)


def far(material):
    """The world plan around the window (the climb plan's far_horizon), as Nanite meshes."""
    count = 0
    for name in far_files():
        task = unreal.AssetImportTask()
        task.filename = f"{SRC}/{name}"
        task.destination_path = f"{FOLDER}/Far"
        task.destination_name = f"SM_{name[:-5]}"
        task.replace_existing = True
        task.automated = True
        task.save = False
        lib.tools.import_asset_tasks([task])
        mesh = next(
            a
            for a in map(unreal.load_asset, task.get_editor_property("imported_object_paths"))
            if isinstance(a, unreal.StaticMesh)
        )
        nanite = mesh.get_editor_property("nanite_settings")
        nanite.set_editor_property("enabled", True)
        mesh.set_editor_property("nanite_settings", nanite)
        assets.save_loaded_asset(mesh, False)
        actor = lib.mesh_actor(mesh, label=name[:-5], folder="Far", materials={0: material})
        actor.set_editor_property("is_spatially_loaded", False)
        count += 1
    log(f"far horizon: {count} pieces")


def sea(material):
    """A plane of water at the sea's level, over the whole map."""
    level = sea_level()
    if level is None:
        return
    with open(f"{SRC}/info.json") as f:
        info = json.load(f)
    ox, oy, extent = _landscape_origin(info)
    # The engine plane is 1 m: 4 km of water, or the map and a margin round it.
    metres = max(4000.0, info["size"] * info["spacing"] / 100 * 1.3)
    thick = 1
    if INNER_SOUND:
        # The Crown's summit sees past that edge (5.6 degrees down) into the empty atmosphere. At
        # 65 km the edge lies above the planet's own horizon from every height on the map.
        metres = 130000.0
        # The GPU packs the three scales on one exponent: beside 130000 a 1 rounds to 0, and the
        # sea's normals break into grain and dark blocks.
        thick = metres
    actor = lib.mesh_actor(
        unreal.load_asset("/Engine/BasicShapes/Plane"),
        (ox + extent, oy + extent, level),
        scale=(metres, metres, thick),
        label="Sea",
        folder="Sea",
    )
    actor.static_mesh_component.set_material(0, material)
    actor.set_editor_property("is_spatially_loaded", False)
    log(f"sea at {level / 100:.0f} m")


def trees():
    with open(f"{SRC}/trees.json") as f:
        stems = json.load(f)
    if not stems:
        log("trees: none")
        return
    variants = tree_variants()
    if any(isinstance(g[0], unreal.SkeletalMesh) for v in variants.values() for g, *_ in v):
        # The plugin's materials read wind and tree data from this actor; without it the trees
        # fall back to proxy cards.
        bp = unreal.load_asset(
            "/ProceduralVegetationEditor/SampleAssets/Materials/GlobalFoliageActor/"
            "BP_GlobalFoliageActor_UE5"
        )
        lib.spawn(bp.generated_class(), label="Global Foliage")
    centre = road_points()
    instances = lib.Instances("Trees")
    snow_inst = lib.Instances("Trees/Snow")
    placed = {}
    # The hamlets' and the tower's ground (features.json "clear", m) kept clear of trees.
    clear = [(x * 100, y * 100, r * 100) for x, y, r in (_features() or {}).get("clear", [])]
    landmarks = sibling("world_landmarks") if LEVEL == "/Game/World/L_World" else None
    for kind, x, y, z, yaw, scale in stems:
        if landmarks and landmarks.obscures("Trees", x, y):
            continue
        if any(math.hypot(x - cx, y - cy) < r for cx, cy, r in clear):
            placed["cleared"] = placed.get("cleared", 0) + 1
            continue
        picked = pick_tree(variants, kind, x, y)
        if picked is None:
            continue
        group, fit, base, foot = picked
        size = scale * fit
        mesh = group[0]
        if isinstance(mesh, unreal.SkeletalMesh):
            if min(math.hypot(x - cx, y - cy) for cx, cy in centre) > NEAR:
                continue
            actor = lib.spawn(unreal.SkeletalMeshActor, (x, y, z), (0, yaw, 0), folder="Trees")
            actor.skeletal_mesh_component.set_skeletal_mesh_asset(mesh)
            actor.set_actor_scale3d(unreal.Vector(size, size, size))
        else:
            where = at_foot(x, y, z, yaw, size, foot, base)
            target = snow_inst if kind.endswith("_snow") else instances
            for part in group:
                target.add(part, where, yaw, size)
        placed[kind] = placed.get(kind, 0) + 1
    instances.commit(cull=TREE_CULL, wpo=TREE_WIND_TO)
    snow_inst.commit(cull=TREE_CULL, materials=_snow_tree_materials(snow_inst), wpo=TREE_WIND_TO)
    log(f"trees: {placed}")
    far_trees(variants)


def _snow_tree_materials(inst):
    """Maps each mesh path in `inst` to {slot: MI_<kind>_<part>_snow} when the snow child MI
    exists (created by import_trees.py OC_STAGE=wind)."""
    out = {}
    for path, (mesh, _transforms) in inst.pending.items():
        ov = {}
        for i, sm in enumerate(mesh.get_editor_property("static_materials")):
            mi = sm.get_editor_property("material_interface")
            if mi is None:
                continue
            snow_path = f"{mi.get_path_name().split('.')[0]}_snow"
            if unreal.EditorAssetLibrary.does_asset_exist(snow_path):
                ov[i] = unreal.load_asset(snow_path)
        if ov:
            out[path] = ov
    return out


def far_trees(variants):
    """The world's far forest, past the ring's woods (trees_far.json): instanced, casting no
    shadow (only seen from a distance; the shadow maps would pay for every one), to 8 km."""
    path = f"{SRC}/trees_far.json"
    if not os.path.exists(path):
        return
    with open(path) as f:
        stems = json.load(f)
    instances = lib.Instances("Trees/Far")
    snow_inst = lib.Instances("Trees/FarSnow")
    for kind, x, y, z, yaw, scale in stems:
        picked = pick_tree(variants, kind, x, y)
        if picked is not None and isinstance(picked[0][0], unreal.StaticMesh):
            group, fit, base, foot = picked
            where = at_foot(x, y, z, yaw, scale * fit, foot, base)
            target = snow_inst if kind.endswith("_snow") else instances
            for part in group:
                target.add(part, where, yaw, scale * fit)
    instances.commit(cull=FAR_CULL, shadows=False, wpo=False)
    snow_inst.commit(
        cull=FAR_CULL, shadows=False, materials=_snow_tree_materials(snow_inst), wpo=False
    )


def _noise_at(g, position, scale, low, high, levels=3):
    noise = g.node(
        unreal.MaterialExpressionNoise,
        scale=scale,
        quality=2,
        levels=levels,
        output_min=low,
        output_max=high,
    )
    g.link(position, noise, "World Position")
    return noise


def _weathered(g, colour, grain_space):
    """Old outdoor wood over `colour`: silvered in patches, lichen spots, moss on what faces up."""
    colour = g.mul(colour, _noise_at(g, grain_space, 0.1, 0.7, 1.15))
    silver = g.saturate(g.world_noise(0.004, -0.6, 1.4, 3))
    # Silvering and lichen only a shade off the timber: at 0.15 and 0.26 grey they speckled the
    # fence and the bench pale (QA, v13).
    colour = g.lerp(colour, g.const((0.1, 0.095, 0.09)), g.mul(silver, 0.5))
    lichen = g.saturate(g.mul(g.add(g.world_noise(0.15, 0.0, 1.0, 2), -0.8), 8.0))
    colour = g.lerp(colour, g.const((0.13, 0.14, 0.1)), g.mul(lichen, 0.4))
    up = g.mask(g.node(unreal.MaterialExpressionVertexNormalWS), "b")
    moss = g.mul(
        g.saturate(g.mul(g.add(up, -0.55), 4.0)),
        g.saturate(g.world_noise(0.012, -1.0, 2.0, 3)),
    )
    return g.lerp(colour, g.const((0.04, 0.065, 0.02)), moss), moss


def timber_material(name, stretch):
    """Weathered timber for the fence and the bench: grey-brown with grain along the local axis
    that `stretch` shortens, damp and darker near the ground."""
    saved = _saved(f"{FOLDER}/Rail/{name}")
    if saved is not None and saved.get_editor_property("used_with_instanced_static_meshes"):
        return saved
    g = lib.Graph(name, f"{FOLDER}/Rail")
    local = g.node(unreal.MaterialExpressionLocalPosition)
    grain_space = g.mul(local, g.const(stretch))
    colour, moss = _weathered(g, g.param("timber", (0.075, 0.062, 0.05)), grain_space)
    # The foot of a post: the instance's origin is 40 cm above the ground.
    world_z = g.mask(g.node(unreal.MaterialExpressionWorldPosition), "b")
    origin_z = g.mask(g.node(unreal.MaterialExpressionObjectPositionWS), "b")
    rel = g.add(world_z, g.mul(origin_z, -1.0))
    damp = g.saturate(g.mul(g.add(rel, 20.0), -1 / 20))
    colour = g.lerp(colour, g.mul(colour, g.const((0.5, 0.52, 0.45))), damp)
    rough = g.lerp(g.const(0.88), g.const(0.95), moss)
    g.output(colour, rough=rough, specular=0.3, metallic=0.0)
    # rails() draws the fence as instances: without this the game shows the default material.
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    return g.finish()


def rail_material():
    """The fence's rails: grain along their length (local X)."""
    return timber_material("M_FenceRail", (0.5, 1.0, 1.0))


def post_material():
    """The fence's round posts: grain up their length (the cylinder's local Z)."""
    return timber_material("M_FencePost", (1.0, 1.0, 0.5))


def log_material():
    """Cut logs in a stack: dark bark down the length (the cylinder's local Z), pale greyed cut
    ends with rings."""
    saved = _saved(f"{FOLDER}/Props/M_StackedLog")
    if saved is not None:
        return saved
    g = lib.Graph("M_StackedLog", f"{FOLDER}/Props")
    local = g.node(unreal.MaterialExpressionLocalPosition)
    bark = g.mul(
        g.const((0.055, 0.042, 0.032)),
        _noise_at(g, g.mul(local, g.const((1.0, 1.0, 0.15))), 0.25, 0.55, 1.3),
    )
    bark, _moss = _weathered(g, bark, g.mul(local, g.const((1.0, 1.0, 0.3))))
    to_local = g.node(
        unreal.MaterialExpressionTransform,
        transform_source_type=unreal.MaterialVectorCoordTransformSource.TRANSFORMSOURCE_WORLD,
        transform_type=unreal.MaterialVectorCoordTransform.TRANSFORM_LOCAL,
    )
    g.link(g.node(unreal.MaterialExpressionVertexNormalWS), to_local)
    along = g.link(g.mask(to_local, "b"), g.node(unreal.MaterialExpressionAbs))
    cap = g.saturate(g.mul(g.add(along, -0.8), 10.0))
    radius = g.link(g.mask(local, "rg"), g.node(unreal.MaterialExpressionLength))
    rings = g.link(g.mul(radius, 0.9), g.node(unreal.MaterialExpressionSine))
    end = g.mul(g.const((0.34, 0.27, 0.19)), g.add(g.mul(rings, 0.08), 0.92))
    end = g.mul(end, g.world_noise(0.05, 0.75, 1.1, 2))
    g.output(g.lerp(bark, end, cap), rough=0.9, metallic=0.0)
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    return g.finish()


# The island's asphalt read washed-out grey on the climb (0.4 still pale, v13). v34: 0.3 read
# pale beige under the high sun.
ROAD_DARKEN = 0.19
# The scan's bright aggregate read as a regular white speckle (QA, v12): clamped before darkening.
ROAD_SPECK_CLAMP = 0.3
# The edge's soil_mud, darkened and browned to the ground's damp litter.
ROAD_EDGE_SOIL = (0.36, 0.3, 0.24)  # v25: its pebbles read as pale orange ovals
# The soil fringe: how far in from the tarmac's edge it reaches (m) and its share of the colour.
# 0.5 m at 0.85 read as a brown dirt band down every rural road (30 Nov review).
ROAD_EDGE_REACH, ROAD_EDGE_SHARE = 0.2, 0.45
# The gravel shoulder on the road's bank skirt, past the tarmac: its width (m), its share of the
# colour and the gravel's tint. 0 m kept the skirt in the ground's colour, the bare green strip;
# 0.6 m turned it to a gravel edge the grass hangs over, and 1.2 m looked the same (sw06/sw12,
# 30 Nov). The sw06 tint (0.55, 0.52, 0.48) read sandy orange: greyer, untested yet.
SHOULDER_WIDTH, SHOULDER_SHARE = 0.38, 1.0
SHOULDER_GRAVEL = (0.20, 0.17, 0.14)
# Where the ground is snow (Frostholm), the shoulder is broken snow and dirty melt instead of a
# ruled gravel strip: snow drifts over it in patches from the snowfield, using the ground Snow
# layer's scan, tile (oc_climb.TILE_CM) and height shade (biomes world FLAT) so it meets the snow.
SNOW_SHOULDER_TILE = 520.0
SNOW_SHOULDER_LOW, SNOW_SHOULDER_HIGH = (0.70, 0.77, 0.89), (0.98, 1.0, 1.04)
SNOW_SHOULDER_SCAN = ("mountain", "snow_pile_xgxhcjxqx")
LEAF_THRESHOLD = 0.88  # leaf noise above this is a leaf; 0.8 scattered litter along every edge
# Edge lines fade out with wear from about this minus 0.25: 0.55 kept them off every rural road.
EDGE_LINE_WEAR = 1.05
# Old country tarmac is warm grey-brown, not the scan's blue-grey (QA, v11).
# v25: (1.15, 1, 0.72) still read pink-grey (r/g 1.13 in v24). v34: less yellow for daylight.
ROAD_WARM = (1.03, 1.0, 0.86)
# The world's centre line: old white paint, a little dirty.
LINE_WHITE = (0.62, 0.61, 0.57)
# A kept road's paint, fresh: whiter, not the scan's pure white (0.8 linear is still bright).
LINE_FRESH = (0.72, 0.72, 0.7)
# The road material's default half width, m: the climb's bike path (the climb plan's ROAD_HALF).
ROAD_HALF = 1.5


def _wet_road(g, colour, rough, normal=None, wet_rough=0.12):
    """The road under rain: darker and glossy as MPC_Ride's "Wet" rises, with flat mirror
    puddles and animated raindrop ripples when MPC_Ride's "Rain" > 0."""
    path = "/Game/Coast/Materials/MPC_Ride"
    if not unreal.EditorAssetLibrary.does_asset_exist(path):
        return (colour, rough, normal) if normal is not None else (colour, rough)
    mpc = unreal.load_asset(path)
    wet = g.node(
        unreal.MaterialExpressionCollectionParameter,
        collection=mpc,
        parameter_name="Wet",
    )
    rain = g.node(
        unreal.MaterialExpressionCollectionParameter,
        collection=mpc,
        parameter_name="Rain",
    )
    colour = g.mul(colour, g.lerp(g.const(1.0), g.const(0.55), wet))
    rough = g.lerp(rough, g.const(min(wet_rough, 0.09)), g.mul(wet, 0.85))
    # Lower puddle threshold (-0.47 vs -0.56) so ~25-30% of wet asphalt pools into mirror puddles
    # that reflect street lamps, trees and sky with animated raindrop ripples.
    pool = g.saturate(g.mul(g.add(g.world_noise(0.004, 0.0, 1.0, 3), -0.47), 6.0))
    pool = g.mul(pool, wet)
    rough = g.lerp(rough, g.const(0.02), pool)
    colour = g.mul(colour, g.lerp(g.const(1.0), g.const(0.78), pool))
    if normal is not None:
        # Standing water flattens coarse asphalt bumps into mirror-like puddles, with subtle
        # animated raindrop ripples when rain is actively falling.
        flat = g.lerp(normal, g.const((0.0, 0.0, 1.0)), g.mul(pool, 0.88))
        t = g.node(unreal.MaterialExpressionTime)
        wpos = g.node(unreal.MaterialExpressionWorldPosition)
        r_a = g.link(
            g.add(g.mul(_noise_at(g, wpos, 0.14, 0.0, 6.28, 2), 1.0), g.mul(t, 7.5)),
            g.node(unreal.MaterialExpressionSine, period=6.28318),
        )
        r_b = g.link(
            g.add(g.mul(_noise_at(g, wpos, 0.21, 0.0, 6.28, 2), 1.0), g.mul(t, -6.2)),
            g.node(unreal.MaterialExpressionSine, period=6.28318),
        )
        rip_amp = g.mul(g.mul(pool, rain), 0.14)
        ripple = g.op(
            unreal.MaterialExpressionAppendVector,
            g.op(unreal.MaterialExpressionAppendVector, g.mul(r_a, rip_amp), g.mul(r_b, rip_amp)),
            g.const(0.0),
        )
        normal = g.add(flat, ripple)
        return colour, rough, normal
    return colour, rough


def beach_finish(g, across, colour, rough, normal):
    """Feather windblown sand over paint first at the edges, last in the wheel lines."""
    import beach

    y = g.mul(g.mask(g.node(unreal.MaterialExpressionWorldPosition), "g"), 0.01)
    run = g.op(unreal.MaterialExpressionMin, g.add(y, -beach.START), g.add(g.mul(y, -1), beach.END))
    wind = g.world_noise(0.009, -0.32, 0.32, 3)
    edge = g.saturate(g.add(across, -0.8))
    cover = g.saturate(g.add(g.mul(run, 1 / beach.FADE), g.add(wind, g.mul(edge, 0.38))))
    cover = g.saturate(g.add(g.mul(cover, 1.8), -0.4))
    # A pair of compacted lines wanders with the shore. Suppress the ripple relief here.
    track = g.add(g.add(across, -0.74), g.world_noise(0.001, -0.06, 0.06, 2))
    track = g.saturate(g.add(g.mul(g.link(track, g.node(unreal.MaterialExpressionAbs)), -11), 1))
    uv = g.world_uv(island.tile_cm("coast", "rippled_sand"))
    sand = g.mask(g.sample(island.ms_texture("coast", "rippled_sand", "D"), uv), "rgb")
    relief = g.mask(g.sample(island.ms_texture("coast", "rippled_sand", "N"), uv, "normal"), "rgb")
    # Broken shell grit and compressed footprints interrupt the smooth wind ripples.
    grit_uv = g.world_uv(145, (0.31, 0.67))
    grit = g.mask(g.sample(island.ms_texture("coast", "trampled_beach_sand", "D"), grit_uv), "rgb")
    grit_n = g.mask(
        g.sample(island.ms_texture("coast", "trampled_beach_sand", "N"), grit_uv, "normal"), "rgb"
    )
    grain = g.world_noise(0.18, 0.65, 1.28, 2)
    sand = g.mul(g.lerp(sand, grit, g.world_noise(0.006, 0.26, 0.65, 2)), grain)
    shade = g.add(g.add(g.mul(track, -0.13), g.mul(edge, 0.12)), 0.8)
    sand = g.mul(g.mul(sand, shade), g.world_noise(0.003, 0.83, 1.08, 2))
    relief = g.lerp(grit_n, relief, g.add(g.mul(edge, 0.48), 0.29))
    relief = g.lerp(relief, g.const((0, 0, 1)), g.mul(track, 0.69))
    return (
        g.lerp(colour, sand, cover),
        g.lerp(rough, g.add(g.mul(track, -0.17), 0.92), cover),
        g.lerp(normal, relief, cover),
    )


def beach_assets():
    """Build before opening L_World. Used both by road dressing and the in-place patch."""
    import beach

    with open(f"{SRC}/routes.json") as f:
        line = beach.strand(json.load(f)["network"])
    with open(f"{SRC}/info.json") as f:
        banks, tufts = beach.banks(line, json.load(f)["road_half"])
    folder = sibling("scratch").scratch_path("beach")
    os.makedirs(folder, exist_ok=True)
    path = os.path.join(folder, "strand.gltf")
    banks.write(path)
    bank = next(
        a for a in lib.import_file(path, "/Game/World/Beach") if isinstance(a, unreal.StaticMesh)
    )
    assets.save_loaded_asset(bank, False)
    yield
    parent = road_material(beach=True)
    # A patch keeps the existing instance so other loaded actors never lose their override.
    mi = f"{GROUND}/MI_BeachRoad"
    surface = (
        unreal.load_asset(mi)
        if STAGE == "beach" and assets.does_asset_exist(mi)
        else road_instance(parent, "MI_BeachRoad")
    )
    yield
    return bank, tufts, surface, line


def dress_beach(bank, tufts, surface, line):
    hits = 0
    for actor in actors.get_all_level_actors():
        if str(actor.get_folder_path()) == "Road/Beach":
            actors.destroy_actor(actor)
        elif actor.get_actor_label().startswith("road_asphalt_"):
            centre, radius = actor.get_actor_bounds(False)
            # A high road inland overlaps the XY box, but not the surveyed line.
            on_strand = any(
                abs(centre.x - x * 100) <= radius.x
                and abs(centre.y - y * 100) <= radius.y
                and abs(centre.z - z * 100) <= radius.z + 10
                for x, y, z in line
            )
            component = actor.static_mesh_component
            if on_strand:
                actor.modify()
                component.set_material(0, surface)
                hits += 1
            elif component.get_material(0) == surface:
                actor.modify()
                component.set_material(0, unreal.load_asset(f"{GROUND}/{ROAD_INSTANCE}"))
    if not hits:
        raise RuntimeError("no asphalt beneath West Lakefront beach")
    drift = lib.mesh_actor(bank, label="Strand", folder="Road/Beach", materials={0: surface})
    drift.set_actor_enable_collision(False)
    grass = lib.Instances("Road/Beach")
    variants = [
        unreal.load_asset(f"/Game/Megascans/coast/marram_grass/SM_marram_grass_Var{v}")
        for v in "ABCDEFGH"
    ]
    for where, index, yaw, scale in tufts:
        grass.add(variants[index], where, yaw, scale)
    grass.commit()
    log(f"beach: {hits} road pieces, {len(tufts)} marram tufts")


def road_material(beach=False):
    """The island's Megascans asphalt, world-mapped, darkened for the bike path."""
    saved = _saved(f"{FOLDER}/Road/M_ClimbRoad")
    if saved is not None:
        return saved
    g = lib.Graph("M_BeachRoad" if beach else "M_ClimbRoad", f"{FOLDER}/Road", in_place=beach)
    tile = island.tile_cm("urban", "asphalt_road")
    d, n, m = (island.ms_texture("urban", "asphalt_road", k) for k in ("D", "N", "M"))
    uv = g.world_uv(tile)
    masks = g.sample(m, uv, "masks")
    colour = g.mask(g.sample(d, uv), "rgb")
    colour = g.op(unreal.MaterialExpressionMin, colour, g.param("speck clamp", ROAD_SPECK_CLAMP))
    normal = g.mask(g.sample(n, uv, "normal"), "rgb")
    rough = g.op(unreal.MaterialExpressionMax, g.mask(masks, "g"), g.const(0.7))
    # Upkeep (road_mesh's vertex colour, make_world_level.road_wear): R = wear (0 kept, 1 old),
    # G = no_edge (breaks the solid edge line at junction openings), B = no_line (stops branch
    # centreline & edge markings cleanly before entering the main road).
    vcol = g.node(unreal.MaterialExpressionVertexColor)
    wear = g.mask(vcol, "r")
    no_edge = g.mask(vcol, "g")
    no_line = g.mask(vcol, "b")
    some = g.lerp(g.const(0.25), g.const(1.0), wear)
    # Wear: stretches of cracked old tarmac, darker patched repairs, soil and litter washed onto
    # the edges, and fallen leaves, most of them near the edges.
    ctile = island.tile_cm("shared", "cracked_asphalt")
    cd, cn = (island.ms_texture("shared", "cracked_asphalt", k) for k in ("D", "N"))
    cuv = g.world_uv(ctile, (0.21, 0.47))
    # Partly cracked, in patches a few metres across with soft edges: a hard mask at 8 m drew big
    # dark ellipses on the path.
    cracked = g.mul(g.saturate(g.mul(g.add(g.world_noise(0.004, -1.0, 2.0, 3), -0.4), 1.5)), 0.55)
    cracked = g.mul(cracked, wear)
    colour = g.lerp(colour, g.mul(g.mask(g.sample(cd, cuv), "rgb"), 0.9), cracked)
    normal = g.lerp(normal, g.mask(g.sample(cn, cuv, "normal"), "rgb"), cracked)
    # Repairs are hard-edged blocks a metre or two across, not soft blots: noise sampled on a
    # 1.6 m grid of world cells, so each cell is either patched or not.
    world = g.node(unreal.MaterialExpressionWorldPosition)
    cell = g.mul(g.link(g.mul(world, 1 / 160), g.node(unreal.MaterialExpressionFloor)), 160.0)
    noise = g.node(
        unreal.MaterialExpressionNoise,
        scale=0.004,
        quality=2,
        levels=1,
        output_min=0.0,
        output_max=1.0,
    )
    g.link(cell, noise, "World Position")
    # On v15's darker tarmac a 0.72 repair read as a black block (QA): rarer, and only a shade off.
    patch = g.mul(g.saturate(g.mul(g.add(noise, -0.86), 40.0)), g.saturate(g.mul(wear, 1.5)))
    colour = g.lerp(colour, g.mul(colour, 0.85), patch)
    # v21: wider, as QA read the tarmac as uniform grey: lighter worn and darker damp stretches.
    colour = g.mul(colour, g.lerp(g.const(1.0), g.world_noise(0.001, 0.85, 1.12, 3), some))
    colour = g.mul(colour, g.world_noise(0.0003, 0.9, 1.08, 2))
    # v25: riders wear the middle of a bike path smooth and a shade darker, in a band that wanders
    # a little; QA read the tarmac as one flat grey.
    wander = g.world_noise(0.003, -0.12, 0.12, 2)
    centre = g.link(
        g.mask(g.node(unreal.MaterialExpressionTextureCoordinate), "r"),
        g.node(unreal.MaterialExpressionAbs),
    )
    worn = g.saturate(g.mul(g.add(g.add(centre, wander), -0.45), -3.0))
    worn = g.mul(g.mul(worn, g.world_noise(0.002, 0.5, 1.0, 2)), wear)
    colour = g.lerp(colour, g.mul(colour, 0.82), worn)
    # 0.55 drew a wet, sky-bright stripe down the middle (v25): worn smooth, not polished.
    rough = g.lerp(rough, g.param("worn rough", 0.82), worn)
    # New tarmac is blacker than old, greyed by sun and traffic.
    colour = g.mul(colour, g.lerp(g.param("fresh", 1.0), g.const(1.0), wear))
    colour = g.mul(colour, g.param("darken", ROAD_DARKEN))
    colour = g.mul(colour, g.param("warm", ROAD_WARM))
    across = g.link(
        g.mask(g.node(unreal.MaterialExpressionTextureCoordinate), "r"),
        g.node(unreal.MaterialExpressionAbs),
    )
    # The edge frays: soil and gravel reach 20-60 cm in, raggedly, so the tarmac has no clean line.
    ragged = g.add(g.world_noise(0.02, -0.3, 0.3, 2), g.world_noise(0.15, -0.15, 0.15, 2))
    # Narrower than v13's (offset 0.95, x2.2): its pale soil pebbles spread halfway in and read as
    # a bright speckle of ovals on the tarmac.
    # Measured in from the tarmac's edge, "road half" metres out (U is metres across): the climb's
    # path is 1.5 m, the world's road 3.2 m, where an edge at 1 m browned two metres of each side.
    inside = g.add(across, g.mul(g.param("road half", ROAD_HALF), -1.0))
    # 30 Nov review: at 0.5 m in and 0.85 of soil every rural road wore a brown band that read
    # as dirt spilled on the tarmac: a narrow, lighter fringe of grime, as a swept road has.
    reach = g.param("edge soil reach", ROAD_EDGE_REACH)
    edge = g.saturate(g.mul(g.add(g.add(inside, g.mul(ragged, 0.35)), reach), 5.0))
    stile = island.tile_cm("forest", "soil_mud")
    soil = g.mask(g.sample(island.ms_texture("forest", "soil_mud", "D"), g.world_uv(stile)), "rgb")
    soil = g.mul(soil, g.const(ROAD_EDGE_SOIL))
    # Kept roads (bridge decks, 120 m bridge approaches, Harbour Town) have wear=0 and stay
    # crisp black asphalt with no dirt shoulder or ground-RVT soil bleed.
    colour = g.lerp(
        colour, soil, g.mul(g.mul(edge, g.param("edge soil share", ROAD_EDGE_SHARE)), wear)
    )
    # The road's bank skirt (road_mesh.section: up to 2 m past the tarmac where the ground sits
    # low) took the ground's RVT colour with no blades on it: Gemini's "bare painted green strip"
    # beside every rural road (out/qa/v198_roadclear). A gravel shoulder "shoulder width" m wide
    # on it first, raggedly, as a real country road has; the ground's colour only past it.
    gd = island.ms_texture("shared", "gravel_on_soil", "D")
    gtile = island.tile_cm("shared", "gravel_on_soil")
    gravel = g.mask(g.sample(gd, g.world_uv(gtile)), "rgb")
    gravel = g.mul(gravel, g.param("shoulder tint", SHOULDER_GRAVEL))
    out_edge = g.saturate(g.mul(g.add(inside, g.mul(ragged, 0.2)), 10.0))
    colour = g.lerp(
        colour, gravel, g.mul(g.mul(out_edge, g.param("shoulder share", SHOULDER_SHARE)), wear)
    )
    # Where the world's ground RVT covers it ("ground blend" 1), the last few cm fade into the
    # ground's own colour, so rural tarmac doesn't end on a hard line against sand or turf.
    ground = _rvt_colour(g)
    width = g.mul(g.param("shoulder width", SHOULDER_WIDTH), -1.0)
    rim = g.saturate(g.mul(g.add(g.add(inside, width), g.add(g.mul(ragged, 0.3), 0.12)), 8.0))
    colour = g.lerp(colour, ground, g.mul(g.mul(rim, g.param("ground blend", 0.0)), wear))
    # On snow ground (cool and bright: its blue channel leads red, unlike the warm desert and
    # coastal sands, and the dark melt patches), break the ruled shoulder ribbon: snow drifts
    # over the bank in patches a few metres apart, ragged and with melt flecks at the edge,
    # leaving exposed gravel between them instead of a continuous curb. Only past the tarmac
    # edge (inside > 0), so the edge line and tarmac stay untouched.
    gluma = g.op(unreal.MaterialExpressionDotProduct, ground, g.const((0.3, 0.59, 0.11)))
    cool = g.add(g.mask(ground, "b"), g.mul(g.mask(ground, "r"), -1.0))
    snow_ground = g.saturate(
        g.mul(
            g.mul(g.add(cool, g.mul(g.param("snow blue", 0.03), -1.0)), 30.0),
            g.saturate(g.mul(g.add(gluma, -0.36), 8.0)),
        )
    )
    snow_patch = g.world_noise(0.0032, 0.0, 1.0, 3)
    snow_fine = g.world_noise(0.028, -0.5, 0.5, 2)
    snow_break = g.saturate(
        g.mul(
            g.add(
                g.add(snow_patch, g.mul(snow_fine, 0.22)),
                g.mul(g.param("snow cover", 0.42), -1.0),
            ),
            g.param("snow break", 4.0),
        )
    )
    outside = g.saturate(g.mul(inside, 40.0))
    cover = g.mul(g.mul(g.mul(snow_break, snow_ground), wear), outside)
    sb, ss = SNOW_SHOULDER_SCAN
    sd, sn, sm = (island.ms_texture(sb, ss, k) for k in ("D", "N", "M"))
    suv = g.world_uv(SNOW_SHOULDER_TILE)
    snow_col = g.mask(g.sample(sd, suv), "rgb")
    snow_h = g.mask(g.sample(sm, suv, "masks"), "b")
    shade = g.lerp(g.const(SNOW_SHOULDER_LOW), g.const(SNOW_SHOULDER_HIGH), snow_h)
    colour = g.lerp(colour, g.mul(snow_col, shade), cover)
    normal = g.lerp(normal, g.mask(g.sample(sn, suv, "normal"), "rgb"), cover)
    leaf_noise = g.world_noise(0.07, 0.0, 1.0, 2)
    leaves = g.saturate(
        g.mul(g.add(leaf_noise, g.mul(g.param("leaf threshold", LEAF_THRESHOLD), -1.0)), 7.0)
    )
    leaves = g.mul(g.mul(leaves, g.lerp(g.const(0.05), g.const(1.0), edge)), some)
    # Once the road went dark, leaves at 0.11 read as pale ovals (v14): a shade off the tarmac, and
    # fewer of them (threshold 0.8, was 0.72).
    leaf_colour = g.mul(g.const((0.06, 0.04, 0.025)), g.world_noise(0.03, 0.6, 1.4, 2))
    colour = g.lerp(colour, leaf_colour, leaves)
    rough = g.lerp(rough, g.const(0.92), g.saturate(g.add(edge, leaves)))
    # v35: rougher and less specular: seen against the high sun the tarmac shone pale (the
    # bench, v34).
    rough = g.op(unreal.MaterialExpressionMax, rough, g.const(0.9))
    # A dashed line down the middle, 3 m on and 3 m off, worn: off ("line" 0) on the climb's
    # one-lane path, on for the world's two-lane bike path. V is metres along the piece.
    along = g.mask(g.node(unreal.MaterialExpressionTextureCoordinate), "g")
    dash = g.link(g.mul(along, 1 / 6), g.node(unreal.MaterialExpressionFrac))
    dash = g.saturate(g.mul(g.add(dash, -0.5), -40.0))
    stripe = g.saturate(g.mul(g.add(across, -0.06), -60.0))
    paint = g.mul(g.mul(stripe, dash), g.param("line", 0.0))
    paint = g.mul(paint, g.lerp(g.const(1.0), g.world_noise(0.05, 0.55, 1.0, 2), some))
    # A kept road's solid edge lines, 10 cm wide and 25 cm in from the tarmac's edge ("edge
    # line" 0 on the climb's path): only where the wear is under about half, and broken cleanly
    # at junction openings (`no_edge` in vertex colour G).
    lip = g.link(g.add(inside, 0.3), g.node(unreal.MaterialExpressionAbs))
    side = g.saturate(g.mul(g.add(lip, -0.05), -60.0))
    # Rural roads keep their edge lines too, the paint greyer with age (30 Nov review: without
    # them the tarmac ended on the turf with nothing to read the road's width by).
    cutoff = g.param("edge line wear", EDGE_LINE_WEAR)
    side = g.mul(side, g.saturate(g.mul(g.add(wear, g.mul(cutoff, -1.0)), -4.0)))
    side = g.mul(side, g.saturate(g.add(g.const(1.0), g.mul(no_edge, -1.0))))
    paint = g.op(unreal.MaterialExpressionMax, paint, g.mul(side, g.param("edge line", 0.0)))
    # Branch mouths fade all paint lines out (`no_line` in vertex colour B) so lines never cross.
    paint = g.mul(paint, g.saturate(g.add(g.const(1.0), g.mul(no_line, -1.0))))
    fresh_white = g.lerp(g.const(LINE_FRESH), g.const(LINE_WHITE), wear)
    colour = g.lerp(colour, fresh_white, paint)
    rough = g.lerp(rough, g.const(0.7), paint)
    if beach:
        colour, rough, normal = beach_finish(g, across, colour, rough, normal)
    colour, rough, normal = _wet_road(g, colour, rough, normal)
    g.output(colour, normal, rough, specular=0.28, ao=g.mask(masks, "r"))
    g.material.set_editor_property("used_with_nanite", True)
    return g.finish()


# The path's compacted earth, a little greyed so it sits on sand, turf and granite alike.
# 0.6 read brighter than the rock beside it (wc_55000, v59); the grey (0.5, 0.48, 0.46) read chalky
# and milky on Vael and the Moor (v101/v102 reviews): warmer, a little darker.
# (0.47, 0.42, 0.35) read chalky on the coast (v106), and 17% darker moved the sunlit path's
# pixels only 2-4% (v108): it sits in the tonemapper's shoulder, so steps must be big.
# For PATH_SCAN, whose mean is about twice as bright as rocky_forest_path's: the same dirt brown.
PATH_TINT = (0.34, 0.27, 0.19)
# A stony dirt path that tiles. The Megascans rocky_forest_path before it is an atlas: its scan is
# islands with blurred padding between them, which tiled down the path as smears.
PATH_SCAN, PATH_TILE = "forest_ground_04", 200.0  # Poly Haven set, cm a repeat
PATH_RELIEF = 1.0
PATH_EDGE_RELIEF = 0.55
PATH_GRAVEL = 0.42  # the gravel patches' share of colour and relief
PATH_GROUND_SHARE = 0.18  # subtle biome tinting without washing out 4K dirt/pebble detail
# Its edge, m from the middle: the mesh's own (make_world_level.PATH_HALF), about 2.4 m across.
PATH_HALF = 1.2
# The bank skirt past the path's edge, times the ground's colour there (see path_material).
PATH_BANK_SHADE = 0.7  # 0.5 drew a dark band along the dunes' and the roundabout's tracks (v108)
# Its loose edge: darker damp gravel matching the dirt (0.36 read bright peach).
PATH_EDGE = (0.28, 0.2, 0.19)


PATH_INSTANCE = "MI_ClimbPath"


def path_instance(parent):
    """MI_ClimbPath on M_ClimbPath: the path pieces wear it, so look's "path." variants try its
    values (the edge, the bank's shade, the ground's share) with no compile."""
    path = f"{FOLDER}/Road/{PATH_INSTANCE}"
    mi = unreal.load_asset(path)
    if TEST and mi is not None:
        return mi
    if mi is None:
        mi = unreal.AssetToolsHelpers.get_asset_tools().create_asset(
            PATH_INSTANCE,
            f"{FOLDER}/Road",
            unreal.MaterialInstanceConstant,
            unreal.MaterialInstanceConstantFactoryNew(),
        )
    if mi.get_editor_property("parent") != parent:
        unreal.MaterialEditingLibrary.set_material_instance_parent(mi, parent)
    unreal.MaterialEditingLibrary.set_material_instance_scalar_parameter_value(
        mi, "ground blend", 0.0
    )
    unreal.MaterialEditingLibrary.set_material_instance_scalar_parameter_value(
        mi, "ground share", PATH_GROUND_SHARE
    )
    unreal.MaterialEditingLibrary.set_material_instance_scalar_parameter_value(
        mi, "bank shade", PATH_BANK_SHADE
    )
    unreal.MaterialEditingLibrary.update_material_instance(mi)
    unreal.EditorAssetLibrary.save_loaded_asset(mi, False)
    return mi


def path_material():
    """The remote country's path: compacted dirt with patches of gravel, worn smoother in the
    middle, its edges loose and darker. Opaque: a masked Nanite material's rasteriser shader
    overflows the shader compiler's stack on this machine (the v0.1.1 world build crash)."""
    saved = _saved(f"{FOLDER}/Road/M_ClimbPath")
    if saved is not None:
        return saved
    g = lib.Graph("M_ClimbPath", f"{FOLDER}/Road")
    gd, gn, gm = (island.ms_texture("shared", "gravel", k) for k in ("D", "N", "M"))
    # One scale, in stretches a metre or two long that each take the scan from another place, so
    # no tiling grid shows. Averaging two scales instead halved the pebbles' contrast.
    a = g.texture_set(PATH_SCAN, PATH_TILE)
    b = g.texture_set(PATH_SCAN, PATH_TILE, offset=(0.37, 0.61))
    stretch = g.saturate(g.mul(g.add(g.world_noise(0.01, 0.0, 1.0, 2), -0.5), 12.0))
    scan = g.blend_sets(a, b, stretch)
    colour, normal = scan["diff"], scan["nor"]
    guv = g.world_uv(island.tile_cm("shared", "gravel"), (0.21, 0.63))
    # Gravel in patches whose edges are the stones' own, by the scan's height, not a soft fade.
    stones = g.add(g.mask(g.sample(gm, guv, "masks"), "b"), -0.5)
    gravel = g.mul(g.add(g.world_noise(0.006, 0.0, 1.0, 3), -0.6), 3.0)
    gravel = g.saturate(g.mul(g.add(gravel, stones), 3.0))
    # The gravel patches at 0.7 printed as round embossed blobs down the path (v104): a trace.
    share = g.param("gravel share", PATH_GRAVEL)
    colour = g.lerp(colour, g.mask(g.sample(gd, guv), "rgb"), g.mul(gravel, share))
    normal = g.lerp(normal, g.mask(g.sample(gn, guv, "normal"), "rgb"), g.mul(gravel, share))
    normal = g.lerp(g.const((0.0, 0.0, 1.0)), normal, g.param("relief", PATH_RELIEF))
    colour = g.mul(colour, g.world_noise(0.0015, 0.88, 1.1, 3))
    across = g.link(
        g.mask(g.node(unreal.MaterialExpressionTextureCoordinate), "r"),
        g.node(unreal.MaterialExpressionAbs),
    )
    # Worn by tyres down the middle: darker and finer, wandering a little.
    wander = g.world_noise(0.003, -0.15, 0.15, 2)
    worn = g.saturate(g.mul(g.add(g.add(across, wander), -0.55), -2.5))
    colour = g.lerp(colour, g.mul(colour, 0.86), g.mul(worn, 0.8))
    colour = g.mul(colour, g.param("tint", PATH_TINT))
    # A dirt path is the country's own earth: part of its colour is the ground's here, from the
    # world's ground RVT, so it's grey on the heath and tan in the desert, not one bright sand.
    # Packed and shaded by its ruts, darker than the open ground (0.82 glowed on the Moor).
    # 0.65 of it made the coast's paths the pale sand beside them, so the tint hardly showed
    # (v104): less, and darker.
    ground = g.mul(_rvt_colour(g), 0.38)
    colour = g.lerp(colour, ground, g.param("ground share", PATH_GROUND_SHARE))
    rough = g.lerp(g.const(0.95), g.const(0.88), worn)
    # The last 20-50 cm, raggedly: loose gravel, darker, rougher, so the edge isn't a clean line.
    # A slow wander of +-35 cm over a few metres too: without it the edge ran ruler-straight
    # where the path crosses sand (roundabout, Red Sands, v115).
    ragged = g.add(g.world_noise(0.02, -0.15, 0.15, 2), g.world_noise(0.15, -0.08, 0.08, 2))
    ragged = g.add(ragged, g.world_noise(0.002, -0.35, 0.35, 2))
    inside = g.add(g.param("path half", PATH_HALF), g.mul(across, -1.0))
    edge = g.saturate(g.mul(g.add(g.add(inside, ragged), -0.35), -4.0))
    loose = g.mul(g.mask(g.sample(gd, guv), "rgb"), g.const(PATH_EDGE))
    colour = g.lerp(colour, loose, g.mul(edge, 0.8))
    edge_relief = g.mul(edge, g.param("edge relief", PATH_EDGE_RELIEF))
    normal = g.lerp(normal, g.mask(g.sample(gn, guv, "normal"), "rgb"), edge_relief)
    rough = g.lerp(rough, g.const(1.0), edge)
    # The outer 15-30 cm is the ground's own colour, from the world's ground RVT.
    # 15-30 cm was a ruled line on the dunes (v108): 20-55 cm, softer. 70 cm smeared a
    # green-brown band along the green islands' paths and didn't hide the sand's line (v116):
    # that line is the path bed's crease (make_world_level.PATH_SINK).
    # Keep the outer dirt/gravel skirt textured rather than fading to flat blade-less green RVT
    # (Claude v222/v224 QA: ground blend 1.0 created a translucent green halo on rural paths).
    rim = g.saturate(g.mul(g.add(g.add(inside, ragged), -0.2), -3.0))
    colour = g.lerp(colour, _rvt_colour(g), g.mul(rim, g.param("ground blend", 0.0)))
    # Past the edge, the road mesh's bank skirt runs down to the coarse ground: the ground's
    # colour with no blades on it, tilted to the sun, read as a bright lime lip on the Moor
    # (v93). Shaded like the grass carpet's floor beside it, in its own hue.
    out = g.add(g.add(across, g.mul(g.param("path half", PATH_HALF), -1.0)), -0.1)
    bank = g.saturate(g.mul(out, 3.0))
    colour = g.lerp(colour, g.mul(colour, g.param("bank shade", PATH_BANK_SHADE)), bank)
    rough = g.lerp(rough, g.const(1.0), bank)
    colour, rough, normal = _wet_road(g, colour, rough, normal, wet_rough=0.3)
    g.output(colour, normal, rough, specular=0.25)
    g.material.set_editor_property("used_with_nanite", True)
    return g.finish()


# The town's bike trail, after Chicago's Bloomingdale Trail (the 606): pale broom-finished
# concrete in 3 m slabs, blue-grey rubber running shoulders, a yellow dashed centre line.
TRAIL_CONCRETE = (0.13, 0.127, 0.12)  # 0.34 and 0.24 read as white under the hub sun
# 0.05 rendered mid grey (v51); (0.014, 0.02, 0.032) a flat near-black navy band beside the
# grass (v95, both reviews): a lifted, more neutral charcoal with a coarser grain.
TRAIL_RUBBER = (0.045, 0.047, 0.052)  # 0.026-0.036 read as black tape beside the concrete (v97)
TRAIL_SHOULDER = 0.45  # m, each side
TRAIL_YELLOW = (0.62, 0.4, 0.03)
TRAIL_SKIRT_SHADE = 0.6  # the bank past its edge, times the ground's colour there
TRAIL_SLAB = 3.0  # m between saw-cut joints
# Its surface: Poly Haven's brushed_concrete, world-mapped at two scales so neither repeats. As a
# flat mottled constant it read as sterile grey slabs with no aggregate, wear or grime (v203,
# Gemini 4/10). The scan averages (0.149, 0.127, 0.098) linear; dividing by that keeps
# TRAIL_CONCRETE's tone and the scan's trowel marks, pits and stains.
# At 260/410 cm its trowel swirls read a little coarse up close (Gemini v204); 190/330 tries finer.
TRAIL_SCAN = ("brushed_concrete", 190.0, 330.0)  # source, cm per repeat for its two samples
TRAIL_SCAN_MEAN = (0.149, 0.127, 0.098)
TRAIL_DASH = (1.0, 4.0)  # m of yellow, m between dash starts
# Galvanised steel for its posts, rails and swan-neck lamps.
TRAIL_STEEL = (0.4, 0.41, 0.42)


def _has_trail():
    """Whether the source has the town's trail (make_world_level.trail_dressing)."""
    return any(n.startswith("road_trail_") and n.endswith(".gltf") for n in os.listdir(SRC))


def trail_materials():
    """(deck, steel, mesh), built before the level loads like every other material."""
    return trail_material(), steel_material(), fence_mesh_material()


def trail_material():
    """The trail's deck: U is metres across, V metres along (road_mesh)."""
    saved = _saved(f"{FOLDER}/Road/M_Trail")
    if saved is not None:
        return saved
    with open(f"{SRC}/info.json") as f:
        half = float(json.load(f).get("road_half", ROAD_HALF))
    g = lib.Graph("M_Trail", f"{FOLDER}/Road")
    coord = g.node(unreal.MaterialExpressionTextureCoordinate)
    across = g.link(g.mask(coord, "r"), g.node(unreal.MaterialExpressionAbs))
    along = g.mask(coord, "g")
    # Concrete: the scan at two scales, blended over metres so neither tiles, toned to
    # TRAIL_CONCRETE, then mottled over metres.
    source, near_cm, far_cm = TRAIL_SCAN
    a = g.texture_set(source, near_cm)
    b = g.texture_set(source, far_cm, offset=(0.37, 0.61))
    scan = g.blend_sets(a, b, g.world_noise(0.0018, 0.0, 1.0, 2))
    tone = tuple(c / m for c, m in zip(TRAIL_CONCRETE, TRAIL_SCAN_MEAN, strict=True))
    colour = g.mul(scan["diff"], g.const(tone))
    colour = g.mul(colour, g.world_noise(0.002, 0.88, 1.08, 3))
    # Its relief, softened: a deck is trowelled smooth, not rough-cast.
    normal = g.lerp(scan["nor"], g.const((0.0, 0.0, 1.0)), g.const(0.35))
    slab = g.link(g.mul(along, 1 / TRAIL_SLAB), g.node(unreal.MaterialExpressionFloor))
    # Each slab a shade apart: a sine hash of its index.
    hashed = g.link(g.mul(slab, 12.9898), g.node(unreal.MaterialExpressionSine))
    hashed = g.link(g.mul(hashed, 43.758), g.node(unreal.MaterialExpressionFrac))
    shade = g.add(g.mul(hashed, 0.1), 0.95)
    colour = g.mul(colour, shade)
    # Saw-cut joints across the slab ends, a centimetre and a half wide.
    frac = g.link(g.mul(along, 1 / TRAIL_SLAB), g.node(unreal.MaterialExpressionFrac))
    near = g.op(unreal.MaterialExpressionMin, frac, g.add(g.mul(frac, -1.0), 1.0))
    joint = g.saturate(g.mul(g.add(g.mul(near, TRAIL_SLAB), -0.012), -150.0))
    colour = g.lerp(colour, g.mul(colour, 0.4), joint)
    # Grime: dirt settles a hand's width either side of each joint and in a band along the
    # shoulders where nobody rides, in blotches rather than a ruled line.
    blotch = g.world_noise(0.012, 0.3, 1.0, 2)
    by_joint = g.saturate(g.mul(g.add(g.mul(near, TRAIL_SLAB), -0.25), -4.0))
    by_edge = g.saturate(g.mul(g.add(across, -(half - TRAIL_SHOULDER - 0.4)), 2.5))
    grime = g.mul(g.saturate(g.add(g.mul(by_joint, 0.5), by_edge)), blotch)
    colour = g.lerp(colour, g.mul(colour, g.const((0.62, 0.6, 0.55))), g.mul(grime, 0.55))
    # Tyre polish down the middle half of each lane: a touch paler and smoother.
    lane = g.saturate(
        g.mul(
            g.add(
                g.link(
                    g.add(across, -0.5 * (half - TRAIL_SHOULDER)),
                    g.node(unreal.MaterialExpressionAbs),
                ),
                -0.35,
            ),
            -3.0,
        )
    )
    # The rubber shoulders, with a soft grain.
    edge = g.saturate(g.mul(g.add(across, -(half - TRAIL_SHOULDER)), 60.0))
    rubber = g.mul(g.const(TRAIL_RUBBER), g.world_noise(0.3, 0.85, 1.15, 1))
    rubber = g.mul(rubber, g.world_noise(0.6, 0.85, 1.15, 1))
    # Worn, dusty patches a few metres long: one flat tone read as tape (v97).
    rubber = g.mul(rubber, g.world_noise(0.05, 0.75, 1.3, 2))
    colour = g.lerp(colour, rubber, edge)
    rough = g.saturate(g.add(scan["rough"], g.mul(lane, -0.08)))
    colour = g.mul(colour, g.add(g.mul(lane, 0.06), 1.0))
    rough = g.lerp(rough, g.const(0.95), edge)
    normal = g.lerp(normal, g.const((0.0, 0.0, 1.0)), edge)
    # The yellow dashed line down the middle, 10 cm wide.
    dash = g.link(g.mul(along, 1 / TRAIL_DASH[1]), g.node(unreal.MaterialExpressionFrac))
    dash = g.saturate(g.mul(g.add(dash, -TRAIL_DASH[0] / TRAIL_DASH[1]), -40.0))
    stripe = g.saturate(g.mul(g.add(across, -0.05), -60.0))
    paint = g.mul(stripe, dash)
    # Worn, not fresh: chipped in fine flecks and thinned in patches a metre or so long, where
    # tyres cross it (unworn paint, Gemini v204).
    wear = g.mul(g.world_noise(0.15, 0.45, 1.25, 2), g.world_noise(0.01, 0.65, 1.1, 2))
    paint = g.mul(paint, g.saturate(wear))
    colour = g.lerp(colour, g.const(TRAIL_YELLOW), paint)
    rough = g.lerp(rough, g.const(0.6), paint)
    # Past the deck the mesh's skirt runs down to the lawn: the ground's own colour, shaded. As
    # rubber it met the grass in a wavy dark lip.
    skirt = g.saturate(g.mul(g.add(across, -(half + 0.01)), 40.0))
    colour = g.lerp(colour, g.mul(_rvt_colour(g), TRAIL_SKIRT_SHADE), skirt)
    rough = g.lerp(rough, g.const(1.0), skirt)
    colour, rough, normal = _wet_road(g, colour, rough, normal, wet_rough=0.18)
    g.output(colour, normal, rough=rough, specular=0.25, metallic=0.0)
    g.material.set_editor_property("used_with_nanite", True)
    return g.finish()


def steel_material():
    """Galvanised steel, a little mottled."""
    saved = _saved(f"{FOLDER}/Props/M_TrailSteel")
    if saved is not None:
        return saved
    g = lib.Graph("M_TrailSteel", f"{FOLDER}/Props")
    colour = g.mul(g.const(TRAIL_STEEL), g.world_noise(0.02, 0.88, 1.08, 2))
    g.output(colour, rough=0.45, specular=0.5, metallic=0.85)
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    return g.finish()


# The lamps' switch (MPC_Grass "Lamps", 0 off to 1 lit): RidePawn's ApplyWeather sets it from the
# sun's height, lit on a morning or an evening (the user, 30 Nov: "Can we turn the lamp lights on
# in morning and evening times"). Off by default, as at midday; a lit lamp's glass glows warm,
# an unlit one is pale glass.
MPC_GRASS = f"{FOLDER}/Grass/MPC_Grass"


def _lamps(g):
    """MPC_Grass's "Lamps" in graph `g`, adding the scalar (at 0) if the collection lacks it;
    None without the collection."""
    if not unreal.EditorAssetLibrary.does_asset_exist(MPC_GRASS):
        return None
    mpc = unreal.load_asset(MPC_GRASS)
    params = list(mpc.get_editor_property("scalar_parameters"))
    if not any(str(p.get_editor_property("parameter_name")) == "Lamps" for p in params):
        param = unreal.CollectionScalarParameter()
        param.set_editor_property("parameter_name", "Lamps")
        param.set_editor_property("default_value", 0.0)
        mpc.set_editor_property("scalar_parameters", [*params, param])
        unreal.EditorAssetLibrary.save_loaded_asset(mpc, only_if_is_dirty=False)
    return g.node(
        unreal.MaterialExpressionCollectionParameter, collection=mpc, parameter_name="Lamps"
    )


def lamp_glass(name, glow, base=(1.0, 0.84, 0.55), rough=0.15):
    """A lamp's glass: `base` and unlit by day, glowing warmly through UE5's physical exposure
    (via EyeAdaptationInverse) as MPC_Grass's "Lamps" rises in morning/evening/storm."""
    saved = _saved(f"{FOLDER}/Props/{name}")
    if saved is not None:
        return saved
    g = lib.Graph(name, f"{FOLDER}/Props")
    lamps = _lamps(g)
    # Normalise legacy linear RGB glow into post-exposure luminance (peak ~4.0 for clean bloom).
    peak = max(max(glow), 1.0)
    norm = tuple(c / peak * 4.2 for c in glow)
    emissive = g.mul(g.const(norm), g.node(unreal.MaterialExpressionEyeAdaptationInverse))
    if lamps is not None:
        emissive = g.mul(emissive, g.lerp(g.const(0.0), g.const(1.0), lamps))
    g.output(g.const(base), rough=rough, specular=0.5, emissive=emissive)
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    return g.finish()


def fence_mesh_material():
    """Warm emissive glass bulb for the harbour bikeway's swan-neck street lamps, lit by the
    lamps' switch."""
    return lamp_glass("M_TrailGlow", (6.0, 4.2, 1.8))


# Its rail, cm: posts 6 cm round to 108 cm over the deck (60 cm into the ground), clean triple
# horizontal promenade rails (no grainy dithered chain-link mesh). Swan-neck lamps: a 14 cm pole
# to 520 cm, an arm curving over the trail on a 90 cm radius, a flat head + warm glowing bulb.
TRAIL_POST = (6.0, 108.0, 60.0)
TRAIL_LAMP = (14.0, 520.0, 90.0)


def trail_dressing(steel, glow):
    """trail.json's clean coastal promenade balustrade and lit swan-neck lamps."""
    with open(f"{SRC}/trail.json") as f:
        trail = json.load(f)
    cube, cylinder = unreal.load_asset(CUBE), unreal.load_asset(CYLINDER)
    sphere = unreal.load_asset(SPHERE)
    rigid, bulbs = lib.Instances("Trail"), lib.Instances("Trail/Glow")
    width, top, under = TRAIL_POST
    for x, y, z, _yaw in trail["posts"]:
        tall = top + under
        rigid.add(cylinder, (x, y, z + top - tall / 2), 0.0, (width / 100, width / 100, tall / 100))
    for x0, y0, z0, x1, y1, z1 in trail["spans"]:
        span = math.hypot(x1 - x0, y1 - y0)
        if span < 1.0:
            continue
        yaw = math.degrees(math.atan2(y1 - y0, x1 - x0))
        pitch = math.degrees(math.atan2(z1 - z0, span))
        mx, my, mz = (x0 + x1) / 2, (y0 + y1) / 2, (z0 + z1) / 2
        # Clean coastal promenade triple-bar rail (top handrail + two slender horizontal bars)
        rigid.add(cube, (mx, my, mz + top - 4), yaw, (span / 100, 0.07, 0.06), pitch=pitch)
        rigid.add(cube, (mx, my, mz + 70), yaw, (span / 100, 0.035, 0.035), pitch=pitch)
        rigid.add(cube, (mx, my, mz + 38), yaw, (span / 100, 0.035, 0.035), pitch=pitch)
    thick, pole, radius = TRAIL_LAMP
    for x, y, z, yaw in trail["lamps"]:
        rigid.add(
            cylinder, (x, y, z + pole / 2 - 30), 0.0, (thick / 100, thick / 100, (pole + 60) / 100)
        )
        ux, uy = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
        cx, cy, cz = x + ux * radius, y + uy * radius, z + pole
        steps = int(math.pi * radius / 3)
        for k in range(steps + 1):
            phi = math.pi * (1 - 0.9 * k / steps)
            rigid.add(
                sphere,
                (
                    cx + ux * radius * math.cos(phi),
                    cy + uy * radius * math.cos(phi),
                    cz + radius * math.sin(phi),
                ),
                0.0,
                0.09,
            )
        phi = math.pi * 0.1
        hx, hy = cx + ux * radius * math.cos(phi), cy + uy * radius * math.cos(phi)
        hz = cz + radius * math.sin(phi)
        rigid.add(cylinder, (hx, hy, hz - 8), 0.0, (0.42, 0.42, 0.1))
        bulbs.add(sphere, (hx, hy, hz - 15), 0.0, (0.24, 0.24, 0.14))
    rigid.commit(materials={p.get_path_name(): {0: steel} for p in (cube, cylinder, sphere)})
    bulbs.commit(materials={sphere.get_path_name(): {0: glow}}, shadows=False)
    log(f"trail: {len(trail['posts'])} posts, {len(trail['lamps'])} lit lamps")


# The roundabouts' islands (make_world_level.roundabouts): a raised kerb round a lawn, and on the
# one nearest the harbour the vigil, a stepped limestone plinth and column carrying a bronze
# bowl with an eternal flame, lanterns at its corners; on the rest, boxwood and tall grass.
ROUND_STONE = (0.11, 0.104, 0.092)
ROUND_BRONZE = (0.06, 0.04, 0.022)
ROUND_FLAME = (9.0, 3.2, 0.7)
ROUND_KERB = (0.12, 0.118, 0.112)
ROUND_PLANTS = {
    "/Game/Megascans/urban/boxwood/SM_boxwood_Var": "ABCDEFGHI",
    "/Game/Megascans/shared/tall_grass/SM_tall_grass_Var": "ABC",
    "/Game/Megascans/shared/goldenrods/SM_goldenrods_Var": "ABCDEFG",
}


def _has_roundabouts():
    return _listed("roundabouts.json")


def roundabout_materials():
    """(stone, bronze, flame, kerb, lawn), built before the level loads."""
    if TEST:
        names = ("M_RoundStone", "M_RoundBronze", "M_RoundFlame", "M_RoundKerb", "M_RoundLawn")
        saved = [_saved(f"{FOLDER}/Props/{n}") for n in names]
        if all(saved):
            return tuple(saved)
    out = []
    for name, colour, rough, metal in (
        ("M_RoundStone", ROUND_STONE, 0.8, 0.0),
        ("M_RoundBronze", ROUND_BRONZE, 0.38, 0.9),
        ("M_RoundKerb", ROUND_KERB, 0.85, 0.0),
    ):
        g = lib.Graph(name, f"{FOLDER}/Props")
        tone = g.mul(g.const(colour), g.world_noise(0.015, 0.82, 1.1, 3))
        g.output(tone, rough=rough, specular=0.4, metallic=metal)
        g.material.set_editor_property("used_with_instanced_static_meshes", True)
        out.append(g.finish())
    g = lib.Graph("M_RoundFlame", f"{FOLDER}/Props")
    flicker = g.world_noise(0.05, 0.75, 1.15, 2)
    g.output(
        (0.0, 0.0, 0.0), rough=1.0, specular=0.0, emissive=g.mul(g.const(ROUND_FLAME), flicker)
    )
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    out.insert(2, g.finish())
    g = lib.Graph("M_RoundLawn", f"{FOLDER}/Props")
    lawn = unreal.load_asset("/Game/Megascans/shared/lawn_grass/T_lawn_grass_D")
    colour = (
        g.mask(g.sample(lawn, g.world_uv(180.0)), "rgb") if lawn else g.const((0.05, 0.07, 0.03))
    )
    g.output(g.mul(colour, 0.7), rough=0.9, specular=0.3)
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    out.append(g.finish())
    return tuple(out)


def roundabouts(stone, bronze, flame, kerb, lawn):
    """roundabouts.json's islands, from the engine's shapes and the Megascans plants."""
    with open(f"{SRC}/roundabouts.json") as f:
        islands = json.load(f)
    cube, cylinder = unreal.load_asset(CUBE), unreal.load_asset(CYLINDER)
    sphere = unreal.load_asset(SPHERE)
    kerbs, tops = lib.Instances("Roundabout/Kerb"), lib.Instances("Roundabout/Lawn")
    stones, bronzes = lib.Instances("Roundabout/Stone"), lib.Instances("Roundabout/Bronze")
    flames, plants = lib.Instances("Roundabout/Flame"), lib.Instances("Roundabout/Plants")
    variants = {}
    for stem, letters in ROUND_PLANTS.items():
        variants[stem] = [
            unreal.load_asset(stem + v)
            for v in letters
            if unreal.EditorAssetLibrary.does_asset_exist(stem + v)
        ]
    rng = random.Random(7)
    for isl in islands:
        x, y, z, r = isl["x"], isl["y"], isl["z"], isl["island"]
        # The kerb 18 cm proud of the road, 60 deep; the lawn just inside and above it.
        kerbs.add(cylinder, (x, y, z + 18 - 30), 0.0, (2 * r / 100, 2 * r / 100, 0.6))
        tops.add(cylinder, (x, y, z + 22 - 30), 0.0, (2 * (r - 25) / 100,) * 2 + (0.6,))
        top = z + 22
        box, grass, rods = (variants[s] for s in ROUND_PLANTS)
        if isl["kind"] == "vigil":
            yaw = rng.uniform(0, 90)
            for side, tall in ((560, 40), (420, 40), (300, 220)):
                stones.add(
                    cube, (x, y, top + tall / 2 - 2), yaw, (side / 100, side / 100, tall / 100)
                )
                top += tall - 2
            stones.add(cylinder, (x, y, top + 350), 0.0, (1.2, 1.2, 7.0))
            top += 700
            stones.add(cube, (x, y, top + 15), yaw, (1.7, 1.7, 0.3))
            top += 30
            bronzes.add(sphere, (x, y, top + 20), 0.0, (2.2, 2.2, 0.75))
            bronzes.add(cylinder, (x, y, top + 4), 0.0, (0.9, 0.9, 0.1))
            flames.add(sphere, (x, y, top + 75), rng.uniform(0, 360), (0.85, 0.85, 1.5))
            flames.add(sphere, (x, y, top + 120), rng.uniform(0, 360), (0.45, 0.45, 0.9))
            # Lanterns at the plinth's corners.
            for q in range(4):
                a = math.radians(yaw + 45 + 90 * q)
                lx, ly = x + 380 * math.cos(a), y + 380 * math.sin(a)
                bronzes.add(cylinder, (lx, ly, z + 22 + 60), 0.0, (0.1, 0.1, 1.2))
                bronzes.add(cube, (lx, ly, z + 22 + 140), yaw, (0.28, 0.28, 0.04))
                flames.add(cube, (lx, ly, z + 22 + 125), yaw, (0.18, 0.18, 0.26))
            inner = 480
        else:
            inner = 0
            for _ in range(3) if box else ():
                a, d = rng.uniform(0, 2 * math.pi), rng.uniform(0, 140)
                plants.add(
                    rng.choice(box),
                    (x + d * math.cos(a), y + d * math.sin(a), z + 20),
                    rng.uniform(0, 360),
                    rng.uniform(1.6, 2.2),
                )
        # A ring of boxwood inside the kerb, and tall grass and goldenrod between.
        if box:
            count = int(2 * math.pi * (r - 120) / 170)
            for q in range(count):
                a = 2 * math.pi * q / count
                plants.add(
                    rng.choice(box),
                    (x + (r - 120) * math.cos(a), y + (r - 120) * math.sin(a), z + 20),
                    rng.uniform(0, 360),
                    rng.uniform(1.0, 1.3),
                )
        for _ in range(140):
            pick = grass if rng.random() < 0.65 else rods
            if not pick:
                continue
            a, d = (
                rng.uniform(0, 2 * math.pi),
                math.sqrt(rng.uniform((inner + 60) ** 2, (r - 230) ** 2)),
            )
            plants.add(
                rng.choice(pick),
                (x + d * math.cos(a), y + d * math.sin(a), z + 20),
                rng.uniform(0, 360),
                rng.uniform(0.8, 1.2),
            )
    shapes = (cube, cylinder, sphere)
    kerbs.commit(materials={cylinder.get_path_name(): {0: kerb}})
    tops.commit(materials={cylinder.get_path_name(): {0: lawn}}, shadows=False)
    stones.commit(materials={p.get_path_name(): {0: stone} for p in shapes})
    bronzes.commit(materials={p.get_path_name(): {0: bronze} for p in shapes})
    flames.commit(materials={p.get_path_name(): {0: flame} for p in shapes}, shadows=False)
    plants.commit(cull=40000)
    log(f"roundabouts: {len(islands)}, {sum(i['kind'] == 'vigil' for i in islands)} vigil")


CUBE = "/Engine/BasicShapes/Cube"  # 100 cm, centred
SPHERE = "/Engine/BasicShapes/Sphere"  # 100 cm across, centred
CYLINDER = "/Engine/BasicShapes/Cylinder"  # 100 cm across and tall, centred, along Z


def rails(material, posts_material=None):
    """Each run of rails.json as an old timber fence: round posts every 2 m, a top and a lower
    rail between them. Years of wear: posts lean and sit at uneven heights, rails sag a little,
    a few lower rails are gone and the odd top rail has broken and hangs from one end."""
    with open(f"{SRC}/rails.json") as f:
        runs = json.load(f)
    rng = random.Random(7)
    cube, cylinder = unreal.load_asset(CUBE), unreal.load_asset(CYLINDER)
    parts = lib.Instances("Rail")
    for run in runs:
        posts = run[::2]
        tops = []
        for x, y, z in posts:
            lean = rng.gauss(0, 1.6) if rng.random() > 0.05 else rng.choice((-1, 1)) * 7.0
            height = rng.uniform(-5, 4)
            parts.add(
                cylinder,
                (x, y, z + 35 + height / 2),
                rng.uniform(0, 360),
                (0.14 + rng.uniform(-0.015, 0.02), 0.14, (130 + height) / 100),
                pitch=lean,
                roll=rng.gauss(0, 1.6),
            )
            tops.append(z + height)
        for k in range(len(posts) - 1):
            (x0, y0, z0), (x1, y1, z1) = posts[k], posts[k + 1]
            span = math.hypot(x1 - x0, y1 - y0)
            if span < 50:
                continue
            yaw = math.degrees(math.atan2(y1 - y0, x1 - x0))
            for height, missing in ((RAIL_HEIGHT, 0.0), (45.0, 0.06)):
                if rng.random() < missing:
                    continue
                a = tops[k] - z0 + height + rng.uniform(-2, 2)
                b = tops[k + 1] - z1 + height + rng.uniform(-2, 2)
                pitch = math.degrees(math.atan2((z1 + b) - (z0 + a), span))
                mid = ((x0 + x1) / 2, (y0 + y1) / 2, (z0 + a + z1 + b) / 2 - rng.uniform(0, 2))
                length = span + 10
                if height == RAIL_HEIGHT and rng.random() < 0.03:
                    # Broken: what is left hangs from the first post.
                    length = span * rng.uniform(0.4, 0.65)
                    drop = rng.uniform(20, 40)
                    pitch = -drop
                    reach = length / 2 * math.cos(math.radians(drop))
                    dx, dy = (x1 - x0) / span, (y1 - y0) / span
                    mid = (
                        x0 + dx * reach,
                        y0 + dy * reach,
                        z0 + a - length / 2 * math.sin(math.radians(drop)),
                    )
                parts.add(
                    cube,
                    mid,
                    yaw + rng.uniform(-1.2, 1.2),
                    (length / 100, 0.1, 0.12),
                    pitch=pitch,
                    roll=rng.uniform(-4, 4),
                )
    parts.commit(
        materials={
            cube.get_path_name(): {0: material},
            cylinder.get_path_name(): {0: posts_material or material},
        }
    )
    log(f"rails: {len(runs)} runs")


def _turn(x, y, yaw):
    r = math.radians(yaw)
    return x * math.cos(r) - y * math.sin(r), x * math.sin(r) + y * math.cos(r)


def _gate(parts, cube, rng, x, y, z, yaw, width, swing, drop=0.0):
    """A five-bar timber gate in a fence's gap: sawn posts at both ends, the second `drop` cm
    higher, and the leaf hung from the first, following the ground's fall, shut along yaw onto
    the second or swung `swing` degrees open into the field. Old hinges let its head sag."""
    for lx, lz in ((0, 0), (width, drop)):
        dx, dy = _turn(lx, 0, yaw)
        parts.add(cube, (x + dx, y + dy, z + lz + 55), yaw, (0.18, 0.18, 1.7), roll=rng.gauss(0, 1))
    leaf = width - 30
    turn = yaw + swing
    fall = drop / width - math.tan(math.radians(rng.uniform(0, 1.6)))

    def bar(a, b, thick, deep):
        (ax, az), (bx, bz) = a, b
        az, bz = az + ax * fall, bz + bx * fall
        dx, dy = _turn((ax + bx) / 2, 0, turn)
        parts.add(
            cube,
            (x + dx, y + dy, z + (az + bz) / 2),
            turn,
            (math.hypot(bx - ax, bz - az) / 100, deep, thick),
            pitch=math.degrees(math.atan2(bz - az, bx - ax)),
        )

    for sx in (16, 12 + leaf - 4):
        bar((sx, 12), (sx + 0.01, 128), 0.08, 0.08)  # the stiles, upright
    for bz in (24, 46, 68, 92):
        bar((12, bz), (12 + leaf, bz), 0.07, 0.035)
    bar((12, 120), (12 + leaf, 120), 0.11, 0.07)  # the top rail, heavier
    bar((20, 26), (12 + leaf * 0.55, 116), 0.07, 0.04)  # the brace


def props(timber, logs):
    """props.json: a bench at the hairpin, stacks of cut logs by the path, and the world's field
    gates: [kind, x, y, z, yaw, ...] in cm and degrees."""
    path = f"{SRC}/props.json"
    if not os.path.exists(path):
        log("props: none")
        return
    with open(path) as f:
        items = json.load(f)
    rng = random.Random(11)
    cube, cylinder = unreal.load_asset(CUBE), unreal.load_asset(CYLINDER)
    parts = lib.Instances("Props")
    stacks = lib.Instances("Props/Logs")

    def piece(group, mesh, x, y, z, yaw, local, scale, pitch=0.0, roll=0.0):
        dx, dy = _turn(local[0], local[1], yaw)
        group.add(mesh, (x + dx, y + dy, z + local[2]), yaw, scale, pitch=pitch, roll=roll)

    for kind, x, y, z, yaw, *rest in items:
        if kind == "gate":
            _gate(parts, cube, rng, x, y, z, yaw, *rest)
        elif kind == "bench":
            # Seat 45 cm up, 180 cm long along local Y; the sitter looks along +X.
            for lx in (-18, 18):
                for ly in (-75, 75):
                    piece(parts, cube, x, y, z, yaw, (lx, ly, 20), (0.08, 0.08, 0.5))
            for lx in (-13, 0, 13):
                piece(parts, cube, x, y, z, yaw, (lx, 0, 46), (0.115, 1.9, 0.04))
            for ly in (-75, 75):
                piece(parts, cube, x, y, z, yaw, (-24, ly, 70), (0.07, 0.07, 0.5), pitch=-12)
            for lz in (70, 86):
                piece(
                    parts,
                    cube,
                    x,
                    y,
                    z,
                    yaw,
                    (-27 - (lz - 70) * 0.2, 0, lz),
                    (0.035, 1.9, 0.12),
                    pitch=-12,
                )
        elif kind == "woodpile":
            # Logs along local X, in rows of 5, 4, 3 and 2, each resting in the dip below.
            for row, count in enumerate((5, 4, 3, 2)):
                for i in range(count):
                    d = rng.uniform(24, 32)
                    ly = (i - (count - 1) / 2) * 29 + rng.uniform(-2, 2)
                    lz = 14 + row * 25
                    length = rng.uniform(280, 320)
                    piece(
                        stacks,
                        cylinder,
                        x,
                        y,
                        z,
                        yaw,
                        (rng.uniform(-12, 12), ly, lz),
                        (d / 100, d / 100, length / 100),
                        pitch=90 + rng.uniform(-1.5, 1.5),
                        roll=rng.uniform(0, 360),
                    )
    parts.commit(materials={cube.get_path_name(): {0: timber}})
    stacks.commit(materials={cylinder.get_path_name(): {0: logs}})
    log(f"props: {[i[0] for i in items]}")


def _features():
    path = f"{SRC}/features.json"
    if not os.path.exists(path):
        return None
    with open(path) as f:
        return json.load(f)


def _feature_graph(name, folder):
    """A new material for the features, which are drawn as Nanite instances. The editor adds a
    missing usage flag by itself, so only a build that makes the material anew shows the gap."""
    g = lib.Graph(name, folder, in_place=name == "M_FeatureWarmGlass")
    g.material.set_editor_property("used_with_instanced_static_meshes", True)
    g.material.set_editor_property("used_with_nanite", True)
    return g


def _feature_shop_glass(folder):
    """The city kits' street and window glass ("warm_glass"): bays 1.5 m wide along the kit's
    UV u (metres along each face) with thin dark mullions, a room behind each bay, about half
    lit warm, and pale blinds part-way down some, per storey of 3.5 m in world height. A plain
    dark glossy pane read as a flat beige mirror of the sunlit street (v166 feat_city_avenue's
    shopfronts, Gemini: "blank flat beige rectangles")."""
    # Bootstrap before touching the existing graph: a clean world build must not
    # depend on having run the standalone materials commandlet.
    night_collection = sibling("rebuild_night_mats").ensure_night_materials()
    g = _feature_graph("M_FeatureWarmGlass", folder)

    def unary(cls, a):
        return g.link(a, g.node(cls))

    uv = g.node(unreal.MaterialExpressionTextureCoordinate)
    world = g.node(unreal.MaterialExpressionWorldPosition)
    bayf = g.mul(g.mask(uv, "r"), 1.0 / 1.5)
    storeyf = g.mul(g.mask(world, "b"), 1.0 / 350.0)
    bay = unary(unreal.MaterialExpressionFloor, bayf)
    fu = unary(unreal.MaterialExpressionFrac, bayf)
    storey = unary(unreal.MaterialExpressionFloor, storeyf)
    fz = unary(unreal.MaterialExpressionFrac, storeyf)
    seed = g.add(g.mul(bay, 12.9898), g.mul(storey, 78.233))
    rnd = unary(
        unreal.MaterialExpressionFrac,
        g.mul(unary(unreal.MaterialExpressionSine, seed), 43758.5453),
    )
    rnd2 = unary(unreal.MaterialExpressionFrac, g.mul(rnd, 7.13))
    edge = g.op(
        unreal.MaterialExpressionMin, fu, g.add(g.mul(fu, -1.0), 1.0)
    )  # 0 at a mullion, 0.5 mid-bay
    mull = g.add(g.mul(g.saturate(g.mul(g.add(edge, -0.035), 200.0)), -1.0), 1.0)
    # Blinds on bays with rnd2 above "Blind share", down from the storey's top to 1 - 0.6 rnd2
    # of it. Half the bays at 0.42 read as a black-and-white barcode in the sun (v168), and 0.20
    # still clipped in direct sun on feat_city_avenue (v173); keep blinds dark behind glossy glass.
    has_blind = g.saturate(g.mul(g.add(rnd2, g.mul(g.param("Blind share", 0.85), -1.0)), 40.0))
    blind = g.mul(g.saturate(g.mul(g.add(fz, g.add(g.mul(rnd2, 0.6), -1.0)), 40.0)), has_blind)
    lit = g.mul(g.saturate(g.mul(g.add(rnd, -0.45), 10.0)), g.add(g.mul(rnd2, 0.6), 0.4))
    room = g.lerp(g.const((0.014, 0.016, 0.020)), g.const((0.032, 0.026, 0.020)), lit)
    colour = g.lerp(room, g.mask(g.param("Blind colour", (0.055, 0.052, 0.048)), "rgb"), blind)
    colour = g.lerp(colour, g.const((0.025, 0.025, 0.028)), mull)
    glow = g.mul(g.mul(g.const((1.0, 0.72, 0.45)), g.param("Room glow", 0.08)), lit)
    # Lamps also come on in daytime storms and at dawn/dusk. Gate only the extra
    # window emission on explicit Night, leaving the original graph at all other times.
    night = g.node(
        unreal.MaterialExpressionCollectionParameter,
        collection=night_collection,
        parameter_name="Night",
    )
    # One dimmer and lamp colour per three-bay shop. Key it by the building
    # instance and integer bay group, not world pixels or a storey plane that
    # can cut right through a shopfront. Keep a little bay-to-bay variation.
    building = g.node(unreal.MaterialExpressionPerInstanceRandom)
    shop = unary(unreal.MaterialExpressionFloor, g.mul(bay, 1.0 / 3.0))
    key = g.add(g.mul(building, 0.87), g.mul(shop, 0.381966))
    level = unary(unreal.MaterialExpressionFrac, g.add(key, 0.27))
    warmth = unary(unreal.MaterialExpressionFrac, g.mul(key, 2.37))
    tint = g.lerp(g.const((1.0, 0.46, 0.19)), g.const((1.0, 0.77, 0.51)), warmth)
    dimmer = g.add(g.mul(g.mul(level, level), 0.88), 0.12)
    bay_level = unary(unreal.MaterialExpressionFrac, g.add(building, g.mul(bay, 0.618034)))
    pane = g.add(g.mul(bay_level, 0.18), 0.82)
    intensity = g.mul(g.mul(dimmer, pane), g.param("Night room glow", 0.42))
    night_glow = g.mul(
        g.mul(tint, intensity), g.node(unreal.MaterialExpressionEyeAdaptationInverse)
    )
    glow = g.add(glow, g.mul(night_glow, night))
    glow = g.mul(glow, g.add(g.mul(g.op(unreal.MaterialExpressionMax, blind, mull), -1.0), 1.0))
    rough = g.lerp(g.lerp(g.const(0.04), g.const(0.28), blind), g.const(0.4), mull)
    g.output(colour, rough=rough, specular=g.param("Glass specular", 0.85), emissive=glow)
    return g.finish(two_sided=True)


GUARDRAIL_TEX = "/Game/Megascans/coast/modular_metal_guardrail_kit/T_modular_metal_guardrail_kit"


def _feature_guardrail(folder):
    """Dark, rough galvanized steel for the coastal W-beam guardrails.

    The imported Megascans MI sits on M_MS_Prop, which has no Metallic output and a bright scan,
    so it read as clean white paint (44, Gemini P4). Keep the scan's albedo and roughness detail
    from its own textures, darken and cool the albedo, add world-space weathering and wire
    metallic, with two sides for the mirrored instances. Nanite and instanced-mesh usage must be
    set on the material or Nanite draws it black. A small self-lit share of the albedo keeps the
    shaded road-side face readable instead of crushing to black under the look's low EV.
    """
    g = _feature_graph("M_FeatureGuardrail", folder)
    d_tex = unreal.load_asset(f"{GUARDRAIL_TEX}_D")
    m_tex = unreal.load_asset(f"{GUARDRAIL_TEX}_M")
    if d_tex is not None and m_tex is not None:
        raw = g.mask(g.sample(d_tex, kind="colour"), "rgb")
        colour = g.mul(raw, g.mask(g.param("Tint", (0.36, 0.38, 0.41)), "rgb"))
        colour = g.mul(colour, g.world_noise(0.0035, 0.82, 1.10, 3))
        masks = g.sample(m_tex, kind="masks")
        rough = g.saturate(
            g.add(
                g.mul(g.mask(masks, "g"), g.param("Roughness", 0.80)), g.param("Rough bias", 0.10)
            )
        )
    else:
        colour = g.mask(g.param("Tint", (0.38, 0.40, 0.43)), "rgb")
        rough = g.param("Roughness", 0.62)
    fill = g.mul(colour, g.param("Fill", 0.12))
    g.output(
        colour,
        None,
        rough,
        metallic=g.param("Metallic", 0.45),
        emissive=fill,
        specular=0.45,
    )
    return g.finish(two_sided=True)


def feature_materials():
    """features.json's paints as instances of one plain, two-sided master (thin blades, cables
    and open girders show either face), built before the level loads like the other dressing.
    Returns {slot name: instance}, empty without features."""
    out = {}
    for _ in feature_material_steps(out):
        pass
    return out


def feature_material_steps(out):
    """feature_materials() across frames: fills `out`, yielding after each graph material. All
    of them with the road's and the dressing's in one frame (about 6 minutes of compiles) failed
    the Vulkan bindless-descriptor assert (h9t_user_notes_v206, 30 Nov), as one-frame imports
    had (engine notes)."""
    spec = _features()
    if not spec:
        return
    folder = f"{LEVEL.rsplit('/', 1)[0]}/Features"
    if TEST:
        # Shared production feature materials in /Game/World/Features: paint instances are built
        # from the saved set, so a test level never overwrites them or compiles a shader.
        special = {
            "concrete": "M_FeatureConcrete",
            "warm_glass": "M_FeatureWarmGlass",
            "asphalt": "M_FeatureAsphalt",
            "promenade": "M_FeaturePromenade",
            "moor_rock": "MI_MoorOutcrop",
        }
        saved = {"guardrail": _saved(f"{folder}/M_FeatureGuardrail")}
        for slot in spec["paints"]:
            saved[slot] = _saved(f"{folder}/{special.get(slot, f'MI_Feature_{slot}')}")
        for slot in spec.get("textures", {}):
            saved[slot] = _saved(f"{folder}/M_Feature_{slot}")
        missing = [slot for slot, material in saved.items() if material is None]
        if missing:
            raise RuntimeError(f"shared feature materials missing from {folder}: {missing}")
        out.update(saved)
        yield
        return
    g = _feature_graph("M_FeaturePaint", folder)
    colour = g.param("colour", (0.5, 0.5, 0.5))
    g.output(colour, rough=g.param("rough", 0.6), metallic=g.param("metal", 0.0), specular=0.4)
    master = g.finish(two_sided=True)
    yield
    warm_glass = _feature_shop_glass(folder)
    yield
    out["guardrail"] = _feature_guardrail(folder)
    yield
    for slot, (r, gr, b, rough, metal) in spec["paints"].items():
        if slot == "lake_water":
            out[slot] = sea_material()
            yield
            continue
        if slot == "concrete":
            out[slot] = _feature_concrete(folder)
            yield
            continue
        if slot == "warm_glass":
            out[slot] = warm_glass
            continue
        if slot == "asphalt":
            out[slot] = _feature_asphalt(folder)
            yield
            continue
        if slot == "promenade":
            out[slot] = _feature_promenade(folder)
            yield
            continue
        if slot == "moor_rock":
            out[slot] = sibling("oc_climb").outcrop_material()
            yield
            continue
        out[slot] = lib.instance(
            f"MI_Feature_{slot}",
            master,
            folder,
            scalars={"rough": rough, "metal": metal},
            vectors={"colour": (r, gr, b, 1.0)},
        )
    if spec.get("facades"):
        facade = _feature_facade(folder)
        yield
        for slot, values in spec["facades"].items():
            r, gr, b, rough, across, up, glass_r, glass_g, glass_b = values
            out[slot] = lib.instance(
                f"MI_Feature_{slot}",
                facade,
                folder,
                scalars={"rough": rough, "across": across, "up": up},
                vectors={"wall": (r, gr, b, 1.0), "glass": (glass_r, glass_g, glass_b, 1.0)},
            )
    for slot, (source, metres, tint) in spec.get("textures", {}).items():
        out[slot] = _feature_textured(slot, source, metres, tint, folder)
        yield
    # Here, before main() takes the old features out of the level: Instances.commit refuses such a
    # material too, but by then the level is saved without them.
    bare = sorted(
        slot
        for slot, material in out.items()
        if not material.get_base_material().get_editor_property("used_with_instanced_static_meshes")
    )
    if bare:
        raise RuntimeError(f"feature materials without the instancing usage flag: {bare}")


# A building's walls from UVs that count window bays along and floors up (make_cp_level's
# add_block): windows, a lintel's shadow, and past a pixel a window their average, so the far
# skyline doesn't shimmer. A face looking up is the roof.
FACADE_HLSL = """
float2 f = frac(UV);
float2 px = max(fwidth(UV), 1e-4);
float2 size = float2(Across, Up);
float2 edge = saturate((size * 0.5 - abs(f - 0.5)) / px + 0.5);
float glazed = edge.x * edge.y;
float far = saturate(max(px.x, px.y) * 2.5 - 0.5);
float seed = frac(sin(dot(floor(UV), float2(12.9898, 78.233))) * 43758.5453);
float3 pane = Glass * lerp(0.6, 1.5, seed);
pane = lerp(pane, Wall * 0.8, step(0.86, seed) * step(f.y, 0.5) * (1.0 - step(0.7, Across)));
float lintel = 1.0 - 0.35 * edge.x * step(abs(f.y - 0.5 - Up * 0.5 - 0.04), 0.04);
float3 colour = lerp(Wall * lintel, pane, glazed);
float3 mean = lerp(Wall, Glass, size.x * size.y);
colour = lerp(colour, mean, far);
glazed = lerp(glazed, size.x * size.y, far);
if (Normal.z > 0.5)
{
    colour = float3(0.07, 0.068, 0.065);
    glazed = 0.0;
}
return float4(colour, glazed);
"""


def _feature_facade(folder):
    g = _feature_graph("M_FeatureFacade", folder)
    inputs = {
        "UV": g.node(unreal.MaterialExpressionTextureCoordinate),
        "Normal": g.node(unreal.MaterialExpressionVertexNormalWS),
        "Wall": g.mask(g.param("wall", (0.3, 0.27, 0.22)), "rgb"),
        "Glass": g.mask(g.param("glass", (0.03, 0.04, 0.05)), "rgb"),
        "Across": g.param("across", 0.45),
        "Up": g.param("up", 0.55),
    }
    pins = []
    for name in inputs:
        pin = unreal.CustomInput()
        pin.set_editor_property("input_name", name)
        pins.append(pin)
    facade = g.node(
        unreal.MaterialExpressionCustom,
        code=FACADE_HLSL,
        output_type=unreal.CustomMaterialOutputType.CMOT_FLOAT4,
        inputs=pins,
    )
    for name, source in inputs.items():
        g.link(source, facade, name)
    rough = g.lerp(g.param("rough", 0.8), g.const(0.12), g.mask(facade, "a"))
    g.output(g.mask(facade, "rgb"), rough=rough, specular=0.4)
    return g.finish(two_sided=True)


def _feature_textured(slot, source, metres, tint, folder):
    """A Poly Haven set on a feature mesh's own UVs, which make_features.py writes in metres
    (the cottages' plaster, slate and stone): one repeat every `metres`, times `tint`."""
    g = _feature_graph(f"M_Feature_{slot}", folder)
    uv = g.mul(g.node(unreal.MaterialExpressionTextureCoordinate), 1.0 / metres)
    t = g.texture_set(source, metres * 100, uv=uv)
    # Weathering over metres, as on the concrete, so a row of houses isn't one print.
    colour = g.mul(t["diff"], g.world_noise(0.003, 0.82, 1.06, 3))
    colour = g.mul(colour, g.mask(g.param("Tint", tuple(tint)), "rgb"))
    g.output(colour, t["nor"], g.saturate(t["rough"]), specular=0.4)
    return g.finish(two_sided=True)


# The features' concrete (bridge decks and parapets, the quay): Poly Haven's concrete_pavement
# box-mapped from the world, so the parapets' sides carry it as well as their tops. As a flat
# 0.42 paint it read as cream plaster in the low sun, the parapets blown out white beside the road
# up to Vael (the user's Cinematic shot, 14 Nov). The scan is about 0.2 linear; "Tint" greys it.
CONCRETE_TILE = 260.0  # cm


def _feature_concrete(folder):
    g = _feature_graph("M_FeatureConcrete", folder)
    world = g.node(unreal.MaterialExpressionWorldPosition)
    face = g.node(unreal.MaterialExpressionVertexNormalWS)
    # brushed_concrete, not concrete_pavement: the pavement scan is a grid of pavers, which ran
    # diagonally across every sidewalk not on a world axis (v203, Gemini).
    tex = lib.texture("brushed_concrete_diff_2k")
    rough_tex = lib.texture("brushed_concrete_rough_2k", "mask")
    # Each axis' weight: the normal's share along it, sharpened so the seams stay narrow.
    square = g.mul(face, face)
    weights = g.mul(square, square)
    total = g.op(unreal.MaterialExpressionDotProduct, weights, g.const((1.0, 1.0, 1.0)))
    weights = g.op(unreal.MaterialExpressionDivide, weights, total)
    colour = rough = None
    for axis, plane in (("r", "gb"), ("g", "rb"), ("b", "rg")):
        uv = g.mul(g.mask(world, plane), 1.0 / CONCRETE_TILE)
        w = g.mask(weights, axis)
        c = g.mul(g.mask(g.sample(tex, uv), "rgb"), w)
        r = g.mul(g.mask(g.sample(rough_tex, uv, "mask"), "r"), w)
        colour = c if colour is None else g.add(colour, c)
        rough = r if rough is None else g.add(rough, r)
    # Weathering over metres: some slabs a shade darker, as cast concrete is.
    # Toned to about 0.12 linear, as concrete_pavement under (0.58, 0.6, 0.64) was, so sunlit
    # city podiums don't clip white (v173: 9.17%), and from the scan's brown toward grey.
    colour = g.mul(colour, g.world_noise(0.0025, 0.75, 1.05, 3))
    colour = g.mul(colour, g.mask(g.param("Tint", (0.84, 0.93, 1.07)), "rgb"))
    g.output(colour, rough=g.saturate(g.add(rough, 0.1)), specular=0.4)
    return g.finish(two_sided=True)


# The lakefront's slabs (make_features' "promenade" slot): U across and V along each slab in
# metres from its corner, vertex colour R a random shade, G 1 at a worn nosing, B 1 at the lawn.
# As one box-mapped sheet of concrete the 5.7 m walk read as a bare slab.
SLAB = (1.9, 3.0)  # m, make_features.SLAB_WIDE and SLAB_LONG
SLAB_TONE = (0.145, 0.142, 0.134)  # linear; the scan's own mean is TRAIL_SCAN_MEAN


def _feature_promenade(folder):
    g = _feature_graph("M_FeaturePromenade", folder)
    coord = g.node(unreal.MaterialExpressionTextureCoordinate)
    vertex = g.node(unreal.MaterialExpressionVertexColor)
    shade, nosing, lawn = (g.mask(vertex, c) for c in "rgb")
    # Each slab takes the scan from its own place, so the finish breaks at the joints as cast
    # slabs do and the walk has no repeat.
    place = g.add(coord, g.mul(shade, g.mask(g.const((7.3, 3.1, 0.0)), "rg")))
    scan = g.texture_set(TRAIL_SCAN[0], 0, uv=g.mul(place, 1.0 / 1.9))
    tone = tuple(c / m for c, m in zip(SLAB_TONE, TRAIL_SCAN_MEAN, strict=True))
    colour = g.mul(g.mul(scan["diff"], g.const(tone)), g.add(g.mul(shade, 0.3), 0.85))
    normal = g.lerp(scan["nor"], g.const((0.0, 0.0, 1.0)), g.const(0.2))
    rough = scan["rough"]

    def to_edge(channel, size):
        """Metres to the slab's nearer joint across `channel`."""
        at = g.mask(coord, channel)
        return g.op(unreal.MaterialExpressionMin, at, g.add(g.mul(at, -1.0), size))

    gap = g.op(unreal.MaterialExpressionMin, to_edge("r", SLAB[0]), to_edge("g", SLAB[1]))
    blotch = g.world_noise(0.008, 0.0, 1.0, 3)
    # Stains: old spills and leaf tannin in blotches a metre or so across, some slabs only.
    stain = g.saturate(g.mul(g.add(blotch, -0.52), 5.0))
    colour = g.lerp(colour, g.mul(colour, g.const((0.62, 0.57, 0.5))), g.mul(stain, 0.7))
    # Dirt gathers a hand's width along the joints, and along the lawn's edging.
    grime = g.mul(g.saturate(g.mul(g.add(gap, -0.2), -5.0)), g.add(g.mul(blotch, 0.8), 0.2))
    grime = g.saturate(g.add(grime, g.mul(lawn, 0.5)))
    colour = g.lerp(colour, g.mul(colour, g.const((0.55, 0.5, 0.42))), g.mul(grime, 0.75))
    # The nosings over the water are knocked about: chipped to paler, rougher aggregate where the
    # scan is high.
    grain = g.op(unreal.MaterialExpressionDotProduct, scan["diff"], g.const((2.3, 4.5, 0.85)))
    worn = g.saturate(g.mul(g.add(nosing, -0.93), 14.0))
    chips = g.mul(worn, g.saturate(g.mul(g.add(grain, -0.95), 6.0)))
    colour = g.lerp(colour, g.mul(colour, 1.5), chips)
    # Green-black weed on the lowest steps, near the waterline (z = 0).
    height = g.mask(g.node(unreal.MaterialExpressionWorldPosition), "b")
    weed = g.saturate(g.mul(g.add(g.add(height, g.mul(blotch, 60.0)), -130.0), -1.0 / 70))
    colour = g.lerp(colour, g.const((0.022, 0.026, 0.014)), g.mul(weed, 0.8))
    # The joints: 14 mm, dark with packed dirt.
    joint = g.saturate(g.mul(g.add(gap, -0.007), -250.0))
    colour = g.lerp(colour, g.const((0.022, 0.019, 0.015)), joint)
    normal = g.lerp(normal, g.const((0.0, 0.0, 1.0)), joint)
    rough = g.lerp(rough, g.const(1.0), g.saturate(g.add(joint, grime)))
    colour, rough, normal = _wet_road(g, colour, rough, normal, wet_rough=0.18)
    g.output(colour, normal, g.saturate(rough), specular=0.3)
    g.material.set_editor_property("used_with_nanite", True)
    return g.finish(two_sided=True)


# The city's streets (make_features' "asphalt" slot). A flat 0.045 paint read as one featureless
# greybox slab under the downtown towers (v166, Gemini's QA, 27 Nov). The tiles' own UVs are
# face-planar, so this is the ridden roads' Megascans asphalt mapped from the world, with
# their cracked stretches, hard-edged repairs and weathering, a shade greyer than the bike path,
# and wet in the rain like them. No paint: the avenues' dashes are meshes of their own.
CITY_ASPHALT_DARKEN = 0.19


def _feature_asphalt(folder):
    g = _feature_graph("M_FeatureAsphalt", folder)
    tile = island.tile_cm("urban", "asphalt_road")
    d, n, m = (island.ms_texture("urban", "asphalt_road", k) for k in ("D", "N", "M"))
    uv = g.world_uv(tile)
    masks = g.sample(m, uv, "masks")
    colour = g.mask(g.sample(d, uv), "rgb")
    colour = g.op(unreal.MaterialExpressionMin, colour, g.const(ROAD_SPECK_CLAMP))
    normal = g.mask(g.sample(n, uv, "normal"), "rgb")
    ctile = island.tile_cm("shared", "cracked_asphalt")
    cd, cn = (island.ms_texture("shared", "cracked_asphalt", k) for k in ("D", "N"))
    cuv = g.world_uv(ctile, (0.21, 0.47))
    cracked = g.mul(g.saturate(g.mul(g.add(g.world_noise(0.004, -1.0, 2.0, 3), -0.4), 1.5)), 0.45)
    colour = g.lerp(colour, g.mul(g.mask(g.sample(cd, cuv), "rgb"), 0.9), cracked)
    normal = g.lerp(normal, g.mask(g.sample(cn, cuv, "normal"), "rgb"), cracked)
    # Repairs: hard-edged blocks on a 1.6 m grid of world cells, as on the ridden roads.
    world = g.node(unreal.MaterialExpressionWorldPosition)
    cell = g.mul(g.link(g.mul(world, 1 / 160), g.node(unreal.MaterialExpressionFloor)), 160.0)
    noise = g.node(
        unreal.MaterialExpressionNoise,
        scale=0.004,
        quality=2,
        levels=1,
        output_min=0.0,
        output_max=1.0,
    )
    g.link(cell, noise, "World Position")
    patch = g.saturate(g.mul(g.add(noise, -0.84), 40.0))
    colour = g.lerp(colour, g.mul(colour, 0.8), patch)
    colour = g.mul(colour, g.world_noise(0.001, 0.85, 1.12, 3))
    colour = g.mul(colour, g.world_noise(0.0003, 0.9, 1.08, 2))
    colour = g.mul(colour, g.param("darken", CITY_ASPHALT_DARKEN))
    colour = g.mul(colour, g.param("warm", ROAD_WARM))
    rough = g.op(unreal.MaterialExpressionMax, g.mask(masks, "g"), g.const(0.88))
    colour, rough, normal = _wet_road(g, colour, rough, normal)
    g.output(colour, normal, rough, specular=0.28, ao=g.mask(masks, "r"))
    return g.finish(two_sided=True)


def _feature_mesh(name, folder):
    """feat_<name>.gltf from the source, imported with Nanite off (thin parts: cables, lattice),
    and whether it was imported now. Each version of the file goes in a folder of its own, named
    by its hash, and is reused while it stands: a reimport over the old assets replaced the mesh
    but kept its textures and materials, so v167's darkened brick never reached the engine (the
    walk-ups' Textures still dated from v166)."""
    path = f"{SRC}/feat_{name}.gltf"
    with open(path, "rb") as f:
        digest = hashlib.sha1(f.read()).hexdigest()[:10]
    dest = f"{folder}/v{digest}"
    lib_ = unreal.EditorAssetLibrary
    if lib_.does_directory_exist(dest):
        for asset in lib_.list_assets(dest, recursive=True):
            if f"/SM_feat_{name}." in asset or asset.endswith(f"/SM_feat_{name}"):
                mesh = unreal.load_asset(asset)
                if isinstance(mesh, unreal.StaticMesh) and all(
                    m.get_editor_property("material_interface") is not None
                    for m in mesh.get_editor_property("static_materials")
                ):
                    return mesh, False
        # Half-saved folder from a crashed import (e.g. StaticMeshes without Materials/Textures):
        # clear it so Interchange re-imports the mesh together with its materials and textures.
        lib_.delete_directory(dest)
    task = unreal.AssetImportTask()
    task.filename = path
    task.destination_path = dest
    task.destination_name = f"SM_feat_{name}"
    task.replace_existing = True
    task.automated = True
    task.save = False
    lib.tools.import_asset_tasks([task])
    mesh = next(
        a
        for a in map(unreal.load_asset, task.get_editor_property("imported_object_paths"))
        if isinstance(a, unreal.StaticMesh)
    )
    # The textures and materials too, so a later session can reuse the folder.
    lib_.save_directory(dest, only_if_is_dirty=True, recursive=True)
    return mesh, True


def _slots(mesh, paints):
    """{slot index: paint} by the glTF material names the slots carry."""
    out = {}
    for i, m in enumerate(mesh.get_editor_property("static_materials")):
        name = str(m.get_editor_property("material_slot_name"))
        for paint, material in paints.items():
            if name == paint or name.startswith(f"{paint}_") or name.endswith(f"_{paint}"):
                out[i] = material
    return out


def _prune_hashed_features(folder, used_hashed):
    """Remove superseded v<10-hex> kit folders under `folder` so albedo/kit iterations don't
    accumulate unboundedly on disk."""
    rel = folder.removeprefix("/Game/").lstrip("/")
    root = os.path.join(unreal.Paths.project_content_dir(), rel)
    if not os.path.isdir(root):
        return
    lib_ = unreal.EditorAssetLibrary
    pruned = 0
    for entry in sorted(os.listdir(root)):
        if (
            len(entry) == 11
            and entry[0] == "v"
            and all(c in "0123456789abcdef" for c in entry[1:])
            and entry not in used_hashed
            and os.path.isdir(os.path.join(root, entry))
            and lib_.delete_directory(f"{folder}/{entry}")
        ):
            pruned += 1
    if pruned:
        log(f"features: pruned {pruned} superseded hashed kit folders")


def _file_sha1(paths):
    h = hashlib.sha1()
    found = False
    for p in paths:
        if os.path.isfile(p):
            found = True
            with open(p, "rb") as f:
                for chunk in iter(lambda: f.read(1 << 20), b""):
                    h.update(chunk)
    return h.hexdigest()[:12] if found else None


def _stamps_path():
    return os.path.join(unreal.Paths.project_saved_dir(), "oc_dress_stamps.json")


def _load_stamps():
    try:
        with open(_stamps_path()) as f:
            return json.load(f)
    except (OSError, ValueError):
        return {}


def _save_stamp(key, digest):
    if not digest:
        return
    data = _load_stamps()
    data[f"{LEVEL}:{key}"] = digest
    with open(_stamps_path(), "w") as f:
        json.dump(data, f, indent=1)


def _stage_hashes():
    return {
        "trees": _file_sha1([f"{SRC}/trees.json", f"{SRC}/trees_far.json"]),
        "features": _file_sha1([f"{SRC}/features.json"]),
        "roads": _file_sha1([f"{SRC}/routes.json"]),
    }


def _turf_blade(folder):
    """MI_Blade for blades placed as features, on the town's parkway: with no road fold, as
    the parkway sits inside the town's fold map (make_world_level.town_strips), which folds the
    ground's own blades under it. One per build."""
    if folder not in _TURF:
        saved = _saved(f"{folder}/MI_BladeTurf")
        if saved is not None:
            _TURF[folder] = saved
            return saved
        parent = unreal.load_asset("/Game/Climb/Blades/MI_Blade")
        _TURF[folder] = lib.instance(
            "MI_BladeTurf", parent, folder, scalars={"Road clear": -1.0, "Road lean": 0.0}
        )
    return _TURF[folder]


_TURF = {}


def features(paints):
    """features.json (make_features.py): the bridges, harbour, wind farm, power lines and rock
    formations. Kit meshes and the Megascans rocks go into instanced groups; the turbines'
    rotors are actors of their own, spun by a rotating movement."""
    spec = _features()
    if not spec:
        log("features: none")
        return
    folder = f"{LEVEL.rsplit('/', 1)[0]}/Features"
    meshes, materials, used_hashed = {}, {}, set()
    for key, source in spec["meshes"].items():
        if source.startswith("gltf:"):
            mesh, fresh = _feature_mesh(source[5:], folder)
            parts = mesh.get_path_name().split("/")
            for part in parts:
                if len(part) == 11 and part[0] == "v":
                    used_hashed.add(part)
                    break
            if fresh:
                # Spread fresh imports over frames: a kit brings up to ~30 textures, and every
                # kit imported in one frame failed the Vulkan bindless-descriptor assert, as the
                # city's 780 street meshes had (h4h_kit_reimport_v169, h4a_city_v166).
                yield
                yield
            # Coastal W-beam bent guardrails are gltf: sources; give them the same dark
            # galvanized steel material as the scanned straight panels (not plain "railsteel").
            if source[5:].startswith("pch_rail_bent_") and paints.get("guardrail") is not None:
                slots = mesh.get_editor_property("static_materials")
                materials[mesh.get_path_name()] = {
                    i: paints["guardrail"] for i in range(len(slots))
                }
            elif not source[5:].startswith(("606_", "alpine_chalet_")):
                materials[mesh.get_path_name()] = _slots(mesh, paints)
        else:
            mesh = unreal.load_asset(source)
            if mesh is None:
                unreal.log_warning(f"CLIMB features: no {source}")
                continue
            if source.startswith("/Engine/"):  # the quay's cubes: concrete
                materials[mesh.get_path_name()] = {0: paints["concrete"]}
            if source.startswith("/Game/Climb/Blades/"):  # the parkway's turf (main_street)
                materials[mesh.get_path_name()] = {0: _turf_blade(folder)}
            # Coastal W-beam guardrails: dark galvanized steel instead of the bright scan MI.
            if "/modular_metal_guardrail_kit/" in source and paints.get("guardrail") is not None:
                slots = mesh.get_editor_property("static_materials")
                materials[mesh.get_path_name()] = {
                    i: paints["guardrail"] for i in range(len(slots))
                }
            # The bus shelter's panes are translucent, which Nanite can't draw ("Invalid material
            # [glass] used on Nanite static mesh [bus_stop_LOD0]", the user's log, 1 Dec): draw
            # the shelter without Nanite so its glass stays see-through. It's a few hundred tris.
            if source.endswith("/bus_stop/bus_stop_LOD0"):
                nanite = mesh.get_editor_property("nanite_settings")
                if nanite.enabled:
                    nanite.enabled = False
                    mesh.set_editor_property("nanite_settings", nanite)
                    unreal.EditorAssetLibrary.save_loaded_asset(mesh)
                    unreal.log("CLIMB features: bus_stop_LOD0 off Nanite for its glass")
            # The city's iron street lamps: the bulb and its glass lit by the lamps' switch.
            if source.endswith("/old_street_lamp/Bulb"):
                materials[mesh.get_path_name()] = {0: lamp_glass("M_LampBulb", (9.0, 6.0, 2.4))}
            if source.endswith("/old_street_lamp/Glass_cover"):
                materials[mesh.get_path_name()] = {
                    0: lamp_glass("M_LampGlass", (2.2, 1.5, 0.7), base=(0.82, 0.78, 0.7), rough=0.3)
                }
        meshes[key] = mesh
    groups = {name: lib.Instances(f"Features/{name}") for name in spec["groups"]}
    count = 0
    landmarks = sibling("world_landmarks") if LEVEL == "/Game/World/L_World" else None
    for group, key, x, y, z, yaw, scale, pitch, roll in spec["items"]:
        if LEVEL == "/Game/World/L_World" and key in ("bridge_0", "bridge_1"):
            continue  # Both Sounds are dressed with the road, including the East banks.
        if landmarks and landmarks.obscures(group, x, y):
            continue
        if key not in meshes:
            continue
        groups[group].add(meshes[key], (x, y, z), yaw, scale, pitch=pitch, roll=roll)
        count += 1
    for name, instances in groups.items():
        g = spec["groups"][name]
        instances.commit(cull=g["cull"] or None, shadows=g["shadows"], materials=materials)
    for key, x, y, z, yaw, rate, phase in spec["spin"]:
        mesh = meshes[key]
        actor = lib.mesh_actor(
            mesh,
            (x, y, z),
            yaw,
            label="Rotor",
            folder="Features/Rotors",
            materials=materials.get(mesh.get_path_name()),
            roll=phase,
        )
        actor.static_mesh_component.set_editor_property(
            "mobility", unreal.ComponentMobility.MOVABLE
        )
        root = lib.subobjects.k2_gather_subobject_data_for_instance(actor)[0]
        handle, _fail = lib.subobjects.add_new_subobject(
            unreal.AddNewSubobjectParams(
                parent_handle=root,
                new_class=unreal.RotatingMovementComponent,
                blueprint_context=None,
            )
        )
        spin = unreal.SubobjectDataBlueprintFunctionLibrary.get_object(
            unreal.SubobjectDataBlueprintFunctionLibrary.get_data(handle)
        )
        spin.set_editor_property("rotation_rate", unreal.Rotator(rate, 0.0, 0.0))  # roll: about X
        spin.set_editor_property("rotation_in_local_space", True)
    log(f"features: {count} placed, {len(spec['spin'])} rotors")
    if not TEST:  # a test level uses a subset; never prune the hub's other kits
        _prune_hashed_features(folder, used_hashed)


_snap_stretches_to_nodes = route_regions.snap_stretches_to_nodes


def track():
    """The ride as the level's DA_RideTrack: up the stretch and back down, or, for the world's
    rides (info.json's "rides", the default first), once round each loop by stretches, with no
    weather rows so the level's own light stays. The default is DA_RideTrack, which lists the
    others, each DA_Route_<key>, for the start page's route choice."""
    prefix = "ride_" if INNER_SOUND else ""
    with open(f"{SRC}/{prefix}routes.json") as f:
        routes = json.load(f)
    with open(f"{SRC}/{prefix}info.json") as f:
        info = json.load(f)
    rides = info.get("rides") or ([info["ride"]] if info.get("ride") else [None])
    net = routes.get("network")
    others = [
        _track(
            "DA_Route_"
            + (r["key"].replace(" ", "_").replace("+", "and") if INNER_SOUND else r["key"]),
            routes["routes"][r["key"]],
            r,
            info,
            network_ref=net,
        )
        for r in rides[1:]
    ]
    _track("DA_RideTrack", routes["island"], rides[0], info, others, net, network_ref=net)


def _network(t, net):
    """routes.json's "network" on the default track, for the rider's own routes (RouteGraph.h):
    the junctions, and each road and turn as a run of NetPoints at the rider's line."""
    points = []

    def run(xyz):
        first = len(points)
        points.extend(unreal.Vector(x * 100, y * 100, z * 100 - 6) for x, y, z in xyz)
        return first, len(xyz)

    nodes = []
    for n in net["nodes"]:
        node = unreal.RideNetNode()
        node.set_editor_property("id", n["id"])
        node.set_editor_property("name", n["name"])
        node.set_editor_property("named", bool(n["named"]))
        x, y, z = n["xyz"]
        node.set_editor_property("position", unreal.Vector(x * 100, y * 100, z * 100 - 6))
        nodes.append(node)
    index, roads = {}, []
    for i, r in enumerate(net["roads"]):
        index[r["id"]] = i
        road = unreal.RideNetRoad()
        road.set_editor_property("a", r["a"])
        road.set_editor_property("b", r["b"])
        first, count = run(r["xyz"])
        road.set_editor_property("first", first)
        road.set_editor_property("count", count)
        road.set_editor_property("islands", list(r["islands"]))
        roads.append(road)
    turns = []
    for tn in net["turns"]:
        turn = unreal.RideNetTurn()
        turn.set_editor_property("node", tn["node"])
        turn.set_editor_property("from_road", index[tn["from"]])
        turn.set_editor_property("from_b", tn["from_end"] == "b")
        turn.set_editor_property("to_road", index[tn["to"]])
        turn.set_editor_property("to_a", tn["to_end"] == "a")
        first, count = run(tn["xyz"])
        turn.set_editor_property("first", first)
        turn.set_editor_property("count", count)
        turns.append(turn)
    t.set_editor_property("net_nodes", nodes)
    t.set_editor_property("net_roads", roads)
    t.set_editor_property("net_turns", turns)
    t.set_editor_property("net_points", points)
    log(
        f"track network: {len(nodes)} junctions, {len(roads)} roads, {len(turns)} turns, "
        f"{len(points)} points"
    )


def _track(asset, centre, ride, info, others=(), network=None, network_ref=None):
    cls = unreal.load_class(None, "/Script/Veloverse.RideTrack")
    factory = unreal.DataAssetFactory()
    factory.set_editor_property("data_asset_class", cls)
    t = lib.fresh(asset, RIDE, cls, factory)
    # The rider's line 6 cm under the tarmac, as on the island.
    t.set_editor_property(
        "centre", [unreal.Vector(x * 100, y * 100, z * 100 - 6) for x, y, z in centre]
    )
    t.set_editor_property("closed", False)
    t.set_editor_property("title", "Hero stretch")
    t.set_editor_property("blurb", "A kilometre up through the beech and spruce, and back down.")
    t.set_editor_property("step", 100.0)
    # cm left of the centre line: the hero's wide climb keeps well left; the world's narrow
    # path and two-lane asphalt ride near the middle (info.json's "keep_left").
    t.set_editor_property("keep_left", float(info.get("keep_left", 160.0)))
    t.set_editor_property("sun_azimuth", -62.0)
    t.set_editor_property("routes", list(others))
    coast = unreal.load_asset("/Game/Coast/Ride/DA_RideTrack")
    for prop in ("rain_shell", "collection"):
        t.set_editor_property(prop, coast.get_editor_property(prop))
    row = unreal.RideWeather()
    row.set_editor_property("metres", 0.0)
    t.set_editor_property("weather", [row])
    stretch = unreal.RideStretch()
    stretch.set_editor_property("name", "Hero stretch")
    t.set_editor_property("stretches", [stretch])
    if ride:
        t.set_editor_property("closed", ride["closed"])
        t.set_editor_property("title", ride["title"])
        t.set_editor_property("blurb", ride["blurb"])
        if INNER_SOUND:
            t.set_editor_property("reverse_blurb", ride.get("reverse_blurb", ""))
        t.set_editor_property("weather", [])
        # Snap each region transition onto its nearest named road-graph node.
        runs = []
        for name, start in _snap_stretches_to_nodes(
            centre, ride["stretches"], network_ref or network
        ):
            run = unreal.RideStretch()
            run.set_editor_property("name", name)
            run.set_editor_property("metres", start)
            runs.append(run)
        t.set_editor_property("stretches", runs)
        t.set_editor_property("start_at", ride.get("start", ""))
    if network is not None:
        _network(t, network)
    assets.save_loaded_asset(t, False)
    log(f"track {asset}: {len(centre)} m, {ride['title'] + ' loop' if ride else 'out and back'}")
    return t


DRESSING = (
    "Road",
    "Rail",
    "Trail",
    "Roundabout",
    "Trees",
    "Props",
    "Sea",
    "Features",
)  # outliner folders the dress stage owns
ONLY_GROUPS = {
    "roads": ("Road", "Rail", "Trail", "Roundabout", "Props", "Sea"),
    "features": ("Features",),
    "trees": ("Trees",),
}


def _want(group):
    return ONLY is None or group in ONLY


def drop_sky_dome():
    """The OpenWorld template's SM_SkySphere: the level's SkyAtmosphere draws the sky, and the
    dome, not covering the whole view, printed the engine's "skydome mesh" warning in rides."""
    for actor in actors.get_all_level_actors():
        if not isinstance(actor, unreal.StaticMeshActor):
            continue
        mesh = actor.static_mesh_component.get_editor_property("static_mesh")
        if mesh is not None and mesh.get_name() == "SM_SkySphere":
            actors.destroy_actor(actor)
            log("dropped the template's sky sphere")


def fresh_level(ground):
    if assets.does_asset_exist(LEVEL):
        assets.delete_asset(LEVEL)
    world = unreal.EditorLoadingAndSavingUtils.new_map_from_template(
        "/Engine/Maps/Templates/OpenWorld", False
    )
    for actor in actors.get_all_level_actors():
        if isinstance(actor, unreal.LandscapeProxy):
            actors.destroy_actor(actor)
    drop_sky_dome()
    if not unreal.EditorLoadingAndSavingUtils.save_map(world, LEVEL):
        raise RuntimeError(f"could not save {LEVEL}")
    landscape(world, ground)
    return world


def undress():
    """Open the saved level with every actor loaded, and remove the dressing (only ONLY's
    groups', when set)."""
    owned = DRESSING if ONLY is None else tuple(f for g in ONLY for f in ONLY_GROUPS[g])
    if not assets.does_asset_exist(LEVEL):
        raise RuntimeError(f"no {LEVEL} to dress: build it with OC_STAGE=all or ground first")
    world = unreal.EditorLoadingAndSavingUtils.load_map(LEVEL)
    # World partition loads only what an editor region asks for; the dressing is spread over
    # all of it, so load every actor first or most of it would survive.
    wp = getattr(unreal, "WorldPartitionBlueprintLibrary", None)
    if wp is not None:
        wp.load_actors([d.guid for d in wp.get_actor_descs()])
    else:
        unreal.log_warning("CLIMB no WorldPartitionBlueprintLibrary: unloaded dressing stays")
    drop_sky_dome()  # levels built before the template's dome was dropped
    gone = 0
    for actor in actors.get_all_level_actors():
        folder = str(actor.get_folder_path())
        foliage = actor.get_actor_label() == "Global Foliage" and _want("trees")
        if folder.split("/")[0] in owned or foliage:
            actors.destroy_actor(actor)
            gone += 1
    log(f"undressed: {gone} actors")
    return world


def production_light():
    """Bake the daylight (oc_climb's HUB_LIGHT and FOG_LOOK) into a fresh level, test or hub, so
    its saved lighting is the game's without a look after every build, and the sun isn't left
    where the OpenWorld template has it."""
    oc = sibling("oc_climb")
    oc._fog(oc.FOG_LOOK)
    yield 10
    oc._post(oc.HUB_LIGHT)
    yield 10


def main():
    """The build as steps. Each yield hands the editor frames (GAP, or the number yielded) before
    the next step."""
    log(f"stage {STAGE}")
    strand = None
    if LEVEL == "/Game/World/L_World" and STAGE in ("all", "dress", "beach") and _want("roads"):
        island.FOLDER = FOLDER
        strand = yield from beach_assets()
        if STAGE == "beach":
            world = open_level()
            yield
            dress_beach(*strand)
            yield
            save(world)
            return
    if STAGE not in ("all", "ground", "dress", "stills", "feet"):
        raise RuntimeError(f"OC_STAGE {STAGE!r}: use all, ground, dress, stills or feet")
    if STAGE == "feet":  # only where each tree's trunk stands in its mesh (tree_foot), logged
        tree_variants()
        return
    if STAGE == "stills":
        yield from stills(open_level())
        return
    global ONLY
    if ONLY is not None and (STAGE != "dress" or set(ONLY) - set(ONLY_GROUPS)):
        raise RuntimeError(f"only {ONLY}: a dress stage of {sorted(ONLY_GROUPS)}")
    if INNER_SOUND and STAGE == "all":
        raise RuntimeError("Build Inner Sound in separate ground and dress stages")
    if INNER_SOUND and STAGE == "ground":
        # Neither own_ground_steps nor feature_material_steps: shared assets are read-only.
        world = fresh_level(ground_instance(None))
        yield
        yield from production_light()
        save(world)
        return
    if INNER_SOUND and STAGE == "dress":
        inner = sibling("inner_sound")
        island.FOLDER = FOLDER
        water = sea_material()
        yield 10
        world = undress()
        yield 10
        if _want("roads"):
            yield from roads(None)
            track()
            sea(water)
            save(world)
            yield 10
        if _want("features"):
            yield from inner.place(lib, SRC, water)
            save(world)
            yield 10
        if _want("trees"):
            trees()
            yield 10
            save(world)
        yield from inner.sweep(world, SRC)
        return
    hashes = _stage_hashes()
    if STAGE == "dress" and ONLY is not None and "trees" not in ONLY:
        stamps = _load_stamps()
        prev_trees = stamps.get(f"{LEVEL}:trees")
        if prev_trees and hashes["trees"] and prev_trees != hashes["trees"]:
            log("stale trees.json detected — auto-including trees in dress")
            ONLY = set(ONLY) | {"trees"}
    if STAGE == "dress":
        island.FOLDER = FOLDER
        road = path = trail = rounds = water = horizon = dressing = paints = None
        # The materials before the level loads (no compile with them in view), a frame apart:
        # all in one frame failed a Vulkan bindless-descriptor assert (h9t, 30 Nov).
        if _want("roads"):
            road = road_material()
            yield
            path = path_instance(path_material()) if _has_paths() else None
            if os.environ.get("OC_PATH") == "road":  # bisecting: the path pieces as road
                path = None
            yield
            trail = trail_materials() if _has_trail() else None
            yield
            rounds = roundabout_materials() if _has_roundabouts() else None
            water = sea_material()
            horizon = far_material()
            yield
            dressing = dressing_materials()
            yield
        if _want("features"):
            paints = {}
            yield from feature_material_steps(paints)
        yield
        world = undress()
    else:
        if OWN:
            oc = sibling("oc_climb")
            ground = ground_instance((yield from oc.own_ground_steps()))
            oc.own_tune()
            road = road_material()
            yield
        else:
            ground, road = materials()
        path = path_instance(path_material()) if _has_paths() else None
        trail = trail_materials() if _has_trail() else None
        rounds = roundabout_materials() if _has_roundabouts() else None
        water = sea_material()
        horizon = far_material()
        dressing = dressing_materials()
        yield
        paints = {}
        yield from feature_material_steps(paints)
        yield
        world = fresh_level(ground)
    if STAGE in ("all", "ground"):
        yield from production_light()
    yield
    save(world)
    if STAGE == "ground":
        return
    yield
    if _want("roads"):
        yield from _dress_roads(road, path, trail, rounds, dressing, water, horizon)
        if strand:
            dress_beach(*strand)
        save(world)
        _save_stamp("roads", hashes["roads"])
        yield
    if paints:
        yield from features(paints)
        if LEVEL == "/Game/World/L_World":
            sibling("world_landmarks").place(lib)
        yield
        save(world)
        _save_stamp("features", hashes["features"])
        yield
    # The trees last, saved on their own: thousands of actors on top of a fresh landscape
    # got the editor killed for memory as it saved them all together.
    if _want("trees"):
        trees()
        yield
        save(world)
        _save_stamp("trees", hashes["trees"])
    if STILLS_TOO:
        yield from stills(world)


def _dress_roads(road, path, trail, rounds, dressing, water, horizon):
    """The roads group: the road pieces, rails, props, trail dressing, roundabouts, the ride
    track, the sea and the far hills."""
    yield from roads(road, path, trail[0] if trail else None)
    if _has_paths():  # the world: its ground writes the RVT the road edges read
        rvt_volume()
    timber, posts, logs = dressing
    if posts is not None:
        rails(timber, posts)
    if logs is not None:
        props(timber, logs)
    if trail is not None and _listed("trail.json"):
        trail_dressing(trail[1], trail[2])
    if rounds is not None:
        roundabouts(*rounds)
    if not TEST:
        track()
    sea(water)
    if horizon is not None:
        far(horizon)
    yield


def _views():
    """info.json's views ([name, eye, target] in m), if the generator chose them: the world's
    ride has one per stretch."""
    try:
        with open(f"{SRC}/info.json") as f:
            views = json.load(f).get("views")
    except OSError:
        return None
    views = list(views or []) + list((_features() or {}).get("views", []))
    if not views:
        return None
    return [(n, tuple(v * 100 for v in p), tuple(v * 100 for v in a)) for n, p, a in views]


def cameras():
    """(name, position, look-at) in cm: a rider's eye along the road, looking 30 m up it, and
    one from above the hairpin back down the lower traverse; or info.json's views."""
    views = _views()
    if views:
        return views
    with open(f"{SRC}/routes.json") as f:
        ride = json.load(f)["island"]
    up = ride[: len(ride) // 2 + 1]
    out = []
    for frac in SHOTS:
        k = int(frac * (len(up) - 31))
        (x, y, z), (ax, ay, az) = up[k], up[k + 30]
        out.append((f"road_{round(frac * 100):02d}", (x, y, z + 1.6), (ax, ay, az + 1.2)))
    x, y, z = up[len(up) // 2]
    ax, ay, az = up[len(up) // 5]
    out.append(("hairpin_above", (x + 30, y + 40, z + 45), (ax, ay, az)))
    # The bench from the path, 7 m in front of it and a little to one side.
    if os.path.exists(f"{SRC}/props.json"):
        with open(f"{SRC}/props.json") as f:
            bench = [p for p in json.load(f) if p[0] == "bench"]
        if bench:
            _, bx, by, bz, yaw = bench[0]
            r = math.radians(yaw + 20)
            eye = (bx / 100 + 7 * math.cos(r), by / 100 + 7 * math.sin(r), bz / 100 + 1.6)
            out.append(("bench", eye, (bx / 100, by / 100, bz / 100 + 0.5)))
    return [(n, tuple(v * 100 for v in p), tuple(v * 100 for v in a)) for n, p, a in out]


def stills(world):
    """Shot from the editor's own viewport, moved to each view: a stand-alone camera doesn't
    drive grass, texture streaming or tree LODs, so its shots had no grass and blocky trees."""
    os.makedirs(STILLS, exist_ok=True)
    editor = unreal.UnrealEditorSubsystem()
    yield 60  # let the level's streaming, Nanite and lighting settle
    for name, where, target in cameras():
        eye = unreal.Vector(*where)
        rot = unreal.MathLibrary.find_look_at_rotation(eye, unreal.Vector(*target))
        editor.set_level_viewport_camera_info(eye, rot)
        yield 120  # grass, textures and shadows stream in around the new view
        unreal.AutomationLibrary.take_high_res_screenshot(1280, 720, f"{STILLS}/{name}.png")
        yield 30  # the shot is written a few frames later
        log(f"still {STILLS}/{name}.png")


def open_level():
    """L_Hero with every actor loaded. Reloading it while it's open crashed the editor."""
    world = unreal.UnrealEditorSubsystem().get_editor_world()
    if not world or world.get_path_name().split(".")[0] != LEVEL:
        world = unreal.EditorLoadingAndSavingUtils.load_map(LEVEL)
    wp = getattr(unreal, "WorldPartitionBlueprintLibrary", None)
    if wp is not None:
        descs = wp.get_actor_descs()
        if os.environ.get("OC_NO_SKELETAL") or globals().get("NO_SKELETAL"):
            # The skeletal PVE trees overflow the GPU's skinning buffer, and the Radeon driver
            # has crashed three times with them loaded.
            keep = [d for d in descs if "SkeletalMeshActor" not in str(d.native_class)]
            log(f"open_level: leaving {len(descs) - len(keep)} skeletal trees unloaded")
            descs = keep
        wp.load_actors([d.guid for d in descs])
    return world


def save(world):
    if OWN:
        sibling("oc_climb").save_dirty()
    else:
        unreal.EditorLoadingAndSavingUtils.save_dirty_packages(True, True)
    unreal.EditorLoadingAndSavingUtils.save_map(world, LEVEL)
    log(f"saved {LEVEL}")


# Run from a tick callback, not in one go: a whole build inside one Python call is one editor
# frame, and the Radeon Vulkan driver crashed (vkAllocateCommandBuffers) saving the landscape at
# the end of one. Between steps the editor ticks and its renderer catches up.
GAP = 10  # frames between steps
steps, wait, handle = None, 0, None


busy = False


def tick(_delta):
    global wait, busy
    # A step can pump the editor's frames itself (material builds, progress dialogs), which
    # calls this again inside it: skip those.
    if busy:
        return
    if wait > 0:
        wait -= 1
        return
    busy = True
    try:
        frames = next(steps)
        wait = GAP if frames is None else frames
    except StopIteration:
        finish()
    except Exception:
        # Logged here: quitting first leaves the editor no time to log the error itself.
        unreal.log_error(f"CLIMB failed: {traceback.format_exc()}")
        finish()
    finally:
        busy = False


def finish():
    unreal.unregister_slate_post_tick_callback(handle)
    unreal.SystemLibrary.quit_editor()


# Only running this file as the script builds. Imported, or loaded by a ue_serve.py command
# (OC_LIBRARY set), it only defines main(): a plain import once started a whole build and left the
# shared content half replaced.
if __name__ == "__main__" and not globals().get("OC_LIBRARY"):
    # -ExecutePythonScript closes the editor once the script returns unless told not to.
    unreal.EditorPythonScripting.set_keep_python_script_alive(True)
    steps = main()
    handle = unreal.register_slate_post_tick_callback(tick)
