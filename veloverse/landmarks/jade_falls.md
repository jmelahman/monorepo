# Inner Sound · 92 m waterfall

The Vael/Jade fall of `L_World_v2`, modelled 1:1 in metres. It replaces the stretched
`FallsRock`/`FallsWater` there; the live world keeps those ([waterfall.md](waterfall.md)).

- **Site:** lip 139 m, plunge pool 47 m. Every mesh has its origin at the pool, which is the
  surveyed audio anchor (`PlungePoolM` in `DefaultGame.ini`, `WaterfallAudio.h`), and its axes
  along the world's. **Place at the pool, yaw 0, scale 1.** Never scale one axis.
- **Land:** `scripts/v2_1/falls.py` (`headland()`) raises the valley the river comes off and
  carves the pool. It owns the cliff line (`FOOT`) the rock follows, so run it first. Above the
  lip it lifts the river (up to `RISE` 16 m) and the hill round it, so the cliff is cut into the
  valley wall. No ground under a road moves. Change it and both the land and the kit are stale.
- **Rock** (`JadeRock1`–`5`): an amphitheatre of Granite Cliff scans with Tundra Boulder talus,
  Nanite. Level beds and a few broad slabs carry the scans, with dark clefts between them;
  outcrops run out into both hillsides. The nearest rock is 6.5 m from a road's centre line.
  Close up, the scans' 8K texture is stretched too far to hold detail, so the material adds a
  fine grain walked over the granite atlas. `place()` forces the rock's texture mips, because the
  streamer judges them by UV0 alone and would load too few.
- **Light at Medium:** its probes trace Lumen's distance field, where a mesh gets at most 128
  steps a side. A mesh hundreds of metres long fills the air beside it, the probes there count as
  hidden, and the rock turns dark blue. So the rock, the river ribbons and the road pieces stay
  out of the field (`out_of_field()`, `climb_world.roads()`). Keep any other very long mesh near
  the cliff out too. High and up use screen probes and never showed it.
- **Winding:** the game culls back faces and Blender does not, so an inside-out panel looks right
  in Blender and is a hole (and black shade) in the game. `jade_falls.py` refuses one, and
  `jade_review.py` culls as the game does.
- **Water:** `JadeWater` (strands and lace), `JadePool` (pool and the `FEEDER` 44 m of rapid
  above the lip),
  `JadeMist` (spray cards).

## Rebuild

From `veloverse/`, with `GEN` a generated v2_1 folder (`make_v2_1.py`, then `dress_v2_1.py`) and
`KIT` a scratch folder:

```sh
blender -b --factory-startup -P landmarks/jade_scans.py -- "$KIT/scans"
python3 landmarks/jade_maps.py "$KIT"
python3 landmarks/jade_falls.py "$KIT" "$GEN"     # writes the .glb files and jade_stats.json
blender -b --factory-startup -P landmarks/jade_review.py -- "$KIT" "$GEN" "$STILLS" near km
python3 -m pytest -q scripts/test_falls.py
```

Run the `python3` lines under `nix develop -c`. Look at the stills before importing.

## Vertex channels

| Mesh | R | G | B | A | UV |
| --- | --- | --- | --- | --- | --- |
| Rock | wet | moss | light | tone | scan |
| Cascade | thickness | impact white | edge | – | across / 6 m, seconds in the air / 1.5 |
| Pool, river | foam | churn | – | cover | (across, −down) / 9 m; river V = run / 4 m |
| Mist | strength | pattern offset | – | – | card |

The cascade's V is time, so panning at a steady rate makes the water speed up as it falls.

## Into Unreal

`scripts/jade_job.sh` runs inside `vv` as a job, with `JADE_DIR` holding `kit/` and `level/`:

- `import`: `import_jade_falls.py` writes `/Game/World_v2/JadeFalls`. It reads the two scans'
  textures from `/Game/Megascans`. `materials` redoes only the materials.
- `level`: `jade_test_level.py` builds `/Game/World_v2/JadeTest/L_Test_JadeFalls`, a 2.9 km crop
  round the fall, from `python3 scripts/jade_test_level.py crop GEN JADE_DIR/level`. Nothing
  outside `/Game/World_v2/JadeTest` is saved; delete that folder to remove it. The ride sounds
  of `L_World_v2` are not wired to it.
- `stills`, `clip`: Medium quality, clear daylight, 1080p. `JADE_SHOTS` picks stills by name:
  `chase_near`, `chase_approach` and `rider_near` ride; `junction`, `approach`, `wide` and `far`
  are fixed cameras.

In `L_World_v2`, `inner_sound.place()` calls `import_jade_falls.place()` in the dress stage's
features group. It fails when the kit isn't imported, or the pool is over 1 cm from the anchor.
