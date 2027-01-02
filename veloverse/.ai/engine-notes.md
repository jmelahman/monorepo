# Veloverse: engine notes

How things work and the tips that save time. `AGENTS.md` has the goal and the rules, and wins
where the two differ. The old plans are in `.ai/archive/`, for history only.

## Building the world

**Inner Sound (#1492)** is separate. Run `nix develop -c python3 scripts/make_v2_1.py`
then `nix develop -c python3 scripts/dress_v2_1.py` before importing. The editor's
`biome` is a material preset (`world`, not the export name `v2_1`); an unknown name
fails in `oc_climb._biome` even if the level/source dry run passes. Use only
`OC_SRC=/workspace/ue/world_gen/v2_1 OC_LEVEL=/Game/World_v2/L_World_v2` with
`oc.py build-level --stage ground`, then `--stage dress --no-stills`. No material
rebuild or hub sound-field generation. The dress stage uses the fitted ride and
approach files, not continuous asphalt across the two FBX decks. If the survey
moves, update the InnerSound portal and pool metres in DefaultGame.ini too.
Use `scripts/inner_stills.sh coast` and `upland` inside vv for resumable proof.

The generators are numpy scripts in `scripts/`. Run them with
`uv run -q --no-project --with numpy --with scipy --with pillow --with shapely python -I`, only while the editor
isn't importing, and never as a "check".

1. `make_chain.py` → `/workspace/ue/world_gen/hub`: the islands, their heights and the roads (`GRAPH_ROUTES` lists the rides).
2. `make_world_level.py` → `/workspace/ue/world_gen/ride_hub`: the 4065² landscape at 7 m (origin at minus half its size), layer weights, trees, road pieces, `road_dist.png`, and `info.json` with the routes and still views (`ride_NN_<island>`, `feat_*`, `above`).
3. `make_features.py` → `ride_hub/features.json`: rocks, cliffs and wind turbines.

The editor side is `scripts/oc.py`, run from `/workspace/ue` inside a queue step. Each command blocks until its job ends; don't poll it. Its last line is DONE, FAILED, CRASHED, TIMEOUT or NO EDITOR. `build-level`, `patch-ground` and `rebuild-ground` default to `/Game/World/L_World` (via `oc_map.resolve_level`), derive `OC_SRC` from `OC_LEVEL` when unset, and refuse a mismatched `OC_LEVEL`/`OC_SRC` pair before starting any job or Unreal (naming both). They also keep `Content/Audio/sound_field.bin` current whenever `L_World`'s ground, coast or trees change — regenerating it from the same `OC_SRC` when its input content hashes differ, or failing with one plain message and the exact fix command (`--dry-run` on `build-level`/`rebuild-ground`, or `OC_DRY_RUN=1` on all three, checks the pair and prints the regeneration step without starting Unreal). Set `OC_SRC`/`OC_LEVEL` explicitly for other ops or non-default levels:

```sh
export OC_SRC=/workspace/ue/world_gen/ride_hub OC_LEVEL=/Game/World/L_World
# Stills go to the shared scratch root keyed by ticket; OC_STILLS=<dir> still overrides.
set -o pipefail; cd /workspace/ue
scripts/oc.py restart && scripts/oc.py rebuild-ground --rebuild-grass --no-stills --timeout 900 \
  && scripts/oc.py restart && scripts/oc.py build-level --timeout 10800
```

| Command | What it does | Time |
| --- | --- | --- |
| `look ... --shots a,b` | Sets material and post parameters without a rebuild, then takes stills. Use it to try values. | seconds per still |
| `rebuild-ground [--rebuild-grass] [--dry-run]` | Ground material, plus grass types and blade/plant/prop materials; refreshes `sound_field.bin` for `L_World` | ~1 min, ~10 with grass; ~23 after a plant-master change |
| `build-level [--dry-run]` | Whole level from `OC_SRC`, ending with a still per view; refreshes `sound_field.bin` for `L_World` ground/coast/trees | ~30 min |
| `patch-ground [--dry-run]` | Patch differing landscape components from `OC_SRC`; refreshes `sound_field.bin` for `L_World` (skipped on `--dry-run`) | minutes |
| `probe <scratch>/<ticket>/qa/X.py` | Read-only script inside the editor; echoes `notes`, `log()`, `print()` and probe `LogPython` lines into the job log | seconds |
| `scratch-prune` | Prune old/over-cap scratch files (also runs before render commands) | seconds |
| `route-regions [KEY]` | Real snapped region boundaries in m per route (no Unreal) | seconds |
| `fps`, `stills`, `static-trees`, `ride-track`, `road-look`, `restart`, `status`, `log`, `wait JOB` | See `oc.py -h` and below | |

A script that calls `oc_climb.Ground().build()` itself must first import the road maps (`_map_texture`: `ROAD_DIST`, `ROAD_FINE`, `ROAD_TOWN`, `LOG_DIST`), one a tick, as `op_rebuild_ground` does: imported during the build they assert in `VulkanBindlessDescriptorManager.cpp:1269`, after the old material is already deleted (restore it from a backup).

- **Road gaps:** `make_world_level.py` fails if a route has a stretch with no road mesh (`road_cover.py [ride folder]` checks a built one). Only a dirt path over sand ashore is left to the ground; bridges and decks always get a piece.
- **Ground under roads:** `make_world_level.py` also fails if the ground is over 2 m below a road
  away from decks, bridges and the sea (`road_ground.py [ride folder]` checks a built one).
  `clear_points` lowers a cell's corners no more than `CLEAR_DIG` under the road; lowering all four
  alike dug open trenches beside roads that run close to each other (27 Dec).
- **Region boundaries:** `info.json`'s `stretches` are before junction snapping; run `scripts/oc.py route-regions` for the real in-game metres (shared with `climb_world.py`).
- `oc_server.py` reloads `oc_climb.py` afresh on every job (`load_ops()`), so edits there need no restart.
- `build-level` drops fog and post settings, so re-run `look` after it.
- **Small ground change:** `patch-ground --dry-run` logs how many samples and components of the
  open level's landscape differ from `OC_SRC` (and shows the `sound_field.bin` step without writing
  it); `patch-ground` writes only those components, saves only their proxies, and keeps
  `Content/Audio/sound_field.bin` current on `L_World`, so the level, its lighting and everything
  on it stay. `OC_DRY_RUN=1` validates `OC_LEVEL`/`OC_SRC` and prints the plan without starting
  Unreal. `build-level --stage ground` is for a fresh level.
- Ride the level with `scripts/play.sh` (on screen) or `scripts/ride_test.sh WATTS SHOTS START_M` (offscreen, with screenshots). Both default to `/Game/World/L_World`; `OC_MAP` picks another.
- Before queuing a ride job, dry-run its command: `nix run --offline .#vv -- env OC_DRY_RUN=1 bash scripts/ride_test.sh ...` starts no Unreal, prints the command and fails on what the run would refuse.
- For HUD-off stills at several places use `scripts/capture_spots.sh NAME:METRES ... [-- GAME_ARGS]` (also takes `OC_DRY_RUN=1`), not a script of your own. `scripts/still_stats.py STILL_OR_DIR [--crop NAME=L,T,R,B]` (in `nix develop`) prints crushed %, clipped % and mean.
- **`OC_SETTLE`'s default 8 s is too short for Medium's probe lighting over open ground or water.** Medium lights Lumen's probes at `r.Lumen.IrradianceFieldGather.NumProbesToTraceBudget` a frame (engine default 100), and the ones not yet lit show as dark bands with hard edges that look like a grid or shadow seam. On Inner Sound's sea they were there at 8 s and absent 40 s into a ride. Judge a Medium still at `OC_SETTLE=40`, or pass `OC_CVARS=r.Lumen.IrradianceFieldGather.NumProbesToTraceBudget=2000`: a band that goes was unlit probes, one that stays is real. Keeping road pieces out of Lumen's distance field (`climb_world.roads()`) cleared Inner Sound's at 8 s with the default 100.
- To ride off the named routes, set `OC_CUSTOM_ROUTES` to a JSON file in scratch, e.g. `{"routes":[{"title":"Bay","stops":["FROST_VAL","FROST_BAY","FROST_S"]}]}`, then use `-RideRoute=Bay`. The isolated capture home otherwise has no custom routes.
- **Known capture crash:** on exit 139 with the `VulkanQuery` `SyncPoint` assert, `ride_test.sh` (and therefore `capture_spots.sh`, per place) passes if every asked-for PNG frame is present and complete (PNG signature + `IEND`), and otherwise retries that one capture once. Any other crash fails at once with no retry, and stdout and `ride_test.log` always record what happened.
- **Editor teardown:** `ue_run.sh` accepts Signal 11 only when it follows a clean editor exit and SDL teardown; earlier crashes still fail. Isolated demo homes seed Medium/Balanced device settings unless explicitly overridden by the supplied capture profile.
- **Worker Epic config:** `ue_run.sh` (and `build_editor.sh`/`ride_test.sh`) calls `ue_config.py`. If `~/.config/Epic` is read-only, Unreal and its children get a private `HOME` under `${XDG_CACHE_HOME:-$HOME/.cache}/veloverse/unreal`, seeded from Epic's config without symlinks, Zen data or the DDC, and removed on normal exit. Config changes are not copied back; an already-running editor keeps its launch environment.
- **Surfaces and assets:** the world's surfaces and grass rows are `biomes.PRESETS["world"]`. `L_World`'s ground material and instance live in `/Game/World` (`M_WorldGround`, `MI_WorldGround`); `L_Hero`'s live in `/Game/Climb`. Grass types live in `/Game/Climb/Grass`.

### Nothing on the road

[scripts/road_clear.py](../scripts/road_clear.py): `make_features.py` ends by moving or dropping anything placed in a lane, and `scripts/test_road_clear.py` checks the built world where numpy, scipy and `ride_hub` exist (~2 min); `road_clear.py check SRC` lists offenders. Things meant to be there are in `ALLOWED` and `SOFT`, each with a reason. A new library mesh shows as "unknown shape": dump the level (`road_probe.py`, an Unreal job) and run `road_clear.py shapes PROBE_DIR SRC`.

### Wheels on the road, rocks on the ground

- **Roads:** the bike stands where a trace hits the road, and a trace hits a Nanite mesh's *fallback*, not what is drawn. By default Unreal cuts that to about 250 triangles (road pieces have up to 10,000), which put the tyres up to 22 cm off on the tour. `climb_world.whole_fallback` keeps every triangle; the drawn road doesn't change. Check a built level: `OC_PROBE_ONLY=/Road/ OC_PROBE_OUT=DIR OC_PROBE_SCRIPTS=.../scripts OC_EDITOR=1 bash scripts/ue_run.sh .../scripts/road_probe.py LOG` (Unreal job, ~4 min), then `python3 scripts/road_touch.py SRC DIR [ROUTE]` in `nix develop` (~20 s a ride; exit 1 past 2 cm).
- **Rocks:** `make_features.py` ends by bedding every rock ([scripts/rock_seat.py](../scripts/rock_seat.py)): all of them on the Moor, only those that hang elsewhere; what has no seat is dropped. `make_features.py --reseat` does that to an existing `features.json` (~5 min), and drops the root mats (`TreeFeet`) that stand on painted snow (`snowed_feet`), as a full run does. `granite_cliff_rivav`, `huge_icelandic_volcanic_cliff` and `snow_embankment` are sheets with an open back: use them only where the ground buries it. A new rock mesh needs a shape in `rock_shapes.json`. The sea cliffs' `Rock_A`/`Rock_C` stand on one another and aren't checked.

### Harbour foam

`shore_dist.png` (7 m texels, 8-16 m of foam from every shore) filled the narrow channel between the lakefront steps and the islets. [scripts/harbour_foam.py](../scripts/harbour_foam.py) writes a finer map (`harbour_foam.png`/`.json` in the world's source folder) that `climb_world.sea_material()` uses within 230 m of the lakefront; elsewhere the sea is unchanged. `make_features.py` writes it; `python3 scripts/harbour_foam.py SRC` adds it to an existing source, then rebuild the sea material.

### Ground under the far woods

The tree actors span the map, so they are always loaded and draw to 3.2 km; landscape tiles stream. `ARidePawn`'s `FarGround` streaming source loads to 3.5 km, so trees across water keep their hills (26 Dec). Raise `FAR_CULL` and it must rise too. Try another range in a packaged Development game with `wp.Runtime.OverrideRuntimeLoadingRange -grid=MainGrid -range=CM` (`play.sh`'s `...SpatialHashLoadingRange` is not a command in this engine).

### Black patches in the ground on Medium

A flat black patch in shaded ground that goes when Lumen is off, on ordinary landscape, is a gap in Medium's bounce light, not a hole: Medium uses Lumen's Irradiance Volume (`r.Lumen.FinalGatherMethod=0`), and a point whose eight nearest probes are all hidden, as at the foot of a bank, gets no light. `r.Lumen.IrradianceFieldGather.ProbeOcclusionBias=1.6` in `DefaultEngine.ini` (engine default 0.8) lights them. To check a road, ride it fast with a still every 0.8 s and run `python3 scripts/black_patches.py DIR --log RIDE_LOG` in `nix develop`; use `OC_CVARS="r.VolumetricRenderTarget=0;t.MaxFPS=30"`, since `local.env` holds rides to 5 frames a second.

Ragged flat black patches on rock faces seen straight on (the sea arch, the moor tors) are the same setting too high. The lookup moves up to 0.75 × the bias, in probe cells, off the surface, but the engine keeps only the probes next to the surface itself: from 1.34 all eight it looks up can be missing (at 4 most of the arch is black). Inner Sound rides at 1.3 (`InnerProbeBias` in `RidePawn.cpp`; 1.0 was clean there too). `L_World` keeps 1.6 for its snow banks and may show the same patches on its own rock.

Large dark-blue areas on rock or ground at Medium, clean with `r.AOGlobalDistanceField.MinMeshSDFRadius=1000000`, come from a very long mesh nearby: its distance field has at most 128 steps a side, so a 1.6 km river ribbon has 13 m steps and buries the probes round it. Set `affect_distance_field_lighting` to False on that mesh's component.

### Small test levels

Three small levels cropped from the hub, each streaming one biome or feature around a single fixed camera with the hub's production materials, lighting and world coordinates:

| Name | Level | Fixed view | Shows |
| --- | --- | --- | --- |
| `snow` | `/Game/World/L_Test_Snow` | `ride_04_frostholm` | snowy road, rocks and pines |
| `gravel` | `/Game/World/L_Test_Gravel` | `ride_03_vael` | alpine dirt path and meadow |
| `street` | `/Game/World/L_Test_Street` | `feat_city_avenue` | downtown avenue |

`scripts/make_test_levels.py` writes their sources from `ride_hub` to `/workspace/ue/world_gen/ride_test_levels/<name>` (each is an 8×8 component, 1017-sample, 7.1 km crop aligned to the hub grid so materials, grass types, road meshes and feature kits are reused). Note the env var names differ: `make_test_levels.py` reads `OC_TEST_OUT`, while `oc.py` reads `OC_TEST_ROOT`.

```sh
python3 -I scripts/make_test_levels.py [snow|gravel|street]   # all three by default
scripts/oc.py build-test snow                                 # ground + dress, no stills
scripts/oc.py render-test snow                                # production light, fixed view
```

`render-test NAME` loads the test level (restarting only if another editor is already running), applies the production `LIGHT_LOOK`/`FOG_LOOK`, and writes its still to `<scratch>/<ticket>/test_stills/<name>/` (`--out DIR` or `OC_TEST_STILLS` overrides). Both commands accept `--timeout`/`--boot-timeout`. The hub's `L_World` stills remain the A/B reference. Test levels have no ride track and share production materials: **never run `rebuild-ground` or `road-look` with a test `OC_LEVEL`**, and remember a look's saved material edits are global to `L_World` too. For other ops (`look`, `stills`, ...) point `OC_SRC` at `ride_test_levels/<name>` and `OC_LEVEL` at the test level above, or use `render-test`.

## Build queue and monitoring

- **Builds are the bottleneck: the editor never idles.** Queue builds through `scripts/oc_queue.sh` and queue the next step before the running one ends:
  1. `oc_queue.sh add NAME <<'EOF' ... EOF` queues a bash step (`set -e`) that sets hub env and `OC_STILLS` and calls `oc.py`. Names sort into run order.
  2. `oc_queue.sh run` (background) works through the queue and exits when empty, waiting out any hand-started `oc.py` run.
  3. `oc_queue.sh wait NAME` (background) notifies when that step finishes and prints its log tail.
  4. Review finished stills, commit fixes, and queue the next batch (or cheap `look` trials if nothing is ready to bake).
  5. End a step with `scripts/step_review.sh OUT "what changed" "shots" v95=DIR v96=DIR` to write crop stacks, stats and Gemini's review (`--bg` detaches it).
- **Build only what changed:** `build-level --stage dress` when heights didn't change (skips the ~5 min landscape import), with `--only roads|features|trees` when only those changed, and `--no-stills` when a look follows (with a `restart` between; see RAM killer notes below). Sweep values with `look --variant NAME:PARAM=V` (ground, or `blade.`/`plant.`/`post.` then a name).
- `oc_queue.sh list` shows waiting, done and failed steps; logs are in `/workspace/ue/out/oc/queue/{done,failed}`.
- Don't put the text `scripts/oc.py ` in a background Bash's own command line: the queue runner would take it for a build and wait. Put such commands in a step.
- **Monitor with `scripts/oc_watch.sh [BEAT_S=600] [STALL_S=480]`** (re-arm when it expires): reports each step/job end, a beat every 10 min by default, and a `STALL` after 8 min without progress. Diagnose a `STALL` at once. For a plant-master `rebuild-ground` (~23 min in job 219), give `--timeout 2700` and raise the watch stall to 20 min (`oc_watch.sh 600 1200`).
- **Don't edit `oc_climb.py`, `climb_world.py` or `biomes.py` while a step reading them is running.**

## Scratch cleanup

Default layout is `${OC_SCRATCH_ROOT:-/workspace/ue/scratch}/<ticket>/<area>/...`. Without the vv mount, the root defaults to `$(bash scripts/cache_dir.sh)/scratch` (`OC_SCRATCH_TICKET` overrides the ticket key; default is the current branch's last path part).

- Render commands prune the shared root first; `scripts/oc.py scratch-prune` runs it by hand.
- Files older than `OC_SCRATCH_MAX_AGE_DAYS` (default 7) go first, then the oldest untracked files until the root fits `OC_SCRATCH_MAX_GB` (default 5; `OC_SCRATCH_MAX_BYTES` overrides).
- Files that arrived less than 24 hours ago are never pruned, even over the cap; cleanup warns and names the largest ticket folders. Delete what you no longer need from your own.
- `touch <scratch>/<ticket>/.keep` holds a ticket folder past 24 hours. Cleanup only unlinks regular untracked files inside the root (never symlinks, `.git` or tracked files) and never touches worktrees or paths outside the root.
- Set that marker **before** moving an old directory into scratch: renaming a directory does not refresh the arrival times of the files inside it.

## Packaging

No routine releases: the storybook is the QA channel. Players get new versions from Steam only; [steam-release/README.md](../steam-release/README.md) covers both platforms' depot folders. Package only when the user asks; on Linux with `scripts/package_snapshot.sh` (a frozen copy, safe while the editor builds) or `scripts/package_job.sh` on the host (which calls `vv` itself and runs smoke tests). Both Linux packaging (`scripts/package.sh`, `scripts/package_snapshot.sh`) and the Windows route (`scripts/windows/vm_package.sh`, `scripts/windows/build.ps1`) refuse a stale or unstamped `Content/Audio/sound_field.bin` before cooking or booting the VM. The job packages into `out/package_<date>` (`OC_PKG_NAME`) and hard-links Content into its snapshot to save its 47 GB; `package_snapshot.sh` run directly copies, and refuses to replace an existing package. Never delete or overwrite an older tarball, `package_snap` or an unpacked package yourself: the user tests from those builds. List them with their sizes in the closing note and let the user or director decide.

## Ride profiling

- In a worker, UnrealEditor -game writes CSV captures under its temporary Epic home, not the
  project's Saved directory. Pass
  `-csvCaptureFrames=N -ExitAfterCsvProfiling`: `ride_test.sh` copies the run's profiles to
  `OC_OUT` (and `OC_RIDE_CSV`) before cleanup, and fails if a capture left none.
- `scripts/grass_qa.sh before bench cliffs moor greenwood harbor sunset` builds the current
  checkout, then captures separate uncapped traces and fixed-step clips. The grass log counts
  populated HISM trees; GPUSceneInstanceCount in the CSV includes the rest of the scene too.
- For comparing frame times (down to 1 ms on High), use interleaved paired runs rather than
  back-to-back batches:
  - `scripts/bench_ab.sh TAG [--reps 3] [--scenes harbor:900,vael:33700] [--quality 3] [--frames 600] [--skip 300] [--limit 1.0] [--a-args "..."] [--b-args "..."] [--a-cvars "..."] [--b-cvars "..."] [--no-build]`
    runs `A B A B ...` per scene on fixed-step `-Benchmark -FPS=24` rides, records sidecar
    `<run>.telemetry.jsonl` (GPU clock, power state, temp, VRAM/GTT, GPU busy, CPU load/util/freq,
    available RAM) beside every CSV, deletes frame PNGs after each run, and writes `manifest.json`,
    `report.txt` and `report.json` under shared scratch `<ticket>/bench_ab/<tag>`. `report.txt`
    starts with the size, level and console variables each side really ran with.
  - `scripts/bench_compare.py --manifest OUT/manifest.json` (or `--a A1.csv A2.csv --b B1.csv B2.csv`,
    or `--self-check r1.csv r2.csv r3.csv`) compares pairs frame by frame after `--skip` warmup
    frames, reports median diff (`B - A`) and pair-to-pair spread (`max - min`) for the total and
    each `GPU/*` pass, and reports `faster`, `slower`, `no difference`, or `can't tell` (spread >
    `--limit`, fewer than 2 pairs, telemetry clock/power/temp/memory/load mismatch, or a uniform
    pass shift when telemetry is missing). Telemetry (clock, `p10`-`p90` stability, power, temp,
    memory, CPU load) is judged over the measured frames only — anchored at the end of the
    GPU-busy span (`gpu_busy_pct >= 50`) minus `sum(FrameTime[skip:]) / 1000.0` (since Unreal CSVs
    omit wall-clock timestamps and `-ExitAfterCsvProfiling` exits right after the last frame).
  - `scripts/bench_telemetry.py sample|record|summarize` samples and summarizes the telemetry JSONL
    files (`pkg_bench.sh` also writes one beside each CSV).

## Recording the game's sound

An automated ride can record everything the game plays. Unattended offscreen rides are otherwise
silent. `scripts/ride_record.sh CLIP.wav [ride_test.sh arguments]` rides, cuts the ride's sound
into CLIP.wav and fails when more than 0.5% of it is short gaps of exact zeros
(`scripts/audio_gaps.py`, which also checks any 16-bit stereo clip). Under it:

- `SDL_AUDIODRIVER=disk` stops Unreal forcing SDL's `dummy` driver; `SDL_AUDIO_DISK_OUTPUT_FILE`
  is written in real time, headerless 48 kHz float32 with 6 channels (the ride's sound is in the
  first two), about 1.4 MB a second, from boot on.
- The ride's sound is made on the audio thread as the mixer asks for it, 512 frames (12 ms) at a
  time (`RideFeed.h`), so a clip from a ride at 8 fps has no gaps and keeps its length and pitch.
  State it reads is changed only under `Feed->Lock()`.
- `-RideSurfLog` prints the surf's inputs and gain once a second, to read the clip against;
  `-RideBridgeLog` is the bridge wind's log. The same line has the harbour water, woodland and
  wind/bike/bird levels; `RIDE bird` lines are the woodland calls.
- **The sea, forest and bird levels come from `Content/Audio/sound_field.bin`, stamped by content
  hash in `Content/Audio/sound_field.stamp.json`.** `scripts/make_sound_field.py` records SHA-256
  hashes of `height.r16`, `canopy.png`, `info.json` and the output binary (so copied files with
  changed mtimes still pass, while any input change is caught). `oc.py` (`build-level`,
  `patch-ground`, `rebuild-ground` on `L_World`) regenerates a stale field from the same `OC_SRC`
  or fails with one plain message and the fix command; packaging (`scripts/package.sh`,
  `scripts/package_snapshot.sh`, `scripts/windows/vm_package.sh`, `scripts/windows/build.ps1`)
  refuses a stale field with the same message. To regenerate by hand: `nix develop -c python3
  scripts/make_sound_field.py` (`--check` verifies hashes with stdlib only; `--record-stamp` writes
  the stamp for an already-current field; `OC_SRC`/`OC_SOUND_FIELD` override its paths). A stale
  field played sea inland and left the forest silent.

## Jobs and packaged smoke tests

- A job's command needs the `vv` prefix: `nix run --offline .#vv -- bash scripts/X.sh`, from
  `veloverse/`. The launch scripts say so and stop when it's missing.
- `Failed to load cursor` is expected in a headless smoke test: `-RenderOffscreen` has no
  platform cursor, so the engine logs it without reading the file. Check the PNGs are in the
  package instead (`package_job.sh`).
- A packaged game's `-stdout` leaves out Log-level lines: add `-FullStdOutLogOutput`.

## The look and `oc.py look`

- `look` sets parameters without a rebuild, then takes stills. Always pass `--shots`. Its flags:
  - `--tint LAYER=r,g,b` and `--grey LAYER=0..1`: ground colours.
  - `--grass DENSITY CULL` and `--fog DENSITY [FALLOFF]`.
  - `--post KEY=F`: the grade.
  - `--ground-param`, `--blade-param` (`heath:NAME=` for MI_Heath), `--plant-param` and
    `--prop-param SLUG:NAME=`: material parameters, `NAME=F` or `NAME=R,G,B`.
- Bake the values that win into `oc_climb.py` (`LOOK_TINTS`, `LOOK_GREYS`, `PLANT_LOOK`,
  `BLADE_LOOK`, `PROP_LOOK`) or `biomes.PRESETS["world"]`. Every look re-applies the baked
  values first, so a trial value lasts one look.
- **Post keys:**
  - The grade: ev, exposure, contrast, saturation, vignette, sky, sun, temp, sky_warm.
  - Fog and sky: fog_start, fog_inscatter, volumetric, aerial, clouds, cloud_bottom,
    cloud_wind.
  - Light: shafts, contact, bloom, flare, sun_pitch, sun_yaw.
  - The grade keys (ev, exposure, contrast, saturation, vignette, temp, bloom, flare) live
    on the "OC Post" volume, which every look removes first (084c5288), so they last one
    look. The others change the template's sun, sky and fog and persist in the level: put a
    test value back explicitly. A dress-only build keeps all of it: g2a2's one
    `exposure=-0.5` darkened every v96 still by ~0.8 EV before the reset existed.
  - A post variant goes on the look's own `--post`, not on the variant before it.
- **The daylight baseline:** `ev=-2.6 exposure=0.5 sky=1.5 temp=6500 sky_warm=0 sun_pitch=-50
  sun_yaw=43.7 contrast=1.1 saturation=1.05 vignette=0.3 fog_start=150 volumetric=0
  contact=0.05 clouds=-0.2 cloud_wind=0`, with fog `0.004 0.02`.
- **Keep exposure locked** (`ev`). Auto exposure undoes every albedo change.
- **In full sun, bright albedo bleaches to white.** Keep blade tips and ground tints dark.
  Sand and snow may need their own exposure.
- **False colour finds a layer.** `--tint Grass=1,0,0 --tint Sand=0,0,1` on one shot shows
  which paint layer a surface is. A bad colour is often the wrong layer, not the wrong tint.

## Judging the look

- **Target look:** vibrant yet realistic — rich green grass with small flowers, warm brown dirt, big rounded boulders, red-brown pine trunks, deep shadows and moody skies with snowy peaks. References live in `/workspace/ue/ref/climb/`: modded Skyrim shots (`style_*.jpg`) as the minimum bar, `alpine_meadow_trail.jpg` for a real treeline, and knee-high dense grass that shows no ground.
- Use **full-resolution foreground crops** beside the reference crop and the same crop from the previous version; downscaled wide shots hide most faults.
- For an **A/B**, shoot both versions with the same `--shots` in the same order (the first view of a session renders brighter).
- If grass looks missing, suspect timing before density: stills wait for the grass count to settle (`OC settled` in the log).
- Ask of each crop:
  - Does ground show through the grass, and is it a different colour?
  - Do blades sparkle or go black?
  - Is the cover patchy?
  - Is anything neon?
  - Is anything growing on the road?
- **Gemini's second opinion:** `scripts/gemini_review.sh <scratch>/<ticket>/qa/<trial>/gemini.md "<what the crops are>" <crops>` runs read-only in ~40 s. Read it beside your own review as a teammate's opinion.
- A Sonnet QA subagent's score is only a regression check, and only when the user asks for subagents. Sky banding seen through image viewers is a downscale artifact.

## Stills

- Stills wait at least 240 frames, then until the grass instance count holds steady (the log
  says `OC settled <shot>`). Missing grass is more often timing than density.
  A count under 50 (`GRASS_SETTLE_FLOOR`) never counts as steady before half the limit: the
  first view after a restart once settled at 2 instances and shot ride_03 bare (v103, 24 Nov).
  Check the count on the `OC settled` line before blaming a material.
- The first view of a session renders brighter and hazier. For an A/B, use the same shot list
  in the same order.
- `cloud_wind=0` freezes the clouds, so the sky matches between shots.
- The editor reads `OC_STILLS` when it starts: export it before `restart`, or the stills land
  in `out/climb_stills` and the next look overwrites them.
- The editor runs from `Engine/Binaries/Linux`, so a relative `OC_STILLS` put g3e_expo's
  stills there and its look failed "reported but missing". `oc.py` now makes `OC_STILLS` and
  `OC_SRC` absolute, and `Engine/Binaries/Linux/out` links to `/workspace/ue/out` as a backstop.
- A look lost the GPU once (`VK_ERROR_DEVICE_LOST`, g3f_views, 24 Nov), on an editor that had
  run several looks back to back (frame ~40k). Back-to-back looks are still fine; restart
  first if the editor has run four or more.
- **Restart after a `--grass 0 ...` look.** Bringing all 472 grass varieties back on the open
  level in the next look lost the GPU (`TerminateOnGPUCrash`, g6l_logs, 24 Nov: the look
  after `--grass 0 1` crashed 14 s in). Put `scripts/oc.py restart` straight after it in a step.
- After that crash, one start stalled 5 min 14 s between loading the texture formats and the
  Android target platform (normally 16 ms), so g3g's restart hit the 300 s boot limit ("NO
  EDITOR") just before the editor arrived. The limit is 600 s now. A start whose log hasn't
  moved for minutes may still be booting: read the log's latest timestamp before calling it
  hung: one was stopped seconds after its heartbeat appeared, which failed g3h.
- The likely cause of the stall: a link `Binaries/Linux/out -> /workspace/ue/out` (18 GB), added
  to rescue g3e's relative-path stills. The editor scans Binaries/Linux for platform modules at
  start. It's removed; never link anything big into the engine's folders.
- The editor runs as `ue4` and can't read Claude's scratchpad (/tmp/claude-0). A trial's
  `OC_SRC` goes under `out/qa/...`: links to every ride_hub file but the changed one (road-look
  lists the folder for road_path_*.gltf), made readable with `chmod -R a+rX` (g3i).
- A step that restarts onto a trial `OC_SRC` and then fails leaves the editor on that source,
  and the next step's look reads it (g3k). Put the restore in a trap:
  `trap 'OC_SRC=/workspace/ue/world_gen/ride_hub scripts/oc.py restart' EXIT`, or start the
  next step with a restart.
- Review from a contact sheet, then full-resolution crops of what changed. Keep the sheet
  scripts in `out/qa`.
- `gemini_review.sh` stages its images in one folder by name, so two versions' `sea_cliffs.png`
  once overwrote each other and Gemini compared v216 with itself (v217, 1 Dec). A clashing name
  now gets its parent folder's name in front.
- **Scene captures inside `L_World`** inherit the level's colour grade, and an `RTF_RGBA8` dump is
  linear, so it looks darker than the game. Override the grade on the capture and encode dumps to
  sRGB before judging them.

## Grass and plants

Thin or fake-looking grass is a structural problem; tints and densities won't fix it. Follow these four rules before touching a tint:

1. **The ground does the work, and blades break up its surface.** Grass grows only where the ground's texture is grass, in the same colour, because scan clumps are mostly gaps.
2. **Light the carpet as one surface.** Plants use an up-bent normal and a darker root.
3. **One green, shared with the ground.** Don't push a scan's "Tint": that's where neon came from.
4. **Scans near their own size.** Scales above about 2 turn them into sparse reeds.

- **No specular on plants (`Specular` 0).** With the up-bent normal a low sun ahead mirrors off
  every leaf: shrubs and leaves go flat grey-white, though unlit they're green (`-game`, 22 Dec).
  `-RideExec="ShowFlag.Specular 0"` tells this from a material fault (show flags can't be set
  with `-dpcvars`).
  Without it a small-leaf shrub can read near black: list it in `LEAF_LOOK`
  (`PLANT_SLUG_LOOK`, `oc_climb.py`), as the Moor's crowberry and lingonberry are.
- **Instances need the material's usage flag**, Nanite meshes their Nanite one (instanced or not):
  the editor hides a missing one, and in `-game` the fence drew the default material. `ue_lib.Instances` and `scripts/instance_flags.sh` (the whole
  level and grass, inside `vv`) fail on it. `KNOWN_UNFLAGGED` lists six materials that only warn:
  no fault has been seen in the game for them (no ride log warns of them, and the buildings look
  right in stills), so they are left as they are.

- **Paint layers carry grass.** Each layer's `GRASS` rows grow where its weight is.
  - A layer with a "patches" mix (`MIXES`, whose fifth item is the patch noise's low and high)
    can also have a `"<layer> floor"` table, which grows on the litter between the patches.
  - Grass and flowers go on the patches; ferns, shrubs, logs and stones on the litter.
- **Weights are per landscape vertex (7 m).** Painting can't make a sharp edge, so the road
  edge comes from the road fold (`road_dist.png` and `_road_fold` in `oc_climb.py`):
  - "Road clear" is the road's half width plus a reach per kind (`ROAD_REACH`): blades 0.24 m, plants 0.34 m,
    props 1.35 m.
  - `out/qa/road_dist_check.py` decodes the map across the road at each view.
  - **Road maps and dressing:** `build-level` does not reimport `road_dist.png` or `road_fine.png`.
    For terrain-only changes, compare these with the last import and retain their timestamps
    if identical. Use `patch-ground` then `build-level --stage dress --only features,trees`;
    the dress refreshes `log_dist.png` on the empty map. Do not rebuild the ground material
    just to refresh this mask: even without `--rebuild-grass`, job 1066 hit the Vulkan
    bindless assertion after importing the maps. Probes are read-only.
  - M_Blade's "Road debug", "Road debug sample" and "Road debug uv" (0..1) colour the blades
    by the decoded distance, the raw texel and the UV. Raise `--post ev` about 4 so the colours
    don't clip in the sun.
- **Blades** are `make_grass.py` meshes on `M_Blade`/`MI_Blade` (values in `oc_climb.BLADE_LOOK`), imported by `rebuild-ground --rebuild-grass`.
  - M_Blade colours them from their UVs alone. u is random per blade (1.0 for a seed head),
    and v runs from 0 at the root to 1 at the tip.
  - Its parameters: root and tip colour, drift tint, dry share, and wind.
  - Stills can't show motion, so check wind with `--blade-param Wind=40`.
- **Scans** (M_MS_Plant):
  - "Up normal" bends the normal up, so the carpet lights as one surface.
  - "Root shade" and "Root height" darken toward the root.
  - "Flat" and "Flat colour" pull a scan toward the ground's green.
  - Never push "Tint" hard: it goes neon.
  - Keep scans near their own size: scale 2 or more reads as sparse reeds.
- **Check the inputs.** An opacity map that peaks under the clip value makes a plant
  invisible. Never use an opacity scan as a ground surface: check `opacity` in
  `fab_prep/index.json`.
- **Density** multiplies per mesh variant and again by `look --grass`. Instances grow as
  density times cull squared. The laptop editor dies of a GPUVM fault at high counts: that's a
  limit on building here, not on the world.
- **Far canopy:** "Grass canopy start/span/share" on `MI_WorldGround` (`MI_ClimbGround` on `L_Hero`) tints the Grass layer's
  ground toward the blades' colour past the cull.
- **Packages build grass maps at runtime** (`grass.GrassMap.UseRuntimeGeneration=1` in
  DefaultEngine.ini, 4 Dec). The cook kept serialized maps for 1 tile in 5, and a cooked game
  without runtime generation never rebuilds missing maps, so the package grew no landscape grass
  while the editor and the uncooked `-game` were full. It must be set before the cook (it also
  compiles the weight-export shaders): setting it with `-ExecCmds` on an old package does nothing.
  Check a package with `-RideExec="grass.DumpGrassData"` (`-RideExecAt=SECONDS`, default 30,
  commands split on `|`). `-ExecCmds` sets cvars at SetByConsole, which pins them against the
  pawn's SetByCode. `r.GPUScene.MaxInstances` is a dummy cvar in this engine.
- **An uncooked `-game` ride shows old grass after a plain `rebuild-ground`.** The level keeps
  the grass maps saved with its landscape, and a game world plants them without checking them
  against the material, until its own rebuild reaches the tile (over a minute near the start).
  Packages strip saved maps, so they are right. For captures of a changed grass rule add
  `"-RideExec=grass.GrassMap.EvictAll 1" -RideExecAt=5` and take the first still 10 s later.

## Importing Fab assets

New downloads land in `/workspace/ue/fab/<biome>/<slug>/` (the asset agent's `MANIFEST.tsv`).
Megascans with FBX meshes go in three steps, chained in one background run:

1. `uv run -q --no-project --with pillow python -I scripts/prep_megascans.py`, offline and
   with no editor needed. It skips assets already in `/workspace/ue/fab_prep` and adds the rest
   to its `index.json`. Assets with no FBX (a "UE only" download) are left out.
2. `scripts/oc.py stop`, then `OC_STAGE=import`, `assign` and `warm` in turn, each
   `bash scripts/ue_run.sh megascans.py LOG` with `OC_ONLY` set to the new `biome/slug` pairs.
   It's a second Unreal, so the oc server's editor must be stopped first. `ue_run.sh` exits 0
   even when the script fails, so grep each log for `Traceback` and `MEGASCANS failed` (an
   asset that wouldn't import; the rest go on) before going on. In a queue step write
   `if grep -q ...; then exit 1; fi`: `set -e` ignores a failing `! grep`.
   The assign stage keeps the existing M_MS_Plant and M_MS_Prop, since `rebuild-ground` adds
   the road fold and moss cap to them. Until 12 Nov it rebuilt them plain, and plants grew on
   the road until the next `rebuild-ground`.
3. Add rows to `GRASS` (`oc_climb.py`) or a preset (`biomes.py`), then
   `rebuild-ground --rebuild-grass` and a `look`.

## Material graph gotchas

- **HLSL writes constants with 8 decimals** (`%0.8f`). A tiny constant like 1/(700·4096) became
  3.5e-7, 0.35% out. Divide by the big number instead of multiplying by its reciprocal.
- **"Local" space is the primitive's, not the instance's,** for instanced meshes (landscape grass
  included): TransformPosition Local→World of (0,0,0) is one point per grass component. Use
  "Instance & Particle" space (`TRANSFORMPOSSOURCE_INSTANCE`) for a per-instance origin.
- **No texture in the landscape grass weights.** A map texture sampled at WorldPosition is fine
  in the ground's colour (road_dist's sand track), but feeding one into a LandscapeGrassOutput's
  weight (the canopy map, g7f) left every view at 0 grass instances, then hung the game thread.
  Bake such masks into a painted layer instead (`make_world_level.paint_litter`).

## Builds and the editor

- The editor loads Python modules by file path, without the scripts directory on `sys.path`.
  Add it before loading modules with sibling imports (e.g. `scratch` -> `cache_dir`).

- `rebuild-ground --rebuild-grass` builds the 1M-triangle prop meshes one at a time (all at
  once crashed Vulkan). Give it `--timeout 2400`. It takes ~10 min (h9c, h9d, 30 Nov), with
  the editor log silent for ~6 min after "Failed to find object M_WorldGround": that's the
  prop meshes building at 100% of one core, not a hang.
- **After a plant-material change, a plain `rebuild-ground` recompiles `M_MS_Plant`** (every
  plant/fern MI's master, rebuilt in place by `_plant_master()`) and is slow: job 219
  (21 Dec, `--timeout 1800`) took ~23 min (1383 s), with progress quiet ~8 min after
  "OC built M_Blade" and ~12 min before "tuned ...". Give it `--timeout 2700` and run
  `oc_watch.sh 600 1200` (20-min stall) rather than the default 8-min stall.
- **The editor's GPU memory is system RAM.** This machine's GPU allocates from RAM (GTT): a
  freshly started editor holds ~25-28 GB of it (`/sys/class/drm/card*/device/mem_info_gtt_used`),
  and it grows with each still: 33 GB plus 11 GB of process RAM a few stills into a look, with
  ~5 GB left. Three looks died on 30 Nov (h9a, h9d, h9d_z_roadclear), each several stills into
  a multi-variant look: "Killed" in `supervisor.log`, i.e. the RAM killer (the Vulkan "out of
  memory" in h9a/h9d is the same squeeze seen from inside). The texture pool is capped (0.8-4.5
  GB), so the growth is elsewhere (Lumen's 8192 atlas, VSM, Nanite, grass; not yet probed).
  Until it's found: one variant per look, `restart` before each, and no other big jobs while a
  step shoots. `oc_server.py` holds a queued job while under 6 GB is free, except a restart
  (`87d220b9`): before that, a restart queued after a 4-still look sat behind 4.5 GB free and
  timed out its step, twice. A restart that times out against a booting editor is withdrawn
  (`d3e1cab7`), so it can't quit the next editor. Even one variant per editor dies when the
  look re-shoots its base first: 4 stills, then the variant's MI save (h9d_zzzz{g,h}). Shoot a
  variant alone with `look --no-stills` once the base is on disk. Swap (30 Nov): the user
  added an 8 GB `/swapfile` (priority 10) on the host beside the 4 GB zram (priority 100);
  swap is the host's, so add it there, not inside the container.
  The same squeeze hits a `look` run on the editor that just ran `build-level` (v244, 4 Dec:
  "Killed" 2 min into the look, with the build already saved). Put a `restart` between
  `build-level --no-stills` and its `look`.
- `rebuild-ground` deletes `MI_WorldGround` and `M_WorldGround` before it builds them, so an
  error in `Ground.build` leaves none, and every later `look` fails with "no
  /Game/World/MI_WorldGround" (`g5g`/`g5h`, 24 Nov). Rerun a fixed `rebuild-ground` before
  queuing looks behind it.
- A grass material that fails to compile draws as the default and grows no grass, and the next
  still can hang on it (g5i, 24 Nov: "0 grass instances", then 11 min with no log). The reason
  is in the editor log under the "Failed to compile" line ("Missing Normalize input"). Steps
  that rebuild the ground grep for that line and stop, and pass `--no-stills` to
  `rebuild-ground`, which otherwise shoots the default views.
- `oc.py wait JOB` prints a failed job's traceback. The log loses it after a restart.
- **C++:** compile with `scripts/build_editor.sh`, which runs `Build.sh` as ue4 with `-NoUBA`
  under a hard limit. On 23 Nov, Unreal Build Accelerator's local executor segfaulted every
  clang (in `opendir`), then looped symbolizing the crashes for 46 minutes into a 270 MB log
  and never failed. Without it, an overlay change compiles in about 10 s.
- Chains: `set -o pipefail`, and `&&` between every step, including any step that reads the
  stills. Piping a step into `| tail` or joining with `;` has let a chain go on after a failure.
- **The landscape:** 4065² at 7 m builds its grid in minutes. 8129² lost the GPU.
- **Its surface is triangles, not a bilinear blend.** Unreal splits each 7 m quad along its
  (0,0)-(1,1) diagonal: 40 traced points matched that within 8 mm, while `Ground.z`'s bilinear
  sample was off by up to 0.55 m on rough ground (g6q, 24 Nov). Seat anything shallow (logs,
  root patches) with `Ground.surface`. A trace for the ground must ignore the trees, or it
  stops at the canopy (`out/qa/g6/probe_ground.py`).
- **Riding:** `DefaultEngine.ini` sets `landscape.RenderNanite=0`. With it on, the first game
  frame grew to 57 GB. `play.sh` widens World Partition's loading range (`OC_RANGE`, in cm),
  or the landscape is cut at 256 m.
- **The sea plane** trips a handled "precision loss" ensure. It's harmless; tiling the sea
  would silence it.
- **Trees** are static Nanite bakes (`oc.py static-trees`). Skeletal PVE trees overflow the
  skinning buffer.
- **Nanite and UV-drawn lines:** Nanite weighs a flat mesh's shape, not its UVs, so a junction pad
  of 1,500-9,000 triangles was drawn with about 256 and its edge lines jogged 4-5 cm. The painted
  pads (`pads.json`) are imported without it. Setting `nanite_settings` as a property doesn't
  rebuild the mesh; `StaticMeshEditorSubsystem.set_nanite_settings(mesh, settings, True)` does.
  Check with `mesh.get_num_triangles(0)`.
- **`StaticMeshEditorSubsystem` needs `OC_EDITOR=1`:** it is `None` in the `ue_run.sh` commandlet
  (`UnrealEditor-Cmd -run=pythonscript`). `ue_run.sh` refuses scripts that use it without
  `OC_EDITOR=1` before starting Unreal, and `ue_lib.editor_subsystem()` stops at once with the same
  message if reached indirectly. (`oc.py` always runs its warm editor with `OC_EDITOR=1` via
  `oc_supervisor.sh`.)
- **PCG:** its classes are exposed to Python (`out/qa/probe_pcg.py`). Placement rules live in
  the numpy generators for now, which are fast and can't crash the editor.
- **`rebuild-ground` shoots every view after the rebuild** unless given `--no-stills`, under
  its own `--timeout`: on the hub that's longer than 900 s, so h2c (27 Nov) timed out with the
  editor still shooting, and the busy editor failed the next two steps. Pass `--no-stills`
  whenever a build or look follows.
- **Feature meshes import in one frame** (`climb_world.features` doesn't yield): about 780 new
  glTFs crashed the dress stage on a Vulkan bindless-descriptor assert (h4a_city_v166, 27 Nov);
  about 330 had been fine. Merge generated geometry into a few large meshes (the city's streets
  and paving are 28 tiles of 400 m) rather than one mesh per piece.
- **The dress stage's materials build a frame apart** (`climb_world.feature_material_steps`).
  Every road, dressing and feature material in one frame (about 6 minutes of compiles) failed
  the same bindless-descriptor assert in h9t_user_notes_v206 (30 Nov), though v205 had passed.
- **`stop` waits out a booting editor** (up to `--boot-timeout`). The editor can die on its way
  out ("double free or corruption" at teardown) and the supervisor boots a new one, which takes
  the queued stop only once it's up; a fixed 60 s wait failed h3c_v166_retry.
- **A feature glTF imports into a folder named by its hash** (`climb_world._feature_mesh`). A
  reimport over the old assets replaced the mesh but kept its textures and materials, so v167's
  darker kit brick never reached the engine. A folder whose hash matches is reused. Fresh imports
  yield two frames each: all kits afresh in one frame failed the same bindless-descriptor assert
  (h4h_kit_reimport_v169).
- **The queue runner waits out editor jobs, not only `oc.py` clients.** A runner killed by its own
  `timeout` takes its step's shell with it, but the editor finishes the job (h4g's look, 27 Nov).
  The runner now also waits while `out/oc/jobs` holds a `.running` or `.queued` file. Give the
  runner a limit longer than the queue it runs (it exits when the queue is empty).
- **Don't check a tarball with `tar tzf X | grep -q` under `pipefail`.** `grep -q` exits at the
  first match, `tar` dies of SIGPIPE, and the pipeline fails: h9zh_package (1 Dec) failed
  "package lacks the binary" on a good package. List into a file first, or use `grep -c`.

## Trailer captures

`scripts/build_trailer.py` captures each shot with its own `-game -RenderOffscreen` run.

- Pass `-ForceRes` with `-resx`/`-resy`. Offscreen there is no display to fit, and without it
  the engine clamped every frame to 888x500, whatever size was asked for (fixed 5 Dec).
- `-RideSunYaw=` sets the light's yaw outright for a shot (the sun sits at yaw - 180), so a shot
  can put the sun behind the skyline or over the sea.
- The bike's height comes from the ride line, which missed the road mesh by a few cm, so the
  tyres sank in close shots. `ARidePawn::GroundTyres` traces the road or landscape under both
  contact patches and lifts the bike out of the deeper one, at most 15 cm.
- Name probe scripts `*_probe.py`, not `*_test.py`: the repo's pytest hook collects `out/qa`.
- Stats and ride summary pictures use a demo rider, never the user's own rides:
  `scripts/make_demo_rides.py HOME` writes 48 rides up to today. Then run `ride_test.sh` with
  `HOME=HOME XDG_CONFIG_HOME=HOME/.config` and the real `XDG_CACHE_HOME`, plus
  `-RideClip=DIR -RideClipStart=12 -RideClipFrames=24 -RideClipMenu=stats` (or `summary`). If a
  route changes, update its length and climbs in the script from the game's "RIDE segment" lines.

## Performance (for later)

When the time comes: measure on a real gaming GPU (a pod or a packaged build), never in the
laptop editor. Levers that keep the look: TSR at a lower screen percentage, haze, the far canopy
tint instead of far blades, Nanite and occlusion culling, HLODs, and terrain that hides cull
edges.
- **World Partition streams after StartPlay** (5 Dec): a pass over components at StartPlay sees
  none of the scatter in a packaged game ("0 components"), so Foliage quality never thinned it.
  `ARideGameMode` reruns the pass on `FWorldDelegates::LevelAddedToWorld` for each cell.
- **WPO disable distance:** none of our instanced meshes set one, so every tree's wind ran in
  Nanite's programmable raster and invalidated shadow pages out to the horizon. Trees now stop at
  150 m (`-RideTreeSway=`). Not plants or props: their WPO folds them off the road.
- **Still plants and props cache their shadows** (22 Dec): the virtual shadow maps take any WPO for
  wind and redrew every fern, rock and log each frame, though theirs only folds them off the road.
  `StillGrassShadows` (RideGameMode.cpp) marks the grass types whose materials are all
  `M_MS_Plant` or `M_MS_Prop` as `Rigid`. Greenwood at 18.5 km on High, 4 pairs: ShadowDepths
  7.0 -> 5.0 ms (spread 0.2), GPU -2.2 ms (spread 1.4). A material that gains wind must stop using
  those masters or leave `KeepsStill`, or its shadow will stand still. `-RideStillShadows=0` is
  the A side. Trees still redraw theirs; the placed scatter (HISM) isn't covered.
- **Faded grass still costs** (23 Dec): blades past their material's "Fade end" (56 m; the smallest
  cull distance of any row sharing `MI_Blade`) are folded to nothing but Nanite still drew them
  out to the grass type's own 105-185 m. At a crest over open meadow (Mainland Classic, 2960 m,
  Medium, 67%, 1080p) that was 18 of 49 ms. `TrimFadedGrass` (RideGameMode.cpp) culls each variety
  at its fade end; `-RideGrassTrim=0` is the A side. Stills match to run-to-run noise. To make the
  blades reach farther, raise "Fade end", not only the cull distance, and measure it.
- **Thicker grass near the rider** (23 Dec): `ThickenNearGrass` (RideGameMode.cpp) adds a second,
  short-range copy of each blade variety in the Grass, Dirt, Forest and Heath types when a ride
  starts: 1.5 times the painted density, shrinking to nothing by 25 m from the camera (it scales
  with the rider's grass reach). It works on distance from the camera, not from the lane, and only
  in memory: no asset changes. Existing clumps stay where they are. `-RideNearGrass=0` is the A
  side, `-RideNearGrassReach=<m>` the range. GPU cost at Low, 67%, 1080p, three pairs each:
  Greenwood +0.6 ms, Harbour +0.3 ms, the Moor +0.7 ms, nearly all of it Nanite.
  Medium: Greenwood +0.85 ms; the Moor was too noisy to call (Nanite about +0.9 ms). The Harbour
  lawn's extra blades are 80% size: that lawn runs on under the promenade and full-size tips came
  through the slabs.
- **Bench traps** (23 Dec): `/workspace/ue/local.env` sets 1280x720 and its own console variables
  unless `OC_RES` and a non-empty `OC_CVARS` are given (the run and `bench_ab.sh`'s report print
  what was used); `ride_test.sh` quits at the last `-RideShots` time, so add a late one (999) when a
  CSV capture must finish (it warns).
- **`r.Shadow.Virtual.Cache.MaxMaterialPositionInvalidationRange` isn't in our 5.8 engine**: the
  presets set it from 7 to 22 Dec and it did nothing. Grep the engine source for a console
  variable before adding it; an unknown one in the ini fails silently.
- **Compare benchmark runs by what had loaded** (22 Dec): Low's Moor "rose" 7 ms because the 5 Dec
  run rode 25 s before its ground cover arrived. Check `SceneCulling/NumStaticInstances` over the
  ride before trusting a median.
- **A hung packaged ride** (`pkg_ride_qa.sh`) leaves `NAME.hang.txt`, gdb's backtrace of every
  thread, before it's killed (gdb installed 5 Dec with apt).
- **Check for OOM kills before calling it a hang** (5 Dec): `oom_kill` in
  `/sys/fs/cgroup/memory.events` counts the kernel's kills in this container. The machine's
  other tenants (shared memory outside the container) can leave the game under 10 GB.

## Storybook

URL: https://claude.ai/artifact/UuLeEWcskoabDCuZceuLqb

- Update it whenever the look changes: read it with the Artifact tool first, then republish to the same URL.
- Carry only the last 3–4 iterations (current stills and changes at the top, then the two or three before it). Drop older ones entirely — no long history list.
- Each version's stills go in a new `imgN/` folder; remove folders of dropped versions.
