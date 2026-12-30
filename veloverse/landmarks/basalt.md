# Harbour · columnar basalt headland

One connected rock mass, **98.51 × 55.74 × 46.95 m**, pivot on its flat
underside, +X out to sea, +Z up. Sea level is local **6 m**. The crown
stands about 41 m above the tide. No changes to the world or scatter.

## Build and inspect

From veloverse, use an absolute scratch OUT. PLAN is the existing Ride Hub
plan. SCAN is the closed Huge Nordic Coastal Cliff used in both STACKS and
SEA_FACES in scripts/make_features.py, not the open granite cliff shell.

```sh
set -e
PLAN="$HOME/.cache/veloverse/world_gen/ride_hub"
SCAN="$HOME/.cache/veloverse/fab_prep/coast/huge_nordic_coastal_cliff"
mkdir -p "${OUT:?set OUT under ticket scratch}"
timeout 30 nix develop --offline -c python3 landmarks/basalt.py "$OUT"
for stage in mesh check; do
    timeout 90 nix develop --offline -c blender -b -t 12 --factory-startup \
        --python-exit-code 1 -P landmarks/basalt_"$stage".py -- "$OUT"
done
timeout 30 nix develop --offline -c python3 landmarks/basalt_site.py "$OUT" "$PLAN"
timeout 150 nix develop --offline -c python3 landmarks/basalt_bake.py "$OUT" "$SCAN"
timeout 30 nix develop --offline -c python3 scripts/import_basalt_headland.py --check "$OUT"
review() {
    timeout 160 nix develop --offline -c blender -b -t 16 --factory-startup \
        --python-exit-code 1 -P landmarks/basalt_review.py -- "$OUT" "$PLAN" "$SCAN" "$@"
}
review nearest reveal waterline steps front_5 compare
review front_15 front_50 front_300 reverse back
review side above underside lod1 lod2
```

The generator partially relaxes irregular Voronoi cells, then changes the
spacing along the flow. Of 417 columns, 208 are six-sided, 103 five-sided
and 75 seven-sided. Shared low contacts, recessed seams and a continuous
fan of leaning shafts keep the silhouette broken without disjoint prisms.
Each cell has a sloping chipped rim and a stepped, dished cap. The common
perimeter descends below the waves and joins a triangulated floor.

The LODs share one atlas. Blender reimports **43,978 / 19,600 / 4,988**
triangles and checks manifold edges and vertices, connectivity, winding,
signed volume, underside, self-intersection, bounds, slot, UVs and tangents.
The 99th percentile / maximum distance from full-detail vertices to the
lower surfaces is 0.025 / 0.048 m and 0.785 / 1.982 m respectively.

The bake evaluates 11,258,368 displaced microtriangles in batches.
The stack scan supplies mineral contrast, not the colour of pale limestone.
Slate-grey faces weather to warm brown along runoff streaks. Each column has its own phase and mineral tone. Short dark
cross-joints, spalling, a salt line and muted olive growth break up the
shafts. Roughness falls from about 0.81 to 0.24 in the dark splash zone.
The importer adds world-space mineral noise at roughly 3 cm; the Blender
shader approximates it. Confirm the match in UE lighting before placement.

## Review and proposed site

Try **(704, 5365, −6) m**, plan axes, no rotation. Base vertices in the
lowest 1.5 m have at least 3.06 m of cover in the sampled plan. The shore
and sea meet the skirt; no cutout or terrain change is required.

- **reveal**: tour station **2796.32 m**, road **(789.59, 5172.43, 15.62)**
  plus 1.55 m eye height. The closest FBX point is 182.94 m away; nearest
  terrain-visible sample 188.52 m. The crown, second stack and low step
  rays clear the triangulated relief by 1.69, 1.69 and 0.24 m.
- **nearest**: sampled clear edge eye **(582.09, 5346.20, 20.64)**,
  74.86 m to the closed surface, 85.36 m to the nearest terrain-visible
  vertex. The low step ray grazes terrain (0.011 m margin); the taller
  shafts mask some seaward steps. Use the approach for the broader view.
  These are terrain-only checks, not visibility through UE dressing.
- **compare**: same approach eye, wider lens on a water stage, new basalt
  left and the existing stack scan at 3.1× right. **waterline** and
  **steps** inspect the tidal transition. Front distances are measured to
  the reimported mesh, not the pivot. The reverse and nearest views turn
  the sun; underside removes water and adds fill. All are 1920×1080
  daylight Blender renders, not editor captures.

## Editor handoff

Keep stats.json, the three BasaltHeadland FBXs and Basalt, Basalt_N and
Basalt_ORM PNGs (4096², sRGB colour, tangent +Y, linear AO/roughness/metal).
Preflight verifies hashes, scale, datum and budgets. Set OC_BASALT_HEADLAND
to that directory visible inside vv. Run scripts/ue_run.sh with
import_basalt_headland.py and a log in separate Unreal jobs, OC_STAGE=import
then OC_STAGE=assign with OC_EDITOR=1. Assignment flips normal green,
sets screen sizes 1/0.19/0.078 and binds M_BasaltHeadland under
/Game/World/Landmarks/BasaltHeadland. No collision or lightmap UV generation.
