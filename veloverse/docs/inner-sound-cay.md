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
