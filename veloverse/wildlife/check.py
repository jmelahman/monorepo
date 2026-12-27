"""Read back exported FBXs in a fresh Blender; check deformation, takes and synchronized stride."""

import json
import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]
import numpy as np  # ty: ignore[unresolved-import]

out = Path(sys.argv[sys.argv.index("--") + 1])
scene = bpy.context.scene
scene.render.fps = 24


def check(name, stats, lod):
    bpy.ops.object.select_all(action="SELECT")
    bpy.ops.object.delete()
    for action in list(bpy.data.actions):
        bpy.data.actions.remove(action)
    stem = name + (f"_LOD{lod}" if lod else "")
    bpy.ops.import_scene.fbx(filepath=str(out / (stem + ".fbx")))
    (rig,) = [o for o in scene.objects if o.type == "ARMATURE"]
    (obj,) = [o for o in scene.objects if o.type == "MESH"]
    assert len(rig.data.bones) == stats["bones"]
    assert len(obj.data.loop_triangles) == stats["triangles"][lod], stem
    assert (
        obj.data.uv_layers
        and [m.name.split(".")[0] for m in obj.data.materials] == stats["materials"]
    ), (stem, list(obj.data.materials))
    hair = sum(len(f.vertices) - 2 for f in obj.data.polygons if f.material_index == 1)
    strips = stats["cards"][lod]
    if name == "Calf":
        assert stats["triangles"][1] < stats["triangles"][0] <= 20000
        assert set(stats["clips"]) == {"Look", "Graze", "Walk", "Lie"}
    assert (4 if name == "Calf" else 6) * strips <= hair <= 10 * strips, (stem, hair, strips)
    assert all(v.groups for v in obj.data.vertices)
    takes = {a.name.split("|")[-1]: a for a in bpy.data.actions}
    assert set(takes) == (set() if lod else set(stats["clips"])), (name, takes)
    rig.data.pose_position = "REST"
    bpy.context.view_layer.update()
    assert np.allclose(obj.dimensions, stats["lod_metres"][lod], atol=0.01, rtol=0), (
        name,
        lod,
        obj.dimensions,
    )
    rig.data.pose_position = "POSE"
    endpoints = {}
    if name == "Gull":
        assert stats["triangles"][1] < stats["triangles"][0] <= 5000
        assert np.allclose(obj.dimensions[:2], (0.60, 1.40), atol=0.017)
    for clip, action in takes.items():
        frames = stats["clips"][clip]
        assert tuple(action.frame_range) == (1, frames + 1)
        rig.animation_data.action = action
        samples = []
        ground = []
        coords = np.empty(len(obj.data.vertices) * 3, dtype=np.float32)
        for frame in range(1, frames + 2):
            scene.frame_set(frame)
            samples.append([np.array(b.matrix) for b in rig.pose.bones])
            mesh = obj.evaluated_get(bpy.context.evaluated_depsgraph_get())
            mesh.data.vertices.foreach_get("co", coords)
            ground.append((coords.reshape(-1, 3) @ np.array(mesh.matrix_world)[2, :3]).min())
        endpoints[clip] = samples[0], samples[-1]
        if clip != "Settle":
            assert np.allclose(samples[0], samples[-1], atol=1e-4), (name, clip)
        if name == "Gull" and clip == "Stand":
            assert obj.dimensions.y < 0.23, obj.dimensions
        assert not np.allclose(samples[0], samples[frames // 4]), (name, clip)
        print(f"{name}/{clip} min Z {min(ground):.4f} max {max(ground):.4f}")
        if clip in ("Glide", "Bank", "Flap", "Settle"):
            continue
        assert max(ground) < 0.006 and min(ground) > -0.006, (name, clip)
        for index, bone in enumerate(rig.pose.bones):
            if not bone.name.startswith("foot"):
                continue
            xyz = np.array(samples)[:, index, :3, 3]
            if clip in ("Step", "Walk"):
                stance = xyz[:, 2] < 0.00001
                travel = np.diff(xyz[:, 0])[stance[:-1] & stance[1:]]
                assert len(travel) >= frames // 2
                assert np.allclose(travel, -stats["stride_m"] / frames, atol=0.0001), travel
            else:
                assert np.allclose(xyz, xyz[0], atol=0.0001)

    if name == "Gull" and not lod:
        assert np.allclose(endpoints["Settle"][0], endpoints["Flap"][0], atol=1e-4)
        assert np.allclose(endpoints["Settle"][1], endpoints["Glide"][0], atol=1e-4)


files = sorted(out.glob((sys.argv[sys.argv.index("--") + 2 :] or ["*"])[0] + ".json"))
assert files, f"No export in {out}"
for path in files:
    item = json.loads(path.read_text())
    for lod in range(len(item["triangles"])):
        check(path.stem, item, lod)
