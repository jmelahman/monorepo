"""Catalogs StaticMesh assets under a Content path (e.g., /Game/DZ_Trees or /Game/WinterEnv).

Prints each mesh's path, bounding box size (m), triangle count, Nanite enabled flag, and any
missing/WorldGridMaterial slots so newly imported Fab packs can be wired into make_world_level.py
and make_features.py in minutes.

Run via:
  OC_INSPECT_PATH=/Game/YourPack bash scripts/ue_run.sh inspect_fab_pack.py \
    <scratch>/<ticket>/qa/fab_inspect.log
"""

import os

import unreal


def main():
    # A pack's folder, never all of /Game: loading every mesh in the project runs out of RAM.
    root = os.environ.get("OC_INSPECT_PATH", "")
    if not root or root.rstrip("/") == "/Game":
        raise SystemExit("set OC_INSPECT_PATH to a pack's folder, e.g. /Game/DZ_Assets")
    reg = unreal.AssetRegistryHelpers.get_asset_registry()
    assets = reg.get_assets_by_path(root, recursive=True)
    meshes = []
    for ad in assets:
        if ad.asset_class_path.asset_name != "StaticMesh":
            continue
        sm = ad.get_asset()
        if not sm:
            print(f"FAB_INSPECT skipped {ad.package_name}: failed to load")
            continue
        pkg = str(ad.package_name)
        b = sm.get_bounding_box()
        sz = (b.max - b.min) / 100.0  # metres
        nanite = False
        try:
            ns = sm.get_editor_property("nanite_settings")
            nanite = bool(ns.enabled)
        except Exception:
            pass
        bad_mats = []
        for idx, m in enumerate(sm.get_editor_property("static_materials")):
            mi = m.material_interface
            mname = mi.get_path_name() if mi else "<None>"
            if mi is None or "WorldGridMaterial" in mname or "DefaultMaterial" in mname:
                bad_mats.append(f"{idx}:{m.material_slot_name}")
        meshes.append((pkg, sz.x, sz.y, sz.z, nanite, bad_mats))

    meshes.sort(key=lambda x: x[0])
    print(f"FAB_INSPECT root={root} static_meshes={len(meshes)}")
    for pkg, sx, sy, sz, nanite, bad in meshes:
        tag = "NANITE" if nanite else "LOD   "
        warn = f" BAD_MATS={bad}" if bad else ""
        print(f"  [{tag}] {sx:5.1f}x{sy:5.1f}x{sz:5.1f}m  {pkg}{warn}")
    unreal.log("FAB_INSPECT done")


if __name__ == "__main__":
    main()
