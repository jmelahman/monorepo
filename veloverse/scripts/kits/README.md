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

## Missing world assets (Blender)

From veloverse in the dev shell, put the pinned Blender Python's Pillow first **only for
Blender** (the shell's regular Python uses a different ABI):

```sh
pillow=$(nix build --no-link --print-out-paths --impure --expr \
  '(builtins.getFlake (toString ./.)).inputs.nixpkgs.legacyPackages.x86_64-linux.python313Packages.pillow')
PYTHONPATH="$pillow/lib/python3.13/site-packages" blender -b --python-exit-code 1 \
  -P scripts/kits/build_missing_assets.py -- --out out/missing-assets --render
python3 scripts/kits/test_arch_kits.py --missing out/missing-assets
```

Omit `--render` for just the embedded glTFs. For a visual iteration, add `--only conifers`
or `--only background` to rebuild just that lineup after the first full run.
The 1600×900 sheets reimport the exports into
Cycles and frame each asset separately. Spruce pairs share branch placement; use the
`_lod1` mesh at distance. The city set reuses the walkup kit's tank and adds grilles to
its HVAC cluster. Pines, benches, bins and bollards already have Fab entries. Figures are
static background meshes, not animated characters: the builder poses reduced limb chains
using the player rig's IK and committed rider/bike fit data before baking. The cyclists wear the
rider's kit; the walkers wear the ordinary clothes in `CLOTHES`. The world places none of them yet.
