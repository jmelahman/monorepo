# Astra visual review — L_World, 18 Dec 2026

**Start with the surfaces that pass under the rider, and put people on the Lakefront.**
The world can already make a good landscape photograph. It does not consistently meet the
modded-Skyrim minimum at handlebar height. On the best coast bend the verge has depth, the
trees cast convincing shadows and the sea opens up on cue. Move to the turnout and the
illusion breaks at the nearest three metres. In town the scale of the buildings says
downtown Chicago; the space between them says closed film set. A higher skyline, more
random scatter or a more dramatic grade won't reconcile those signals.

## Evidence and limits

Read-only review of the hub generators, material graphs and ride code at `3ecf94f0`, the
main checkout's director brief, Done notes, roadmap (7 Dec), gap review (23 Nov), engine
notes and existing frames. No new renders or timing measurements. Use Frostholm, not the
obsolete Red Sands entry in the v148 world plan. Evidence below is **not** one build:

- **Big Sur, 18 Dec.** In the `verify-continuous-coastal-guardrails-*` worktree,
  `veloverse/out/stills/before_after/feat_coast_rails_gap_before_after.png` and the
  corresponding drop pair document jobs 11→15. The continuity ticket reports 143→26
  runs and 48→0 short runs. Keep that fix. In the separate `polish-coastal-guardrails-*`
  worktree's `veloverse/out/stills/after_polish/`, compare `feat_coast_rails_turnout.png`
  with the verification job's turnout: at native size the left beam goes from pale with
  legible bolts and flutes to nearly black. The open brown apron has isolated tufts.
  `feat_pch_coast.png` shows a row of similarly lit ochre outcrops; the grade view has
  a conspicuous change from thick grass to bare bank. Treat polish as a candidate, not master.
- **Harbor.** Main checkout `plans/img105/feat_city_avenue_v239.jpg`: repeated dark bays,
  a broad unbroken foreground of pavement, cars at the edges, no obvious destination on
  foot. `img103/feat_street_saddle_ba.jpg`: successive blank end walls and identical lawn
  cuts. In contrast `img105/feat_606_deck_v241.jpg` has convincing planted edges, dappled
  light and glimpses over the roofs. Preserve that enclosure. `img103/ride_00_harbor_v235.jpg`
  and `docs/img/lakefront-1600.jpg` both offer a long, conspicuously empty promenade.
- **Interior.** In `plans/img105/ride_04_frostholm_v243.jpg` the frosted shrubs and ridge
  silhouettes sell winter; the lower left is almost featureless white terminating in a
  ruler-straight brown seam. In the same folder `ride_03_vael_ba.jpg` and
  `ride_05_the_moor_ba.jpg` show better path texture and heath variation in v243; the
  latter is a much stronger place than v222. Don't turn it back into green pasture.
  `docs/img/greenwood-960.jpg` has a pale opening and bright, fairly uniform verge;
  `docs/img/mood-forest.jpg` loses detail under the right canopy. These are different
  compositions, **not** an exposure A/B. Web images are scouting evidence, not proof of
  today's streaming, clipping, animation or asset failures. The original style-reference
  directory wasn't available here; use those crops at sign-off.

## Ranked work and proposed ticket titles

Each bold heading is a ticket title. Rank weighs time on screen, severity at cycling
distance and confidence against effort. Estimates are person-days for a first shippable
stretch including QA, excluding asset acquisition and queue waits. Risk is regression
risk. Start the first life slice alongside the first environment slice; share one render
queue. Python files below are in `scripts/`, C++ in `Veloverse/Source/Veloverse/Private/`.
All numbers proposed below are trial points, not measured wins.

### 1. Restore readable galvanized steel without reopening the rail gaps
**0.5–1 day · low.** Finish the existing polish ticket, not a new planner. The near-black
horizontal stripe dominates every bend. In the candidate's `climb_world.py::_feature_guardrail`
the normal is loaded but the graph passes `None`. Inspect base colour, world normals and
roughness on both mirrored sides first; check texture bindings and face orientation before
changing tint. Compare connected scan normal versus flat, then roughness near 0.45 vs 0.65
at fixed light. Don't lift global exposure. **Pass:** bolt heads, ridges and a soft grey
highlight survive on both sun and shade sides in turnout, drop, gap and PCH crops; end post
behind beam, no rock intersections, `qa_guardrails.py` still reports zero orphan runs.

### 2. Make the verge follow the surface actually ridden
**2–4 days · medium.** Bare strips, plants in concrete and pinched gravel all read as a
misplaced road. Compare `make_world_level.py`'s `road_distance`, `fine_distance` and
`town_distance` against mesh edges and imported texture hashes. Reimport stale maps on an
empty level first. Use `oc_climb.py`'s Road debug and `_road_fold` to distinguish bad UVs
from unloaded grass. For true paint errors separate park lawn from cut soil in
`paint_and_trees` and `biomes.py`; keep per-instance clearance for blades vs overhanging
ferns. **Pass:** matched low side crops at Greenwood start and 15 km, Harbor promenade,
Vael path and Moor km 0/5, fresh start **and** continuous arrival. No shoots in concrete,
no continuous bald green band, both gravel shoulders readable. Reject a fix that only
works after teleporting or multiplies grass everywhere.

### 3. Match daylight between the look rig and the riding camera
**1–2 days · medium.** A bright clearing and a black tree tunnel need one believable
adaptation range. Reproduce the coast job's effective `ev=-2.2`, `exposure=-0.15`,
`sun=2`, `clouds=0.6`, fog `0.008 0.02` in `oc_climb.py` as a control, not a universal
preset. Match sun direction, sky and weather in `RidePawn.cpp` before comparing. At locked
EV try pitch −35° vs −50°, then sky fill ±20% separately. Inspect Lumen indirect light,
VSM contact and base colour before grading; keep the dynamic day cycle. **Pass:** same
Greenwood opening, 606 deck, PCH drop and Frostholm bend in editor and HUD-off game.
Compare shadow and highlight histograms by region, excluding sky; retain bark, snow
relief and cloud layers without bleaching the road or crushing the rail.

### 4. Give the Lakefront walkers and cyclists somewhere to go
**4–7 days · medium-high.** Highest-value life change: human scale on the first straight.
Export two short pedestrian routes and a cycle line from `make_features.py::lakefront_park`
and the 606 geometry, with bench, overlook and ramp destinations. In `RideWorldLife.cpp`
pool a pair walking together, a stationary observer and one passing cyclist. Match skeletal
stride to speed, reuse rider cadence where possible, reserve the player line and hide
turnarounds behind the ramp. Decouple life updates from `RidePawn.cpp`'s audio guard.
**Pass:** Harbor start and `feat_606_deck` equivalents at 0/2/5 s, then reverse approach:
planted feet, wheel contact, distinct silhouettes, no cloned gait, pop-in or forced dodge.
Don't scale to crowds before one encounter holds up close.

### 5. Make one gust travel through grass, heath and crowns
**2–3 days · medium.** Merge with the shared-wind workstream. `RideWorldLife::Tick` varies
a WindDirectionalSource; `oc_climb.py` drives blades separately with Time and a fixed
(0.8, 0.6) direction. Feed a common world-space direction, phase and gust envelope through
a Material Parameter Collection to blade, heath and static Nanite tree WPO. Keep the
existing 5 cm blade tip as control, anchor roots, delay crowns and vary response by height.
Preserve the road fold and tree sway cutoff; avoid VSM page churn. **Pass:** fixed Moor
and Greenwood triplets at 0/0.5/1 s show a travelling crest, not synchronized rocking;
trunks and road edges stay still. Compare a calm control and inspect the cutoff in motion.

### 6. Break the Big Sur rock wall and connect it to the water
**3–5 days · medium.** In `make_features.py::pch_coast`, `sea_faces` and `sea_stacks`,
compose one projecting headland, a recessed cove and a low talus fan instead of equal
crests. Cluster closed `huge_nordic_coastal_cliff` and smaller local fragments by bedding
angle; bury bases using `Ground.surface`. Keep rail clearance. In `climb_world.py::sea_material`
inspect existing `shore_dist.png` R distance/G depth against the **mesh** toe. Add a local
contact mask where offshore rocks aren't represented, wet rock bases and break foam on
exposed faces only. **Pass:** PCH, turnout and `sea_cliffs` from both approaches plus
water-level crop at two wave phases. Open sea between groups, no floating feet, white
outline around the harbor or Low/Medium reflection glitter.

### 7. Turn the avenue's nearest block into occupied storefronts
**3–5 days · medium.** Start below the second floor, not on roofs. In `city.py` and
`make_features.py::city/main_street` reserve frontage modules for a recessed entrance,
café corner, service alley and through-lobby. Line doors up with walks; interrupt repeated
side walls with setbacks and trees in pits. In `climb_world.py::_feature_shop_glass` test
shallow interior cards behind selectively reflective glass, not uniform emissive panes.
Use existing tiled geometry and instanced props. **Pass:** `feat_city_avenue`,
`feat_street_walk` and `feat_street_saddle` at noon/dusk and 30 m apart: three identifiable
destinations, no adjacent duplicate bays, floating thresholds or glowing daytime windows.

### 8. Put sparse moving traffic behind the parked row
**3–5 days · medium-high.** Keep the existing parked multipart cars in `make_features.py`;
export a separate one-way avenue lane with curb, crosswalk and junction exclusions from
`_city_streets`. In `RideWorldLife.cpp` start with two pooled vehicles on a background
block, stagger headways, rotate wheels by travel and stop before a marked crossing.
No general traffic AI or cars on the 606. **Pass:** `feat_city_avenue` and a side view from
the trail at 0/2/6 s show moving shadows and correct scale relative to parked cars; no
wheel slide, stacked stops, rider conflicts or visible spawn at either end.

### 9. Seat Frostholm rocks and build a ploughed snow edge
**2–4 days · medium.** Check reported floaters from below before replacing any scans.
In `make_features.py` sample footprint corners against triangulated `Ground.surface`,
sink or reject unsupported rocks. Use the road offset in `make_world_level.py` and
`climb_world.py` to drive broken low plough berms, a narrow dirty melt band and
wind-scoured snow normals; use local geometry for relief below the 7 m grid. Keep a clean
riding lane. **Pass:** `ride_04_frostholm` and low reverse views along FROST_VAL→FROST_BAY
in side light and overcast: contact under every near boulder, readable drifts without
a continuous white curb, sparkling normals or grey snow everywhere.

### 10. Give Greenwood a deep interior and Vael a thinning treeline
**3–4 days · medium.** In `make_world_level.py::trees_band/paint_litter` make irregular
dark conifer groups behind Greenwood broadleaf edges, with occasional glades. Couple
painted litter to crown cover; place fern pockets, fallen limbs and exposed roots via
`biomes.py` and `make_features.py::tree_feet`. Thin spruce in groups toward Vael scree,
not a hard elevation line. Keep static Nanite bakes; don't feed sampled textures to
LandscapeGrassOutput. **Pass:** Greenwood entrance, km 15 and `ride_03_vael` side crops
show foreground litter, overlapping trunks and distant daylight; no lawn under every
tree, buried path, repeated log angle or blocked peak.

### 11. Keep harbor boats alive through World Partition streaming
**1–2 days · medium.** Test before rewriting: `RideWorldLife::Init` discovers boat ISMs
once. Compare its boat count on a harbor start versus arrival from Greenwood. If late
cells are missed, register/unregister groups on level changes as in `RideGameMode.cpp`,
cache rest transforms once and verify movable components. Keep moored hulls restrained;
vary roll by shelter, not a wake on every boat. **Pass:** `feat_harbour` and quay-height
game frames at 0/1/3 s on both routes and after re-entry: same occupied slips, waterline
moves slightly against pier posts, no drift, doubled amplitude or hull through dock.
If counts and motion already match, close after the test.

### 12. Anchor gulls to headlands and sheep to Moor pasture
**2–4 days · low-medium.** Fold birds into the existing bird workstream. The current
`RideWorldLife.cpp` starts 16 procedural birds, recentres distant orbits and derives height
from the rider. Use `make_features.py` habitat anchors: harbor breakwater gulls with
bank/glide transitions, rare forest silhouettes, quiet snow. Verify a vertex-colour
material rather than relying on the default surface. Separately seed one small, uneven
Moor flock behind a wall, aligned to slope, with asynchronous grazing idles. **Pass:**
harbor, Moor turbine approach and Frostholm at 0/3/8 s; circling stays over water as the
rider climbs, no birds through rock, no hovering hooves or synchronized head lifts.

### 13. Ground the Lakefront lamp pools and break up wet paving
**2–3 days · medium.** Compare `climb_world.py::_lamps` and `RidePawn.cpp::UpdateLampLights`
against transformed fixture heads, not pole origins. Derive light aim and pool position
from the same placement record. In `_wet_road` and `trail_material` vary wet roughness
across slab joints, worn wheel lines and sheltered strips. **Pass:** matched dry/rain
dusk frames down and across the Lakefront: each pool belongs to a fixture, lamp
reflections break at joints, yellow dashes remain visible, no mirror sheet or headlight
regression. Check both Lumen and fallback reflections.

### 14. Clear the bridge sightline and test bend anticipation
**1–3 days · medium.** First sweep camera and rider envelopes against stay segments in
`make_features.py::bridges`; fix an offending anchor, not the camera, if geometry crosses
the lane. Then A/B `RidePawn.cpp`'s 600 cm look-ahead against a speed-blended 6–10 m target
on the PCH descent. Keep current climb lift, stable horizon and no added sway or FOV kick.
**Pass:** first-person and chase strips every 2 m through the last stay and a fast curve:
no cable sweep through the eye, apex visible before steering, no horizon snap. Reject the
camera change if a real-time replay feels like steering lag.

## Quick wins and roadmap decisions

- **First session:** compare the existing rail crops and material buffers (#1), audit the
  two road-map imports and settled counts (#2), log boat counts on two approaches (#11).
  Capture the unchanged light control (#3) before judging any tint. These tests can close
  false leads without a world rebuild.
- Replace “reshoot all v244” as a prerequisite with a current sentinel set: turnout,
  Harbor start, avenue, Greenwood opening, Vael path, Moor and Frostholm. Expand only the
  affected route after a win. Keep stability and bridge safety as gates; a confirmed
  cable intersection jumps the queue independently of the optional camera trial.
- Keep G1/G2 first; move G7 alongside them and G4 ahead of new asset colour work. G7's
  “nothing moves” is obsolete, but presence in code isn't evidence of a convincing ride.
  Do one populated block before citywide façade generation. Keep the road graph, closed
  rock set, progressive grass fade and existing sea shader. Don't restart G5 as global
  erosion, replace numpy with PCG wholesale, or rebuild the rail planner.
- Remove the duplicate dusk headlight task unless a matched case reproduces it after
  `950934bf`. Keep wet-road and fixture alignment separate. Distribution, Windows and
  feature decisions stay in their own lane; don't spend visual review slots on them.

## Faster iteration and performance checks

1. Promote the five temporary coast views from the polish worktree's
   `out/qa/add_coast_views.py` into versioned camera data beside `feat_pch_coast`.
   Have `oc.py` and `ride_test.sh` record level, build and generator hashes, route metres,
   camera transform/FOV, effective post values, quality, resolution, weather, clock, seed,
   map hashes and settled count beside each frame. Flag mismatched pairs in `step_stack.py`.
   Keep one throwaway warm-up and identical shot order. Use full-resolution near, middle
   and skyline crops beside the previous frame and real reference, not a contact sheet vote.
2. Add cheap offline gates beside `qa_guardrails.py`: triangle support at rock feet,
   swept cable clearance, road-mask cross-sections, parked/animated lane overlap. Reuse
   cached inputs; no generator runs as tests. Trial material instances with `look` before
   baking. Use feature-only dress for placements, not landscape edits. Split build/save
   from restart/capture with separate timeouts: job 12 saved successfully before its
   wrapper expired; job 15 recovered the stills. Don't pay for that build twice.
3. For life, capture **game** frames at fixed simulation times plus a short moving replay;
   editor stills cannot prove animation, pacing or streaming. Include continuous arrivals,
   reverse passes and a cold start. Keep one Unreal job at a time, bounded shot batches,
   and both visual reviewers' notes with the crop stack. A crash invalidates the run.
4. **Measure, don't cap art.** Keep a full-quality master. Use `pkg_bench.sh` and
   `bench_summary.py` on the next authorized build, identical local hardware and resolution,
   three passes at Greenwood 15 km, downtown with life, and reflective PCH. Record CPU/GPU
   frame time, p95/p99, worst hitch, free RAM/GTT and streaming counts. Investigate a
   repeatable >2 ms GPU or >10% p95 increase against the paired control; these are review
   triggers, not density limits. The roadmap's 44.8 ms High Greenwood result is historical,
   not a current budget. For eventual 60 fps (16.7 ms), inspect VSM invalidation, WPO,
   Lumen reflections and actor ticks separately before trying HLODs or TSR. Recheck the
   same moving crops for ghosting and pop; never disable the road fold for speed.

## Fab needs, in priority order — only if missing from inventory

1. Everyday waterfront pedestrians, varied clothing, compatible walk/idle/sit cycles.
2. Chicago-scale storefront bays, recessed doors, awnings and shallow shop interiors.
3. Unbranded sedans, vans and compact SUVs with separate wheels and working light masks.
4. Closed Pacific coastal talus and fractured, weathered rock families with wet/dry scans.
5. Grazing sheep with head-down, head-up and step loops; gliding and banking gulls.
6. Ploughed snowbank modules and dirty granular snow edge scans.
