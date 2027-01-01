"""An isolated level round the Inner Sound waterfall, so the kit can be judged in the game
without touching L_World_v2. See landmarks/jade_falls.md.

Crop a generated v2_1 source (host, numpy not needed):
    python3 scripts/jade_test_level.py crop <v2_1 folder> <out folder>
Build the level from it (job, after import_jade_falls.py):
    OC_SRC=<out folder> OC_LEVEL=/Game/World_v2/JadeTest/L_Test_JadeFalls OC_EDITOR=1 \
        bash scripts/ue_run.sh jade_test_level.py level.log

It reads the shared ground, road and sea materials and the kit; everything it saves (its road
and river meshes, ride track and map) is under ROOT. Delete that folder to remove it.
"""

import importlib.util
import json
import math
import shutil
import sys
from itertools import pairwise
from pathlib import Path

ROOT = "/Game/World_v2/JadeTest"
LEVEL = f"{ROOT}/L_Test_JadeFalls"
ROUTE = "Jade"
COMPONENTS = 8


def crop(src, out):
    import make_test_levels as tests

    src, out = Path(src), Path(out)
    out.mkdir(parents=True, exist_ok=True)
    info = json.loads((src / "info.json").read_text())
    site = next(
        s
        for s in json.loads((src / "sites.json").read_text())["landmarks"]
        if s["asset"] == "Waterfall"
    )
    pool = site["xyz"]
    window = tests.window_for_view(info, ("pool", pool, pool), COMPONENTS)
    r0, c0, full = window
    n = COMPONENTS * tests.QUADS + 1
    bounds = tests.world_bounds_cm(info, window, n)
    tests.crop_plane(src / "height.r16", out / "height.r16", full, full, r0, c0, n, 2)
    for layer in info["layers"]:
        name = f"{layer}.r8"
        tests.crop_plane(src / name, out / name, full, full, r0, c0, n, 1)
    roads = tests._copy_roads(str(src), str(out), bounds)
    for name in ("Headwater", "Estuary"):
        shutil.copy2(src / f"{name}.gltf", out)
    trees = [
        t for t in json.loads((src / "trees.json").read_text()) if tests._inside(t[1], t[2], bounds)
    ]
    (out / "trees.json").write_text(json.dumps(trees))
    (out / "sites.json").write_text(json.dumps(dict(landmarks=[site], bridges=[])))

    # The part of the ride inside the map, as an open line past the falls.
    line = json.loads((src / "ride_routes.json").read_text())["routes"][ROUTE]
    near = min(range(len(line)), key=lambda i: math.dist(line[i][:2], pool[:2]))
    line = line[near:] + line[:near]  # the loop from the falls, so neither end wraps
    half = len(line) // 2
    line = line[half:] + line[:half]
    near = len(line) - half
    inside = [tests._inside(x * 100, y * 100, bounds, -15000) for x, y, _ in line]
    first = last = near
    while first and inside[first - 1]:
        first -= 1
    while last + 1 < len(line) and inside[last + 1]:
        last += 1
    line = line[first : last + 1]
    (out / "routes.json").write_text(json.dumps(dict(island=line, routes={ROUTE: line})))
    ride = dict(key=ROUTE, title=ROUTE, closed=False, stretches=[["Inner Sound", 0]], blurb="")
    info.update(size=n, window=window, asset_root=ROOT, rides=[ride], routes=[], views=[])
    (out / "info.json").write_text(json.dumps(info))
    print(
        f"{n} samples, {roads} roads, {len(trees)} trees, {len(line)} m; falls at {near - first} m"
    )


def build(level):
    """The level as steps for the editor's tick."""
    import import_jade_falls
    import unreal  # ty: ignore[unresolved-import]

    lib, src = level.lib, Path(level.SRC)
    if level.LEVEL != LEVEL or ROOT != level.OWN or f"{ROOT}/Ride" != level.RIDE:
        raise RuntimeError(f"{level.LEVEL} with {level.OWN} isn't the isolated test level")
    level.island.FOLDER = level.FOLDER
    water = unreal.load_asset("/Game/World_v2/Sea/M_ClimbSea")
    if not water:
        raise RuntimeError("No saved Inner Sound sea material")
    world = level.fresh_level(level.ground_instance(None))
    yield 30
    yield from level.production_light()
    level.save(world)
    yield 30
    yield from level.roads(None)
    level.track()
    level.sea(water)
    for name in ("Headwater", "Estuary"):
        mesh = next(
            a
            for a in lib.import_file(str(src / f"{name}.gltf"), f"{ROOT}/Water")
            if isinstance(a, unreal.StaticMesh)
        )
        lib.assets.save_loaded_asset(mesh, False)
        actor = lib.mesh_actor(mesh, label=name, folder="Sea", materials={0: water})
        actor.set_actor_enable_collision(False)
        import_jade_falls.out_of_field(actor)
    site = json.loads((src / "sites.json").read_text())["landmarks"][0]
    import_jade_falls.place(lib, site)
    level.save(world)
    yield 30
    level.trees()
    yield 30
    level.save(world)
    clearance(world, src)


def clearance(world, src):
    """Nothing stands in the rider's space along the ride, and the road is under the wheels."""
    import unreal  # ty: ignore[unresolved-import]

    line = json.loads((src / "routes.json").read_text())["island"]
    misses = blocked = 0
    for a, b in pairwise(line):
        yaw = math.atan2(b[1] - a[1], b[0] - a[0])
        for side in (-1.5, 0, 1.5):
            x, y = a[0] - side * math.sin(yaw), a[1] + side * math.cos(yaw)
            hits = []
            for top, bottom in ((0.5, -0.35), (4, 0.5)):
                ends = [unreal.Vector(x * 100, y * 100, (a[2] + z) * 100) for z in (top, bottom)]
                hits.append(
                    unreal.SystemLibrary.line_trace_single(
                        world,
                        *ends,
                        unreal.TraceTypeQuery.TRACE_TYPE_QUERY1,
                        True,
                        [],
                        unreal.DrawDebugTrace.NONE,
                        True,
                    )
                )
            misses += not hits[0]
            blocked += bool(hits[1])
    unreal.log(f"JADE ride {len(line)} m: road misses={misses}, blocked={blocked}")


if __name__ == "__main__":
    here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
    sys.path.insert(0, str(here))
    if "crop" in sys.argv:
        crop(*sys.argv[sys.argv.index("crop") + 1 :][:2])
    else:
        from import_jade_falls import run

        spec = importlib.util.spec_from_file_location("climb_world", here / "climb_world.py")
        climb = importlib.util.module_from_spec(spec)
        climb.OC_LIBRARY = True
        spec.loader.exec_module(climb)
        run(build(climb))
