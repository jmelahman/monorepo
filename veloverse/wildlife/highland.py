"""Adult Highland cow study. Measurements in metres, nose +X. See cow_review.py."""

from math import cos, exp, pi, sin, tau
from typing import ClassVar

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]
from veloverse.wildlife.cattle import Cattle
from veloverse.wildlife.fauna import Animal, link


def ramp(x):
    t = min(1, max(0, x))
    return t * t * (3 - 2 * t)


class Highland(Cattle):
    clips: ClassVar = {**Cattle.clips, "Walk": 40}
    stride_m = 0.79

    def skin(self):
        # Fit the neck after combing, so the poll, horns and locks move with the head.
        def carriage(p):
            x, y, z = p
            lift = ramp((x - 0.555) / 0.385) * ramp((z - 0.42) / 0.31)
            muscle = 4 * lift * (1 - lift)
            return Vector(
                (
                    x - 0.067 * lift,
                    y * (1 + 0.155 * muscle),
                    z - 0.122 * lift + 0.14 * muscle * (z - 0.972),
                )
            )

        self.points = [carriage(p) for p in self.points]
        for name in ("head", "jaw"):
            p, parent = self.joints[name]
            self.joints[name] = (carriage(p), parent)
        super().skin()

    def pose(self, clip, t):
        pose = super().pose(clip, t)
        # The shorter, less upright neck needs a little extra reach into the turf.
        (roll, pitch, yaw), loc = pose["neck"]
        pose["neck"] = ((roll, 1.052 * pitch, yaw), loc)
        (_, bite, _), jaw = pose["jaw"]
        pose["jaw"] = ((0, 0.51 * bite, 0), Vector(jaw) * 0.8)
        if clip == "Chew":
            pose["body"] = ((0, 0, 0), (0, 0, -0.348 + 0.004 * sin(t)))
            pose["tail"] = ((0.96, 0, 0), (0, 0, 0))
            for i in range(4):
                side = 1 if i in (0, 3) else -1
                pose[f"foot{i}"] = ((0, -1.37, 0), (0.128, side * 0.032, 0.041))
        return pose

    def __init__(self):
        Animal.__init__(self, "Cow")
        self.joints.update(
            body=((0, 0, 0.906), "root"),
            neck=((0.483, 0, 0.921), "body"),
            head=((0.966, 0, 1.268), "neck"),
            jaw=((1.117, 0, 1.102), "head"),
            tail=((-0.853, 0, 1.214), "body"),
        )
        self.feet = {}
        self.barrel()
        for i, (front, side) in enumerate(((True, 1), (False, -1), (True, -1), (False, 1))):
            foot = f"foot{i}"
            offset = (0.09 if front else 0.125) * side
            x = (0.524 if front else -0.696) + offset
            y = (0.189 if front else 0.198) * side
            self.feet[foot] = (x, y)
            self.joints[foot] = ((x, y, 0), "root")
            if front:
                self.fore(side, offset)
            else:
                self.hind(side, offset)
        self.skull()
        self.fuse()
        self.parts = {"hide": 0}
        self.detail()
        self.parts["end"] = len(self.faces)

    def mass(self, sections, axis="x"):
        self.loft("body", "hide", sections, 32, axis=axis)

    def barrel(self):
        # Dorsal and ventral contours are independent. Full rumen, tighter flank,
        # angular hook of hip and shallow hollow behind the scapular spine.
        stations = [
            (-0.968, 0.12, 1.011, 0.805),
            (-0.919, 0.223, 1.129, 0.72),
            (-0.815, 0.278, 1.206, 0.67),
            (-0.67, 0.304, 1.249, 0.664),
            (-0.566, 0.315, 1.254, 0.639),
            (-0.448, 0.301, 1.236, 0.581),
            (-0.325, 0.318, 1.224, 0.536),
            (-0.14, 0.363, 1.219, 0.488),
            (0.052, 0.368, 1.221, 0.473),
            (0.22, 0.35, 1.23, 0.468),
            (0.332, 0.317, 1.247, 0.49),
            (0.443, 0.279, 1.276, 0.519),
            (0.534, 0.259, 1.295, 0.518),
            (0.624, 0.243, 1.276, 0.502),
            (0.719, 0.209, 1.226, 0.54),
            (0.796, 0.131, 1.172, 0.642),
            (0.838, 0.07, 1.072, 0.749),
        ]
        self.mass([(x, 0, (a + b) / 2, w, (a - b) / 2) for x, w, a, b in stations])
        self.mass(
            [
                (0.416, 0, 1, 0.224, 0.224),
                (0.558, 0, 0.961, 0.252, 0.31),
                (0.712, 0, 0.972, 0.231, 0.279),
                (0.791, 0, 1.015, 0.217, 0.228),
                (0.91, 0, 1.072, 0.203, 0.198),
                (1.04, 0, 1.093, 0.157, 0.166),
            ]
        )
        # Loose dewlap folds into the brisket below the windpipe.
        self.mass(
            [
                (0.55, 0, 0.625, 0.133, 0.129),
                (0.684, 0, 0.665, 0.131, 0.159),
                (0.773, 0, 0.704, 0.077, 0.135),
                (0.864, 0, 0.811, 0.056, 0.116),
                (0.964, 0, 0.928, 0.056, 0.105),
                (1.041, 0, 0.99, 0.065, 0.088),
            ]
        )
        self.mass(
            [
                (-0.697, 0, 0.56, 0.07, 0.074),
                (-0.587, 0, 0.532, 0.128, 0.115),
                (-0.463, 0, 0.526, 0.133, 0.107),
                (-0.36, 0, 0.556, 0.108, 0.069),
                (-0.272, 0, 0.592, 0.062, 0.033),
            ]
        )

    def fore(self, s, d):
        def row(x, y, z, w, h, k):
            return (x + k * d, s * y, z, w, h)

        self.mass(
            [
                row(*r)
                for r in [
                    (0.546, 0.189, 0.06, 0.04, 0.038, 1),
                    (0.507, 0.189, 0.129, 0.044, 0.042, 1),
                    (0.494, 0.189, 0.166, 0.05, 0.045, 1),
                    (0.497, 0.189, 0.214, 0.036, 0.032, 1),
                    (0.508, 0.19, 0.313, 0.034, 0.033, 0.91),
                    (0.526, 0.187, 0.381, 0.048, 0.043, 0.81),
                    (0.533, 0.188, 0.419, 0.052, 0.044, 0.76),
                    (0.512, 0.186, 0.463, 0.049, 0.048, 0.65),
                    (0.483, 0.184, 0.552, 0.071, 0.065, 0.46),
                    (0.455, 0.185, 0.652, 0.105, 0.085, 0.34),
                    (0.488, 0.188, 0.74, 0.143, 0.107, 0.24),
                    (0.546, 0.183, 0.845, 0.168, 0.116, 0.15),
                    (0.556, 0.18, 0.946, 0.137, 0.104, 0.1),
                    (0.499, 0.15, 1.066, 0.112, 0.099, 0),
                    (0.45, 0.139, 1.164, 0.091, 0.072, 0),
                ]
            ],
            "z",
        )
        # Scapula slopes back from the point of shoulder; triceps behind it.
        self.mass(
            [
                (0.566, 0.17 * s, 0.68, 0.065, 0.046),
                (0.596, 0.183 * s, 0.76, 0.091, 0.083),
                (0.593, 0.196 * s, 0.855, 0.129, 0.098),
                (0.556, 0.205 * s, 0.946, 0.13, 0.103),
                (0.503, 0.215 * s, 1.048, 0.12, 0.085),
                (0.437, 0.188 * s, 1.142, 0.1, 0.061),
                (0.39, 0.125 * s, 1.2, 0.064, 0.029),
            ],
            "z",
        )
        self.mass(
            [
                (0.424, 0.223 * s, 0.602, 0.039, 0.04),
                (0.431, 0.238 * s, 0.714, 0.099, 0.052),
                (0.453, 0.226 * s, 0.887, 0.126, 0.096),
                (0.427, 0.211 * s, 1.015, 0.094, 0.082),
                (0.402, 0.19 * s, 1.11, 0.075, 0.062),
            ],
            "z",
        )

    def hind(self, s, d):
        self.mass(
            [
                (x + k * d, s * y, z, w, h)
                for x, y, z, w, h, k in [
                    (-0.681, 0.198, 0.061, 0.046, 0.039, 1),
                    (-0.72, 0.198, 0.132, 0.044, 0.043, 1),
                    (-0.729, 0.199, 0.163, 0.05, 0.046, 1),
                    (-0.732, 0.198, 0.211, 0.036, 0.034, 1),
                    (-0.744, 0.195, 0.32, 0.035, 0.033, 0.94),
                    (-0.752, 0.188, 0.399, 0.047, 0.042, 0.86),
                    (-0.755, 0.183, 0.452, 0.066, 0.05, 0.81),
                    (-0.722, 0.184, 0.502, 0.079, 0.054, 0.73),
                    (-0.67, 0.188, 0.568, 0.096, 0.071, 0.55),
                    (-0.642, 0.186, 0.65, 0.144, 0.114, 0.36),
                    (-0.679, 0.169, 0.761, 0.213, 0.146, 0.19),
                    (-0.704, 0.163, 0.89, 0.242, 0.159, 0.1),
                    (-0.702, 0.166, 1.025, 0.225, 0.149, 0),
                    (-0.665, 0.163, 1.148, 0.162, 0.123, 0),
                    (-0.594, 0.172, 1.226, 0.085, 0.086, 0),
                ]
            ],
            "z",
        )
        self.mass(
            [
                (-0.739 + 0.75 * d, 0.18 * s, 0.45, 0.051, 0.036),
                (-0.773 + 0.57 * d, 0.179 * s, 0.559, 0.069, 0.052),
                (-0.813 + 0.39 * d, 0.185 * s, 0.692, 0.088, 0.089),
                (-0.825, 0.171 * s, 0.805, 0.123, 0.114),
                (-0.839, 0.141 * s, 0.96, 0.13, 0.129),
                (-0.804, 0.137 * s, 1.128, 0.105, 0.118),
            ],
            "z",
        )
        self.mass(
            [
                (-0.659 + 0.48 * d, 0.189 * s, 0.527, 0.04, 0.039),
                (-0.595 + 0.38 * d, 0.206 * s, 0.582, 0.081, 0.054),
                (-0.556 + 0.29 * d, 0.21 * s, 0.65, 0.119, 0.081),
                (-0.571, 0.217 * s, 0.761, 0.154, 0.1),
                (-0.62, 0.202 * s, 0.92, 0.168, 0.131),
                (-0.654, 0.206 * s, 1.057, 0.15, 0.114),
                (-0.581, 0.232 * s, 1.18, 0.095, 0.088),
                (-0.559, 0.223 * s, 1.218, 0.052, 0.054),
            ],
            "z",
        )

    def skull(self):
        self.mass(
            [
                (0.886, 0, 1.155, 0.105, 0.091),
                (0.943, 0, 1.169, 0.141, 0.145),
                (1.001, 0, 1.174, 0.166, 0.183),
                (1.069, 0, 1.166, 0.177, 0.195),
                (1.127, 0, 1.147, 0.168, 0.18),
                (1.17, 0, 1.126, 0.143, 0.149),
                (1.212, 0, 1.084, 0.114, 0.121),
                (1.264, 0, 1.035, 0.099, 0.102),
                (1.326, 0, 0.986, 0.107, 0.081),
                (1.357, 0, 0.973, 0.104, 0.07),
                (1.383, 0, 0.968, 0.089, 0.052),
            ]
        )
        for s in (-1, 1):
            self.mass(
                [
                    (1.011, 0.091 * s, 1.076, 0.045, 0.073),
                    (1.065, 0.099 * s, 1.075, 0.07, 0.102),
                    (1.135, 0.088 * s, 1.061, 0.065, 0.097),
                    (1.248, 0.056 * s, 0.977, 0.045, 0.052),
                    (1.329, 0.042 * s, 0.954, 0.042, 0.043),
                ]
            )
            self.mass(
                [
                    (1.061, 0.118 * s, 1.214, 0.042, 0.044),
                    (1.105, 0.144 * s, 1.224, 0.05, 0.052),
                    (1.154, 0.138 * s, 1.223, 0.06, 0.038),
                    (1.193, 0.115 * s, 1.197, 0.04, 0.031),
                ]
            )

    def weight(self, p):
        x, y, z = p
        if z < 0.7 and abs(x) > 0.27:
            foot = min(
                self.feet, key=lambda f: (x - self.feet[f][0]) ** 2 + (y - self.feet[f][1]) ** 2
            )
            f = ramp((0.703 - z) / 0.422) * ramp((abs(x) - 0.26) / 0.14)
            return {foot: f, "body": 1 - f}
        a = ramp((x - 0.537) / 0.29)
        b = ramp((x - 0.886) / 0.173)
        return {"body": 1 - a, "neck": a - b, "head": b}

    def fuse(self):
        mesh = bpy.data.meshes.new("Study")
        mesh.from_pydata(self.points, [], self.faces)
        obj = link(bpy.data.objects.new("Clay", mesh))
        bpy.context.view_layer.objects.active = obj
        obj.select_set(True)
        mesh.remesh_voxel_size = 0.008
        bpy.ops.object.voxel_remesh()
        smooth = obj.modifiers.new("Blend", "SMOOTH")
        smooth.factor = 0.93
        smooth.iterations = 33
        bpy.ops.object.modifier_apply(modifier=smooth.name)
        dec = obj.modifiers.new("Retopo", "DECIMATE")
        dec.ratio = 11200 / len(obj.data.loop_triangles)
        dec.use_collapse_triangulate = True
        bpy.ops.object.modifier_apply(modifier=dec.name)
        self.points = [v.co.copy() for v in obj.data.vertices]
        self.weights = [self.weight(v) for v in self.points]
        self.faces = [tuple(p.vertices) for p in obj.data.polygons]
        self.uv = [
            ((v.x + 1.1) / 2.65, (v.z + 0.04) / 1.56)
            for face in self.faces
            for i in face
            for v in [self.points[i]]
        ]
        bpy.data.objects.remove(obj, do_unlink=True)

    def start(self, part):
        self.parts[part] = len(self.faces)

    def detail(self):
        self.start("hoof")
        first = len(self.points)
        for foot, (x, y) in self.feet.items():
            for s in (-1, 1):
                self.loft(
                    foot,
                    "hoof",
                    [
                        (x + 0.026, y + 0.026 * s, 0, 0.081, 0.026),
                        (x + 0.03, y + 0.028 * s, 0.018, 0.08, 0.027),
                        (x + 0.022, y + 0.027 * s, 0.038, 0.074, 0.026),
                        (x + 0.006, y + 0.026 * s, 0.071, 0.058, 0.024),
                        (x - 0.008, y + 0.021 * s, 0.092, 0.045, 0.021),
                    ],
                    12,
                    axis="z",
                )
                self.loft(
                    foot,
                    "hoof",
                    [
                        (x - 0.077, y + 0.022 * s, 0.093, 0.007, 0.006),
                        (x - 0.066, y + 0.021 * s, 0.124, 0.017, 0.014),
                        (x - 0.058, y + 0.019 * s, 0.143, 0.009, 0.009),
                    ],
                    8,
                    axis="z",
                )
        for v, foot in zip(self.points[first:], self.weights[first:], strict=True):
            x, y = self.feet[foot]
            v.x = x + (v.x - x) * 0.75
            v.y = y + (v.y - y) * 0.77
            v.z *= 0.82
        self.start("tail")
        self.loft(
            "tail",
            "tail",
            [
                (-1.016, 0.024, 0.234, 0.014, 0.017),
                (-1.017, 0.01, 0.4, 0.022, 0.021),
                (-1.013, 0, 0.67, 0.017, 0.02),
                (-0.996, 0, 0.932, 0.025, 0.027),
                (-0.969, 0, 1.088, 0.034, 0.035),
                (-0.91, 0, 1.158, 0.036, 0.039),
                (-0.827, 0, 1.202, 0.04, 0.042),
            ],
            14,
            axis="z",
        )
        self.start("horn")
        for s in (-1, 1):
            path = [
                (1.034, 0.076, 1.269, 0.065),
                (0.999, 0.196, 1.302, 0.056),
                (0.973, 0.271, 1.318, 0.046),
                (0.985, 0.357, 1.332, 0.039),
                (1.018, 0.439, 1.354, 0.031),
                (1.065, 0.523, 1.396, 0.024),
                (1.109, 0.58, 1.455, 0.017),
                (1.152, 0.617, 1.526, 0.009),
                (1.189, 0.631, 1.601, 0.001),
            ]
            curve = []
            for i in range(len(path) - 1):
                a, b, c, d = (
                    Vector(path[max(0, min(j, len(path) - 1))]) for j in range(i - 1, i + 3)
                )
                for t in (0, 0.5):
                    curve.append(
                        (
                            2 * b
                            + (c - a) * t
                            + (2 * a - 5 * b + 4 * c - d) * t * t
                            + (3 * b - a - 3 * c + d) * t**3
                        )
                        * 0.5
                    )
            self.tube("head", [(x, s * y, z, r) for x, y, z, r in [*curve, path[-1]]], 16)
        self.start("ear")
        for s in (-1, 1):
            before = len(self.points)
            self.loft(
                "head",
                "ear",
                [
                    (x, s * y, z, h, w)
                    for x, y, z, h, w in [
                        (1.008, 0.137, 1.229, 0.035, 0.047),
                        (0.978, 0.196, 1.21, 0.044, 0.041),
                        (0.949, 0.265, 1.221, 0.063, 0.032),
                        (0.917, 0.322, 1.242, 0.051, 0.023),
                        (0.874, 0.382, 1.273, 0.009, 0.005),
                    ][::s]
                ],
                16,
                axis="y",
            )
            for v in self.points[before:]:
                if v.x > 1.064 - 0.49 * abs(v.y):
                    v.x -= 0.041 * exp(
                        -(((abs(v.y) - 0.28) / 0.07) ** 2) - ((v.z - 1.224) / 0.037) ** 2
                    )
        self.start("lip")
        self.loft(
            "jaw",
            "lip",
            [
                (1.103, 0, 1.036, 0.087, 0.059),
                (1.22, 0, 0.973, 0.079, 0.053),
                (1.292, 0, 0.946, 0.089, 0.053),
                (1.347, 0, 0.927, 0.091, 0.039),
                (1.377, 0, 0.914, 0.072, 0.025),
                (1.393, 0, 0.912, 0.045, 0.016),
            ],
            20,
        )
        self.start("nose")
        # A folded nasal plane, with two recessed pear-shaped nares and a philtrum.
        start = len(self.points)
        n = 48
        for i in range(23):
            a = pi * (0.00001 + 0.99998 * i / 22)
            for j in range(n):
                t = tau * j / n
                y = 0.109 * sin(a) ** 0.62 * cos(t)
                z = 0.962 + 0.053 * sin(a) ** 0.66 * sin(t)
                u = (abs(y) - 0.06 - (z - 0.965) * 0.52) / 0.023
                v = (z - 0.966) / 0.017
                r = u * u + v * v
                depth = 0.023 * exp(-r * r) - 0.006 * exp(-((r - 1.5) ** 2) / 0.79)
                x = (
                    1.364
                    - 0.048 * cos(a)
                    - ramp((a - 1.57) * 2) * (depth + 0.002 * exp(-((y / 0.008) ** 2)))
                )
                self.points.append(Vector((x, y, z)))
                self.weights.append("head")
                if i:
                    k = start + (i - 1) * n
                    p, q = k + j, k + (j + 1) % n
                    self.faces.append((p, q, q + n, p + n))
                    self.uv.extend(
                        [
                            (u / n, v / 22)
                            for u, v in [(j, i - 1), (j + 1, i - 1), (j + 1, i), (j, i)]
                        ]
                    )
        self.start("dark")
        for s in (-1, 1):
            self.tube(
                "head",
                [
                    (1.287, 0.088 * s, 0.922, 0.0004),
                    (1.332, 0.094 * s, 0.918, 0.002),
                    (1.371, 0.083 * s, 0.916, 0.0025),
                    (1.391, 0.057 * s, 0.914, 0.002),
                    (1.398, 0, 0.913, 0.002),
                ],
                8,
            )
        self.start("eye")
        for s in (-1, 1):
            self.oval("head", "eye", (1.155, 0.15 * s, 1.18), (0.026, 0.019, 0.021), 14)
        self.start("lids")
        for s in (-1, 1):
            for sign in (-1, 1):
                self.tube(
                    "head",
                    [
                        (
                            1.156 + 0.033 * cos(t),
                            s * (0.147 - 0.015 * cos(t) + 0.013 * sin(t)),
                            1.178 + 0.014 * sign * sin(t) - 0.004 * cos(t),
                            0.004 + 0.001 * sin(t),
                        )
                        for t in [pi * i / 8 for i in range(9)]
                    ],
                    8,
                )

    def tube(self, bone, path, n):
        start = len(self.points)
        for i, (x, y, z, r) in enumerate(path):
            tangent = (
                Vector(path[min(i + 1, len(path) - 1)][:3]) - Vector(path[max(0, i - 1)][:3])
            ).normalized()
            if not i:
                normal = tangent.orthogonal().normalized()
            normal = (normal - tangent * tangent.dot(normal)).normalized()
            other = tangent.cross(normal)
            for j in range(n):
                a = tau * j / n
                self.points.append(Vector((x, y, z)) + r * (normal * cos(a) + other * sin(a)))
                self.weights.append(bone)
                if i:
                    k = start + (i - 1) * n
                    p, q = k + j, k + (j + 1) % n
                    self.faces.append((p, q, q + n, p + n))
                    self.uv.extend(
                        [
                            (u / n, v / (len(path) - 1))
                            for u, v in [(j, i - 1), (j + 1, i - 1), (j + 1, i), (j, i)]
                        ]
                    )

    def material(self):
        mat = bpy.data.materials.new("Clay")
        mat.use_nodes = True
        mat.node_tree.nodes.get("Principled BSDF").inputs[0].default_value = (0.34, 0.34, 0.34, 1)
        return mat
