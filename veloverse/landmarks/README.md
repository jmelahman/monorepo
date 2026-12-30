# Coast · sea arch

From veloverse, set OUT to an absolute directory in scratch. The reviewed
bake uses the game's existing Huge Nordic Coastal Cliff. No downloads.
Run the following in a detached shell with a log for the long render.

```sh
set -e
SCAN="$HOME/.cache/veloverse/fab_prep/coast/huge_nordic_coastal_cliff"
for step in sea_arch check; do
    timeout 150 nix develop --offline -c blender -b --factory-startup \
        --python-exit-code 1 -P landmarks/"$step".py -- "$OUT"
done
timeout 120 nix develop --offline -c blender -b --factory-startup \
    --python-exit-code 1 -P landmarks/scan.py -- "$OUT" "$SCAN"
timeout 240 nix develop --offline -c python3 landmarks/grain.py "$OUT" "$SCAN"
timeout 30 nix develop --offline -c python3 scripts/import_sea_arch.py --check "$OUT"
setsid -f timeout 540 nix develop --offline -c blender -b --factory-startup \
    --python-exit-code 1 -P landmarks/review.py -- "$OUT" all compare "$SCAN" \
    </dev/null >"$OUT/render.log" 2>&1
```

Check render.log for completion. Instead of all, pass view names such as
front_road back_50 side_300 nearest under soffit lod. Without the local
library omit the scan.py step, the SCAN argument to grain.py and both
trailing comparison arguments. That generates a procedural mineral field
instead of the scan samples; it won't reproduce the reviewed finish.

## How the bake works

- sea_arch.py makes a closed, wave-cut solid. It packs the LOD0 triangles
  into one UV atlas before the lower LODs collapse, then saves target.npz
  with the corner frames and geometry.json with the three FBX budgets.
  check.py reads back the exports to check connectivity, winding, volume,
  opening, pivot, UVs, bounds, counts and drift from the reference surface.
- scan.py samples the vertices and UVs of the local stack at the same 3.1×
  scale as the comparison. grain.py takes a front-facing patch of colour
  and high-pass depth, rejecting hidden samples. These are **bake inputs**,
  not additional textures to import.
- Each target triangle is split into 256 displaced microtriangles. The
  source mesh is built in batches, not saved. A texel's barycentrics select
  its exact child face, so no projection ray can hit the opposite wall.
  Its geometric normal is projected into the LOD0 tangent frame. Two rings
  of neighbours estimate cavity, not global ambient lighting. Cavity also
  darkens colour and raises roughness. Waterline and vegetation masks use
  height and slope. Nearest valid texels pad the islands.
- The three shared 4096² maps are Stone (sRGB), Stone_N (OpenGL tangent
  normal) and Stone_ORM (linear cavity visibility, roughness, zero metal).
  stats.json includes source triangle count, covered texels, PNG byte
  total and hashes. Keep all generated data outside git.

## Review coordinates

Metres, +Z up, pivot on seabed. From world_gen/ride_hub, try (970, 4900,
−3) m, local +Y east and +X south. Nearest XY sample to the pivot across
routes.json routes, extra and island: (830.51, 4902.81, 13.02), 139.52 m.
Nearest eye to the surface is about 117.2 m on the centreline, 115.5 m
at the seaward edge using info.json's 1.75 m half width near (838.45,
4950.79, 14.76). The nearest view is from that edge. No level geometry
is shown. The road turnarounds and comparison use a 117 m stand-off at
road elevation plus 1.55 m; other views use 1.55 m above water. Back
views turn the daylight to illuminate the reverse. Soffit views use
longer lenses to inspect the roof. The 300 m views exercise LOD1; the
two switch estimates use the mesh sphere, 16:9 and 90° horizontal FOV.

## Editor handoff, not placement

Set OC_SEA_ARCH to the generated folder visible inside vv. Run
scripts/import_sea_arch.py via scripts/ue_run.sh in separate OC_STAGE=import
and OC_STAGE=assign sessions. The importer flips the normal's green
channel for Unreal. Verify scale, tangent shading and screen-size changes
in motion under /Game/World/Landmarks/SeaArch before placement. No
collision or lightmap UV generation intended.

## Ride Hub installation and checks

The approved exports live under shared scratch
`each-region-has-a-large-natural-landmark-as-a-3d-asset/`. Use **v2/final**
for the arch and **ice/clean** for the glacier, not the older parent builds.
The other directories are **falls**, **tors/jointed** and **basalt**.
Each individual importer's `--check DIR` verifies the manifest without UE.

Inside separate full-editor jobs, use `OC_EDITOR=1` and
`OC_START_MAP=/Engine/Maps/Templates/OpenWorld` with `scripts/ue_run.sh`:
run `import_landmarks.py` once with `OC_STAGE=import`, then once with
`OC_STAGE=assign`. Run `world_landmarks.py` in a third session to verify the
saved assets and replace just the six named actors and clear their sightlines.
No ground rebuild. Normal L_World features and trees dress passes also apply
the placements and exclusions. The arch and basalt share the harbour coast.

Run `bash scripts/landmark_stills.sh road` and `bash scripts/landmark_stills.sh far`
in separate vv jobs for Medium in-game views. The road batch includes both
overcast checks. Set OC_OUT to a fresh scratch directory for each revision;
existing shots are skipped so interrupted batches can resume.
