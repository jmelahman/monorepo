"""Build the Sound abutments from the actual road end rings, without changing Ride Hub."""

import base64
import itertools
import json
import math
import struct
from pathlib import Path

import gltf_writer

EAST = (2036.81, -3514.18, 19.95, 37.23)
WEST = (-3649.15, 189.90, 19.22, -105.896555)
BANKS = ("road_asphalt_108", "road_asphalt_109")
OLD = (*BANKS, *(f"road_bridge_{i:03}" for i in range(4)))


def plan(site, x, y, z):
    a, b, h, yaw = site
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    return a + c * x - s * y, b + s * x + c * y, h + z


def read(src, name):
    doc = json.loads((src / (name + ".gltf")).read_text())
    buf = doc["buffers"][0]
    raw = bytearray(base64.b64decode(buf["uri"].split(",")[1]))
    pos = doc["accessors"][0]
    assert pos["type"] == "VEC3" and doc["bufferViews"][pos["bufferView"]]["byteOffset"] == 0
    points = [(x, y, z) for x, z, y in struct.iter_unpack("<fff", raw[: 12 * pos["count"]])]
    return doc, raw, points


def ribbon(mesh, label, rings):
    """Longitudinal strips; each cross-section runs from -Y to +Y on upper faces."""
    part = mesh.part(label)
    for a, b in itertools.pairwise(rings):
        for i in range(len(a) - 1):
            corners = (a[i], b[i], b[i + 1], a[i + 1])
            u, v = [[p[j] - a[i][j] for j in range(3)] for p in (b[i], a[i + 1])]
            n = (u[1] * v[2] - u[2] * v[1], u[2] * v[0] - u[0] * v[2], u[0] * v[1] - u[1] * v[0])
            # Keep half-precision UVs local without introducing a phase jump.
            u0, v0 = (math.floor((a[i][axis] + a[i][2]) / 4) for axis in (0, 1))
            part.quad(
                *(
                    part.vertex(
                        tuple(t * 100 for t in p),
                        n,
                        ((p[0] + p[2]) / 4 - u0, (p[1] + p[2]) / 4 - v0),
                    )
                    for p in corners
                )
            )


def build(src, out):
    src, out = Path(src), Path(out)
    mesh = gltf_writer.Mesh()
    for sign, name, z in [(-1, OLD[3], 19.53), (1, OLD[2], 19.60)]:
        _, _, points = read(src, name)
        # Original east pieces both run towards Frostholm. Retain the grade sampled
        # on each metre, replacing the inner ring with the exact FBX end plane.
        line = []
        offsets = {sign * 66: 0.0}
        for i in range(0, len(points), 4):
            p, q = points[i + 1 : i + 3]
            x, y, h = ((a + b) / 2 for a, b in zip(p, q, strict=False))
            d = math.hypot(x - EAST[0], y - EAST[1])
            if d > 66.5:
                line.append((sign * d, h))
                angle = math.radians(EAST[3])
                offsets[sign * d] = (y - EAST[1]) * math.cos(angle) - (x - EAST[0]) * math.sin(
                    angle
                )
        line.append((sign * 66, z))
        line.sort()
        if abs(max(abs(x) for x, _ in line) - (490 if sign < 0 else 429)) > 2:
            raise ValueError("East crossing moved")

        def strip(material, profile, line=line, offsets=offsets):
            rings = []
            for x, h in line:
                t = max(0, 1 - (abs(x) - 66) / 18)
                rings.append(
                    [plan(EAST, x, y + offsets[x], h - EAST[2] + dz) for y, dz in profile(t)]
                )
            ribbon(mesh, material, rings)

        strip("Macadam", lambda t: [(-1.75, 0), (1.75, 0)])

        # The FBX slab has a level soffit 1.01 m below the pivot, not a
        # constant depth under the graded deck. Haunch into it over 18 m.
        def girder(t, end_depth=z - EAST[2] + 1.01):
            bottom = -2 + (2 - end_depth) * t
            half = 3.4 - 0.125 * t
            toe = 2.6 + 0.675 * t
            bevel = -0.88 + 0.42 * t
            return [
                (half, -0.32),
                (half, bevel),
                (toe, bottom),
                (-toe, bottom),
                (-half, bevel),
                (-half, -0.32),
            ]

        strip("Ashlar", girder)
        for side in (-1, 1):

            def rail(t, side=side):
                return side * (3.28 - 0.18 * t)

            def curb(t, side=side):
                y = rail(t)
                return [
                    (side * 1.75, -0.01),
                    (y - side * 0.22, -0.01),
                    (y - side * 0.22, 0.70 - 0.30 * t),
                    (y + side * (0.12 + 0.155 * t), 0.70 - 0.30 * t),
                    (y + side * (0.12 + 0.155 * t), -0.32),
                    (side * 1.75, -0.32),
                    (side * 1.75, -0.01),
                ][::side]

            strip("Ashlar", curb)
            strip(
                "Iron",
                lambda t: [
                    (rail(t) + dy, 1.1 + 0.21 * t + dz)
                    for dy, dz in [
                        (-0.07, 0.055),
                        (0.07, 0.055),
                        (0.07, -0.055),
                        (-0.07, -0.055),
                        (-0.07, 0.055),
                    ]
                ],
            )
            for x, h in line[1:-1:3]:
                t = max(0, 1 - (abs(x) - 66) / 18)
                p = plan(EAST, x, rail(t), h - EAST[2] + 0.81)
                mesh.box("Iron", [v * 100 for v in p], (10, 10, 100), EAST[3])
        for x, h in line[25:-20:40]:
            p = plan(EAST, x, 0, (h - 7) / 2 - EAST[2])
            mesh.box("Ashlar", [v * 100 for v in p], (230, 550, (h + 3) * 100), EAST[3])
    mesh.write(out / "road_bridge_EastBanks.gltf")
    mesh = gltf_writer.Mesh()
    for sign, name, z in zip((-1, 1), BANKS, (10.54, 8.84), strict=True):
        doc, raw, points = read(src, name)
        # Cut back the Vael approach by 26 cm; preserve its UVs, paint and terrain skirts.
        start = 0 if sign > 0 else len(points) - 6
        for j, (y, dz) in enumerate(
            [(-3.87, -0.9), (-1.95, -0.1), (-1.75, 0), (1.75, 0), (1.95, -0.1), (3.87, -0.9)]
        ):
            p = plan(WEST, 651 * sign, -y, z - WEST[2] + dz)
            if math.dist(points[start + j], p) > 0.4:
                raise ValueError(f"{name}: bank moved")
            points[start + j] = p
            struct.pack_into("<fff", raw, 12 * (start + j), p[0], p[2], p[1])
        for key, fn in [("min", min), ("max", max)]:
            doc["accessors"][0][key] = [fn(p[i] for p in points) for i in (0, 2, 1)]
        doc["buffers"][0]["uri"] = (
            "data:application/octet-stream;base64," + base64.b64encode(raw).decode()
        )
        (out / (name + "_Sound.gltf")).write_text(json.dumps(doc))

        # Splay the end rail into a low stone wing wall beyond the truss.
        for side in (-1, 1):
            rings = []
            for d in range(9):
                t = d / 8
                h = points[start + 2 + sign * 6 * d][2]
                y = side * (2.52 + 0.70 * t)
                rings.append(
                    [
                        plan(WEST, sign * (651 + d), y + dy, h - WEST[2] + dz)
                        for dy, dz in [
                            (-0.14, -0.8),
                            (-0.14, 1.35 - 1.15 * t),
                            (0.14, 1.35 - 1.15 * t),
                            (0.14, -0.8),
                        ]
                    ]
                )
            ribbon(mesh, "Freestone", rings[::sign])
    mesh.write(out / "road_bridge_WestWings.gltf")
