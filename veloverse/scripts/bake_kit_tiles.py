"""Bakes the Kit page's tile pictures (Veloverse/Kit/*.jpg) from the rider and bike .blend files.

Each part is photographed twice, in black and in white: the picture of any other colour is a mix of
the two, which the game works out as the Kit page opens (RideMenuKit.cpp, from RiderKit.h's
colours). So a new colour needs no new picture; only a new shape does. The outfits have a white
picture for each of their six parts. Bare hands are the skin over the whole hand, with the shade,
roughness and normals the game wears without gloves (import_rider.py's Bare). The bikes are cut from
out/bike-variants' own renders.

    blender -b --disable-autoexec MALE/rider.blend --python-exit-code 1 \
        --python scripts/bake_kit_tiles.py -- OUT [ONLY,...]
    blender -b --disable-autoexec FEMALE/rider.blend ... -- OUT body_female
    python3 scripts/bake_kit_tiles.py --finish OUT Veloverse/Kit

MALE and FEMALE are rider/build_rider.py's output folders, whose T_*_Mask.png are read beside the
.blend. The first two write PNGs to OUT; the last cuts the bikes and saves the JPEGs. About a
second or two a picture on the CPU.
"""

import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
WIDE, TALL = (420, 234), (420, 346)  # twice the tiles' size in the 1080p frame
WHITE, BLACK = 0.8, 0.0
OUTFIT = ("jersey", "accent", "shorts", "socks", "helmet", "shoes")
# Tile: (looked at, height framed there in metres, size, the bike shows). Hair has none: the helmet
# covers it, so the page draws its colour.
VIEWS = {
    "helmet": ((0.355, -0.004, 1.385), 0.27, WIDE, False),
    "jersey": ((0.12, -0.05, 1.17), 0.56, WIDE, False),
    "accent": ((0.12, -0.05, 1.17), 0.56, WIDE, False),
    "shorts": ((0.0, -0.1, 0.86), 0.5, WIDE, True),
    "socks": ((0.1, -0.12, 0.44), 0.34, WIDE, True),
    "shoes": ((0.16, -0.12, 0.31), 0.24, WIDE, True),
    "gloves": ((0.52, -0.2, 0.94), 0.24, WIDE, True),
    "bare": ((0.52, -0.2, 0.94), 0.24, WIDE, True),  # the hand without its glove
    "skin": ((0.37, 0.0, 1.29), 0.3, WIDE, False),
    "outfit": ((0.13, -0.05, 0.83), 1.5, TALL, True),
    "body": ((0.13, -0.05, 1.05), 1.0, TALL, True),
}
BIKES = (
    "road_midnight road_coral endurance_jade endurance_pearl"
    " gravel_ochre gravel_sage tt_ion tt_orchid"
)


def finish(source, dest):
    from PIL import Image

    os.makedirs(dest, exist_ok=True)
    for name in sorted(os.listdir(source)):
        if name.endswith(".png"):
            image = Image.open(os.path.join(source, name)).convert("RGB")
            image.save(os.path.join(dest, name[:-4] + ".jpg"), quality=92, subsampling=0)
    for bike in BIKES.split():
        hero = os.path.join(REPO, "out/bike-variants", bike.replace("_", "-"), "render_hero.png")
        image = Image.open(hero).convert("RGB")
        high = image.height
        wide = round(high * TALL[0] / TALL[1])
        left = (image.width - wide) // 2
        image = image.crop((left, 0, left + wide, high)).resize(TALL, Image.Resampling.LANCZOS)
        image.save(os.path.join(dest, f"bike_{bike}.jpg"), quality=92, subsampling=0)


def bake(out, only):
    import bpy  # ty: ignore[unresolved-import]
    from mathutils import Vector  # ty: ignore[unresolved-import]

    sys.path.insert(0, os.path.join(REPO, "bike"))
    import build_bike  # ty: ignore[unresolved-import]

    source = os.path.dirname(bpy.data.filepath)
    scene = bpy.context.scene
    cam, _ = build_bike.setup_render_scene(False)
    scene.cycles.samples = 32
    scene.view_settings.view_transform = "Standard"  # so the game can mix the pictures
    scene.view_settings.look = "None"
    scene.view_settings.exposure = -0.75
    scene.render.resolution_percentage = 100
    scene.render.image_settings.file_format = "PNG"
    cam.data.sensor_fit = "VERTICAL"
    cam.data.sensor_height = 24
    cam.data.clip_start = 0.02
    bike = [o for o in bpy.data.objects if o.type == "MESH" and o.name not in ("Rider", "_floor")]
    tints = {}  # part: [(the mix's strength socket, its colour socket)]
    bares = []  # the sockets that are 1 for bare hands and 0 for gloved ones

    def image(tree, name):
        node = tree.nodes.new("ShaderNodeTexImage")
        node.image = bpy.data.images.load(os.path.join(source, name), check_existing=True)
        node.image.colorspace_settings.name = "Non-Color"
        node.image.alpha_mode = "CHANNEL_PACKED"
        return node

    def gloved_or_bare(tree, split):
        """A map's red, painted with the gloves on, or its green, without them."""
        mix = tree.nodes.new("ShaderNodeMix")
        tree.links.new(split.outputs[0], mix.inputs[2])
        tree.links.new(split.outputs[1], mix.inputs[3])
        bares.append(mix.inputs[0])
        return mix.outputs[0]

    def tint(material, parts, shade=None):
        """Lays each part's colour over the material's own where its mask channel says."""
        tree = bpy.data.materials[material].node_tree
        base = tree.nodes["Principled BSDF"].inputs["Base Color"]
        colour = base.links[0].from_socket
        shading = None
        if shade:
            split = tree.nodes.new("ShaderNodeSeparateColor")
            tree.links.new(image(tree, shade).outputs[0], split.inputs[0])
            shading = gloved_or_bare(tree, split)
        for part, (mask, channel) in parts.items():
            node = image(tree, mask)
            if channel == 3:
                strength = node.outputs["Alpha"]
            else:
                split = tree.nodes.new("ShaderNodeSeparateColor")
                tree.links.new(node.outputs[0], split.inputs[0])
                strength = split.outputs[channel]
            if part == "bare" and material == "M_Skin":  # everywhere but the shorts
                rest = tree.nodes.new("ShaderNodeMath")
                rest.operation = "SUBTRACT"
                rest.inputs[0].default_value = 1.0
                tree.links.new(strength, rest.inputs[1])
                strength = rest.outputs[0]
            on = tree.nodes.new("ShaderNodeMath")
            on.operation = "MULTIPLY"
            on.inputs[1].default_value = 0.0
            tree.links.new(strength, on.inputs[0])
            level = tree.nodes.new("ShaderNodeMath")
            level.operation = "MULTIPLY"
            level.inputs[0].default_value = 0.0
            level.inputs[1].default_value = 1.0
            if shading:
                twice = tree.nodes.new("ShaderNodeMath")
                twice.operation = "MULTIPLY"
                twice.inputs[1].default_value = 2.0
                tree.links.new(shading, twice.inputs[0])
                tree.links.new(twice.outputs[0], level.inputs[1])
            mix = tree.nodes.new("ShaderNodeMix")
            mix.data_type = "RGBA"
            tree.links.new(on.outputs[0], mix.inputs[0])
            tree.links.new(colour, mix.inputs[6])
            tree.links.new(level.outputs[0], mix.inputs[7])
            colour = mix.outputs[2]
            tints.setdefault(part, []).append((on.inputs[1], level.inputs[0]))
        tree.links.new(colour, base)

    body = {
        "jersey": ("T_Body_Mask.png", 0),
        "accent": ("T_Body_Mask.png", 1),
        "shorts": ("T_Body_Mask.png", 2),
        "socks": ("T_Body_Mask2.png", 0),
        "skin": ("T_Body_Mask2.png", 2),
        "gloves": ("T_Body_Mask2.png", 3),
    }
    for material in ("M_Skin", "M_Kit"):
        # Bare hands take the whole skin material but the shorts' hem: painted by their own masks,
        # whose edges are soft, they kept a line of the glove's orange cuff round the wrist.
        # The kit material has a little skin too, beside the hem.
        bare = body["shorts" if material == "M_Skin" else "skin"]
        tint(material, {"bare": bare, **body}, "T_Body_Shade.png")
        bsdf = bpy.data.materials[material].node_tree.nodes["Principled BSDF"]
        bsdf.inputs["Subsurface Weight"].default_value = 0.0
    tint("M_Helmet", {"helmet": ("T_Helmet_Mask.png", 0)})
    tint("M_Shoe", {"shoes": ("T_Shoe_Mask.png", 0)})

    skin = bpy.data.materials["M_Skin"].node_tree
    bsdf = skin.nodes["Principled BSDF"]
    split = skin.nodes.new("ShaderNodeSeparateColor")
    skin.links.new(image(skin, "T_Body_Roughness.png").outputs[0], split.inputs[0])
    skin.links.new(gloved_or_bare(skin, split), bsdf.inputs["Roughness"])
    normal = bsdf.inputs["Normal"].links[0].from_node.inputs["Color"].links[0].from_node
    normals = (normal.image, image(skin, "T_Body_NormalBare.png").image)

    def paint(levels):
        """Paints the parts named in a grey, and leaves the others their own colour."""
        bare = "bare" in levels
        for socket in bares:
            socket.default_value = float(bare)
        normal.image = normals[bare]
        for part, sockets in tints.items():
            for on, level in sockets:
                on.default_value = 1.0 if part in levels else 0.0
                level.default_value = levels.get(part, 0.0)

    towards = Vector((2.41, -3.32, 0.75)).normalized()

    def shoot(view, name, levels):
        look, high, size, with_bike = VIEWS[view]
        paint(levels)
        for o in bike:
            o.hide_render = not with_bike
        away = 5.5 if high > 0.7 else 2.4
        cam.location = Vector(look) + towards * away
        cam.rotation_euler = (-towards).to_track_quat("-Z", "Y").to_euler()
        cam.data.lens = 12 * away / (high / 2)
        scene.render.resolution_x, scene.render.resolution_y = size
        scene.render.filepath = os.path.join(out, name + ".png")
        bpy.ops.render.render(write_still=True)
        print("BAKED", name, flush=True)

    def wanted(name):
        return name in only if only else name != "body_female"

    for body_name in ("body_male", "body_female"):
        if wanted(body_name):
            shoot("body", body_name, {})
    for view in VIEWS:
        if view == "body" or not wanted(view):
            continue
        if view == "outfit":
            black = dict.fromkeys(OUTFIT, BLACK)
            shoot(view, "outfit_black", black)
            for part in OUTFIT:
                shoot(view, "outfit_" + part, {**black, part: WHITE})
        else:
            shoot(view, view + "_black", {view: BLACK})
            shoot(view, view + "_white", {view: WHITE})


if "--finish" in sys.argv:
    finish(*sys.argv[sys.argv.index("--finish") + 1 :][:2])
else:
    ARGS = sys.argv[sys.argv.index("--") + 1 :]
    bake(ARGS[0], set(ARGS[1].split(",")) if len(ARGS) > 1 else set())
