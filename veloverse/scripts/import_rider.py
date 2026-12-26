"""Imports the Blender rider (rider/build_rider.py's rider.fbx) into /Game/Rider/Body.

    OC_STAGE=import bash scripts/ue_run.sh import_rider.py rider_import.log
    OC_STAGE=assign bash scripts/ue_run.sh import_rider.py rider_assign.log

OC_STAGE=textures re-imports only the body's maps over an imported rider of the same mesh.

    OC_RIDER_DEST=/Game/Rider/Body_Female imports another variant beside the shared one instead
    of replacing it (choose-rider-body-and-bike-in-settings-kit-m); the destination folder is
    deleted first, so never point it at the live folder with a different OC_RIDER_FBX.

Two stages, as import_bike_parts.py, because Interchange rewrites a mesh's slots after import
returns. The FBX is regenerated, not committed: OC_RIDER_FBX names its folder (default
/workspace/ue/fab_prep/rider), which also holds the T_*.png textures. A stem's
T_*_Roughness.png, when the export has one (the body's, from 289ef49d), drives that stem's
roughness in place of the constant.

The skeletal mesh lands as SK_Rider, its three efforts as A_Rider_Pedal_Easy, A_Rider_Pedal
(aero, the default) and A_Rider_Pedal_Hard, and the arms' view over the bars as A_Rider_Cockpit:
each a crank revolution, frames 0-59 at 30 fps, sharing
crank timing, which RidePawn plays at its crank angle and blends by W/kg (rider/README.md). The
rider keeps the bike's frame (the ground under the bottom bracket, +X forward, the drive side +Y),
so it sits under Bike at the bike parts' origin. The assign stage logs the mesh's bounds, bones
and the takes' lengths.
"""

import datetime
import hashlib
import importlib.util
import json
import os
import subprocess

import unreal

here = os.path.dirname(os.path.abspath(globals().get("__file__") or "/workspace/ue/scripts/x.py"))
spec = importlib.util.spec_from_file_location("ue_lib", os.path.join(here, "ue_lib.py"))
lib = importlib.util.module_from_spec(spec)
spec.loader.exec_module(lib)

SRC = os.environ.get("OC_RIDER_FBX", "/workspace/ue/fab_prep/rider")
FOLDER = os.environ.get("OC_RIDER_DEST", "/Game/Rider/Body")
STAGE = os.environ.get("OC_STAGE", "import")
SOURCE_NOTE = "source.json"
STEMS = ("Body", "Helmet", "Shoe")
SUFFIX = {
    "D": "BaseColor",
    "N": "Normal",
    "R": "Roughness",
    "M": "Mask",
    "M2": "Mask2",
    "S": "Shade",
    "NB": "NormalBare",
}
LINEAR = ("R", "M", "M2", "S")  # data, not colour: sRGB off, compressed as masks
# The shorts' matte stretch fabric (the user, 21 Dec: "the pants are really shiny"). Black
# shorts have next to no diffuse, so the default specular and a knit's roughness read as gloss.
SHORTS_ROUGH, SHORTS_SPECULAR = 0.85, 0.2
# The tint masks' channels per stem (rider/README.md's "Tint masks"), in the order RidePawn's
# kit sets C1..C7: the body's T_Body_Mask then T_Body_Mask2, the helmet's and shoe's one mask.
CHANNELS = {
    "Body": (
        ("T_Body_Mask", ("jersey", "accent", "shorts")),
        ("T_Body_Mask2", ("socks", "hair", "skin")),
    ),
    "Helmet": (("T_Helmet_Mask", ("shell", "rim", "vents")),),
    "Shoe": (("T_Shoe_Mask", ("upper", "trim", "cleat")),),
}

# Slot: (linear colour, roughness, metallic), from rider/README.md's materials table.
FLAT = {
    "M_Lens": ((0.025, 0.090, 0.145), 0.09, 0.65),
    "M_Strap": ((0.012, 0.012, 0.013), 0.70, 0.0),
    "M_Hair": ((0.030, 0.019, 0.012), 0.60, 0.0),
}
# Slot: (texture stem, roughness). The kit is painted on the body, so it shares the skin's maps.
TEXTURED = {
    "M_Skin": ("Body", 0.50),
    "M_Kit": ("Body", 0.62),
    "M_Helmet": ("Helmet", 0.30),
    "M_Shoe": ("Shoe", 0.38),
}


def log(message):
    unreal.log(f"RIDER {message}")


def content_dir(folder=None):
    """Disk folder for an Unreal /Game/... package path."""
    target = FOLDER if folder is None else folder
    if not target.startswith("/Game/"):
        raise ValueError(f"expected /Game/... folder, got {target}")
    parts = [p for p in target[len("/Game/") :].split("/") if p]
    return os.path.join(unreal.Paths.project_content_dir(), *parts)


def source_note_path(folder=None):
    return os.path.join(content_dir(folder), SOURCE_NOTE)


def read_source_note(path):
    """Read an existing source.json note, or return None if absent or unreadable."""
    if not os.path.isfile(path):
        return None
    try:
        with open(path) as f:
            data = json.load(f)
    except (OSError, ValueError) as error:
        log(f"warning: could not read current source note at {path}: {error}")
        return None
    return data if isinstance(data, dict) else None


def format_source_note(note):
    digest = str(note.get("export_hash") or "unknown")[:12]
    text = (
        f"stage={note.get('stage', 'unknown')} "
        f"export={note.get('export_path', 'unknown')} "
        f"hash={digest} "
        f"bike={note.get('bike', 'unknown')} "
        f"commit={note.get('commit', 'unknown')} "
        f"date={note.get('date', 'unknown')}"
    )
    if note.get("variant"):
        text += f" variant={note['variant']}"
    if note.get("kit"):
        text += f" kit={note['kit']}"
    return text


def print_current_source(path):
    """Log the current source note before overwriting its folder, and return it (or None)."""
    current = read_source_note(path)
    if current is None:
        log(f"no current source note at {path}")
        return None
    log(f"current source note ({path}): {format_source_note(current)}")
    if isinstance(current.get("mesh_source"), dict):
        log(f"current mesh source: {format_source_note(current['mesh_source'])}")
    return current


def file_sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def export_hash(src, filenames):
    """Return (combined_sha256, {name: sha256}) for the imported files in `src`."""
    files = {name: file_sha256(os.path.join(src, name)) for name in sorted(set(filenames))}
    combined = hashlib.sha256()
    for name, digest in files.items():
        combined.update(f"{name}:{digest}\n".encode())
    return combined.hexdigest(), files


def read_export_stats(src):
    path = os.path.join(src, "stats.json")
    if not os.path.isfile(path):
        return {}
    try:
        with open(path) as f:
            data = json.load(f)
    except (OSError, ValueError):
        return {}
    return data if isinstance(data, dict) else {}


def detect_bike(stats=None):
    """Best-effort bike identifier from env vars or the export's stats.json."""
    env_bike = os.environ.get("OC_RIDER_BIKE", "").strip()
    if env_bike:
        return env_bike
    if stats:
        for key in ("bike", "bike_name"):
            value = stats.get(key)
            if isinstance(value, str) and value.strip():
                return value.strip()
        blend = stats.get("bike_blend")
        if isinstance(blend, str) and blend.strip():
            return os.path.splitext(os.path.basename(blend.strip()))[0]
    bike_dir = os.environ.get("OC_BIKE_FBX", "").strip()
    if bike_dir:
        return os.path.basename(bike_dir.rstrip(os.sep)) or bike_dir
    return "unknown"


def detect_commit(repo_dir=here):
    """Best-effort git commit hash (with -dirty if tracked files are modified)."""
    env_commit = os.environ.get("OC_RIDER_COMMIT", "").strip()
    if env_commit:
        return env_commit
    try:
        head = subprocess.run(
            ["git", "rev-parse", "--short=12", "HEAD"],
            cwd=repo_dir,
            check=True,
            capture_output=True,
            text=True,
            timeout=5,
        ).stdout.strip()
        dirty = (
            subprocess.run(
                ["git", "diff", "--quiet", "HEAD"],
                cwd=repo_dir,
                timeout=5,
            ).returncode
            != 0
        )
        return f"{head}-dirty" if dirty else head
    except (OSError, subprocess.SubprocessError):
        return "unknown"


def build_source_note(src, folder, stage, filenames, previous=None, now=None):
    """Build the provenance JSON dict written beside the imported rider content."""
    stats = read_export_stats(src)
    combined, files = export_hash(src, filenames)
    stamp = now or datetime.datetime.now(datetime.UTC)
    note = {
        "stage": stage,
        "folder": folder,
        "export_path": os.path.abspath(src),
        "export_hash": combined,
        "bike": detect_bike(stats),
        "commit": detect_commit(),
        "date": stamp.replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "files": files,
    }
    if "rider.fbx" in files:
        note["fbx_sha256"] = files["rider.fbx"]
    for key in ("variant", "kit"):
        if isinstance(stats.get(key), str) and stats[key].strip():
            note[key] = stats[key].strip()
    if stage == "textures" and isinstance(previous, dict):
        if isinstance(previous.get("mesh_source"), dict):
            note["mesh_source"] = previous["mesh_source"]
        elif previous.get("stage") == "import":
            note["mesh_source"] = {
                k: previous[k]
                for k in (
                    "stage",
                    "export_path",
                    "export_hash",
                    "fbx_sha256",
                    "bike",
                    "variant",
                    "kit",
                    "commit",
                    "date",
                )
                if k in previous
            }
    return note


def write_source_note(path, note):
    """Write `note` atomically to `path`."""
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = f"{path}.tmp"
    with open(tmp, "w") as f:
        json.dump(note, f, indent=2)
        f.write("\n")
    os.replace(tmp, path)


def texture(stem, kind):
    name = f"T_Rider_{stem}_{kind}"
    task = unreal.AssetImportTask()
    task.filename = f"{SRC}/T_{stem}_{SUFFIX[kind]}.png"
    task.destination_path = FOLDER
    task.destination_name = name
    task.replace_existing = True
    task.automated = True
    task.save = False
    lib.tools.import_asset_tasks([task])
    tex = unreal.load_asset(f"{FOLDER}/{name}")
    if not isinstance(tex, unreal.Texture):
        raise RuntimeError(f"could not import {task.filename}")
    normal = kind in ("N", "NB")
    tex.set_editor_property("srgb", kind == "D")
    if kind == "M2":
        # M2 packs 4 linear mask channels (R=socks, G=hair, B=skin, A=gloves C7); TC_MASKS uses
        # DXT1 (no alpha, reading A=1 everywhere), so keep TC_DEFAULT with sRGB=False (DXT5 RGBA).
        tex.set_editor_property(
            "compression_settings", unreal.TextureCompressionSettings.TC_DEFAULT
        )
    elif kind in LINEAR:
        tex.set_editor_property("compression_settings", unreal.TextureCompressionSettings.TC_MASKS)
    if normal:
        tex.set_editor_property("flip_green_channel", True)  # Blender's are OpenGL (Y+)
        tex.set_editor_property(
            "compression_settings", unreal.TextureCompressionSettings.TC_NORMALMAP
        )
    lib.assets.save_loaded_asset(tex, False)
    return tex


def keep_loaded():
    """Never stream the rider's textures. It is always close to the camera, and streamed mips left
    the kit's borders blurred over centimetres in the game."""
    for path in lib.assets.list_assets(FOLDER, recursive=False):
        asset = unreal.load_asset(path)
        if isinstance(asset, unreal.Texture2D):
            asset.set_editor_property("never_stream", True)
            lib.assets.save_loaded_asset(asset, False)


def patch_stage():
    """The material and texture settings alone, in place on an imported rider: the mesh, takes,
    instances' colours and texture sources stay as they are."""
    keep_loaded()
    master = unreal.load_asset(f"{FOLDER}/M_RiderTint")
    rmap = unreal.load_asset(f"{FOLDER}/T_Rider_Body_R")
    mask = unreal.load_asset(f"{FOLDER}/T_Rider_Body_M")
    if not (master and rmap and mask):
        raise RuntimeError(f"no imported rider to patch in {FOLDER}")
    lib.edit.delete_all_material_expressions(master)
    lib.fresh = lambda *args: master  # rebuild in the asset the instances already point to
    tint_master(rmap, mask)
    for slot in ("Skin", "Kit"):
        mi = unreal.load_asset(f"{FOLDER}/MI_Rider_{slot}")
        lib.edit.set_material_instance_scalar_parameter_value(mi, "ShortsMatte", 1.0)
        lib.edit.update_material_instance(mi)
        lib.assets.save_loaded_asset(mi, False)
    log(f"patched {FOLDER}")


def textures_stage():
    """The body's painted maps alone, over an imported rider of the same mesh: for a repaint
    that moves no vertex or UV."""
    kinds = [k for k in SUFFIX if os.path.isfile(f"{SRC}/T_Body_{SUFFIX[k]}.png")]
    if not (lib.assets.does_directory_exist(FOLDER) and kinds):
        raise RuntimeError(f"no imported rider in {FOLDER} or no maps in {SRC}")
    imported_files = [f"T_Body_{SUFFIX[k]}.png" for k in kinds]
    note_path = source_note_path(FOLDER)
    previous = print_current_source(note_path)
    note = build_source_note(SRC, FOLDER, "textures", imported_files, previous=previous)
    for kind in kinds:
        texture("Body", kind)
    keep_loaded()
    write_source_note(note_path, note)
    log(f"textures {kinds} into {FOLDER}")
    log(f"wrote source note ({note_path}): {format_source_note(note)}")


def import_stage():
    # Check the complete Kit export before deleting the shared, working rider.
    kit_defaults()
    required = ["rider.fbx", "T_Body_Mask2.png", "T_Body_Shade.png", "T_Body_NormalBare.png"]
    required.extend(f"T_{stem}_{SUFFIX[kind]}.png" for stem in STEMS for kind in ("D", "N", "M"))
    for name in required:
        if not os.path.isfile(f"{SRC}/{name}") or not os.path.getsize(f"{SRC}/{name}"):
            raise RuntimeError(f"missing or empty rider export: {SRC}/{name}")
    imported_files = ["rider.fbx"]
    for stem in STEMS:
        for kind in ("D", "N", "R", "M", "M2", "S", "NB"):
            name = f"T_{stem}_{SUFFIX[kind]}.png"
            if os.path.isfile(f"{SRC}/{name}"):
                imported_files.append(name)
    note_path = source_note_path(FOLDER)
    previous = print_current_source(note_path)
    note = build_source_note(SRC, FOLDER, "import", imported_files, previous=previous)
    if lib.assets.does_directory_exist(FOLDER):
        lib.assets.delete_directory(FOLDER)
    for stem in STEMS:
        texture(stem, "D")
        texture(stem, "N")
        for kind in ("R", "M", "M2", "S", "NB"):
            if os.path.isfile(f"{SRC}/T_{stem}_{SUFFIX[kind]}.png"):
                texture(stem, kind)
    task = unreal.AssetImportTask()
    task.filename = f"{SRC}/rider.fbx"
    task.destination_path = FOLDER
    task.automated = True
    task.replace_existing = True
    task.save = False
    lib.tools.import_asset_tasks([task])
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        log(f"imported {path} ({type(unreal.load_asset(path)).__name__})")
    write_source_note(note_path, note)
    log(f"wrote source note ({note_path}): {format_source_note(note)}")


def masters(rough_map):
    """The flat and textured masters. rough_map, a roughness texture or None: with one, the
    textured master gains an R map, mixed over its Rough constant by RMix (0 by default)."""
    flat = lib.Graph("M_RiderFlat", FOLDER)
    flat.output(
        flat.param("Colour", (0.5, 0.5, 0.5)),
        rough=flat.param("Rough", 0.5),
        metallic=flat.param("Metallic", 0.0),
        specular=0.5,
    )
    flat.material.set_editor_property("used_with_skeletal_mesh", True)
    flat = flat.finish()
    g = lib.Graph("M_RiderTex", FOLDER)
    d = g.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-900, parameter_name="D")
    d.set_editor_property("texture", unreal.load_asset("/Engine/EngineResources/DefaultTexture"))
    n = g.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-900, parameter_name="N")
    n.set_editor_property("sampler_type", unreal.MaterialSamplerType.SAMPLERTYPE_NORMAL)
    n.set_editor_property("texture", unreal.load_asset("/Engine/EngineMaterials/DefaultNormal"))
    rough = g.param("Rough", 0.5)
    if rough_map is not None:
        r = g.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-900, parameter_name="R")
        r.set_editor_property("sampler_type", unreal.MaterialSamplerType.SAMPLERTYPE_MASKS)
        r.set_editor_property("texture", rough_map)
        rough = g.lerp(rough, g.mask(r, "r"), g.param("RMix", 0.0))
    g.output(g.mask(d, "rgb"), g.mask(n, "rgb"), rough, specular=0.5)
    g.material.set_editor_property("used_with_skeletal_mesh", True)
    return flat, g.finish()


LUMA = (0.2126, 0.7152, 0.0722)


def tint_master(rough_map, mask_map):
    """M_RiderTint: the textured master with its colour from the tint masks, so RidePawn can
    recolour the skin, hair, kit, helmet and shoes (the profile's kit) with a dynamic instance and
    no new textures. Colour = (M1.rgb, M2.rgba) . (C1..C7), times a shade that keeps the baked
    detail: the body's T_Body_Shade / 0.5 (UseShade 1), or else the baked colour's luminance over
    that of the same sum with the export's own colours (D1..D7), which the base colour holds.
    Bare 1 (RidePawn, a rider with no gloves on) takes the mitts' knit, seams and cuff off the
    hands: the shade and roughness maps' green channels and the NB normal map leave them out."""
    g = lib.Graph("M_RiderTint", FOLDER)

    def sampler(name, default, kind=unreal.MaterialSamplerType.SAMPLERTYPE_MASKS):
        node = g.node(
            unreal.MaterialExpressionTextureSampleParameter2D, x=-1400, parameter_name=name
        )
        node.set_editor_property("sampler_type", kind)
        node.set_editor_property("texture", default)
        return node

    d = g.node(unreal.MaterialExpressionTextureSampleParameter2D, x=-1400, parameter_name="D")
    d.set_editor_property("texture", unreal.load_asset("/Engine/EngineResources/DefaultTexture"))
    n = sampler(
        "N",
        unreal.load_asset("/Engine/EngineMaterials/DefaultNormal"),
        unreal.MaterialSamplerType.SAMPLERTYPE_NORMAL,
    )
    bare_normal = sampler(
        "NB",
        unreal.load_asset("/Engine/EngineMaterials/DefaultNormal"),
        unreal.MaterialSamplerType.SAMPLERTYPE_NORMAL,
    )
    m1 = sampler("M1", mask_map)
    m2 = sampler("M2", mask_map)
    shade_map = sampler("S", mask_map)
    use_m2 = g.param("UseM2", 0.0)

    channels = [(m1, c) for c in "rgb"] + [(m2, c) for c in "rgba"]
    weights = []
    for i, (tex, c) in enumerate(channels):
        w = g.mask(tex, c)
        weights.append(g.mul(w, use_m2) if i >= 3 else w)

    def summed(prefix, defaults):
        total = None
        for i, w in enumerate(weights):
            term = g.mul(w, g.param(f"{prefix}{i + 1}", defaults))
            total = term if total is None else g.add(total, term)
        return total

    colour = summed("C", (0.5, 0.5, 0.5))
    baked = summed("D", (0.5, 0.5, 0.5))
    luma = g.const(LUMA)
    ratio = g.op(
        unreal.MaterialExpressionDivide,
        g.op(unreal.MaterialExpressionDotProduct, g.mask(d, "rgb"), luma),
        g.op(
            unreal.MaterialExpressionMax,
            g.op(unreal.MaterialExpressionDotProduct, baked, luma),
            g.const(0.002),
        ),
    )
    ratio = g.op(unreal.MaterialExpressionMin, ratio, g.const(3.0))
    bare = g.param("Bare", 0.0)
    painted = g.lerp(g.mask(shade_map, "r"), g.mask(shade_map, "g"), bare)
    shade = g.lerp(ratio, g.mul(painted, 2.0), g.param("UseShade", 0.0))
    normal = g.lerp(g.mask(n, "rgb"), g.mask(bare_normal, "rgb"), bare)
    rough = g.param("Rough", 0.5)
    if rough_map is not None:
        r = sampler("R", rough_map)
        rough = g.lerp(rough, g.lerp(g.mask(r, "r"), g.mask(r, "g"), bare), g.param("RMix", 0.0))
    # The shorts are the body's M1 blue; ShortsMatte is 0 on the helmet and shoes, whose blue
    # is their vents and cleat.
    shorts = g.mul(g.mask(m1, "b"), g.param("ShortsMatte", 0.0))
    rough = g.lerp(rough, g.const(SHORTS_ROUGH), shorts)
    specular = g.lerp(g.const(0.5), g.const(SHORTS_SPECULAR), shorts)
    g.output(g.mul(colour, shade), normal, rough, specular=specular)
    g.material.set_editor_property("used_with_skeletal_mesh", True)
    return g.finish()


def kit_defaults():
    """The export's own colour for each tint channel, from its stats.json: {stem: [rgb x 7]}."""
    with open(f"{SRC}/stats.json") as f:
        masks = json.load(f)["masks"]
    out = {}
    for stem, maps in CHANNELS.items():
        colours = [tuple(masks[tex][name]) for tex, names in maps for name in names]
        if stem == "Body":
            colours.append(tuple(masks["T_Body_Mask2"].get("gloves", (0.018, 0.020, 0.024))))
        out[stem] = colours + [(0.0, 0.0, 0.0)] * (7 - len(colours))
    return out


def assign_stage():
    keep_loaded()
    rmaps = {s: unreal.load_asset(f"{FOLDER}/T_Rider_{s}_R") for s in STEMS}
    rmaps = {s: t for s, t in rmaps.items() if isinstance(t, unreal.Texture)}
    flat, tex = masters(next(iter(rmaps.values()), None))
    mis = {}
    for slot, (colour, rough, metal) in FLAT.items():
        mis[slot] = lib.instance(
            f"MI_Rider_{slot[2:]}",
            flat,
            FOLDER,
            scalars={"Rough": rough, "Metallic": metal},
            vectors={"Colour": (*colour, 1.0)},
        )
    masks = {s: unreal.load_asset(f"{FOLDER}/T_Rider_{s}_M") for s in STEMS}
    masks = {s: t for s, t in masks.items() if isinstance(t, unreal.Texture)}
    tint = None
    if set(masks) == set(STEMS) and os.path.isfile(f"{SRC}/stats.json"):
        tint = tint_master(next(iter(rmaps.values()), None), masks["Body"])
        defaults = kit_defaults()
    for slot, (stem, rough) in TEXTURED.items():
        textures = {k: unreal.load_asset(f"{FOLDER}/T_Rider_{stem}_{k}") for k in ("D", "N")}
        scalars = {"Rough": rough}
        vectors = {}
        if stem in rmaps:
            textures["R"] = rmaps[stem]
            scalars["RMix"] = 1.0
        if tint is not None:
            textures["M1"] = masks[stem]
            if stem == "Body":
                scalars["ShortsMatte"] = 1.0
            m2 = unreal.load_asset(f"{FOLDER}/T_Rider_{stem}_M2")
            shade = unreal.load_asset(f"{FOLDER}/T_Rider_{stem}_S")
            bare = unreal.load_asset(f"{FOLDER}/T_Rider_{stem}_NB")
            if isinstance(bare, unreal.Texture):
                textures["NB"] = bare
            if isinstance(m2, unreal.Texture):
                textures["M2"] = m2
                scalars["UseM2"] = 1.0
            if isinstance(shade, unreal.Texture):
                textures["S"] = shade
                scalars["UseShade"] = 1.0
            for i, colour in enumerate(defaults[stem]):
                vectors[f"C{i + 1}"] = (*colour, 1.0)
                vectors[f"D{i + 1}"] = (*colour, 1.0)
        mis[slot] = lib.instance(
            f"MI_Rider_{slot[2:]}",
            tex if tint is None else tint,
            FOLDER,
            textures=textures,
            scalars=scalars,
            vectors=vectors,
        )
    ours = {m.get_path_name().split(".")[0] for m in mis.values()}
    ours |= {f"{FOLDER}/T_Rider_{s}_{k}" for s in STEMS for k in SUFFIX}
    ours |= {f"{FOLDER}/{name}" for name in ("M_RiderFlat", "M_RiderTex", "M_RiderTint")}
    meshes, takes, stray = [], [], []
    for path in lib.assets.list_assets(FOLDER, recursive=True):
        asset = unreal.load_asset(path)
        bare = path.split(".")[0]
        if isinstance(asset, unreal.SkeletalMesh):
            meshes.append((bare, asset))
        elif isinstance(asset, unreal.AnimSequence):
            takes.append((bare, asset))
        elif bare not in ours and isinstance(asset, (unreal.MaterialInterface, unreal.Texture)):
            stray.append(path)  # what Interchange made from the FBX's own materials
    if len(meshes) != 1:
        raise RuntimeError(f"expected one skeletal mesh, found {[m for m, _ in meshes]}")
    named = {}
    for path, _ in takes:
        low = path.rsplit("/", 1)[-1].lower()
        if "cockpit" in low:
            name = "A_Rider_Cockpit"  # the arms over the bars, not blended with the efforts
        elif "pedal" in low:
            kind = "Easy" if "easy" in low else "Hard" if "hard" in low else ""
            name = f"A_Rider_Pedal_{kind}" if kind else "A_Rider_Pedal"
        else:
            continue
        if name in named:
            raise RuntimeError(f"two takes for {name}: {named[name]} and {path}")
        named[name] = path
    expected = {"A_Rider_Pedal", "A_Rider_Pedal_Easy", "A_Rider_Pedal_Hard", "A_Rider_Cockpit"}
    if missing := expected.difference(named):
        raise RuntimeError(f"missing rider takes: {sorted(missing)}")
    bare, mesh = meshes[0]
    slots, unpainted = [], []
    for s in mesh.get_editor_property("materials"):
        label = str(s.material_slot_name)
        mi = next((mis[k] for k in mis if label == k or label.startswith(k)), None)
        if mi is None:
            unpainted.append(label)
            mi = mis["M_Strap"]
        s.set_editor_property("material_interface", mi)
        slots.append(s)
    mesh.set_editor_property("materials", slots)
    lib.assets.save_loaded_asset(mesh, False)
    for path in stray:
        lib.assets.delete_asset(path)
    for old, new in ((bare, "SK_Rider"), *((p, n) for n, p in named.items())):
        if old != f"{FOLDER}/{new}" and not lib.assets.rename_asset(old, f"{FOLDER}/{new}"):
            raise RuntimeError(f"could not move {old} to {FOLDER}/{new}")
    lib.assets.save_directory(FOLDER, only_if_is_dirty=False, recursive=True)
    mesh = unreal.load_asset(f"{FOLDER}/SK_Rider")
    box = mesh.get_bounds()
    c, e = box.origin, box.box_extent
    log(
        f"mesh centre ({c.x:.1f}, {c.y:.1f}, {c.z:.1f}) size ({2 * e.x:.1f}, {2 * e.y:.1f}, "
        f"{2 * e.z:.1f}) slots {len(slots)} unpainted {unpainted or 'none'} "
        f"roughness maps {sorted(rmaps) or 'none'} tint {'M_RiderTint' if tint else 'none'}"
    )
    for name in sorted(named):
        log(f"{name} {unreal.load_asset(f'{FOLDER}/{name}').get_play_length():.3f} s")
    log(f"{len(takes)} takes, {len(stray)} strays removed")


if __name__ == "__main__":
    if STAGE == "import":
        import_stage()
    elif STAGE == "assign":
        assign_stage()
    elif STAGE == "textures":
        textures_stage()
    elif STAGE == "patch":
        patch_stage()
    else:
        raise RuntimeError(f"unknown OC_STAGE {STAGE}")
