# Veloverse: the world plan

The plan of record for the hub world, `/Game/World/L_World`. Keep this current: what exists,
what's wrong and what's next. Put the history in the storybook, not here.

## The world

Harbour Isle sits in the middle as **The Coast**: a metropolitan waterfront modeled on Chicago's
Lakefront Trail and the 606 (mowed Lincoln Park lawns, concrete seawall revetment, benches, trash
cans, bollards, marina quay, Lake Shore Drive boulevard, and a Chicago-inspired skyline), which
transitions out of town into **Big Sur** coastal riding (Highway 1 cliffs, steel guardrails, sea
stacks, and scenic turnouts). Four islands hang off Harbour Isle, each on two bridges:

| Island | Biome |
| --- | --- |
| Greenwood | broadleaf & pine forest stands, glades, birch, litter & deadfall |
| Vael | alpine mountain: spruce, scree, snowline, roadside ruin tower |
| The Moor | upland heath, heather cushions, tors, canyon walls, wind farm |
| Red Sands | desert dunes, red sandstone mesas, dry mud pans, stone arch |

`ROUTES` in `make_chain.py` lists the rides. Any set of islands makes a loop with no road ridden
twice. `climb_world.py` writes the first route as `DA_RideTrack` and the rest as
`DA_Route_<key>`. [.ai/engine-notes.md](engine-notes.md#building-the-world) has the pipeline.

## Current state (v148)

- **G1–G5 main passes complete:** dense blade/clump verges up to the tarmac, forest stands with
  glades and deadfall, `sky_lum=0.5` + `clouds=0.25` moody daylight (0.00% clip across open views),
  auto-headlight + climb head-lift in `RidePawn`, closed coastal cliffs, canyon cliff faces, and
  softened road embankments.
- **G6 (the Coast rework) in progress:**
  - Harbour Town / Lakefront Trail has plush mowed park lawns (`Dirt` layer, `blade_short` 720 +
    `CANOPY` 0.95 matte roughness), Megascans PBR wood benches, metal trash cans, bollards, and
    concrete shoreline revetment.
  - Big Sur coastal stretches have steel guardrails, closed coastal cliffs, and sea stacks.
- **G8 (`feat_tower`):** ruined stone tower moved onto a prominent knoll 55–260 m from Vael's road.

## Open work (see `plans/roadmap.md` for full order)

1. **Finish G6 (the Coast):**
   - Tone down daytime emissive bands on the Chicago skyline towers (`feat_skyline`) and fix
     backlit white shrubs on Harbour Town's right lawn.
   - Enrich the metropolitan Lakefront Trail / 606 corridor (parkway street trees between the
     trail and Lake Shore Drive, varied urban facades, cleaner waterfront promenade).
   - Expand Big Sur Highway 1 coastal stretches, dramatic cliff overlooks, and turnouts.
2. **G7 (life):** ambient motion and lived-in details (boats, birds, wind/other riders).
3. **Remaining G8 checks:** `feat_hamlet_moor` framing and `ride_01_the coast` sun aim.
4. **Workout mode UI & sound pass:** workout picker, bike computer workout screens, finish
   summary, and Freesound ambience/rolling audio.
