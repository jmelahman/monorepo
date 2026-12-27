"""White-faced hill ewe. The fleece mantle is part of the moving surface."""

from math import cos, sin, tau

import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]
from mathutils import noise as field  # ty: ignore[unresolved-import]
from veloverse.wildlife.cow_maps import N, maps, noise, paint_detail, surface
from veloverse.wildlife.fauna import rgb
from veloverse.wildlife.highland import Highland, ramp
from veloverse.wildlife.sheep import Sheep


class Cheviot(Sheep):
    hide_budget = 12500

    def __init__(self):
        super().__init__(False, False)

    def barrel(self):
        # Independent dorsal and ventral profiles: round the croup into the
        # tail, hollow the flank behind the last rib and drop the rumen.
        profile = [
            (-1.063, 0.053, 0.854, 0.748),
            (-1.024, 0.213, 1.004, 0.613),
            (-0.938, 0.33, 1.138, 0.522),
            (-0.826, 0.403, 1.231, 0.5),
            (-0.671, 0.436, 1.296, 0.526),
            (-0.525, 0.42, 1.31, 0.491),
            (-0.386, 0.416, 1.297, 0.401),
            (-0.212, 0.451, 1.28, 0.335),
            (-0.034, 0.462, 1.266, 0.316),
            (0.156, 0.438, 1.27, 0.354),
            (0.325, 0.393, 1.298, 0.437),
            (0.472, 0.376, 1.34, 0.477),
            (0.59, 0.357, 1.332, 0.454),
            (0.714, 0.296, 1.283, 0.503),
            (0.801, 0.222, 1.207, 0.586),
            (0.856, 0.146, 1.126, 0.724),
        ]
        self.mass([(x, 0, (a + b) / 2, w, (a - b) / 2) for x, w, a, b in profile])
        self.mass(
            [
                (0.454, 0, 0.91, 0.336, 0.39),
                (0.642, 0, 0.943, 0.327, 0.41),
                (0.754, 0, 0.979, 0.283, 0.374),
                (0.851, 0, 1.044, 0.244, 0.318),
                (0.935, 0, 1.118, 0.207, 0.244),
                (1.007, 0, 1.15, 0.166, 0.177),
            ]
        )

    def tail(self):
        self.loft(
            "tail",
            "tail",
            [
                (-1.026, 0, 0.634, 0.028, 0.031),
                (-1.031, 0, 0.704, 0.057, 0.067),
                (-1.012, 0, 0.84, 0.078, 0.082),
                (-0.945, 0, 1.021, 0.079, 0.102),
                (-0.825, 0, 1.149, 0.06, 0.074),
            ],
            12,
            axis="z",
        )

    def leg(self, s, d, rows):
        # Offset the planted foot without translating the shoulder or pelvis.
        self.mass([(x + d * k, s * y, z, w, h) for z, x, y, w, h, k in rows], "z")

    def fore(self, s, d):
        self.leg(
            s,
            d,
            [
                (0.061, 0.545, 0.189, 0.047, 0.039, 1),
                (0.139, 0.498, 0.19, 0.05, 0.045, 1),
                (0.169, 0.495, 0.19, 0.054, 0.049, 1),
                (0.203, 0.5, 0.19, 0.039, 0.038, 1),
                (0.343, 0.513, 0.192, 0.04, 0.038, 0.94),
                (0.378, 0.526, 0.19, 0.058, 0.049, 0.9),
                (0.421, 0.522, 0.19, 0.063, 0.053, 0.84),
                (0.455, 0.51, 0.19, 0.055, 0.049, 0.76),
                (0.482, 0.503, 0.19, 0.095, 0.08, 0.72),
                (0.534, 0.481, 0.199, 0.128, 0.1, 0.62),
                (0.647, 0.46, 0.213, 0.157, 0.132, 0.43),
                (0.768, 0.512, 0.218, 0.21, 0.17, 0.26),
                (0.919, 0.534, 0.224, 0.224, 0.184, 0.13),
                (1.049, 0.496, 0.239, 0.189, 0.158, 0),
                (1.185, 0.424, 0.213, 0.154, 0.126, 0),
                (1.296, 0.428, 0.139, 0.1, 0.064, 0),
            ],
        )

    def hind(self, s, d):
        self.leg(
            s,
            d,
            [
                (0.062, -0.681, 0.198, 0.044, 0.041, 1),
                (0.133, -0.721, 0.198, 0.052, 0.045, 1),
                (0.17, -0.734, 0.2, 0.056, 0.05, 1),
                (0.215, -0.734, 0.2, 0.042, 0.039, 1),
                (0.366, -0.757, 0.198, 0.043, 0.041, 0.91),
                (0.415, -0.762, 0.199, 0.062, 0.054, 0.85),
                (0.456, -0.753, 0.198, 0.082, 0.067, 0.78),
                (0.509, -0.707, 0.208, 0.132, 0.104, 0.68),
                (0.597, -0.669, 0.218, 0.198, 0.145, 0.49),
                (0.722, -0.702, 0.216, 0.257, 0.189, 0.32),
                (0.878, -0.734, 0.222, 0.276, 0.21, 0.13),
                (1.038, -0.701, 0.213, 0.261, 0.201, 0),
                (1.167, -0.66, 0.189, 0.209, 0.163, 0),
                (1.256, -0.623, 0.166, 0.107, 0.101, 0),
            ],
        )

    def shape(self, p):
        x, y, z = p
        nose = ramp((x - 1.172) / 0.235)
        return Vector(
            (
                0.572 * x - 0.029 * nose,
                y * (0.572 - 0.05 * ramp((x - 0.82) / 0.21) - 0.184 * nose),
                0.509 * z + 0.076 * ramp(z / 0.56) + 0.078 * ramp((x - 0.72) / 0.24) - 0.027 * nose,
            )
        )

    def detail(self):
        super().detail()

        def vertices(key, end):
            return {i for f in self.faces[self.parts[key] : self.parts[end]] for i in f}

        for i in vertices("ear", "lip"):
            p = self.points[i]
            t = ramp((abs(p.y) - 0.133) / 0.248)
            p.x += 0.134 * t
            p.y *= 1 + 0.135 * t
            p.z += 0.046 * t
        # Keep the paired recessed nares but fold the pad down into the
        # tapered bridge, leaving only a narrow band of exposed leather.
        for i in vertices("nose", "dark"):
            p = self.points[i]
            p.y *= 0.813
            p.z = 0.951 + 0.63 * (p.z - 0.962)
            p.x -= 0.006 + 0.009 * (abs(p.y) / 0.09) ** 2

    def fuse(self):
        super().fuse()
        # Low-frequency ridges survive even the card-free reduction. Use
        # volume coordinates so the clumps roll over the back and underbelly.
        normals = [Vector() for _ in self.points]
        for face in self.faces:
            a, b, c = (self.points[i] for i in face)
            n = (b - a).cross(c - a)
            for i in face:
                normals[i] += n
        for p, n in zip(self.points, normals, strict=True):
            wool = ramp((1.024 - p.x) / 0.112) * ramp(
                (p.z - 0.414) / 0.092 if abs(p.x) > 0.38 else 1
            )
            if wool:
                bump = (
                    0.028 * field.noise(p * 9)
                    + 0.017 * field.noise(p * 22)
                    + 0.009 * field.noise(p * 44)
                )
                p += n.normalized() * wool * bump

    def groom(self):
        # Only the crown, belly, haunch, bib and leg hems need flyaways.
        rand = self.rng.uniform
        for i in range(440):
            a = tau * i * 0.618034
            d = Vector((0, sin(a), cos(a)))
            x = rand(-1.05, 0.982)
            centre = Vector((x, 0, 0.85 + 0.26 * ramp((x - 0.58) / 0.38)))
            p, n, _, _ = self.tree.ray_cast(centre + d * 0.78, -d, 0.78)
            if p is None or p.z < 0.31 or (abs(n.y) > 0.64 and -0.89 < x < 0.73):
                continue
            if abs(x) > 0.38 and p.z < 0.464:
                continue
            self.tuft(p, n)
        for x, y in self.feet.values():
            for i in range(24):
                d = Vector((cos(i * 2.4), sin(i * 2.4), 0))
                p, n, _, _ = self.tree.ray_cast(
                    Vector((x, y, rand(0.476, 0.602))) + d * 0.26, -d, 0.271
                )
                if p is not None:
                    self.tuft(p, n)

    def tuft(self, p, n):
        across = n.cross(Vector((0.11, 0.07, -1))).normalized()
        sweep = across.cross(n)
        size = self.rng.uniform(0.032, 0.061)
        tile = self.rng.randrange(4) + (4 if p.z < 0.62 or p.x < -0.85 else 0)
        self.card(
            [
                p + n * h + sweep * size * t
                for h, t in ((-0.013, -0.3), (0.004, 0.08), (0.009, 0.5), (-0.003, 1))
            ],
            across,
            n,
            size,
            tile,
        )

    def material(self):
        return surface(self.name, mantle)

    def skin(self):
        Highland.skin(self)
        mesh = self.obj.data
        mesh.materials.append(surface(self.name + "Hair", fringe, True))
        for poly in list(mesh.polygons)[self.parts["end"] :]:
            poly.material_index = 1
        normals = [v.normal.copy() for v in list(mesh.vertices)[: self.card_start]]
        mesh.normals_split_custom_set_from_vertices(normals + self.normals)


def mantle():
    colour, height, rough = maps("EweChalk")
    z, x = np.mgrid[:1536, :N].astype(np.float32)
    x = x / N * 2.65 - 1.1
    z = z / 1536 * 1.56 - 0.04
    # Warp the staple contours at two scales. The widest valleys hold dirt;
    # finer kinks mostly affect grazing light, not the diffuse pigment.
    broad = noise(x, z, 0.129, 0.092)
    u = x + 0.017 * noise(x, z, 0.048, 0.054) + 0.003 * noise(x, z, 0.009, 0.011)
    v = z + 0.019 * noise(x, z, 0.058, 0.062) + 0.003 * noise(x, z, 0.011, 0.009)
    tuft = noise(u, v, 0.034, 0.031)
    staple = noise(u, v, 0.015, 0.018)
    crimp = np.sin(5.4 * staple + 3.2 * tuft + noise(x, z, 0.003, 0.004))
    grain = noise(x, z, 0.0018, 0.002)
    crease = np.exp(-(((tuft + 0.28 * staple) / 0.245) ** 2))
    dirt = np.clip(
        (0.805 - z) * 1.25 + (-0.76 - x).clip(0) * 1.6 + 0.061 * broad + 0.045 * staple, 0, 0.79
    )
    tint = rgb("e1d9c6") + (rgb("a18a63") - rgb("e1d9c6")) * dirt[:, :, None]
    tone = (
        1
        + 0.058 * broad
        + 0.053 * tuft
        + 0.044 * staple
        - 0.117 * crease
        + 0.044 * crimp
        + 0.069 * grain
    )
    # The centre of the belly dips lower than the stocking boundary.
    hem = 0.46 - 0.25 * np.clip((0.48 - abs(x)) / 0.21, 0, 1)
    wool = np.clip((z - hem + 0.018 * tuft) * 17, 0, 1) * np.clip(
        (1.018 - x + 0.012 * staple) * 18, 0, 1
    )
    sock = 1 - 0.54 * np.clip((0.31 - z) / 0.197, 0, 1) + 0.071 * grain + 0.061 * broad
    short = rgb("eee6d3") * sock[:, :, None]
    colour[:1536, :, :3] = tint * tone[:, :, None] * wool[:, :, None] + short * (
        1 - wool[:, :, None]
    )
    height[:1536] = (
        wool * (0.92 * tuft + 0.32 * staple - 0.81 * crease + 0.13 * crimp) + 0.082 * grain
    )
    rough[:1536] = np.clip(0.86 + 0.043 * tuft + 0.054 * grain - 0.059 * dirt, 0.64, 1)
    # Lift the ivory cheek hair without washing out the orbital shadows.
    face = colour[1792:, 1632:2040, :3]
    face *= (1.17, 1.38, 1.76)
    for key, code in (("tail", "c5b69b"), ("ear", "deceba"), ("nose", "483c39"), ("lip", "bbae9c")):
        paint_detail(colour, key, rgb(code))
    return colour, height, rough


def fringe():
    sheet = np.ones((N, N, 4), dtype=np.float32)
    height = np.zeros((N, N), dtype=np.float32)
    rough = np.full_like(height, 0.87)
    v, u = np.mgrid[:1024, :512].astype(np.float32)
    u, v = u / 512 - 0.5, v / 1024 - 0.48
    for i in range(8):
        rect = np.s_[i // 4 * 1024 : (i // 4 + 1) * 1024, i % 4 * 512 : (i % 4 + 1) * 512]
        fuzz = noise(u, v, 0.007, 0.023)
        wave = noise(u, v, 0.054, 0.08)
        edge = (u / 0.357) ** 2 + (v / 0.364) ** 2 + 0.31 * wave + 0.21 * fuzz
        sheet[rect][:, :, 3] = edge < 1
        sheet[rect][:, :, :3] = (
            rgb("e1d9c6" if i < 4 else "cbbda3") * (1 + 0.057 * fuzz + 0.037 * wave)[:, :, None]
        )
        height[rect] = 0.13 * fuzz
    return sheet, height, rough
