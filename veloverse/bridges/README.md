# East Sound · five-arch viaduct

Phase 1 is an asset review, not a placement. Coordinates below are plan metres,
in Grand Tour order in the existing Ride Hub snapshot. Recheck after regeneration.

## Crossing survey

- **East Sound, Frostholm to the Moor** (network road 24, reverse). The
  existing 919 m girder runs from (1646.62, −3810.58, 9.02) to
  (2378.42, −3254.68, 11.46). Replace its crest, not the whole strait:
  tour samples **53886–54018**, (1984.26, −3554.11, 19.53) to
  (2089.36, −3474.25, 19.60). Pivot **(2036.81, −3514.18, 19.95)**,
  local +X along the road, about 37.23° from plan +X. Peak 19.97 m.
  Five 24 m bays with 21 m nominal openings, plus two 6 m approach slabs.
  Six cutwaters terminate at −8.05 m, at least 2.01 m below all sampled
  seabed corners. The high centre keeps the arch springs above the tide.
- **West Sound, Greenwood to Vael** (road 42), potential later suspension
  replacement for the existing cable-stayed bridge. Tour **26493–27795**,
  (−3470.84, 816.01, 10.54) to (−3827.46, −436.20, 8.84), 1,302 m.
  Midpoint (−3649.15, 189.90, 19.22). Survey only; no second kit yet.

Both use the **3.50 m** riding width in Ride Hub info.json and
make_world_level.py, not the older 3.2 m half width in make_features.py.
Existing feature spans use concrete, steel and cable; the east kit instead
uses dressed arch rings, coursed masonry, a dark splash band, iron pickets
with brass collars and paired lanterns. Outer coping is 6.86 m across.
At integration, split rather than overlay the generated road and girder,
match the two end cross-sections and taper the old rails to ±3.10 m.
The dark deck is part of the kit. Recheck collision, clearance, route,
minimap and sound in that later pass.

## Rebuild and review

From veloverse:

```sh
set -e
ROOT=$(bash scripts/cache_dir.sh)
OUT="$ROOT/scratch/add-more-signature-bridges-across-veloverse-water-and-gorges/viaduct"
mkdir -p "$OUT"
timeout 120 nix develop --offline -c python3 bridges/prepare.py "$OUT" "$ROOT/world_gen/ride_hub"
timeout 90 nix develop --offline -c blender -b -t 16 --factory-startup \
    --python-exit-code 1 -P bridges/viaduct.py -- "$OUT"
timeout 30 nix develop --offline -c python3 scripts/import_east_sound.py --check "$OUT"
timeout 240 nix develop --offline -c blender -b -t 16 --factory-startup \
    --python-exit-code 1 -P bridges/review.py -- "$OUT" day dusk ride lit soffit
```

Blender reimports each FBX. **54,576 / 32,672 / 16,320 triangles**, with
3,933 / 2,161 / 1,161 individually closed solids; parts intentionally bed into
each other. Checks cover manifold edges and vertices, winding, positive volume
per shell, non-adjacent self-intersections within shells, tangents and slots.
795 downward rays per LOD check asphalt, upward normals and less than 1 mm
height error against the interpolated plan. Twelve 2048² PNGs provide base
colour, OpenGL normals and packed AO/roughness/metallic for four tile sets.
The importer checks hashes, headers, alignment, budgets, bounds and slots.

Review stills are 1920×1080 Cycles renders of the imported LOD0 on a water
plane at local −19.95 m. The isolated ends are intentional. Review lights
are not actors in the FBX. For a later asset import, set OC_EAST_SOUND to
the kit directory inside vv and run scripts/import_east_sound.py with
OC_STAGE=import and then OC_STAGE=assign in separate editor sessions. The
target is /Game/World/Bridges/EastSound only. Lantern Glow defaults to 0.12;
the dusk rig uses 24 plus warm deck lights and shielded pier spots (positions
in review.py). Editor import, night switching and placement are pending.
