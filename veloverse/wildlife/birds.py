"""Harbour and woodland birds, shared eight-joint gliding and perching rig."""

from math import cos, sin
from typing import ClassVar

from veloverse.wildlife.fauna import Animal, black, cream


class Bird(Animal):
    clips: ClassVar = {"Glide": 96, "Bank": 96, "Flap": 16, "Stand": 120}

    def __init__(self, crow):
        super().__init__("Crow" if crow else "Gull", 0.8 if crow else 1)
        self.shots = [
            ("Stand", 32, 0.59 if crow else -0.59, 0, 1.28, -2.5 if crow else -0.42),
            (
                "Flap" if crow else "Bank",
                4 if crow else 22,
                0.84 if crow else -0.83,
                0,
                2.46,
                -1.26 if crow else -1.98,
            ),
        ]
        white = "262634" if crow else "faf9f3"
        grey = "303044" if crow else "97a5b5"
        tips = "171721" if crow else "282832"
        gold = "28252a" if crow else "f6af2a"
        self.joints.update(
            body=((0, 0, 0.215), "root"),
            head=((0.123, 0, 0.264), "body"),
            legs=((0, 0, 0.15), "body"),
        )
        self.loft(
            "body",
            white,
            [
                (-0.24, 0, 0.235, 0.02, 0.02),
                (-0.136, 0, 0.217, 0.058, 0.051),
                (-0.03, 0, 0.203, 0.078, 0.09),
                (0.058, 0, 0.197, 0.082, 0.098),
                (0.12, 0, 0.207, 0.067, 0.075),
                (0.15, 0, 0.26, 0.052, 0.06),
                (0.18, 0, 0.29, 0.033, 0.03),
            ],
            24,
        )
        self.oval("head", white, (0.156, 0, 0.29), (0.079, 0.059, 0.067), 24)
        self.loft(
            "head",
            gold,
            [
                (0.196, 0, 0.293, 0.025, 0.022),
                (0.23, 0, 0.288, 0.019, 0.019),
                (0.274, 0, 0.282, 0.012, 0.014),
                (0.291, 0, 0.272, 0.004, 0.006),
            ],
        )
        if not crow:
            self.oval("head", "cc4421", (0.268, 0, 0.273), (0.009, 0.013, 0.007))
        self.loft(
            "body",
            white,
            [
                (-0.323, 0, 0.237, 0.091, 0.006),
                (-0.291, 0, 0.234, 0.096, 0.011),
                (-0.104, 0, 0.227, 0.05, 0.026),
            ],
        )
        self.oval("body", grey, (-0.045, 0, 0.253), (0.164, 0.077, 0.044), 20)
        for s in (-1, 1):
            self.oval("head", black, (0.186, 0.052 * s, 0.305), (0.011, 0.008, 0.011))
            self.oval("head", cream, (0.19, 0.059 * s, 0.309), (0.002, 0.001, 0.002), 8)
            y = 0.031 * s
            self.loft(
                "legs",
                gold,
                [
                    (0.002, y, 0.01, 0.005, 0.005),
                    (-0.017, y, 0.067, 0.008, 0.008),
                    (0.01, y, 0.153, 0.01, 0.01),
                ],
                10,
                axis="z",
            )
            for toe in (-1, 0, 1):
                self.loft(
                    "legs",
                    gold,
                    [
                        (-0.012, y, 0.006, 0.006, 0.006),
                        (0.018, y + 0.007 * toe, 0.006, 0.008, 0.006),
                        (0.052, y + 0.018 * toe, 0.003, 0.002, 0.003),
                    ],
                    8,
                )
            arm, hand = f"arm{s}", f"tip{s}"
            self.joints[arm] = ((0.03, s * 0.057, 0.249), "body")
            self.joints[hand] = ((0.045, s * 0.365, 0.29), arm)

            def wing(bones, color, sections, side=s):
                # Loft in increasing Y on both sides, including the feather fan.
                rows = [(x, side * y, z, h, w) for x, y, z, w, h in sections]
                if side < 0:
                    rows.reverse()
                    if isinstance(bones, list):
                        bones = bones[::-1]
                self.loft(bones, color, rows, 12, axis="y")

            wing(
                [arm, arm, arm, arm, hand, hand],
                grey,
                [
                    (0, 0.028, 0.25, 0.082, 0.036),
                    (-0.015, 0.156, 0.27, 0.101, 0.026),
                    (-0.026, 0.24, 0.277, 0.102, 0.021),
                    (0.019, 0.35, 0.29, 0.085, 0.015),
                    (0.032, 0.39, 0.289, 0.078, 0.012),
                    (-0.008, 0.516, 0.264, 0.054, 0.007),
                ],
            )
            for i in range(9):
                x = 0.09 - 0.017 * i
                length = 0.697 - 0.019 * i
                end = x - 0.185 + 0.008 * i
                wing(
                    hand,
                    tips if i < 5 else grey,
                    [
                        (x, 0.39, 0.29, 0.015, 0.008),
                        (x - 0.034, 0.49, 0.269, 0.023, 0.008),
                        (end + 0.025, length - 0.034, 0.227, 0.024, 0.005),
                        (end, length, 0.215, 0.002, 0.001),
                    ],
                )
                if i < 3 and not crow:
                    wing(
                        hand,
                        white,
                        [
                            (end + 0.018, length - 0.025, 0.224, 0.014, 0.005),
                            (end, length, 0.215, 0.002, 0.002),
                        ],
                    )

    def pose(self, clip, t):
        stand = clip == "Stand"
        bank = 0.45 * sin(t) if clip == "Bank" else 0.035 * sin(t)
        flap = 0.65 * sin(t) if clip == "Flap" else 0.05 * cos(t)
        pose = {
            "head": (
                (
                    -0.65 * bank,
                    0.06 * sin(2 * t),
                    0.48 * sin(t + 0.36 * sin(t)) if stand else 0.06 * sin(t),
                ),
                (0, 0, 0),
            )
        }
        if not stand:
            pose.update(
                body=((bank, 0.07 + 0.043 * cos(t), 0), (0, 0, 0)),
                legs=((0, 1.39, 0), (0, 0, 0.043)),
            )
        for s in (-1, 1):
            pose[f"arm{s}"] = (
                (-0.145 * s, 0.74, 1.50 * s) if stand else (s * flap, 0, 0),
                (0, 0, 0),
            )
            bend = 0.46 * sin(t - 0.99) if clip == "Flap" else 0.08 * cos(t - 0.5)
            pose[f"tip{s}"] = ((0, 0, 0.13 * s) if stand else (s * bend, 0, 0), (0, 0, 0))
        return pose
