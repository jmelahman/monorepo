# Harbour saloon — Blender review only

Run from veloverse with a writable absolute OUT outside git. Use a fresh
Blender process: both scripts clear their scene. No external inputs are
needed to build the car.

```sh
timeout 60 nix develop -c blender -b --factory-startup --python-exit-code 1 \
    -P cars/saloon.py -- "$OUT"
timeout 60 nix develop -c blender -b --factory-startup --python-exit-code 1 \
    -P cars/check.py -- "$OUT"
```

The build writes Saloon and SaloonWheel FBXs (base, _LOD1, _LOD2) and
stats.json with hub positions, dimensions, per-mesh and assembled triangle counts and slots.
The second command checks all six files after FBX round-trip, including the 45k body and 6k wheel limits at LOD0
and the assembled 18k and 6k limits at LOD1 and LOD2.

To also render the eight Cycles views, add the view names after OUT. An
optional **last** argument is the local existing sedan FBX with its adjacent
diffuse map. This renders a second set with the same cameras, scaled to 0.78
and centred between axles. It is not an input to the generated assets.
Omit the FBX argument if that library isn't installed.

```sh
export VV_BLENDER_JOB_DIR="$OUT/logs"
nix develop -c scripts/blender_job.sh saloon -- timeout 480 blender -b \
    --factory-startup --python-exit-code 1 -P cars/saloon.py -- "$OUT" \
    front side rear detail head_on tail_on mid far \
    "$HOME/.cache/veloverse/fab/urban/sedan_car/source/sedan_car_1/sedan_car_1.fbx"
scripts/blender_job.sh wait saloon 490
```

Front, side, rear, head_on and tail_on are at 5 m horizontal distance from the car origin,
mid and far at 15 and 50 m with the two reduced meshes respectively.
Eye height is 1.55 m except for the wheel/lamp close-up. These are daylight
material previews, not in-game captures.

## Asset contract

- Metres, +Y forward, +Z up, scale 1. Body origin on the road. Instance the
  same hub-centred wheel four times at (±0.792, ±1.38, 0.343) m. Its
  outboard face is +X; yaw the negative-X copies 180° on the spinning
  pivot's child. Brake callipers belong to the body.
- Trim and Wheel use linear **Finish** vertex colours, RGB reflectance and
  alpha roughness (metal below 0.32). No bitmap textures. Retain alpha.
  Paint alone takes Tint. Glass is a thin transparent sheet. Head and Tail
  are separate emissive sections. FBX stores slots, not the Cycles shader
  graphs. No game materials or placement are included.
- Five body sections and one per wheel, nine total per car before any
  renderer-specific passes. Verify actual draw cost, handedness, glass
  sorting, spin and LOD transitions in motion before use.
