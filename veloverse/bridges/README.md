# Signature crossings · East and West Sound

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
- **West Sound, Greenwood to Vael** (road 42), suspension kit
  to replace for the existing cable-stayed bridge. Tour **26493–27795**,
  (−3470.84, 816.01, 10.54) to (−3827.46, −436.20, 8.84), 1,302 m.
  Midpoint (−3649.15, 189.90, 19.22). See the West Sound placement table below.

Both use the **3.50 m** riding width in Ride Hub info.json and
make_world_level.py, not the older 3.2 m half width in make_features.py.
Existing feature spans use concrete, steel and cable; the east kit instead
uses dressed arch rings, coursed masonry, a dark splash band, iron pickets
with brass collars and paired lanterns. Outer coping is 6.86 m across.
At integration, split rather than overlay the generated road and girder,
match the two end cross-sections and taper the old rails to ±3.10 m.
The dark deck is part of the kit. Recheck collision, clearance, route,
minimap and sound in that later pass.

## East Sound · five-arch viaduct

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

## West Sound · twin-tower suspension bridge

Replace the **whole** cable-stayed crossing, not just its centre. Local +X
points towards Vael at **−105.896555°** from plan +X, Z up, metres, no pitch
or roll (the grade is in the mesh). Plan XY is rounded to centimetres; use
the straight centreline through the pivot. The road ends at ±651 m, though
embedded truss fittings extend up to 34 cm beyond the Greenwood end.

| Station | Local X | Grand Tour | Plan X, Y, road Z (m) |
|---|---:|---:|---|
| Greenwood | −651 | 26493 | −3470.84, 816.01, 10.54 |
| Anchorage | −630 | 26514 | −3476.59, 795.81, 10.65 |
| Tower | −330 | 26814 | −3558.76, 507.28, 15.53 |
| Pivot | 0 | 27144 | −3649.15, 189.90, 19.22 |
| Tower | 330 | 27474 | −3739.53, −127.48, 15.23 |
| Anchorage | 630 | 27774 | −3821.70, −416.01, 8.89 |
| Vael | 651 | 27795 | −3827.46, −436.20, 8.84 |

The 660 m central parabola falls 77 m from the saddles. Two 300 m backstays
run to paired anchor blocks beside the 21 m approaches. Hangers at 10 m
centres carry a 6 m panel steel truss. The vermilion towers have X bracing,
arched openings, bolted portal plates and four red beacons at plan Z 108.25 m
(top). Each 15 × 23 m caisson bottoms at −6.78 m. The lowest sampled terrain
corners around the towers are −3.88 and −3.08 m. Water in the stills is
local −19.22 m; the ends are intentionally isolated from the banks.

Rebuild from veloverse, with a **separate** output directory:

```sh
set -e
ROOT=$(bash scripts/cache_dir.sh)
OUT="$ROOT/scratch/add-more-signature-bridges-across-veloverse-water-and-gorges/suspension"
mkdir -p "$OUT"
timeout 120 nix develop --offline -c python3 bridges/prepare.py "$OUT" "$ROOT/world_gen/ride_hub" --west
timeout 300 nix develop --offline -c blender -b -t 16 --factory-startup \
    --python-exit-code 1 -P bridges/suspension.py -- "$OUT"
timeout 30 nix develop --offline -c python3 scripts/import_west_sound.py --check "$OUT"
timeout 420 nix develop --offline -c blender -b -t 16 --factory-startup \
    --python-exit-code 1 -P bridges/review.py -- "$OUT" --west day dusk ride lit soffit
```

WestSound / _LOD1 / _LOD2: **268,944 / 204,464 / 118,608 triangles**,
18,898 / 15,598 / 9,738 closed solids. Same FBX checks as East Sound,
with **7,815 rays per LOD** (centre and ±1.74 m, every joint and midpoint).
Maximum height error **0.0014 mm** rounded up, against the linearly interpolated
Ride Hub profile. Five 2048² sets (vermilion enamel, marine blue steel paint,
ivory cable coating, cast concrete, macadam) each include colour, OpenGL
normal and ORM. Brass, beacon and lantern use separate material slots.

No Unreal work in Phase 1. Later, use OC_WEST_SOUND and import_west_sound.py
with the same two stages as East Sound, targeting /Game/World/Bridges/WestSound.
Keep the 3.50 m asphalt, blend shoulders and rails at ±2.52 m, and remove
the old road, stays, pylons and overlapping approach furniture. Recheck banks,
collision and route continuity on the then-current map. Only fixtures and
emissive surfaces ship in the FBX; reproduce review.py's night-only tower
washes and paired deck lights (30 m spacing except towers), and switch
Lantern Glow from 0.12 to 24. Beacon Glow defaults to 35.

### Is there a quick third site?

Not on this Grand Tour snapshot. The two Sounds exhaust routes.json's
bridge spans. Outside them, bilinear height.r16 sampling under all remaining
tour stations found at most 1.20 m from road to ground; the longest run over
1 m was just 13 samples (28336–28348). A through-truss over an open gorge
would need another surveyed route or a terrain cut, not a drop-in replacement.
