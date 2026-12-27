"""Hornless Highland youngster. Run in Blender with -- OUT [--stills]."""

import sys
from math import cos, sin, tau
from pathlib import Path
from typing import ClassVar

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).parents[2]))

from veloverse.wildlife.cow_groom import Calf as CalfBase
from veloverse.wildlife.cow_groom import CoatedCow
from veloverse.wildlife.highland import ramp


class Calf(CalfBase):
    hide_budget = 5900
    clips: ClassVar = {"Look": 120, "Graze": 160, "Walk": 32, "Lie": 120}

    def shape(self, p):
        x, y, z = p
        q = super().shape(p)
        # Compact the barrel behind the shoulder without shortening the neck's reach.
        q.x += 0.094 * ramp((0.44 - x) / 1.25)
        ear = ramp((x - 0.81) / 0.13) * ramp((abs(y) - 0.17) / 0.19) * ramp((z - 1.06) / 0.12)
        q.y *= 1 + 0.18 * ear + 0.082 * ramp((x - 0.85) / 0.19)
        q.z += 0.032 * ear
        return q

    def groom(self):
        # Collect the long-coat guides before thinning; retain extra head detail.
        self.guides = []
        self.rear_guides = []
        super().groom()
        self.guides.sort(key=lambda g: self.rng.random() * (0.68 if g[-1] == "head" else 1))
        self.guides = [g for g in self.guides if not self.crosswise(g[0][0], g[1])]
        self.guides = self.guides[: 1680 - len(self.rear_guides)]
        # Stagger rings around each cannon, sampling the knee and hock on the
        # actual hide. Blend the upper roots into the thigh as the leg folds.
        rand = self.rng.uniform
        for x, y in self.feet.values():
            for row in range(10):
                for i in range(9):
                    a = tau * (i + row * 0.46 + rand(-0.24, 0.24)) / 9
                    d = Vector((cos(a), sin(a), 0))
                    z = 0.146 + row * 0.051 + rand(-0.017, 0.017)
                    bend = ramp((z - 0.29) / 0.15)
                    centre = Vector((x - 0.028 + (0.022 if x > 0 else -0.03) * bend, y, z))
                    p = self.tree.ray_cast(centre + 0.15 * d, -d, 0.20)[0]
                    if p is not None and (p - centre).length < 0.142:
                        self.drop(
                            p,
                            d,
                            rand(0.085, 0.14),
                            rand(0.047, 0.069),
                            rand(-0.02, 0.02),
                            self.rng.choice([1, 4, 6, 7]),
                        )
        first = len(self.strips) + len(self.guides)
        for centres, across, normal, width, tile, bone in self.guides + self.rear_guides:
            root = centres[0]
            leg = root.z < 0.55 and abs(root.x) > 0.32
            puff = Vector(normal).normalized() * (0.010 if leg else 0.017)
            length = 0.78 if leg else 0.62
            if bone == "tail":
                length = 1
            elif len(self.strips) >= first:
                length = 0.86
            lock = [root.lerp(c, length) + puff * sin(i * 0.93) for i, c in enumerate(centres)]
            if bone == "head" and across == (0, 1, 0):
                # Stay over the crown. Only crop the fringe below the brow.
                lock = [*centres[:3], centres[2].lerp(centres[3], 0.46)]
            else:
                lock = [lock[0], lock[1].lerp(lock[2], 0.5), lock[3]]
            CoatedCow.card(self, lock, across, normal, width * (1.06 if leg else 1.15), tile, bone)
        self.rear_strips = {start for start, _ in self.strips[first:]}

    def rear(self):
        guides, self.guides = self.guides, self.rear_guides
        super().rear()
        self.guides = guides

    def card(self, centres, across, normal, width, tile, bone=None):
        if bone not in self.feet:
            self.guides.append((centres, across, normal, width, tile, bone))

    def pose(self, clip, t):
        pose = super().pose({"Lie": "Chew", "Look": "Idle"}.get(clip, clip), t)
        if clip == "Look":
            turn = sin(t + 0.53 * sin(2 * t))
            pose["neck"] = ((0, -0.07 + 0.063 * cos(2 * t), 0.16 * turn), (0, 0, 0))
            pose["head"] = ((0.078 * sin(2 * t), 0.05 + 0.07 * sin(3 * t), 0.31 * turn), (0, 0, 0))
        if clip == "Lie":
            pose["body"] = ((0, 0, 0), (0, 0, -0.257 + 0.002 * sin(t)))
            for foot, (x, y) in self.feet.items():
                # Fore cannons turn back beneath the brisket, hocks forward.
                if x > 0:
                    pose[foot] = ((0, 1.47, 0), (-0.19, 0.012 if y > 0 else -0.012, 0.075))
                else:
                    pose[foot] = ((0, -1.37, 0), (0.121, 0.024 if y > 0 else -0.024, 0.051))
        if clip == "Walk":
            for foot in self.feet:
                rot, (x, y, z) = pose[foot]
                pose[foot] = (rot, (x, y, 0.7 * z))
        return pose


if __name__ == "__main__":
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.object.delete()
    Calf().export()
