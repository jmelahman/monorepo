"""Hill cattle. Layer tapered locks over a dense undercoat, including a heavy forelock."""

from math import cos, sin
from typing import ClassVar

from veloverse.wildlife.fauna import Grazer, black, cream


class Cattle(Grazer):
    clips: ClassVar = {"Graze": 160, "Look": 148, "Chew": 120}

    def __init__(self, calf):
        super().__init__("Calf" if calf else "Cow", 0.92 if calf else 1.51)
        self.shots = (
            [("Chew", 12, 0.99, -0.61, 0, -2.37)] if calf else [("Look", 67, -0.64, 0.41, 0, -0.74)]
        )
        self.joints.update(
            body=((0, 0, 0.6), "root"),
            neck=((0.32, 0, 0.61), "body"),
            head=((0.64, 0, 0.84), "neck"),
            jaw=((0.74, 0, 0.73), "head"),
            tail=((-0.565, 0, 0.804), "body"),
        )
        coat = "cb8244" if calf else "914420"
        locks = [coat, "a45729", "9e5224", "ad5c29"] if not calf else [coat, "e4ae67", "d8964a"]
        self.legs(0.391, 0.144, 0.60, coat)
        for p in self.points:
            if p.z < 0.51 * self.scale:
                p.x = (0.391 * self.scale if p.x > 0 else -0.391 * self.scale) * (
                    -0.31
                ) + p.x * 1.31
                p.y = (0.144 * self.scale if p.y > 0 else -0.144 * self.scale) * (
                    -0.44
                ) + p.y * 1.44
        self.loft(
            "body",
            coat,
            [
                (-0.63, 0, 0.57, 0.11, 0.19),
                (-0.566, 0, 0.56, 0.23, 0.294),
                (-0.421, 0, 0.567, 0.25, 0.335),
                (-0.28, 0, 0.556, 0.264, 0.32),
                (-0.058, 0, 0.539, 0.283, 0.325),
                (0.165, 0, 0.567, 0.28, 0.318),
                (0.325, 0, 0.59, 0.261, 0.351),
                (0.443, 0, 0.546, 0.23, 0.294),
                (0.547, 0, 0.571, 0.137, 0.206),
            ],
            40,
            0.041,
        )
        self.loft(
            "tail",
            coat,
            [
                (-0.662, 0, 0.137, 0.026, 0.027),
                (-0.65, 0, 0.32, 0.022, 0.02),
                (-0.634, 0, 0.6, 0.022, 0.022),
                (-0.565, 0, 0.804, 0.038, 0.033),
            ],
            axis="z",
        )
        self.oval("tail", "623621", (-0.662, 0, 0.164), (0.034, 0.034, 0.101), 16, 0.14)
        self.loft(
            "neck",
            coat,
            [
                (0.25, 0, 0.63, 0.22, 0.27),
                (0.421, 0, 0.647, 0.233, 0.266),
                (0.58, 0, 0.74, 0.185, 0.21),
                (0.699, 0, 0.81, 0.121, 0.15),
            ],
            32,
            0.09,
        )
        self.loft(
            "head",
            coat,
            [
                (0.53, 0, 0.84, 0.09, 0.122),
                (0.639, 0, 0.815, 0.161, 0.174),
                (0.741, 0, 0.80, 0.147, 0.142),
                (0.818, 0, 0.749, 0.103, 0.115),
                (0.878, 0, 0.713, 0.082, 0.068),
            ],
            28,
            0.048,
        )
        self.oval("jaw", "784324", (0.816, 0, 0.659), (0.101, 0.087, 0.042))
        self.oval("head", "d8aa84", (0.87, 0, 0.704), (0.069, 0.099, 0.066), 22)
        self.oval("head", "66473d", (0.916, 0, 0.708), (0.035, 0.089, 0.043), 20)
        for s in (-1, 1):
            self.oval("head", black, (0.942, s * 0.046, 0.715), (0.012, 0.019, 0.012))
            self.eye(0.763, s * 0.127, 0.818, s)
            self.oval("head", coat, (0.623, s * 0.186, 0.822), (0.063, 0.101, 0.052), 16, 0.14)
            if not calf:
                horn = [
                    (0.644, 0.115, 0.906, 0.052, 0.047),
                    (0.629, 0.202, 0.924, 0.042, 0.039),
                    (0.638, 0.311, 0.946, 0.032, 0.032),
                    (0.704, 0.423, 1.019, 0.021, 0.021),
                    (0.738, 0.464, 1.106, 0.003, 0.003),
                ]
                self.loft(
                    "head", cream, [(x, y * s, z, w, h) for x, y, z, w, h in horn[::s]], axis="y"
                )
            for _ in range(96):
                x = self.rng.uniform(-0.56, 0.445)
                margin = 1 - 0.215 * (abs(x + 0.06) / 0.54) ** 4
                y = s * margin
                z = self.rng.uniform(0.225, 0.527)
                lean = self.rng.uniform(-0.074, 0.03)
                top = self.rng.uniform(0.635, 0.742)
                self.loft(
                    "body",
                    self.rng.choice(locks),
                    [
                        (x + lean, y * 0.248, z, 0.003, 0.003),
                        (x + lean * 0.54, y * 0.279, z + 0.089, 0.023, 0.016),
                        (x, y * 0.271, (z + top) * 0.5, 0.029, 0.021),
                        (x + 0.024, y * 0.197, top, 0.026, 0.016),
                        (x + 0.03, y * 0.083, 0.785, 0.021, 0.024),
                    ],
                    6,
                    axis="z",
                )
        for _ in range(30):
            y = self.rng.uniform(-0.135, 0.135)
            crown = self.rng.uniform(0.953, 1.018) - y * y * 2
            self.loft(
                "head",
                self.rng.choice(locks),
                [
                    (0.817, y * 0.91, self.rng.uniform(0.73, 0.841), 0.002, 0.003),
                    (0.79, y, 0.882, 0.022, 0.024),
                    (0.72, y * 0.84, crown, 0.032, 0.028),
                    (0.639, y * 0.64, 0.932, 0.033, 0.025),
                ],
                7,
                axis="z",
            )

    def pose(self, clip, t):
        pose = super().pose(clip, t)
        if clip in ("Graze", "Look"):
            (roll, pitch, yaw), loc = pose["neck"]
            pose["neck"] = ((roll, pitch * 0.89, yaw), loc)
        pose["jaw"] = ((0, 0.07 * (1 + sin(6 * t)), 0), (0, 0.009 * cos(6 * t), 0))
        if clip == "Chew":
            pose["tail"] = ((0.77, 0, 0), (0, 0, 0))
            pose["body"] = ((0, 0, 0), (0, 0, -0.202 + 0.003 * sin(t)))
            for i in range(4):
                side = 1 if i in (0, 3) else -1
                pose[f"foot{i}"] = ((0, -1.37, 0), (0.08, side * 0.021, 0.049))
        return pose
