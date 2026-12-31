"""Blender: build and reimport the East Sound five-arch crossing, in metres."""

import hashlib
import json
import sys
from math import cos, pi, sin
from pathlib import Path

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

out = Path(sys.argv[-1])
road = np.array(json.loads((out / "profile.json").read_text()))


lod: int = 0
mid = len(road) // 2
stations = np.arange(len(road))
verts, faces, mats = [], [], []


def grade(x):
    return float(np.interp(x + mid, stations, road[:, 2]) - road[mid, 2])


slots = ["Ashlar", "Freestone", "Macadam", "Iron", "Brass", "Lantern", "Tide"]


def solid(a, b, m):
    # Opposite caps in the same order. Side strips can follow a concave arch.
    k = len(verts)
    n = len(a)
    verts.extend(a + b)
    faces.extend([tuple(range(k + n - 1, k - 1, -1)), tuple(range(k + n, k + 2 * n))])
    for i in range(n):
        j = (i + 1) % n
        faces.append((k + i, k + j, k + n + j, k + n + i))
    mats.extend([m] * (n + 2))


def box(x, y, z, w, d, h, m, follow=False):
    def cap(t):
        return [
            (a, b, t + (grade(a) if follow else 0))
            for a, b in [
                (x - w / 2, y - d / 2),
                (x + w / 2, y - d / 2),
                (x + w / 2, y + d / 2),
                (x - w / 2, y + d / 2),
            ]
        ]

    solid(cap(z), cap(z + h), m)


def prism(points, y, d, m):
    solid([(x, y + d / 2, z) for x, z in points], [(x, y - d / 2, z) for x, z in points], m)


def drum(x, y, z, h, r, t, m, n=8):
    def ring(z, r):
        return [(x + r * cos(i * 2 * pi / n), y + r * sin(i * 2 * pi / n), z) for i in range(n)]

    solid(ring(z, r), ring(z + h, t), m)


def beam(a, b, width, m, n=4):
    axis = (Vector(b) - Vector(a)).normalized()
    u = axis.orthogonal().normalized()
    if n == 4:
        # Keep a flat face parallel to the truss plane.
        u = axis.cross(Vector((0, 0, 1))).normalized()
    v = axis.cross(u)
    offsets = (
        [width / 2 * (i * u + j * v) for i, j in ((1, 1), (-1, 1), (-1, -1), (1, -1))]
        if n == 4
        else [width / 2 * (cos(i * 2 * pi / n) * u + sin(i * 2 * pi / n) * v) for i in range(n)]
    )
    solid(*[[tuple(Vector(p) + d) for d in offsets] for p in (a, b)], m)


def pier(x):
    # Battered, pointed cutwaters, tide plinth, projecting impost and pier pilasters.
    def section(z, w, d):
        return [
            (x + a * w, b * d, z)
            for a, b in [(1, 0.73), (0, 1), (-1, 0.73), (-1, -0.73), (0, -1), (1, -0.73)]
        ]

    for z, h, w, t, d, e, m in [
        (-28, 7, 2.3, 2.3, 5.1, 5.1, 0),
        (-21, 2, 2.1, 2, 4.85, 4.73, 6),
        (-19, 7, 2, 1.63, 4.73, 4.3, 0),
        (-12, 0.54, 1.84, 1.84, 4.56, 4.56, 1),
        (-11.46, 1.1, 1.75, 1.42, 4.4, 3.38, 1),
    ]:
        solid(section(z, w, d), section(z + h, t, e), m)
    box(x, 0, -11.5, 3.03, 6.37, 10.7, 0)
    for s in [-1, 1]:
        box(x, 3.18 * s, -10.5, 1.68, 0.55, 9.78, 0)
        for z in [-10.85, -1.62]:
            box(x, 3.22 * s, z, 2.12, 0.72, 0.38, 1)
        # Downward-facing slit behind the projecting cornice.
        box(x, s * 3.68, -1.61, 0.82, 0.28, 0.19, 3)
        box(x, s * 3.71, -1.64, 0.63, 0.16, 0.04, 5)
        if lod < 2:
            # Recessed bronze medallion within a dressed stone surround.
            for rad, offset, m in [(0.66, 0.49, 1), (0.51, 0.56, 3), (0.18, 0.62, 4)]:
                prism(
                    [(x + rad * cos(i * pi / 12), -4 + rad * sin(i * pi / 12)) for i in range(24)],
                    s * (3 + offset),
                    0.12,
                    m,
                )


def arch(x):
    n = [63, 31, 15][lod]

    def point(a, r):
        return x + r * cos(a), -11.5 + r * sin(a)

    curve = [point(i * pi / n, 10.5) for i in range(n + 1)]
    prism([*reversed(curve), (x + 10.5, -0.65), (x - 10.5, -0.65)], 0, 6.3, 0)
    for s in [-1, 1]:
        for i in range(n):
            a, b = i * pi / n, (i + 1) * pi / n
            key = i == n // 2
            gap = 0.0006 if not lod else 0
            r = 11.32 if not key else 11.56
            prism(
                [
                    point(a + gap, 10.46),
                    point(a + gap, r),
                    point(b - gap, r),
                    point(b - gap, 10.46),
                ],
                3.18 * s,
                0.57 if key else 0.31,
                1,
            )


def lamp(x, y):
    z = grade(x)
    box(x, y, z, 0.72, 0.69, 1.28, 0)
    box(x, y, z + 1.25, 0.81, 0.76, 0.15, 1)
    for base, h, r, t, m in [
        (1.4, 0.21, 0.24, 0.17, 3),
        (1.61, 1.79, 0.105, 0.064, 3),
        (3.4, 0.16, 0.24, 0.34, 3),
        (3.56, 0.62, 0.26, 0.32, 5),
        (4.18, 0.08, 0.41, 0.41, 4),
        (4.26, 0.32, 0.43, 0.08, 3),
        (4.58, 0.15, 0.08, 0.025, 4),
    ]:
        drum(x, y, z + base, h, r, t, m)
    if lod < 2:
        for i in range(8):
            a = i * pi / 4
            drum(x + 0.285 * cos(a), y + 0.285 * sin(a), z + 3.54, 0.66, 0.022, 0.022, 3, 5)
        for h in (1.67, 1.79, 3.22, 3.33):
            drum(x, y, z + h, 0.045, 0.127, 0.127, 4)


def deck():
    # A single capped road ribbon: every metre section shares its top edge.
    profile = [(x, grade(x)) for x in range(-66, 67)]
    prism([(-66, -0.56), (66, -0.56), *reversed(profile)], 0, 3.5, 2)
    box(0, 0, -1.01, 132, 6.55, 0.45, 1)
    for s in [-1, 1]:
        for x in range(-65, 66, 2):
            for y, z, d, h, m in [
                (2.51, -0.62, 1.52, 0.59, 1),
                (3.09, -0.63, 0.57, 0.92, 0),
                (3.11, 0.29, 0.64, 0.11, 1),
                (3.1, 1.31, 0.121, 0.105, 3),
                (3.1, 0.53, 0.08, 0.06, 3),
            ]:
                box(x, s * y, z, 2, d, h, m, True)
            if lod < 2:
                box(x, s * 3.1, 0.4, 0.105, 0.105, 0.93, 3, True)
                for i in range(16 if not lod else 6):
                    if i == (8 if not lod else 3):
                        continue
                    box(
                        x - 1 + i / (8 if not lod else 3), s * 3.1, 0.4, 0.032, 0.032, 0.92, 3, True
                    )
                if not lod:
                    box(x, s * 3.1, 1.19, 0.124, 0.124, 0.055, 4, True)
            else:
                box(x, s * 3.1, 0.4, 0.14, 0.14, 0.94, 3, True)
        for x in (-65.85, 65.85):
            box(x, s * 3.1, 0.38, 0.3, 0.34, 1.06, 1, True)
            box(x, s * 3.1, 1.44, 0.34, 0.39, 0.09, 3, True)
        for x in range(-60, 61, 24):
            lamp(x, s * 3.1)


def export(name):
    mesh = bpy.data.meshes.new(name)
    mesh.from_pydata(verts, [], faces)
    mesh.polygons.foreach_set("material_index", np.array(mats, dtype=np.int32))
    obj = bpy.data.objects.new(name, mesh)
    bpy.context.collection.objects.link(obj)
    for slot in slots:
        mesh.materials.append(bpy.data.materials.new(slot))
    bm = bmesh.new()
    bm.from_mesh(mesh)
    bmesh.ops.recalc_face_normals(bm, faces=list(bm.faces))
    bmesh.ops.triangulate(bm, faces=list(bm.faces))
    bm.to_mesh(mesh)
    bm.free()
    mesh.update()
    uv = mesh.uv_layers.new()
    for f in mesh.polygons:
        axis = max(range(3), key=lambda i: abs(f.normal[i]))
        # On rectangular boards the diagonal is longest; the next edge
        # follows the grain. Both triangles must use the same orientation.
        timber = slots[f.material_index] == "Cedar"
        if timber:
            a, b, c = [mesh.vertices[i].co for i in f.vertices]
            along = sorted((a - b, b - c, c - a), key=lambda v: v.length_squared)[1].normalized()
            if along[max(range(3), key=lambda i: abs(along[i]))] < 0:
                along.negate()
            across = f.normal.cross(along)
        for index in f.loop_indices:
            if timber:
                co = mesh.vertices[mesh.loops[index].vertex_index].co
                uv.data[index].uv = (co.dot(along) / 4, co.dot(across) / 4)
                continue
            x, y, z = mesh.vertices[mesh.loops[index].vertex_index].co
            uv.data[index].uv = ((y, z), (x, z), (x, y))[axis]
            uv.data[index].uv /= 4
    bpy.ops.export_scene.fbx(
        filepath=str(out / (name + ".fbx")),
        use_triangles=True,
        object_types={"MESH"},
        bake_anim=False,
    )
    return len(mesh.polygons)


def east(level):
    global lod
    lod = level
    for x in range(-60, 61, 24):
        pier(x)
    for x in range(-48, 49, 24):
        arch(x)
    deck()


def build(stem, materials, tiles, generate, *, clearance=6):
    global slots
    slots = materials
    stats = {}
    for lod in range(3):
        bpy.ops.wm.read_factory_settings(use_empty=True)
        verts.clear()
        faces.clear()
        mats.clear()
        generate(lod)
        name = stem + (f"_LOD{lod}" if lod else "")
        count = export(name)
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.fbx(filepath=str(out / (name + ".fbx")))
        (obj,) = bpy.context.scene.objects
        mesh = obj.data
        assert not mesh.validate() and len(mesh.polygons) == count
        assert [m.name for m in mesh.materials] == slots
        mesh.calc_tangents()
        assert all(loop.tangent.length > 0.99 for loop in mesh.loops)
        assert {f.material_index for f in mesh.polygons} == set(range(len(slots)))
        bm = bmesh.new()
        bm.from_mesh(mesh)
        bm.transform(obj.matrix_world)
        bm.normal_update()
        assert all(e.is_manifold and e.is_contiguous for e in bm.edges)
        assert all(v.is_manifold for v in bm.verts)
        assert min(f.calc_area() for f in bm.faces) > 1e-7
        shells = 0
        shell_ids = [0] * len(bm.faces)
        for v in bm.verts:
            if v.tag:
                continue
            shells += 1
            origin = v.co
            queue = [v]
            volume = 0
            while queue:
                u = queue.pop()
                if u.tag:
                    continue
                u.tag = True
                queue.extend(e.other_vert(u) for e in u.link_edges)
                for f in u.link_faces:
                    if not f.tag:
                        f.tag = True
                        shell_ids[f.index] = shells
                        a, b, c = [p.co for p in f.verts]
                        volume += (b - a).cross(c - a).dot(a - origin) / 6
            assert volume > 0
        # Masonry and hardware bed into one another, but no solid may cross itself.
        tree = BVHTree.FromBMesh(bm)
        bm.faces.ensure_lookup_table()
        for a, b in tree.overlap(tree):
            if shell_ids[a] == shell_ids[b]:
                # Coplanar triangle fans can register contact at a common vertex.
                assert set(bm.faces[a].verts).intersection(bm.faces[b].verts)
        max_error = 0.0
        for x in np.arange(-mid, mid + 0.1, 0.5):
            for y in (-1.74, 0, 1.74):
                hit, pt, normal, face = obj.ray_cast(
                    (min(mid - 0.0001, max(-mid + 0.0001, x)), y, grade(x) + clearance), (0, 0, -1)
                )
                assert hit and normal.z > 0.99
                if clearance < 6:
                    # Through-truss: also reject low braces above the wheel lines.
                    assert not obj.ray_cast((x, y, grade(x) + 0.01), (0, 0, 1), distance=clearance)[
                        0
                    ]
                max_error = max(max_error, abs(pt.z - grade(x)))
                assert max_error < 0.001
                assert mesh.polygons[face].material_index == slots.index("Macadam")
        stats[name] = dict(
            max_error_mm=1000 * max_error,
            triangles=count,
            solids=shells,
            size=list(obj.dimensions),
            slots=slots,
        )
        print(name, stats[name], flush=True)
        bm.free()
    files = [stem + ".fbx" for stem in stats] + ["profile.json"]
    files.extend(slot + suffix + ".png" for slot in tiles for suffix in ("", "_N", "_ORM"))
    stats["sha256"] = {
        file: hashlib.sha256((out / file).read_bytes()).hexdigest() for file in files
    }
    (out / "geometry.json").write_text(json.dumps(stats, indent=2))


if __name__ == "__main__":
    assert mid == 66
    build("EastSound", slots, ["Ashlar", "Freestone", "Macadam", "Tide"], east)
