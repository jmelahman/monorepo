# Signature crossings · East and West Sound

Both kits are installed in L_World. Coordinates below are plan metres, in Grand
Tour order. The FBX decks have the grade baked in; do not pitch, scale or overlay
them on the generated roads.

## Reinstalling in Ride Hub

1. Run the two offline `--check` commands below against the separate approved
   kit directories. In vv the scratch root is `/workspace/ue/scratch`.
2. For a fresh import, use the full editor (`OC_EDITOR=1`), setting
   `OC_EAST_SOUND` and `OC_WEST_SOUND` to the respective kit directories.
   Run each importer via `bash scripts/ue_run.sh import_east_sound.py LOG`
   or `import_west_sound.py`, first with `OC_STAGE=import`, then in a fresh
   editor with `OC_STAGE=assign`. Check the Python log, not just the exit code.
3. Road dressing places the installed kits automatically; feature dressing
   skips both original girders. To patch the existing map without regenerating
   anything, use a fresh editor job from veloverse (set LOG to a scratch path
   visible inside vv):

   ```sh
   kanban job submit --resource unreal --expect 5m -- nix run --offline .#vv -- \
     env OC_EDITOR=1 OC_START_MAP=/Game/World/L_World timeout 600 \
     bash scripts/ue_run.sh world_bridges.py "$LOG"
   ```

   Require `Saved Sound bridges` after both zero-miss checks. This checks three
   wheel lines per metre, from 2.5 m above the road, including 4 m beyond each
   joint. No landscape or ground material build is needed.
4. After a road regeneration, run `nix develop -c pytest -q scripts/test_sound_approaches.py`
   on the new OC_SRC before dressing. The four original road_bridge pieces
   remain in Ride Hub as survey input for road_cover; they are **not** placed.
   The bank generator fits the two East approaches and trims the last ring of
   road_asphalt_108 and first of 109 at West. Re-survey if those cuts move.

The lanterns share MPC_Grass's Lamps switch and the ten pooled road lights.
RidePawn places the architectural spots in kit-local metres. Verify the Grand
Tour and its reverse with `-RideBridgeLog`: probe=2, deck=1 on both decks.
East stays on bridge sound beyond the arches; West fades back to road at the banks.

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
in review.py). The in-game material compensates for eye adaptation.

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

For editor import, use OC_WEST_SOUND and import_west_sound.py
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

## Phase 1 · Pacific notch (asset only, not installed)

Build into a fresh scratch directory. These commands do **not** read the
Ride Hub survey. The profile uses local X, lateral zero and design elevation;
the FBX pivot is at the centre of the riding surface, +X along the crossing.

```sh
set -e
S=$(bash scripts/cache_dir.sh)/scratch/$(basename "$(git branch --show-current)")
KIT=cliff_arch
FLAG=--cliff
OUT="$S/$KIT"
mkdir -p "$OUT"
timeout 120 nix develop --offline -c python3 bridges/prepare.py "$OUT" "$FLAG"
timeout 120 nix develop --offline -c blender -b -t 16 --factory-startup \
    --python-exit-code 1 -P "bridges/$KIT.py" -- "$OUT"
timeout 30 nix develop --offline -c python3 "scripts/import_$KIT.py" --check "$OUT"
timeout 600 nix develop --offline -c blender -b -t 16 --factory-startup \
    --python-exit-code 1 -P bridges/review.py -- "$OUT" "$FLAG" day dusk ride lit soffit
```

**CliffArch** · proposed pivot (808, 5650, 22), ends X=760 and 856.
Flat 96 m deck, asphalt ±1.75 m, flush concrete shoulders to ±2.50 m,
zinc rails at ±2.68 m. Twin parabolic ribs spring into the rock seats at
local ±46 m; foundations cover |X|=43.2–48 m, |Y|≤3.70 m down to plan
Z=−6 m. Fit the rock cheeks around them and verify bed cover at integration.
No centre support. Day and dusk renders intentionally omit land. Warm
rail lights at X=−42…42 every 6 m, Y=±2.42, local Z=1.12 in review only;
the FBX carries fixtures and Lantern glass. Use OC_CLIFF_ARCH with
import_cliff_arch.py in the two stages above, targeting /Game/World/Bridges/CliffArch.

LOD0/1/2: 26,004 / 11,876 / 4,364 triangles, 1,659 / 799 / 269 closed
solids. 579 deck rays per LOD, max error <0.0005 mm. Concrete, Zinc and
Macadam each have 2048² colour, OpenGL normal and ORM maps.

## Phase 1 · Saltwind Strand river (asset only, not installed)

**StoneRiver** is the current choice. Repeat the Pacific notch recipe with
**KIT=stone_river** and **FLAG=--stone** before setting OUT. For later
two-stage import use OC_STONE_RIVER and import_stone_river.py, targeting
/Game/World/Bridges/StoneRiver. Do not overlay RiverTruss or a generated deck.

Centre at plan Y=2420, Z=5 with local +X along the route. The flat riding
surface ends at ±10 m: 3.50 m macadam plus two flush 0.75 m dressed stone
shoulders. Beyond the 65 mm curb, a 35 mm deep top rail at Z=1.04 m and
four 8 mm bronze-tone cables leave about 90% of the rail open. The 55 mm
posts stand 2.475 m apart at Y=±2.68. Every other post has a hooded marker;
only the glow surfaces and hardware ship. Review lights: X=0, ±4.95, ±9.9,
Y=±2.53, Z=0.48, in local metres.

The arch has a 16 m chord and 3 m rise. Its dressed ring broadens towards
both angled spring seats. Allow **26 × 10.2 m** overall for the flared, descending wing
walls beyond the joints. Foundations reach plan Z=−5 m; verify riverbed
cover and fit banks at integration. The stills use water at plan Z=0 and
intentionally omit the banks and approaches.

LOD0/1/2: **7,428 / 2,184 / 1,232 triangles**, 531 / 168 / 94 closed solids.
Each reimport passed 123 deck rays (maximum error <0.0005 mm) and 123 upward
3 m clearance rays. Ashlar, Freestone, Tide and Macadam each have 2048²
colour, OpenGL normal and ORM maps.

### Superseded timber alternative

Repeat the Pacific notch recipe with **KIT=river_truss** and **FLAG=--river**
before setting OUT. Use OC_RIVER_TRUSS and import_river_truss.py for a
later two-stage import into /Game/World/Bridges/RiverTruss.

**RiverTruss** · centre on the river at plan Y=2420, Z=5; yaw local +X
along the surveyed route. Flat joints at ±10 m, asphalt ±1.75 m and flush
planks to ±2.50 m. Seat the stone abutments in the banks, |X|=8.70–10 m,
|Y|≤3.325 m, down to plan Z=−5 m. Caps project to |X|=8.40 m and
|Y|=3.48 m. Verify bed cover against the new terrain before placement.
No pier in the opening. Eight bracket lanterns, review lights at local
X=±9.6 and ±3.2, Y=±2.06, Z=2.12. Only the fixtures ship in the FBX.

LOD0/1/2: 32,944 / 8,848 / 4,168 triangles, 1,492 / 540 / 246 closed
solids. Each LOD passed 123 deck rays (max error <0.0005 mm) and 123
upward 3 m clearance rays. Cedar grain follows the individual boards;
Cedar, Ashlar and Macadam each have 2048² colour, OpenGL normal and ORM.
