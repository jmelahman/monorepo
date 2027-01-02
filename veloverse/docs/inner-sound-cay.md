# Inner Sound • Channel Market to Dune Well

Survey in metres on the retained road centrelines. Distances in the schedule start at
the junction mouth, not the node. No changes to the graph, bridges or wearing course.

    R — stone bridge — CR — stalls — C — JC
                     tidal steps    │ CK
                                    ║ 442 m crossing
                             beach village
                      lagoon    ╰───────────╮  2.4 km strand
                                   surf     ║ 188 m crossing
                                            K  pine apron
                                           / \
                                 direct KD/   \DK rollers
                                         D ────╯
                                  spring on west side

* CR is at 6–7 m, CK mostly at 5 m, but the old sand rule starts at **zero**
  weight at 5 m. At CK 1600 the old landscape 8 m either side was 4.8 m:
  Grass 248, Sand 7. The sea was over 200 m away on both sides. Narrow the
  strand rather than lowering the road. Keep both causeways open. Use one-sided
  courts 12–24 m back, gaps through to the lagoon, and an uninterrupted paved
  4.5 m ride with a 3 m pedestrian walk on the land runs.
* Keep the windward end green for 250 m before the first orchard wall. The
  desert envelope formerly reached back across K. Use asymmetric sand ridges
  with a short lee slope rather than more atlas noise.
* Put the spring at **D**, not the old oasis still's target (4327,3091), which
  is on the far DK loop, 1.39 km from D. The old radial mask removed Desert
  there, boosted moisture and allowed forest. Keep that bend dry. A west-side
  hollow at the junction shares its palm skyline with both approaches.
* Inventory: checked World/Features harbour houses A–D (plaster, siding, ochre,
  deep stone footings), lighthouse, market stall, cargo, boats, boathouse,
  pavilion, 606 retaining walls and the live house variants; DZ Monterey,
  Torrey and stone pines; Megascans Alexandra, tropical and fan palms, giant
  reed, reed grass, toad rush, marram and mossy stone wall. Prefer existing
  meshes and slot overrides over new building or plant imports.

## Paint and import

The original generator (88bee236f) faded Sand out from 4–7 m and used a
moisture-only desert below 65 m. Later coastal limits (3.4–5 m, 4–6°),
the lee ellipse and an explicit wet exclusion around the *camera* explain
the two lawn views. The grass was present in the exported weights, before
the editor imported them. Generic tree scatter then sampled Forest.

The isolated ground stage reads each info.layers plane as a landscape
weight via climb_world.landscape. Keep the live MI_WorldGround read-only.
Reserve the maintained strand, dry rollers, spring margins and clear shoulders
first with its existing **Verge** (bright_desert_sand, no grass output); spend
only the remainder on the atlas layers. The shared **Sand** would grow
hydrangeas and **Desert** would grow cacti and sandstone. This is dry warm
sand, not a promise of white film colour: check tint, waterline and turbidity
in-engine before sign-off. The world preset's ordinary rippled/wet Sand still
has its original elevation, shelter and slope gates. No road-distance texture
from the live hub is assumed to match this network. The spring is separate
from the sea, not a new river or a change to the height datum.

## Offline review

Set `OC_V2_OUT` to a new absolute scratch directory, not the shared source.
Run `scripts/make_v2_1.py`, then `scripts/dress_v2_1.py`, with
`nix develop -c python3`. Keep the variable set for
`nix develop -c pytest -q scripts/test_v2_cay.py`: three tests need the
export, including the full network clearance and layer-sum checks. Compare
the road meshes, approaches, routes and ride routes against a control made
from the same graph. The layer list in ride_info should change.

At a 1.6 m eye, check CR 109 toward C for the light and CR 238 looking
across the channel. Ride CK 973 and 1376 in opposite directions through
the courts, then CK 1710 and 2110 for the open water windows. On KD compare
166 and 311 across the first orchard wall. On DK compare 2040 and 2200
across the lee crests, then sight the pool from DK 11 and both ends of
the crossing road. The muted spring reflection and the width of the dry
shoulder at K need a game check, not a judgement from flat-colour proxies.

The schedule has 6,794 instances in 32 mesh groups. Counting each material
slot once per group, plus nine on Cay.gltf, gives **130** nominal draws
(Lakefront: 266). The uncropped LOD0 sum is 9,442,081 triangles, including
112,794 for the joined paving, palm stems and water. These are inventory
counts, not measured visibility, shadow passes or frame cost. The orchard
uses reduced DZ oak crowns, not a botanical olive. The tallest palms use
the scan fronds in stacked crowns; inspect their joins, wind motion and
distance transitions before accepting the silhouette.

The ecological dress pass receives buffered lot and corridor exclusions
for the quay, courtyards, jetty, promenade, orchard and spring. It also
rejects generic plants on the managed sand and fades its Dirt edge out
with Verge. Otherwise a second pass can repaint a clean terrain export.
The Jade-distance factor in the coral rule suppresses Sand near a river;
it is not a reason to change every sheltered shore. On the CK 850–3000 m
transect the control averaged Grass 250/255 at both 8 m offsets. After
dress those offsets are Verge 255, Grass and Dirt zero. The tests check
the base layer sum before independent rounding of the extra dress layers,
then sample the finished planes every two metres across the strand.
