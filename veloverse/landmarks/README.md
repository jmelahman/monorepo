# Coast · sea arch

From veloverse, set OUT to an absolute scratch directory. The only build
inputs are the scripts. Use a detached shell with a log for the render pass.

```sh
timeout 120 nix develop --offline -c python3 landmarks/grain.py "$OUT"
for step in sea_arch check; do
    timeout 150 nix develop --offline -c blender -b --factory-startup \
        --python-exit-code 1 -P landmarks/"$step".py -- "$OUT" || exit 1
done
timeout 30 nix develop --offline -c python3 scripts/import_sea_arch.py --check "$OUT"
setsid -f timeout 300 nix develop --offline -c blender -b --factory-startup \
    --python-exit-code 1 -P landmarks/review.py -- "$OUT" all \
    </dev/null >"$OUT/render.log" 2>&1
```

Check render.log for completion. Instead of all, pass individual view names
(e.g. front_road back_50 side_150 front_300 nearest under lod). To include
the comparison, append `compare "$HOME/.cache/veloverse/fab_prep/coast/huge_nordic_coastal_cliff"`
after all. This loads the local STACKS scan at 3.1× for the last frame only.
The scan and its albedo are not used for generation or export.

The FBXs use metres, +Z up, with the pivot on the seabed and the arch
opening along Y. The first three UV channels are local YZ, XZ and XY
projections, sheared with the strata. Stone RGB blends them; A carries
bed colour and wetting. One 4096² colour map spans 80 m (51.2 texels/m);
no projection wraps. At 117 m and 90° horizontal FOV even a 3840-wide
frame samples only about 16 pixels/m head-on. Stats include the source
PNG size, not cooked bytes. Read-back checks each shell for connectivity,
closed edges, consistent winding, positive volume, bounds, UVs, weights
and budgets, and measures LOD0 vertex distances to the simplified surfaces.

## Review coordinates

From world_gen/ride_hub (7 m grid), try (970, 4900, −3) m, local +Y east
and +X south. The sea is at 0. The nearest XY route sample to the pivot
across routes.json routes, extra and island is (830.51, 4902.81, 13.02),
139.52 m away. The three road views use that radius and road elevation
plus 1.55 m. The nearest view instead looks obliquely from the seaward
edge near (837.4, 4945.9, 14.59). Other views use 1.55 m above water.
Distances are horizontal to the pivot. Back views turn the daylight rig
to illuminate the reverse. The 300 m views use LOD1 and 650 m uses LOD2.

## Editor handoff, not placement

Set OC_SEA_ARCH to the generated folder visible inside vv. Run
scripts/import_sea_arch.py via scripts/ue_run.sh in separate OC_STAGE=import
and OC_STAGE=assign sessions. Check /Game/World/Landmarks/SeaArch for
scale, preserved vertex colours, all three UV sets and screen-size changes
in motion before placement. No collision or lightmap UV generation intended.
