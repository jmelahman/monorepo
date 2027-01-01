"""The Inner Sound waterfall kit: import, materials and placement. See landmarks/jade_falls.md.

    OC_JADE_FALLS=<kit folder> OC_EDITOR=1 bash scripts/ue_run.sh import_jade_falls.py import.log

OC_STAGE=materials rebuilds only the materials. Everything it writes is in FOLDER; the two
Megascans texture sets are read where they are. inner_sound.py loads `place`.
"""

import importlib.util
import json
import os
import sys
import traceback
from pathlib import Path

import unreal  # ty: ignore[unresolved-import]

FOLDER = "/Game/World_v2/JadeFalls"
ROCK = tuple(f"JadeRock{i}" for i in range(1, 6))
WATER = ("JadeWater", "JadePool", "JadeMist")
SLOTS = {
    **dict.fromkeys(ROCK, ("JadeGranite", "JadeBoulder")),
    "JadeWater": ("JadeCascade",),
    "JadePool": ("JadePool", "JadeRiver"),
    "JadeMist": ("JadeMist",),
}
SCANS = {
    # slot: (texture path stem, tint, repeats of the close grain over the scan)
    "JadeGranite": ("coast/granite_cliff_rivav/T_granite_cliff_rivav", (0.72, 0.71, 0.69), 7),
    "JadeBoulder": ("mountain/tundra_boulder/T_tundra_boulder", (1.45, 1.38, 1.28), 3),
}
# The close grain is the clean middle of the granite atlas: U and V (from the top) start and
# width, and the mean linear green there.
GRAIN = ((0.12, 0.72), (0.12, 0.6))
GRAIN_MEAN = 0.142
# Traces and hardware ray tracing see this share of the rock's triangles; Nanite draws the rest.
FALLBACK = 0.05
LODS = ((1.0, 1.0), (0.35, 0.34), (0.1, 0.11))  # screen size, share of triangles


def mesh_path(name):
    return f"{FOLDER}/{name}/StaticMeshes/SM_{name}"


# --- materials ------------------------------------------------------------------------------


def painted(g):
    """Vertex colour as four scalars."""
    node = g.node(unreal.MaterialExpressionVertexColor)
    out = []
    for channel in "RGBA":
        one = g.node(unreal.MaterialExpressionComponentMask, r=True, g=False, b=False, a=False)
        out.append(g.link(node, one, pin_a=channel))
    return out


def grain(g, repeat):
    """Fine rock at `repeat` times the scan's own scale, for the metres beside the road where one
    2K scan over a 20 m panel has nothing left to show: a shade round 1, and a tangent-space
    tilt to add to the scan's normal. The atlas isn't tileable, so the walk over it turns back
    at each edge, and the tilt turns with it."""
    uv = g.node(
        unreal.MaterialExpressionTextureCoordinate, u_tiling=repeat / 2, v_tiling=repeat / 2
    )
    where, turn = (g.node(unreal.MaterialExpressionAppendVector) for _ in range(2))
    for channel, pin, (low, wide) in zip("rg", "AB", GRAIN, strict=True):
        part = g.link(g.mask(uv, channel), g.node(unreal.MaterialExpressionFrac))
        centred = g.add(g.mul(part, 2.0), -1.0)
        fold = g.link(centred, g.node(unreal.MaterialExpressionAbs))  # 1 to 0 and back to 1
        g.link(g.add(g.mul(fold, wide), low), where, pin)
        steep = g.saturate(g.add(g.mul(centred, 1000.0), 0.5))
        g.link(g.add(g.mul(steep, 2.0), -1.0), turn, pin)
    scan = SCANS["JadeGranite"][0]
    colour, bump = (unreal.load_asset(f"/Game/Megascans/{scan}_{k}") for k in "DN")
    shade = g.add(g.mul(g.mask(g.sample(colour, where), "g"), 0.75 / GRAIN_MEAN), 0.25)
    tilt = g.mul(g.mul(g.mask(g.sample(bump, where, "normal"), "rg"), turn), 0.8)
    flat = g.node(unreal.MaterialExpressionAppendVector)
    g.link(tilt, flat, "A")
    g.link(g.const(0.0), flat, "B")
    return shade, flat


def stone(lib, slot):
    scan, tint, repeat = SCANS[slot]
    colour, bump = (unreal.load_asset(f"/Game/Megascans/{scan}_{k}") for k in "DN")
    if not colour or not bump:
        raise RuntimeError(f"Missing scan textures for {slot}")
    g = lib.Graph("M_" + slot, FOLDER, in_place=True)
    wet, moss, light, tone = painted(g)
    scan_colour = g.sample(colour)
    speck, tilt = grain(g, repeat)
    shade = g.mul(g.mul(g.add(g.mul(tone, 0.5), 0.72), light), speck)
    base = g.mul(g.mul(g.mask(scan_colour, "rgb"), g.param("tint", tint)), shade)
    cover = g.saturate(g.mul(moss, g.add(g.mask(scan_colour, "g"), 0.55)))
    base = g.lerp(base, g.param("moss", (0.045, 0.062, 0.014)), g.mul(cover, 0.8))
    base = g.mul(base, g.lerp(g.const((1, 1, 1)), g.param("wet", (0.3, 0.33, 0.36)), wet))
    g.output(
        base,
        g.add(g.mask(g.sample(bump, kind="normal"), "rgb"), tilt),
        rough=g.add(g.mul(wet, -0.55), 0.86),
        ao=light,
    )
    return g.finish(used_with_nanite=True)


def drift(g, tile, speed, offset=(0.0, 0.0)):
    """UV0 tiled, then moved `speed` repeats a second. Panning last keeps the panner's wrap
    on a whole repeat of the texture."""
    uv = g.node(unreal.MaterialExpressionTextureCoordinate, u_tiling=tile[0], v_tiling=tile[1])
    if offset != (0.0, 0.0):
        uv = g.add(uv, g.node(unreal.MaterialExpressionConstant2Vector, r=offset[0], g=offset[1]))
    pan = g.node(unreal.MaterialExpressionPanner, speed_x=speed[0], speed_y=speed[1])
    return g.link(uv, pan, "Coordinate")


def translucent(g, lit=True):
    g.material.set_editor_property("blend_mode", unreal.BlendMode.BLEND_TRANSLUCENT)
    mode = unreal.TranslucencyLightingMode
    g.material.set_editor_property(
        "translucency_lighting_mode",
        mode.TLM_SURFACE_PER_PIXEL_LIGHTING if lit else mode.TLM_VOLUMETRIC_NON_DIRECTIONAL,
    )


def softened(g, normal, amount):
    return g.lerp(g.const((0, 0, 1)), normal, g.const(amount))


def cascade(lib, maps):
    """V runs along the fall by time in the air over 1.5 s, so a steady pan accelerates
    down the drop as falling water does."""
    g = lib.Graph("M_JadeCascade", FOLDER, in_place=True)
    translucent(g)
    thick, hit, _, _ = painted(g)
    main = drift(g, (1, 0.62), (0, -0.62 / 1.5))
    body = g.add(
        g.mul(g.mask(g.sample(maps["JadeStreaks"], main, "linear"), "r"), 0.62),
        g.mul(
            g.mask(
                g.sample(
                    maps["JadeStreaks"],
                    drift(g, (1.7, 0.43), (0, -0.43 / 1.5 * 0.9), (0.3, 0.2)),
                    "linear",
                ),
                "g",
            ),
            0.38,
        ),
    )
    alpha = g.saturate(g.mul(g.add(g.add(body, thick), -1.02), 3.2))
    white = g.saturate(g.add(g.mul(body, 1.1), g.mul(hit, 0.3)))
    g.output(
        g.lerp(g.const((0.66, 0.74, 0.77)), g.const((0.95, 0.97, 0.97)), white),
        softened(g, g.sample(maps["JadeStreaks_N"], main, "normal"), 0.6),
        rough=0.35,
        opacity=g.mul(alpha, 0.96),
    )
    return g.finish(two_sided=True)


def basin(lib, maps, name, flow):
    """Plunge pool and lip rapid: foam lace over dark water, moved `flow` repeats a second."""
    g = lib.Graph("M_" + name, FOLDER, in_place=True)
    translucent(g)
    foam, _, _, cover = painted(g)
    lace = g.add(
        g.mul(
            g.mask(g.sample(maps["JadeFoam"], drift(g, (1, 1), (0.01, flow)), "linear"), "r"), 0.65
        ),
        g.mul(
            g.mask(
                g.sample(
                    maps["JadeFoam"],
                    drift(g, (2.3, 2.3), (-0.05, flow * 2.3 * 1.4), (0.4, 0.1)),
                    "linear",
                ),
                "g",
            ),
            0.35,
        ),
    )
    white = g.saturate(g.mul(g.add(g.add(lace, foam), -1), 3))
    ripple = g.sample(maps["JadeFoam_N"], drift(g, (1.6, 1.6), (0.03, flow * 1.6)), "normal")
    fade = g.node(unreal.MaterialExpressionDepthFade, fade_distance_default=25.0)
    g.link(cover, fade, "Opacity")
    g.output(
        g.lerp(g.const((0.018, 0.05, 0.05)), g.const((0.8, 0.86, 0.86)), white),
        softened(g, ripple, 0.5),
        rough=g.add(g.mul(white, 0.5), 0.07),
        opacity=fade,
    )
    return g.finish(two_sided=True)


def mist(lib, maps):
    """Spray cards: a soft puff broken by foam noise rising through it, faded at contact and
    near the eye."""
    g = lib.Graph("M_JadeMist", FOLDER, in_place=True)
    translucent(g, lit=False)
    strength, shift, _, _ = painted(g)
    puff = g.mask(g.sample(maps["JadeMist"], None, "linear"), "r")
    slide = g.node(unreal.MaterialExpressionAppendVector)
    g.link(shift, slide, "A")
    g.link(g.mul(shift, 0.37), slide, "B")
    veil = g.mask(
        g.sample(maps["JadeFoam"], g.add(drift(g, (0.45, 0.45), (0.012, 0.055)), slide), "linear"),
        "g",
    )
    depth = g.node(unreal.MaterialExpressionPixelDepth)
    near = g.saturate(g.mul(g.add(depth, -300.0), 1 / 900))
    thick = g.mul(g.mul(puff, strength), g.add(g.mul(veil, 0.8), 0.35))
    fade = g.node(unreal.MaterialExpressionDepthFade, fade_distance_default=350.0)
    g.link(g.saturate(g.mul(thick, near)), fade, "Opacity")
    g.output(g.const((0.86, 0.9, 0.92)), rough=1.0, opacity=fade)
    return g.finish(two_sided=True)


def materials(lib, src):
    maps = {}
    for name in ("JadeStreaks", "JadeStreaks_N", "JadeFoam", "JadeFoam_N", "JadeMist"):
        normal = name.endswith("_N")
        maps[name] = lib.texture(
            name, "normal" if normal else "linear", str(Path(src) / f"{name}.png"), FOLDER
        )
    yield 5
    made = {}
    for slot in SCANS:
        made[slot] = stone(lib, slot)
        yield 10
    for name, build in (
        ("JadeCascade", lambda: cascade(lib, maps)),
        ("JadePool", lambda: basin(lib, maps, "JadePool", 0.11)),
        ("JadeRiver", lambda: basin(lib, maps, "JadeRiver", -0.8)),
        ("JadeMist", lambda: mist(lib, maps)),
    ):
        made[name] = build()
        yield 10
    return made


# --- meshes ---------------------------------------------------------------------------------


def import_mesh(lib, src, name):
    task = unreal.AssetImportTask()
    task.filename = str(Path(src) / f"{name}.glb")
    task.destination_path = FOLDER
    task.destination_name = f"SM_{name}"
    task.replace_existing = task.automated = True
    task.save = False
    lib.tools.import_asset_tasks([task])
    mesh = unreal.load_asset(mesh_path(name))
    if not isinstance(mesh, unreal.StaticMesh):
        raise RuntimeError(f"{name} did not import to {mesh_path(name)}")
    return mesh


def dress(lib, mesh, name, made):
    """Slots by name, no simple collision, then Nanite for rock or plain LODs for water."""
    editor = lib.editor_subsystem(unreal.StaticMeshEditorSubsystem)
    slots = mesh.get_editor_property("static_materials")
    found = [str(s.material_slot_name) for s in slots]
    if sorted(found) != sorted(SLOTS[name]):
        raise RuntimeError(f"{name} has slots {found}")
    mesh.set_editor_property(
        "static_materials",
        [
            unreal.StaticMaterial(made[n], s.material_slot_name, s.uv_channel_data)
            for n, s in zip(found, slots, strict=True)
        ],
    )
    editor.remove_collisions(mesh)
    settings = mesh.get_editor_property("nanite_settings")
    settings.set_editor_property("enabled", name in ROCK)
    if name in ROCK:
        settings.set_editor_property("generate_fallback", unreal.NaniteGenerateFallback.ENABLED)
        settings.set_editor_property(
            "fallback_target", unreal.NaniteFallbackTarget.PERCENT_TRIANGLES
        )
        settings.set_editor_property("fallback_percent_triangles", FALLBACK)
    editor.set_nanite_settings(mesh, settings, True)
    if name == "JadeWater":
        options = unreal.StaticMeshReductionOptions()
        options.set_editor_property("auto_compute_lod_screen_size", False)
        levels = []
        for screen, share in LODS:
            level = unreal.StaticMeshReductionSettings()
            level.set_editor_property("screen_size", screen)
            level.set_editor_property("percent_triangles", share)
            levels.append(level)
        options.set_editor_property("reduction_settings", levels)
        if editor.set_lods(mesh, options) != len(LODS):
            raise RuntimeError("Cascade LODs failed")
    lib.assets.save_loaded_asset(mesh, False)
    counts = [mesh.get_num_triangles(i) for i in range(editor.get_lod_count(mesh))]
    box = mesh.get_bounding_box()
    unreal.log(f"JADE {name}: triangles {counts}, {box.min} to {box.max}")


def build(lib, src, meshes=True):
    made = yield from materials(lib, src)
    if not meshes:
        return
    for name in (*ROCK, *WATER):
        dress(lib, import_mesh(lib, src, name), name, made)
        spare = f"{FOLDER}/{name}/Materials"  # the importer's own, now unused
        if lib.assets.does_directory_exist(spare):
            lib.assets.delete_directory(spare)
        yield 10


# --- placement ------------------------------------------------------------------------------


def out_of_field(actor):
    """Keep a very large mesh out of Lumen's distance field. It gets at most 128 steps a side, so
    the rock's are 3 m and the upper river's 13 m: they swallow the cliff's face, every light probe
    before it counts as hidden, and at Medium the rock goes dark blue."""
    actor.static_mesh_component.set_editor_property("affect_distance_field_lighting", False)


def place(lib, site):
    """The kit in the open level, true to scale: every mesh has its origin at the plunge pool,
    which is the surveyed audio anchor, and its axes along the world's."""
    pool = [v * 100 for v in site["xyz"]]
    for name in (*ROCK, *WATER):
        mesh = unreal.load_asset(mesh_path(name))
        if not isinstance(mesh, unreal.StaticMesh):
            raise RuntimeError(f"Missing {mesh_path(name)}; run import_jade_falls.py first")
        actor = lib.mesh_actor(mesh, tuple(pool), label=name, folder="Features/Landmarks")
        actor.set_editor_property("is_spatially_loaded", False)
        part = actor.static_mesh_component
        # The streamer judges a texture by UV0 alone, so it would load too few mips for the grain.
        if name in ROCK:
            part.set_editor_property("force_mip_streaming", True)
            out_of_field(actor)
        if name in WATER:
            actor.set_actor_enable_collision(False)
            part.set_cast_shadow(False)
        if name == "JadeMist":
            part.set_editor_property("translucency_sort_priority", 1)
        low, high = actor.static_mesh_component.get_local_bounds()
        if name == "JadeWater" and not (low.z < 0 and 0 <= high.z - site["drop_m"] * 100 < 400):
            raise RuntimeError(f"The cascade is {high.z / 100:.1f} m for {site['drop_m']} m")
        if name == "JadePool":
            # Its basin is modelled round the origin, so the origin is where the water lands.
            origin = actor.get_actor_location()
            error = max(
                abs(a - b) for a, b in zip((origin.x, origin.y, origin.z), pool, strict=True)
            )
            inside = low.x < -800 and high.x > 800 and low.y < -800 and high.y > 800
            unreal.log(f"Inner Sound pool cm: {origin}; placement error {error:.3f} cm")
            if error > 1 or not inside:
                raise RuntimeError("JadePool missed the surveyed audio anchor")


# --- running in the editor ------------------------------------------------------------------


def run(steps):
    """Step a generator from the editor's tick, as climb_world.py does, then quit."""
    state = dict(wait=30, busy=False)

    def tick(_delta):
        if state["busy"]:
            return
        if state["wait"] > 0:
            state["wait"] -= 1
            return
        state["busy"] = True
        try:
            state["wait"] = next(steps) or 10
        except StopIteration:
            unreal.log("JADE done")
            unreal.unregister_slate_post_tick_callback(handle)
            unreal.SystemLibrary.quit_editor()
        except Exception:
            unreal.log_error(f"JADE failed: {traceback.format_exc()}")
            unreal.unregister_slate_post_tick_callback(handle)
            unreal.SystemLibrary.quit_editor()
        finally:
            state["busy"] = False

    unreal.EditorPythonScripting.set_keep_python_script_alive(True)
    handle = unreal.register_slate_post_tick_callback(tick)


if __name__ == "__main__":
    here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
    sys.path.insert(0, str(here))
    spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
    ue = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(ue)
    kit = Path(os.environ["OC_JADE_FALLS"])
    unreal.log(f"JADE kit {json.loads((kit / 'jade_stats.json').read_text())['triangles']}")
    run(build(ue, kit, os.environ.get("OC_STAGE") != "materials"))
