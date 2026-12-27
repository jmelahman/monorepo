"""Wave-cut fin. Coordinates in metres, local sea level 3 m above the bed."""

import json
import sys
from pathlib import Path

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]


def noise(x, y, z, seed):
    """Trilinear lattice with a shared origin across grid chunks."""
    rng = np.random.default_rng(seed)
    grid = rng.standard_normal((128, 128, 128), dtype=np.float32)
    a, b, c = [np.floor(t).astype(np.int32) for t in (x, y, z)]
    u, v, w = [(t - i).astype(np.float32) for t, i in zip((x, y, z), (a, b, c), strict=True)]

    def plane(k):
        def row(j):
            return (
                grid[a % 128, j % 128, k % 128] * (1 - u)
                + grid[(a + 1) % 128, j % 128, k % 128] * u
            )

        return row(b) * (1 - v) + row(b + 1) * v

    return plane(c) * (1 - w) + plane(c + 1) * w


def bedding(x, y, z):
    return (
        z
        - 0.19 * x
        + 0.09 * y
        + 0.27 * np.sin(0.31 * x + 0.15 * y)
        + 0.11 * np.sin(0.68 * y - 0.39 * x)
    )


def field(x, y, z):
    # A dipping stack of ledges truncated by two joint families. Hard beds
    # stand proud; the smaller splits splay in the upper, unloaded rock.
    bed = bedding(x, y, z)
    n = noise(x / 4, y / 4, z / 4, 7)
    grit = noise(x / 0.84, y / 0.84, z / 0.84, 3)
    b = bed + 0.13 * grit
    beds = noise(b * 0.68, 0, 0, 6)
    strike = x + 0.19 * y + 0.095 * z + 0.09 * n + 0.045 * grit
    # The main fault steps sideways at bed boundaries; intact beds bridge it.
    throw = np.floor((bed + 0.09 * grit) / 3.3)
    strike = strike + 0.42 * np.sin(throw * 1.74)
    joints = np.minimum.reduce(
        [abs(strike - k) for k in (-30, -24, -21, -15, -13, -7, -3, 4, 11, 14, 19, 23, 30)]
    )
    across = abs((y - 0.33 * x + 0.17 * z + 0.23 * n + 2) % 6.7 - 3.35)
    split = np.maximum(0, 1 - joints * 1.9) * np.clip(1.41 + 0.019 * z + 0.75 * n, 0.3, 3)
    split += np.maximum(0, 0.48 - across) * 2.65
    ledge = 0.25 * beds + 0.17 * np.tanh(6 * np.sin(b * 2.12 + 0.7 * beds)) + 0.16 * grit
    # Asymmetric cap, buttress and detached-looking narrow southern pier.
    u = x + 0.24 * y + 0.15 * n
    crest = np.interp(
        u,
        [-35, -31, -27, -24, -21, -15, -13, -10, -4, 3, 7, 14, 18, 22, 25, 31],
        [3, 10, 23, 26, 28, 29, 31, 31, 25, 23, 22, 23, 21, 19, 7, 2],
    ).astype(np.float32)
    center = 0.12 * x + 1.35 * np.sin(x * 0.24) + 0.09 * z
    fault = np.interp(
        strike,
        [-30, -24, -21, -15, -13, -7, -3, 4, 11, 14, 19, 23, 30],
        [1, -1, 2, -1, 2, 0, -2, 0, 1, -2, 1, -2, 1],
    )
    # The deep cleft on the high buttress dies out in two hard beds.
    bridge = np.clip(1 - abs(strike + 15.4) / 3.1, 0, 1)
    fault += bridge * np.interp(
        bed, [6, 8, 12, 13, 17, 18, 21, 22, 24, 26], [0, 1.8, 1.8, 0, 0, 2.4, 2.4, 0, 0, 0.8]
    )
    # Recess individual blocks instead of cutting a continuous second slot.
    for line, bottom, top, slope in [
        (-21, 6, 19, 0.12),
        (-9, 13, 25, -0.18),
        (-5, 20, 28, 0.08),
        (17, 7, 18, -0.12),
    ]:
        cut = abs(strike - line + slope * (bed - bottom))
        fault -= np.clip(np.minimum(bed - bottom, top - bed), 0, 1) * np.clip(
            (1.12 - cut) * 2.5, 0, 1.55
        )
    width = 10.4 - 0.084 * z - 0.085 * x + fault + 0.38 * np.sign(np.sin(0.74 * strike + 0.19 * n))
    notch = np.exp(-(((z - 0.8) / 1.6) ** 2)) * np.clip(2 + 0.09 * x, 1, 4)
    wall = np.maximum(abs(y - center) - width, abs(x + 0.12 * y + 2) - 30 + 0.12 * z)
    wall = np.maximum(wall, (abs(x + 2) + abs(y - center) * 0.69 - 33 + 0.24 * z) * 0.85)
    # Opposed wave caves meet under a resistant roof, not an extruded arc.
    throat = x - 1.3 + 0.21 * y + 0.04 * z
    cave = np.minimum(10.4 - 0.19 * z + 0.14 * y - abs(throat), 18.1 - 0.98 * abs(throat + 1) - z)
    cave = np.minimum(cave, 15.9 - 0.19 * y - z)
    shell = np.maximum.reduce(
        [np.maximum(wall, x - 21.5 + 0.02 * z) + notch, cave + notch * 0.61, z - crest]
    )
    # Joint-bounded chips: differential loss of whole plates across the face.
    chips = noise(np.floor(strike * 0.82), np.floor(across), np.floor(b * 0.63), 91)
    shell += 0.18 * np.clip(chips, -1.6, 1.6) + 0.10 * grit
    split *= np.clip(0.56 + 0.63 * np.sin(throw * 2.1 + x * 0.31), 0.07, 1)
    split *= np.clip(0.68 + 0.62 * noise(x / 6, y / 6, z / 7, 14), 0.08, 1.26)
    shell += (
        split * np.clip((abs(y - center) - width + 4) * 0.32, 0.12, 1)
        - ledge
        - 0.27 * n
        - 0.11 * noise(x / 2, y / 2, z / 2, 42)
    )
    # Fallen joint blocks with oblique break planes, rooted below low water.
    for a, d, r, h, t in [
        (-28, -8, 5, 5, 0.32),
        (-23, -13, 3, 3, -0.62),
        (-19, -14, 3.3, 5, 0.29),
        (-16, -15, 2, 2, -0.83),
        (-14, -13, 2.2, 2.9, -0.32),
        (-12, -11, 3.8, 4, -0.46),
        (-8, -9, 2, 1, 0.45),
        (21, -6, 4.4, 5.2, 0.42),
        (25, -4, 3, 2.8, -0.67),
        (26, 3, 3.4, 3, 0.27),
        (29, 1, 1.6, 1.45, -0.58),
        (27, -2, 1.7, 1.6, 0.44),
        (25, -6, 1.55, 1.3, 0.76),
        (23, -9, 1.6, 1.1, -0.41),
        (29, 5, 1.28, 0.96, 0.4),
        (24, 7, 1.84, 1.85, 0.72),
        (-24, -15, 1.58, 1.3, -0.26),
        (-21, -16, 1.65, 1.9, 0.51),
        (-17, -16, 1.45, 0.9, -0.21),
        (16, 9, 4, 5, -0.28),
        (12, 10, 2, 2, 0.38),
        (28, 7, 1.65, 1.9, -0.67),
        (26, 9, 1.12, 0.77, 0.21),
        (30, -1.6, 1.43, 1.25, 0.37),
        (29.1, -4, 1.12, 0.89, -0.31),
        (-26, -15.3, 1.16, 1.5, 0.32),
        (-22.9, -17, 1.15, 0.87, -0.52),
        (-19, -16.5, 1.05, 1.1, -0.42),
        (-22, 8, 5, 6, 0.51),
        (-15, 11, 3, 2, 0.28),
    ]:
        p = x - a + t * (y - d) + 0.16 * z
        q = y - d - t * (x - a)
        block = np.maximum(np.maximum(abs(p) - r, abs(q) - r * 0.83), z - h + 0.32 * p - 0.15 * q)
        block = np.maximum(block, abs(p + 0.8 * q) - 1.29 * r)
        shell = np.minimum(shell, block - 0.08 * grit + 0.11 * chips)
    # Keep the outer rubble joined to a submerged platform under each foot.
    shelf = np.minimum(
        np.maximum(abs(x - 23) - 8.2, abs(y) - 10.4), np.maximum(abs(x + 20) - 9, abs(y + 12) - 6)
    )
    shell = np.minimum(shell, np.maximum(shelf, z + 1.08))
    return np.maximum(shell, -z - 3)


def surface():
    """Surface nets: one vertex per cut cell; quads around sign-changing edges."""
    step = 0.32
    origin = np.array([-38, -22, -5])
    axes = [
        np.arange(lo, hi, step, dtype=np.float32)
        for lo, hi in zip(origin, (35, 22, 37), strict=True)
    ]
    x, y, z = np.ix_(*axes)
    values = np.concatenate([field(chunk, y, z) for chunk in np.array_split(x, 12)])
    for i in range(3):
        values = 0.78 * values + 0.11 * (np.roll(values, 1, i) + np.roll(values, -1, i))
    # Break off spurs without a supporting core. A grey-scale opening on
    # the solid removes paper-thin plate remnants before meshing.
    core = values
    for op in (np.maximum, np.minimum):
        for i in range(3):
            core = op.reduce([np.roll(core, k, i) for k in range(-2, 3)])
    values = np.maximum(values, core - 0.075)
    inside = values < 0
    indices = np.arange(values.size).reshape(values.shape)
    strides = np.array([values.shape[1] * values.shape[2], values.shape[2], 1])
    faces = []
    samples = []
    for i in range(3):
        ends = indices.take(range(1, values.shape[i]), axis=i)
        ends = ends[np.diff(inside, axis=i)]
        starts = ends - strides[i]
        a, b = np.roll(strides, -i)[1:]
        ring = starts[:, None] - [0, a, a + b, b]
        ring[inside.flat[ends]] = ring[inside.flat[ends], ::-1]
        faces.append(ring)
        pos = np.array(np.unravel_index(starts, values.shape), float).T
        pos[:, i] += values.flat[starts] / (values.flat[starts] - values.flat[ends])
        samples.append(pos)
    _, inverse = np.unique(np.vstack(faces).ravel(), return_inverse=True)
    hits = np.vstack(samples).repeat(4, axis=0)
    points = np.stack([np.bincount(inverse, v) / np.bincount(inverse) for v in hits.T], axis=1)
    mesh = bpy.data.meshes.new("Fin")
    mesh.from_pydata(
        (points * step + origin + [0, 0, 3]).tolist(), [], inverse.reshape(-1, 4).tolist()
    )
    obj = bpy.data.objects.new("Fin", mesh)
    bpy.context.collection.objects.link(obj)
    bpy.context.view_layer.objects.active = obj
    obj.select_set(True)
    # Resolve ambiguous diagonal cells, then discard disconnected chips.
    mesh.remesh_voxel_size = 0.245
    bpy.ops.object.voxel_remesh()
    bm = bmesh.new()
    bm.from_mesh(obj.data)
    todo = [min(bm.verts, key=lambda v: v.co.z)]
    while todo:
        v = todo.pop()
        if not v.tag:
            v.tag = True
            todo.extend(e.other_vert(v) for e in v.link_edges)
    bmesh.ops.delete(bm, geom=[v for v in bm.verts if not v.tag], context="VERTS")
    bmesh.ops.recalc_face_normals(bm, faces=list(bm.faces))
    bm.to_mesh(obj.data)
    bm.free()
    for v in obj.data.vertices:
        if v.co.z < 0.25:
            v.co.z = 0
    return obj


def joint_blocks(obj):
    """Shear ledges along strike; cross joints cut both end faces too."""
    mesh = obj.data
    pos = np.empty((len(mesh.vertices), 3), "f")
    mesh.vertices.foreach_get("co", pos.ravel())
    x, y, z = pos.T.copy()
    bed = bedding(x, y, z - 3)
    for i, u in enumerate((y - 0.29 * x + 0.12 * z, x + 0.19 * y + 0.095 * z)):
        # Offset successive bed packages rather than cutting continuous slots.
        k = np.floor((bed + 0.09 * np.sin(u * 1.6) + 0.28 * np.sin(u * 0.71)) / 3.6)
        a = u + 0.27 * np.sin(2.4 * k)
        cuts = np.cumsum(np.random.default_rng(33 + i).uniform(0.78, 3.24, 65)) - 55
        j = np.searchsorted(cuts, a)
        edge = np.minimum(a - cuts[j - 1], cuts[j] - a)
        loss = noise(j, k, 0, 86 + i).clip(-1.2, 1.2)
        depth = 0.13 * loss - 0.15 * np.maximum(0, 1 - edge / 0.33)
        # Do not shift the pivot or make a seam down the centre of the vault.
        pos[:, i] += depth * np.tanh(pos[:, i] * 0.3) * np.clip(z * 0.48, 0, 1)
    mesh.vertices.foreach_set("co", pos.ravel())
    mesh.update()


def unwrap(obj, out):
    # Share one unique, padded atlas down the collapse chain.
    bpy.ops.object.mode_set(mode="EDIT")
    bpy.ops.mesh.select_all(action="SELECT")
    bpy.ops.uv.smart_project(
        angle_limit=1.13, island_margin=0.105, margin_method="ADD", rotate_method="AXIS_ALIGNED_Y"
    )
    bpy.ops.object.mode_set(mode="OBJECT")
    mesh = obj.data
    mesh.calc_tangents()

    def corners(items, key, n):
        buf = np.empty((len(items), n), "f")
        items.foreach_get(key, buf.ravel())
        return buf.reshape(-1, 3, n)

    ids = np.empty(len(mesh.loops), "i")
    mesh.loops.foreach_get("vertex_index", ids)
    points = np.array([v.co[:] for v in mesh.vertices], "f")[ids].reshape(-1, 3, 3)
    np.savez(
        out / "target.npz",
        points=points,
        uv=corners(mesh.uv_layers.active.data, "uv", 2),
        normals=corners(mesh.loops, "normal", 3),
        tangent=corners(mesh.loops, "tangent", 3),
        sign=corners(mesh.loops, "bitangent_sign", 1),
    )


def export(out, obj):
    bpy.ops.export_scene.fbx(
        filepath=str(out / (obj.name + ".fbx")),
        use_selection=True,
        axis_forward="Y",
        axis_up="Z",
        apply_scale_options="FBX_SCALE_ALL",
        mesh_smooth_type="FACE",
        bake_anim=False,
        colors_type="LINEAR",
    )
    return {
        "triangles": len(obj.data.loop_triangles),
        "size_m": list(obj.dimensions),
        "slots": ["Limestone"],
    }


def recover_tips(mesh, reference):
    """Keep isolated chips that quadric collapse traded for flatter wall detail."""
    from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]

    tree = BVHTree.FromPolygons(
        [v.co for v in mesh.vertices], [p.vertices[:] for p in mesh.polygons], all_triangles=True
    )
    offsets = {}
    for point in reference:
        hit, _, face, distance = tree.find_nearest(point)
        if distance <= 0.55:
            continue
        delta = (point - hit) * (1 - 0.52 / distance)
        for index in mesh.polygons[face].vertices:
            if index not in offsets or delta.length > offsets[index].length:
                offsets[index] = delta
    for index, delta in offsets.items():
        mesh.vertices[index].co += delta


def build(out):
    out.mkdir(exist_ok=True, parents=True)
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.data.materials.new("Limestone")
    obj = surface()
    joint_blocks(obj)
    obj.data.materials.append(bpy.data.materials["Limestone"])
    stats = {"sea_level_m": 3}
    reference = []
    for level, budget in enumerate((59800, 14900, 3980)):
        obj.name = "SeaArch" + (f"_LOD{level}" if level else "")
        mod = obj.modifiers.new("Simplify", "DECIMATE")
        mod.ratio = budget / len(obj.data.loop_triangles)
        mod.use_collapse_triangulate = True
        bpy.ops.object.modifier_apply(modifier=mod.name)
        mesh = obj.data
        if level == 2:
            recover_tips(mesh, reference)
        for v in mesh.vertices:
            v.co.z = max(v.co.z, 0)
        mesh.update()
        mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))
        if not level:
            unwrap(obj, out)
            reference = [v.co.copy() for v in mesh.vertices]
        stats[obj.name] = export(out, obj)
    (out / "geometry.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    build(Path(sys.argv[sys.argv.index("--") + 1]))
