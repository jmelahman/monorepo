# Wildlife

Original geometry, rigs, motion and seeded colour atlases; no downloaded inputs.
Run from veloverse in the repository development shell. Use an empty writable
directory for OUT (absolute path). The scripts delete the default scene in
their own Blender process; don't run them in an open project.

```sh
export VV_BLENDER_JOB_DIR="$OUT/logs"
nix develop -c scripts/blender_job.sh fauna -- timeout 650 blender -b --factory-startup \
    --python-exit-code 1 -P wildlife/build.py -- "$OUT" --stills
scripts/blender_job.sh wait fauna 660
timeout 240 nix develop -c blender -b --factory-startup --python-exit-code 1 \
    -P wildlife/check.py -- "$OUT"
nix develop -c python3 scripts/import_wildlife.py --check "$OUT"
```

Omit `--stills` for export only, or use `--lod-stills` for reduced-level
portraits only. Select `sheep`, `cattle` or individual stems after OUT to
rebuild a subset. Import preflight requires the complete set unless stems are
named: `--check OUT Cow`, or `OC_ANIMALS=Cow` in the editor (other stems' files
and asset folders are then neither needed nor touched). The optional
Cycles views use a 50 mm lens at 1.55 m eye height: LOD0 at 5 and 12 m,
a step or walk at 5 m and reduced levels at their intended switch distances.
Grass and lights are not exported. Screen-size thresholds approximate these
distances for this camera; check in the actual riding viewport after import.

| Stem N (case sensitive) | Takes at 24 Hz | Reduced levels |
| --- | --- | --- |
| Cow | Graze, Look, Chew (recumbent), Walk | LOD1 at 15 m |
| EweChalk, EwePeat, LambChalk, LambPeat | Graze, Look, Step | LOD1 at 15 m, LOD2 at 35 m |

For **each** N import the following nine files:

- `N.fbx` (rig, LOD0 and all takes), `N_LOD1.fbx`, `N.json` (bounds,
  budgets, card counts, switches, stride and take lengths)
- `T_N.png`, `T_N_N.png`, `T_N_R.png` (hide)
- `T_NHair.png`, `T_NHair_N.png`, `T_NHair_R.png` (locks or fleece)

Also include `N_LOD2.fbx` for each ewe and lamb, **not** the cow: 49 files
total. No .blend or stills. Both slots use two-sided masked shading with
2K colour/alpha, tangent normal and roughness. The cow retains locks at
distance. Sheep drop the fleece cards at LOD2. Readback checks each level's
geometry, materials, weights and size, and samples every frame of LOD0 takes.

All face +X, Z up, origin on the standing surface.
Play at a seeded phase in [0,1), skipping the repeated end sample at wrap.
Look eases up out of grazing. Clips are in place: advance the actor
along +X by `stride_m` per Step or Walk cycle, including the partial distance
for a nonzero initial phase. This cancels the constant backward motion during
each foot's 62.5% stance. Keep the actor still for the other ground loops.
Terrain alignment and transitions are runtime work.

## Later editor import

Expose OUT to the editor as OC_WILDLIFE (default /workspace/ue/fab_prep/wildlife).
Run scripts/ue_run.sh with import_wildlife.py in **two separate editor jobs**:
OC_STAGE=import first, then OC_STAGE=assign after Interchange has finished.
Keep the same source directory for both. The first pass checks the whole input
before replacing only the selected /Game/Wildlife/N subfolders. The
second builds M_N and M_NHair, assigns the two slots, imports the reduced
meshes and names SK_N and A_N_<take> in each subfolder.
Python can't set a skeletal mesh's screen sizes here, so the game picks
the level by distance (`switches_m`). Keep scripts/ue_lib.py beside the importer. This is not a placement script: the
game spawns the cattle itself (RideCattle.cpp, sites in CattlePlacement.h).

## Cow and calf from behind

`CoatedCow.rear()` lays the locks over the hips, rump and tail; the crosswise
topline locks stop in front of the hips because they are edge-on from behind.
Judge them at rider eye height, and count the bare hide:

    blender -b --factory-startup -P wildlife/cow_review.py -- PICTURES OUT Cow
    blender -b --factory-startup -P wildlife/cow_review.py -- PICTURES OUT Cow --coverage

Coverage paints locks green and bare hide red, and prints the red share. Add
`--lod1` for the reduced mesh, `--clip Graze` for a pose and `--views rear,side`
for some views only. Use stem `Calf` for the calf.

## Highland calf

Use the Blender commands above with `wildlife/calf.py` instead of
`wildlife/build.py` and a separate OUT. Run `wildlife/check.py` on that
directory; `OC_ANIMALS=Calf` imports it. The nine inputs use stem `Calf`,
with a single reduced mesh at 15 m. Look stays upright; Graze, Walk
(0.50 m in 32 frames) and Lie are independent loops. Lie starts folded
and is not a transition from standing. Do not share the adult's animation
tracks or scale the rig down again. The game never loads Lie.
Its stride, hooves and length are `Cattle::Calf` in CattlePlacement.h.
