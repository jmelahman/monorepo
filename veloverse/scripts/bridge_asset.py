"""Shared offline checks and two-stage Unreal import for the Sound bridge kits."""

import hashlib
import importlib.util
import json
import os
import sys
from pathlib import Path


class Bridge:
    def __init__(self, stem, slots, tiles, budgets, size, stations):
        self.stem = stem
        self.folder = "/Game/World/Bridges/" + stem
        self.stems = (stem, stem + "_LOD1", stem + "_LOD2")
        self.slots = slots
        self.maps = [slot + suffix for slot in tiles for suffix in ("", "_N", "_ORM")]
        self.budgets = budgets
        self.size = size
        self.stations = stations

    def preflight(self, src):
        stats = json.loads((src / "geometry.json").read_text())

        def checked(name, header):
            data = (src / name).read_bytes()
            if (
                not data.startswith(header)
                or hashlib.sha256(data).hexdigest() != stats["sha256"][name]
            ):
                raise ValueError(f"Stale or invalid {name}")
            return len(data)

        for name in self.maps:
            checked(name + ".png", b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR\0\0\x08\0\0\0\x08\0\x08\x02")
        checked("profile.json", b"[[")
        profile = json.loads((src / "profile.json").read_text())
        if len(profile) != max(self.stations) + 1 or any(
            profile[i] != p for i, p in self.stations.items()
        ):
            raise ValueError(f"Wrong {self.stem} alignment")
        previous = self.budgets[0] + 1
        for stem, budget in zip(self.stems, self.budgets, strict=True):
            checked(stem + ".fbx", b"Kaydara FBX Binary  \x00\x1a\x00")
            info = stats[stem]
            count = info["triangles"]
            if not 0 <= info["max_error_mm"] < 1 or not 0 < info["solids"] <= count // 4:
                raise ValueError(f"{stem}: deck tolerance or shell count")
            if type(count) is not int or not 0 < count < previous or count > budget:
                raise ValueError(f"{stem}: triangle budget or LOD order")
            previous = count
            if info["slots"] != list(self.slots) or not all(
                lo <= dim <= hi for dim, (lo, hi) in zip(info["size"], self.size, strict=True)
            ):
                raise ValueError(f"{stem}: wrong slots or scale")

    def import_stage(self, src):
        for name in self.maps:
            lib.import_file(str(src / (name + ".png")), self.folder)
        task = unreal.AssetImportTask()
        task.filename = str(src / (self.stem + ".fbx"))
        task.destination_path = self.folder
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
        lib.assets.save_directory(self.folder, only_if_is_dirty=True, recursive=True)

    def assign_stage(self, src):
        editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
        mesh = unreal.load_asset(self.folder + "/" + self.stem)
        if not isinstance(mesh, unreal.StaticMesh):
            raise RuntimeError("Missing bridge static mesh")
        labels = [
            str(slot.material_slot_name) for slot in mesh.get_editor_property("static_materials")
        ]
        if sorted(labels) != sorted(self.slots):
            raise RuntimeError(f"Unexpected bridge materials: {labels}")
        for i, stem in enumerate(self.stems[1:], 1):
            if editor.import_lod(mesh, i, str(src / (stem + ".fbx"))) != i:
                raise RuntimeError(f"Cannot import {stem}")
        if editor.get_lod_count(mesh) != 3 or not editor.set_lod_screen_sizes(
            mesh, [1.0, 0.19, 0.078]
        ):
            raise RuntimeError("Could not set up bridge LODs")
        for slot, label in enumerate(labels):
            material = self.make_material(label)
            mesh.set_material(slot, material)
        body = mesh.get_editor_property("body_setup")
        body.set_editor_property(
            "collision_trace_flag", unreal.CollisionTraceFlag.CTF_USE_COMPLEX_AS_SIMPLE
        )
        unreal.log(f"{self.stem}: {mesh.get_bounding_box()} {labels}")
        lib.assets.save_loaded_asset(mesh, False)

    def make_material(self, label):
        g = lib.Graph("M_" + self.stem + "_" + label, self.folder, in_place=True)
        if label in ("Iron", "Brass"):
            g.output(
                colour=(0.024, 0.047, 0.049) if label == "Iron" else (0.56, 0.29, 0.086),
                rough=0.32,
                metallic=0.78,
            )
            return g.finish()
        if label == "Beacon":
            g.output(
                colour=(1, 0.01, 0.004),
                rough=0.32,
                emissive=g.mul(g.const((1, 0.01, 0.004)), g.param("Glow", 35)),
            )
            return g.finish()
        if label == "Lantern":
            lamps = g.node(
                unreal.MaterialExpressionCollectionParameter,
                collection=unreal.load_asset("/Game/Climb/Grass/MPC_Grass"),
                parameter_name="Lamps",
            )
            # Match the trail lamps: limit the lit glass to ~4 after eye adaptation.
            lit = g.mul(g.param("Glow", 24), g.node(unreal.MaterialExpressionEyeAdaptationInverse))
            brightness = g.lerp(g.const(0.12), g.mul(lit, 0.175), lamps)
            g.output(
                colour=(0.94, 0.65, 0.34),
                rough=0.32,
                emissive=g.mul(g.const((1, 0.43, 0.11)), brightness),
            )
            return g.finish()
        colour, normal, orm = [
            unreal.load_asset(self.folder + "/" + name)
            for name in (label, label + "_N", label + "_ORM")
        ]
        if not all(isinstance(tex, unreal.Texture) for tex in (colour, normal, orm)):
            raise RuntimeError("Missing bridge or maps; run import first")
        for texture, compression in (
            (normal, unreal.TextureCompressionSettings.TC_NORMALMAP),
            (orm, unreal.TextureCompressionSettings.TC_MASKS),
        ):
            texture.set_editor_property("compression_settings", compression)
            texture.set_editor_property("srgb", False)
            lib.assets.save_loaded_asset(texture, False)
        # Blender and the atlas bake use OpenGL tangent Y.
        normal.set_editor_property("flip_green_channel", True)
        lib.assets.save_loaded_asset(normal, False)
        masks = g.sample(orm, kind="masks")
        g.output(
            colour=g.sample(colour),
            normal=g.sample(normal, kind="normal"),
            ao=g.mask(masks, "r"),
            rough=g.mask(masks, "g"),
            metallic=g.mask(masks, "b"),
        )
        return g.finish()

    def run(self, env):
        global unreal, lib
        if "--check" in sys.argv:
            self.preflight(Path(sys.argv[sys.argv.index("--check") + 1]))
            print(f"Checked {self.stem}, three LODs and baked maps")
        else:
            import unreal  # ty: ignore[unresolved-import]

            src = Path(os.environ[env])
            self.preflight(src)
            here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
            spec = importlib.util.spec_from_file_location("ue_lib", here / "ue_lib.py")
            if spec is None or spec.loader is None:
                raise ImportError(f"Cannot load ue_lib.py from {here}")
            lib = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(lib)
            {"import": self.import_stage, "assign": self.assign_stage}[os.environ["OC_STAGE"]](src)
