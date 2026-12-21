# Asset-kit builders

One-off builders for the architecture and prop kits that `make_features.py` copies from
subfolders of the ride folder (`ride_hub/<kit>/feat_*.gltf`): run one by hand when a kit
changes, not as part of the daily pipeline. The Blender ones run as
`blender -b -P scripts/kits/<kit>.py -- --out DIR`; the `kit_pbr` ones with
`uv run ... python -I scripts/kits/<kit>.py --out DIR`. `test_arch_kits.py` checks the 606
and alpine chalet kits' glTF.

Run the Blender builders inside the Veloverse dev shell (`nix develop` from `veloverse/`),
which provides wrapped Blender and ruff, with writable uv directories. For a long kit build,
detach it so a background-shell timeout cannot kill it:

```sh
scripts/blender_job.sh harbour-kit -- blender -b -P scripts/kits/build_harbour_kit.py -- --out DIR
scripts/blender_job.sh status harbour-kit    # or wait / tail
```

The log, PID and exit status are in `out/jobs/harbour-kit.{log,pid,exit}`.
