# Frostholm · land-terminating glacier

## Fit to the Snow Loop

Use the snowy hollow above `frost_round`. In Ride Hub plan metres put the
pivot at **(1640.48, −5832.77, 171.50)**, upright at unit scale. Point local
+Y uphill along (−0.7071, −0.7071), +X along (−0.7071, +0.7071). These are
mesh axes before any importer axis conversion. The 134 × 173 × 66 m solid
includes its buried base. Don't snap the pivot to the surface: the back
rolls down *under* the rising snowfield, the flanks narrow into the sides
of the hollow, and the lower edge of the apron disappears into the valley
floor. Minimum sampled cover over the low closure was 1.55 m. Check the
join again if the landscape changes.

At 1.55 m eye height the nearest road sample to exposed till is about
128.7 m on the centreline or **126.9 m** at the near edge (eye at
1769.64, −5689.67, 196.60). Nearest fallen ice and standing front are
about 146.9 and 165.4 m from the edge, respectively, farther along the
bend. These are 3D sample-to-vertex distances, not pivot distances or
line-of-sight tests. Run ice_site against the carved plan to repeat them.

## Rebuild outside the tree

From veloverse, set OUT to an absolute scratch directory. Run in order;
a new mesh requires a fresh read-back and bake.

```sh
set -e
mkdir -p "$OUT"
touch "$OUT/.keep"
timeout 60 nix develop --offline -c python3 landmarks/glacier.py "$OUT"
for step in ice_mesh ice_check; do
    timeout 180 nix develop --offline -c blender -b --factory-startup --python-exit-code 1 \
        -P "landmarks/$step.py" -- "$OUT"
done
timeout 300 nix develop --offline -c python3 landmarks/ice_bake.py "$OUT"
timeout 30 nix develop --offline -c python3 scripts/import_glacier.py --check "$OUT"
```

The front, collapsed ice and till are one continuous shell. Blender makes
the LODs and checks the exported FBXs. The baker subdivides each LOD0
triangle into 256 displaced source triangles in batches, so the 20.43M
triangle source needn't be saved. Firn and Terminus each have one unique
4096 atlas set (colour, tangent normal and cavity/roughness/zero), shared
across all three LODs. See stats.json for counts, PNG bytes and hashes.
Pass `~/.cache/veloverse/fab_prep/mountain` after OUT to ice_bake to sample
the Huge Icelandic Volcanic Cliff albedo instead of using its cached median.

## Local review and handoff

With the Ride Hub plan and prepared mountain assets in the local cache:

```sh
timeout 30 nix develop --offline -c python3 landmarks/ice_site.py "$OUT" \
    ~/.cache/veloverse/world_gen/ride_hub
setsid -f timeout 590 nix develop --offline -c blender -b -t 18 --factory-startup \
    --python-exit-code 1 -P landmarks/ice_review.py -- "$OUT" all \
    </dev/null >"$OUT/render.log" 2>&1
```

Poll render.log for completion. For standalone review replace all with
shot names such as `front_50 front_150 front_300 front_1000 left right above
crevasse back lod1 lod2`. These intentionally expose the skirt above a flat
plane; front distances are to the nominal ice face, not the apron. Switch
shots assume 90° horizontal FOV and 16:9. The comparison uses the road eye
but stages the existing volcanic cliff and Snow Pile (xgxhcjxqx) beside
the isolated asset. Road, headwall and join show the actual triangulated plan relief,
not a dressed level.

For editor handoff expose the checked output as OC_GLACIER inside vv.
Run scripts/import_glacier.py via scripts/ue_run.sh in separate sessions
with OC_STAGE=import then OC_STAGE=assign. The importer flips normal green
for Unreal. Verify both slots, scale, shading, visibility from the dressed
road and LOD transitions in motion before placing. No world edits here.
