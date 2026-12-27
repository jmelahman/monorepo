"""Wave-cut fin. Coordinates in metres, local sea level 3 m above the bed."""

import hashlib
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
        + 0.37 * np.sin(0.31 * x + 0.15 * y)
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
    width = 10.4 - 0.084 * z - 0.085 * x + fault + 0.51 * np.sign(np.sin(0.74 * strike + 0.19 * n))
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
    shell += 0.33 * np.clip(chips, -1.6, 1.6) + 0.23 * grit
    split *= np.clip(0.68 + 0.62 * noise(x / 6, y / 6, z / 7, 14), 0.08, 1.26)
    shell += (
        split * np.clip((abs(y - center) - width + 4) * 0.32, 0.12, 1)
        - ledge
        - 0.37 * n
        - 0.28 * noise(x / 2, y / 2, z / 2, 42)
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
        (26, 3, 4, 3, 0.27),
        (16, 9, 4, 5, -0.28),
        (12, 10, 2, 2, 0.38),
        (-22, 8, 5, 6, 0.51),
        (-15, 11, 3, 2, 0.28),
    ]:
        p = x - a + t * (y - d) + 0.16 * z
        q = y - d - t * (x - a)
        block = np.maximum(np.maximum(abs(p) - r, abs(q) - r * 0.83), z - h + 0.32 * p - 0.15 * q)
        block = np.maximum(block, abs(p + 0.8 * q) - 1.29 * r)
        shell = np.minimum(shell, block - 0.29 * grit - 0.13 * n + 0.17 * chips)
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


def finish(obj):
    mesh = obj.data
    for vertex in mesh.vertices:
        vertex.co.z = max(0, vertex.co.z)
    mesh.update()
    points = np.array([v.co[:] for v in mesh.vertices])
    normals = np.array([v.normal[:] for v in mesh.vertices])
    weights = normals**6
    weights /= weights.sum(axis=1, keepdims=True)
    x, y, z = points.T
    z = z - 3
    bed = bedding(x, y, z)
    # Damp splash band and broad iron-stained beds modulate fine grain.
    tone = 0.59 + 0.046 * noise(0.72 * bed, 0, 0, 6) + 0.08 * noise(x / 4, y / 4, z / 4, 7)
    tone *= 0.41 + 0.59 * np.clip((z - 0.78 + 0.27 * np.sin(x * 1.5)) * 0.64, 0, 1)
    attr = mesh.color_attributes.new(name="Stone", type="FLOAT_COLOR", domain="POINT")
    attr.data.foreach_set(
        "color", np.column_stack((weights, tone.clip(0.12, 1))).astype("f").ravel()
    )
    ids = np.array([loop.vertex_index for loop in mesh.loops])
    for axis, (u, v) in enumerate(((y, z), (x, z), (x, y))):
        uv = mesh.uv_layers.new(name=f"Plane{axis}")
        coords = np.column_stack((u, v - 0.19 * u))
        uv.data.foreach_set("uv", (0.5 + coords[ids] / 80).astype("f").ravel())
    mesh.materials.append(bpy.data.materials["Limestone"])
    mesh.set_sharp_from_angle(angle=0.31)
    mesh.polygons.foreach_set("use_smooth", np.ones(len(mesh.polygons), bool))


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


def build(out):
    out.mkdir(exist_ok=True, parents=True)
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.data.materials.new("Limestone")
    obj = surface()
    stats = {"sea_level_m": 3, "texture_span_m": 80}
    files = []
    for level, budget in enumerate((59800, 14900, 3980)):
        obj.name = "SeaArch" + (f"_LOD{level}" if level else "")
        mod = obj.modifiers.new("Simplify", "DECIMATE")
        mod.ratio = budget / len(obj.data.loop_triangles)
        mod.use_collapse_triangulate = True
        bpy.ops.object.modifier_apply(modifier=mod.name)
        raw = obj.data
        obj.data = raw.copy()
        finish(obj)
        stats[obj.name] = export(out, obj)
        files.append(obj.name + ".fbx")
        obj.data = raw
    files.append("Grain.png")
    stats["texture_bytes"] = (out / "Grain.png").stat().st_size
    stats["sha256"] = {
        name: hashlib.sha256((out / name).read_bytes()).hexdigest() for name in files
    }
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")


if __name__ == "__main__":
    build(Path(sys.argv[sys.argv.index("--") + 1]))
