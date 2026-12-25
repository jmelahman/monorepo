"""The people on foot along the harbour's promenade: four MakeHuman figures in ordinary clothes.

    BLENDER_USER_RESOURCES=<MPFB config> blender -b --python-exit-code 1 \\
        --python rider/build_walkers.py -- <asset packs> <out> [--preview] [--only NAME]

<asset packs> holds MakeHuman's CC0 packs unzipped as system/, shirts01/, pants01/, skirts01/,
suits01/ and shoes01/ (rider/README.md, "Walkers", has their source and licences). For each
figure it writes walker_<name>.fbx and T_<name>_{Body_BaseColor,Body_Normal,Hair_BaseColor}.png, and
stats.json; scripts/import_walkers.py takes them into the game.

A figure is MPFB's body on the rider's own game_engine rig, so RideWorldLife's walk poses either,
with the clothes fitted by their .mhclo and the skin under them deleted. Its textures share two
atlases, so it draws as two materials: opaque, and masked for the hair and brows. It stands at
the origin with the ground at z = 0, facing +X, its left at +Y (build_rider.py's frame).
"""

import json
import math
import os
import re
import sys
from typing import NamedTuple

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Matrix, Vector  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]
from mathutils.kdtree import KDTree  # ty: ignore[unresolved-import]

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import build_rider as rider

ATLAS = {"Body": 2048, "Hair": 1024}
# Where each texture goes in its atlas: (left, bottom, width, height) as fractions.
TILES = {
    "outfit": (0.0, 0.5, 0.5, 0.5),
    "lower": (0.5, 0.5, 0.5, 0.5),
    "skin": (0.0, 0.0, 0.5, 0.5),
    "shoes": (0.5, 0.0, 0.25, 0.25),
    "eyes": (0.75, 0.0, 0.125, 0.125),
    "hair": (0.0, 0.25, 1.0, 0.75),
    "brows": (0.0, 0.0, 0.5, 0.25),
    "lashes": (0.5, 0.0, 0.5, 0.25),
}
MASKED = ("hair", "brows", "lashes")
MAX_INFLUENCES = 4


class Dye(NamedTuple):
    """A new colour (linear) for part of a texture, keeping its weave and shading. The box is
    (left, bottom, right, top) in the texture's own UVs."""

    colour: tuple
    box: tuple = (0.0, 0.0, 1.0, 1.0)
    contrast: float = 1.0


class Figure(NamedTuple):
    macro: dict
    race: str
    skin: str
    hair: str
    outfit: str
    lower: str | None
    shoes: str
    eyes: str = "brown"
    dyes: dict | None = None  # tile: [Dye]


CLOTHES = "system/clothes"
FIGURES = {
    # An olive jacket open over a striped shirt, jeans and brown shoes.
    "jacket": Figure(
        {"gender": 1.0, "age": 0.62, "muscle": 0.5, "weight": 0.58, "height": 0.53},
        "caucasian",
        "middleage_caucasian_male",
        "short02",
        f"{CLOTHES}/male_casualsuit05",
        None,
        f"{CLOTHES}/shoes01",
        "blue",
    ),
    # A cream fisherman's jumper, charcoal wool trousers and dark boots.
    "jumper": Figure(
        {"gender": 1.0, "age": 0.5, "muscle": 0.55, "weight": 0.48, "height": 0.51},
        "african",
        "young_african_male",
        "short04",
        "shirts01/clothes/toigo_fisherman_sweater",
        "pants01/clothes/toigo_wool_pants",
        "shoes01/clothes/toigo_ankle_boots_male",
        dyes={
            "outfit": [Dye((0.52, 0.43, 0.29))],
            "lower": [Dye((0.045, 0.05, 0.062))],
        },
    ),
    # A mustard jumper over a long plum skirt, dark tights and ankle boots.
    "skirt": Figure(
        {"gender": 0.0, "age": 0.5, "muscle": 0.45, "weight": 0.5, "height": 0.57},
        "asian",
        "young_asian_female",
        "bob01",
        "shirts01/clothes/toigo_fisherman_sweater",
        "skirts01/clothes/toigo_long_full_skirt",
        "shoes01/clothes/toigo_ankle_boots_female",
        dyes={
            "outfit": [Dye((0.50, 0.24, 0.035))],
            "lower": [Dye((0.085, 0.022, 0.045), contrast=0.12)],  # its print is camouflage
            "shoes": [Dye((0.06, 0.028, 0.016))],
        },
    ),
    # A camel wool coat with a rust scarf, navy trousers and black shoes.
    "coat": Figure(
        {"gender": 0.0, "age": 0.66, "muscle": 0.45, "weight": 0.52, "height": 0.55},
        "caucasian",
        "middleage_caucasian_female",
        "ponytail01",
        "suits01/clothes/toigo_female_double-breasted_suit",
        None,
        f"{CLOTHES}/shoes04",
        "green",
        dyes={
            "outfit": [
                Dye((0.42, 0.235, 0.10), (0.0, 0.0, 0.62, 0.69)),
                Dye((0.42, 0.235, 0.10), (0.0, 0.69, 0.44, 1.0)),
                Dye((0.42, 0.235, 0.10), (0.57, 0.695, 0.84, 0.735)),
                Dye((0.028, 0.04, 0.085), (0.55, 0.38, 1.0, 0.69)),
                Dye((0.028, 0.04, 0.085), (0.597, 0.2, 1.0, 0.38)),
                Dye((0.028, 0.04, 0.085), (0.627, 0.0, 1.0, 0.2)),
                Dye((0.30, 0.055, 0.025), (0.46, 0.69, 0.55, 0.83)),
            ]
        },
    ),
}


def log(*args):
    print("WALKERS", *args, flush=True)


def only(folder, ending):
    found = [f for f in sorted(os.listdir(folder)) if f.endswith(ending)]
    if len(found) != 1:
        raise RuntimeError(f"expected one {ending} in {folder}, found {found}")
    return os.path.join(folder, found[0])


def check_licence(path):
    """Refuse an asset whose own file doesn't say CC0: a few in the packs are AGPL."""
    with open(path, encoding="utf-8", errors="replace") as f:
        text = f.read()
    if not re.search(r"CC-?0", text) or "AGPL" in text:
        raise RuntimeError(f"{path} does not say it is CC0")


def maps_of(mhmat):
    """The diffuse and normal map a MakeHuman material names (either may be None)."""
    out = {"diffuseTexture": None, "normalmapTexture": None}
    with open(mhmat, encoding="utf-8", errors="replace") as f:
        for line in f:
            words = line.strip().split(None, 1)
            if len(words) == 2 and words[0] in out:
                out[words[0]] = os.path.join(os.path.dirname(mhmat), words[1].strip())
    return out["diffuseTexture"], out["normalmapTexture"]


def pixels(path):
    """An image's stored values, bottom row first, as (h, w, 4) floats."""
    img = bpy.data.images.load(path)
    img.colorspace_settings.name = "Non-Color"
    w, h = img.size
    out = np.empty(w * h * 4, np.float32)
    img.pixels.foreach_get(out)
    bpy.data.images.remove(img)
    return out.reshape(h, w, 4)


def spread(px, covered):
    """Fill what no island covers from the colours round it, so mips don't darken the seams."""
    levels = [(px[..., :3] * covered[..., None], covered.astype(np.float32))]
    while min(levels[-1][1].shape) > 1:
        c, w = levels[-1]
        h2, w2 = c.shape[0] // 2, c.shape[1] // 2
        c = c[: h2 * 2, : w2 * 2].reshape(h2, 2, w2, 2, 3).sum((1, 3))
        w = w[: h2 * 2, : w2 * 2].reshape(h2, 2, w2, 2).sum((1, 3))
        scale = 1 / np.maximum(w, 1.0)
        levels.append((c * scale[..., None], w * scale))
    fill = levels[-1][0] / np.maximum(levels[-1][1], 1e-6)[..., None]
    for c, w in reversed(levels[:-1]):
        up = fill.repeat(2, 0).repeat(2, 1)
        up = np.pad(
            up, ((0, c.shape[0] - up.shape[0]), (0, c.shape[1] - up.shape[1]), (0, 0)), "edge"
        )
        w = np.minimum(w, 1.0)[..., None]
        fill = c + up * (1 - w)
    return fill


def shrink(px, w, h):
    """Box-filter to (h, w); a source smaller than that is repeated up to it first."""
    up = max(1, math.ceil(h / px.shape[0]), math.ceil(w / px.shape[1]))
    px = px.repeat(up, 0).repeat(up, 1)
    rows = np.arange(h) * px.shape[0] // h
    cols = np.arange(w) * px.shape[1] // w
    tall = np.diff(np.append(rows, px.shape[0]))[:, None, None]
    wide = np.diff(np.append(cols, px.shape[1]))[None, :, None]
    return np.add.reduceat(np.add.reduceat(px, rows, 0), cols, 1) / (tall * wide)


def to_linear(c):
    return np.where(c <= 0.04045, c / 12.92, ((c + 0.055) / 1.055) ** 2.4)


def to_srgb(c):
    c = np.clip(c, 0, 1)
    return np.where(c <= 0.0031308, c * 12.92, 1.055 * c ** (1 / 2.4) - 0.055)


def dye(rgb, dyes):
    """Recolour stored sRGB: each box's brightness about its own mean, times the new colour."""
    h, w = rgb.shape[:2]
    for d in dyes:
        x0, x1 = (round(v * w) for v in d.box[0::2])
        y0, y1 = (round(v * h) for v in d.box[1::2])
        part = to_linear(rgb[y0:y1, x0:x1])
        luma = part @ np.array((0.2126, 0.7152, 0.0722), np.float32)
        ratio = np.clip(luma / max(float(np.median(luma)), 1e-3), 0.35, 1.8) ** d.contrast
        rgb[y0:y1, x0:x1] = to_srgb(ratio[..., None] * np.array(d.colour, np.float32))
    return rgb


def paint(name, parts, out):
    """The two atlases' colour and normal maps. parts: {tile: (mesh, mhmat, dyes)}."""
    for atlas, size in ATLAS.items():
        colour = np.zeros((size, size, 4), np.float32)
        colour[..., :3] = 0.2
        colour[..., 3] = 0.0 if atlas == "Hair" else 1.0
        normal = np.ones((size, size, 4), np.float32)
        normal[..., :2] = 0.5
        for tile, (mhmat, dyes) in parts.items():
            if (tile in MASKED) != (atlas == "Hair"):
                continue
            left, bottom, wide, tall = (round(v * size) for v in TILES[tile])
            diffuse, bumps = maps_of(mhmat)
            px = pixels(diffuse)
            dark = px[..., :3].max(-1) < 0.004  # the bare atlas between a garment's islands
            covered = (px[..., 3] > 0.5) & ~dark
            alpha = px[..., 3:].copy()
            px[..., :3] = dye(spread(px, covered), dyes)
            px[..., 3:] = alpha if atlas == "Hair" else 1.0
            colour[bottom : bottom + tall, left : left + wide] = shrink(px, wide, tall)
            if bumps and os.path.isfile(bumps):
                normal[bottom : bottom + tall, left : left + wide] = shrink(
                    pixels(bumps), wide, tall
                )
        normal[..., 3] = 1.0
        for kind, px in (("BaseColor", colour), ("Normal", normal)):
            if (atlas, kind) == ("Hair", "Normal"):
                continue  # none of the hair, brows or lashes has one
            img = bpy.data.images.new(f"T_{name}_{atlas}_{kind}", size, size, alpha=True)
            img.colorspace_settings.name = "Non-Color"
            img.alpha_mode = "CHANNEL_PACKED"
            img.pixels.foreach_set(px.astype(np.float32).ravel())
            img.filepath_raw = os.path.join(out, f"{img.name}.png")
            img.file_format = "PNG"
            img.save()


def to_tile(ob, tile):
    """Move the mesh's UVs into its tile, a hair inside its edges."""
    left, bottom, wide, tall = TILES[tile]
    uv = ob.data.uv_layers.active.data
    co = np.empty(len(uv) * 2, np.float32)
    uv.foreach_get("uv", co)
    co = np.clip(co.reshape(-1, 2), 0.002, 0.998)
    uv.foreach_set("uv", (co * (wide, tall) + (left, bottom)).astype(np.float32).ravel())
    ob.data.uv_layers.active.name = "UVMap"


def settle(ob):
    """Apply everything but the rig, so the mesh is what the game draws."""
    bpy.context.view_layer.objects.active = ob
    if ob.data.shape_keys:
        bpy.ops.object.shape_key_remove(all=True, apply_mix=True)
    for m in list(ob.modifiers):
        if m.type == "ARMATURE":
            continue
        if m.type == "MASK" and m.show_viewport:
            bpy.ops.object.modifier_apply(modifier=m.name)
        else:
            ob.modifiers.remove(m)


def ease_skirt(ob, rig, members=None, spread_over=1.1, swing=0.86, trail=0.0):
    """Below the hips a skirt or a coat hangs between the legs rather than splitting down the
    middle: it shares both thighs' weights across its width. What swing leaves stays with the
    pelvis, so the hem lags the knee. The calves get none, but for trail: how much of the back
    below the knee goes with them, so a long skirt is pushed out by the foot that is lifting."""
    names = [b.name for b in rig.data.bones if b.use_deform]
    groups = {n: ob.vertex_groups.get(n) or ob.vertex_groups.new(name=n) for n in names}
    hip = (rig.data.bones["thigh_l"].head_local.z + rig.data.bones["thigh_r"].head_local.z) / 2
    reach = abs(rig.data.bones["thigh_l"].head_local.x)
    knee = rig.data.bones["calf_l"].head_local
    for v in ob.data.vertices:
        fall = min(1.0, max(0.0, (hip + 0.02 - v.co.z) / 0.30))
        if fall <= 0 or (members is not None and v.index not in members):
            continue
        old = {ob.vertex_groups[g.group].name: g.weight for g in v.groups}
        left = 0.5 + 0.5 * math.tanh(v.co.x / (reach * spread_over))
        # It faces -Y here.
        behind = min(1.0, max(0.0, (v.co.y - knee.y) / 0.08 + 0.5))
        calf = trail * behind * min(1.0, max(0.0, (knee.z + 0.05 - v.co.z) / 0.20))
        new = {"pelvis": 1 - swing}
        for side, share in (("l", left), ("r", 1 - left)):
            new[f"thigh_{side}"] = share * swing * (1 - calf)
            new[f"calf_{side}"] = share * swing * calf
        for n in names:
            w = old.get(n, 0.0) * (1 - fall) + new.get(n, 0.0) * fall
            if w > 1e-4:
                groups[n].add([v.index], w, "REPLACE")
            elif n in old:
                groups[n].remove([v.index])


def lengthen(ob, rig):
    """Draw the suit jacket's skirts down to the knee, as a coat's, clear of the trousers."""
    uv = ob.data.uv_layers.active.data
    jacket = {
        ob.data.loops[i].vertex_index
        for i, loop in enumerate(uv)
        if loop.uv.x < (0.55 if loop.uv.y > 0.38 else 0.597 if loop.uv.y > 0.2 else 0.627)
        and loop.uv.y < 0.99
    }
    arms = {g.index for g in ob.vertex_groups if re.match("(upper|lower)arm|hand|clav", g.name)}
    hip = rig.data.bones["thigh_l"].head_local.z + 0.04
    knee = rig.data.bones["calf_l"].head_local.z + 0.06
    skirts = {
        v.index
        for v in ob.data.vertices
        if v.index in jacket
        and knee + 0.08 < v.co.z < hip  # the turn-ups share the jacket's cloth
        and sum(g.weight for g in v.groups if g.group in arms) < 0.05
    }
    low = min(ob.data.vertices[i].co.z for i in skirts)
    stretch = (hip - knee) / (hip - low)
    middle = sum(ob.data.vertices[i].co.y for i in skirts) / len(skirts)
    for i in skirts:
        co = ob.data.vertices[i].co
        down = (hip - co.z) / (hip - low)
        co.z = hip - (hip - co.z) * stretch
        co.x *= 1 + 0.10 * down
        co.y = middle + (co.y - middle) * (1 + 0.22 * down)
    ease_skirt(ob, rig, skirts, 0.55, 0.97)
    # The trousers it hides would show through at each step.
    bm = bmesh.new()
    bm.from_mesh(ob.data)
    hidden = [v for v in bm.verts if v.index not in jacket and knee + 0.09 < v.co.z < hip + 0.03]
    bmesh.ops.delete(bm, geom=hidden, context="VERTS")
    bm.to_mesh(ob.data)
    bm.free()


def loosen(ob, lower, rig):
    """Ease a jumper out over the waistband it falls on."""
    waist = max(v.co.z for v in lower.data.vertices) + 0.06
    middle = sum(v.co.y for v in lower.data.vertices) / len(lower.data.vertices)
    tree = BVHTree.FromObject(lower, bpy.context.evaluated_depsgraph_get())
    arms = {g.index for g in ob.vertex_groups if re.match("(lower)arm|hand", g.name)}
    moves = {}
    for v in ob.data.vertices:
        if v.co.z > waist or any(g.group in arms and g.weight > 0.05 for g in v.groups):
            continue
        out = Vector((v.co.x, v.co.y - middle, 0.0)).normalized()
        # How far out the garment below reaches along this way, seen from outside.
        hit, *_ = tree.ray_cast(v.co + out * 0.12, -out, 0.2)
        gap = (hit - v.co).dot(out) if hit else -1.0
        moves[v.index] = (v.co.copy(), out, max(0.004, gap + 0.012))
    # The hem's turned-in layer lies closer in than its outside: move both by the larger.
    near = KDTree(len(moves))
    for i, (co, _, _) in moves.items():
        near.insert(co, i)
    near.balance()
    for i, (co, out, _) in moves.items():
        gap = max(moves[j][2] for _, j, _ in near.find_range(co, 0.035))
        ob.data.vertices[i].co = co + out * gap * min(1.0, (waist - co.z) / 0.06)


def drop_covered(body, clothes):
    """Delete the skin a garment lies over: it can't be seen, and it shows through when it moves."""
    graph = bpy.context.evaluated_depsgraph_get()
    trees = [BVHTree.FromObject(ob, graph) for ob in clothes]
    names = {g.index: g.name for g in body.vertex_groups}
    bare = re.compile("head|neck|hand|thumb|index|middle|ring|pinky")
    bm = bmesh.new()
    bm.from_mesh(body.data)
    layer = bm.verts.layers.deform.verify()
    under = set()
    for v in bm.verts:
        weights = v[layer]
        if sum(w for g, w in weights.items() if bare.match(names.get(g, ""))) > 0.3:
            continue
        for tree in trees:
            near = tree.find_nearest(v.co, 0.05)[0]
            if near is None:
                continue
            hit = tree.ray_cast(v.co - v.normal * 0.012, v.normal, 0.09)[0]
            if hit is not None:
                under.add(v)
                break
    gone = [f for f in bm.faces if all(v in under for v in f.verts)]
    bmesh.ops.delete(bm, geom=gone, context="FACES")
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if not v.link_faces], context="VERTS")
    bm.to_mesh(body.data)
    bm.free()


def put_on_tights(body, boots, rig):
    """Colour the legs as the top of the boots: a step swings them clear of the hem."""
    top = max(boots.data.loops, key=lambda k: boots.data.vertices[k.vertex_index].co.z)
    cloth = boots.data.uv_layers.active.data[top.index].uv.copy()
    hip = rig.data.bones["thigh_l"].head_local.z
    hands = {
        g.index
        for g in body.vertex_groups
        if re.match("hand|thumb|index|middle|ring|pinky", g.name)
    }
    uv = body.data.uv_layers.active.data
    for p in body.data.polygons:
        corners = [body.data.vertices[i] for i in p.vertices]
        if all(v.co.z < hip and not any(g.group in hands for g in v.groups) for v in corners):
            for i in p.loop_indices:
                uv[i].uv = cloth


def relax_hands(rig, meshes):
    """Curl the fingers a little, and make that the rest pose: MPFB's are spread flat."""
    bpy.context.view_layer.update()
    for side in "lr":
        bones = rig.pose.bones
        across = bones[f"index_01_{side}"].head - bones[f"pinky_01_{side}"].head
        along = bones[f"middle_01_{side}"].tail - bones[f"middle_01_{side}"].head
        palm = across.cross(along).normalized()
        if palm.z > 0:
            palm = -palm
        for finger, turns in (
            ("index", (14, 20, 14)),
            ("middle", (18, 24, 16)),
            ("ring", (22, 26, 18)),
            ("pinky", (24, 28, 18)),
            ("thumb", (6, 10, 10)),
        ):
            for joint, degrees in enumerate(turns, 1):
                pb = bones[f"{finger}_0{joint}_{side}"]
                axis = (pb.tail - pb.head).cross(palm).normalized()
                spin = Matrix.Rotation(math.radians(degrees), 4, axis)
                head = pb.head.copy()
                at = Matrix.Translation(head)
                pb.matrix = at @ spin @ at.inverted() @ pb.matrix
                bpy.context.view_layer.update()
    for ob in meshes:
        for m in [m for m in ob.modifiers if m.type == "ARMATURE"]:
            bpy.context.view_layer.objects.active = ob
            bpy.ops.object.modifier_apply(modifier=m.name)
        ob.modifiers.new("Armature", "ARMATURE").object = rig
    bpy.context.view_layer.objects.active = rig
    bpy.ops.object.mode_set(mode="POSE")
    bpy.ops.pose.armature_apply(selected=False)
    bpy.ops.object.mode_set(mode="OBJECT")


def limit_weights(ob, rig):
    """At most MAX_INFLUENCES bones a vertex, summing to 1, and no groups but bones'."""
    bones = {b.name for b in rig.data.bones if b.use_deform}
    for g in list(ob.vertex_groups):
        if g.name not in bones:
            ob.vertex_groups.remove(g)
    for v in ob.data.vertices:
        ranked = sorted(((g.weight, g.group) for g in v.groups), reverse=True)
        total = sum(w for w, _ in ranked[:MAX_INFLUENCES])
        if total <= 0:
            raise RuntimeError(f"{ob.name}: vertex {v.index} follows no bone")
        for i, (w, g) in enumerate(ranked):
            if i < MAX_INFLUENCES:
                ob.vertex_groups[g].add([v.index], w / total, "REPLACE")
            else:
                ob.vertex_groups[g].remove([v.index])


def build(name, fig, packs, out):
    bpy.ops.wm.read_homefile(use_empty=True)
    humans, targets, _ = rider.mpfb()
    macro = targets.get_default_macro_info_dict()
    macro.update({"proportions": 0.7, "cupsize": 0.45, "firmness": 0.6, **fig.macro})
    macro["race"] = {r: float(r == fig.race) for r in ("asian", "caucasian", "african")}
    body = humans.create_human(macro_detail_dict=macro, scale=0.1)
    targets.bake_targets(body)
    rig = humans.add_builtin_rig(body, "game_engine")

    system = os.path.join(packs, "system")
    items = {"outfit": fig.outfit, "lower": fig.lower, "shoes": fig.shoes}
    items = {k: os.path.join(packs, v) for k, v in items.items() if v}
    items["hair"] = f"{system}/hair/{fig.hair}"
    items["brows"] = f"{system}/eyebrows/eyebrow{'001' if fig.macro['gender'] else '006'}"
    items["lashes"] = f"{system}/eyelashes/eyelashes01"
    items["eyes"] = f"{system}/eyes/low-poly"
    parts = {"skin": only(f"{system}/skins/{fig.skin}", ".mhmat")}
    meshes = {"skin": body}
    for tile, folder in items.items():
        mhclo = only(folder, ".mhclo")
        check_licence(mhclo)
        kind = {"hair": "Hair", "brows": "Eyebrows", "lashes": "Eyelashes", "eyes": "Eyes"}
        meshes[tile] = humans.add_mhclo_asset(
            mhclo, body, asset_type=kind.get(tile, "Clothes"), subdiv_levels=0
        )
        parts[tile] = (
            f"{system}/eyes/materials/{fig.eyes}.mhmat"
            if tile == "eyes"
            else only(folder, ".mhmat")
        )
    check_licence(parts["skin"])
    check_licence(parts["eyes"])

    flat = {a: bpy.data.materials.new(f"M_{a}") for a in ATLAS}
    for ob in meshes.values():
        settle(ob)
    if fig.lower:
        loosen(meshes["outfit"], meshes["lower"], rig)
        if "skirt" in fig.lower:
            ease_skirt(meshes["lower"], rig, trail=0.5)
    if name == "coat":
        lengthen(meshes["outfit"], rig)
    drop_covered(body, [meshes[t] for t in ("outfit", "lower", "shoes") if t in meshes])
    for tile, ob in meshes.items():
        to_tile(ob, tile)
        ob.data.materials.clear()
        ob.data.materials.append(flat["Hair" if tile in MASKED else "Body"])
        ob.data.polygons.foreach_set("material_index", [0] * len(ob.data.polygons))
        limit_weights(ob, rig)
    if fig.lower and "skirt" in fig.lower:
        put_on_tights(body, meshes["shoes"], rig)
    relax_hands(rig, meshes.values())
    counts = {t: sum(len(p.vertices) - 2 for p in o.data.polygons) for t, o in meshes.items()}

    bpy.ops.object.select_all(action="DESELECT")
    for ob in meshes.values():
        ob.select_set(True)
    bpy.context.view_layer.objects.active = body
    bpy.ops.object.join()
    # MPFB faces -Y with its left at +X; the game's figures face +X. Soles to the floor.
    turn = Matrix.Rotation(math.radians(90), 4, "Z")
    floor = min(v.co.z for v in body.data.vertices)
    turn = turn @ Matrix.Translation((0, 0, -floor))
    for ob in (rig, body):
        ob.matrix_parent_inverse = Matrix.Identity(4)
        world = ob.matrix_basis.copy()
        ob.matrix_basis = Matrix.Identity(4)
        ob.data.transform(turn @ world)
    rig.name = rig.data.name = "Armature"
    body.name = body.data.name = f"walker_{name}"
    bpy.context.view_layer.update()

    paint(name, {t: (m, (fig.dyes or {}).get(t, [])) for t, m in parts.items()}, out)
    path = os.path.join(out, f"walker_{name}.fbx")
    bpy.ops.object.select_all(action="DESELECT")
    rider.export_fbx(rig, body, path)
    height = max(v.co.z for v in body.data.vertices)
    stats = {
        "triangles": sum(counts.values()),
        "parts": counts,
        "vertices": len(body.data.vertices),
        "height": round(height, 3),
    }
    log(name, stats)
    return rig, body, stats


def stride(rig):
    """A mid-stride pose, for the preview: the walk itself is RideWorldLife's."""

    def swing(bone, degrees, axis="Y"):
        pb = rig.pose.bones[bone]
        head = pb.matrix.translation.copy()
        spin = Matrix.Rotation(math.radians(degrees), 4, axis)
        pb.matrix = Matrix.Translation(head) @ spin @ Matrix.Translation(-head) @ pb.matrix
        bpy.context.view_layer.update()

    for side, way in (("l", 1), ("r", -1)):
        swing(f"thigh_{side}", -24 * way)
        swing(f"calf_{side}", 6 if way > 0 else 28)
        arm = rig.pose.bones[f"upperarm_{side}"]
        now = rig.pose.bones[f"lowerarm_{side}"].head - arm.head
        want = Vector((-0.33 * way, 0.1 * way, -1.0))
        spin = now.rotation_difference(want).to_matrix().to_4x4()
        head = arm.matrix.translation.copy()
        arm.matrix = Matrix.Translation(head) @ spin @ Matrix.Translation(-head) @ arm.matrix
        bpy.context.view_layer.update()


def preview(name, rig, body, out):
    scene = bpy.context.scene
    for atlas, mat in zip(("Body", "Hair"), ("M_Body", "M_Hair"), strict=True):
        mat = bpy.data.materials[mat]
        mat.use_nodes = True
        tree = mat.node_tree
        shader = next(n for n in tree.nodes if n.type == "BSDF_PRINCIPLED")
        shader.inputs["Roughness"].default_value = 0.8
        tex = tree.nodes.new("ShaderNodeTexImage")
        tex.image = bpy.data.images.load(f"{out}/T_{name}_{atlas}_BaseColor.png")
        tree.links.new(tex.outputs["Color"], shader.inputs["Base Color"])
        if atlas == "Hair":
            tree.links.new(tex.outputs["Alpha"], shader.inputs["Alpha"])
    world = bpy.data.worlds.new("w")
    world.use_nodes = True
    world.node_tree.nodes["Background"].inputs[0].default_value = (0.6, 0.65, 0.7, 1)
    scene.world = world
    sun = bpy.data.objects.new("sun", bpy.data.lights.new("sun", "SUN"))
    sun.data.energy = 2.5
    sun.rotation_euler = (0.8, 0.3, 0.6)
    scene.collection.objects.link(sun)
    cam = bpy.data.objects.new("cam", bpy.data.cameras.new("cam"))
    scene.collection.objects.link(cam)
    scene.camera = cam
    scene.render.engine = "CYCLES"
    scene.cycles.samples = 12
    scene.view_settings.view_transform = "Standard"
    scene.render.resolution_x, scene.render.resolution_y = 420, 900
    cam.data.lens = 70
    for pose in ("rest", "walk"):
        if pose == "walk":
            stride(rig)
        for view, deg in (("front", 25), ("side", 95), ("back", 200)):
            a = math.radians(deg)
            cam.location = (5.6 * math.cos(a), 5.6 * math.sin(a), 1.25)
            aim = Vector((0, 0, 0.9)) - cam.location
            cam.rotation_euler = aim.to_track_quat("-Z", "Y").to_euler()
            scene.render.filepath = f"{out}/preview_{name}_{pose}_{view}.png"
            bpy.ops.render.render(write_still=True)


def main():
    args = sys.argv[sys.argv.index("--") + 1 :]
    packs, out = args[:2]
    names = [args[args.index("--only") + 1]] if "--only" in args else list(FIGURES)
    os.makedirs(out, exist_ok=True)
    stats = {}
    for name in names:
        rig, body, stats[name] = build(name, FIGURES[name], packs, out)
        if "--preview" in args:
            preview(name, rig, body, out)
    with open(os.path.join(out, "stats.json"), "w") as f:
        json.dump(stats, f, indent=1)
    log("done", sum(s["triangles"] for s in stats.values()), "triangles in all")


if __name__ == "__main__":
    main()
