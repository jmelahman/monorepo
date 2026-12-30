"""Independent rock and animated cascade, no level edits. See landmarks/waterfall.md."""

import hashlib
import importlib.util
import json
import os
import sys
from pathlib import Path

FOLDER = "/Game/World/Landmarks/VaelFalls"
MESHES = {"FallsRock": "Granite", "FallsWater": "Cascade"}
MAPS = {"Granite": 4096, "Granite_N": 4096, "Granite_ORM": 4096, "Cascade": 2048, "Cascade_N": 2048}


def preflight(src):
    stats = json.loads((src / "stats.json").read_text())

    def checked(name, header):
        data = (src / name).read_bytes()
        if not data.startswith(header) or hashlib.sha256(data).hexdigest() != stats["sha256"][name]:
            raise ValueError(f"Stale or invalid {name}")
        return len(data)

    size = sum(
        checked(
            label + ".png",
            b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR"
            + width.to_bytes(4, "big") * 2
            + bytes([8, 6 if label == "Cascade" else 2]),
        )
        for label, width in MAPS.items()
    )
    if (
        size != stats["texture_bytes"]
        or stats["source_triangles"] != stats["FallsRock"]["triangles"] * 256
        or not 7000000 <= stats["atlas_texels"] <= 4096**2
    ):
        raise ValueError("Inconsistent waterfall bake")
    previous = dict.fromkeys(MESHES, 100001)
    for suffix, limit in zip(("", "_LOD1", "_LOD2"), (100000, 20000, 5000), strict=True):
        total = 0
        for name, slot in MESHES.items():
            stem = name + suffix
            checked(stem + ".fbx", b"Kaydara FBX Binary  \x00\x1a\x00")
            info = stats[stem]
            count = info["triangles"]
            if type(count) is not int or not 0 < count < previous[name] or info["slots"] != [slot]:
                raise ValueError("Wrong slot or triangle order: " + stem)
            previous[name] = count
            total += count
            bounds = (
                ((94, 98), (125, 160), (94, 110))
                if slot == "Granite"
                else ((29, 31), (126, 130), (70, 75))
            )
            if not all(
                lo < value < hi for value, (lo, hi) in zip(info["size_m"], bounds, strict=True)
            ):
                raise ValueError("Incorrect scale: " + stem)
        if total > limit:
            raise ValueError("Combined triangle budget exceeded")


def import_stage(src):
    for name in MAPS:
        lib.import_file(str(src / (name + ".png")), FOLDER)
    for name in MESHES:
        import_mesh(src, name)
    lib.assets.save_directory(FOLDER, only_if_is_dirty=True, recursive=True)


def import_mesh(src, name):
    task = unreal.AssetImportTask()
    task.filename = str(src / (name + ".fbx"))
    task.destination_path = FOLDER
    task.automated = task.replace_existing = task.save = True
    options = unreal.FbxImportUI()
    options.import_materials = options.import_textures = options.import_as_skeletal = False
    data = options.static_mesh_import_data
    data.set_editor_property("auto_generate_collision", False)
    data.set_editor_property("generate_lightmap_u_vs", False)
    data.set_editor_property(
        "normal_import_method", unreal.FBXNormalImportMethod.FBXNIM_IMPORT_NORMALS
    )
    task.options = options
    lib.tools.import_asset_tasks([task])


def assign_stage(src):
    editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
    for name, label in MESHES.items():
        mesh = unreal.load_asset(FOLDER + "/" + name)
        if (
            not isinstance(mesh, unreal.StaticMesh)
            or len(mesh.get_editor_property("static_materials")) != 1
        ):
            raise RuntimeError("Expected one slot on " + name)
        for level in (1, 2):
            if editor.import_lod(mesh, level, str(src / f"{name}_LOD{level}.fbx")) != level:
                raise RuntimeError("LOD import failed on " + name)
        if editor.get_lod_count(mesh) != 3 or not editor.set_lod_screen_sizes(
            mesh, [1.0, 0.19, 0.078]
        ):
            raise RuntimeError("LOD setup failed on " + name)
        mesh.set_material(0, make_material(label))
        lib.assets.save_loaded_asset(mesh, False)


def make_material(label):
    def texture(suffix):
        tex = unreal.load_asset(FOLDER + "/" + label + suffix)
        if not isinstance(tex, unreal.Texture):
            raise RuntimeError("Missing map " + label + suffix)
        if suffix:
            normal = suffix == "_N"
            mode = unreal.TextureCompressionSettings
            tex.set_editor_property(
                "compression_settings", mode.TC_NORMALMAP if normal else mode.TC_MASKS
            )
            tex.set_editor_property("srgb", False)
            if normal:
                tex.set_editor_property("flip_green_channel", True)
            lib.assets.save_loaded_asset(tex, False)
        return tex

    g = lib.Graph("M_Vael_" + label, FOLDER, in_place=True)
    colour, normal = texture(""), texture("_N")
    if label == "Cascade":
        g.material.set_editor_property("blend_mode", unreal.BlendMode.BLEND_TRANSLUCENT)
        g.material.set_editor_property(
            "translucency_lighting_mode",
            unreal.TranslucencyLightingMode.TLM_SURFACE_PER_PIXEL_LIGHTING,
        )
        uv = g.node(unreal.MaterialExpressionTextureCoordinate)
        flow = g.saturate(g.mul(g.add(g.mask(uv, "r"), -0.71), -100))
        scroll = g.node(unreal.MaterialExpressionPanner, speed_x=0.0, speed_y=-0.29)
        g.link(uv, scroll, "Coordinate")
        coords = g.lerp(uv, scroll, flow)
        sample = g.sample(colour, coords)
        g.output(
            colour=sample,
            normal=g.sample(normal, coords, kind="normal"),
            rough=0.19,
            opacity=g.mask(sample, "a"),
        )
        return g.finish(two_sided=True)
    orm = g.sample(texture("_ORM"), kind="masks")
    # Cool the dry apron and banks into Vael's grey rock. Keep the wet
    # central granite, lichen and spray untouched. Break up the transition
    # over 12 m at the basin and 17 m approaching the lip.
    z = g.mask(g.node(unreal.MaterialExpressionWorldPosition), "b")
    height = g.add(g.mul(z, 0.01), g.world_noise(0.001, -3, 3))
    toe = g.saturate(g.mul(g.add(height, -371), -1 / 12))
    bank = g.saturate(g.mul(g.add(height, -400), 1 / 17))
    granite = g.sample(colour)
    edge = g.mul(granite, g.const((0.54, 0.63, 0.79)))
    g.output(
        colour=g.lerp(granite, edge, g.add(toe, bank)),
        normal=g.sample(normal, kind="normal"),
        ao=g.mask(orm, "r"),
        rough=g.mask(orm, "g"),
    )
    return g.finish()


if __name__ == "__main__":
    if "--check" in sys.argv:
        preflight(Path(sys.argv[sys.argv.index("--check") + 1]))
        print("Checked both waterfall meshes, three LODs and baked maps")
    else:
        import unreal

        src = Path(os.environ["OC_WATERFALL"])
        preflight(src)
        here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
        spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
        lib = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(lib)
        {"import": import_stage, "assign": assign_stage}[os.environ["OC_STAGE"]](src)
