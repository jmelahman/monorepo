"""Read-only dump of L_World for the road-clearance check (ue_run.sh, OC_EDITOR=1): every static
mesh instance's transform (cm, degrees) and every solid mesh's vertices and triangles. Saves
nothing to the project. OC_PROBE_OUT: where to write. OC_PROBE_SCRIPTS: veloverse/scripts.
OC_PROBE_ONLY: a pattern; only meshes whose path matches it are dumped. OC_PROBE_POINTS: a JSON list
of [x, y] in cm; points.json gets the built landscape's height at each (null where it has none).
The triangles are those a complex trace hits: Nanite's fallback, not what is drawn.
OC_LEVEL and OC_SRC default to the hub, not oc_climb's old L_Hero."""

import array
import importlib.util
import json
import os
import re
import sys
import traceback

import unreal

W, OUT = os.environ["OC_PROBE_SCRIPTS"], os.environ["OC_PROBE_OUT"]
sys.path.insert(0, W)
import oc_map  # noqa: E402

os.environ.setdefault("OC_LEVEL", oc_map.resolve_level())
os.environ.setdefault("OC_SRC", "/workspace/ue/world_gen/ride_hub")
spec = importlib.util.spec_from_file_location("oc_climb", f"{W}/oc_climb.py")
ops = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ops)
log = unreal.log
ONLY = re.compile(os.environ.get("OC_PROBE_ONLY", ""))
# Ground cover the road fold hides, far too many to matter here: counted, not dumped.
SOFT = (
    "/Climb/Blades/",
    "/PN_MeadowFlowers/",
    "beach_grass",
    "ground_patch_root",
    "_fern/",
    "/fern/",
)


def row(t):
    p, r, s = t.translation, t.rotation.rotator(), t.scale3d
    return (p.x, p.y, p.z, r.yaw, r.pitch, r.roll, s.x, s.y, s.z)


def dump_mesh(mesh, n):
    sections = []
    materials = mesh.get_editor_property("static_materials")
    with open(f"{OUT}/mesh_{n}.bin", "wb") as f:
        for s in range(mesh.get_num_sections(0)):
            got = unreal.ProceduralMeshLibrary.get_section_from_static_mesh(mesh, 0, s)
            verts, tris, uvs = got[0], got[1], got[3]
            v = array.array("f")
            for i, p in enumerate(verts):
                uv = uvs[i] if i < len(uvs) else unreal.Vector2D(0, 0)
                v.extend((p.x, p.y, p.z, uv.x, uv.y))
            v.tofile(f)
            array.array("i", tris).tofile(f)
            slot = materials[s] if s < len(materials) else None
            sections.append(
                {
                    "material": str(slot.material_slot_name) if slot else "",
                    "nv": len(verts),
                    "nt": len(tris),
                }
            )
    b = mesh.get_bounding_box()
    return {
        "file": f"mesh_{n}.bin",
        "sections": sections,
        "low": [b.min.x, b.min.y, b.min.z],
        "high": [b.max.x, b.max.y, b.max.z],
    }


def ground(world, x, y):
    """The built landscape's height (cm) at x, y, or None."""
    hits = unreal.SystemLibrary.line_trace_multi(
        world,
        unreal.Vector(x, y, 200000),
        unreal.Vector(x, y, -50000),
        unreal.TraceTypeQuery.ECC_VISIBILITY,
        True,
        [],
        unreal.DrawDebugTrace.NONE,
        True,
    )
    for hit in hits or []:
        parts = hit.to_tuple()
        if any(isinstance(p, unreal.LandscapeProxy) for p in parts):
            return parts[5].z
    return None


def main():
    os.makedirs(OUT, exist_ok=True)
    cw = ops._old_build()
    cw.open_level()
    yield 120
    actors = unreal.get_editor_subsystem(unreal.EditorActorSubsystem).get_all_level_actors()
    if len([a for a in actors if isinstance(a, unreal.LandscapeProxy)]) < 2:
        raise RuntimeError("the landscape isn't loaded")
    log(f"PROBE {len(actors)} actors")
    if os.environ.get("OC_PROBE_POINTS"):
        world = unreal.get_editor_subsystem(unreal.UnrealEditorSubsystem).get_editor_world()
        with open(os.environ["OC_PROBE_POINTS"]) as f:
            points = json.load(f)
        with open(f"{OUT}/points.json", "w") as f:
            json.dump([ground(world, x, y) for x, y in points], f)
    comps, meshes, n = [], {}, 0
    for k, actor in enumerate(actors):
        if isinstance(actor, unreal.LandscapeProxy):
            continue
        for comp in actor.get_components_by_class(unreal.StaticMeshComponent):
            mesh = comp.get_editor_property("static_mesh")
            if mesh is None:
                continue
            path = mesh.get_path_name()
            instanced = isinstance(comp, unreal.InstancedStaticMeshComponent)
            count = comp.get_instance_count() if instanced else 1
            entry = {
                "label": actor.get_actor_label(),
                "class": actor.get_class().get_name(),
                "folder": str(actor.get_folder_path()),
                "mesh": path,
                "n": count,
                "visible": bool(comp.is_visible()),
                "hidden": bool(actor.is_hidden_ed() or actor.get_editor_property("hidden")),
            }
            comps.append(entry)
            if any(s in path for s in SOFT) or not count or not ONLY.search(path):
                continue
            data = array.array("d")
            if instanced:
                for i in range(count):
                    data.extend(row(comp.get_instance_transform(i, True)))
            else:
                data.extend(row(comp.get_world_transform()))
            entry["file"] = f"comp_{len(comps)}.bin"
            with open(f"{OUT}/{entry['file']}", "wb") as f:
                data.tofile(f)
            if path not in meshes:
                meshes[path] = dump_mesh(mesh, n)
                n += 1
            if count > 2000:
                yield 1
        if k % 100 == 0:
            yield 1
    with open(f"{OUT}/index.json", "w") as f:
        json.dump({"components": comps, "meshes": meshes}, f)
    log(f"PROBE done: {len(comps)} components, {len(meshes)} meshes")


steps, wait, busy = main(), 0, False


def tick(_delta):
    global wait, busy
    if busy:
        return
    if wait > 0:
        wait -= 1
        return
    busy = True
    try:
        frames = next(steps)
        wait = 10 if frames is None else frames
    except StopIteration:
        unreal.unregister_slate_post_tick_callback(handle)
        unreal.SystemLibrary.quit_editor()
    except Exception:
        unreal.log_error(f"PROBE failed: {traceback.format_exc()}")
        unreal.unregister_slate_post_tick_callback(handle)
        unreal.SystemLibrary.quit_editor()
    finally:
        busy = False


unreal.EditorPythonScripting.set_keep_python_script_alive(True)
handle = unreal.register_slate_post_tick_callback(tick)
