"""Original wildlife, metres, +X forward. See README.md for headless usage."""

import json
import sys
from math import cos, pi, sin, tau
from pathlib import Path
from random import Random
from typing import ClassVar

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

args = sys.argv[sys.argv.index("--") + 1 :]
out = Path(args[0]).resolve()
out.mkdir(parents=True, exist_ok=True)
scene = bpy.context.scene
scene.render.fps = 24
ink = "211913"
black = "100e0d"
cream = "f4e8cc"


def link(obj):
    scene.collection.objects.link(obj)
    return obj


def rgb(code):
    return (np.array(list(bytes.fromhex(code))) / 255) ** 2.2


class Animal:
    clips: ClassVar[dict[str, int]]
    switches_m = (15, 35)
    stride_m: float

    def pose(self, clip, t):
        raise NotImplementedError

    def __init__(self, name, scale=1):
        self.name = name
        self.scale = scale
        self.points = []
        self.faces = []
        self.weights = []
        self.uv = []
        self.colors = []
        self.joints: dict = {"root": ((0, 0, 0), None)}
        self.rng = Random(14)

    def loft(self, bone, color, rings, n=16, fuzz=0, axis="x"):
        """Elliptical sections: centre xyz, radii. Optional skin weights per section."""
        start = len(self.points)
        tile = self.colors.index(color) if color in self.colors else len(self.colors)
        if tile == len(self.colors):
            self.colors.append(color)
        for i, (x, y, z, w, h) in enumerate(rings):
            for j in range(n):
                a = tau * j / n
                r = 1 + self.rng.uniform(-fuzz, fuzz)
                u, v = w * cos(a) * r, h * sin(a) * r
                delta = {"x": (0, u, v), "y": (v, 0, u), "z": (u, v, 0)}[axis]
                self.points.append((Vector((x, y, z)) + Vector(delta)) * self.scale)
                self.weights.append(bone[i] if isinstance(bone, list) else bone)
            if not i:
                continue
            for j in range(n):
                k = start + (i - 1) * n
                p, q = k + j, k + (j + 1) % n
                self.faces.append((p, q, q + n, p + n))
                for b, c in ((j, i - 1), (j + 1, i - 1), (j + 1, i), (j, i)):
                    self.uv.append(
                        (
                            (tile % 4 + 0.04 + 0.92 * b / n) / 4,
                            (tile // 4 + 0.04 + 0.92 * c / (len(rings) - 1)) / 4,
                        )
                    )
        for k, order in [(start, reversed(range(n))), (len(self.points) - n, range(n))]:
            self.faces.append(tuple(k + j for j in order))
            self.uv.extend([((tile % 4 + 0.5) / 4, (tile // 4 + 0.5) / 4)] * n)

    def oval(self, bone, color, center, size, n=12, fuzz=0):
        x, y, z = center
        a, b, c = size
        rings = []
        for i in range(n // 2 + 1):
            t = pi * (0.01 + 0.98 * i / (n // 2))
            rings.append((x - a * cos(t), y, z, b * sin(t), c * sin(t)))
        self.loft(bone, color, rings, n, fuzz)

    def material(self):
        assert len(self.colors) <= 16
        image = bpy.data.images.new("T_" + self.name, 1024, 1024)
        pixels = np.ones((1024, 1024, 4), dtype=np.float32)
        rng = np.random.default_rng(773)
        for i, color in enumerate(self.colors):
            x, y = i % 4 * 256, i // 4 * 256
            grain = rng.normal(0.88, 0.145, (256, 256))
            for size in (4, 16, 64):
                noise = rng.normal(0, 0.085, (size, size))
                grid = np.arange(256) * size / 256
                k = grid.astype(int)
                f = grid - k
                for _ in range(2):
                    noise = (noise[k] * (1 - f[:, None]) + noise[(k + 1) % size] * f[:, None]).T
                grain += noise
            pixels[y : y + 256, x : x + 256, :3] = rgb(color) * grain[:, :, None]
        image.pixels.foreach_set(pixels.ravel())
        image.filepath_raw = str(out / (image.name + ".png"))
        image.save()
        mat = bpy.data.materials.new("M_" + self.name)
        mat.use_nodes = True
        tree = mat.node_tree
        tex = tree.nodes.new("ShaderNodeTexImage")
        tex.image = image
        shader = tree.nodes.get("Principled BSDF")
        shader.inputs["Roughness"].default_value = 0.83
        tree.links.new(tex.outputs[0], shader.inputs["Base Color"])
        return mat

    def skin(self):
        data = bpy.data.armatures.new(self.name)
        rig = link(bpy.data.objects.new("Armature", data))
        bpy.context.view_layer.objects.active = rig
        bpy.ops.object.mode_set(mode="EDIT")
        for key, (pos, parent) in self.joints.items():
            b = data.edit_bones.new(key)
            b.head = Vector(pos) * self.scale
            b.tail = b.head + Vector((0, 0.08, 0))
            if parent:
                b.parent = data.edit_bones[parent]
        bpy.ops.object.mode_set(mode="OBJECT")
        mesh = bpy.data.meshes.new(self.name)
        mesh.from_pydata(self.points, [], self.faces)
        mesh.update()
        mesh.uv_layers.new().data.foreach_set("uv", np.array(self.uv, dtype=np.float32).ravel())
        mesh.materials.append(self.material())
        for face in mesh.polygons:
            face.use_smooth = True
        obj = link(bpy.data.objects.new("SK_" + self.name, mesh))
        groups = {key: obj.vertex_groups.new(name=key) for key in self.joints}
        for i, w in enumerate(self.weights):
            for key, value in ({w: 1} if isinstance(w, str) else w).items():
                groups[key].add([i], value, "REPLACE")
        obj.parent = rig
        obj.modifiers.new("skin", "ARMATURE").object = rig
        self.obj, self.rig = obj, rig

    def animate(self):
        rig = self.rig
        rig.animation_data_create()
        for clip, frames in self.clips.items():
            action = bpy.data.actions.new(clip)
            rig.animation_data.action = action
            action.use_fake_user = True
            for i in range(frames + 1):
                pose = self.pose(clip, tau * i / frames)
                for b in rig.pose.bones:
                    b.rotation_mode = "XYZ"
                    rot, loc = pose.get(b.name, ((0, 0, 0), (0, 0, 0)))
                    b.rotation_euler = rot
                    b.location = Vector(loc) * self.scale
                    for prop in ("rotation_euler", "location"):
                        b.keyframe_insert(prop, frame=i + 1)
                bpy.context.view_layer.update()
                sample = [v for b in rig.pose.bones for row in b.matrix for v in row]
                if i == 0:
                    first = sample
            assert np.allclose(sample, first, atol=1e-5), clip
            rig.animation_data.action = None
            for b in rig.pose.bones:
                b.matrix_basis.identity()
        bpy.context.view_layer.update()

    def export(self):
        self.skin()
        self.animate()
        bpy.ops.object.select_all(action="DESELECT")
        self.rig.select_set(True)
        self.obj.select_set(True)
        bpy.context.view_layer.objects.active = self.obj
        stats: dict = dict(
            bones=len(self.joints), metres=list(self.obj.dimensions), clips=self.clips, triangles=[]
        )
        if {"Step", "Walk"}.intersection(self.clips):
            stats["stride_m"] = self.stride_m
        stats["materials"] = [m.name for m in self.obj.data.materials]
        stats["cards"] = []
        stats["lod_metres"] = []
        stats["switches_m"] = self.switches_m
        for i in range(1 + len(self.switches_m)):
            if i:
                self.reduce(i)
            stats["cards"].append(len(getattr(self, "strips", [])))
            stats["lod_metres"].append(list(self.obj.dimensions))
            self.obj.data.validate()
            stats["triangles"].append(sum(len(p.vertices) - 2 for p in self.obj.data.polygons))
            suffix = f"_LOD{i}" if i else ""
            bpy.ops.export_scene.fbx(
                filepath=str(out / f"{self.name}{suffix}.fbx"),
                use_selection=True,
                apply_scale_options="FBX_SCALE_ALL",
                axis_forward="Y",
                axis_up="Z",
                mesh_smooth_type="FACE",
                use_tspace=False,
                use_mesh_modifiers=False,
                add_leaf_bones=False,
                bake_anim=i == 0,
                bake_anim_use_nla_strips=False,
                bake_anim_use_all_actions=True,
                bake_anim_simplify_factor=0,
                path_mode="RELATIVE",
            )
            if "--stills" in args or (i and "--lod-stills" in args):
                from veloverse.wildlife.field import portraits

                portraits(self, i)
        (out / f"{self.name}.json").write_text(json.dumps(stats, indent=2) + "\n")
        for obj in (self.obj, self.rig):
            bpy.data.objects.remove(obj, do_unlink=True)
        for action in list(bpy.data.actions):
            bpy.data.actions.remove(action)

    def reduce(self, level):
        ratio = 0.48 if level == 1 else 0.39
        mod = self.obj.modifiers.new("reduce", "DECIMATE")
        mod.ratio = ratio
        mod.use_collapse_triangulate = True
        bpy.ops.object.modifier_move_up(modifier=mod.name)
        bpy.ops.object.modifier_apply(modifier=mod.name)
        # Remove degenerate faces before counting, as FBX readers do.
        tri = self.obj.modifiers.new("triangles", "TRIANGULATE")
        bpy.ops.object.modifier_move_up(modifier=tri.name)
        bpy.ops.object.modifier_apply(modifier=tri.name)
        self.obj.data.validate()


class Grazer(Animal):
    def eye(self, x, y, z, s):
        self.oval("head", ink, (x, y, z), (0.029, 0.016, 0.023))
        self.oval("head", black, (x + 0.006, y + 0.009 * s, z), (0.018, 0.01, 0.016))
        self.oval("head", cream, (x + 0.011, y + 0.018 * s, z + 0.007), (0.004, 0.003, 0.004), 8)

    def legs(self, length, width, height, skin):
        self.stride_m = 0.48 * height * self.scale / 0.625
        for index, (end, side) in enumerate(((1, 1), (-1, -1), (1, -1), (-1, 1))):
            x, y = end * length, side * width
            foot = f"foot{index}"
            self.joints[foot] = ((x, y, 0), "root")
            blend = {foot: 0.53, "body": 0.47}
            self.loft(
                [foot, foot, foot, blend, blend, "body", "body"],
                skin,
                [
                    (x, y, 0.045, 0.031, 0.027),
                    (x - 0.012, y, 0.102, 0.033, 0.027),
                    (x, y, height * 0.31, 0.026, 0.023),
                    (x - 0.036, y, height * 0.48, 0.044, 0.032),
                    (x - 0.03, y, height * 0.56, 0.04, 0.033),
                    (x + 0.015 * end, y, height * 0.83, 0.079 if end > 0 else 0.102, 0.065),
                    (x, y, height, 0.08, 0.071),
                ],
                axis="z",
            )
            for toe in (-1, 1):
                self.loft(
                    foot,
                    ink,
                    [
                        (x + 0.016, y + toe * 0.017, 0, 0.054, 0.016),
                        (x + 0.014, y + toe * 0.017, 0.031, 0.05, 0.018),
                        (x, y + toe * 0.013, 0.065, 0.031, 0.015),
                    ],
                    10,
                    axis="z",
                )

    def pose(self, clip, t):
        graze = clip == "Graze"
        walk = clip in ("Step", "Walk")
        turn = 0.24 * sin(t + 0.5 * sin(t)) if not walk else 0.04 * sin(t)
        nod = sin(2 * t + 0.6 * sin(t))
        pitch = 1.46 + 0.025 * nod if graze else 0.08 * nod - 0.09 * cos(t)
        head = 0.94 + 0.034 * sin(5 * t) if graze else 0.04 + 0.08 * sin(2 * t - 0.48)
        if clip == "Look":
            lift = ((1 + cos(t + 0.48 * sin(t))) / 2) ** 3
            pitch += (1.46 - pitch) * lift
            head += (0.94 - head) * lift**1.25
        pose = {
            "neck": ((0, pitch, turn * 0.44), (0, 0, 0)),
            "head": ((0, head - pitch, turn), (0, 0, 0)),
        }
        if walk:
            pose["body"] = ((0.03 * cos(t), 0, 0), (0, 0.018 * cos(t), 0.015 * sin(2 * t)))
            for i, offset in enumerate((0, 0.75, 0.5, 0.25)):
                phase = (t / tau + offset) % 1
                swing = max(0, (phase - 0.625) / 0.375)
                dx = 0.5 - phase / 0.625 + 1.6 * (swing**2 * (3 - 2 * swing))
                pose[f"foot{i}"] = (
                    (0, 0, 0),
                    (self.stride_m * 0.625 * dx / self.scale, 0, 0.083 * sin(pi * swing) ** 2),
                )
        return pose
