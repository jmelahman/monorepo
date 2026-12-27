"""Hill sheep. Fused brisket and haunches with a short, crimped fleece."""

from math import cos, exp, sin, tau
from typing import ClassVar

from mathutils import Vector  # ty: ignore[unresolved-import]
from veloverse.wildlife.cow_groom import CoatedCow
from veloverse.wildlife.highland import ramp


class Sheep(CoatedCow):
    clips: ClassVar = {"Graze": 144, "Look": 120, "Step": 60}
    switches_m = (15, 35)
    hide_budget = 7200

    def __init__(self, lamb, dark):
        self.lamb = lamb
        self.species = ("Lamb" if lamb else "Ewe") + ("Peat" if dark else "Chalk")
        self.stride_m = 0.33 if lamb else 0.51
        super().__init__()

    def barrel(self):
        self.mass(
            [
                (x, 0, (top + bottom) / 2, w, (top - bottom) / 2)
                for x, w, top, bottom in [
                    (-0.996, 0.075, 1.07, 0.836),
                    (-0.927, 0.29, 1.24, 0.627),
                    (-0.756, 0.354, 1.306, 0.548),
                    (-0.52, 0.366, 1.285, 0.494),
                    (-0.19, 0.399, 1.271, 0.442),
                    (0.112, 0.408, 1.282, 0.435),
                    (0.39, 0.353, 1.304, 0.462),
                    (0.566, 0.313, 1.28, 0.504),
                    (0.697, 0.269, 1.24, 0.525),
                    (0.789, 0.176, 1.187, 0.652),
                    (0.82, 0.123, 1.106, 0.754),
                ]
            ]
        )
        self.mass(
            [
                (0.43, 0, 0.927, 0.295, 0.328),
                (0.64, 0, 0.971, 0.288, 0.305),
                (0.765, 0, 1, 0.232, 0.262),
                (0.89, 0, 1.079, 0.206, 0.245),
                (1.023, 0, 1.138, 0.164, 0.183),
            ]
        )

    def horns(self):
        pass

    def tail(self):
        self.loft(
            "tail",
            "tail",
            [
                (-0.99, 0, 0.735, 0.042, 0.044),
                (-0.984, 0, 0.868, 0.079, 0.092),
                (-0.952, 0, 1.045, 0.083, 0.102),
                (-0.826, 0, 1.176, 0.057, 0.06),
            ],
            12,
            axis="z",
        )

    def skull(self):
        # Wide temples, a convex bridge and a substantial pad just behind the nose.
        self.mass(
            [
                (0.882, 0, 1.153, 0.104, 0.093),
                (0.953, 0, 1.174, 0.15, 0.136),
                (1.028, 0, 1.171, 0.166, 0.166),
                (1.086, 0, 1.155, 0.167, 0.179),
                (1.143, 0, 1.13, 0.159, 0.169),
                (1.193, 0, 1.106, 0.142, 0.151),
                (1.263, 0, 1.05, 0.127, 0.125),
                (1.317, 0, 1.007, 0.117, 0.102),
                (1.36, 0, 0.982, 0.109, 0.084),
                (1.392, 0, 0.963, 0.088, 0.057),
            ]
        )
        for side in (-1, 1):
            self.mass(
                [
                    (1.004, 0.085 * side, 1.097, 0.046, 0.076),
                    (1.084, 0.089 * side, 1.066, 0.072, 0.104),
                    (1.151, 0.084 * side, 1.051, 0.068, 0.093),
                    (1.254, 0.062 * side, 0.994, 0.047, 0.077),
                    (1.34, 0.048 * side, 0.964, 0.047, 0.041),
                ]
            )
            self.mass(
                [
                    (1.045, 0.112 * side, 1.204, 0.033, 0.023),
                    (1.104, 0.142 * side, 1.219, 0.044, 0.039),
                    (1.155, 0.135 * side, 1.215, 0.046, 0.028),
                    (1.19, 0.099 * side, 1.196, 0.042, 0.023),
                ]
            )

    def shape(self, p):
        x, y, z = p
        head = ramp((x - 0.72) / 0.24)
        nose = ramp((x - 1.16) / 0.235)
        ear = head * ramp((abs(y) - 0.178) / 0.175)
        # Swept-back hock, straight cannon, offset knee and fetlock.
        hock = exp(-(((z - 0.446) / 0.122) ** 2)) * ramp((-x - 0.34) / 0.27)
        knee = exp(-(((z - 0.394) / 0.071) ** 2)) * ramp((x - 0.32) / 0.18)
        pastern = exp(-(((z - 0.156) / 0.047) ** 2))
        adult = Vector(
            (
                0.572 * x - 0.042 * nose - 0.047 * hock + 0.013 * knee + 0.028 * ear,
                y
                * (
                    0.572
                    - 0.058 * head
                    - 0.091 * nose
                    + 0.044 * ear
                    + 0.05 * (knee + hock + pastern)
                ),
                0.509 * z
                + 0.076 * ramp(z / 0.56)
                + 0.078 * head
                - 0.014 * nose
                + ear * (0.009 + 0.019 * sin(y * 19)),
            )
        )

        if not self.lamb:
            return adult
        # A smaller, shorter body on disproportionately long legs. Retain the
        # wide-set eyes and big ears, and shorten the bridge below the orbits.
        return Vector(
            (
                adult.x * 0.59 - 0.012 * nose + 0.016 * head,
                adult.y * (0.535 + 0.19 * head + 0.085 * ramp((0.68 - z) / 0.27)),
                adult.z * 0.545 + 0.073 * ramp(z / 0.53) + 0.12 * head * (z - 1.12),
            )
        )

    def groom(self):
        rand = self.rng.uniform
        # From a spiral around the ribs, project each curl onto the actual fleece.
        for i in range(1070):
            x = rand(-0.978, 0.974)
            a = tau * i * 0.618034
            d = Vector((0, sin(a), cos(a)))
            centre = Vector((x, 0, 0.867 + 0.221 * ramp((x - 0.58) / 0.37)))
            p, n, _, _ = self.tree.ray_cast(centre + d * 0.67, -d, 0.665)
            if p is None or p.z < 0.429 or (abs(p.x) > 0.36 and p.z < 0.552):
                continue
            self.tuft(p, n)
        for side in (-1, 1):
            for _ in range(106):
                y = rand(-0.305, 0.305)
                z = rand(0.516, 1.24)
                p, n, _, _ = self.tree.ray_cast((side * 1.51, y, z), (-side, 0, 0), 1.05)
                if p is not None and p.x < 0.98 and p.z > 0.56:
                    self.tuft(p, n)

    def tuft(self, p, n):
        rand = self.rng.uniform
        across = n.cross(Vector((rand(-0.3, 0.3), rand(-0.14, 0.14), -1)))
        if across.length < 0.23:
            across = Vector((1, 0, 0))
        across.normalize()
        sweep = across.cross(n)
        size = rand(0.056, 0.098)
        if self.lamb:
            size *= 0.76
        self.card(
            [
                p + n * h + sweep * size * t
                for h, t in ((-0.022, -0.23), (0.015, 0.1), (0.028, 0.48), (0.007, 0.90))
            ],
            across,
            n,
            rand(0.091, 0.143),
            self.rng.randrange(8),
        )

    def pose(self, clip, t):
        pose = super().pose(clip, t)
        if clip in ("Look", "Graze"):
            (r, p, y), _ = pose["neck"]
            pose["neck"] = ((r, p * 1.18, y), (0, 0, 0.028 * ramp(p / 1.3)))
        if self.lamb:
            if clip in ("Look", "Graze"):
                (r, p, y), _ = pose["neck"]
                pose["neck"] = ((r, p * 1.04, y), (0, 0, -0.003 * ramp(p / 1.53)))
            if clip == "Step":
                for i in range(4):
                    angle, (dx, dy, dz) = pose[f"foot{i}"]
                    pose[f"foot{i}"] = (angle, (dx, dy, dz * 0.63))
        return pose
