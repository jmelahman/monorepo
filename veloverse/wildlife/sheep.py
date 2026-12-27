"""Hill sheep. Fused brisket and haunches with a short, crimped fleece."""

from math import cos, sin, tau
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

    def shape(self, p):
        x, y, z = p
        head = ramp((x - 0.72) / 0.24)
        nose = ramp((x - 1.165) / 0.24)
        # Pinch the nasal plane, tilt the ears out, lift the poll above the shoulder.
        return Vector(
            (
                0.565 * x - 0.061 * nose,
                y * (0.589 - 0.086 * head - 0.195 * nose),
                0.523 * z
                + 0.051 * ramp(z / 0.56)
                + 0.092 * head
                - 0.035 * nose
                - 0.115 * head * max(0, abs(y) - 0.15),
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
            if p is None or p.z < 0.433:
                continue
            self.tuft(p, n)
        for side in (-1, 1):
            for _ in range(106):
                y = rand(-0.305, 0.305)
                z = rand(0.516, 1.24)
                p, n, _, _ = self.tree.ray_cast((side * 1.51, y, z), (-side, 0, 0), 1.05)
                if p is not None and p.x < 0.98:
                    self.tuft(p, n)

    def tuft(self, p, n):
        rand = self.rng.uniform
        across = n.cross(Vector((rand(-0.3, 0.3), rand(-0.14, 0.14), -1)))
        if across.length < 0.23:
            across = Vector((1, 0, 0))
        across.normalize()
        sweep = across.cross(n)
        size = rand(0.067, 0.119)
        self.card(
            [
                p + n * h + sweep * size * t
                for h, t in ((-0.022, -0.23), (0.024, 0.1), (0.041, 0.48), (0.013, 0.9))
            ],
            across,
            n,
            rand(0.105, 0.175),
            self.rng.randrange(8),
        )

    def pose(self, clip, t):
        pose = super().pose(clip, t)
        if clip in ("Look", "Graze"):
            (r, p, y), _ = pose["neck"]
            pose["neck"] = ((r, p * 1.18, y), (0, 0, 0.022 * ramp(p / 1.3)))
        return pose
