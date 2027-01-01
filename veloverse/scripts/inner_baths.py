"""Inner Sound dress only. All generated materials and meshes belong to World_v2."""

from pathlib import Path

import unreal  # ty: ignore[unresolved-import]

FOLDER = "/Game/World_v2/Baths"


def material(lib, name):
    g = lib.Graph("M_" + name, FOLDER, in_place=True)
    vertex = g.node(unreal.MaterialExpressionVertexColor)
    if name == "Vapour":
        g.material.set_editor_property("blend_mode", unreal.BlendMode.BLEND_TRANSLUCENT)
        drift = g.mul(g.node(unreal.MaterialExpressionTime), g.const((-13, -4, -42)))
        position = g.add(g.node(unreal.MaterialExpressionWorldPosition), drift)
        noise = g.node(
            unreal.MaterialExpressionNoise, scale=0.014, levels=4, output_min=-0.2, output_max=0.62
        )
        g.link(position, noise, "World Position")
        g.output(colour=(0.86, 0.89, 0.91), opacity=g.mul(g.mask(vertex, "r"), g.saturate(noise)))
        return g.finish(two_sided=True)

    colour = g.mask(vertex, "rgb")
    if name == "Spring":
        waves = unreal.load_asset("/Game/World_v2/Sea/T_SeaWaves_N")
        uv = g.node(unreal.MaterialExpressionPanner, speed_x=0.026, speed_y=0.017)
        ripple = g.sample(waves, uv, "normal")
        g.output(colour, g.lerp(g.const((0, 0, 1)), ripple, g.const(0.23)), rough=0.25)
    else:
        stone = unreal.load_asset("/Game/World/Landmarks/VaelFalls/Granite_N")
        g.output(
            g.mul(colour, g.world_noise(0.042, 0.52, 1.12)),
            g.sample(stone, kind="normal"),
            rough=0.67,
        )
    return g.finish()


def place(lib, src):
    for name in ("Spring", "Sinter", "Vapour"):
        mesh = next(
            a
            for a in lib.import_file(str(Path(src) / (name + ".gltf")), FOLDER)
            if isinstance(a, unreal.StaticMesh)
        )
        lib.assets.save_loaded_asset(mesh, False)
        actor = lib.mesh_actor(
            mesh, label=name, folder="Features/Baths", materials={0: material(lib, name)}
        )
        actor.set_actor_enable_collision(False)
        if name == "Vapour":
            actor.static_mesh_component.set_cast_shadow(False)
        yield 10
