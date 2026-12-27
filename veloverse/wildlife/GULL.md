# Herring gull — standalone export for review

Use a fresh absolute OUT directory, not the quadruped import folder. The
scripts build original geometry and maps, then read the FBXs back for all
six daylight proofs. Run from veloverse/:

```sh
export VV_BLENDER_JOB_DIR="$OUT/logs"
nix develop -c scripts/blender_job.sh gull -- timeout 120 blender -b --factory-startup \
  --python-exit-code 1 -P wildlife/gull.py -- "$OUT"
scripts/blender_job.sh wait gull 130
timeout 90 nix develop -c blender -b --factory-startup --python-exit-code 1 \
  -P wildlife/check.py -- "$OUT" Gull
nix develop -c scripts/blender_job.sh proof -- timeout 180 blender -b --factory-startup \
  --python-exit-code 1 -P wildlife/gull_review.py -- "$OUT"
scripts/blender_job.sh wait proof 190
```

For later editor work: Gull.fbx includes the skeleton, LOD0 and takes.
Gull_LOD1.fbx uses the same rig (22 m target switch). Gull.json is metadata.
The single Gull slot needs an **opaque, two-sided** skeletal material: the
individual flight and tail feathers have thin vanes. T_Gull.png is sRGB,
T_Gull_N.png is a tangent normal (flip green for Unreal), and T_Gull_R.png
is linear roughness. Preserve animated bone scale for the folded wings.
The cow importer does not handle this standalone export.

The bird faces +X with +Z up. The origin is the rail contact plane; the
flight body pivot is 20.4 cm above it. For RideWorldLife, retain tangent yaw,
turn bank and thermal height on the component; offset by the rotated pivot
when matching the old mesh centre. Scale uniformly by Wingspan / 140.8
when using centimetres. Do not deform the mesh again with WingLift.

At 24 Hz, Glide (96 intervals), Flap (14) and Stand (120) loop; skip the
duplicate endpoint. Settle (28) is **one shot**, from Flap phase zero to Glide
phase zero. For example, crossfade into Flap over the last part of a glide,
play three beats plus Settle in 3 s at 70/72 rate, then two Glide cycles in
8 s. Offset the 11 s cycle per bird. Stand is a separate perched idle, not
a landing animation. The review strip samples frames 1, 5, 8 and 12 of Flap.

Identification reference: [RSPB, Herring Gull](https://www.rspb.org.uk/birds-and-wildlife/herring-gull).
No external meshes or textures.
