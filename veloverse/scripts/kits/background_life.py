"""Bake low-poly bystanders from the player rider's two-bone IK and kit palettes."""

import json
import sys
from math import cos, sin, tau
from pathlib import Path

import bmesh
import bpy
import numpy as np
from kit_pbr import ArchKit, make_pbr_material
from mathutils import Vector as V

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "rider"))
import build_rider as player  # noqa: E402

BODY = json.loads((ROOT / "rider/stats.json").read_text())["body"]
AXLES = json.loads((ROOT / "bike/stats.json").read_text())["pivots"]
UP = V((0, 0, 1))
FWD = V((1, 0, 0))


class BackgroundRig(player.Rider):
    """Only the limb chains are needed for a single static pose; no MPFB install."""

    def __init__(self, hip, shoulder, frame, stride):
        bpy.ops.object.armature_add(enter_editmode=True)
        self.rig = bpy.context.object
        bones = self.rig.data.edit_bones
        bones.remove(bones[0])
        self.empties = []
        for s, side in player.SIDES:
            for root, names, lengths in (
                (
                    hip + V((0, 0.099 * side, 0)),
                    ("thigh", "calf", "foot"),
                    (BODY["thigh_m"], BODY["calf_m"], 0.12),
                ),
                (
                    shoulder + V((0, 0.175 * side, 0)),
                    ("upperarm", "lowerarm", "hand"),
                    (0.318, 0.29, 0.1),
                ),
            ):
                parent = None
                for name, length in zip(names, lengths, strict=True):
                    bone = bones.new(f"{name}_{s}")
                    bone.head = root
                    bend = 0.16 if name in ("thigh", "lowerarm") else -0.16
                    bone.tail = root + (FWD * bend - UP).normalized() * length
                    bone.align_roll(FWD)
                    if parent:
                        bone.parent = parent
                        bone.use_connect = True
                    root = bone.tail.copy()
                    parent = bone
        bpy.ops.object.mode_set(mode="OBJECT")
        self.setup_constraints()
        for s, side in player.SIDES:
            if frame is not None:
                ankle = V(player.pedal_axle(frame, side)) + player.rot_y(
                    player.sole_pitch(frame, side)
                ).to_3x3() @ V((-0.085, 0, 0.096))
                wrist = V(BODY["palm_points"][s]) + V((-0.047, 0, 0.032))
            else:
                ankle = V((side * stride, side * 0.105, 0.083))
                wrist = shoulder + V((-side * stride, side * 0.218, -0.54))
            for key, end, offset in (
                ("leg", ankle, FWD),
                ("arm", wrist, V((-0.8, 0.18 * side, -0.5))),
            ):
                target, pole, _ = self.targets[key, s]
                target.location = end
                pole.location = end + offset
        self.calibrate_poles({"pole": {}})

    def pose(self, frame, P):
        for key, angle in P["pole"].items():
            self.targets[key][2].pole_angle = angle
        bpy.context.view_layer.update()


def oval(k, mat, center, radii, detail=1):
    bm = bmesh.new()
    bmesh.ops.create_icosphere(bm, subdivisions=detail, radius=1)
    for f in bm.faces:
        pts = [
            tuple(center + V(tuple(a * b for a, b in zip(v.co, radii, strict=True))))
            for v in f.verts
        ]
        k.tri(mat, *pts)
    bm.free()


def bicycle(k, frame):
    rear, front = (V(AXLES[name]["location_m"]) for name in ("WheelRear", "WheelFront"))
    bb = UP * player.BB_Z
    seat = V((-0.24, 0, 0.89))
    head = V((0.43, 0, 0.8))
    for hub in (front, rear):
        for i in range(32):
            a = tau * i / 32
            b = a + tau / 32
            p = hub + 0.32 * (cos(a) * FWD + sin(a) * UP)
            q = hub + 0.32 * (cos(b) * FWD + sin(b) * UP)
            k.cyl("rubber", p, q, 0.019, seg=6, cap=False)
            if i % 2 == 0:
                k.cyl("steel", hub, p, 0.0019, seg=3, cap=False)
    for start, end in (
        (rear, bb),
        (bb, seat),
        (seat, rear),
        (seat - UP * 0.105, head),
        (head, front),
        (head.lerp(front, 0.19), bb),
    ):
        k.cyl("accent", start, end, 0.019, seg=7)
    oval(k, "rubber", seat, (0.145, 0.085, 0.037), 2)
    k.cyl("rubber", head, V((0.47, 0, 0.91)), 0.019)
    k.cyl("rubber", (0.47, -0.2, 0.91), (0.47, 0.2, 0.91), 0.016)
    for s, side in player.SIDES:
        k.cyl("rubber", (0.47, 0.2 * side, 0.91), BODY["palm_points"][s], 0.019)
        axle = V(player.pedal_axle(frame, side))
        k.cyl("steel", bb, axle, 0.015)
        k.box("rubber", tuple(axle), (0.09, 0.09, 0.024))


def person(kit, frame, stride=0):
    riding = frame is not None
    k = ArchKit(("cyclist_" if riding else "walker_") + kit)
    hip = V((BODY["hip_joint_x"], 0, 0.98)) if riding else V((0, 0, 0.97))
    shoulder = hip + (V((0.47, 0, 0.222)) if riding else V((0.035, 0, 0.51)))
    rig = BackgroundRig(hip, shoulder, frame, stride)
    if riding:
        bicycle(k, frame)
    neck = shoulder + V((0.092 if riding else 0.015, 0, 0.087))
    head = neck + UP * 0.12 + FWD * (0.065 if riding else 0.02)
    k.cyl("skin", shoulder, head, 0.066, 0.055, seg=8)
    oval(k, "skin", head, (0.102, 0.085, 0.127), 2)
    oval(k, "skin", head + FWD * 0.096, (0.022, 0.021, 0.028))
    oval(
        k,
        "white" if riding else "hair",
        head + UP * 0.072 - FWD * 0.014,
        (0.144 if riding else 0.11, 0.104, 0.084),
        2,
    )
    if riding:
        oval(k, "rubber", head + UP * 0.024 + FWD * 0.063, (0.055, 0.093, 0.035), 2)
        for y in (-0.05, 0, 0.05):
            oval(k, "rubber", head + V((0.016, y, 0.14 - abs(y) * 0.4)), (0.079, 0.014, 0.014))
    else:
        oval(k, "hair", head - FWD * 0.067, (0.063, 0.088, 0.111), 2)
        oval(k, "rubber", head + V((0.065, 0, 0.018)), (0.046, 0.09, 0.026), 2)
        if stride > 0:
            oval(k, "accent", shoulder - V((0.175, 0, 0.14)), (0.113, 0.163, 0.222), 2)
            for sign in (-1, 1):
                y = sign * 0.115
                k.cyl(
                    "rubber", shoulder + V((-0.19, y, 0.01)), shoulder + V((0.023, y, 0.108)), 0.026
                )
                k.cyl(
                    "rubber",
                    shoulder + V((0.023, y, 0.108)),
                    shoulder + V((0.122, y, -0.168)),
                    0.025,
                )
        if stride < 0:
            oval(k, "accent", head + UP * 0.087, (0.12, 0.102, 0.08), 2)
            oval(k, "accent", head + UP * 0.08 + FWD * 0.076, (0.121, 0.093, 0.021))
    oval(k, "rubber", hip, (0.132, 0.18, 0.127), 2)
    spine = shoulder - hip
    k.cyl("jersey", hip, shoulder, 0.136, 0.167, seg=10)
    k.cyl("accent", hip + spine * 0.72, hip + spine * 0.79, 0.162, 0.164, seg=10)
    oval(k, "jersey", shoulder, (0.168, 0.209, 0.129), 2)
    for s, _side in player.SIDES:
        top, elbow = rig.bone_pts("upperarm_" + s)
        _, wrist = rig.bone_pts("lowerarm_" + s)
        thigh, knee = rig.bone_pts("thigh_" + s)
        _, ankle = rig.bone_pts("calf_" + s)
        cuff = top.lerp(elbow, 0.57)
        oval(k, "jersey", top, (0.085, 0.073, 0.08), 2)
        k.cyl("jersey", top, cuff, 0.07, 0.053, seg=8)
        k.cyl("accent", cuff, cuff.lerp(elbow, 0.2), 0.054, 0.052, seg=8)
        k.cyl("skin", cuff, elbow, 0.049, 0.04, seg=7)
        k.cyl("skin", elbow, wrist, 0.046, 0.029, seg=7)
        oval(k, "skin", elbow, (0.047,) * 3)
        oval(
            k,
            "skin",
            wrist + (V((0.036, 0, -0.024)) if riding else -UP * 0.042),
            (0.052, 0.039, 0.067),
            2,
        )
        hem = thigh.lerp(knee, 0.69)
        k.cyl("rubber", thigh, hem, 0.096, 0.078, seg=8)
        leg = "skin" if riding else "rubber"
        k.cyl(leg, hem, knee, 0.076, 0.057, seg=8)
        oval(k, leg, knee, (0.066,) * 3)
        calf = knee.lerp(ankle, 0.33)
        k.cyl(leg, knee, calf, 0.055, 0.061, seg=8)
        k.cyl(leg, calf, ankle, 0.061, 0.034, seg=8)
        if riding:
            k.cyl("white", ankle, ankle.lerp(calf, 0.45), 0.039, 0.049, seg=8)
        shoe = ankle + FWD * 0.057 - UP * 0.034
        if riding:
            shoe = V(player.pedal_axle(frame, _side)) + V((-0.019, 0, 0.059))
        else:
            shoe.z = 0.049
        oval(k, "white", shoe, (0.145, 0.053, 0.049), 2)
    rig.dispose()
    bpy.data.objects.remove(rig.rig, do_unlink=True)
    return k


def figures(cache):
    for kit, frame, stride in (
        ("berry", 5, 0),
        ("pine", 37, 0),
        ("navy", None, 0.19),
        ("berry", None, -0.215),
    ):
        jersey, accent = player.KITS[kit]
        for name, color in dict(
            jersey=jersey,
            accent=accent,
            skin=player.SKIN,
            hair=player.HAIR,
            white=player.WHITE,
            rubber=player.BLACK,
            steel=(0.28, 0.32, 0.35),
        ).items():
            spec = make_pbr_material(name, 32)
            spec.albedo_rgb[:] = np.round(255 * np.power(color, 1 / 2.2))
            cache[name] = spec
        yield person(kit, frame, stride)
