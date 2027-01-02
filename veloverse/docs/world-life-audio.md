# World-life audio (#1431)

Step 1 is engine-free: [WorldLifeAudio.h](../Veloverse/Source/Veloverse/Public/WorldLifeAudio.h)
and its [unit test](../tests/world_life_audio_test.cpp) define call scheduling, bounded snapshots
and spatial parameters. Step 2 now feeds them from the ride tick into the existing stereo
Ambience mixer. No level edits or sound-field rebuild are needed.

## Runtime status and QA

- Visible flying herring gulls and fixed canopy sites use the gull and wood cuts below.
  No regional WAVs means a procedural fallback in forest only. Moving, visible simulated
  HarbourCars share two rolling slots; parked meshes and stopped traffic have no source.
- Adult Highland cattle and moored hull positions are live, **not their recordings**.
  Add credited mono `cow_1.wav` through `cow_3.wav` (any subset) and/or a seamless mono
  `hull_lap.wav`. The mixer checks for each optional filename in the generated credits
  before loading it. The same numbered slots exist for `goat` and `sheep`, but they need
  actual herds calling `FSnapshot::AddCall` before they can sound. No calf or boat motor.
- Launch a normal ride with `-RideLifeAudioLog`; filter the log for `RIDE life`.
  Compare IDs, world metres, gain and pitch on start and release. Call ID high nibbles
  0–4 mean gull, regional, cow, goat and sheep. Turn Bike down and leave Ambience up;
  muting Ambience should remove every spot. See the listening checklist below.

## What is available

The chosen cow, goat, sheep and hull recordings, and those for sounds no code plays yet, are
listed in [audio/world-sounds.md](audio/world-sounds.md) and cut by
`scripts/world_sounds.py`.

The worktree has only `Content/Audio/CREDITS.txt`, but the prepared WAVs below are present
in the shared cache's `Veloverse/Content/Audio` (`bash scripts/cache_dir.sh` locates the host
cache). The raw Freesound library is under that cache's `fab/audio` on the host and
`/workspace/ue/fab/audio` in the Unreal environment. Use `OC_FAB_AUDIO` and `OC_AUDIO_OUT`
to point [prepare_audio.py](../scripts/prepare_audio.py) at the appropriate directories.
Keep recordings out of git.

| Available prepared source | Use in Step 2 |
| --- | --- |
| `bird_wood_{1..6}.wav` (klankbeeld, Freesound 593690, CC BY 4.0) | Six mono cuts of a woodland recording. Reuse as regional bird calls; begin with the current woodland/sparse habitat rules, not a universal chorus. |
| `bird_gull_1.wav` (Lydmakeren, 510917, CC0) and `bird_gull_2.wav` (genghisattenborough, 744592, CC0) | Two mono cuts for flying gulls. Audition the roof pass before using it close up; don't add a second baked fly-by effect. |
| `bed_harbour_lake.wav` (Ambient-X, 743342, CC BY 4.0) | Existing gentle lapping loop, keep as the broad water bed. No new recording is required for general harbour lap; a dry, close hull/piling lap would be a new spot layer. |
| `bed_coast_surf.wav`, `bed_forest.wav`, `bed_moor.wav`, `bed_desert.wav`, `bed_bridge.wav`, `bed_rain.wav` | Existing environmental beds; don't substitute them for individual calls or play them per entity. |
| `tire_{asphalt,gravel}.wav`, `bike_*.wav` | Bicycle layers, not car audio. Leave them on the bike bus. Menu music and ride cues are also separate. |

The shared cache now has `car_roll.wav` (1.1 s, mono 44.1 kHz PCM16). Rebuild only it with:

```sh
cache=$(bash scripts/cache_dir.sh)
OC_FAB_AUDIO="$cache/fab/audio" OC_AUDIO_OUT="$cache/Veloverse/Content/Audio" \
  nix develop -c python3 scripts/prepare_audio.py --only car_roll.wav
```

[Nox_Sound 522222](https://freesound.org/people/Nox_Sound/sounds/522222/) is CC0 1.0.
Use 4.9–6.3 s of the approaching Peugeot, before the crossing, high-pass at 65 Hz,
remove the level ramp and crossfade 300 ms. Only the mixer applies relative radial
Doppler. [Soundholder 425868](https://freesound.org/people/Soundholder/sounds/425868/)
is CC BY 3.0 but fast and accelerating. Skip 237337 and 465397: no verified license.
No further car recording is required for this pass.

**User-side Freesound searches** (suggested queries, not candidate links): filter to CC0
or CC BY; audition recordings without speech, music, or competing activity. Supply the
original and its title, author, source link and license for each chosen sound.

| Need | Search and listen for |
| --- | --- |
| Cow calls | `highland cow single low moo pasture` — two or three isolated adults, natural level, little wind. |
| Goat calls | `domestic goat single bleat field` — short calls without crowd or barn reverb. |
| Sheep calls | `hill sheep single ewe bleat moor` — separated calls, no flock chorus or bells. |
| Car pass-by / rolling source | `slow residential car passby mono` / `steady car engine tyre roll exterior` — ordinary 25–45 km/h city traffic, no horn or acceleration stunt. Search if the raw candidates don't yield a clean take. |
| Boat motor | `small boat outboard low rpm steady exterior` — loopable low throttle, no shouting, gulls or music. Only needed once an actual powered/underway boat exists. |
| Near-boat harbour life | `water lapping against wooden hull marina`, `mooring rope creak quiet` — close detail to sit below the existing water bed. |

Prepare selected mono sources as 44.1 kHz 16-bit PCM with short fades or clean loop seams.
Use source-appropriate filtering (the high-pass default in `write_mono_oneshot` is for birds,
not engines or low moos). Load only prepared, credited files. Update
`scripts/audio_credits.py`, regenerated `Content/Audio/CREDITS.txt`, and
[Private/SoundCredits.h](../Veloverse/Source/Veloverse/Private/SoundCredits.h) together;
`scripts/test_audio_credits.py` checks parity.

## Runtime contracts (Step 2)

1. **Publish positions after the world-life tick.** In `ARidePawn`, keep the
   `Audio->Update(Dt, AState)` after `URideWorldLife::Tick`, with a bounded, value-only
   world-life snapshot in the state. The game thread gathers and range-filters sources;
   the audio callback must not touch actors, components, traces or simulation containers.
   Pass positions in world metres to the helper (camera listener XYZ and normalized
   horizontal right vector; the existing audio state and many entity transforms use cm).
   Derive listener velocity from actual rider movement in m/s, not orbiting chase camera
   motion; clear the velocity on jumps, camera resets, or route changes. Keep the separate
   bike ground speed for livestock gating. Publish under the existing `Feed->Lock()` in
   `URideAudio::Update`; reset or fade/cancel voices on route/world changes, pause and
   ride stop, and don't let a stale snapshot trigger a call in the menu.
2. **Gulls and regional birds.** Export the current `BodyCenter` after
   `URideWorldLife::UpdateGullTransform` for visible, placed `FBird::GullComp` gulls
   in the gull zone (not the debug probe, orbit centre, or target altitude).
   Key by gull index plus placement generation, so active sounds don't jump to a
   recycled orbit. No gull velocity is needed for a call; follow its actual updated
   position. Not every regional call has a visual bird. Use fixed world cells (e.g.
   60 m across) near canopy, seeded by cell ID; cache a game-thread ground height for
   each eligible cell and place the emitter a few metres above it. Use the sound field
   for canopy eligibility and bias toward denser trees; never retarget an existing call
   based on the listener's heading. Preserve the existing `RideBirds.h` wood/town
   adjustment and `AState.BirdLevel`/`WoodsBirdLevel` daypart/region rules, rain
   suppression, and lower call rates in sparse or snowy habitats. Preserve coastal
   exposure, weather and daypart gates for gulls, but don't use sea level as a proxy
   for a visible gull's height relative to the listener.
3. **Livestock.** Add a read-only snapshot collector on `URideCattle`, forwarded by
   `URideWorldLife`. Iterate placed, shown `FRideCattleGroup`s with live components,
   and use each `FRideCow::At` after `TickCow` (optionally offset toward the head).
   Key by site and a stable member/spawn ID, not the mutable group index or `Spot`;
   `At` is the walking position and is updated in cm. Start with adult cows only:
   calf calls need their own takes. Sheep mesh source exists in `wildlife/`, but there
   is no runtime sheep herd or goat herd in this checkout. Add those providers to the
   same snapshot contract when they exist; do not emit bleats from cattle sites,
   generated markers or arbitrary biome positions. The scheduler requires a quiet
   approach: audible range at no more than 9 m/s ground speed for 3–7 seconds before
   the first call can start. The animal need not be moving.
4. **Cars.** In `URideWorldLife::TickTraffic`, collect each visible pooled car after
   `TrafficSim.Tick`/pose assignment. Identity is `Traffic::FCar::Id`, not the
   pooled `FCarSlot` or an instanced mesh ID. `TrafficSim.PoseOf(C)` gives world
   metres, yaw and grade pitch in the actual travel direction; multiply that direction's
   unit vector by `C.EffectiveSpeedMps`, not `BaseSpeedMps` or the rotated mesh's
   forward vector. For `RoadOffsetM`, project listener XY onto the car's
   `GetAvenues()[C.AvenueIdx].Corridor` with `Project` (65 m search radius), then measure XY to the
   corresponding lane point (`PointAt` with the lane offset used by `PoseOf`).
   Cache projections per nearby avenue per tick; reject missing projections outside the
   audible radius. Parked `HarbourCars` ISMs are placement inputs, not simulated cars:
   never enumerate them as sound sources. Yielding cars with zero effective speed are
   also silent. On the mixer side keep at most two keyed rolling loops (strongest gain,
   prefer incumbents at near ties), crossfade selection changes, slew gain/pitch, and
   do not retrigger pass-by recordings every tick. `CarPassBy` supplies gain, pan and
   bounded relative radial Doppler; don't also apply Unreal Doppler. No file means no loop.
5. **Harbour life.** `FBoatGroup` tracks active streaming components and their world
   `BaseTransforms`; the tick produces the current world `Xf` via heave/roll/pitch.
   These boats are moored, with no horizontal travel speed or motor-running state.
   Export nearby active hull positions keyed by component generation and instance index
   for quiet rigging or hull-lap details; fade on streaming removal and do not treat
   bobbing as motor speed. Keep the existing `bed_harbour_lake.wav` layer and add only
   a near-boat spot layer once a source is chosen. A future motor loop needs a live boat
   position plus explicit motor state/speed; no motor loop on today's moored boats.
6. **Reuse the procedural mixer.** `scripts/make_sound_field.py` builds a 2D grid from
   height/canopy; its six bytes per texel give water distance/direction and forest
   proximity/direction, not coordinates for specific entities. Keep the current
   `sound_field.bin` schema and bed pan, proximity, altitude and air absorption in
   `RideAudio.cpp`. `RideSounds.h` stays focused on bike, spindown and cue logic.
   In `URideAudio::SynthesizeChunk`, replace (don't layer over) the legacy synthetic
   position scheduling in `TrySpawnSpatialBirds`. Let the mixer own one
   `FCallScheduler` and an `FCallEmitter` per source ID. Use rendered seconds as the
   monotonic clock. Poll tracked but ineligible/culled sources with zero activity to
   break quiet approach without dropping cooldowns; prune stale, inactive IDs after
   their longest gap plus a margin. Filter out missing clip families and keep the
   existing forest-only procedural fallback when no regional WAVs load. Order eligible
   candidates by gain, tie-break by stable ID. Pick a loaded clip with no immediate repeat
   when possible. Map each successful `TryStart` to its indicated slot in the existing
   three-voice mono mixer. Call `Finish` once on clip end or after an early fade-out,
   never while the slot is still audible. Update live gain/pan with `SpatializeCall` at
   each chunk, smoothing targets; use its gain *instead of* the old distance attenuation.
   Keep equal-power panning, the short envelope and air-absorption filter. Leave
   already-started animal calls alone when the rider merely speeds up. Mix calls, car
   loops and any hull layer into the existing Ambience/Master path, not Bike or Music.

For Step 2 QA, log started/released voice IDs, source and listener positions, gain and
pitch. Listen to a low crossing gull vs. a high one, regional birds across a woodland
boundary at dawn vs. night/rain, slow vs. fast pasture approaches, and moving vs. parked
cars from both the avenue and the elevated trail. Check a quiet moored harbour, streaming
removal, pause/menu/route reset, and missing WAVs; confirm no duplicate calls or gain from
stale entities. No editor or packaging work is required for Step 1.
