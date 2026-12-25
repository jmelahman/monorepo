"""Validation tests for the 606 / Bloomingdale Trail & Nordic / Alpine Winter Chalets glTF kits.

Checks:
  - Valid glTF 2.0 schema, embedded base64 binary buffer + embedded PBR PNG textures.
  - Real-world metre dimensions matching architectural specifications.
  - UE5-ready ground-center pivots (X & Y centered near 0, Z=0 ground plane).
  - Explicit POSITION, NORMAL, TANGENT, TEXCOORD_0 attributes on every primitive.
  - PBR metallicRoughnessTexture and normalTexture on every material.
  - Dedicated `warm_glass_emissive` emissive material slot on every alpine chalet.
"""

from __future__ import annotations

import base64
import json
import os
import sys


def _dims(bb) -> str:
    """Width x depth x height of a bounding box, as the checks print it."""
    return f"{bb[1] - bb[0]:.2f}m x {bb[5] - bb[4]:.2f}m x {bb[3]:.2f}m"


def _load_gltf(path: str) -> dict:
    with open(path) as f:
        return json.load(f)


def _mesh_bbox_metres(doc: dict) -> tuple[float, float, float, float, float, float]:
    """Returns (min_x, max_x, min_y_up, max_y_up, min_z, max_z) in glTF metres."""
    xs, ys, zs = [], [], []
    for prim in doc["meshes"][0]["primitives"]:
        acc = doc["accessors"][prim["attributes"]["POSITION"]]
        lo, hi = acc["min"], acc["max"]
        xs.extend((lo[0], hi[0]))
        ys.extend((lo[1], hi[1]))
        zs.extend((lo[2], hi[2]))
    return min(xs), max(xs), min(ys), max(ys), min(zs), max(zs)


def validate_gltf(path: str, require_emissive_slot: str | None = None):
    assert os.path.isfile(path), f"Missing glTF file: {path}"
    doc = _load_gltf(path)
    assert doc["asset"]["version"] == "2.0"
    assert len(doc["meshes"]) == 1
    prims = doc["meshes"][0]["primitives"]
    assert len(prims) > 0, f"No primitives in {path}"

    # Verify embedded binary buffer decodes cleanly
    buf = doc["buffers"][0]
    prefix = "data:application/octet-stream;base64,"
    assert buf["uri"].startswith(prefix)
    raw = base64.b64decode(buf["uri"][len(prefix) :])
    assert len(raw) == buf["byteLength"]

    # Verify every primitive carries POSITION, NORMAL, TANGENT, TEXCOORD_0
    for prim in prims:
        attrs = prim["attributes"]
        for req in ("POSITION", "NORMAL", "TANGENT", "TEXCOORD_0"):
            assert req in attrs, f"{path}: missing attribute {req}"

    # Verify every material carries embedded PBR BaseColor, MetallicRoughness, and Normal textures
    mat_names = set()
    for mat in doc["materials"]:
        mat_names.add(mat["name"])
        pbr = mat["pbrMetallicRoughness"]
        assert "baseColorTexture" in pbr, f"{path}: {mat['name']} missing baseColorTexture"
        assert "metallicRoughnessTexture" in pbr, (
            f"{path}: {mat['name']} missing metallicRoughnessTexture"
        )
        assert "normalTexture" in mat, f"{path}: {mat['name']} missing normalTexture"

    # Verify embedded PNG images
    png_prefix = "data:image/png;base64,"
    for img in doc["images"]:
        assert img["uri"].startswith(png_prefix)
        img_bytes = base64.b64decode(img["uri"][len(png_prefix) :])
        assert img_bytes[:8] == b"\x89PNG\r\n\x1a\n", f"{path}: invalid embedded PNG header"

    if require_emissive_slot:
        assert require_emissive_slot in mat_names, (
            f"{path}: missing required emissive slot {require_emissive_slot}; found {mat_names}"
        )
        em_mat = next(m for m in doc["materials"] if m["name"] == require_emissive_slot)
        assert "emissiveTexture" in em_mat
        assert sum(em_mat.get("emissiveFactor", [0, 0, 0])) > 1.0
        assert "KHR_materials_emissive_strength" in em_mat.get("extensions", {})
        assert "KHR_materials_emissive_strength" in doc.get("extensionsUsed", [])

    return _mesh_bbox_metres(doc), sorted(mat_names)


def validate_missing_assets(base):
    def check(name, height, material):
        path = os.path.join(base, f"feat_{name}.gltf")
        bb, mats = validate_gltf(path)
        assert abs(bb[2]) < 0.01 and abs(bb[3] - height) < 0.15, (name, bb)
        assert material in mats, (name, mats)
        doc = _load_gltf(path)
        triangles = sum(
            doc["accessors"][p["indices"]]["count"] // 3 for p in doc["meshes"][0]["primitives"]
        )
        print(f"OK {name}: {_dims(bb)}, {triangles} tris")
        return doc, triangles

    for tree, height in (("valley", 13), ("ridge", 17), ("young", 7)):
        counts = []
        lod_pairs = []
        for suffix in ("", "_lod1"):
            doc, count = check(f"spruce_{tree}{suffix}", height, "spruce_needles")
            counts.append(count)
            leaves = next(m for m in doc["materials"] if m["name"] == "spruce_needles")
            assert leaves["alphaMode"] == "MASK" and leaves["doubleSided"]
            tex = leaves["pbrMetallicRoughness"]["baseColorTexture"]["index"]
            uri = doc["images"][doc["textures"][tex]["source"]]["uri"]
            assert base64.b64decode(uri.split(",")[1])[25] == 6  # PNG IHDR: RGBA
            primitive = next(
                p
                for p in doc["meshes"][0]["primitives"]
                if doc["materials"][p["material"]] is leaves
            )
            position = doc["accessors"][primitive["attributes"]["POSITION"]]
            assert position["min"][1] < 0.085 * height
            assert position["max"][1] > 0.99 * height
            lod_pairs.append((uri, position["min"], position["max"]))
        assert lod_pairs[0][0] == lod_pairs[1][0], "Needle texture changed across LODs"
        for near, far in zip(lod_pairs[0][1:], lod_pairs[1][1:], strict=True):
            assert all(abs(x - y) < 0.05 for x, y in zip(near, far, strict=True)), (tree, near, far)
        assert 0 < counts[1] < counts[0] / 4
    check("bike_rack", 0.88, "steel_iron_railing")
    check("roof_vent", 0.99, "metal_hvac")
    check("rooftop_hvac_cluster", 1.91, "metal_hvac")
    check("rooftop_water_tower", 9.54, "cedar_water_tower")
    check("trail_lamp", 4.99, "warm_glass_emissive")
    validate_gltf(os.path.join(base, "feat_trail_lamp.gltf"), "warm_glass_emissive")
    for name in ("cyclist_berry", "cyclist_pine", "walker_navy", "walker_berry"):
        riding = name.startswith("cyclist")
        height = {"cyclist_berry": 1.65, "cyclist_pine": 1.77}.get(name, 1.82)
        doc, triangles = check(name, height, "jersey" if riding else "top")
        if not riding:  # no jersey, white soles or bare arms
            worn = {m["name"] for m in doc["materials"]}
            assert {"trousers", "leather"} <= worn and not {"jersey", "white"} & worn, (name, worn)
        assert 0 < triangles < 5000, (name, triangles)
        bb = _mesh_bbox_metres(doc)
        assert abs(bb[3] - height) < 0.03, name
        assert (bb[1] - bb[0] > 1.5) == riding, name


def main():
    if sys.argv[1:2] == ["--missing"]:
        validate_missing_assets(sys.argv[2])
        return
    base = sys.argv[1] if len(sys.argv) > 1 else "assets"

    # 1. Validate 606 / Bloomingdale Trail Elevated Kit
    b_dir = os.path.join(base, "bloomingdale_kit")
    bb, mats = validate_gltf(os.path.join(b_dir, "feat_606_overpass_span.gltf"))
    span_x = bb[1] - bb[0]
    width_z = bb[5] - bb[4]
    height_y = bb[3]
    assert 17.0 <= span_x <= 20.0, (
        f"Unexpected overpass total length (with abutments): {span_x:.2f} m"
    )
    assert 5.5 <= width_z <= 8.5, f"Unexpected overpass width (with wing walls): {width_z:.2f} m"
    assert 5.0 <= height_y <= 5.5, f"Unexpected overpass top railing height: {height_y:.2f} m"
    assert abs(bb[0] + bb[1]) < 0.05 and abs(bb[4] + bb[5]) < 0.05, "Overpass pivot not centered!"
    print(f"OK 606_overpass_span: {span_x:.2f}m x {width_z:.2f}m x {height_y:.2f}m | mats={mats}")

    for wall in ("feat_606_retaining_wall_concrete.gltf", "feat_606_retaining_wall_brick.gltf"):
        bb, mats = validate_gltf(os.path.join(b_dir, wall))
        seg_x = bb[1] - bb[0]
        assert 5.95 <= seg_x <= 6.10, f"{wall}: expected ~6.0 m segment, got {seg_x:.2f} m"
        assert 5.0 <= bb[3] <= 5.4, (
            f"{wall}: expected 4m wall + railing top ~5.2m, got {bb[3]:.2f} m"
        )
        assert abs(bb[0] + bb[1]) < 0.05, f"{wall}: X pivot not centered!"
        print(f"OK {wall}: {seg_x:.2f}m seg, top={bb[3]:.2f}m | mats={mats}")

    bb, mats = validate_gltf(os.path.join(b_dir, "feat_606_planter_box.gltf"))
    assert abs(bb[2]) < 0.02, f"Planter box should sit flush on Z=0, got min_y={bb[2]:.3f}"
    print(f"OK 606_planter_box: {_dims(bb)} | mats={mats}")

    # 2. Validate Nordic / Alpine Winter Chalets
    c_dir = os.path.join(base, "alpine_chalet_kit")
    for chalet in (
        "feat_alpine_chalet_a.gltf",
        "feat_alpine_chalet_b.gltf",
        "feat_alpine_chalet_c.gltf",
    ):
        bb, mats = validate_gltf(
            os.path.join(c_dir, chalet),
            require_emissive_slot="warm_glass_emissive",
        )
        assert "snow_roof" in mats and "stone_alpine" in mats and "wood_firewood" in mats
        assert bb[2] < -0.5 and bb[3] > 6.0, (
            f"{chalet}: unexpected vertical bounds {bb[2]:.2f}..{bb[3]:.2f}"
        )
        print(f"OK {chalet}: {_dims(bb)} | mats={mats}")

    # 3. Validate Chicago Walk-Ups & Rooftop Props Kit
    w_dir = os.path.join(base, "chicago_walkups_kit")
    if os.path.isdir(w_dir):
        for fname, min_w, max_w, min_h, max_h in (
            ("feat_chicago_walkup_8m_3f.gltf", 8.0, 9.2, 11.5, 14.5),
            ("feat_chicago_walkup_15m_4f.gltf", 15.0, 16.2, 15.0, 18.0),
            ("feat_chicago_walkup_15m_5f.gltf", 15.0, 16.2, 18.5, 22.0),
        ):
            bb, mats = validate_gltf(os.path.join(w_dir, fname))
            w_m, h_m = bb[1] - bb[0], bb[3]
            assert min_w <= w_m <= max_w, f"{fname}: width {w_m:.2f}m out of [{min_w},{max_w}]"
            assert min_h <= h_m <= max_h, f"{fname}: height {h_m:.2f}m out of [{min_h},{max_h}]"
            assert (
                "limestone_trim" in mats and "steel_iron_railing" in mats and "metal_hvac" in mats
            )
            print(f"OK {fname}: {w_m:.2f}m x {bb[5] - bb[4]:.2f}m x {h_m:.2f}m | mats={mats}")

        for fname, min_h, max_h in (
            ("feat_rooftop_water_tower.gltf", 8.5, 10.5),
            ("feat_rooftop_hvac_cluster.gltf", 1.5, 2.3),
            ("feat_rooftop_billboard.gltf", 5.5, 6.8),
        ):
            bb, mats = validate_gltf(os.path.join(w_dir, fname))
            assert abs(bb[2]) < 0.05, (
                f"{fname}: rooftop prop should sit flush at Z=0, got {bb[2]:.3f}"
            )
            assert min_h <= bb[3] <= max_h, f"{fname}: height {bb[3]:.2f}m out of [{min_h},{max_h}]"
            print(f"OK {fname}: {_dims(bb)} | mats={mats}")

    # 4. Validate Chicago Tower Crane, Landmark Spire Tower & Podium Base
    s_dir = os.path.join(base, "chicago_skyline_props")
    if os.path.isdir(s_dir):
        bb, mats = validate_gltf(os.path.join(s_dir, "feat_tower_crane.gltf"))
        assert 60.0 <= bb[3] <= 80.0, f"tower_crane height {bb[3]:.2f}m not in 60..80m"
        assert "steel_crane_yellow" in mats and "concrete_abutment" in mats
        print(f"OK feat_tower_crane.gltf: span={bb[1] - bb[0]:.2f}m, h={bb[3]:.2f}m | mats={mats}")

        bb, mats = validate_gltf(os.path.join(s_dir, "feat_landmark_spire_tower.gltf"))
        assert 250.0 <= bb[3] <= 300.0, f"landmark_spire_tower height {bb[3]:.2f}m not in 250..300m"
        assert "limestone_trim" in mats and "glass_curtain" in mats
        print(f"OK feat_landmark_spire_tower.gltf: {_dims(bb)} | mats={mats}")

        bb, mats = validate_gltf(os.path.join(s_dir, "feat_skyline_podium_base.gltf"))
        assert 12.0 <= bb[3] <= 18.0, f"skyline_podium_base height {bb[3]:.2f}m not in 12..18m"
        assert "glass_curtain" in mats and "limestone_trim" in mats
        print(f"OK feat_skyline_podium_base.gltf: {_dims(bb)} | mats={mats}")

    print("ALL ARCHITECTURAL KIT VALIDATIONS PASSED!")


if __name__ == "__main__":
    main()
