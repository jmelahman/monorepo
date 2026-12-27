"""Hill cattle. Layer tapered locks over a dense undercoat, including a heavy forelock."""

from math import cos, sin
from typing import ClassVar

from veloverse.wildlife.fauna import Grazer


class Cattle(Grazer):
    clips: ClassVar = {"Graze": 160, "Look": 148, "Chew": 120, "Walk": 40}

    def pose(self, clip, t):
        pose = super().pose(clip, t)
        # The shorter, less upright neck needs a little extra reach into the turf.
        (roll, pitch, yaw), loc = pose["neck"]
        pose["neck"] = ((roll, pitch * (0.91136 if clip in ("Graze", "Look") else 1.024), yaw), loc)
        pose["jaw"] = ((0, 0.0357 * (1 + sin(6 * t)), 0), (0, 0.0072 * cos(6 * t), 0))
        if clip == "Chew":
            pose["body"] = ((0, 0, 0), (0, 0, -0.249 + 0.004 * sin(t)))
            pose["tail"] = ((0.96, 0, 0), (0, 0, 0))
            for i in range(4):
                side = 1 if i in (0, 3) else -1
                pose[f"foot{i}"] = ((0, -1.37, 0), (0.128, side * 0.032, 0.0741))
        return pose
