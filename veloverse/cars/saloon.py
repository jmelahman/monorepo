"""Harbour fleet. Dimensions in mm, +Y nose, +X outboard on the right wheel."""

import hashlib
import itertools
import json
import sys
from math import asin, cos, exp, pi, sin, sqrt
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
PLATE = (0.81, 0.82, 0.76, 0.39)
COLOURS = {
    "Saloon": (0.068, 0.184, 0.249),
    "Taxi": (0.99, 0.59, 0.012),
    "Hatch": (0.54, 0.055, 0.025),
    "Estate": (0.035, 0.172, 0.123),
    "Van": (0.68, 0.71, 0.69),
}
args = sys.argv[sys.argv.index("--") + 1 :]
car = "Saloon"
if args[1:2] == ["--car"]:
    car = args[2]
    del args[1:3]
PLATE_INDEX = list(COLOURS).index(car)
wheel_name = ("Saloon" if car == "Taxi" else car) + "Wheel"
HATCH = car == "Hatch"
ESTATE = car == "Estate"
VAN = car == "Van"
GATE = HATCH or ESTATE
HUB = 343
AXLES = (-1380, 1380)
TRACK = 792
END = 1860


def material(name, variant=car):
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
        base = vc.outputs[0]
        if name == "Trim":
            uv = nodes.new("ShaderNodeTexCoord").outputs["UV"]
            shift = nodes.new("ShaderNodeVectorMath")
            shift.operation = "ADD"
            shift.inputs[1].default_value = (0, -list(COLOURS).index(variant) / 8, 0)
            link(uv, shift.inputs[0])
            tex = nodes.new("ShaderNodeTexImage")
            tex.image = registrations()
            link(shift.outputs[0], tex.inputs[0])
            mask = nodes.new("ShaderNodeMath")
            mask.operation = "GREATER_THAN"
            mask.inputs[1].default_value = 0.01
            separate = nodes.new("ShaderNodeSeparateXYZ")
            link(uv, separate.inputs[0])
            link(separate.outputs[0], mask.inputs[0])
            select = nodes.new("ShaderNodeMixRGB")
            link(mask.outputs[0], select.inputs[0])
            link(base, select.inputs[1])
            link(tex.outputs[0], select.inputs[2])
            base = select.outputs[0]
        link(base, p.inputs["Base Color"])
        link(vc.outputs[1], p.inputs["Roughness"])
        test = nodes.new("ShaderNodeMath")
        test.operation = "LESS_THAN"
        test.inputs[1].default_value = 0.32
        link(vc.outputs[1], test.inputs[0])
        link(test.outputs[0], p.inputs["Metallic"])
    elif name == PAINT:
        tint = nodes.new("ShaderNodeRGB")
        tint.name = tint.label = "Tint"
        tint.outputs[0].default_value = (*COLOURS[variant], 1)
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


def dimensions(x, y, z, wheel=False):
    """Map the shared hard points to each platform, in mm. Shorten the
    floor between the axles, never stretch a wheel or its arch."""
    if HATCH:
        if not wheel:
            y -= 130 * max(-1, min(1, y / 960))
        return x * 0.95, y * 0.92, z * 0.92 + max(0, z - 760) * 0.105
    if VAN and not wheel:
        # Advance the cowl, keep the arches round, stand the cargo doors upright.
        y += (
            448
            * max(0, min(y / 1120, (1860 - y) / 740))
            * max(0, min(1, (z - 540) / 405)) ** 1.5
            * min(1, max(0, (z - 738) / 180))
        )
        z += max(0, min(1, (z - 745) / 300)) * 97
    if ESTATE and not wheel:
        # Extended cargo floor and swept D pillar.
        y -= 88 * max(0, min(1, -y / 970))
        z += max(0, min(1, (z - 745) / 300)) * 55
    return x, y, z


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
                pos = tuple(
                    x * 0.001 for x in dimensions(*point(u, v), wheel=self.slots == ["Wheel"])
                )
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
        uv = mesh.uv_layers.new(name="Plate", do_init=False)
        for poly, (mat, smooth) in zip(mesh.polygons, self.info, strict=True):
            poly.use_smooth = smooth
            if isinstance(mat, str):
                poly.material_index = self.slots.index(mat)
            else:
                for i in poly.loop_indices:
                    colors.data[i].color = mat
                if mat == PLATE:
                    for i, (u, v) in zip(
                        poly.loop_indices,
                        [(0.025, 0.885), (0.975, 0.885), (0.975, 0.99), (0.025, 0.99)],
                        strict=True,
                    ):
                        uv.data[i].uv = (u, v)
        mesh.update()
        assert not mesh.validate()
        obj = bpy.data.objects.new(name, mesh)
        bpy.context.collection.objects.link(obj)
        return obj


def tube(mat, points, r, n=6):
    if lod:
        n = 3
        if len(points) > 3:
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
    n = max(4, int(n * [0.88, 0.5, 0.25][lod]))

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
    if VAN and y <= 0:
        return 952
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
    if VAN:
        # One shallow arc, from rolled sill to the cargo wall. Only the
        # front wing transitions back to the nose section.
        wall = 914 - 35 * ((z - 812) / 655) ** 2 - 20 * max(0, (243 - z) / 88) ** 2
        blend = max(0, min(1, (y - 920) / 850))
        if not blend:
            return wall
        x = mix(wall, x, blend * blend * (3 - 2 * blend))
    # Fade the sharp belt crease into a single radius before the wing
    # turns the corner. Keep the deck and wheel opening endpoints fixed.
    if y > 1510 and z > 738:
        t = (z - 738) / (h - 738)
        blend = min(1, (y - 1510) / 300)
        x = mix(x, 907 - 85 * t**3, blend * blend * (3 - 2 * blend))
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


SHOULDER = [0, 0.17, 0.35, 0.41, 0.46, 0.53, 0.62, 0.72, 0.82, 0.9, 0.96, 1]


def flanks(s):
    def pt(y, z, off=0):
        return (s * (side(y, z) + off), y, z)

    # Sweep horizontal courses between the two arch contours. Each door
    # boundary gets a pair of returns into a recessed, dark channel.
    angles = span(0, pi / 2, [18, 10, 6][lod])
    lower = [[155, 180, 215, 235, 258, 288], [155, 215, 258], [155]][lod]
    rows = lower + [HUB + 384 * sin(a) for a in angles] + [738]
    shoulder = [SHOULDER, [0, 0.35, 0.53, 0.82, 1], [0, 0.53, 1]][lod]
    rows += [738 + 300 * t for t in shoulder[1:]]

    def height(y, z):
        return z if z <= 738 else mix(738, belt(y), (z - 738) / 300)

    def arch(z):
        return sqrt(max(0, 384**2 - max(0, z - HUB) ** 2))

    def course(y, z, d=0):
        return pt(y, height(y, z), -d)

    def panel(zs, left, right, n):
        model.grid(
            PAINT, span(0, 1, n), zs, lambda t, z: course(mix(left(z), right(z), t), z), s < 0
        )

    # Continue the bumper joints to the wheel openings.
    edges = {}
    for end in (-1, 1):

        def edge(z, end=end):
            return end * (1380 + arch(z))

        def tip(z, end=end):
            return end * END

        joint = 620 if end > 0 else 726
        edges[end] = []
        for zs in (
            [z for z in rows if z < joint - 8] + [joint - 2],
            [joint + 2] + [z for z in rows if z > joint + 8],
        ):
            edges[end].append([height(end * END, z) for z in zs])
            panel(zs, edge if end > 0 else tip, tip if end > 0 else edge, [6, 3, 1][lod])
        model.grid(
            BLACK,
            span(0, 1, [6, 3, 1][lod]),
            [(-2, 0), (0, 9), (2, 0)],
            lambda t, p, joint=joint: course(
                mix(edge(joint + p[0]), tip(0), t), joint + p[0], p[1]
            ),
            s * end < 0,
            False,
        )

    def rear(z):
        if VAN:
            return -945
        return curve(
            [
                (155, -910),
                (340, -921),
                (470, -940),
                (580, -980),
                (665, -1044),
                (740, -1130),
                (855, -1200),
                (1038, -1240),
            ],
            z,
        )

    def middle(z):
        if VAN:
            return -228
        return -179 - 51 * ((z - 155) / 883) ** 1.3

    def front(z):
        if VAN:
            # Draw the sweep in finished coordinates, then undo cowl advance.
            t = max(0, (z - 548) / 490)
            target = 906 + 319 * t * t * (3 - 2 * t)
            y = target
            for _ in range(4):
                y = target / (dimensions(0, y, height(y, z))[1] / y)
            return y
        return curve([(155, 945), (550, 950), (738, 940), (1038, 902)], z)

    def left(z):
        return -1380 + arch(z)

    for boundary, width in zip(
        (rear, middle, front, lambda z: 1380 - arch(z)), (340, 940, 1180, 430), strict=True
    ):
        if lod == 2 and boundary in (rear, middle, front):
            continue
        gap = 0 if lod == 2 or width == 430 else 2.2
        panel(
            rows,
            left,
            lambda z, b=boundary, g=gap: b(z) - g,
            max(2, round((2760 if lod == 2 else width) / step)),
        )
        if gap:
            model.grid(
                BLACK,
                [(-gap, 0), (0, 10), (gap, 0)],
                rows,
                lambda p, z, b=boundary: course(b(z) + p[0], z, p[1]),
                s < 0,
                False,
            )

        def left(z, b=boundary):
            return b(z) + 2.2

    for cy in AXLES:
        arch_edge = [(cy - arch(z), z) for z in rows[: len(lower) + len(angles)]]
        arch_edge += [(2 * cy - y, z) for y, z in arch_edge[-2::-1]]
        model.grid(SEAL, arch_edge, [0, 1], lambda p, t: (s * mix(side(*p), 620, t), *p), s < 0)
        model.grid(BLACK, arch_edge, [0, 1], lambda p, t: (s * 620, p[0], mix(p[1], 150, t)), s > 0)
        if lod < 2:
            tube(PAINT, [pt(y, max(166, z)) for y, z in arch_edge], 9, 5)
    if ESTATE:
        model.grid(
            GUN, span(-988, 988, [16, 8, 3][lod]), [182, 216, 248], lambda y, z: pt(y, z, 4), s < 0
        )
    if lod < 2:
        tube(GUN, [pt(y, 230, 2) for y in span(-992, 992, 12)], 5)
        for y in (-380, -40) if VAN else (-941, -40):
            z = belt(y) - 119
            x = side(y, z)
            oval(SEAL, (s * x, y, z), (5, 98, 21), 12, 0.65)
            oval(SEAL if VAN else PAINT, (s * (x + 9), y, z + 3), (16, 93, 13), 12, 0.58)
            tube(CHROME, [(s * (x + 24), j, z + 5) for j in (y - 70, y + 70)], 2.8)

    return edges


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


rear_base, screen_low, screen_high = -1640, -1570, -835
if HATCH:
    rear_base = -END
    ROOF = [
        (-END, 449),
        (-1630, 478),
        (-1230, 501),
        (-510, 551),
        (-70, 537),
        (280, 465),
        (800, 200),
        (1120, 0),
    ]


if ESTATE:
    rear_base = -END
    ROOF = [
        (-END, 502),
        (-1600, 530),
        (-1200, 548),
        (-450, 574),
        (100, 556),
        (386, 474),
        (800, 205),
        (1120, 0),
    ]


if VAN:
    rear_base = -END
    ROOF = [
        (-END, 935),
        (-1390, 947),
        (-440, 951),
        (89, 942),
        (270, 905),
        (401, 813),
        (810, 328),
        (1120, 0),
    ]


def cabin(y, t, s):
    rise = curve(ROOF, y)
    # Roll the full width of the A-pillar onto the deck. Collapsing all
    # rows to one vertex here pinches the highlight into a bright spike.
    foot = max(0, (y - 990) / 130) ** 2
    width = side(y, belt(y))
    inset = mix(min(49, rise * 0.42) + rise * (0.158 if ESTATE else 0.236), 65, foot)
    if VAN:
        inset = mix(min(42, rise * 0.25), 65, foot) + 56 * t**16 * min(1, rise / 580)
    x = width - t * inset + (1 - foot) * min(11, rise * 0.08) * sin(t * pi)
    z = mix(belt(y) + t * rise, deck(y, x / width)[2], foot)
    if GATE:
        y += t * (230 if HATCH else 100) * max(0, (-y - 930) / 930) ** 2
    return s * x, y, z


def gate_section(u):
    """Plan of the upper tailgate, from centre round the corner to the wing."""
    a = max(0, u - 560) * pi / 1280
    width = side(-END, belt(-END))
    return (min(u, 560) + (width - 560) * sin(a)) / width, 343 * cos(a) + 39 * (
        1 - (min(u, 560) / 560) ** 2
    )


def gate_point(u, t, s):
    f, depth = gate_section(u)
    x, y, z = cabin(-END, t, s)
    return x * f, y - depth * (1 - 0.28 * t), z + (1 - f * f) * 53 * t


def gate_columns():
    return span(0, 714, [15, 8, 4][lod]), span(734, 1200, [10, 5, 3][lod])


def liftgate(s):
    # Continuous from the lamp panel to the roof, with a folded perimeter.
    inner, outer = gate_columns()

    def point(u, t):
        return gate_point(u, t, s)

    for a, b, mat in [
        (0, 0.045, PAINT),
        (0.045, 0.081, BLACK),
        (0.081, 0.88, GLASS),
        (0.88, 0.926, BLACK),
        (0.926, 1, PAINT),
    ]:
        model.grid(mat, inner, span(a, b, [6, 3, 1][lod] if mat == GLASS else 1), point, s < 0)
    ts = [0, 0.045, *span(0.081, 0.88, [6, 3, 1][lod]), 0.926, 1]
    model.grid(BLACK, [714, 730], ts, point, s < 0)
    model.grid(PAINT, outer, ts, point, s < 0)

    def fold(p, t):
        x, y, z = point(p[0], t)
        return x, y + p[1], z

    model.grid(SEAL, [(730, 0), (732, 9), (734, 0)], ts, fold, s < 0, False)
    if lod < 2:
        tube(SEAL, [point(u, 0.994) for u in [*inner, 730]], 2.6)
        # Taper the roof extension to nothing at the ends.
        if HATCH:

            def lip(u, p):
                x, y, z = point(u, 1)
                w = max(0, 1 - (u / 730) ** 6)
                return x, y - p[0] * w, z + p[1] * w

            model.grid(
                PAINT,
                [*inner, 730],
                [
                    (-62, -12),
                    (-28, 1),
                    (0, 1),
                    (64, -7),
                    (76, -15),
                    (72, -29),
                    (2, -42),
                    (-25, -45),
                ],
                lip,
                s < 0,
            )
            tube(TAIL, [lip(u, (74, -24)) for u in span(0, 244, 6)], 7)
        else:
            tube(TAIL, [point(u, 0.906) for u in span(0, 230, 6)], 8)
        if s == 1:
            tube(SEAL, [point(u, 0.121 + 0.06 * u / 510) for u in span(0, 510, 12)], 10)
            oval(BLACK, point(0, 0.119), (33, 15, 25), 12)


def top(y, u):
    x, _, z = cabin(y, 1, 1)
    fraction = x / side(y, belt(y))
    offset = deck(y, u * fraction)[2] - deck(y, fraction)[2]
    crown = mix(offset, (1 - u * u) * 53, min(1, (z - belt(y)) / 130))
    if GATE and y < -930:
        width = side(-END, belt(-END))
        a = abs(u) * width
        index = a if a <= 560 else 560 + 1280 / pi * asin(min(1, (a - 560) / (width - 560)))
        y += (gate_point(index, 1, 1)[1] + END) * ((-y - 930) / 930) ** 2
    return (u * x, y, z + crown)


def cargo_rows():
    return (
        [0, 0.139, 0.145, 0.161, 0.167, 0.79, 0.796, 0.812, 0.818, 0.895, 0.94, 0.974, 1]
        if lod < 2
        else [0, 0.145, 0.161, 0.796, 0.812, 0.94, 1]
    )


def cargo():
    # Straight slider returns share the lower door boundaries. The stamped
    # fields use close support courses either side of each bevel.
    for s in (-1, 1):

        def panel(y, t, s=s):
            x, y, z = cabin(y, t, s)
            edge = min(y + 1770, -320 - y, abs(y + 945) - 53, (t - 0.145) * 940, (0.812 - t) * 940)
            return x - s * min(14, max(0, edge)), y, z

        ts = cargo_rows()
        for a, b in [(rear_base, -947), (-943, -230), (-226, -170)]:
            ys = [a, b]
            for edge, sign in [(-1770, 1), (-998, -1), (-892, 1), (-320, -1)]:
                ys.extend(
                    edge + sign * d
                    for d in ([-5, 0, 14, 19] if lod < 2 else [0, 14])
                    if a < edge + sign * d < b
                )
            model.grid(PAINT, sorted(ys), ts, panel, s < 0)
        for y in (-945, -228):

            def gap(p, t, y=y, s=s):
                x, cy, z = cabin(y + p[0], t, s)
                return x - s * p[1], cy, z

            model.grid(SEAL, [(-2, 0), (0, 10), (2, 0)], ts, gap, s < 0, False)
        if lod < 2:
            tube(SEAL, [panel(y, 0.895) for y in span(-945, -228, 10)], 3)
            tube(GUN, [panel(y, 0.07) for y in span(-1825, -990, 12)], 16)
        model.grid(
            SEAL,
            span(-990, 990, [20, 10, 3][lod]),
            [392, 400, 467, 475],
            lambda y, z, s=s: (s * (side(y, z) + (5 if z in (392, 475) else 17)), y, z),
            s < 0,
        )


def greenhouse():
    stations = [-1640, -1430, -1220, -1110, -920, -280, -170, 310, 890, 990, 1120]
    upper = [1, 1, 0.47, 0.69, 0.86, 0.918, 0.915, 0.90, 0.55, 1, 1]
    if VAN:
        cargo()
        upper[6:9] = [0.79, 0.82, 0.57]
    if ESTATE:
        stations[:5] = [rear_base, -1790, -1690, -1250, -1130]
        upper[2:8] = [0.79, 0.886, 0.9, 0.908, 0.91, 0.88]
    if HATCH:
        stations[:5] = [rear_base, -1820, -1765, -1545, -890]
        upper[2:6] = [0.39, 0.81, 0.89, 0.913]
    for s in (-1, 1):

        def pane(y, t, sign=s):
            return cabin(y, t, sign)

        for i, (a, b) in enumerate(itertools.pairwise(stations)):
            if VAN and i < 6:
                continue
            ys = span(a, b, max(3, round((b - a) / step)))
            if HATCH and i == 2:
                ys = [mix(a, b, t * t) for t in span(0, 1, [10, 6, 3][lod])]
            if VAN and i in (8, 9):
                levels = [0, 0.055, 0.57, 1]
                for low_t, h in itertools.pairwise(levels):
                    model.grid(PAINT, ys, span(low_t, h, [3, 2, 1][lod]), pane, s < 0)
                continue
            if GATE and i in (0, 1):
                model.grid(
                    PAINT, ys, [0, 0.045, *span(0.081, 0.88, [6, 3, 1][lod]), 0.926, 1], pane, s < 0
                )
                continue
            if i in (0, 1, 8, 9):
                model.grid(PAINT, ys, span(0, 1, [4, 2, 1][lod]), pane, s < 0)
                continue

            def height(y, index=i):
                if HATCH and index == 2:
                    t = (y - stations[2]) / 220
                    return 0.39 + 0.42 * sqrt(t * (2 - t))
                return mix(
                    upper[index],
                    upper[index + 1],
                    (y - stations[index]) / (stations[index + 1] - stations[index]),
                )

            for low, high, mat in [
                (lambda y: 0, lambda y: 0.055, BLACK),
                (lambda y: 0.055, height, BLACK if i == 5 or (ESTATE and i == 3) else GLASS),
                (height, lambda y: 1, PAINT),
            ]:
                model.grid(
                    mat,
                    ys,
                    span(0, 1, [3, 2, 1][lod]),
                    lambda y, t, lo=low, hi=high: pane(y, mix(lo(y), hi(y), t)),
                    s < 0,
                )
            tube(BLACK, [pane(y, height(y)) for y in ys], 14)
            if lod < 2:
                tube(CHROME, [pane(y, height(y)) for y in ys], 15)
            tube(CHROME, [pane(y, 0.025) for y in ys], 9)
        for y, h in (
            [(-170, 0.79), (890, 0.57)]
            if VAN
            else [(stations[2], upper[2]), (-280, 0.92), (-170, 0.92), (890, 0.55)]
        ):
            tube(BLACK, [pane(y, t) for t in span(0, h, 8)], 13)
        if HATCH:
            tube(BLACK, [pane(-1240, t) for t in span(0, 0.823, 8)], 12)
        if ESTATE:
            # Rail feet follow the crowned roof rather than floating above it.
            track = span(-1470, 265, [18, 9, 4][lod])
            rail = []
            for j, y in enumerate(track):
                x, _, z = top(y, s * 0.83)
                lift = 6 if j in (0, len(track) - 1) else 58
                rail.append((x, y, z + lift))
                if lod < 2 and j == len(track) // 2:
                    tube(BLACK, [(x, y, z), (x, y, z + lift)], 26)
            tube(GUN, rail, 23, 8)
            if lod < 2:
                tube(CHROME, [(x, y, z + 18) for x, y, z in rail], 6)
                for y in (-1250, -1130):
                    tube(BLACK, [pane(y, t) for t in span(0, 0.9, 6)], 12)
        oval(BLACK, (s * 828, 755, 1010), (87, 59, 31), 12, 0.68)
        if VAN:
            oval(SEAL, (s * 965, 745, 1088), (114, 76, 103), 16, 0.6)
            oval(CHROME, (s * 965, 686, 1088), (103, 13, 85), 16, 0.6)
            continue
        oval(BLACK, (s * 958, 746, 1052), (121, 73, 53), 16, 0.74)
        oval(PAINT, (s * 958, 750, 1069), (121, 74, 41), 16, 0.74)
        oval(CHROME, (s * 958, 687, 1051), (99, 9, 39), 16, 0.72)
        tube(HEAD, [(s * x, 818, 1057) for x in (922, 995, 1020)], 4)
    for a, b, mat in [
        (rear_base, screen_low, PAINT),
        (screen_low, screen_high, GLASS),
        (screen_high, 341, PAINT),
        (341, 1075, GLASS),
        (1075, 1120, PAINT),
    ]:
        if VAN or GATE:
            if b <= screen_high:
                continue
            if a == screen_high:
                a = rear_base
        ys = span(a, b, round((b - a) / step) + 2)
        if GATE and a == rear_base:
            # Identical vertices along the full return, including the corner radius.
            inner, outer = gate_columns()
            half = [gate_section(u)[0] for u in [*inner, 730, *outer]]
            model.grid(
                PAINT,
                [-u for u in half[:0:-1]] + half,
                span(a, b, [23, 12, 5][lod]),
                lambda u, y: top(y, u),
            )
            continue
        if mat == PAINT:
            model.grid(PAINT, cross(), ys, lambda u, y: top(y, u))
            continue
        for left, right, m in [(-1, -0.932, PAINT), (-0.932, 0.932, mat), (0.932, 1, PAINT)]:
            model.grid(
                m, span(left, right, [16, 8, 4][lod] if m == mat else 1), ys, lambda u, y: top(y, u)
            )
        if mat == GLASS:
            for y in (a, b):
                tube(BLACK, [top(y, u) for u in span(-0.932, 0.932, 26)], 12)
            for u in (-0.932, 0.932):
                tube(BLACK, [top(y, u) for y in ys], 10)
    if GATE:
        for s in (-1, 1):
            liftgate(s)
    # Upholstery, dashboard, steering rim and parcel shelf.
    oval(SEAL, (0, 734, 927), (802, 272, 82), 20, 0.42)
    if VAN:
        model.grid(CLOTH, [-712, 712], [817, 1850], lambda x, z: (x, -251, z), True)
    else:
        oval(SEAL, (0, -1240, 958), (773, 313, 60), 16, 0.45)
    oval(BLACK, (0, 0, 606), (845, 1580, 323), 16, 0.4)
    for y in (61,) if VAN else (-882, 61):
        for x in (-385, 385):
            oval(CLOTH, (x, y, 908), (247, 117, 294), 16, 0.55)
            oval(CLOTH, (x, y - 34, 1250), (143, 80, 103), 16, 0.55)
    if (ESTATE or VAN) and lod == 2:
        return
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
    return [-1, -0.998, -0.992, *span(-0.978, 0.978, [28, 14, 6][lod]), 0.992, 0.998, 1]


def registrations():
    # One 8-row atlas. UV0 points at the top row; move down an eighth
    # per registration in the Trim material (Blender V runs upwards).
    from array import array

    # Pen paths on a 4 x 6 grid. Spaces separate strokes.
    letters = {
        "V": "002640",
        "L": "000646",
        "R": "06003041423303 2346",
        "H": "0006 0343 4046",
        "K": "0006 400346",
        "T": "0040 2026",
        "0": "011030414536160501",
        "2": "01103041420646",
        "3": "003041423343453606 1333",
        "4": "400444 4046",
        "5": "4000033344453606",
        "7": "004016",
        "8": "13334241301001021304051636454433",
        "9": "43330301103041453616",
    }
    plates = (
        "VVL 720",
        "KTT 485",
        "HLV 932",
        "RVK 274",
        "LHR 508",
        "VTL 870",
        "KHL 352",
        "RVT 043",
    )
    image = bpy.data.images.new("Registrations", 512, 1024, alpha=False)
    pixels = array("f", (0.92, 0.93, 0.89, 1)) * (512 * 1024)
    ink = array("f", (0.05, 0.06, 0.08, 1)) * 9
    for index, reg in enumerate(plates):
        for column, c in enumerate(reg):
            for path in letters.get(c, "").split():
                points = [
                    (int(a) * 9, int(b) * 10) for a, b in zip(path[::2], path[1::2], strict=True)
                ]
                for (a, b), (u, v) in itertools.pairwise(points):
                    for t in span(0, 1, max(abs(u - a), abs(v - b))):
                        x = 54 + column * 60 + round(mix(a, u, t))
                        y = 1023 - index * 128 - 33 - round(mix(b, v, t))
                        for j in range(y - 4, y + 5):
                            pos = 4 * (j * 512 + x)
                            pixels[pos : pos + 36] = ink
    image.pixels.foreach_set(pixels)
    image.filepath_raw = str(out / "Registrations.png")
    image.file_format = "PNG"
    image.save()
    return image


def plate(s, y, z, offset=0):
    def point(x, h, d=0):
        return (
            offset - s * x / (0.95 if HATCH else 1),
            s * (y + d),
            z + h / (0.92 if HATCH else 1),
        )

    model.grid(PLATE, [-260, 260], [-55, 55], point)
    if lod < 2:
        rim = [(-260, -55), (260, -55), (260, 55), (-260, 55), (-260, -55)]
        model.grid(GUN, rim, [0, -2], lambda p, d: point(*p, d), smooth=False)


def fascia(s, sign, edges):
    # u is distance across the half bumper, then around an elliptical
    # corner to the wing. All panel boundaries and inserts use this skin.
    front = s > 0
    flip = sign * s > 0
    end = s * END
    h = belt(end)

    def skin(u, z, d=0):
        if VAN and not front:
            # Constant-radius rear corners with a broad flat door opening.
            a = max(0, u - 676) * pi / 1048
            t = max(0, (z - h) / ROOF[0][1])
            w = side(end, z) if not t else cabin(end, t, 1)[0]
            x = min(676, u) + (w - 676) * sin(a)
            reach = 420 - 39 * t * t
            if z < 550:
                reach += curve(
                    [(155, -96), (215, -25), (360, 38), (489, 44), (530, 37), (550, 0)], z
                )
            return sign * (x - d * sin(a)), end - (reach - d) * cos(a), z
        a = max(0, u - 560) * pi / 1280
        width = mix(900, side(end, z), (u / 1200) ** 4)
        reach = curve(
            [
                (155, 318),
                (210, 397),
                (310, 427),
                (480, 464),
                (545, 459),
                (630, 442),
                (735, 403),
                (835, 353),
                (950, 267),
                (1020, 205),
            ],
            z,
        )
        x = min(560, u) + (width - 560) * sin(a)
        y = (reach - 39) * cos(a) + 39 * (1 - (min(u, 560) / 560) ** 2)
        if GATE and not front:
            # The lamp belt continues up into the rear screen, never a deck.
            f, depth = gate_section(u)
            r = max(0, min(1, (z - 545) / (h - 545)))
            # Taper the shoulder into the pillar instead of following the
            # saloon swage around the edge of the rear window.
            target = f * (side(end, h) + 0.236 * (h - z))
            x = mix(x, mix(target, f * side(end, z), max(0, (u - 970) / 230)), r * r * (3 - 2 * r))
            if z > 545:
                y = depth + (459 - 382) * (1 - r**1.6) * cos(a)
        # Flatten the integral plate mounting pad, blend into the bumper.
        pad = 510 if front else 637
        weight = max(0, min(1, (390 - u) / 110)) * max(0, min(1, (85 - abs(z - pad)) / 28))
        y = mix(y, 462 if front else 440, weight)
        return (sign * (x - d * sin(a)), s * (END + y - d * cos(a)), z)

    # Horizontal boundaries, shared by the painted courses and their wells.
    def low(u):
        return 155

    def base(u):
        return 239 + 52 * min(1, u / 650) ** 4 if front else 205 + 13 * min(1, u / 950) ** 4

    def sill(u):
        return 441 - 56 * min(1, u / 645) ** 5 if front else 302 - 47 * min(1, u / 870) ** 3

    def joint(u):
        if VAN and not front:
            t = max(0, (u - 705) / 495)
            return 550 + 176 * t * t * (3 - 2 * t)
        t = u / 1200
        return 583 + 37 * t**2 if front else 550 + 176 * t**4 * (5 - 4 * t)

    def bottom(u):
        t = max(0, u - 390) / 720
        if VAN:
            return 610 + 18 * t if front else 720 + 55 * t
        if ESTATE:
            return 594 + 67 * t if front else 713 + 67 * t
        if HATCH:
            return 604 + 49 * t**2 if front else 717 + 60 * t**2
        return 598 + 74 * t**2 if front else 724 + 48 * t**2

    def brow(u):
        t = max(0, u - 390) / 720
        if VAN:
            return 745 + 6 * t if front else 869 + 17 * t
        if ESTATE:
            return (746 if front else 872) + 31 * t - 16 * sin(t * pi)
        if HATCH:
            return (660 if front else 808) + 110 * sin(pi * t * 0.85) + 14 * t
        return (695 if front else 842) + 32 * t + 38 * sin(pi * t) + 12 * max(0, 1 - u / 390) ** 2

    def crown(u):
        if GATE and not front:
            return h
        if HATCH:
            return h - (1 - (u / 1200) ** 3) * (41 if front else 63)
        return h - (1 - (u / 1200) ** 3) * (72 if front else 98)

    def samples(a, b):
        return span(a, b, max(1, round((b - a) / [43, 82, 155][lod])))

    # Match the last ring to the wing's actual shoulder and sill courses.
    # Triangulate the transition in height order, without T cracks.
    boundary = [[], []]

    def strip(mat, us, lo, hi, depth=0, n=1):
        if us[-1] == 1200 and mat == PAINT:
            us = us[:-1]
            u = us[-1]
            ring = boundary[int(lo(u) > joint(u))]
            ring.extend((u, z) for z in span(lo(u), hi(u), n)[bool(ring) :])
        model.grid(mat, us, span(0, 1, n), lambda u, t: skin(u, mix(lo(u), hi(u), t), depth), flip)

    def stitch(ring, heights):
        outer = [(1200, z) for z in heights]
        i = j = 0
        while i + 1 < len(ring) or j + 1 < len(outer):
            if j + 1 == len(outer) or (i + 1 < len(ring) and ring[i + 1][1] < outer[j + 1][1]):
                tri = [ring[i], outer[j], ring[i + 1]]
                i += 1
            else:
                tri = [ring[i], outer[j], outer[j + 1]]
                j += 1
            model.grid(PAINT, [0, 1], [0, 1], lambda a, b, tri=tri: skin(*tri[2 if b else a]), flip)

    def well(us, lo, hi, depth, glass=False):
        # No body faces behind the opening. Return the cut edges to the
        # back wall; the lens sits in the mouth with a 3.5 mm perimeter gap.
        strip(BLACK, us, lo, hi, depth)
        for k, edge in enumerate((lo, hi)):
            model.grid(
                GUN, us, [0, depth], lambda u, d, e=edge: skin(u, e(u), d), flip != bool(k), False
            )
        for k, u in enumerate((us[0], us[-1])):
            if u:
                model.grid(
                    GUN,
                    [lo(u), hi(u)],
                    [0, depth],
                    lambda z, d, u=u: skin(u, z, d),
                    flip == bool(k),
                    False,
                )
        if glass:

            def cover(u, t):
                z = mix(lo(u), hi(u), t)
                # Convert the gap in mm to local parameters: u compresses
                # around the wing and z stretches along the raked face.
                origin = Vector(skin(u, z))
                if u in (us[0], us[-1]):
                    du = 3.5 / (Vector(skin(u + 1, z)) - origin).length
                    u += du if u == us[0] else -du
                dz = 3.5 / (Vector(skin(u, z + 1)) - Vector(skin(u, z))).length
                return skin(u, mix(lo(u) + dz, hi(u) - dz, t), 1)

            model.grid(GLASS, us, span(0, 1, [5, 3, 1][lod]), cover, flip)

    def seam(us, z):
        model.grid(
            BLACK,
            us,
            [(-2, 0), (0, 10), (2, 0)],
            lambda u, p: skin(u, z(u) + p[0], p[1]),
            flip,
            False,
        )

    # Bumper below the wing joint.
    stops = (
        [0, 390, 604, 702, 732, 918, 1100, 1200]
        if front
        else [0, 390, 660, 732, 875, 952, 1100, 1200]
    )

    def courses(a, b):
        return [
            u for x, y in itertools.pairwise(stops) if a <= x and y <= b for u in samples(x, y)[:-1]
        ] + [b]

    for a, b in itertools.pairwise(stops):
        us = samples(a, b)
        strip(PAINT, us, low, base, n=[3, 2, 1][lod])
        if (front and (a < 604 or 702 <= a < 918)) or (not front and a < 952):
            if a in (0, 702):
                opening = courses(a, (604 if not a else 918) if front else 952)
                well(opening, base, sill, 56 if front else 16)
                if lod < 2:
                    for t in [0.18, 0.39, 0.60, 0.81] if front else [0.83]:
                        strip(
                            GUN,
                            opening,
                            lambda u, t=t: mix(base(u), sill(u), t),
                            lambda u, t=t: mix(base(u), sill(u), t) + 8,
                            22 if front else 13,
                        )
        else:
            strip(PAINT, us, base, sill, n=2)
        if not front:
            strip(PAINT, us, sill, lambda u: 345)
            if 660 <= a < 875:
                if a == 660:
                    opening = courses(660, 875)
                    well(opening, lambda u: 345, lambda u: 378, 18)
                    strip(TAIL, opening, lambda u: 349, lambda u: 374, 7)
            else:
                strip(PAINT, us, lambda u: 345, lambda u: 378)
        strip(PAINT, us, sill if front else lambda u: 378, lambda u: joint(u) - 2, n=[6, 3, 1][lod])
        seam(us, joint)

    if VAN and not front:
        # Two full-height doors, fixed vertical lamp towers and a continuous
        # roof return. No transverse join at the waist or parcel shelf.
        stitch(boundary[0], edges[0])
        roof = h + ROOF[0][1]
        # Share the exact cargo-wall courses so there is no T crack at
        # the side tangent, especially where the roof starts to roll.
        zs = sorted({552, 670, 750, 1660} | {h + t * ROOF[0][1] for t in cargo_rows()})
        door = span(3, 673, [15, 8, 4][lod])
        model.grid(PAINT, door, zs, skin, flip)
        for points in [[(0, 10), (3, 0)], [(673, 0), (676, 10), (679, 0)]]:
            model.grid(SEAL, points, zs, lambda p, z: skin(p[0], z, p[1]), flip, False)
        for a, b in [(679, 751), (751, 994), (994, 1200)]:
            us = samples(a, b)
            model.grid(
                PAINT,
                us,
                span(0, 1, [4, 2, 1][lod]),
                lambda u, t: skin(u, mix(joint(u) + 2, 750, t)),
                flip,
            )
            if a == 751:
                well(us, lambda u: 750, lambda u: 1660, 34, True)
                for lo, r, mat in [
                    (780, 903, TAIL),
                    (936, 1030, WHITE),
                    (1050, 1130, AMBER),
                    (1150, 1628, TAIL),
                ]:
                    strip(mat, samples(774, 972), lambda u, lo=lo: lo, lambda u, r=r: r, 14, 4)
                if lod < 2:
                    strip(TAIL, samples(788, 828), lambda u: 1175, lambda u: 1602, 8, 4)
                    strip(TAIL, samples(910, 950), lambda u: 1175, lambda u: 1602, 8, 4)
            else:
                model.grid(PAINT, us, [z for z in zs if 750 <= z <= 1660], skin, flip)
            model.grid(PAINT, us, [z for z in zs if z >= 1660], skin, flip)

        def header(u, t):
            x, y, z = skin(u, roof)
            fraction = x / cabin(end, 1, 1)[0]
            return x, mix(y, end, t), mix(z, top(end, fraction)[2], 1 - (1 - t) ** 3)

        model.grid(PAINT, samples(0, 1200), span(0, 1, [6, 3, 1][lod]), header, flip)
        tube(SEAL, [skin(u, roof - 15) for u in door], 3)
        tube(TAIL, [skin(u, roof - 48, -6) for u in span(0, 241, 6)], 13)
        if lod < 2:
            for z in (692, 1710):
                oval(GUN, skin(676, z, -6), (57, 19, 26), 10, 0.46)
        if sign == 1:
            plate(-1, 2284, 637, -335)
            oval(SEAL, skin(112, 880, -7), (80, 24, 32), 12, 0.54)
        return

    # Lamp and upper grille course. The wing carries on outboard of the lens.
    lid = 732 if front or GATE else 390
    groove = [(-2, 0), (0, 10), (2, 0)]

    def deck_point(u, y):
        # Keep the shut line broad at the glass and roughly aligned with
        # the lamp edge instead of pinching it towards the centre.
        fraction = 0.84 if front else 390 / side(y, belt(y))
        x = fraction * u / lid if u <= lid else mix(fraction, 1, (u - lid) / (1200 - lid))
        return deck(y, sign * x)

    def cap(u, t, d=0):
        x, y, z = deck_point(u, end)
        X, Y, Z = skin(u, crown(u))
        return (mix(x, X, t), mix(y, Y, t), mix(z, Z, t * t) - d)

    for a, b in [(0, 390), (390, 732), (732, 1100), (1100, 1200)]:
        us = courses(a, b)
        if not front:
            if a == lid:
                model.grid(
                    BLACK,
                    groove,
                    span(0, 1, 5),
                    lambda p, t: skin(lid + p[0], mix(joint(lid) + 2, bottom(lid), t), p[1]),
                    flip,
                    False,
                )
                us[0] += 2
            if b == lid:
                us[-1] -= 2
        strip(PAINT, us, lambda u: joint(u) + 2, bottom, n=1 if front else 5)
        if a == 0 and front:
            well(us, bottom, brow, 52)
            if ESTATE:
                for u in range(14, 380, 39 if lod < 2 else 78):
                    strip(CHROME, [u, u + 10], bottom, brow, 17)
            for t in (
                (0.28, 0.61) if VAN else () if ESTATE else (0.45,) if HATCH else (0.22, 0.47, 0.72)
            ):
                strip(
                    GUN,
                    us,
                    lambda u, t=t: mix(bottom(u), brow(u), t),
                    lambda u, t=t: mix(bottom(u), brow(u), t) + (22 if VAN else 6),
                    23,
                )
        elif a in (390, 732):
            # One continuous well, not a divider through the optics.
            if a == 390:
                lamp_us = courses(390, 1100)
                well(lamp_us, bottom, brow, 48, True)
        else:
            strip(PAINT, us, bottom, brow, n=2)
        if front or GATE:
            if a == lid:
                us[0] += 2
            if b == lid:
                us[-1] -= 2
        strip(PAINT, us, brow, crown, n=[3, 2, 1][lod])
        if a == lid:
            model.grid(
                BLACK,
                groove,
                span(0, 1, [3, 2, 1][lod]),
                lambda p, t: skin(lid + p[0], mix(brow(lid), crown(lid), t), p[1]),
                flip,
                False,
            )

        # Turn the bonnet/boot down over the top of the fascia. A narrow
        # folded return continues the lid edge from the glass to the lights.
        if front or not GATE:
            model.grid(PAINT, us, span(0, 1, [7, 4, 2][lod]), cap, not flip)

    for ring, heights in zip(boundary, edges, strict=True):
        stitch(ring, heights)

    def light(mat, a, b, lower, r, d):
        strip(
            mat,
            samples(a, b),
            lambda u: mix(bottom(u), brow(u), lower),
            lambda u: mix(bottom(u), brow(u), r),
            d,
        )

    if front:
        if VAN:
            light(HEAD, 410, 451, 0.14, 0.87, 13)
            light(HEAD, 452, 1015, 0.11, 0.23, 13)
            light(HEAD, 808, 986, 0.36, 0.84, 14)
        elif ESTATE:
            light(HEAD, 417, 1065, 0.77, 0.9, 11)
            light(HEAD, 418, 449, 0.21, 0.79, 11)
            light(HEAD, 822, 1040, 0.28, 0.42, 13)
        elif HATCH:
            light(HEAD, 421, 985, 0.1, 0.2, 12)
            light(HEAD, 953, 997, 0.2, 0.8, 12)
            light(HEAD, 801, 989, 0.76, 0.85, 12)
        else:
            light(HEAD, 405, 1075, 0.81, 0.92, 12)
            light(HEAD, 821, 1065, 0.20, 0.30, 14)
        light(AMBER, 1020, 1070, 0.36, 0.72, 15)
        for u in (654,) if HATCH else (502, 675):
            for radius, d, mat in [
                (45, 34, CHROME),
                (38, 29, BLACK),
                (29, 23, GUN),
                (18, 16, HEAD),
            ]:

                def projector(a, r, u=u, d=d, radius=radius):
                    radius *= 1.36 if HATCH else 1
                    return skin(
                        u + radius * r * cos(a),
                        mix(bottom(u), brow(u), 0.53 if HATCH else 0.45) + radius * r * sin(a),
                        d,
                    )

                model.grid(mat, span(0, 2 * pi, [16, 9, 5][lod]), [0.001, 1], projector, not flip)
    elif ESTATE:
        for t in (0.16, 0.4, 0.64):
            light(TAIL, 411, 1040, t, t + 0.13, 13)
        light(TAIL, 1023, 1077, 0.17, 0.79, 12)
        light(WHITE, 431, 648, 0.79, 0.91, 14)
    elif HATCH:
        light(TAIL, 414, 1068, 0.67, 0.89, 13)
        light(TAIL, 414, 1068, 0.11, 0.3, 13)
        for u in (421, 791, 1000):
            light(TAIL, u, u + 51, 0.29, 0.68, 13)
        light(WHITE, 492, 740, 0.38, 0.59, 18)
    else:
        light(TAIL, 401, 1088, 0.65, 0.92, 12)
        light(TAIL, 434, 1082, 0.12, 0.25, 14)
        light(WHITE, 465, 672, 0.32, 0.54, 16)
        if lod < 2:
            for u in range(742, 1030, 58):
                light(TAIL, u, u + 32, 0.29, 0.61, 17)

    if GATE and not front:
        if sign == 1:
            plate(-1, 2304, 637)
        return
    # Deck panel and recessed longitudinal shut line.
    start = 1120 if front else rear_base
    ys = span(start, end, max(2, round(abs(end - start) / step)))
    for us in ([*courses(0, lid)[:-1], lid - 2], [lid + 2, *courses(lid, 1200)[1:]]):
        model.grid(PAINT, us, ys, deck_point, not flip)

    def reveal(p, y):
        x, _, z = deck_point(lid + p[0], y)
        return x, y, z - p[1]

    model.grid(BLACK, groove, ys, reveal, not flip, False)
    model.grid(
        BLACK,
        groove,
        span(0, 1, [7, 4, 2][lod]),
        lambda p, t: cap(lid + p[0], t, p[1]),
        not flip,
        False,
    )
    if sign == 1:
        z = 510 if front else 637
        plate(s, abs(skin(0, z)[1]) + 4, z)


def taxi():
    # Two-sided tapered lantern on a rubber plinth. The lit diffuser is
    # in Head; opaque lettering and feet stay in the existing Trim section.
    oval(BLACK, (0, -170, 1496), (322, 138, 25), 16, 0.35)

    def box(x, y, t):
        return x * (294 - 42 * t), -170 + y * (105 - 54 * t), 1502 + 149 * t

    model.grid(HEAD, [-1, 1], [-1, 1], lambda x, y: box(x, y, 1))
    strokes = [
        (-166, 42, -86, 42),
        (-126, 42, -126, -42),
        (-74, -42, -42, 42),
        (-42, 42, -10, -42),
        (-65, -14, -19, -14),
        (14, 42, 78, -42),
        (14, -42, 78, 42),
        (120, -42, 120, 42),
    ]
    for s in (-1, 1):
        model.grid(HEAD, [-1, 1], [0, 1], lambda x, t, s=s: box(x, s, t), s > 0)
        model.grid(HEAD, [-1, 1], [0, 1], lambda y, t, s=s: box(s, y, t), s < 0)
        if lod == 2:
            continue
        for a, b, u, v in strokes:
            r = Vector((u - a, v - b)).normalized()

            def ink(t, w, a=a, b=b, u=u, v=v, s=s, r=r):
                x = mix(a, u, t) - r.y * w
                h = mix(b, v, t) + r.x * w
                return -s * x, -170 + s * (80 - h * 54 / 149), 1577 + h

            model.grid(BLACK, [0, 1], [-10, 10], ink)

        # Paired chevrons and a narrow rule on the front doors.
        def stripe(y, z, s=s):
            return s * (side(y, z) + 3), y, z

        for y in (202, 334):
            model.grid(
                BLACK,
                [0, 86],
                [-94, 0, 94],
                lambda d, h, y=y: stripe(y + d + 76 - abs(h) * 0.81, 544 + h),
                s < 0,
            )
        for a, b in [(0, 161), (526, 754)]:
            model.grid(BLACK, [a, b], [533, 555], stripe, s < 0)


def shell():
    if car == "Taxi":
        taxi()
    for s in (-1, 1):
        edges = flanks(s)
        if lod < 2:
            for y in AXLES:
                oval(
                    (0.16, 0.16, 0.16, 0.4),
                    (s * (TRACK + 54), y - 158, HUB),
                    (27, 43, 84),
                    12,
                    0.54,
                )
        for end in (-1, 1):
            fascia(end, s, edges[end])
    greenhouse()
    oval(BLACK, (0, 0, 186), (712, 2070, 42), 24, 0.31)


def wheel():
    count = [72, 36, 20][lod]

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
        [
            (107, 230),
            (114, 239),
            (117, 260),
            (118, 280),
            (115, 302),
            (109, 321),
            (101, 332),
            (91, 338),
            (80, 343),
            (-80, 343),
            (-106, 327),
            (-115, 295),
            (-107, 230),
        ],
        [(107, 230), (116, 296), (88, 343), (-88, 343), (-107, 230)],
        [(107, 230), (100, 343), (-100, 343), (-107, 230)],
    ][lod]
    lathe(RUBBER, profile)
    if not lod:
        for r in (251, 255, 299):
            lathe(SEAL, [(116, r - 1), (119, r), (116, r + 1)])
    lathe(CHROME, [(88, 214), (114, 222), (110, 238)] if lod < 2 else [(108, 214), (110, 238)])
    lathe(
        GUN,
        [(-95, 232), (-95, 212), (92, 212), (110, 220)] if not lod else [(-95, 232), (108, 214)],
    )
    if VAN:
        # Pressed steel disc and small centre cap, not a polished alloy.
        lathe(
            (0.27, 0.285, 0.30, 0.29),
            [(105, 0.01), (105, 85), (96, 132), (76, 178), (97, 210), (108, 218)]
            if lod < 2
            else [(105, 0.01), (97, 210), (108, 218)],
        )
        lathe(SEAL, [(112, 0.01), (112, 70), (104, 78)], count // 2)
        if lod < 2:
            for a in span(0, 2 * pi, 12)[:-1]:

                def vent(theta, r, a=a):
                    radius = 164 + 19 * r * cos(theta)
                    angle = a + 0.148 * r * sin(theta)
                    return 98 - (radius - 132) * 0.39, radius * cos(angle), radius * sin(angle)

                model.grid(BLACK, span(0, 2 * pi, 12 if lod == 0 else 6), [0.001, 1], vent, True)
        return
    lathe(GUN, [(51, 0.01), (51, 181)])
    if not lod:
        lathe((0.25, 0.243, 0.224, 0.31), [(52, 92), (52, 173)])
    lathe(SEAL, [(-87, 210), (-87, 0.01)])
    lathe(GUN, [(95, 0.01), (95, 75), (48, 86)])
    lathe(CHROME, [(99, 0.01), (99, 32)], count // 2)
    for a in span(0, 2 * pi, 7 if HATCH else 6 if ESTATE else 5)[:-1]:
        if not lod:
            for x, r, m in [(97, 14, SEAL), (101, 8, CHROME)]:
                lathe(m, [(x, 0.01), (x, r), (91, r)], 8, 52 * cos(a), 52 * sin(a))
        for s in (1,) if HATCH or ESTATE else (-1, 1):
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
            if ESTATE:
                rows = [(62, 40, 0, 94), (118, 27, 0, 109), (186, 34, 0, 114), (225, 40, 0, 110)]
            if HATCH:
                rows = [(62, 24, 0, 94), (139, 31, 0.04, 111), (223, 46, 0.14, 109)]
            for m, section in [
                (CHROME, [(0.75, 0), (-0.75, 0)]),
                (GUN, [(-0.75, 0), (-1, -4), (-1, -32), (1, -32), (1, -4), (0.75, 0)]),
            ]:
                if lod == 2 and m == GUN:
                    continue
                if lod:
                    rows = [rows[0], rows[-1]]
                    if m == GUN:
                        section = [section[i] for i in (0, 2, 3, 5)]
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
            o.location = tuple(v * 0.001 for v in dimensions(s * TRACK, y, HUB))
            o.rotation_euler.z = 0 if s == 1 else pi
            copies.append(o)
    return [body, *copies]


def studio():
    sc = bpy.context.scene
    sc.render.engine = "CYCLES"
    sc.cycles.samples = 10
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
    dist = {"mid": 15, "far": 50, "distance": 30}.get(name, 5)
    x, y, z = (0.66, sqrt(1 - 0.66**2), 1.55)
    target = (0, 0, 1.01 if VAN else 0.7)
    cam.data.lens = 29
    if name in ("head_on", "tail_on"):
        x, y = 0, 1 if name == "head_on" else -1
        cam.data.lens = 27 if VAN else 33
        target = (0, y * 1.2, 0.97 if VAN else 0.72)
    elif name == "side":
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


def lineup():
    """Preview the exported meshes at a common scale, using the recorded pivots."""
    scene = studio()
    scene.render.resolution_x = 2560
    scene.render.resolution_y = 960
    for index, name in enumerate(COLOURS):
        info = json.loads((out / name / "stats.json").read_text())
        finishes = {key: material(key, name) for key in ("Trim", PAINT, GLASS, HEAD, TAIL, "Wheel")}
        bpy.ops.object.empty_add(location=((2 - index) * 3.25, 0, 0))
        origin = bpy.context.object
        origin.rotation_euler.z = 0.44
        for stem in (name, info["wheel"]):
            bpy.ops.import_scene.fbx(
                filepath=str(out / name / (stem + ".fbx")), colors_type="LINEAR"
            )
            (obj,) = bpy.context.selected_objects
            obj.parent = origin
            for slot, key in zip(obj.material_slots, info[stem]["slots"], strict=True):
                slot.material = finishes[key]
            if stem != name:
                for point in info["hub_m"]:
                    copy = obj.copy()
                    bpy.context.collection.objects.link(copy)
                    copy.location = point
                    copy.rotation_euler.z = pi if point[0] < 0 else 0
                bpy.data.objects.remove(obj, do_unlink=True)
    cam = scene.camera
    cam.location = (0, 19, 4.2)
    cam.data.lens = 35
    cam.rotation_euler = (Vector((0, 0, 0.78)) - cam.location).to_track_quat("-Z", "Y").to_euler()
    scene.render.filepath = str(out / "lineup.png")
    bpy.ops.render.render(write_still=True)


out = Path(args[0])
out.mkdir(parents=True, exist_ok=True)
bpy.ops.wm.read_factory_settings(use_empty=True)
if args[1:] == ["lineup"]:
    lineup()
else:
    for mat in (PAINT, GLASS, HEAD, TAIL, "Trim", "Wheel"):
        material(mat)
    stats: dict = {
        "hub_m": [
            [v * 0.001 for v in dimensions(s * TRACK, y, HUB)] for s in (-1, 1) for y in AXLES
        ]
    }
    stats.update(car=car, wheel=wheel_name, tint=COLOURS[car], plate=PLATE_INDEX)
    levels = []
    stats["assembled_triangles"] = {}
    files = ["Registrations.png"]
    for lod in range(3):
        step = [73, 133, 310][lod]
        suffix = "" if not lod else f"_LOD{lod}"
        model = Mesh(["Trim", PAINT, GLASS, HEAD, TAIL])
        shell()
        body = model.finish(car + suffix)
        model = Mesh(["Wheel"])
        wheel()
        rim = model.finish(wheel_name + suffix)
        for obj in (body, rim):
            stats[obj.name] = export(obj)
            files.append(obj.name + ".fbx")
            obj.hide_render = True
        stats["assembled_triangles"][f"LOD{lod}"] = (
            stats[body.name]["triangles"] + 4 * stats[rim.name]["triangles"]
        )
        levels.append(assemble(body, rim))
    stats["sha256"] = {
        file: hashlib.sha256((out / file).read_bytes()).hexdigest() for file in files
    }
    (out / "stats.json").write_text(json.dumps(stats, indent=2) + "\n")
    if len(args) > 1:
        scene = studio()
        views = [v for v in args[1:] if not v.endswith(".fbx")]
        for view in views:
            level = {"mid": 1, "far": 2, "distance": 1}.get(view, 0)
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
