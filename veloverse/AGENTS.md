# Veloverse: working notes for agents

This file is the goal and the rules. Keep it short and current. Version history goes in the
storybook, the plan in `.ai/world-plan.md`, the plans for upcoming work in `plans/`, and the
detail in `.ai/engine-notes.md`.

## The goal

**An immersive, lifelike world to cycle through.** That's it. Real places, not fantasy: the user
(23 Nov) "I just meant an immersive world. Life-like."

- **Skyrim is the bare minimum.** The bar is a AAA environment: dense, lived-in, lit and
  composed like the best open-world games. Aim there, not at "good enough for a cycling app".
- **Believe it's achievable, and build like it.** Unreal 5 has the tools (Nanite, Lumen,
  virtual shadow maps, PCG, Megascans-grade assets), so a bad result means the approach needs
  to change, not the ambition. Make big structural changes when the look needs them.
- **Don't hold back for performance.** Build the world at full quality first. Performance is
  tuned later, and it doesn't limit density, draw distance, lighting or assets today.
- **This machine is yours alone** (moved here on 12 Nov to avoid the old laptop's crashes).
  Don't let the old crash limits hold you back: try the bigger build, and fall back only if it
  actually fails here.
- **Real places inspire it; games don't.** Real rides set the character (the Coast below). Take
  mood, colour and quality bar from game references, but never copy a game's places, characters
  or art.

## What we're building: the hub world

One level, `/Game/World/L_World`. Harbour Isle, the coast and harbour town, sits in the middle,
and four islands hang off it on bridges: **Greenwood** (forest), **Vael** (mountain), **The
Moor** (heath) and **Frostholm** (snow).

**The Coast** (23 Nov, the user): Harbour Isle should feel like Chicago's urban trails, the 606
(Bloomingdale Trail) or the Lakefront Trail, then turn into Big Sur coastal riding (Highway 1's
cliffs, guardrails and turnouts). The metropolitan realism still needs much work, and the Big Sur
stretches can grow: they're the major landmarks. `ROUTES` in `make_chain.py` lists the rides. Any set of
islands makes a loop with no road ridden twice. The plan of record is `.ai/world-plan.md`: read
it first.

`plans/` holds the plans for upcoming work. It is gitignored, so it lives only in the main
checkout (`/workspace/veloverse/plans`), not in worktrees. `plans/roadmap.md` is the one roadmap:
what's left before the next release and to reach the AAA bar, in order, with gap numbers from
Fable's review in `plans/aaa-gap-review.md`. Work from it.

**The roadmap is a living document: keep it current as you work, not in occasional catch-ups.**

- Update it in the same sitting as the change: when an item lands (with its commit and package
  or stills), when a trial settles or fails, when the user adds, drops or reorders work, and when
  new work turns up (a bug, a follow-up, a user request). Re-date its title line.
- "Where we are" and each item's status should read true today. Rewrite or remove what's stale
  rather than appending dated notes under it, and move finished items to "Done" in one line
  each. The history goes in the storybook and the commits.
- Keep the order honest: the next thing you'll work on sits at the top of its section. Record
  open questions for the user there too, so they aren't lost.
- Before reporting status or picking the next task, read the roadmap; if it disagrees with the
  git log or the queue, fix the roadmap first.

`.ai/archive/` holds the old plans (the alpine hero climb L_Hero and the 57 km ring). They're
history, not instructions; don't work from them.

## The user's direction

- **The look:** lifelike, "vibrant yet realistic": rich green grass with small flowers,
  warm brown dirt, big rounded boulders, red-brown pine trunks, deep shadows and moody skies
  with snowy peaks. The references are in `/workspace/ue/ref/climb/`: the modded Skyrim shots
  (`style_*.jpg`) as the minimum bar, `alpine_meadow_trail.jpg` for a real treeline, and
  knee-high, dense grass that shows no ground ("this has volume and looks real").
- **Discretion:** "Please use your discretion when executing these features. I trust you."
- **Assets:** ask the user and another agent fetches them from fab.com. Say what you need, in
  priority order. Never buy anything on Fab yourself.
- **What the user values:** fast iteration, real frames and **no crashes**.
- **Gemini is your teammate** (the user, 24 Nov: "you and Gemini are teammates on this
  project"). Consult it whenever it might help, not only for step reviews: when a cause has
  you stuck, before a big change, or for a fresh read of stills. `scripts/gemini_review.sh`
  takes any question with its images, and ranks causes and names the test that splits them.
  Weigh its answer as a colleague's: test its ideas, and say where you disagree.

## Building the world

The generators are numpy scripts in `scripts/`. Run them with
`uv run -q --no-project --with numpy --with scipy --with pillow --with shapely python -I`, only while the editor
isn't importing, and never as a "check".

1. `make_chain.py` → `/workspace/ue/world_gen/hub`: the islands, their heights and the roads.
2. `make_world_level.py` → `/workspace/ue/world_gen/ride_hub`. It writes:
   - the 4065² landscape at 7 m, with the origin at minus half its size;
   - the layer weights, the trees and the road pieces;
   - `road_dist.png`;
   - `info.json`, with the routes and the still views (`ride_NN_<island>`, `feat_*`, `above`).
3. `make_features.py` → `ride_hub/features.json`: the rocks, cliffs and wind turbines.

The editor side is `scripts/oc.py`, run from `/workspace/ue` inside a queue step (see "Working
fast"). Each command blocks until its job ends; don't poll it. Its last line is
DONE, FAILED, CRASHED, TIMEOUT or NO EDITOR. Point every command at the hub with the env
(without it, `oc.py` defaults to the old L_Hero):

```
export OC_SRC=/workspace/ue/world_gen/ride_hub OC_LEVEL=/Game/World/L_World
# Stills go to the shared scratch root keyed by ticket; OC_STILLS=<dir> still overrides.
set -o pipefail; cd /workspace/ue
scripts/oc.py restart && scripts/oc.py rebuild-ground --rebuild-grass --no-stills --timeout 900 \
  && scripts/oc.py restart && scripts/oc.py build-level --timeout 10800
```

| Command | What it does | Time |
| --- | --- | --- |
| `look ... --shots a,b` | Sets material and post parameters without a rebuild, then takes stills. Use it to try values. | seconds per still |
| `rebuild-ground [--rebuild-grass]` | The ground material, plus the grass types and the blade, plant and prop materials | 1 min, ~10 with grass; ~23 after a plant-master change |
| `build-level` | The whole level from `OC_SRC`, ending with a still per view | about 30 min |
| `probe <scratch>/<ticket>/qa/X.py` | A read-only script inside the editor | seconds |
| `scratch-prune` | Prune old/over-cap scratch files (also runs before render commands) | seconds |
| `fps`, `stills`, `static-trees`, `ride-track`, `road-look`, `restart`, `status`, `log`, `wait JOB` | See `oc.py -h` and `.ai/engine-notes.md` | |

- **Worker Unreal launches need no Epic overlay.** New editor and commandlet processes started
  through `ue_run.sh` (including `oc.py`) keep the normal home if Epic config is writable. If
  `~/.config/Epic` is read-only, only Unreal and its children get a private `HOME` under
  `${XDG_CACHE_HOME:-$HOME/.cache}/veloverse/unreal`. It is seeded from Epic's config without
  links, Zen data or the DDC and removed when the process exits normally. Config changes are
  not copied back. An already-running editor keeps its launch environment.
- **Every launch goes through `scripts/ue_env.sh`:** no core dumps (one is about 20 GB), a
  check that it runs inside `vv`, and the one choice of DDC: `/workspace/ddc` if warm, else
  the persistent one next to the temporary homes. A cold or read-only one fails at once
  (`OC_DDC_MIN_MB=0` builds a new one). New launch scripts source it.
- **Every job command starts with the `vv` prefix**, from `veloverse/`:
  `kanban job submit --resource unreal -- nix run --offline .#vv -- bash scripts/grass_qa.sh after bench`.
  Without it there is no `/workspace/ue`. (`package_job.sh` is the exception: it runs on the
  host and calls `vv` itself.)
- **A kanban job closes the editor it started.** `vv` runs a job's command through
  `scripts/job_run.sh`, which ends with `oc.py job-end`, so the warm editor lasts only as long as
  the job. Editors the job didn't start are left alone. Launch checks go through
  `scripts/editor_slot.py`, which waits 2 minutes (`OC_SLOT_WAIT`) for a closing editor, then
  names the holder.
- `oc_server.py` doesn't reload `oc_climb.py`: restart after you edit it.
- Looks can run back to back on one editor (`g2a2_two_looks`, 24 Nov: 64 s then 70 s, no GPU
  loss); the old laptop needed a restart before each. Restart only after a build or a crash.
- `build-level` drops fog and post settings, so re-run `look` after it.
- Ride the level with `OC_MAP=/Game/World/L_World scripts/play.sh` (on screen) or
  `scripts/ride_test.sh WATTS SHOTS START_M` (offscreen, with screenshots).
- **No routine releases:** the storybook is the QA channel. Package only when the user asks,
  with `scripts/package_snapshot.sh` (a frozen copy, so it's safe while the editor builds), and
  delete the older tarballs, `snap/` and `out/package*` afterwards: disk is tight.

### Small test levels (fast visual iteration)

Three small levels cropped from the hub, each streaming one biome or feature around a single
fixed camera, with the hub's production materials, lighting and world coordinates:

| Name | Level | Fixed view | Shows |
| --- | --- | --- | --- |
| `snow` | `/Game/World/L_Test_Snow` | `ride_04_frostholm` | snowy road, rocks and pines |
| `gravel` | `/Game/World/L_Test_Gravel` | `ride_03_vael` | alpine dirt path and meadow |
| `street` | `/Game/World/L_Test_Street` | `feat_city_avenue` | downtown avenue |

`scripts/make_test_levels.py` writes their sources to
`/workspace/ue/world_gen/ride_test_levels/<name>` from `ride_hub`. Each is an 8×8 component
(1017-sample, 7.1 km) crop aligned to the hub grid, keeping the same world positions so
`M_WorldGround`, `MI_WorldGround`, `MI_WorldRoad`, grass types, road meshes and feature kits
are reused rather than rebuilt (`OC_TEST_ROOT` overrides the output root).

```
python3 -I scripts/make_test_levels.py [snow|gravel|street]   # all three by default
scripts/oc.py build-test snow                                 # ground + dress, no stills
scripts/oc.py render-test snow                                # production light, fixed view
```

`render-test NAME` restarts the editor, loads the test level, applies the production
`LIGHT_LOOK`/`FOG_LOOK` and writes its still to `<scratch>/<ticket>/test_stills/<name>/`
(`--out DIR` or `OC_TEST_STILLS` overrides). Use it for visual checks instead of `L_World`: it is much faster
and stills match the hub's corresponding view in look. `build-test` and `render-test` accept
`--timeout`/`--boot-timeout`; a cold editor still needs its usual boot allowance.
The hub's `L_World` stills remain the A/B reference. Test levels have no ride track and share
the production materials: never run `rebuild-ground` or `road-look` with a test `OC_LEVEL`,
and remember a look's saved material edits are global to `L_World` too.
For other ops (`look`, `stills`, ...) point `OC_SRC` at `ride_test_levels/<name>` and
`OC_LEVEL` at the level above, or use `render-test`.
- The world's surfaces and grass rows are `biomes.PRESETS["world"]`. Its ground material and
  grass types live in `/Game/Climb`.

## Scratch output and cleanup

Scratch output (viewport/high-res stills, test-level stills, ride and coast frames, trailer
clips, probes and QA logs) goes to one shared location outside the worktrees, keyed by ticket:

    ${OC_SCRATCH_ROOT:-/workspace/ue/scratch}/<ticket>/<area>/...

- `OC_SCRATCH_ROOT` overrides the shared root; the default is `/workspace/ue/scratch`.
- `OC_SCRATCH_TICKET` sets the ticket key; without it, the last path part of the current git
  branch is used (`kanban/opencycle/<ticket>` -> `<ticket>`).
- Explicit `OC_STILLS`, `OC_OUT`, `--out` and similar path options keep working unchanged.
- Only committed review stills stay in the worktree under `veloverse/out/` (`asset-pass/`,
  `bike-variants/`, `qa/test_levels/`). Put trials, probes and intermediate stills in scratch,
  not `veloverse/out/qa/`.
- Render commands prune the shared root first; `scripts/oc.py scratch-prune` does it by hand.
  Files older than `OC_SCRATCH_MAX_AGE_DAYS` (default 7) go first, then the oldest untracked
  files until the root fits `OC_SCRATCH_MAX_GB` (default 5; `OC_SCRATCH_MAX_BYTES` overrides).
- A file that arrived less than 24 hours ago is never pruned, even over the cap; cleanup then
  warns and names the largest ticket folders. Delete what you no longer need from your own.
- To hold files past 24 hours (a "before" set, job scripts in a long queue), run
  `touch <scratch>/<ticket>/.keep`: nothing in that ticket's folder is pruned until you remove it.
  Cleanup only ever unlinks regular untracked files inside that root (never symlinks, `.git` or
  files tracked by git), and never touches worktree files or anything outside the root.

## Working fast

- **Builds are the bottleneck: the editor never idles.** Every build goes through the queue,
  `scripts/oc_queue.sh`, and the next step is queued before the running one ends:
  1. `oc_queue.sh add NAME <<'EOF' ... EOF` queues a step: a bash script, run with `-e`, that
     sets the hub env and `OC_STILLS` itself and calls `oc.py`. Names sort into run order.
  2. `oc_queue.sh run`, as a background Bash, works through the queue and exits when it's
     empty. Start it again if it has exited. It waits out any `oc.py` run started by hand.
  3. `oc_queue.sh wait NAME`, as a background Bash, is the per-step notification: it ends when
     that step does and prints its log's tail.
  4. When a step ends, the next is already building. Review its stills, commit the fixes, and
     queue the step after next. If nothing is ready to bake, queue cheap `look` trials (tints,
     post, other views) so the next review has data.
  5. End a step with `scripts/step_review.sh OUT "what changed" "shots" v95=DIR v96=DIR`: the
     crop stacks, their clipped/crushed numbers and Gemini's review are on disk when it ends.
  - **Build only what changed:** `build-level --stage dress` when the heights didn't change
    (skips the ~5 min landscape import), with `--only roads|features|trees` when only those
    changed, and `--no-stills` when a look follows (with a `restart` between: the RAM killer). Sweep values as
    `look --variant NAME:PARAM=V` (ground, or `blade.`/`plant.`/`post.` then a name), all in one
    editor.
  - `oc_queue.sh list` shows waiting, done and failed steps; logs are in
    `/workspace/ue/out/oc/queue/{done,failed}`.
  - Don't put the text `scripts/oc.py ` in a background Bash's own command line: the runner
    would take it for a build and wait. Put such commands in a step.
- **Batch** every ready fix into the next step, and lint, commit and merge before queuing it:
  steps run the scripts in `/workspace/veloverse`.
- **Use the cheapest test.** Try values with `look` before baking them into code.
- **Work while it runs:** review stills, plan the next batch and update the docs. Don't edit
  `oc_climb.py`, `climb_world.py` or `biomes.py` while a step that reads them is running.
- **Diagnose before rebuilding.** Use a `probe`, a `look` or an offline check in the scratch
  directory (`<scratch>/<ticket>/qa`) to confirm a cause first.
- **Fix the tooling** when a step fails or repeats, and note the fix in the engine notes.
- **Every long command has a time limit, and a hang is noticed, not waited out.** A background
  job's notification only fires when it exits, so a hung job looks like a slow one (the C++
  compile once sat 46 minutes on a 10-second job).
  - Give each command its limit: `timeout N` in shell, `--timeout` for `oc.py`, `OC_TIMEOUT` for
    `ride_test.sh`. Set it to about twice the expected time, never open-ended.
  - Watch the queue with `scripts/oc_watch.sh` as a Monitor (re-arm it when it expires): it
    reports each step and job as it ends, a beat every 15 minutes, and a STALL after 8 minutes
    with no progress. Diagnose a STALL at once; compare step times to spot slower iteration.
  - `rebuild-ground` is only ~1 min (~10 with `--rebuild-grass`), but after a plant-material
    change `_plant_master()` recompiles `M_MS_Plant` and it took ~23 min in job 219. Give that
    case `--timeout 2700` (45 min), and raise the watch stall to 20 min (`oc_watch.sh 600 1200`):
    the log is quiet for up to ~12 min while it compiles.
  - Before queuing a job, check changed C++ with `scripts/syntax_check.sh` (from a worktree
    too; no job or editor, under a minute, writes nothing shared). It doesn't link or package, so
    it doesn't replace `build_editor.sh`. Exit 2 means something wasn't checked.
  - Compile the C++ with `scripts/build_editor.sh` (15-minute limit, build accelerator off).
    Don't call `Build.sh` directly.
    It and `package.sh` run `scripts/source_stamp.sh` first, which touches `Source` when another
    checkout built last, so its generated headers aren't reused.
  - When you start a background job, say how long it should take. Once it's past that, read its
    log's tail: if it's not progressing, stop it (it's your own confirmed-hung run), fix the
    cause in the tooling, and rerun.

New Fab downloads: `.ai/engine-notes.md`, "Importing Fab assets".

## Judging the look

- Use **full-resolution crops of the foreground**, beside the reference crop and the same crop
  from the last version. A downscaled wide shot hides most faults.
- For an **A/B**, shoot both versions with the same `--shots` in the same order. The first view
  of a session renders brighter.
- If grass looks missing, suspect timing before density. Stills wait for the grass count to
  settle (the log says `OC settled`).
- Ask of each crop:
  - Does ground show through the grass, and is it a different colour?
  - Do blades sparkle or go black?
  - Is the cover patchy?
  - Is anything neon?
  - Is anything growing on the road?
- **Gemini's second opinion** (the user, 23 Nov: `agy`, logged in to their account): after
  each step, `scripts/gemini_review.sh <scratch>/<ticket>/qa/<trial>/gemini.md "<what the crops
  are>" <crops>` asks these questions of the crop stacks, read-only, in about 40 s. Read it beside your own
  review, as a teammate's (see "The user's direction").
- A Sonnet QA subagent's score is only a regression check, and only when the user asks for
  subagents. Sky banding seen through Read is a downscale artifact.

## Vegetation rules

Thin or fake-looking grass is a structural problem, and tints and densities won't fix it.
Follow these rules before touching a tint (detail in `.ai/engine-notes.md`):

1. **The ground does the work, and blades break up its surface.** Grass grows only where the
   ground's texture is grass, in the same colour, because scan clumps are mostly gaps.
2. **Light the carpet as one surface.** Plants use an up-bent normal and a darker root.
3. **One green, shared with the ground.** Don't push a scan's "Tint": that's where neon came
   from.
4. **Scans near their own size.** Scales above about 2 turn them into sparse reeds.

How it's built:

- **Grass is geometry:** `make_grass.py` blades on `M_Blade`/`MI_Blade` (values in
  `oc_climb.BLADE_LOOK`).
- **Roadside:** grass weights are per 7 m vertex, so painting alone can't stop blades at the
  tarmac. `road_dist.png` holds the offset to the nearest road centre, and the blade, plant and
  prop materials fold any instance whose base is within "Road clear" of it down to its root.
- **Far canopy:** past about 40 m the Grass layer's ground tints and mottles toward the blades'
  colour ("Grass canopy start/span/share" on `MI_ClimbGround`).
- **Grass limit:** too many grass instances crashed the old laptop's editor (a radv GPUVM
  fault). Re-test it on this machine before treating it as a limit; it was never a visual
  budget.

## Crash rules (enforced in code; don't work around them)

These came from the old laptop. Keep the ones that protect data; re-test the size limits here.

- **One Unreal at a time:** check `pgrep -a UnrealEditor` first. Never kill an editor, except
  your own confirmed-hung run.
- Never rebuild the ground material while a landscape that uses it is loaded; the GPU resets.
- Never reload an open level (L_World or L_Hero); it segfaults.
- Do heavy work across frames with generators, and take stills from the editor viewport.
- A RAM killer acts at about 3 GB free.
- Skeletal PVE trees overflow the GPU skinning buffer, so use the static Nanite bakes
  (`oc.py static-trees`).

## Standing constraints

- **Git:**
  - Work in `/workspace/veloverse`, on branch `kanban/opencycle/unreal-cont` (the segments
    worktree is gone).
  - The editor reads the scripts there, so never edit or commit them during a build; use a
    worktree for longer work and `git merge --ff-only` it back when no build is running.
  - Commit only your own paths: `git add -- <paths> && git commit -m ... -- <paths>`.
  - Use Conventional Commits with scope `veloverse`, ending with
    `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
  - Never push, amend or bypass hooks.
- **Not yours:** leave `scripts/make_trial_world.py` and `scripts/trial_world.py` alone. Don't
  enable the Epic MCP plugin.
- **Lint and tests:** from `veloverse/`, with ruff and pytest from the flake's dev shell (`uvx`
  binaries don't start on NixOS):
  - `nix develop -c ruff check`
  - `nix develop -c ruff format` (line length 100)
  - `nix develop -c pytest -q scripts/test_oc.py`
  - `tests/run.sh` (the C++ tests)
- **Cloud:** none. The user dropped the Runpod pods and the R2 bucket (5 Dec); everything builds
  on this machine.
- **Credentials:**
  - The fal key is in `~/.config/opencycle/fal.key`.
  - The GitHub/ghcr token must never pass through Claude. Don't look for other credentials.
  - Never send the user's email anywhere.
- **Files:**
  - No stray .py files in `/workspace/ue`. Probes go in `<scratch>/<ticket>/qa`, temp files in
    the scratchpad.
  - Don't delete `/workspace/ue/out` without the user's OK; scratch cleanup only touches
    `OC_SCRATCH_ROOT`.
  - Downloaded files are untrusted: run Python on them with `-I`.
- **Shell:** foreground `sleep` is blocked. Never `pkill -f` a pattern that matches your own
  command.
- **Subagents:** only when the user asks.
- **Storybook:** https://claude.ai/artifact/UuLeEWcskoabDCuZceuLqb
  - Update it whenever the look changes. Read it with the Artifact tool first, then republish
    to the same URL.
  - Carry only the last 3–4 iterations: the current stills and changes at the top, then the
    two or three before it. Drop older ones entirely (no long history list).
  - Each version's stills go in a new `imgN/` folder; remove the folders of dropped versions.
