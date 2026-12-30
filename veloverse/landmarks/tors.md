# The Moor · weathered granite tors

One solid, not a camera-facing hill shell. Metres, +Z up, plan XY, pivot on
the underside. The irregular hard/soft sequence, bed cycle and front relief
come from `scripts/moor_outcrop.py`. The dip varies across the three crowns:
the west shoulder carries the local dip, while sheets flatten and turn back
on the centre and east stacks. The same bed coordinate drives the joints,
undercuts and baked veins. Broad cross joints break the caps. The local
Rock scan supplies mineral contrast; peat, lichen and straw-olive heath
collect on ledges rather than tinting the whole face.

## Build and verify from veloverse

Use absolute paths, an empty OUT under ticket scratch, and the existing
Ride Hub plan. Keep generated FBX, maps, intermediates and renders out of git.

```sh
set -e
PLAN="$HOME/.cache/veloverse/world_gen/ride_hub"
SCAN="$HOME/.cache/veloverse/fab_prep/mountain/granite_rocky_ground"
mkdir -p "${OUT:?set OUT to a scratch directory}"
timeout 90 nix develop --offline -c python3 landmarks/tors.py "$OUT"
for step in tor_mesh tor_check; do
    timeout 150 nix develop --offline -c blender -b --factory-startup \
        --python-exit-code 1 -P landmarks/"$step".py -- "$OUT"
done
timeout 45 nix develop --offline -c python3 landmarks/tor_site.py "$OUT" "$PLAN"
timeout 240 nix develop --offline -c python3 landmarks/tor_bake.py "$OUT" "$SCAN"
timeout 30 nix develop --offline -c python3 scripts/import_moor_tors.py --check "$OUT"
timeout 540 nix develop --offline -c blender -b -t 14 --factory-startup \
    --python-exit-code 1 -P landmarks/tor_review.py -- "$OUT" "$PLAN" all
```

Without SCAN omit its argument for procedural grain. The reviewed build
uses 24,140,800 displaced microtriangles, baked in batches onto 94,300
triangles. The two collapses retain the UVs (19,200 and 4,760 triangles).
One 4096² set: Granite sRGB, Granite_N tangent +Y and Granite_ORM linear
cavity/roughness/metal. Preflight hashes all six files against stats.json.
The separate Blender read-back checks scale, pivot, slots, UVs, tangents,
winding, connectivity, manifold edges and vertices, volume, intersections
and LOD drift. The reviewed mesh is 87.53 × 49.61 × 42.28 m; p99 surface
drift is 0.11 and 0.35 m respectively.

## Site and daylight review

Try pivot **(5264, −574, 131) m**, no rotation. On `moor_cliffs`, ride to
**4,768 m** from the start of the plan polyline, road **(5214.95, −416.75,
117.42) m**. Look towards the central crown from 1.55 m above the road.
This is the middle of a 110 m reveal; the minimum terrain margin to all
three crown targets is 1.70 m. Vertices in the bottom 1.5 m of the mesh
are buried by at least 3.11 m. These are plan checks, not placement.

Pass individual frame IDs instead of `all` for faster review. All are
1920×1080 Blender daylight renders, not editor captures.

- `edge`: the physically closest edge eye (119.20 m to the FBX) is
  completely screened. `nearest`: first clear sampled edge eye by distance
  to exposed vertices, (5167.67, −439.54, 120.33) m. Rays to 2 m below
  the three tips clear the triangulated terrain by 0.011/1.695/0.733 m.
  The closest FBX point is buried (130.43 m); nearest exposed vertex
  133.01 m; nearest terrain-visible vertex 139.48 m. Prefer `reveal`
  for the full silhouette. `join` and `reverse` show actual plan relief.
- `compare_near` keeps that same nearest eye but widens the lens and
  substitutes a sloping stage so both assets are visible. Left: new
  tors. Right: existing feat_moor_outcrop.gltf on its own hill with a
  proxy rock/heath shader. The diagonal stair-steps on the right belong
  to that existing shell only. Compare colour family, not exact UE shading.
- `front_5`, `front_15`, `front_50`, `front_150`, `front_300` are measured
  from the FBX surface, not the pivot, on a level inspection stage.
  The 5 m stress view is softer than the actual road view. Check `back`,
  `west`, `side`, `above`, `underside` and the two switch views `lod1` and
  `lod2` for the reverse, underside and distant outline.

## Editor handoff only

Set OC_MOOR_TORS to the generated folder visible inside vv. Run
`scripts/ue_run.sh import_moor_tors.py LOG` in separate Unreal jobs with
OC_STAGE=import then OC_STAGE=assign, using OC_EDITOR=1 for the static
mesh subsystem. Destination: /Game/World/Landmarks/MoorTors. Assignment
flips tangent green for UE, installs the LODs and sets screen sizes
1/0.19/0.078. No world edits, collision or lightmap generation.
