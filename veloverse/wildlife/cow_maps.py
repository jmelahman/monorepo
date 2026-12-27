"""Paint the Highland hide and eight cutout locks in UV space. No external textures."""

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from veloverse.wildlife.fauna import out, rgb

N = 2048
DETAILS = ["hoof", "tail", "horn", "ear", "lip", "nose", "dark", "eye", "lids"]
rng = np.random.default_rng(256)


def noise(x, z, sx, sz):
    i, j = x / sx, z / sz
    a, b = np.floor(i).astype(int), np.floor(j).astype(int)
    t, u = i - a, j - b
    t, u = t * t * (3 - 2 * t), u * u * (3 - 2 * u)
    grid = rng.standard_normal((512, 512), dtype=np.float32)

    def row(k):
        return grid[k % 512, a % 512] * (1 - t) + grid[k % 512, (a + 1) % 512] * t

    return row(b) * (1 - u) + row(b + 1) * u


def paint_detail(colour, key, tint):
    i = DETAILS.index(key)
    x, z = i % 5 * 408, 1536 + i // 5 * 256
    pixels = colour[z : z + 256, x : x + 408, :3]
    pixels[:] = tint * pixels[:, :, :1] / max(0.001, float(pixels[:, :, 0].mean()))


def maps(name):
    # Family and single-animal exports must paint the same atlas.
    global rng
    rng = np.random.default_rng(256)
    colour = np.ones((N, N, 4), dtype=np.float32)
    height = np.zeros((N, N), dtype=np.float32)
    rough = np.full_like(height, 0.73)
    # Mirrored lateral projection. Dark socks and damp fetlocks fade into a
    # sun-bleached skirt. Throat and mask are darker than the wheaten crown.
    z, x = np.mgrid[:1536, :N].astype(np.float32)
    x = x / N * 2.65 - 1.1
    z = z / 1536 * 1.56 - 0.04
    curl = x + 0.21 * z + 0.012 * np.sin(32 * z + 19 * x) + noise(x, z, 0.05, 0.095) * 0.009
    fine = noise(curl, z, 0.0015, 0.013)
    locks = noise(curl, z, 0.007, 0.053)
    shade = noise(x, z, 0.099, 0.159)
    belly = np.exp(-(((z - 0.535) / 0.137) ** 2))
    mud = np.clip((0.45 - z) / 0.26 + 0.072 * locks, 0, 1)
    mask = np.clip((x - 1.09) * 4, 0, 1)
    brightness = (
        0.93 + shade * 0.062 + fine * 0.14 + locks * 0.043 + 0.29 * belly - 0.62 * mud - 0.32 * mask
    )
    colour[:1536, :, :3] = brightness[:, :, None] * rgb("865a3c")
    muzzle = np.exp(-(((x - 1.47) / 0.123) ** 2) - ((z - 0.999) / 0.075) ** 2)
    colour[:1536, :, :3] += muzzle[:, :, None] * rgb("986f4c")
    colour[:1536, :, 1:3] *= (1 + 0.31 * belly + 0.23 * mud)[:, :, None]
    # Sparse caked earth instead of stretched longitudinal fibres on the cannons.
    dirt = noise(x, z, 0.012, 0.017) * 0.13 + noise(x, z, 0.004, 0.004) * 0.16
    socks = np.clip((0.475 - z) / 0.152, 0, 1)
    colour[:1536, :, :3] *= 1 - socks[:, :, None]
    colour[:1536, :, :3] += socks[:, :, None] * rgb("563e2e") * (0.85 + dirt)[:, :, None]
    fine = fine * (1 - socks) + dirt * socks
    locks *= 1 - socks
    height[:1536] = fine * 0.103 + locks * 0.061
    rough[:1536] = 0.74 + 0.045 * fine - 0.12 * mud

    for i, key in enumerate(DETAILS):
        left, base = i % 5 * 408, 1536 + i // 5 * 256
        rect = np.s_[base : base + 256, left : left + 408]
        v, u = np.mgrid[:256, :408].astype(np.float32)
        u, v = (u / 408 - 0.04) / 0.92, (v / 256 - 0.04) / 0.92
        grain = rng.standard_normal(u.shape) * 0.04
        tone = 1 + grain
        color = {
            "hoof": "594534",
            "tail": "764124",
            "horn": "d5c5a0",
            "ear": "91562d",
            "lip": "69504a",
            "nose": "664b42",
            "dark": "24130f",
            "eye": "28170c",
            "lids": "41291c",
        }[key]
        if key == "horn":
            tone = (
                1 + noise(u + 0.02 * np.sin(v * 9), v, 0.019, 0.21) * 0.055 + grain * 0.52
            ) * np.interp(
                v, [0, 0.16, 0.43, 0.62, 0.78, 0.91, 1], [0.22, 0.44, 1, 0.83, 0.35, 0.045, 0.016]
            )
            rough[rect] = 0.49 + grain
        elif key == "nose":
            y = 0.109 * np.maximum(np.sin(np.pi * v), 0) ** 0.62 * np.cos(2 * np.pi * u)
            h = 0.053 * np.maximum(np.sin(np.pi * v), 0) ** 0.66 * np.sin(2 * np.pi * u)
            r = ((abs(y) - 0.06 - (h - 0.003) * 0.52) / 0.023) ** 2 + ((h - 0.004) / 0.017) ** 2
            tone = (1 + grain * 3 + 0.1 * noise(u, v, 0.032, 0.05)) * np.clip(
                (r - 0.22) * 1.3, 0.047, 1
            )
            rough[rect] = 0.39 + grain
        elif key == "eye":
            tone = 1 + np.sin(75 * u) * 0.08
            rough[rect] = 0.14
        elif key == "ear":
            tone = (1 + noise(u, v, 0.012, 0.2) * 0.27) * (0.45 + 0.58 * abs(np.cos(2 * np.pi * u)))
        elif key == "hoof":
            tone = np.clip(
                0.84 + noise(u, v, 0.046, 0.05) * 0.24 + noise(u, v, 0.009, 0.014) * 0.24 + grain,
                0.3,
                1.77,
            )
            rough[rect] = 0.88 + grain
        colour[rect][:, :, :3] = rgb(color) * tone[:, :, None]
        if key != "eye":
            height[rect] = grain * (2 if key == "nose" else 0.55)
    # Mask wraps the cheeks and darkens again just above the leather.
    rect = np.s_[1792:2048, 1632:2040]
    grain = noise(u + 0.014 * np.sin(v * 11 + u * 33), v, 0.003, 0.029)
    whisker = noise(u, v, 0.019, 0.089)
    buff = np.exp(-(((v - 0.224) / 0.133) ** 2) - ((u - 0.5) / 0.41) ** 4)
    colour[rect][:, :, :3] = (rgb("835537") + 0.65 * buff[:, :, None] * rgb("8b694a")) * (
        0.87 + 0.21 * grain + 0.08 * whisker
    )[:, :, None]
    height[rect] = grain * 0.174
    if name.startswith(("Ewe", "Lamb")):
        dark = name.endswith("Peat")
        face = rgb("483b32" if dark else "d3bb96")
        fleece = rgb("c2b699" if dark else "e1d8c1")
        # Crimp: bend nested contour loops around clumps and darken their valleys.
        tuft = noise(x, z, 0.027, 0.024)
        ring = np.cos(tuft * 8 + noise(x, z, 0.006, 0.006) * 1.7)
        curls = 0.94 + 0.076 * tuft + 0.065 * ring + 0.065 * shade + 0.063 * fine
        smooth = np.maximum(
            np.clip((x - 0.937 + locks * 0.013) * 13, 0, 1),
            np.clip((0.565 - z + 0.021 * tuft) * 12, 0, 1),
        )
        colour[:1536, :, :3] = (
            fleece * ((1 - smooth) * curls * (1 - 0.35 * belly))[:, :, None]
            + face
            * (smooth * (0.84 + 0.15 * shade + 0.14 * fine - 0.65 * mud + 0.19 * dirt))[:, :, None]
        )
        height[:1536] = (1 - smooth) * (0.47 * tuft + 0.22 * ring) + 0.06 * fine
        # The oblique face tile projects both orbital hollows and the nasal blaze.
        orbit = np.exp(-(((abs(u - 0.5) - 0.316) / 0.104) ** 2) - ((v - 0.682) / 0.081) ** 2)
        blaze = np.exp(-(((u - 0.5 + 0.014 * whisker) / (0.066 + 0.108 * v)) ** 2))
        freckles = np.clip(-noise(u, v, 0.009, 0.013) - 1.27, 0, 1) * np.clip(1.3 - v * 2, 0, 1)
        face_tone = (
            0.81 + 0.15 * grain + 0.09 * whisker - 0.42 * buff - 0.64 * orbit - 0.43 * freckles
        )
        colour[rect][:, :, :3] = (
            face * face_tone[:, :, None]
            + rgb("b7a68f" if dark else "d7ccb6") * (blaze * (0.34 if dark else 0.4))[:, :, None]
        )
        brow = np.exp(-(((x - 1.143) / 0.09) ** 2) - ((z - 1.18) / 0.073) ** 2)
        colour[:1536, :, :3] *= (1 - 0.52 * brow)[:, :, None]
        for key, code in (
            ("tail", fleece),
            ("ear", face * 0.69),
            ("nose", rgb("372b24" if dark else "745247")),
            ("lip", face * 0.42),
        ):
            paint_detail(colour, key, code)
    if name == "Calf":
        colour[:1536, :, :3] *= (1.48, 1.48, 1.29)
        colour[:1536, :, :3] += socks[:, :, None] * rgb("643d21")
        colour[1792:2048, 1632:2040, :3] *= (1.46, 1.39, 1.26)
    return colour, height, rough


def swatches(name):
    """Rasterise subpixel fibres in correlated families, with a splayed, thinning tip."""
    sheet = np.ones((N, N, 4), dtype=np.float32)
    heights = np.zeros((N, N), dtype=np.float32)
    rough = np.full_like(heights, 0.72)
    for i, code in enumerate(
        ("93603c", "673e28", "ae7850", "835035", "995e33", "c39563", "633b25", "492d20")
    ):
        rect = np.s_[i // 4 * 1024 : (i // 4 + 1) * 1024, i % 4 * 512 : (i % 4 + 1) * 512]
        tile = sheet[rect]
        tile[:, :, :3] = 0.5 * (rgb(code) + rgb("59331e" if i >= 6 else "885636"))
        if name == "Calf":
            # Soft ginger down; less banding where short overlapping locks end.
            tile[:, :, :3] = 0.59 * tile[:, :, :3] + 0.41 * rgb("80512e")
        wool = name.startswith(("Ewe", "Lamb"))
        if wool:
            tile[:, :, :3] = rgb("c2b699" if name.endswith("Peat") else "e1d8c1")
        tile[:, :, 3] = 0
        n = 155
        t = np.arange(1024)[:, None] / 1023
        root = rng.uniform(-1, 1, (1, n))
        clump = (root * 7).round()
        width = rng.uniform(0.79, 1.52, (1, n))
        length = np.clip(
            0.88 - 0.17 * root**2 + rng.normal(0, 0.085, (1, n)) + 0.055 * np.sin(clump * 2.1),
            0.36,
            0.991,
        )
        curl = rng.uniform(5, 11)
        x = (
            256
            + root * (155 - 51 * t)
            + 24 * np.sin(t * curl + i + root)
            + 17 * np.sin(14 * t + clump)
        )
        x += t * (rng.normal(0, 37, (1, n)) + 18 * np.sin(t * 22 + rng.uniform(0, 6, (1, n))))
        if wool:
            x += np.sin(39 * t + clump * 3) * 42 + np.sin(95 * t + root) * 14
        value = np.clip(rng.lognormal(0, 0.36, (1, n)) + 0.17 * np.cos(clump * 1.8), 0.34, 2.35)
        opacity = np.clip((length - t) * 22, 0, 1) * np.clip(
            (t - 0.13 * root**2 - 0.055 * np.sin(root * 11) ** 2) * 9, 0, 1
        )
        alpha = np.zeros((1024, 512))
        pigment = alpha.copy()
        for offset in (-2, -1, 0, 1, 2):
            k = np.rint(x).astype(int) + offset
            coverage = np.clip(width * (1 - 0.51 * t) + 0.56 - abs(k - x), 0, 1) * opacity
            idx = (1023 - np.arange(1024)[:, None], np.clip(k, 0, 511))
            np.add.at(alpha, idx, coverage)
            np.add.at(pigment, idx, coverage * value)
        tone = (pigment + 0.08) / (alpha + 0.08)
        tile[:, :, :3] *= (tone * (0.68 + 0.5 * t[::-1]))[:, :, None]
        tile[:, :, 3] = (alpha > 0.34).astype(np.float32)
        heights[rect] = tone * 0.22
        rough[rect] = np.clip(0.79 - tone * 0.12, 0.46, 0.92)
    if name == "Calf":
        sheet[:, :, :3] *= (1.72, 1.84, 1.57)
    return sheet, heights, rough


def surface(name, paint, alpha=False):
    mat = bpy.data.materials.new(name)
    mat.use_nodes = True
    nodes = mat.node_tree.nodes
    wire = mat.node_tree.links.new
    shader = nodes.get("Principled BSDF")
    colour, height, rough = paint()
    dy, dx = np.gradient(height)
    normal = np.stack((-dx, -dy, np.ones_like(dx)), axis=2)
    normal = 0.5 + 0.5 * normal / np.linalg.norm(normal, axis=2, keepdims=True)
    for suffix, data in [("", colour), ("_N", normal), ("_R", rough[:, :, None])]:
        path = out / f"T_{name}{suffix}.png"
        image = bpy.data.images.new(path.stem, N, N, alpha=True, float_buffer=True)
        if suffix:
            image.colorspace_settings.name = "Non-Color"
        pixels = np.ones_like(colour)
        pixels[:, :, :3] = data[:, :, :3]
        if not suffix and alpha:
            pixels[:, :, 3] = data[:, :, 3]
            pixels[:, :, :3] *= pixels[:, :, 3:]
        image.pixels.foreach_set(pixels.ravel())
        image.filepath_raw = str(path)
        image.file_format = "PNG"
        image.save()
        bpy.data.images.remove(image)
        tex = nodes.new("ShaderNodeTexImage")
        tex.image = bpy.data.images.load(str(path))
        if suffix:
            tex.image.colorspace_settings.name = "Non-Color"
        if suffix == "_N":
            bump = nodes.new("ShaderNodeNormalMap")
            wire(tex.outputs[0], bump.inputs["Color"])
            wire(bump.outputs[0], shader.inputs["Normal"])
        elif suffix == "_R":
            wire(tex.outputs[0], shader.inputs["Roughness"])
        else:
            wire(tex.outputs[0], shader.inputs["Base Color"])
            if alpha:
                clip = nodes.new("ShaderNodeMath")
                clip.operation = "GREATER_THAN"
                clip.inputs[1].default_value = 0.31
                wire(tex.outputs[1], clip.inputs[0])
                wire(clip.outputs[0], shader.inputs["Alpha"])
                shader.inputs["Subsurface Weight"].default_value = 0
                shader.inputs["Sheen Weight"].default_value = 0.09
    return mat
