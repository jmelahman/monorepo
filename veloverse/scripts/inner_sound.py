"""Editor-only dressing and trace checks for /Game/World_v2. Never save the source kits."""

import json
import math
from pathlib import Path

import inner_baths
import unreal  # ty: ignore[unresolved-import]
import world_bridges
import world_landmarks
from import_cliff_arch import kit as cliff
from import_stone_river import kit as stone


def offset(point, yaw, forward=0, right=0, up=0):
    x, y, z = point
    c, s = math.cos(math.radians(yaw)), math.sin(math.radians(yaw))
    return x + c * forward - s * right, y + s * forward + c * right, z + up


def deck_joints(lib, src, sites):
    """Seat the open ribbon ends on short asphalt sills, 2 cm below the wearing course."""
    cube = unreal.load_asset("/Engine/BasicShapes/Cube")
    asphalt = unreal.load_asset("/Game/World/Bridges/StoneRiver/M_StoneRiver_Macadam")

    def sill(label, xyz, yaw, pitch):
        # Engine cube is a metre on each axis. Span the join on both sides, including
        # the skew of the last approach row relative to the straight bridge deck.
        lib.mesh_actor(
            cube,
            (xyz[0] * 100, xyz[1] * 100, xyz[2] * 100 - 14),
            yaw,
            (0.8, 4.5, 0.2),
            label=label,
            folder="Features/Signature",
            materials={0: asphalt},
            pitch=pitch,
        )

    routes = json.loads((Path(src) / "ride_routes.json").read_text())["network"]["roads"]
    lines = {r["key"]: r["xyz"] for r in routes}
    for site in sites["bridges"]:
        if site["asset"] not in ("StoneRiver", "CliffArch"):
            continue
        line = lines[site["link"]]
        centre = min(range(len(line)), key=lambda i: math.dist(line[i], site["xyz"]))
        half = round(site["span_m"] / 2)
        for end in (centre - half, centre + half):
            sill(f"{site['asset']}_Joint_{end}", line[end], site["yaw_deg"], site["pitch"])
    for key in ("MU", "NQ"):
        a, b = lines[key][-2:]
        yaw = math.degrees(math.atan2(b[1] - a[1], b[0] - a[0]))
        sill(f"{key}_End", b, yaw, 0)


def place(lib, src, water):
    sites = json.loads((Path(src) / "sites.json").read_text())
    meshes = world_landmarks.checked_meshes()
    deck_joints(lib, src, sites)
    box = meshes["Glacier"].get_bounding_box()
    if abs(box.min.y + 24050) < 5:
        flip = (1, -1, 1)
    elif abs(box.max.y - 24050) < 5:
        flip = (-1, 1, 1)
    else:
        raise RuntimeError("Unrecognized landmark FBX axes")
    for kit in (stone, cliff):
        site = next(b for b in sites["bridges"] if b["asset"] == kit.stem)
        pos = offset(site["xyz"], 0, up=-0.02)
        lib.mesh_actor(
            world_bridges.check(kit),
            tuple(v * 100 for v in pos),
            site["yaw_deg"],
            label=kit.stem,
            folder="Features/Signature",
            pitch=site["pitch"],
        )
    yield 5
    for site in sites["landmarks"]:
        name = site["asset"]
        pos, yaw = site["xyz"], site["yaw_deg"]
        scale = (1, 1, 1)
        if name == "Lantern Cut":
            continue  # Runtime procedural shell in RideCave.cpp
        if name == "SeaArch":
            # The arch is bored through local Y. Centre the wave cave at road height.
            scale = (site["scale"],) * 3
            yaw -= 90
            pos = offset(pos, yaw, -1.95, 0, -7.5)
        elif name == "BasaltHeadland":
            pos = offset(pos, yaw, right=-68, up=-27)
            yaw -= 90
        elif name == "MoorTors":
            pos = offset(pos, yaw, right=48, up=-9)
        elif name == "Glacier":
            yaw -= 90
            pos = offset(pos, yaw, 12, 24, -10)
        elif name == "Waterfall":
            # Local +Y upstream. Pin (-5,-16,23.5) to the pool; 90.28 is the lip.
            yaw += 90
            scale = (0.38, 0.32, site["drop_m"] / (90.28 - 23.5))
            pos = offset(pos, yaw, 5 * scale[0], 16 * scale[1], -23.5 * scale[2])
        for part in ("FallsRock", "FallsWater") if name == "Waterfall" else (name,):
            actor = lib.mesh_actor(
                meshes[part],
                tuple(v * 100 for v in pos),
                yaw,
                tuple(a * b for a, b in zip(scale, flip, strict=True)),
                label=part,
                folder="Features/Landmarks",
            )
            if part == "FallsWater":
                # FBX reflects one horizontal axis; transform the actual basin back to world cm.
                origin = actor.get_actor_location()
                size = actor.get_actor_scale3d()
                pool = offset(
                    (origin.x, origin.y, origin.z),
                    actor.get_actor_rotation().yaw,
                    -500 * flip[0] * size.x,
                    -1600 * flip[1] * size.y,
                    2350 * size.z,
                )
                error = math.dist(pool, [v * 100 for v in site["xyz"]])
                unreal.log(f"Inner Sound pool cm: {pool}; placement error {error:.3f} cm")
                if error > 1:
                    raise RuntimeError("FallsWater pool missed the surveyed audio anchor")
        yield 5
    yield from inner_baths.place(lib, src)
    for name in ("Headwater", "Estuary", "Crater"):
        mesh = next(
            a
            for a in lib.import_file(str(Path(src) / (name + ".gltf")), "/Game/World_v2/Water")
            if isinstance(a, unreal.StaticMesh)
        )
        lib.assets.save_loaded_asset(mesh, False)
        actor = lib.mesh_actor(mesh, label=name, folder="Sea", materials={0: water})
        actor.set_actor_enable_collision(False)
        actor.set_editor_property("is_spatially_loaded", False)
        yield 10


def sweep(world, src):
    spec = json.loads((Path(src) / "ride_routes.json").read_text())
    lines = {r["key"]: r["xyz"] for r in spec["network"]["roads"]}
    sites = json.loads((Path(src) / "sites.json").read_text())

    def trace(x, y, z, top, bottom):
        return unreal.SystemLibrary.line_trace_single(
            world,
            unreal.Vector(x * 100, y * 100, (z + top) * 100),
            unreal.Vector(x * 100, y * 100, (z + bottom) * 100),
            unreal.TraceTypeQuery.TRACE_TYPE_QUERY1,
            True,
            [],
            unreal.DrawDebugTrace.NONE,
            True,
        )

    checks = []
    for site in sites["bridges"] + sites["landmarks"]:
        if site["asset"] in ("CliffArch", "StoneRiver", "SeaArch"):
            line = lines[site["link"]]
            i = min(range(len(line)), key=lambda j: math.dist(line[j], site["xyz"]))
            n = round(site.get("span_m", 50) / 2) + 4
            checks.append((site["asset"], line[i - n : i + n + 1]))
    for k in ("BA", "FJ", "JF", "NQ", "RJ", "FM", "MU", "NS"):
        checks.append((k, lines[k]))
    failures = []
    for name, line in checks:
        misses = []
        blocked = []
        for i, p in enumerate(line):
            a, b = line[max(0, i - 1)], line[min(i + 1, len(line) - 1)]
            yaw = math.degrees(math.atan2(b[1] - a[1], b[0] - a[0]))
            for side in (-1.5, 0, 1.5):
                x, y, z = offset(p, yaw, right=side)
                hit = trace(x, y, z, 0.5, -0.35)
                if not hit or abs(hit.to_tuple()[4].z / 100 - z) > 0.10:
                    misses.append((i, side))
                if trace(x, y, z, 4, 0.5):
                    blocked.append((i, side))
            if i % 400 == 399:
                yield 1
        unreal.log(
            f"Inner trace {name}: {3 * len(line)} samples; "
            f"deck misses={len(misses)} {misses[:4]}; "
            f"blocked={len(blocked)} {blocked[:4]}"
        )
        if misses or blocked:
            failures.append(name)
        yield 2
    if failures:
        raise RuntimeError(f"Inner Sound trace failed: {', '.join(failures)}")
