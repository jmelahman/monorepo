"""Guide layered hair ribbons along the fused hide; keep roots and tips on one skin."""

from itertools import pairwise
from math import cos, pi, sin, tau
from random import Random

import bmesh  # ty: ignore[unresolved-import]
import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]
from mathutils.bvhtree import BVHTree  # ty: ignore[unresolved-import]
from veloverse.wildlife.cow_maps import DETAILS, maps, surface, swatches
from veloverse.wildlife.highland import Highland, ramp


class CoatedCow(Highland):
    # Without the skirt the Highland reads as a different breed, even at 35 m.
    switches_m = (15,)

    def __init__(self):
        super().__init__()
        self.paint_uv()
        self.tree = BVHTree.FromPolygons(self.points, self.faces[: self.parts["hoof"]])
        self.card_start = len(self.points)
        self.normals = []
        self.strips = []
        self.rear_strips = set()
        self.groom()

    def paint_uv(self):
        cursor = 0
        for key, start in self.parts.items():
            if key == "end":
                break
            end = list(self.parts.values())[list(self.parts).index(key) + 1]
            count = sum(map(len, self.faces[start:end]))
            old = self.uv[cursor : cursor + count]
            if key == "hide":
                new = []
                for face in self.faces[:end]:
                    # Oblique projection of the bridge onto the spare atlas tile,
                    # so fibres run up the face instead of wrapping across the nose.
                    bridge = all(self.points[j].x > 1.106 for j in face)
                    for index in face:
                        p = self.points[index]
                        if bridge:
                            u = 0.5 + p.y * 2.12
                            v = 0.54 + (p.z - p.x + 0.107) * 1.08
                            new.append(
                                ((4.04 + 0.92 * u) * 408 / 2048, 0.875 + (0.04 + 0.92 * v) / 8)
                            )
                        else:
                            new.append(((p.x + 1.1) / 2.65, (p.z + 0.04) / 1.56 * 0.75))
            else:
                i = DETAILS.index(key)
                if key not in ("horn", "nose", "dark", "lids"):
                    old = [((u * 4 % 1 - 0.04) / 0.92, (v * 4 % 1 - 0.04) / 0.92) for u, v in old]
                new = [
                    ((i % 5 + 0.04 + 0.92 * u) * 408 / 2048, 0.75 + (i // 5 + 0.04 + 0.92 * v) / 8)
                    for u, v in old
                ]
            self.uv[cursor : cursor + count] = new
            cursor += count

    def material(self):
        return surface(self.name, lambda: maps(self.name))

    def skin(self):
        super().skin()
        mesh = self.obj.data
        mesh.materials.append(surface(self.name + "Hair", lambda: swatches(self.name), True))
        for p in list(mesh.polygons)[self.parts["end"] :]:
            p.material_index = 1
        normals = [v.normal.copy() for v in list(mesh.vertices)[: self.card_start]]
        mesh.normals_split_custom_set_from_vertices(normals + self.normals)

    def reduce(self, level):
        """Thin whole locks before reducing the solid mesh. Never collapse card UVs."""
        if level not in (1, 2):
            raise ValueError(level)
        bpy.context.view_layer.objects.active = self.obj
        self.obj.select_set(True)
        bpy.ops.object.mode_set(mode="EDIT")
        bpy.ops.mesh.select_all(action="DESELECT")
        edit = bmesh.from_edit_mesh(self.obj.data)
        edit.verts.index_update()
        # Discard complete strips, including the longer curved brow locks.
        if level == 1:
            edit.verts.ensure_lookup_table()
            keep = []
            discard = []
            for i, (start, segments) in enumerate(self.strips):
                rear = start in self.rear_strips
                verts = [edit.verts[j] for j in range(start, start + 2 * (segments + 1))]
                # A third of the locks cannot close the rump. Keep two in three
                # there and widen them over the gaps.
                if (i % 3 == 1) if rear else i % 3:
                    discard += verts
                    continue
                keep.append((start, segments))
                if rear:
                    for a, b in zip(verts[::2], verts[1::2], strict=True):
                        grow = (b.co - a.co) * 0.3
                        a.co -= grow
                        b.co += grow
            self.strips = keep
        else:
            self.strips = []
            discard = list({v for f in edit.faces if f.material_index for v in f.verts})
        bmesh.ops.delete(edit, geom=discard, context="VERTS")
        for face in edit.faces:
            if not face.material_index:
                face.select_set(True)
        bmesh.update_edit_mesh(self.obj.data)
        bpy.ops.mesh.decimate(ratio=0.48 if level == 1 else 0.31)
        bpy.ops.object.mode_set(mode="OBJECT")
        self.obj.data.validate()

    def counts(self):
        mesh = self.obj.data
        hair = sum(f.material_index == 1 for f in mesh.polygons)
        assert hair == sum(n for _, n in self.strips)
        assert all(v.groups for v in mesh.vertices)
        return {"triangles": len(mesh.loop_triangles), "cards": len(self.strips)}

    def crosswise(self, root, across):
        """True for a rib lock on the rump, where rear() lays locks along the fall."""
        return across == (1, 0, 0) and root.z > 0.85 and root.x < -0.53 + 0.05 * sin(90 * root.z)

    def card(self, centres, across, normal, width, tile, bone=None):
        start = len(self.points)
        # Round the bend over the poll instead of folding each strip at a right angle.
        if bone == "head" and across == (0, 1, 0):
            root, brow, bridge, end = centres
            a = root.lerp(brow, 0.57)
            b = brow.lerp(bridge, 0.57)
            centres = [root, a, a.lerp(b, 0.5).lerp(brow, 0.63), b, bridge, end]
        segments = len(centres) - 1
        direction = Vector(across).normalized()
        normal = Vector(normal).normalized()
        flip = direction.cross(centres[-1] - centres[0]).dot(normal) < 0
        if flip:
            direction = -direction
        sway = self.rng.uniform(-0.105, 0.105)
        twist = self.rng.uniform(-0.46, 0.46)
        if self.crosswise(centres[0], across):
            return
        self.strips.append((start, segments))
        for i, c in enumerate(centres):
            t = i / segments
            axis = (direction + normal * twist * t).normalized()
            w = width * (1.05 - 0.25 * t)
            for sign in (-1, 1):
                self.points.append(c + axis * w * (0.5 * sign + sway * sin(6 * t)))
                self.weights.append(bone or self.weight(centres[0]))
                self.normals.append((normal + axis * (sign * 0.22 - twist * t)).normalized())
            if i:
                k = start + 2 * i - 2
                self.faces.append((k, k + 1, k + 3, k + 2))
                self.uv.extend(
                    [
                        (
                            (tile % 4 + 0.01 + 0.98 * u) / 4,
                            (tile // 4 + 0.005 + 0.99 * (1 - v / segments)) / 2,
                        )
                        for u, v in ((0, i - 1), (1, i - 1), (1, i), (0, i))
                    ]
                )

    def groom(self):
        rand = self.rng.uniform
        choose = self.rng.choice
        # Each row starts inside the preceding row; guide roots sample actual
        # ribs and muscles rather than laying strips over a nominal cylinder.
        for s in (-1, 1):
            # Cross the parting below the hide. Trace each side independently so
            # the locks follow the dip behind the withers and the slope of the rump.
            for i in range(102):
                x = -0.91 + 0.0188 * i + rand(-0.009, 0.009)
                drift = rand(-0.055, 0.021)
                lock = []
                for t, (y, lift) in enumerate(
                    (
                        (-0.034, -0.047),
                        (0.008, 0.015),
                        (rand(0.071, 0.124), 0.029),
                        (rand(0.159, 0.239), 0.023),
                    )
                ):
                    hit = self.tree.ray_cast((x + drift * t / 3, s * y, 1.65), (0, 0, -1), 0.67)[0]
                    if hit is None:
                        break
                    lock.append(hit + Vector((0, 0, lift + rand(-0.007, 0.007))))
                if len(lock) == 4:
                    self.card(
                        lock,
                        (1, 0, 0),
                        (0, s * 0.39, 0.92),
                        rand(0.062, 0.095),
                        choose([0, 1, 3, 4]),
                    )
            for i in range(49):
                x = -0.95 + i * 0.041
                for j in range(1, 16):
                    a = (j + rand(0.1, 0.95)) * 1.89 / 16
                    u = x + rand(-0.021, 0.021)
                    z = 0.872 + 0.167 * ramp((u - 0.55) / 0.44)
                    ray = Vector((0, s * sin(a), cos(a)))
                    p, n, _, _ = self.tree.ray_cast(Vector((u, 0, z)) + ray * 0.65, -ray)
                    if p is None or p.z < 0.487:
                        continue
                    length = rand(0.19, 0.313) if u < 0.79 else rand(0.155, 0.252)
                    drift = rand(-0.106, 0.04)
                    puff = rand(0.008, 0.036)
                    lock = []
                    for t in (0, 0.333, 0.667, 1):
                        turn = min(pi / 2, a + t * length / 0.34)
                        fall = max(0, length * t - (pi / 2 - min(pi / 2, a)) * 0.34)
                        offset = Vector(
                            (
                                t * drift,
                                s * (sin(turn) - sin(min(a, pi / 2))) * 0.32,
                                0.34 * (cos(turn) - cos(min(a, pi / 2))) - fall,
                            )
                        )
                        d = Vector((0, s * sin(turn), cos(turn)))
                        q = p + offset
                        # Lift the shaft clear of the shoulder and let the end hang.
                        hit = self.tree.ray_cast(q + d * 0.19, -d, 0.26)[0]
                        if hit is not None and (hit - q).dot(d) > 0:
                            q = hit
                        lock.append(q + d * (-0.018 + puff * sin(t * 2.22) + 0.019 * t))
                    self.card(lock, (1, 0, 0), n, rand(0.072, 0.126), choose([0, 1, 2, 3, 4, 0, 3]))
            for _ in range(104):
                x = rand(-0.87, 0.696)
                z = rand(0.516, 0.758)
                p, n, _, _ = self.tree.ray_cast((x, s * 0.6, z), (0, -s, 0), 0.54)
                if p is None:
                    continue
                self.drop(
                    p,
                    (0, s, 0),
                    rand(0.15, 0.275),
                    rand(0.071, 0.132),
                    rand(-0.094, 0.019),
                    choose([0, 1, 4, 6, 3]),
                )
            for _ in range(56):
                x = rand(0.893, 1.164)
                z = rand(1.027, 1.307)
                p, n, _, _ = self.tree.ray_cast((x, s * 0.45, z), (0, -s, 0), 0.411)
                if p is not None and not (x > 1.073 and z > 1.135):
                    self.drop(
                        p,
                        (0, s, 0),
                        rand(0.083, 0.19),
                        rand(0.053, 0.089),
                        rand(-0.062, 0.002),
                        choose([1, 3, 4, 6]),
                        "head",
                    )
            for _ in range(32):
                x = rand(1.04, 1.145)
                y = s * rand(0.058, 0.136)
                self.drop(
                    Vector((x, y, 1.301)),
                    (0.82, s * 0.56, 0),
                    rand(0.065, 0.142),
                    0.057,
                    rand(-0.051, 0.022),
                    choose([0, 1, 3]),
                    "head",
                )
            for _ in range(40):
                y = rand(0.193, 0.372)
                p = Vector(
                    (
                        1.127 - 0.62 * y,
                        s * y,
                        1.21 + 0.057 * ((y - 0.194) / 0.185) ** 2 + rand(-0.012, 0.022),
                    )
                )
                self.drop(
                    p,
                    (0.83, s * 0.57, 0),
                    rand(0.108, 0.174),
                    0.046,
                    rand(-0.023, 0.025),
                    choose([1, 2, 6]),
                    "head",
                )
            # Short feathering on the cheeks and a less uniform underbelly fringe.
            for _ in range(36):
                x = rand(1.049, 1.215)
                z = rand(1.002, 1.148)
                p, n, _, _ = self.tree.ray_cast((x, s * 0.34, z), (0, -s, 0), 0.312)
                if p is not None:
                    self.drop(
                        p,
                        (0, s, 0),
                        rand(0.048, 0.099),
                        0.043,
                        rand(-0.05, 0.014),
                        choose([1, 3, 4]),
                        "head",
                    )
            for _ in range(65):
                p, n, _, _ = self.tree.ray_cast(
                    (rand(-0.772, 0.68), s * 0.63, rand(0.5, 0.603)), (0, -s, 0), 0.61
                )
                if p is not None:
                    self.drop(
                        p,
                        (0, s, 0),
                        rand(0.12, 0.217),
                        0.093,
                        rand(-0.046, 0.021),
                        choose([0, 3, 4, 6]),
                    )
        for foot, (x, y) in self.feet.items():
            for _ in range(39):
                a = rand(0, tau)
                d = Vector((cos(a), sin(a), 0))
                z = rand(0.129, 0.534)
                c = Vector((x - 0.024, y, z))
                p = self.tree.ray_cast(c + d * 0.14, -d, 0.203)[0]
                if p is not None and (p - c).length < 0.145:
                    self.drop(
                        p,
                        d,
                        min(z - 0.034, rand(0.074, 0.146)),
                        0.061,
                        rand(-0.032, 0.031),
                        choose([1, 6, 7]),
                        foot,
                    )
        for end in (-1, 1):
            for _ in range(119):
                y = rand(-0.23, 0.23)
                z = rand(0.611, 1.067)
                p, n, _, _ = self.tree.ray_cast((1.53 * end, y, z), (-end, 0, 0), 1.01)
                if p is not None and p.x < 1.0:
                    self.drop(
                        p,
                        (end, 0, 0),
                        rand(0.181, 0.277),
                        rand(0.077, 0.127),
                        rand(-0.076, 0.078),
                        choose([0, 3, 4, 6, 1]),
                    )
        for _ in range(47):
            z = rand(0.718, 0.877)
            p = self.tree.ray_cast((1.012, rand(-0.073, 0.073), z), (-1, 0, 0), 0.36)[0]
            if p is not None:
                self.drop(
                    p, (1, 0, 0), rand(0.119, 0.23), 0.081, rand(-0.043, 0.041), choose([1, 4, 6])
                )
        # Poll parting: forward over the brow, then bend down either side of the bridge.
        for _ in range(65):
            y = rand(-0.151, 0.151)
            side = y / 0.15
            length = rand(0.227, 0.383) - 0.018 * abs(side)
            crimp = rand(-0.065, 0.065)
            arch = rand(-0.018, 0.026)
            top = 1.344 - 0.066 * side**2
            x = 1.19 - 0.065 * side**2
            self.card(
                [
                    Vector(p)
                    for p in [
                        (0.978, y * 0.62, 1.291),
                        (x - 0.096, y, top + 0.021 + arch),
                        (x + 0.001, y + crimp, top - 0.048 + arch),
                        (x + 0.092, y + crimp + 0.052 * side, top - length),
                    ]
                ],
                (0, 1, 0),
                (1, side * 0.69, 0.21),
                rand(0.034, 0.07),
                choose([0, 2, 2, 3, 4, 5]),
                "head",
            )
        for _ in range(32):
            s = choose([-1, 1])
            y = rand(0.01, 0.151) * s
            self.card(
                [
                    Vector(p)
                    for p in [
                        (0.994, y * 0.62, 1.287),
                        (1.106, y, rand(1.317, 1.357)),
                        (1.175, y * 0.97, 1.272),
                        (1.262, y * rand(0.76, 1.25), rand(1.02, 1.157)),
                    ]
                ],
                (0, 1, 0),
                (1, s * 0.41, 0.21),
                0.071,
                choose([0, 1, 4]),
                "head",
            )
        for _ in range(39):
            a = rand(0, tau)
            self.drop(
                Vector((-1.016, 0.014, rand(0.296, 0.436))),
                (cos(a), sin(a), 0),
                rand(0.162, 0.271),
                0.071,
                0.018,
                choose([6, 7]),
                "tail",
            )
        first = len(self.strips)
        self.rear()
        self.rear_strips = {start for start, _ in self.strips[first:]}

    def rear(self):
        """Lay locks back and down over the hips, then feather the tail into its tassel."""
        rng = Random(31)
        rand = rng.uniform
        hide = [f for f in self.faces[: self.parts["hoof"]] if self.points[f[0]].x < -0.39]
        area = [
            (self.points[f[1]] - self.points[f[0]])
            .cross(self.points[f[2]] - self.points[f[0]])
            .length
            for f in hide
        ]
        roots = []
        for f in rng.choices(hide, area, k=9000):
            a, b, c = (self.points[j] for j in f[:3])
            u, v = sorted((rng.random(), rng.random()))
            p = a * u + b * (v - u) + c * (1 - v)
            if p.x < -0.41 and p.z > 0.9 and all((p - q).length > 0.043 for q in roots):
                roots.append(p)
        # A few longer locks fall over the root of the tail.
        cap = [Vector((-0.71 - 0.012 * i, 0.021 * (i % 5 - 2), 1.3)) for i in range(10)]
        for p in roots + cap:
            side = 1 if p.y > 0 else -1
            step = rand(0.17, 0.27) / 3
            sweep = rand(-0.85, -0.55)
            sideways = side * rand(0.02, 0.3)
            lean = rand(-0.2, 0.06)
            lift = rand(0.015, 0.027) + (0.012 if p.z == 1.3 else 0)
            lock = []
            q, n = p, None
            for i in range(4):
                q, near = self.tree.find_nearest(q)[:2]
                # Near the tail root the nearest skin can switch to the tail tube.
                if n is None or near.dot(n) > 0.7:
                    n = near
                c = q + n * (-0.019 if not i else (lift + 0.004 * i) * (1 - 0.45 * ramp(n.z)))
                if i > 1:
                    c.z = min(c.z, lock[-1].z + 0.004)
                lock.append(c)
                # Back over the croup, but straight down the flank like the ribs.
                flank = ramp(abs(n.y) * 1.25)
                fall = Vector((sweep + (lean - sweep) * flank, sideways, -1))
                along = (fall - n * fall.dot(n)).normalized()
                if i == 1:
                    normal, across = n, n.cross(along)
                q = q + along * step
            self.card(lock, across, normal, rand(0.078, 0.122), rng.choice([0, 1, 3, 4, 0, 3, 4]))
        # Follow the bone from the tail head; locks lengthen towards the tassel.
        spine = [
            Vector(c)
            for c in (
                (-0.827, 0, 1.226),
                (-0.91, 0, 1.17),
                (-0.969, 0, 1.088),
                (-0.996, 0, 0.932),
                (-1.013, 0, 0.67),
                (-1.017, 0.01, 0.4),
                (-1.016, 0.024, 0.234),
                (-1.016, 0.024, 0.02),
            )
        ]
        reach = [0.0]
        for a, b in pairwise(spine):
            reach.append(reach[-1] + (b - a).length)

        def at(s):
            i = max(j for j in range(len(reach) - 1) if reach[j] <= max(s, 0))
            return spine[i].lerp(spine[i + 1], min(1, (s - reach[i]) / (reach[i + 1] - reach[i])))

        for row in range(20):
            s = -0.03 + 0.047 * row
            full = ramp((s - 0.4) / 0.4)
            for i in range(4):
                a = tau * (i + 0.5 * (row % 2) + rand(-0.13, 0.13)) / 4
                length = rand(0.105, 0.15) + full * rand(0.1, 0.17)
                puff = 0.007 + full * rand(0.012, 0.062)
                lock = []
                for j in range(4):
                    t = j / 3
                    c = at(s + t * length)
                    along = (at(s + t * length + 0.02) - at(s + t * length - 0.02)).normalized()
                    out = Vector((-1, 0, 0)) - along * -along.x
                    out = out.normalized() * cos(a) + Vector((0, 1, 0)) * sin(a)
                    radius = 0.023 + 0.015 * ramp((0.36 - s) / 0.3)
                    c = c + out * (radius + (puff * sin(t * 2.4) if j else -0.008))
                    if row < 3:
                        # The bone starts above the skin; seat these on the tail head.
                        q, n, _, gap = self.tree.find_nearest(c)
                        c = q + n * (min(gap, 0.026) if j else -0.012)
                    lock.append(c)
                    if j == 1:
                        normal, across = out, out.cross(along)
                self.card(
                    lock,
                    across,
                    normal,
                    rand(0.052, 0.07) + 0.03 * full,
                    rng.choice([0, 2, 3, 4] if row < 11 else [0, 1, 3, 6]),
                    "tail",
                )

    def drop(self, p, normal, length, width, lean, tile, bone=None):
        normal = Vector(normal)
        axis = Vector((-normal.y, normal.x, 0))
        bow = self.rng.uniform(0.016, 0.05) * min(1, length / 0.229)
        self.card(
            [
                p
                + normal * (bow * sin(t * 2.14) - 0.011)
                + t * (axis * lean + Vector((0, 0, -length)))
                for t in (0, 0.333, 0.667, 1)
            ],
            axis,
            normal,
            width,
            tile,
            bone,
        )


class Calf(CoatedCow):
    species = "Calf"
    stride_m = 0.5

    def horns(self):
        pass

    def shape(self, p):
        # Keep the skull broad and domed, shorten the nasal bridge and lengthen
        # the cannon bones relative to a shallow, still narrow rib cage.
        x, y, z = p
        face = ramp((x - 0.79) / 0.24)
        return Vector(
            (
                0.565 * x - 0.165 * max(x - 1.12, 0),
                y * (0.53 + 0.16 * face + 0.055 * ramp((0.69 - z) / 0.25)),
                0.52 * z + 0.105 * ramp(z / 0.64) + 0.064 * face * (z - 1.04),
            )
        )

    def card(self, centres, across, normal, width, tile, bone=None):
        root = centres[0]
        puff = Vector(normal).normalized() * ramp((root.z - 0.43) / 0.25)
        if bone != "tail":
            centres = [
                root.lerp(c, 0.63) + puff * (0.027 * sin(i * 0.88)) for i, c in enumerate(centres)
            ]
        super().card(centres, across, normal, width * 1.08, tile, bone)

    def pose(self, clip, t):
        pose = super().pose(clip, t)
        if clip in ("Look", "Graze"):
            (r, p, y), _ = pose["neck"]
            pose["neck"] = ((r, 1.16 * p, y), (0, 0, -0.027 * ramp(p / 1.3)))
        if clip == "Chew":
            pose["body"] = ((0, 0, 0), (0, 0, -0.196 + 0.002 * sin(t)))
            for i in range(4):
                pose[f"foot{i}"] = (
                    (0, -1.37, 0),
                    (0.082, 0.018 if i in (0, 3) else -0.018, 0.0376),
                )
        return pose
