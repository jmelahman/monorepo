"""Bake low-poly bystanders from the player rider's two-bone IK: cyclists in kit, walkers in
ordinary clothes."""

import json
import sys
from itertools import pairwise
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
# What each walker wears, as linear colours.
CLOTHES = {
    # A slate jacket over blue jeans and tan boots, with a canvas rucksack.
    "navy": dict(
        top=(0.052, 0.068, 0.082),
        trousers=(0.045, 0.082, 0.165),
        leather=(0.14, 0.066, 0.028),
        accent=(0.16, 0.115, 0.06),
    ),
    # A long berry wool coat, charcoal trousers, black shoes and a cream knitted hat.
    "berry": dict(
        top=(0.2, 0.026, 0.045),
        trousers=(0.03, 0.031, 0.036),
        leather=(0.014, 0.012, 0.011),
        accent=(0.6, 0.5, 0.36),
    ),
}
HOODS_FRAME = 5
TOPS_FRAME = 37


def grip(frame, side):
    if frame == HOODS_FRAME:
        return V((0.542, side * 0.198, 0.924))
    return V((0.432, side * 0.132, 0.982))


def foot_pose(frame, side, stride):
    if frame is not None:
        return V(player.pedal_axle(frame, side)) + V((-0.09, 0, 0.098)), 0
    if side * stride > 0:
        return V((abs(stride), side * 0.092, 0.086)), 0
    pitch = 32 if stride > 0 else 22
    toe = V((-abs(stride) + 0.155, side * 0.093, 0))
    return toe + player.rot_y(pitch).to_3x3() @ V((-0.207, 0, 0.086)), pitch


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
            ankle, _ = foot_pose(frame, side, stride)
            if frame is not None:
                wrist = grip(frame, side) + V((-0.046, 0, 0.024))
            elif side * stride < 0:
                swing = (0.30, -0.46) if stride > 0 else (0.224, -0.537)
                wrist = shoulder + V((swing[0], side * 0.22, swing[1]))
            else:
                wrist = shoulder + V((-0.205 if stride > 0 else -0.141, side * 0.236, -0.55))
            for key, end, offset in (
                ("leg", ankle, FWD),
                ("arm", wrist, V((-0.42, 0.13 * side, -0.85))),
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
    """Smooth normals from the gradient of the ellipsoid, not triangle planes."""
    bm = bmesh.new()
    bmesh.ops.create_icosphere(bm, subdivisions=detail, radius=1)
    scale = V(radii)
    inverse = V(tuple(1 / r for r in radii))
    part = k.part(mat)
    for face in bm.faces:
        points = [tuple(center + v.co * scale) for v in face.verts]
        normals = [tuple((v.co * inverse).normalized()) for v in face.verts]
        part.add_tri(*points, *normals, (0, 0), (1, 0), (0, 1))
    bm.free()


def loft(k, mat, rings, axis, width, segments=12):
    """Join elliptical cross sections, sharing normals around the circumference."""
    height = axis.cross(width).normalized()
    previous = None
    for center, w, h in rings:
        ring = []
        for j in range(segments):
            a = tau * j / segments
            p = center + width * (cos(a) * w) + height * (sin(a) * h)
            n = (width * (cos(a) / w) + height * (sin(a) / h)).normalized()
            ring.append((tuple(p), tuple(n)))
        if previous:
            for j in range(segments):
                a, b, c, d = previous[j - 1], previous[j], ring[j], ring[j - 1]
                for u, v, wv in ((a, b, c), (a, c, d)):
                    k.part(mat).add_tri(
                        u[0], v[0], wv[0], u[1], v[1], wv[1], (0, 0), (1, 0), (1, 1)
                    )
        else:
            for j in range(1, segments - 1):
                k.tri(mat, ring[0][0], ring[j + 1][0], ring[j][0])
        previous = ring
    for j in range(1, segments - 1):
        k.tri(mat, ring[0][0], ring[j][0], ring[j + 1][0])


def shoe(k, ankle, pitch, riding):
    # Local origin directly below the ankle. Rotate about the toe at push-off.
    rotation = player.rot_y(pitch).to_3x3()

    def point(x, y, z):
        return ankle + rotation @ V((x, y, z - 0.086))

    forward = rotation @ FWD
    lateral = V((0, 1, 0))
    stations = [
        (-0.069, 0.022, 0.085),
        (-0.046, 0.043, 0.111),
        (0.02, 0.048, 0.117),
        (0.085, 0.052, 0.084),
        (0.149, 0.055, 0.061),
        (0.191, 0.04, 0.055),
        (0.207, 0.012, 0.042),
    ]
    for mat, lo in (
        ("white" if riding else "rubber", 0),
        ("rubber" if riding else "leather", 0.019),
    ):
        rings = []
        for x, width, top in stations:
            hi = top if lo else 0.026
            rings.append((point(x, 0, (lo + hi) / 2), width, (hi - lo) / 2))
        loft(k, mat, rings, forward, lateral, 8)
    if not riding:
        return
    for x, z in ((0.052, 0.1), (0.073, 0.09), (0.094, 0.081)):
        k.cyl(
            "accent",
            point(x, -0.032, z - 0.008),
            point(x, 0.032, z - 0.008),
            0.005,
            seg=5,
            cap=False,
        )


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
        k.cyl("accent", start, end, 0.019, seg=9)
    oval(k, "rubber", seat, (0.145, 0.085, 0.037), 2)
    bar = V((0.47, 0, 0.91)) if frame == HOODS_FRAME else V((0.432, 0, 0.982))
    k.cyl("rubber", head, bar, 0.019)
    for side in (-1, 1):
        end = bar + V((0, side * 0.2, 0))
        k.cyl("rubber", bar, end, 0.016)
        k.cyl("rubber", end, end + V((0.072, 0, 0.014)), 0.019)
        k.cyl("rubber", end + V((0.072, 0, 0.014)), end + V((0.066, 0, -0.082)), 0.014)
        k.cyl("rubber", end + V((0.066, 0, -0.082)), end + V((-0.018, 0, -0.096)), 0.014)
        axle = V(player.pedal_axle(frame, side))
        crank = V((0, 0.071 * side, player.BB_Z))
        k.cyl("steel", bb, crank, 0.021)
        k.cyl("steel", crank, V((axle.x, crank.y, axle.z)), 0.014)
        k.cyl("steel", V((axle.x, crank.y, axle.z)), axle, 0.01, seg=6)
        k.box("rubber", tuple(axle), (0.09, 0.09, 0.024))


def person(kit, frame, stride=0):
    riding = frame is not None
    k = ArchKit(("cyclist_" if riding else "walker_") + kit)
    hip = V((BODY["hip_joint_x"], 0, 0.98)) if riding else V((0, 0, 0.963))
    back = V((0.425, 0, 0.311)) if frame == HOODS_FRAME else V((0.302, 0, 0.435))
    shoulder = hip + (back if riding else V((0.051, 0, 0.506)))
    rig = BackgroundRig(hip, shoulder, frame, stride)
    if riding:
        bicycle(k, frame)
    head = shoulder + V((0.122 if riding else 0.038, 0, 0.194))
    k.cyl("skin", shoulder, head, 0.065, 0.051, seg=12)
    oval(k, "skin", head, (0.098, 0.083, 0.126), 2)
    oval(k, "skin", head + V((0.036, 0, -0.055)), (0.057, 0.064, 0.059), 2)
    oval(k, "skin", head + V((0.096, 0, -0.009)), (0.019, 0.016, 0.027), 2)
    for sign in (-1, 1):
        oval(k, "skin", head + V((0, 0.081 * sign, -0.009)), (0.017, 0.01, 0.027))
        oval(k, "hair", head + V((0.085, 0.034 * sign, 0.013)), (0.009, 0.011, 0.005))
        oval(k, "hair", head + V((0.081, 0.033 * sign, 0.028)), (0.009, 0.016, 0.004))
    oval(k, "lip", head + V((0.091, 0, -0.052)), (0.005, 0.019, 0.003))
    oval(k, "hair", head - FWD * 0.055 + UP * 0.014, (0.059, 0.084, 0.11), 2)
    if riding:
        oval(
            k,
            "white" if frame == HOODS_FRAME else "accent",
            head + UP * 0.079 - FWD * 0.014,
            (0.144, 0.104, 0.084),
            2,
        )
        if frame == HOODS_FRAME:
            oval(k, "rubber", head + UP * 0.016 + FWD * 0.073, (0.046, 0.095, 0.033), 2)
        for y in (-0.05, 0, 0.05):
            oval(k, "rubber", head + V((0.016, y, 0.147 - abs(y) * 0.4)), (0.079, 0.014, 0.014))
    elif stride > 0:
        oval(k, "hair", head + UP * 0.073 - FWD * 0.013, (0.114, 0.095, 0.078), 2)
        oval(k, "hair", head + V((0.029, -0.015, 0.093)), (0.068, 0.074, 0.046), 2)
        oval(k, "hair", head + V((0.053, 0, -0.079)), (0.043, 0.066, 0.042), 2)
    else:
        oval(k, "hair", head + V((-0.121, 0, 0.002)), (0.057, 0.054, 0.069), 2)
        oval(k, "accent", head + UP * 0.076, (0.114, 0.101, 0.083), 2)
        # The hat's turned-up brim.
        loft(
            k,
            "accent",
            [(head + UP * z - FWD * 0.004, 0.103, 0.116) for z in (0.04, 0.078)],
            UP,
            V((0, 1, 0)),
            16,
        )
    top, seat = ("jersey", "rubber") if riding else ("top", "trousers")
    oval(k, seat, hip, (0.121, 0.169, 0.115), 2)
    spine = shoulder - hip
    lateral = V((0, 1, 0))
    loft(k, seat, [(hip, 0.177, 0.119), (hip + spine * 0.164, 0.155, 0.111)], spine, lateral, 16)
    if not riding:
        # The jacket ends over the seat; the coat hangs to mid-thigh, wide enough for the stride.
        hem = [(-0.09, 0.218, 0.176), (0.03, 0.2, 0.142), (0.19, 0.157, 0.112)]
        if stride < 0:
            hem = [(-0.3, 0.25, 0.27), (-0.2, 0.238, 0.23), *hem]
        loft(k, top, [(hip + UP * z, w, h) for z, w, h in hem], UP, lateral, 16)
    profile = [
        (0.135, 0.17, 0.123),
        (0.2, 0.162, 0.116),
        (0.4, 0.15, 0.106),
        (0.68, 0.178, 0.128),
        (0.9, 0.203, 0.126),
        (1, 0.201, 0.102),
        (1.095, 0.135, 0.075),
        (1.116, 0.073, 0.064),
    ]
    loft(k, top, [(hip + spine * f, w, h) for f, w, h in profile], spine, lateral, 16)
    collar = "accent" if riding else top
    k.cyl(
        collar, hip + spine * 1.11, hip + spine * (1.14 if riding else 1.19), 0.074, 0.072, seg=14
    )
    if stride > 0:
        pack = shoulder - V((0.188, 0, 0.137))
        oval(k, "accent", pack, (0.103, 0.161, 0.208), 2)
        oval(k, "rubber", pack - V((0.069, 0, 0.045)), (0.053, 0.127, 0.112), 2)
        for sign in (-1, 1):
            path = [
                (-0.19, -0.02),
                (-0.074, 0.061),
                (0.015, 0.068),
                (0.089, 0.03),
                (0.107, -0.063),
                (0.083, -0.178),
                (0.038, -0.223),
                (-0.035, -0.253),
                (-0.165, -0.255),
            ]
            points = [
                shoulder + V((x, y * sign, z))
                for (x, z), y in zip(
                    path, (0.11, 0.11, 0.108, 0.108, 0.108, 0.117, 0.153, 0.17, 0.135), strict=True
                )
            ]
            for point in points[1:-1]:
                oval(k, "rubber", point, (0.02,) * 3)
            for start, end in pairwise(points):
                k.cyl("rubber", start, end, 0.018, seg=8, cap=False)
    for s, side in player.SIDES:
        joint, elbow = rig.bone_pts("upperarm_" + s)
        _, wrist = rig.bone_pts("lowerarm_" + s)
        thigh, knee = rig.bone_pts("thigh_" + s)
        _, ankle = rig.bone_pts("calf_" + s)
        cuff = joint.lerp(elbow, 0.57)
        oval(k, top, joint, (0.085, 0.073, 0.08), 2)
        k.cyl(top, joint, cuff, 0.07, 0.053, seg=8)
        if riding:
            k.cyl("accent", cuff, cuff.lerp(elbow, 0.2), 0.054, 0.052, seg=8)
            k.cyl("skin", cuff, elbow, 0.049, 0.04, seg=9)
            k.cyl("skin", elbow, wrist, 0.043, 0.027, seg=10)
        else:
            k.cyl(top, cuff, elbow, 0.053, 0.05, seg=9)
            k.cyl(top, elbow, wrist, 0.05, 0.039, seg=10)
        assert (elbow - joint).angle(wrist - elbow) > 0.3, "Locked elbow"
        if riding:
            assert (wrist - (grip(frame, side) + V((-0.046, 0, 0.024)))).length < 0.002
        hand = grip(frame, side) if riding else wrist + (wrist - elbow).normalized() * 0.04
        k.cyl("skin", wrist, hand, 0.027, 0.028, seg=8)
        oval(k, "skin", hand + V((0.021, -0.017 * side, 0.008)), (0.017, 0.014, 0.026))
        oval(k, "skin" if riding else top, elbow, (0.046 if riding else 0.051,) * 3, 2)
        if riding:
            oval(k, "skin", hand, (0.05, 0.034, 0.047), 2)
        else:
            direction = (wrist - elbow).normalized()
            loft(
                k,
                "skin",
                [
                    (wrist, 0.025, 0.026),
                    (hand, 0.024, 0.041),
                    (hand + direction * 0.043, 0.019, 0.035),
                    (hand + direction * 0.071, 0.011, 0.024),
                ],
                direction,
                lateral,
                8,
            )
            assert (wrist.x - shoulder.x) * side * stride < 0
        hem = thigh.lerp(knee, 0.69)
        k.cyl(seat, thigh, hem, 0.088, 0.073, seg=8)
        leg = "skin" if riding else "trousers"
        k.cyl(leg, hem, knee, 0.072, 0.057, seg=8)
        oval(k, leg, knee, (0.061,) * 3, 2)
        calf = knee.lerp(ankle, 0.33)
        if riding:
            k.cyl(leg, knee, calf, 0.055, 0.061, seg=8)
            k.cyl(leg, calf, ankle, 0.061, 0.034, seg=8)
            k.cyl("white", ankle, ankle.lerp(calf, 0.45), 0.039, 0.049, seg=8)
        else:
            # A straight trouser leg, breaking on the shoe.
            k.cyl(leg, knee, calf, 0.06, 0.066, seg=10)
            k.cyl(leg, calf, ankle, 0.066, 0.06, seg=10)
        target, pitch = foot_pose(frame, side, stride)
        assert (ankle - target).length < 0.002
        shoe(k, ankle, pitch, riding)
    rig.dispose()
    bpy.data.objects.remove(rig.rig, do_unlink=True)
    return k


def figures(cache):
    for kit, frame, stride in (
        ("berry", HOODS_FRAME, 0),
        ("pine", TOPS_FRAME, 0),
        ("navy", None, 0.247),
        ("berry", None, -0.167),
    ):
        jersey, accent = player.KITS[kit]
        colors = dict(
            jersey=jersey,
            accent=accent,
            skin=player.SKIN if kit == "berry" else (0.25, 0.119, 0.066),
            lip=(0.155, 0.044, 0.031),
            hair=player.HAIR,
            white=player.WHITE,
            rubber=player.BLACK,
            steel=(0.28, 0.32, 0.35),
        )
        if frame is None:
            colors |= CLOTHES[kit]
        for name, color in colors.items():
            spec = make_pbr_material(name, 32)
            spec.albedo_rgb[:] = np.round(255 * np.power(color, 1 / 2.2))
            cache[name] = spec
        yield person(kit, frame, stride)
