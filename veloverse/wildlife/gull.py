"""Adult herring gull. Run in fresh Blender with -P wildlife/gull.py -- OUT."""

import sys
from itertools import pairwise
from math import cos, pi, sin, tau
from pathlib import Path
from typing import ClassVar

import bpy  # ty: ignore[unresolved-import]
from mathutils import Matrix, Vector  # ty: ignore[unresolved-import]

sys.path.insert(0, str(Path(__file__).parents[2]))
from veloverse.wildlife.fauna import Animal
from veloverse.wildlife.gull_plumage import plumage

# Span, leading edge, trailing edge, height and section depth at the spar.
SECTIONS = [
    (0.012, 0.068, -0.083, 0.238, 0.022),
    (0.061, 0.098, -0.137, 0.254, 0.028),
    (0.115, 0.078, -0.169, 0.255, 0.026),
    (0.18, 0.059, -0.172, 0.267, 0.021),
    (0.221, 0.063, -0.161, 0.276, 0.018),
    (0.274, 0.091, -0.144, 0.293, 0.015),
    (0.325, 0.125, -0.123, 0.309, 0.012),
    (0.368, 0.14, -0.098, 0.317, 0.011),
    (0.397, 0.13, -0.091, 0.315, 0.01),
    (0.438, 0.107, -0.086, 0.306, 0.008),
    (0.49, 0.066, -0.079, 0.289, 0.006),
    (0.526, 0.025, -0.045, 0.274, 0.003),
    (0.547, 0.002, -0.015, 0.266, 0.001),
]
# Centres of shoulder, elbow, carpus and hand. Each control is relative to
# the thorax so the forearm can draw in while the hand rolls onto the flank.
PIVOTS = [(0.0, 0.044, 0.25), (-0.045, 0.207, 0.274), (0.025, 0.368, 0.317), (-0.037, 0.565, 0.26)]
WHITE = "f6f5ed"


class Gull(Animal):
    clips: ClassVar = {"Glide": 96, "Flap": 14, "Settle": 28, "Stand": 120}
    switches_m = (22,)

    def __init__(self):
        super().__init__("Gull")
        self.joints.update(
            body=((0, 0, 0.204), "root"),
            head=((0.118, 0, 0.241), "body"),
            legs=((-0.02, 0, 0.156), "root"),
            toes=((0.002, 0, 0.01), "legs"),
        )
        # Continuous breast, throat, nape and domed crown. The neck extends
        # forward for flight and retracts over the keel on the rail.
        rings = [
            (-0.235, 0, 0.215, 0.009, 0.01),
            (-0.201, 0, 0.214, 0.031, 0.025),
            (-0.157, 0, 0.212, 0.052, 0.043),
            (-0.096, 0, 0.202, 0.066, 0.064),
            (-0.04, 0, 0.198, 0.076, 0.078),
            (0.014, 0, 0.198, 0.082, 0.087),
            (0.064, 0, 0.203, 0.077, 0.086),
            (0.097, 0, 0.213, 0.064, 0.074),
            (0.119, 0, 0.228, 0.057, 0.069),
            (0.135, 0, 0.245, 0.051, 0.058),
            (0.153, 0, 0.257, 0.048, 0.054),
            (0.174, 0, 0.264, 0.049, 0.053),
            (0.194, 0, 0.268, 0.047, 0.049),
            (0.211, 0, 0.269, 0.04, 0.04),
            (0.228, 0, 0.268, 0.028, 0.027),
            (0.239, 0, 0.265, 0.014, 0.015),
        ]
        self.loft(
            ["body"] * 7 + [{"body": 1 - w, "head": w} for w in (0.16, 0.45, 0.81)] + ["head"] * 6,
            "mantle",
            rings,
            24,
        )
        self.loft(
            "head",
            "bill",
            [
                (0.212, 0, 0.264, 0.019, 0.014),
                (0.228, 0, 0.265, 0.017, 0.014),
                (0.246, 0, 0.264, 0.014, 0.012),
                (0.263, 0, 0.262, 0.012, 0.012),
                (0.279, 0, 0.261, 0.01, 0.014),
                (0.29, 0, 0.26, 0.008, 0.012),
                (0.297, 0, 0.255, 0.005, 0.008),
                (0.3, 0, 0.249, 0.001, 0.002),
            ],
            14,
        )
        for s in (-1, 1):
            # Bare orbital skin, pale iris and dark pupil.
            for colour, y, r in [
                ("a95529", 0.0438, 0.009),
                ("e6c776", 0.045, 0.0072),
                ("181817", 0.0461, 0.0048),
            ]:
                self.oval("head", colour, (0.199, s * y, 0.278), (r, 0.0033, r * 0.90), 8)
            self.oval("head", WHITE, (0.2, s * 0.0495, 0.28), (0.0013, 0.0007, 0.0013), 6)
            self.leg(s)
            self.wing(s)
        for i in range(12):
            u = (i - 5.5) / 5.5
            self.feather(
                "tail",
                (-0.128, 0.034 * u, 0.222),
                (-0.299 + 0.022 * u * u, 0.091 * u, 0.226 - 0.009 * u * u),
                0.0145,
                0,
            )

    def leg(self, s):
        y = 0.031 * s
        self.loft(
            "legs",
            "c78272",
            [
                (x, y, z, r, r * 0.87)
                for x, z, r in [
                    (0.002, 0.008, 0.005),
                    (-0.001, 0.018, 0.0055),
                    (-0.022, 0.073, 0.005),
                    (-0.024, 0.082, 0.007),
                    (-0.021, 0.089, 0.006),
                    (-0.009, 0.123, 0.007),
                    (-0.004, 0.15, 0.012),
                ]
            ],
            8,
            axis="z",
        )
        for k in (-1, 0, 1):
            self.loft(
                "toes",
                "d38d79",
                [
                    (0.0, y, 0.008, 0.005, 0.004),
                    (0.027, y + 0.012 * k, 0.004, 0.004, 0.004),
                    (0.061 - 0.011 * abs(k), y + 0.025 * k, 0.003, 0.002, 0.002),
                ],
                6,
            )
        for k in (-1, 1):
            self.patch(
                "toes", "d38d79", [(0, y, 0.007), (0.055, y, 0.003), (0.043, y + 0.022 * k, 0.003)]
            )

    def tile(self, colour, u, v):
        if colour not in self.colors:
            self.colors.append(colour)
        i = self.colors.index(colour)
        return ((i % 4 + 0.04 + 0.92 * u) / 4, (i // 4 + 0.04 + 0.92 * v) / 4)

    def patch(self, bone, colour, pts):
        k = len(self.points)
        self.points.extend(map(Vector, pts))
        self.weights.extend([bone] * len(pts))
        self.faces.append(tuple(range(k, k + len(pts))))
        self.uv.extend([self.tile(colour, 0.5, 0.5)] * len(pts))

    @staticmethod
    def weights_at(s, y):
        for i in range(3):
            a, b = PIVOTS[i][1], PIVOTS[i + 1][1]
            if y <= b:
                t = max(0, (y - a) / (b - a))
                return {f"w{s}_{i}": 1 - t, f"w{s}_{i + 1}": t}
        return f"w{s}_3"

    def wing(self, s):
        for i, (x, y, z) in enumerate(PIVOTS):
            self.joints[f"w{s}_{i}"] = ((x, s * y, z), "body")
        # Rounded leading edge, cambered upper surface, thin trailing edge.
        # Alternate long and short vanes along the secondary margin.
        rows = []
        for a, b in pairwise(SECTIONS):
            rows.append(a)
            if a[0] < 0.368:
                y, x, t, z, h = ((x + y) / 2 for x, y in zip(a, b, strict=True))
                rows.append((y, x, t + 0.006, z, h))
        rows.append(SECTIONS[-1])
        section = [
            (0, 0),
            (0.04, 0.69),
            (0.17, 1),
            (0.36, 0.87),
            (0.57, 0.56),
            (0.8, 0.2),
            (1, 0),
            (0.8, -0.09),
            (0.57, -0.22),
            (0.36, -0.4),
            (0.17, -0.59),
            (0.04, -0.47),
        ]
        root = len(self.points)
        for i, (y, lead, trail, z, h) in enumerate(rows):
            for j, (u, d) in enumerate(section):
                self.points.append(
                    Vector((lead + (trail - lead) * u, s * y, z + d * h - 0.015 * u * u))
                )
                self.weights.append(self.weights_at(s, y))
                if not i:
                    continue
                k = len(self.points) - 1
                b = k + 1 if j < 11 else k - 11
                face = (k - 12, k, b, b - 12)
                self.faces.append(face[::s])
                colour = "coverts" if j < 6 else "lining"
                self.uv.extend(
                    [
                        self.tile(colour, section[n][0], rows[r][0] / 0.62)
                        for n, r in [(j, i - 1), (j, i), ((j + 1) % 12, i), ((j + 1) % 12, i - 1)][
                            ::s
                        ]
                    ]
                )
        for start, sign in ((root, -s), (len(self.points) - 12, s)):
            self.faces.append(tuple(range(start, start + 12))[::sign])
            self.uv.extend([self.tile("coverts", 0.4, 0.35)] * 12)
        for i, (x, y) in enumerate(
            [
                (-0.099, 0.703),
                (-0.139, 0.689),
                (-0.165, 0.661),
                (-0.18, 0.627),
                (-0.185, 0.591),
                (-0.183, 0.551),
                (-0.176, 0.512),
                (-0.161, 0.473),
                (-0.147, 0.433),
                (-0.136, 0.394),
            ]
        ):
            colour = "mirror" if i < 2 else "blacktip" if i < 6 else "grey"
            self.feather(
                colour,
                (0.115 - i * 0.022, 0.357, 0.317 - i * 0.0013),
                (x, y, 0.22 + 0.008 * i),
                0.026,
                s,
            )

    @staticmethod
    def vane_height(x, y, height):
        # Bury the quills inside the actual cambered section. A straight line
        # from carpus to tip would pierce the white lining on the recovery.
        for a, b in pairwise(SECTIONS):
            if a[0] <= y <= b[0]:
                t = (y - a[0]) / (b[0] - a[0])
                _, lead, trail, z, h = (v * (1 - t) + w * t for v, w in zip(a, b, strict=True))
                u = max(0, min(1, (lead - x) / (lead - trail)))
                centre = z - 0.015 * u * u + 0.12 * h * sin(pi * u)
                cover = min(1, max(0, (0.525 - y) / 0.06), max(0, (x - trail + 0.04) / 0.04))
                return centre * cover + height * (1 - cover)
        return height

    def feather(self, colour, start, end, width, s):
        # A convex rachis and two asymmetric vanes, swept out to a rounded point.
        prev = 0.0
        for i, (t, w) in enumerate(
            [
                (0, 0.51),
                (0.23, 0.85),
                (0.39, 0.97),
                (0.58, 1),
                (0.75, 1),
                (0.90, 0.78),
                (0.97, 0.49),
                (1, 0.11),
            ]
        ):
            x, y, z = Vector(start).lerp(Vector(end), t)
            if s:
                x += 0.026 * sin(pi * t)
                z += 0.011 * sin(pi * t)
            for j in range(3):
                a = (j - 1) * width * w
                point = (
                    (x + a, s * (y + 0.34 * a), z - 0.002 * abs(j - 1))
                    if s
                    else (x, y + a, z - 0.0016 * abs(j - 1))
                )
                if s:
                    px, py, pz = point
                    point = (px, py, self.vane_height(px, abs(py), pz))
                self.points.append(Vector(point))
                self.weights.append(self.weights_at(s, y) if s else "body")
                if i and j:
                    k = len(self.points) - 1
                    order = s or 1
                    self.faces.append((k - 4, k - 3, k, k - 1)[::order])
                    self.uv.extend(
                        [
                            self.tile(colour, u / 2, v)
                            for u, v in [(j - 1, prev), (j, prev), (j, t), (j - 1, t)][::order]
                        ]
                    )
            prev = t

    def material(self):
        return plumage(self.colors)

    def pose(self, clip, t):
        # Settle starts at Flap phase zero, spends two beats easing out, and
        # lands exactly on Glide phase zero. Do not wrap this transition.
        rest = clip == "Stand"
        blend = (1 + cos(0.5 * t)) * 0.5 if clip == "Settle" else float(clip == "Flap")
        phase = t * 2 if clip == "Settle" else t
        drift = t if clip == "Glide" else 0
        beat = sin(phase)
        pose = {}

        def set_bone(name, angles, offset=(0, 0, 0), scale=(1, 1, 1)):
            pose[name] = (angles, offset, scale)

        if rest:
            yaw = 0.36 * sin(t + 0.58 * sin(t)) - 0.11 * sin(3 * t)
            set_bone(
                "head",
                (0.035 * sin(3 * t), 0.09 * cos(2 * t), yaw),
                (-0.014, 0, 0.047 + 0.002 * cos(4 * t)),
            )
        else:
            set_bone("legs", (0, 1.42, 0), (0, 0, 0.067))
            set_bone("toes", (0, 1.69, 0))
            set_bone("body", (0, 0.033 * beat * blend, 0.0), (0, 0, -0.012 * beat * blend))
            set_bone("head", (0, -0.027 * beat * blend, 0.068 * sin(drift)), (0.006, 0, -0.016))
        for s in (-1, 1):

            def point(p, side=s):
                return Vector((p[0], side * p[1], p[2]))

            base = point(PIVOTS[0])
            wrist = point(PIVOTS[2])
            roll = s * (0.048 * sin(drift) + 0.67 * beat * blend) + 0.033 * sin(2 * drift)
            upper = Matrix.Rotation(roll, 3, "X")
            recovery = max(0, cos(phase)) ** 2 * blend
            hand = (
                upper
                @ Matrix.Rotation(0.37 * s * recovery, 3, "Z")
                @ Matrix.Rotation(
                    s * (blend * (0.34 * sin(phase - 0.94) - 0.46 * recovery) + 0.041 * sin(drift)),
                    3,
                    "X",
                )
            )
            for i, pivot in enumerate(PIVOTS):
                p = point(pivot)
                name = f"w{s}_{i}"
                if rest:
                    # Leading edges descend the flanks, the secondaries meet
                    # over the mantle, and the long primaries cross the tail.
                    x, y, z, twist, chord = [
                        (0.063, 0.032, 0.24, 0.8, 0.33),
                        (-0.003, 0.063, 0.236, 0.94, 0.63),
                        (-0.116, 0.051, 0.24, 0.78, 0.51),
                        (-0.24, 0.036, 0.235, 0.18, 0.35),
                    ][i]
                    rot = Matrix.Rotation(s * pi / 2, 3, "Z") @ Matrix.Rotation(twist, 3, "Y")
                    set_bone(
                        name,
                        rot.to_euler(),
                        point((x, y, z)) - p,
                        (chord, 0.64, (0.89, 0.89, 0.66, 0.29)[i]),
                    )
                else:
                    pos = base + upper @ (p - base)
                    if i == 3:
                        pos = base + upper @ (wrist - base) + hand @ (p - wrist)
                    set_bone(name, (upper if i < 3 else hand).to_euler(), pos - p)
        return pose

    def animate(self):
        self.rig.animation_data_create()
        for clip, frames in self.clips.items():
            action = bpy.data.actions.new(clip)
            self.rig.animation_data.action = action
            action.use_fake_user = True
            for i in range(frames + 1):
                pose = self.pose(clip, tau * i / frames)
                for bone in self.rig.pose.bones:
                    bone.rotation_mode = "XYZ"
                    rot, loc, scale = pose.get(bone.name, ((0, 0, 0), (0, 0, 0), (1, 1, 1)))
                    bone.rotation_euler = rot
                    bone.location = loc
                    bone.scale = scale
                    for prop in ("rotation_euler", "location", "scale"):
                        bone.keyframe_insert(prop, frame=i + 1)
            self.rig.animation_data.action = None
            for bone in self.rig.pose.bones:
                bone.matrix_basis.identity()
        bpy.context.view_layer.update()


if __name__ == "__main__":
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.object.delete()
    Gull().export()
