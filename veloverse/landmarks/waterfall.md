# Vael · three-drop waterfall

## Placement proposal (no level changes)

On the outside of the `vael_high` bend put **both pivots at
(−6532, −3160, 332) m** in Ride Hub plan coordinates, upright, unit scale.
Before importer conversion, local +X points (0.6428, −0.7660) and +Y
points upstream (0.7660, 0.6428). Don't snap the meshes individually.
The 96.00 × 140.45 × 100.07 m closed granite mass includes the buried
foot. Water rolls over the sill at 422.28 m and falls to a 355.50 m
basin. The last feeder vertices have 10.07 m of terrain cover; the lowest
closure vertices have at least 4.53 m.

At 1.55 m eye height the closest sampled road edge to exposed rock is
(−6634.33, −3284.58, 340.85) m. Nearest distances along the bend:

| Metres | Centreline | Edge |
| --- | ---: | ---: |
| Rock | 122.4 | 120.6 |
| Basin area | 129.7 | 128.0 |
| Falling water above local z=27 | 148.3 | 146.5 |

The nearest clear road edge is **121.1 m** from the rock, at
(−6644.03, −3275.97, 340.29) m (`nearest_clear`).

These measure eye to exposed vertex, not visibility. The longest sampled
stretch with terrain sightlines to all three drops is 88 m. Check trees,
road furniture, foreground bank and the upstream join again at placement.

## Rebuild

From veloverse, set OUT to an absolute scratch path. Only the optional
last argument of falls_bake uses local licensed Granite Cliff colour;
omit it for procedural mineral grain on a clean checkout.

```sh
set -e
mkdir -p "$OUT"
timeout 60 nix develop --offline -c python3 landmarks/waterfall.py "$OUT"
for step in falls_mesh falls_check; do
    timeout 180 nix develop --offline -c blender -b --factory-startup --python-exit-code 1 \
        -P "landmarks/$step.py" -- "$OUT"
done
timeout 300 nix develop --offline -c python3 landmarks/falls_bake.py "$OUT" \
    ~/.cache/veloverse/fab_prep/coast/granite_cliff_rivav
timeout 30 nix develop --offline -c python3 scripts/import_waterfall.py --check "$OUT"
```

| Triangles | LOD0 | LOD1 | LOD2 |
| --- | ---: | ---: | ---: |
| FallsRock | 82,800 | 16,400 | 4,030 |
| FallsWater | 16,366 | 3,468 | 900 |
| Combined | 99,166 | 19,868 | 4,930 |

The rock bake subdivides each triangle into 256 displaced faces in memory
(21,196,800 total), interpolates their smoothed normals, and evaluates
colour and roughness at each texel. One 4K base/normal/ORM set and one
2K RGBA/normal set serve all LODs. The five review PNG maps total 68.26 MB
on disk. See stats.json for hashes, dimensions and budgets. Re-bake after
any export. Water is deliberately open and two-sided. UV0 separates the
fall, broken spray, feeder, stationary mist envelopes and pool; V increases upstream in
Blender and reverses on import.

### Water-only iteration

Use a **new**, empty OUT. Copy the approved rock and manifests from BASE, never
write into BASE. The water UVs and maps changed together: replace all three
water FBXs and both Cascade PNGs as a set. The importer already keeps U > 0.71
stationary; the new mist strip ends at 0.786, before the pool.

```sh
set -e
mkdir "$OUT"
cp "$BASE"/{FallsRock*.fbx,Granite*.png,geometry.json,stats.json,eyes.json} "$OUT/"
timeout 90 nix develop --offline -c blender -b --factory-startup --python-exit-code 1 \
    -P landmarks/falls_mesh.py -- --water-only "$OUT"
timeout 90 nix develop --offline -c blender -b --factory-startup --python-exit-code 1 \
    -P landmarks/falls_check.py -- "$OUT"
timeout 90 nix develop --offline -c python3 landmarks/falls_bake.py "$OUT" --water-only
timeout 30 nix develop --offline -c python3 scripts/import_waterfall.py --check "$OUT"
```

For these copied camera positions, skip falls_site and render just
`front_15 front_50 approach`. Recompute the eyes from the full build after moving the site.

## Review

With the prepared local scan and carved Ride Hub plan:

```sh
PLAN="$HOME/.cache/veloverse/world_gen/ride_hub"
timeout 30 nix develop --offline -c python3 landmarks/falls_site.py "$OUT" "$PLAN"
timeout 600 nix develop --offline -c blender -b -t 14 --factory-startup --python-exit-code 1 \
    -P landmarks/falls_review.py -- "$OUT" "$PLAN" all
```

Replace all with shot names to resume. `road` is the closest edge (behind the bank);
`approach` is midway along the clear stretch; `road_minus_150` and
`road_plus_150` follow route arclength. Terrain is triangulated plan
relief with proxy materials. `compare` stages the existing Granite Cliff
at 2.5× beside the isolated falls from the nearest clear eye. `front_5`,
`front_15` and `front_50` are 1.55 m above basin datum, measured
horizontally from the nominal last impact, not road positions.
Isolated shots expose normally buried sides. `lod1` and `lod2` use
rock bounds at 90° horizontal FOV (923 and 2,249 m); the separate
water mesh will switch at different distances.

For later Unreal handoff expose OUT as OC_WATERFALL inside vv and run
scripts/import_waterfall.py via scripts/ue_run.sh in separate sessions,
OC_STAGE=import then OC_STAGE=assign. Check scale, translucent spray, downhill
motion, pool stability and both LOD transitions from the dressed road
before accepting. Blender stills show a single phase, not runtime motion.

## Plunge-pool audio handoff

When moving the pair, update **[Veloverse.VaelFalls] PlungePoolM** in
`Veloverse/Config/DefaultGame.ini` to the world position in **metres** of
local (−5, −16, 23.5), not the buried pivot. Apply the plan yaw before
adding the pivot; do not apply the FBX handedness correction twice. RideAudio
reads it at startup on L_World only. A missing key disables the emitter.

The 44.1 kHz procedural stereo bed feeds the exterior ambience bus. Distance
is 3D: squared inverse smoothstep over 15–260 m for rumble/roar and 8–85 m
for spray. The camera right vector drives equal-power pan capped at ±0.78;
independent side noise is mixed at 0.46 of mid. One-pole differences at
30/125/900/4800 Hz shape rumble, body and hiss, with bounded ±22% swell.
Gain and pan track with a 65 ms time constant. Pause, menu and teleport
release in at most 45 ms before clearing filters; no WAVs or streaming assets.
