"""Build the rider's bottle and its cage in Blender from numbers alone, and export them for UE5.

Everything is generated here, as build_bike.py's bike is, so the result is ours outright.

    blender -b --factory-startup -P build_bottle.py -- --out DIR

Outputs: bottle.fbx and bottle.blend. scripts/import_bottle.py brings them into the project.

Both parts share the bottle's own frame: the origin in the middle of its base, +Z up to the spout
and +X to the down tube (Blender's +Y is the bike's left). RiderMoments.h's BottleFoot and
BottleAxis say where that stands on the bike; the same place serves every frame, so the cage's
foot is deep enough to reach the thinnest down tube and sinks a little into the others.
"""

from __future__ import annotations

import argparse
import math
import os
import sys

# Blender's bundled modules aren't in the monorepo's venv.
import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

AROUND = 48  # sides of the bottle

# (radius, height) up the outside, cm. The waist is where the hand goes round it.
BODY = (
    (0.0, 0.25), (2.7, 0.25), (2.95, 0.0), (3.3, 0.06), (3.55, 0.3), (3.6, 0.65), (3.6, 7.4),
    (3.56, 7.8), (3.4, 8.3), (3.35, 8.8), (3.35, 13.4), (3.4, 13.9), (3.56, 14.4), (3.6, 14.8),
    (3.6, 15.4), (3.45, 15.7), (3.1, 15.8),
)  # fmt: skip
LID = (
    (3.1, 15.75), (3.42, 15.8), (3.5, 15.9), (3.5, 17.0), (3.4, 17.2), (2.4, 17.75), (1.5, 18.0),
    (1.25, 18.1), (1.2, 18.7),
)  # fmt: skip
SPOUT = (
    (1.0, 18.65), (1.0, 19.0), (0.82, 19.15), (0.82, 19.55), (1.0, 19.7), (1.0, 19.88),
    (0.88, 20.0), (0.35, 20.0), (0.3, 19.8), (0.0, 19.8),
)  # fmt: skip
COLOURS = {
    "M_BottleBody": ((0.72, 0.75, 0.78), 0.38),
    "M_BottleLid": ((0.80, 0.16, 0.03), 0.42),
    "M_BottleSpout": ((0.03, 0.03, 0.032), 0.5),
    "M_BottleCage": ((0.016, 0.016, 0.017), 0.45),
}


def material(name):
    found = bpy.data.materials.get(name)
    if found:
        return found
    made = bpy.data.materials.new(name)
    made.use_nodes = True
    colour, rough = COLOURS[name]
    shader = made.node_tree.nodes["Principled BSDF"]
    shader.inputs["Base Color"].default_value = (*colour, 1.0)
    shader.inputs["Roughness"].default_value = rough
    return made


class Shape:
    """Points in cm and faces with a material slot each, made into one object."""

    def __init__(self):
        self.points, self.faces, self.slots, self.names = [], [], [], []

    def add(self, points, faces, name):
        if name not in self.names:
            self.names.append(name)
        base = len(self.points)
        self.points += [tuple(p) for p in points]
        self.faces += [tuple(base + i for i in face) for face in faces]
        self.slots += [self.names.index(name)] * len(faces)

    def lathe(self, profile, name):
        turns = [2.0 * math.pi * k / AROUND for k in range(AROUND)]
        points = [(r * math.cos(a), r * math.sin(a), z) for r, z in profile for a in turns]
        faces: list[tuple[int, ...]] = [
            (row * AROUND + k, row * AROUND + (k + 1) % AROUND,
             (row + 1) * AROUND + (k + 1) % AROUND, (row + 1) * AROUND + k)
            for row in range(len(profile) - 1)
            for k in range(AROUND)
        ]  # fmt: skip
        self.add(points, faces, name)

    def ribbon(self, path, outs, wide, thick, name):
        """A rounded band along path, wide across and thick along outs."""
        ring, rows = 12, []
        for i, (at, out) in enumerate(zip(path, outs, strict=True)):
            along = (path[min(i + 1, len(path) - 1)] - path[max(i - 1, 0)]).normalized()
            out = (out - along * out.dot(along)).normalized()
            across = along.cross(out)
            for k in range(ring):
                a = 2.0 * math.pi * k / ring
                rows.append(
                    at
                    + across * (0.5 * wide * math.copysign(abs(math.cos(a)) ** 0.6, math.cos(a)))
                    + out * (0.5 * thick * math.copysign(abs(math.sin(a)) ** 0.6, math.sin(a)))
                )
        faces: list[tuple[int, ...]] = [
            (i * ring + k, i * ring + (k + 1) % ring, (i + 1) * ring + (k + 1) % ring,
             (i + 1) * ring + k)
            for i in range(len(path) - 1)
            for k in range(ring)
        ]  # fmt: skip
        last = (len(path) - 1) * ring
        faces += [tuple(reversed(range(ring))), tuple(range(last, last + ring))]
        self.add(rows, faces, name)

    def build(self, name):
        mesh = bpy.data.meshes.new(name)
        mesh.from_pydata([(x / 100, y / 100, z / 100) for x, y, z in self.points], [], self.faces)
        for slot in self.names:
            mesh.materials.append(material(slot))
        for polygon, slot in zip(mesh.polygons, self.slots, strict=True):
            polygon.material_index = slot
            polygon.use_smooth = True
        mesh.validate()
        thing = bpy.data.objects.new(name, mesh)
        bpy.context.scene.collection.objects.link(thing)
        bpy.context.view_layer.objects.active = thing
        thing.select_set(True)
        bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.mesh.select_all(action="SELECT")
        bpy.ops.mesh.remove_doubles(threshold=1e-6)
        bpy.ops.mesh.normals_make_consistent(inside=False)
        bpy.ops.uv.smart_project(island_margin=0.02)
        bpy.ops.object.mode_set(mode="OBJECT")
        bpy.ops.object.shade_smooth_by_angle(angle=math.radians(40))
        for modifier in list(thing.modifiers):  # bake the normals the exporter will write
            bpy.ops.object.modifier_apply(modifier=modifier.name)
        thing.select_set(False)
        return thing


def bottle():
    shape = Shape()
    shape.lathe(BODY, "M_BottleBody")
    shape.lathe(LID, "M_BottleLid")
    shape.lathe(SPOUT, "M_BottleSpout")
    return shape.build("Bottle")


def cage():
    """A backbone on the down tube, an arm round each side and a lip the bottle stands on."""
    shape = Shape()
    name = "M_BottleCage"
    spine = [Vector((3.95, 0.0, z)) for z in (0.2, 2.0, 4.0, 6.0, 7.6, 8.2)]
    shape.ribbon(spine, [Vector((1.0, 0.0, 0.0))] * len(spine), 2.0, 0.5, name)
    for z in (2.2, 6.4):  # the bosses it's bolted to, down into the tube
        foot = [Vector((x, 0.0, z)) for x in (4.0, 4.6, 5.8, 7.4)]
        shape.ribbon(foot, [Vector((0.0, 0.0, 1.0))] * len(foot), 1.5, 1.7, name)
    for side in (-1.0, 1.0):
        # From the top of the backbone round to the front, then down and back under the bottle.
        path, outs = [], []
        for k in range(25):
            t = k / 24
            a = math.radians(165.0 * t) * side
            z = 7.7 - 5.9 * t**2.2
            out = Vector((math.cos(a), math.sin(a), 0.0))
            path.append(out * 3.86 + Vector((0.0, 0.0, z)))
            outs.append(out)
        shape.ribbon(path, outs, 1.0, 0.34, name)
    lip, outs = [], []
    for k in range(17):
        a = math.radians(160.0 + 40.0 * k / 16)
        out = Vector((math.cos(a), math.sin(a), 0.0))
        lip.append(out * 3.86 + Vector((0.0, 0.0, 1.5)))
        outs.append(out)
    shape.ribbon(lip, outs, 1.6, 0.34, name)
    under = [Vector((x, 0.0, -0.22)) for x in (-3.8, -2.0, 0.0, 2.0, 4.1)]
    shape.ribbon(under, [Vector((0.0, 0.0, 1.0))] * len(under), 1.6, 0.34, name)
    for x in (-3.86, 3.95):
        riser = [Vector((x, 0.0, z)) for z in (-0.3, 0.4, 1.4)]
        shape.ribbon(riser, [Vector((1.0, 0.0, 0.0))] * 3, 1.6, 0.34, name)
    return shape.build("Cage")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--out", default=os.path.dirname(os.path.abspath(__file__)))
    args = parser.parse_args(sys.argv[sys.argv.index("--") + 1 :] if "--" in sys.argv else [])
    os.makedirs(args.out, exist_ok=True)
    bpy.ops.wm.read_factory_settings(use_empty=True)
    parts = [bottle(), cage()]
    for part in parts:
        size = part.dimensions * 100
        print(f"{part.name}: {len(part.data.polygons)} faces, {size.x:.1f} x {size.y:.1f} x "
              f"{size.z:.1f} cm")  # fmt: skip
        part.select_set(True)
    bpy.ops.wm.save_as_mainfile(filepath=os.path.join(args.out, "bottle.blend"))
    bpy.ops.export_scene.fbx(
        filepath=os.path.join(args.out, "bottle.fbx"),
        use_selection=True,
        object_types={"MESH"},
        apply_unit_scale=True,
        apply_scale_options="FBX_SCALE_ALL",
        bake_space_transform=False,
        axis_forward="Y",
        axis_up="Z",
        use_triangles=True,
        bake_anim=False,
        mesh_smooth_type="FACE",
        use_tspace=True,
    )


if __name__ == "__main__":
    main()
