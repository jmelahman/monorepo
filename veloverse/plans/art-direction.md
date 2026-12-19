# Veloverse art direction · 19 December 2026

**Make the next bend inviting and the nearest three metres believable.** A rider should know
where they are from the roadside alone. Keep the colour of a clear interval under a moving
storm: blue-grey distance, warm stone and earth, rich greens in sunlight, cool shadows deep
enough to give volume but open enough to see bark. Let paint, flowers and breaking water
carry the brightest accents. Spend detail where materials meet: wheel track to grass, steel
to post, shop to pavement, snow to rock.

| Place | What the rider should feel and see |
| --- | --- |
| Harbor | A busy Chicago morning. Open blue water on the left, pale broom concrete and worn yellow dashes, groups of people between pools of shade. Short lawn, long views. |
| Coast | The city falls away. Warm fractured headlands alternate with sudden blue gaps; dull zinc follows the drop. Tall grass gives way to crushed brown stone where cars pull off. |
| City avenue | A street you could give directions on. Close brick and limestone bases, dark recessed doors, shop glass with depth. Trees and parked cars frame crossings, not an empty plaza. |
| Greenwood | A sheltered green tunnel with occasional light across the road. Overlapping crowns, red-brown trunks, fern pockets and leaf mould beneath; a glimpse of lake through the left bank. |
| Vael | Air and altitude. A warm dirt ribbon leads through flowered grass and thinning pine to immense, cool, fractured granite. Keep the notch clear. |
| Moor | Exposed and windy. Straw, olive and rust heath in uneven low mats, white flowers, bare peat and weathered tors. Turbines give scale; silence between landmarks is intentional. |
| Frostholm | A freshly cleared pass. Charcoal asphalt, granular dirty margins, blue-white drifts and silver branches against slate. Dense frosted scrub below, spare rock above. |

## Daylight decision

**Use a middle rig for art review**, not either extreme. Trial prescription for
`scripts/oc_climb.py` via `look` before changing defaults; these values have **not** been rendered:

    ev=-2.2  exposure=0.0  sun=3.0  sky=1.8  clouds=0.45
    temp=5000  sky_warm=0.25  sky_lum=0.5  fog_start=0  volumetric=1
    fog density=0.008  falloff=0.02

Keep the control's EV lock for comparison. Reduce direct light and compensation from
LIGHT_LOOK (6, +0.6); raise sky fill above control (1.5) rather than lifting all whites.
The control (sun 2, −0.15, clouds 0.6) brings back warm rock, steel flutes and the Harbor
dash but loses whole tree masses in Greenwood and Vael. Current preserves more branch
detail and cooler snow, yet Greenwood asphalt nearly merges with its paint. LIGHT_LOOK
doesn't specify EV; record effective volume settings, don't assume a matched lock.
Several variables changed together: the pairs do not isolate a shader fault.

Evidence: all 14 board 28 attachments on `capture-the-sentinel-stills-set-and-check-the-unchecked-screens`
and its worker review, plus #947's second terminal set. Below, each place names **both**
`sentinel_2026-12-19/{current,control}` frames, in this capture order:

| Key | Camera | Attachment prefixes, current / control |
| --- | --- | --- |
| Coast | `feat_coast_rails_turnout` | ce7f / 6fea |
| Harbor | `ride_00_harbor` | 872a / 20cd |
| Avenue | `feat_city_avenue` | 48ea / cca8 |
| Greenwood | `ride_02_greenwood` | c403 / 715f |
| Vael | `ride_03_vael` | e1a1 / 760f |
| Moor | `ride_05_the_moor` | e4ec / db01 |
| Frostholm | `ride_04_frostholm` | d24b / 3556 |

## Ten fixes in order of rider impact per effort

Rank favours repeated screen time, obvious physical errors and cheap, reversible tests.
S = one focused trial; M = a local implementation plus checks; L = multiple sittings.
Python paths start at `scripts/`; C++ at `Veloverse/Source/Veloverse/Private/`.

| # | Evidence and problem | First system to inspect | Done when |
| --- | --- | --- | --- |
| 1 · S | Greenwood and Vael swing from chalky verges to black crowns; Coast beam goes blue-black in current. | `oc_climb.py` LIGHT_LOOK, FOG_LOOK and post volume; `climb_world.py::_feature_guardrail` only if still local. | Lit grass has individual blades, shaded trunks separate, road paint stands out and steel shows two folds without glowing. |
| 2 · S | Coast: detached blades of rock hang in the left sea opening, even in #947. | `make_features.py` sea_stacks, sea_faces, pch_coast; identify the emitting instance first. | Clear air between sound silhouettes; every visible stack meets water or parent rock from both approaches. |
| 3 · S | Frostholm: green spikes on the right snowfield and by the left bushes in both looks. | `make_world_level.py` paint_band → paint_and_trees; `oc_climb.py` Snow gate; `biomes.py` world rows. | No summer shoots in continuous snow; frost shrubs, their shadows and adjacent summer cover survive. |
| 4 · M | Vael's teal strip and Moor's pale apron/dark right border trace the path like tape. | `climb_world.py::path_material`, `oc_climb.py::_road_fold`, `make_world_level.py` fine_distance. | Both shoulders break naturally into local cover without a parallel stripe, buried gravel or plants in wheel tracks. |
| 5 · M | Avenue: sky occupies roughly two thirds; cars at the frame edges appear skewed and a dark rectangle interrupts the asphalt. | `make_features.py` city view, parked assemblies and _city_streets; `city.py` plan. | At rider height a near frontage frames the street, cars sit parallel at the curb, and the centre lane reads as one surface. |
| 6 · M | Frostholm: smooth white planes cut against perfectly straight brown road margins. | `oc_climb.py` Snow FLAT/relief; `make_world_level.py::paint_band` shoulder; `climb_world.py` road skirt. | Low side light reveals broken granular melt patches and shallow drift shadows, not a continuous curb; both white lines stay clean. |
| 7 · L | Harbor: lamps recede to a vanishing point without one human destination; the lawn and distant blocks repeat. | `make_features.py::lakefront_park` for anchors; `RideWorldLife.cpp` Init/Tick for encounters. | One walking pair heads toward the bench and a cyclist passes on a separate line; feet and wheels stay planted through a reverse approach. |
| 8 · M | Vael: a cellular pattern covers the whole back wall; thin white wedges cut across it. | Separate landscape Rock in `oc_climb.py` from `make_features.py::cliffs` instances before editing. | Large bedding planes read before small cracks, no repeated cells or detached white slivers against the notch from two positions. |
| 9 · M | Greenwood: bright lawn runs into similar crowns with little floor transition. | `make_world_level.py` trees_band, canopy_map, paint_litter; `make_features.py::tree_feet`. | Litter and fern pockets sit under overlapping trunks, with daylight beyond; no continuous lawn under deep cover or obstruction of the road. |
| 10 · M | Moor: smooth left mound and dark holes between heath clumps flatten the foreground. | `make_world_level.py::paint_band`, `biomes.py` Heath and `make_features.py::cliffs`. | Peat and small stone explain the gaps, irregular rock breaks the mound, flowers and turbine silhouettes still lead the eye. |

## Five single-sitting briefs

Run serially after the already queued boulder, bridge and forest-verge checks. Do not
duplicate them. Estimates exclude queue time. Use the camera keys above, identical FOV,
weather, settled vegetation and shot order before/after, with a throwaway warm-up.
Save the wide and native foreground crops beside the previous version and real reference.
For 2–5 freeze the accepted light. If diagnosis disproves the proposed cause, hand off
the isolated evidence rather than rebuilding unrelated systems.

### 1 · Greenwood opening — set daylight for the whole ride (2–3 h)

In `oc_climb.py` test the prescription above against the control, first with Greenwood,
Vael and Coast. If trunks still merge, compare sky 1.8 vs 2.0 alone. Recheck the winner
on all seven, including Harbor concrete, Avenue clouds, Moor flowers and Frostholm snow.
Compare the right boulder and left trunk in Greenwood at native size. Require #1 plus
visible branch shadows in snow and yellow dashes to mid-distance. Check #947's
`feat_coast_rail_terminal_tip` and `feat_coast_rail_terminal_far` for bolts and folds;
keep both ends and existing post clearance. Do not repaint the rail to rescue one rig.
Record effective values and a matched HUD-off midday Greenwood frame against
`RidePawn.cpp`; don't lock the live day cycle to the review EV.

### 2 · Big Sur turnout — open one clean sea window (2–4 h)

Locate the shards around pixel (410, 500) in the 1920×1080 Coast frame. Isolate the
three #2 feature groups by bounds and inspect the offending mesh from behind. If a
detached scan fragment, substitute a closed local rock for that placement; if unsupported,
seat its footprint in the bank or extend the stack below water. Keep the opening, not a
wall to hide it. Recapture Coast, a reverse view 20 m ahead and `feat_coast_rails_grade`.
Pass #2 with the horizon visible, terminals unobstructed and no change to road height.
Leave the missing crushed-stone turnout apron for a separate placement pass.

### 3 · Frostholm bend — remove summer growth, not winter detail (2–3 h)

Identify the two right-hand clumps near (1450, 670) and (1680, 730) in Frostholm by mesh
and owner. Compare normalized Snow/Grass weights from #3 with imported layers and the
active grass output. Non-Snow rows already cut out at 0.32 Snow. Check stale data,
a Snow-row mesh or independent feature scatter before adding another mask. Correct only
the failing source. Recapture Frostholm, a low reverse view at those bushes and Vael as
the green control. Require #3 after settling and continuous arrival; reject a global
density reduction. Snow relief and boulder support are different jobs.

### 4 · Vael and Moor — mend one shared path edge (3–4 h)

At the near right edge of each view compare mesh half-width, bank skirt and Road debug
clearance. In #4's files distinguish exposed ground from the mesh by isolating bank shade
at fixed light. If it's the skirt, carry loose gravel relief through the rim and break up
the bank transition; if the fold is too wide, align only path clearance to the measured
edge. Keep the opaque Nanite path and worn centre. Don't restore full RVT ground blend:
it previously made a green halo. Recapture Vael and Moor plus a grazing view 10 m on
each. Pass #4 on both sides through the bend; keep the Moor straw-coloured, not lawn.

### 5 · Avenue — prove one occupied block before adding shops (3–4 h)

Compare Avenue with a same-position level sightline at 1.7 m and a second along-street
view 30 m forward. The existing target is 20 m above ground. Check planned footprints
against loaded buildings before calling the block empty. In #5's files fix **one**
confirmed cause of missing enclosure: restore missing instances, or, if the camera samples
an open end, add a named mid-block witness beside the original. Check car bounds from
above against the 1.85 m offset and local +Y assumption; distinguish perspective from bad
yaw. Trace the rectangle to a slab overlap or material before assigning a fix. Recapture
all three and `feat_street_saddle`. Accept the slice when the original remains available
and the witness shows a doorway, curb and crossing together. Document any remaining
car or slab defects against #5; a better camera alone cannot sign off the street.

## Handoff

This updates the priorities in `astra-review.md`, not the release checklist. Preserve the
606's planted enclosure and Harbor's water view (`city.md`, `harbor_rebuild.md`). Keep
G7's first encounter next after the bounded fixes; the stills establish emptiness in frame,
not a runtime animation test. Judge it in game at 0/2/5 seconds and on return, not by
adding static people to editor shots. Keep crash and cable checks independent of art sign-off.
