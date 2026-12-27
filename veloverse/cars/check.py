"""Read back the generated FBXs in an empty Blender process. No Unreal dependency."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]

out = Path(sys.argv[sys.argv.index("--") + 1])
stats = json.loads((out / "stats.json").read_text())
assert len(set(map(tuple, stats["hub_m"]))) == 4
body, wheel = stats["car"], stats["wheel"]
for stem in (body, wheel):
    previous = float("inf")
    for suffix in ("", "_LOD1", "_LOD2"):
        name = stem + suffix
        info = stats[name]
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.fbx(filepath=str(out / (name + ".fbx")), colors_type="LINEAR")
        (obj,) = bpy.context.scene.objects
        mesh = obj.data
        assert obj.location.length < 1e-6
        assert not mesh.validate()
        assert [m.name for m in mesh.materials] == info["slots"]
        assert set(p.material_index for p in mesh.polygons) == set(range(len(info["slots"])))
        assert all(abs(x - y) < 0.0001 for x, y in zip(obj.dimensions, info["size_m"], strict=True))
        count = len(mesh.loop_triangles)
        assert count == info["triangles"] and count < previous
        previous = count
        finish = mesh.color_attributes["Finish"]
        alpha = [c.color[3] for c in finish.data]
        assert min(alpha) < 0.21 and max(alpha) > 0.60
        points = [obj.matrix_world @ v.co for v in mesh.vertices]
        if stem == body:
            assert sum(loop.uv.x > 0.01 for loop in mesh.uv_layers[0].data) == 8
            assert max(abs(p.x) for p in points) <= 1.10
            assert max(abs(p.y) for p in points) <= 2.43
            if body == "Hatch":
                assert 3.9 <= obj.dimensions.y <= 4.1
            assert 1.4 < max(p.z for p in points) < 2.4
        else:
            assert max(abs(p.x) for p in points) < 0.125
            for _, _, z in stats["hub_m"]:
                assert abs(min(p.z for p in points) + z) < 0.001
                assert abs(max(p.z for p in points) - z) < 0.001
        print(name, count, "triangles", len(mesh.materials), "slots")

assert stats[body]["triangles"] <= 45_000
assert stats[wheel]["triangles"] <= 6_000
for suffix, budget in (("", 69_000), ("_LOD1", 18_000), ("_LOD2", 6_000)):
    total = stats[body + suffix]["triangles"] + 4 * stats[wheel + suffix]["triangles"]
    assert total == stats["assembled_triangles"][suffix.lstrip("_") or "LOD0"] <= budget
    print(suffix or "LOD0", total, "triangles assembled")
