"""Harbour saloon. Dimensions in mm, +Y nose, +X outboard on the right wheel."""

import itertools
import json
import sys
from math import cos, exp, pi, sin, sqrt
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
from mathutils import Vector  # ty: ignore[unresolved-import]

# Linear reflectance. Trim and wheel each use one section: RGB albedo, A roughness.
PAINT = "Paint"
GLASS = "Glass"
HEAD = "Head"
TAIL = "Tail"
BLACK = (0.004, 0.005, 0.007, 0.36)
SEAL = (0.009, 0.011, 0.013, 0.64)
CLOTH = (0.036, 0.032, 0.031, 0.84)
CHROME = (0.56, 0.61, 0.64, 0.19)
GUN = (0.096, 0.112, 0.129, 0.3)
RUBBER = (0.012, 0.013, 0.014, 0.57)
WHITE = (0.72, 0.79, 0.81, 0.28)
AMBER = (0.94, 0.24, 0.014, 0.29)
HUB = 343
AXLES = (-1380, 1380)
TRACK = 792
END = 2020


def material(name):
    m = bpy.data.materials.new(name)
    m.use_nodes = True
    nodes = m.node_tree.nodes
    p = nodes.get("Principled BSDF")

    def setval(key, val):
        p.inputs[key].default_value = val

    if name in ("Wheel", "Trim"):
        vc = nodes.new("ShaderNodeVertexColor")
        vc.layer_name = "Finish"
        link = m.node_tree.links.new
        link(vc.outputs[0], p.inputs["Base Color"])
        link(vc.outputs[1], p.inputs["Roughness"])
        test = nodes.new("ShaderNodeMath")
        test.operation = "LESS_THAN"
        test.inputs[1].default_value = 0.32
        link(vc.outputs[1], test.inputs[0])
        link(test.outputs[0], p.inputs["Metallic"])
    elif name == PAINT:
        tint = nodes.new("ShaderNodeRGB")
        tint.name = tint.label = "Tint"
        tint.outputs[0].default_value = (0.068, 0.184, 0.249, 1)
        m.node_tree.links.new(tint.outputs[0], p.inputs["Base Color"])
        setval("Metallic", 0.58)
        setval("Roughness", 0.248)
        setval("Coat Weight", 0.62)
        setval("Coat Roughness", 0.095)
    elif name == GLASS:
        setval("Base Color", (0.52, 0.66, 0.68, 1))
        setval("Roughness", 0.055)
        setval("IOR", 1.46)
        # Thin sheet: transmit without bending the view of the cabin.
        mix = nodes.new("ShaderNodeMixShader")
        clear = nodes.new("ShaderNodeBsdfTransparent")
        clear.inputs[0].default_value = (0.56, 0.64, 0.65, 1)
        mix.inputs[0].default_value = 0.86
        setval("Metallic", 1)
        link = m.node_tree.links.new
        link(p.outputs[0], mix.inputs[1])
        link(clear.outputs[0], mix.inputs[2])
        link(mix.outputs[0], nodes.get("Material Output").inputs[0])
    else:
        color = (0.75, 0.89, 1, 1) if name == HEAD else (0.53, 0.005, 0.009, 1)
        setval("Base Color", color)
        setval("Emission Color", color)
        setval("Emission Strength", 1.5 if name == HEAD else 0.48)
        setval("Coat Weight", 0.75)
        setval("Roughness", 0.2)
    return m


def span(a, b, n):
    return [a + (b - a) * i / n for i in range(n + 1)]


def mix(a, b, t):
    return a + (b - a) * t


def curve(keys, x):
    """Cubic with shared tangent at each station."""
    for i, ((a, p), (b, q)) in enumerate(itertools.pairwise(keys)):
        if x <= b:
            c, r = keys[max(0, i - 1)]
            d, s = keys[min(len(keys) - 1, i + 2)]
            t = (x - a) / (b - a)
            return mix(p, q, t * t * (3 - 2 * t)) + (b - a) * t * (1 - t) * (
                (1 - t) * (q - r) / (b - c) - t * (s - p) / (d - a)
            )
    return keys[-1][1]


class Mesh:
    def __init__(self, slots):
        self.slots = slots
        self.v = []
        self.f = []
        self.info = []
        self.paint_vertices = {}

    def grid(self, mat, us, vs, point, flip=False, smooth=True):
        # Match painted patch boundaries so the highlights flow through them.
        prev = []
        for j, v in enumerate(vs):
            row = []
            for i, u in enumerate(us):
                pos = tuple(x * 0.001 for x in point(u, v))
                k = len(self.v)
                if mat == PAINT:
                    k = self.paint_vertices.setdefault(tuple(round(x, 7) for x in pos), k)
                if k == len(self.v):
                    self.v.append(pos)
                row.append(k)
                if i and j:
                    face = tuple(dict.fromkeys((prev[i - 1], prev[i], k, row[i - 1])))
                    if len(face) >= 3:
                        self.f.append(face[::-1] if flip else face)
                        self.info.append((mat, smooth))
            if j == 0:
                first = row
            prev = row
        return first, prev

    def finish(self, name):
        mesh = bpy.data.meshes.new(name)
        mesh.from_pydata(self.v, [], self.f)
        for slot in self.slots:
            mesh.materials.append(bpy.data.materials[slot])
        colors = mesh.color_attributes.new(name="Finish", type="FLOAT_COLOR", domain="CORNER")
        for poly, (mat, smooth) in zip(mesh.polygons, self.info, strict=True):
            poly.use_smooth = smooth
            if isinstance(mat, str):
                poly.material_index = self.slots.index(mat)
            else:
                for i in poly.loop_indices:
                    colors.data[i].color = mat
        mesh.update()
        assert not mesh.validate()
        obj = bpy.data.objects.new(name, mesh)
        bpy.context.collection.objects.link(obj)
        return obj


def tube(mat, points, r, n=6):
    if lod:
        n = min(n, 5 if lod == 1 else 4)
        if len(points) > 8:
            points = [*points[: -1 : lod + 1], points[-1]]
    path = list(map(Vector, points))
    rings = []
    axis = None
    for i, p in enumerate(path):
        t = (path[min(i + 1, len(path) - 1)] - path[max(0, i - 1)]).normalized()
        if axis is None:
            axis = t.orthogonal()
        b = t.cross(axis).normalized()
        axis = b.cross(t)
        rings.append([p + r * (cos(a) * axis + sin(a) * b) for a in span(0, 2 * pi, n)])
    first, last = model.grid(mat, range(n + 1), range(len(path)), lambda i, j: rings[j][i])
    for cap in (first[:-1][::-1], last[:-1]):
        model.f.append(tuple(cap))
        model.info.append((mat, False))


def oval(mat, center, radii, n=16, power=1):
    n = max(6, n // (lod + 1))

    def signed(x):
        return abs(x) ** power * (1 if x > 0 else -1)

    def pt(a, b):
        return [
            p + r * signed(x)
            for p, r, x in zip(
                center, radii, (cos(a) * cos(b), sin(a) * cos(b), sin(b)), strict=True
            )
        ]

    model.grid(mat, span(0, 2 * pi, n), span(-pi / 2 + 0.001, pi / 2 - 0.001, n // 2), pt)


def belt(y):
    return 952 - 0.028 * y - 0.000043 * max(0, y - 740) ** 2


def side(y, z):
    # Rolled sill, hollow below the swage, and shoulder turning into the belt.
    h = belt(y)
    u = min(z, 738)
    x = curve(
        [(155, 844), (207, 883), (258, 890), (288, 882), (420, 888), (632, 908), (738, 907)], u
    )
    if z > 738:
        x = curve(
            [(0, 907), (0.35, 905), (0.46, 911), (0.53, 912), (0.82, 888), (1, 822)],
            (z - 738) / (h - 738),
        )
    return (
        x
        + 22 * exp(-(((abs(y) - 1380) / 365) ** 2)) * min(1, (h - z) / 110)
        - 0.000024 * max(0, abs(y) - 1550) ** 2
    )


def deck(y, u):
    h = belt(y)
    return (
        side(y, h) * u,
        y,
        h + (1 - u * u) * 44 + 13 * exp(-(((abs(u) - 0.81) / 0.102) ** 2)) * (1 - abs(u) ** 12),
    )


LOWER = [155, 176, 202, 225, 245, 258, 277, 288, 315, HUB]
SHOULDER = [0, 0.17, 0.35, 0.41, 0.46, 0.53, 0.62, 0.72, 0.82, 0.9, 0.96, 1]


def waist():
    return [HUB, 362, 398, 438, 462, 485, 525, 560, 605, 632, 670, 700, 738][:: [1, 2, 3][lod]]


def flanks(s):
    def pt(y, z, off=0):
        return (s * (side(y, z) + off), y, z)

    # Circular arch spring lines continue vertically into the sills.
    ys = []
    r = 384
    for a, b in [(-END, -1380 - r), (-1380 + r, 1380 - r), (1380 + r, END)]:
        run = span(a, b, max(3, round((b - a) / step)))
        ys += run
        model.grid(
            PAINT,
            run,
            LOWER[:-1] + waist(),
            pt,
            s < 0,
        )
    for cy in AXLES:
        angles = span(-pi / 2, pi / 2, [40, 24, 14][lod])
        arc = [(cy + r * sin(a), HUB + r * cos(a)) for a in angles]
        ys.extend(y for y, z in arc[1:-1])
        edge = [(cy - r, 155), (cy - r, 250), *arc, (cy + r, 250), (cy + r, 155)]
        model.grid(
            PAINT,
            arc,
            waist(),
            lambda p, z: pt(p[0], mix(p[1], 738, (z - HUB) / (738 - HUB))),
            s < 0,
        )
        model.grid(SEAL, edge, [0, 1], lambda p, t: (s * mix(side(*p), 620, t), *p), s < 0)
        model.grid(BLACK, edge, [0, 1], lambda p, t: (s * 620, p[0], mix(p[1], 150, t)), s > 0)
        tube(PAINT, [pt(*p) for p in edge], 10)
        tube(SEAL, [pt(*p, -5) for p in edge], 8)
    ys.sort()
    model.grid(
        PAINT,
        ys,
        SHOULDER,
        lambda y, t: pt(y, mix(738, belt(y), t)),
        s < 0,
    )
    if lod < 2:
        for line in [
            [(947, 0), (950, 0.55), (902, 1)],
            [(-182, 0), (-202, 0.48), (-230, 1)],
            [(-919, 0), (-934, 0.38), (-985, 0.59), (-1160, 0.79), (-1240, 1)],
        ]:
            path = []
            for (a, low_z), (b, h) in itertools.pairwise(line):
                for t in span(0, 1, 16)[:-1]:
                    y = mix(a, b, t)
                    path.append(pt(y, mix(217, belt(y), mix(low_z, h, t)), 1))
            path.append(pt(line[-1][0], belt(line[-1][0]), 1))
            tube(BLACK, path, 3.3)
        tube(GUN, [pt(y, 230, 2) for y in span(-992, 992, 24)], 6)
        for y in (-941, -40):
            z = belt(y) - 119
            x = side(y, z)
            oval(SEAL, (s * x, y, z), (5, 98, 21), 16, 0.65)
            oval(PAINT, (s * (x + 9), y, z + 3), (16, 93, 13), 16, 0.58)
            tube(CHROME, [(s * (x + 24), j, z + 5) for j in (y - 70, y + 70)], 2.8)


# Cabin and glazing share a boundary; no body underneath the glass.
ROOF = [
    (-1640, 0),
    (-1460, 85),
    (-920, 374),
    (-660, 450),
    (-260, 483),
    (160, 471),
    (385, 415),
    (800, 189),
    (1120, 0),
]


def cabin(y, t, s):
    rise = curve(ROOF, y)
    z = belt(y) + t * rise
    return (
        s * (side(y, belt(y)) - t * (min(49, rise * 0.42) + rise * 0.236) + 11 * sin(t * pi)),
        y,
        z,
    )


def top(y, u):
    x, _, z = cabin(y, 1, 1)
    offset = deck(y, u)[2] - belt(y)
    crown = mix(offset, (1 - u * u) * 53, min(1, (z - belt(y)) / 130))
    return (u * x, y, z + crown)


def greenhouse():
    stations = [-1640, -1430, -1220, -1110, -920, -280, -170, 310, 890, 990, 1120]
    upper = [1, 1, 0.47, 0.69, 0.86, 0.918, 0.915, 0.90, 0.55, 1, 1]
    for s in (-1, 1):

        def pane(y, t, sign=s):
            return cabin(y, t, sign)

        for i, (a, b) in enumerate(itertools.pairwise(stations)):
            ys = span(a, b, max(3, round((b - a) / step)))
            if i in (0, 1, 8, 9):
                model.grid(PAINT, ys, span(0, 1, 6), pane, s < 0)
                continue

            def height(y, index=i):
                return mix(
                    upper[index],
                    upper[index + 1],
                    (y - stations[index]) / (stations[index + 1] - stations[index]),
                )

            for low, high, mat in [
                (lambda y: 0, lambda y: 0.055, BLACK),
                (lambda y: 0.055, height, BLACK if i == 5 else GLASS),
                (height, lambda y: 1, PAINT),
            ]:
                model.grid(
                    mat,
                    ys,
                    span(0, 1, 5),
                    lambda y, t, lo=low, hi=high: pane(y, mix(lo(y), hi(y), t)),
                    s < 0,
                )
            tube(BLACK, [pane(y, height(y)) for y in ys], 14)
            if lod < 2:
                tube(CHROME, [pane(y, height(y)) for y in ys], 15)
            tube(CHROME, [pane(y, 0.025) for y in ys], 9)
        for y, h in [(-1220, 0.47), (-280, 0.92), (-170, 0.92), (890, 0.55)]:
            tube(BLACK, [pane(y, t) for t in span(0, h, 8)], 13)
        oval(BLACK, (s * 828, 755, 1010), (87, 59, 31), 12, 0.68)
        oval(BLACK, (s * 958, 746, 1052), (121, 73, 53), 16, 0.74)
        oval(PAINT, (s * 958, 750, 1069), (121, 74, 41), 16, 0.74)
        oval(CHROME, (s * 958, 687, 1051), (99, 9, 39), 16, 0.72)
        tube(HEAD, [(s * x, 818, 1057) for x in (922, 995, 1020)], 4)
    for a, b, mat in [
        (-1640, -1570, PAINT),
        (-1570, -835, GLASS),
        (-835, 341, PAINT),
        (341, 1075, GLASS),
        (1075, 1120, PAINT),
    ]:
        ys = span(a, b, round((b - a) / step) + 2)
        if mat == PAINT:
            model.grid(PAINT, cross(), ys, lambda u, y: top(y, u))
            continue
        for left, right, m in [(-1, -0.932, PAINT), (-0.932, 0.932, mat), (0.932, 1, PAINT)]:
            model.grid(m, span(left, right, 22 if m == mat else 2), ys, lambda u, y: top(y, u))
        if mat == GLASS:
            for y in (a, b):
                tube(BLACK, [top(y, u) for u in span(-0.932, 0.932, 26)], 12)
            for u in (-0.932, 0.932):
                tube(BLACK, [top(y, u) for y in ys], 10)
    # Upholstery, dashboard, steering rim and parcel shelf.
    oval(SEAL, (0, 734, 927), (802, 272, 82), 20, 0.42)
    oval(SEAL, (0, -1240, 958), (773, 313, 60), 16, 0.45)
    oval(BLACK, (0, 0, 606), (845, 1580, 323), 16, 0.4)
    for y in (-882, 61):
        for x in (-385, 385):
            oval(CLOTH, (x, y, 908), (247, 117, 294), 16, 0.55)
            oval(CLOTH, (x, y - 34, 1250), (143, 80, 103), 16, 0.55)
    tube(
        SEAL,
        [
            (-390 + 172 * cos(a), 518 - 53 * sin(a), 1000 + 151 * sin(a))
            for a in span(0, 2 * pi, 24)
        ],
        19,
    )
    oval(BLACK, (-390, 560, 986), (93, 90, 61), 12)


def cross():
    return [-1, -0.998, -0.992, *span(-0.978, 0.978, [56, 32, 18][lod]), 0.992, 0.998, 1]


def fascia(s):
    # Both bumper and lamp details follow the same wrap around the corners.
    end = s * END
    h = belt(end)

    def depth(z):
        return curve(
            [
                (155, 210),
                (202, 267),
                (245, 258),
                (362, 230),
                (462, 286),
                (525, 288),
                (605, 270),
                (735, 250),
                (h, 185),
            ],
            z,
        )

    def face(u, z, d=0):
        return (u * side(end, z), s * (END + depth(z) * (1 - u * u) ** 0.55 + d), z)

    us = cross()
    zs = LOWER[:-1] + waist()[:-1] + [mix(738, h, t) for t in SHOULDER]
    model.grid(PAINT, us, zs, face, s > 0)

    def lip(u, t):
        x, y, z = deck(end, u)
        return (x, y + s * depth(h) * (1 - u * u) ** 0.55 * t, z - (z - h) * t * t)

    model.grid(PAINT, us, span(0, 1, 6), lip, s < 0)

    def band(mat, a, b, lo, hi, d=6, n=16):
        # Close the perimeter of each insert back into the bumper.
        us = span(a, b, n // (lod + 1))
        if mat == BLACK:
            for edge in (lo, hi):
                model.grid(
                    mat,
                    us,
                    [-6, d],
                    lambda u, v, edge=edge: face(u, edge(u), v),
                    ((s > 0) == (b > a)) == (edge is lo),
                )
            for u in (a, b):
                model.grid(
                    mat,
                    span(0, 1, [9, 5, 3][lod]),
                    [-6, d],
                    lambda t, v, u=u: face(u, mix(lo(u), hi(u), t), v),
                    ((s > 0) == (b > a)) == (u == b),
                )
        model.grid(
            mat,
            us,
            span(0, 1, [9, 5, 3][lod]),
            lambda u, t: face(u, mix(lo(u), hi(u), t), d),
            (s > 0) == (b > a),
        )

    def bar(mat, a, b, z, d, r):
        tube(mat, [face(u, z(u), d) for u in span(a, b, 24)], r)

    if s > 0:
        band(BLACK, -0.69, 0.69, lambda u: 248 + 65 * u**6, lambda u: 444 - 235 * u**4, 10, 36)
        for z in range(271, 436, 31 if lod == 0 else 52):
            w = min(0.65, ((444 - z) / 235) ** 0.25)
            bar(GUN, -w, w, lambda u, k=z: k, 17, 5)
        bar(CHROME, -0.68, 0.68, lambda u: 447 - 235 * u**4, 13, 7)
        band(BLACK, -0.53, 0.53, lambda u: 601 + 32 * u * u, lambda u: 685 + 22 * u * u, 7)
        bar(GUN, -0.53, 0.53, lambda u: 614 + 32 * u * u, 11, 5)
    else:
        band(BLACK, -0.78, 0.78, lambda u: 170, lambda u: 293 - 65 * u * u, 10, 32)
        bar(GUN, -0.74, 0.74, lambda u: 294 - 65 * u * u, 15, 7)
        band(BLACK, -0.66, 0.66, lambda u: 757 + 35 * u * u, lambda u: 824 + 28 * u * u, 9, 32)
        bar(TAIL, -0.66, 0.66, lambda u: 803 + 28 * u * u, 17, 9)
        bar(BLACK, -0.74, 0.74, lambda u: 571 + 34 * u * u, 7, 3)
    for sign in (-1, 1):

        def lamp(t, k, offset, sign=sign):
            u = 0.432 + 0.534 * t
            z = (604 + 72 * t if s > 0 else 733 + 59 * t) + k * (86 + 48 * sin(pi * t) - 17 * t)
            return face(sign * u, z, offset * 0.63)

        def layer(mat, a, b, lo, hi, d, sign=sign):
            model.grid(
                mat,
                span(a, b, max(2, round((b - a) * [28, 15, 7][lod]))),
                span(lo, hi, [4, 2, 1][lod]),
                lambda u, height: lamp(u, height, d),
                sign * s > 0,
            )

        layer(BLACK, 0, 1, 0, 1, 14)
        layer(GUN, 0.025, 0.98, 0.1, 0.84, 18)
        layer(BLACK, 0.032, 0.97, 0.14, 0.805, 22)
        if s > 0:
            for t in (0.22, 0.51):
                for r, d, mat in [(47, 28, CHROME), (39, 30, BLACK), (29, 36, GUN), (20, 38, HEAD)]:

                    def lens(a, b, t=t, r=r, d=d):
                        return lamp(
                            t + r * cos(a) * b / 483,
                            0.463 + r * sin(a) * b / 132,
                            d + 7 * (1 - b * b),
                        )

                    model.grid(
                        mat, span(0, 2 * pi, [20, 14, 8][lod]), [0.001, 0.65, 1], lens, sign * s < 0
                    )
            layer(HEAD, 0.025, 0.962, 0.836, 0.939, 30)
            layer(HEAD, 0.72, 0.95, 0.22, 0.32, 29)
            layer(AMBER, 0.915, 0.967, 0.38, 0.77, 28)
            band(
                BLACK,
                sign * 0.75,
                sign * 0.9,
                lambda u: 288,
                lambda u: 462 - 123 * (abs(u) - 0.75),
                12,
            )
            tube(GUN, [face(sign * 0.783, z, 19) for z in span(305, 441, 9)], 6)
        else:
            layer(TAIL, 0.015, 0.98, 0.64, 0.92, 28)
            layer(TAIL, 0.15, 0.98, 0.13, 0.26, 28)
            for i in range(5):
                layer(TAIL, 0.52 + i * 0.083, 0.564 + i * 0.083, 0.29, 0.6, 26)
            layer(WHITE, 0.19, 0.44, 0.34, 0.53, 26)
            bar(TAIL, 0.58 * sign, 0.81 * sign, lambda u: 350 - 45 * u * u, 12, 12)
        # Return the gasket into the bumper on all four edges of the lens.
        for k in (0, 1):
            model.grid(
                BLACK,
                span(0, 1, [28, 15, 7][lod]),
                [-5, 52],
                lambda u, d, k=k: lamp(u, k, d),
                (sign * s < 0) == (k == 1),
            )
            model.grid(
                BLACK,
                span(0, 1, 4),
                [-5, 52],
                lambda v, d, k=k: lamp(k, v, d),
                (sign * s < 0) == (k == 0),
            )
        layer(GLASS, 0, 1, 0, 1, 52)
    z = 512 if s > 0 else 662
    band(BLACK, -0.199, 0.199, lambda u: z - 66, lambda u: z + 66, 22)
    band(WHITE, -0.185, 0.185, lambda u: z - 54, lambda u: z + 54, 25)
    if not lod:
        # Original seven-stroke registration, read from outside either bumper.
        segments = [(0, 1), (1, 2), (2, 3), (3, 4), (4, 5), (5, 0), (5, 2)]
        dots = [(-13, 29), (13, 29), (13, 0), (13, -29), (-13, -29), (-13, 0)]
        for j, mask in enumerate((0x76, 0x77, 0x7C, 0x06, 0x07, 0x6D)):
            for bit, (a, b) in enumerate(segments):
                if mask & (1 << bit):
                    tube(
                        BLACK,
                        [
                            face(-s * ((j - 2.5) * 43 + dots[k][0]) / 902, z + dots[k][1], 30)
                            for k in (a, b)
                        ],
                        4,
                        4,
                    )
    for i in (-1, 1):
        oval(GUN, face(0.16 * i, z + 36, 29), (5, 5, 5), 8)


def shell():
    for s in (-1, 1):
        flanks(s)
        if lod < 2:
            for y in AXLES:
                oval(
                    (0.27, 0.068, 0.028, 0.4),
                    (s * (TRACK + 54), y - 158, HUB),
                    (27, 43, 84),
                    12,
                    0.54,
                )
        fascia(s)
        a, b = (1120, END) if s > 0 else (-END, -1640)
        model.grid(
            PAINT,
            cross(),
            span(a, b, round((b - a) / step)),
            lambda u, y: deck(y, u),
        )
        # Panel reveal along the front edge of the bonnet / boot lid.
        tube(BLACK, [deck(s * END, u) for u in span(-0.59, 0.59, 36)], 3)
        for sign in (-1, 1):
            path = []
            for y in span(a, b, 20):
                u = sign * (0.91 - 0.32 * abs((y - (1120 if s > 0 else -1640)) / (b - a)))
                path.append(deck(y, u))
            tube(BLACK, path, 3)
    greenhouse()
    oval(BLACK, (0, 0, 186), (712, 2070, 42), 24, 0.31)


def wheel():
    count = [80, 48, 28][lod]

    def lathe(mat, profile, n=count, y=0, z=0):
        model.grid(
            mat,
            span(0, 2 * pi, n),
            profile,
            lambda a, p: (p[0], y + p[1] * cos(a), z + p[1] * sin(a)),
            True,
        )

    # Cross-section runs from the outer bead around the tread to the inner barrel.
    profile = [
        (107, 230),
        (114, 239),
        (117, 260),
        (118, 280),
        (115, 302),
        (109, 321),
        (101, 332),
        (91, 338),
        (80, 341),
    ]
    if lod == 0:
        for x in (54, 18, -18, -54):
            profile.extend([(x + 5, 343), (x + 3, 336), (x - 3, 336), (x - 5, 343)])
    else:
        profile.append((0, 343))
    profile.extend([(-x, r) for x, r in profile[8::-1]])
    lathe(RUBBER, profile)
    if lod == 0:
        for r in (251, 255, 299):
            lathe(SEAL, [(116, r - 1), (119, r), (116, r + 1)])
        for a in span(0, 2 * pi, 76)[:-1]:
            for s in (-1, 1):
                tube(
                    SEAL,
                    [
                        (s * x, r * cos(a + t), r * sin(a + t))
                        for x, r, t in [
                            (62, 342, 0),
                            (86, 340, 0.031),
                            (100, 333, 0.062),
                            (109, 321, 0.076),
                        ]
                    ],
                    1.6,
                    4,
                )
    lathe(CHROME, [(88, 214), (110, 218), (114, 222), (114, 232), (110, 238), (94, 238)])
    lathe(GUN, [(-95, 232), (-95, 212), (92, 212), (110, 220)])
    lathe(GUN, [(51, 0.01), (51, 177), (44, 181), (31, 181)])
    lathe((0.25, 0.243, 0.224, 0.31), [(52, 92), (52, 173)])
    lathe(SEAL, [(-87, 210), (-87, 0.01)])
    lathe(GUN, [(95, 0.01), (95, 75), (88, 82), (48, 86)])
    lathe(CHROME, [(99, 0.01), (99, 32), (96, 36), (94, 36)])
    for a in span(0, 2 * pi, 5)[:-1]:
        if lod < 2:
            for x, r, m in [(97, 14, SEAL), (101, 8, CHROME)]:
                lathe(m, [(x, 0.01), (x, r), (91, r)], 8, 52 * cos(a), 52 * sin(a))
        for s in (-1, 1):
            # Split spokes with a milled face and bevels into charcoal flanks.
            def spoke(p, q, s=s, a=a):
                r, width, offset, x = p
                theta = a + s * offset
                u = width * q[0]
                return (x + q[1], r * cos(theta) - u * sin(theta), r * sin(theta) + u * cos(theta))

            rows = [
                (62, 17, 0.14, 92),
                (91, 17, 0.18, 99),
                (166, 12, 0.275, 110),
                (224, 16, 0.32, 109),
            ]
            for m, section in [
                (CHROME, [(0.75, 0), (-0.75, 0)]),
                (GUN, [(-0.75, 0), (-1, -4), (-1, -32), (1, -32), (1, -4), (0.75, 0)]),
            ]:
                model.grid(m, rows, section, spoke, True, False)


def export(obj):
    bpy.ops.object.select_all(action="DESELECT")
    obj.select_set(True)
    bpy.context.view_layer.objects.active = obj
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
        "slots": [m.name for m in obj.data.materials],
    }


def assemble(body, rim):
    copies = []
    for s in (1, -1):
        for y in AXLES:
            o = rim.copy()
            bpy.context.collection.objects.link(o)
            o.location = (s * TRACK * 0.001, y * 0.001, HUB * 0.001)
            o.rotation_euler.z = 0 if s == 1 else pi
            copies.append(o)
    return [body, *copies]


def studio():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 24
    sc.cycles.use_denoising = True
    sc.render.resolution_x = 1440
    sc.render.resolution_y = 900
    sc.render.resolution_percentage = 100
    sc.world = bpy.data.worlds.new("Day")
    sc.world.use_nodes = True
    nodes = sc.world.node_tree.nodes
    sky = nodes.new("ShaderNodeTexSky")
    sky.sun_elevation = 0.57
    sky.sun_rotation = 2.36
    sky.sun_size = 0.055
    bg = nodes.get("Background")
    sc.world.node_tree.links.new(sky.outputs[0], bg.inputs[0])
    bg.inputs[1].default_value = 0.26
    sc.view_settings.view_transform = "AgX"
    sc.view_settings.look = "AgX - Medium High Contrast"
    sc.view_settings.exposure = -1.8
    bpy.ops.mesh.primitive_plane_add(size=500)
    floor = bpy.context.object
    m = bpy.data.materials.new("Paving")
    m.use_nodes = True
    p = m.node_tree.nodes.get("Principled BSDF")
    p.inputs["Base Color"].default_value = (0.143, 0.151, 0.162, 1)
    p.inputs["Roughness"].default_value = 0.85
    noise = m.node_tree.nodes.new("ShaderNodeTexNoise")
    noise.inputs["Scale"].default_value = 72000
    bump = m.node_tree.nodes.new("ShaderNodeBump")
    bump.inputs["Strength"].default_value = 0.35
    bump.inputs["Distance"].default_value = 0.002
    m.node_tree.links.new(noise.outputs[0], bump.inputs["Height"])
    m.node_tree.links.new(bump.outputs[0], p.inputs["Normal"])
    floor.data.materials.append(m)
    # Simple surrounding buildings for daylight reflections, outside the photograph.
    for i in range(23):
        a = i * 2 * pi / 23
        bpy.ops.mesh.primitive_cube_add(location=(14 * cos(a), 14 * sin(a), 0))
        o = bpy.context.object
        o.scale = (2, 1.65, 3 + i % 5)
        o.rotation_euler.z = a
        o.visible_camera = False
        o.visible_shadow = False
        o.visible_transmission = False
        if i % 3:
            o.data.materials.append(m)
    bpy.ops.object.camera_add()
    sc.camera = bpy.context.object
    return sc


def photo(sc, name, prefix=""):
    cam = sc.camera
    dist = {"mid": 15, "far": 50}.get(name, 5)
    x, y, z = (0.66, sqrt(1 - 0.66**2), 1.55)
    target = (0, 0, 0.7)
    cam.data.lens = 29
    if name == "side":
        x, y = 1, 0
    elif name == "rear":
        y = -y
    if name == "detail":
        cam.location = (2.34, 2.99, 1.02)
        target = (0.79, 1.70, 0.48)
        cam.data.lens = 40
    else:
        cam.location = (dist * x, dist * y, z)
    cam.rotation_euler = (Vector(target) - cam.location).to_track_quat("-Z", "Y").to_euler()
    sc.render.filepath = str(out / (prefix + name + ".png"))
    bpy.ops.render.render(write_still=True)


def reference(path):
    bpy.ops.import_scene.fbx(filepath=str(path))
    objects = [o for o in bpy.context.selected_objects if o.type == "MESH"]
    m = bpy.data.materials.new("Modern")
    m.use_nodes = True
    tex = m.node_tree.nodes.new("ShaderNodeTexImage")
    tex.image = bpy.data.images.load(str(path.with_name("sedan_car_diffuse.png")))
    p = m.node_tree.nodes.get("Principled BSDF")
    tint = m.node_tree.nodes.new("ShaderNodeMixRGB")
    tint.blend_type = "MULTIPLY"
    tint.inputs[0].default_value = 1
    tint.inputs[2].default_value = (0.60, 0.64, 0.70, 1)
    m.node_tree.links.new(tex.outputs[0], tint.inputs[1])
    m.node_tree.links.new(tint.outputs[0], p.inputs["Base Color"])
    p.inputs["Roughness"].default_value = 0.26
    p.inputs["Metallic"].default_value = 0.35
    for o in objects:
        o.scale *= 0.78
        o.location = (o.location - Vector((0.082, -0.663, 0))) * 0.78
        o.location.x *= -1
        o.location.y *= -1
        o.rotation_euler.z += pi
        for slot in o.material_slots:
            slot.material = m


args = sys.argv[sys.argv.index("--") + 1 :]
out = Path(args[0])
out.mkdir(parents=True, exist_ok=True)
bpy.ops.wm.read_factory_settings(use_empty=True)
for mat in (PAINT, GLASS, HEAD, TAIL, "Trim", "Wheel"):
    material(mat)
stats = {"hub_m": [[s * TRACK / 1000, y / 1000, HUB / 1000] for s in (-1, 1) for y in AXLES]}
levels = []
for lod in range(3):
    step = [52, 92, 156][lod]
    suffix = "" if not lod else f"_LOD{lod}"
    model = Mesh(["Trim", PAINT, GLASS, HEAD, TAIL])
    shell()
    body = model.finish("Saloon" + suffix)
    model = Mesh(["Wheel"])
    wheel()
    rim = model.finish("SaloonWheel" + suffix)
    for obj in (body, rim):
        stats[obj.name] = export(obj)
        obj.hide_render = True
    levels.append(assemble(body, rim))
(out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")
if len(args) > 1:
    scene = studio()
    views = [v for v in args[1:] if not v.endswith(".fbx")]
    for view in views:
        level = {"mid": 1, "far": 2}.get(view, 0)
        for i, group in enumerate(levels):
            for obj in group:
                obj.hide_render = i != level
        photo(scene, view)
    if args[-1].endswith(".fbx"):
        for group in levels:
            for obj in group:
                obj.hide_render = True
        reference(Path(args[-1]))
        for view in views:
            photo(scene, view, "modern_")
