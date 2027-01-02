"""Editor-only dressing and trace checks for /Game/World_v2. Never save the source kits."""

import json
import math
from pathlib import Path

import import_jade_falls
import inner_baths
import inner_city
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


def ground_layer_names(info):
    """Return deduplicated landscape layer names for /Game/World_v2 (base + extra_layers)."""
    names = list(info["layers"])
    for extra in info.get("extra_layers", []):
        if extra not in names:
            names.append(extra)
    return names


def road_material_spec(info):
    """Isolated /Game/World_v2/MI_WorldRoad_v2 spec; never touches /Game/World/MI_WorldRoad."""
    return {
        "name": "MI_WorldRoad_v2",
        "folder": "/Game/World_v2",
        "parent": "/Game/World/Road/M_ClimbRoad",
        "scalars": {
            "road half": float(info.get("road_half", 2.25)),
            "shoulder width": 0.25,
            "shoulder share": 0.45,
            "edge soil reach": 0.12,
            "ground blend": 0.65,
            "darken": 0.34,
            "line": 1.0,
            "edge line": 1.0,
            "fresh": 0.78,
        },
        "vectors": {"warm": [1.0, 1.0, 0.97]},
    }


def asset_maps(src):
    """Return paths to v2_1 road_dist.png, canopy.png, and ground_cover.json under src."""
    root = Path(src)
    return {
        name: root / name
        for name in ("road_dist.png", "canopy.png", "ground_cover.json")
        if (root / name).exists()
    }


def ground_cover_groups(src):
    """Group ground_cover.json rows by (biome, slug) for instanced StaticMesh placement."""
    path = Path(src) / "ground_cover.json"
    if not path.exists():
        return {}
    rows = json.loads(path.read_text())
    groups = {}
    for row in rows:
        key = (row["biome"], row["slug"])
        groups.setdefault(key, []).append(row)
    return groups


def import_maps(lib, src, dry_run=False):
    """Import road_dist.png and canopy.png into /Game/World_v2/Road as non-sRGB masks."""
    maps = asset_maps(src)
    imported = []
    for name in ("road_dist.png", "canopy.png"):
        path = maps.get(name)
        if path is None:
            continue
        if dry_run:
            imported.append(f"/Game/World_v2/Road/{path.stem}")
            continue
        tex = next(
            a
            for a in lib.import_file(str(path), "/Game/World_v2/Road")
            if isinstance(a, unreal.Texture)
        )
        tex.set_editor_property("srgb", False)
        tex.set_editor_property("compression_settings", unreal.TextureCompressionSettings.TC_MASKS)
        tex.set_editor_property("never_stream", True)
        lib.assets.save_loaded_asset(tex, False)
        imported.append(tex.get_path_name())
    return imported


def place_ground_cover(lib, src, dry_run=False):
    """Instance ground_cover.json using existing live-world Megascans StaticMeshes."""
    groups = ground_cover_groups(src)
    if dry_run:
        return {f"{b}/{s}": len(rows) for (b, s), rows in sorted(groups.items())}
    if not groups:
        return {}
    inst = lib.Instances("GroundCover")
    counts = {}
    for (biome, slug), rows in sorted(groups.items()):
        folder = f"/Game/Megascans/{biome}/{slug}"
        paths = unreal.EditorAssetLibrary.list_assets(folder, recursive=True)
        meshes = [
            a for a in (unreal.load_asset(p) for p in paths) if isinstance(a, unreal.StaticMesh)
        ]
        if not meshes:
            unreal.log_warning(f"Inner Sound ground cover missing meshes: {folder}")
            continue
        for i, row in enumerate(rows):
            mesh = meshes[i % len(meshes)]
            x, y, z = row["xyz_cm"]
            inst.add(mesh, (x, y, z), float(row["yaw"]), float(row["scale"]))
        counts[f"{biome}/{slug}"] = len(rows)
    inst.commit(cull=18000.0, shadows=False, wpo=False)
    unreal.log(f"Inner Sound ground cover placed: {sum(counts.values())} instances")
    return counts


def place(lib, src, water):
    sites = json.loads((Path(src) / "sites.json").read_text())
    meshes = world_landmarks.checked_meshes()
    for name in ("SeaArch", "MoorTors"):
        copy = unreal.load_asset(f"/Game/World_v2/Landmarks/{name}_IS/{name}_IS")
        if copy:
            meshes[name] = copy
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
        if name == "Waterfall":
            import_jade_falls.place(lib, site)
            yield 5
            continue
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
        actor = lib.mesh_actor(
            meshes[name],
            tuple(v * 100 for v in pos),
            yaw,
            tuple(a * b for a, b in zip(scale, flip, strict=True)),
            label=name,
            folder="Features/Landmarks",
        )
        if name in ("SeaArch", "MoorTors"):
            # Keep huge landmarks out of Medium's distance field (39e98cfa6) and
            # force close-grain texture mips in (e97b3c1a3).
            import_jade_falls.out_of_field(actor)
            actor.static_mesh_component.set_editor_property("force_mip_streaming", True)
        yield 5
    yield from inner_baths.place(lib, src)
    yield from inner_city.place(lib, src)
    import_maps(lib, src)
    place_ground_cover(lib, src)
    yield 5
    for name in ("Headwater", "Estuary", "Crater"):
        mesh = next(
            a
            for a in lib.import_file(str(Path(src) / (name + ".gltf")), "/Game/World_v2/Water")
            if isinstance(a, unreal.StaticMesh)
        )
        lib.assets.save_loaded_asset(mesh, False)
        actor = lib.mesh_actor(mesh, label=name, folder="Sea", materials={0: water})
        actor.set_actor_enable_collision(False)
        import_jade_falls.out_of_field(actor)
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
