# Asset-kit builders

One-off builders for the architecture and prop kits that `make_features.py` copies from
subfolders of the ride folder (`ride_hub/<kit>/feat_*.gltf`): run one by hand when a kit
changes, not as part of the daily pipeline. The Blender ones run as
`blender -b -P scripts/kits/<kit>.py -- --out DIR`; the `kit_pbr` ones with
`uv run ... python -I scripts/kits/<kit>.py --out DIR`. `test_arch_kits.py` checks the 606
and alpine chalet kits' glTF.
