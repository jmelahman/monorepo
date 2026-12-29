# Veloverse: working notes for agents

Goal and cross-ticket rules for `veloverse/`. Detail lives in [.ai/engine-notes.md](.ai/engine-notes.md), the world plan in [.ai/world-plan.md](.ai/world-plan.md), upcoming work in `plans/` (gitignored, lives in `/workspace/veloverse/plans`), and version history in the storybook.

## The goal

**An immersive, lifelike world to cycle through.** Real places, not fantasy.

- **Skyrim is the bare minimum.** Aim for a AAA open-world environment: dense, lived-in, lit and composed.
- **Believe it's achievable.** UE5 has Nanite, Lumen, virtual shadow maps, PCG and Megascans-grade assets; a bad result means changing the approach, not the ambition.
- **Don't hold back for performance.** Build at full quality first; tune performance later.
- **This machine is yours alone** (moved here 12 Nov off the old laptop). Don't let old crash limits stop you: try the bigger build, and fall back only if it fails here.
- **Real places inspire it; games don't.** Take mood, colour and quality bar from game references, never copy their places, characters or art.

## What we're building: the hub world

One level, `/Game/World/L_World`: **Harbour Isle** (coast and harbour town, inspired by Chicago's 606/Lakefront Trail turning into Big Sur Highway 1 cliffs, guardrails and turnouts) with four islands on bridges — **Greenwood** (forest), **Vael** (mountain), **The Moor** (heath) and **Frostholm** (snow). `GRAPH_ROUTES` in [scripts/make_chain.py](scripts/make_chain.py) lists the rides; any set of islands forms a loop with no road ridden twice. See [.ai/world-plan.md](.ai/world-plan.md). `.ai/archive/` is history only; don't work from it.

**Roadmap (`plans/roadmap.md`, gitignored):** Workers on a board ticket skip the roadmap; the ticket note is the record. Otherwise, read it before reporting status or picking work; if it disagrees with git log or the queue, fix it first. Keep it current in the same sitting: re-date the title, rewrite stale entries instead of appending dated notes, move finished items to "Done" in one line, keep the next item at the top, and record open questions.

## User direction

- **Discretion:** "Please use your discretion when executing these features. I trust you."
- **Assets:** ask the user and another agent fetches them from fab.com (list in priority order). Never buy anything on Fab yourself.
- **Priorities:** fast iteration, real frames and **no crashes**.
- **Gemini is your teammate:** consult `scripts/gemini_review.sh` whenever a second opinion helps (stuck diagnosis, before a big change, or reading stills). Weigh its advice as a colleague's: test its ideas and say where you disagree.

## Unreal runs, builds and tests

- **Every Unreal job command uses the `vv` prefix**, from `veloverse/`:
  `kanban job submit --resource unreal -- nix run --offline .#vv -- bash scripts/grass_qa.sh after bench`.
  Without it there is no `/workspace/ue`. (`scripts/package_job.sh` runs on the host and calls `vv` itself.)
- **Every launch script sources [scripts/ue_env.sh](scripts/ue_env.sh):** sets `ulimit -c 0` (a core dump is ~20 GB), checks it runs inside `vv`, and exports a writable warm DDC (`/workspace/ddc`, then `${XDG_CACHE_HOME:-$HOME/.cache}/veloverse/unreal/ddc`; default `OC_DDC_MIN_MB=4000`, `0` builds a new one). Cold or read-only caches fail at once. New launch scripts must source it.
- **Worker Epic config:** when `~/.config/Epic` is read-only, [scripts/ue_config.py](scripts/ue_config.py) gives Unreal a private seeded `HOME` under `${XDG_CACHE_HOME:-$HOME/.cache}/veloverse/unreal` and removes it on normal exit; config changes are not copied back.
- **Job cleanup and slot check:** `vv` wraps kanban jobs in [scripts/job_run.sh](scripts/job_run.sh), which ends with `oc.py job-end` to close only the editor/processes that invocation started. Launch checks go through [scripts/editor_slot.py](scripts/editor_slot.py) (`OC_SLOT_WAIT`, default 120 s).
- **No routine releases:** the storybook is the QA channel. Package only when the user asks; see [Packaging](.ai/engine-notes.md#packaging).
- **Check C++ before queuing a job:** `scripts/syntax_check.sh` runs the engine's compiler from a worktree with no job or editor (under a minute; doesn't link; exit 2 means something wasn't checked).
- **One editor library for all worktrees:** every launch script calls `ue_library` ([scripts/ue_env.sh](scripts/ue_env.sh)), which rebuilds it first (39 s measured; allow up to 5 minutes in `--expect`) when [scripts/library_stamp.py](scripts/library_stamp.py) says it isn't this checkout's C++. New launch scripts must call it.
- **Compile C++ with `scripts/build_editor.sh`** (default 900 s limit, `-NoUBA`). Never call `Build.sh` directly. Both it and `scripts/package.sh` run `scripts/source_stamp.sh` first so worktrees don't reuse another checkout's generated headers.
- **Time limits on every long command:** use `timeout N`, `--timeout` (`oc.py`), or `OC_TIMEOUT` (`ride_test.sh`) at ~2× expected time, never open-ended. When starting a background job, state how long it should take; if overdue, read its log tail before stopping your own confirmed-hung run.
- **Iterate smart:** batch ready fixes (lint, commit, merge first); use the cheapest test (`oc.py render-test` or `look` before full `build-level`); diagnose with `probe`, `look` or an offline script in scratch before rebuilding; fix tooling when a step fails or repeats and note it in [.ai/engine-notes.md](.ai/engine-notes.md).

## Scratch output

**Ride captures:** `scripts/ride_test.sh` (also used by `capture_spots.sh`) captures first-person by default; pass `-RideView=2` for chase view.

Put stills, ride/coast frames, trailer clips, probes and QA logs in shared scratch outside worktrees:

    ${OC_SCRATCH_ROOT:-/workspace/ue/scratch}/<ticket>/<area>/...

- On the host without `/workspace/ue`, the default root is `$(bash scripts/cache_dir.sh)/scratch`.
- `OC_SCRATCH_TICKET` overrides the ticket key (default: last path segment of the current git branch). Explicit `OC_STILLS`, `OC_OUT` and `--out` still override.
- Only committed review stills belong in `veloverse/out/` (`asset-pass/`, `bike-variants/`, `qa/test_levels/`). Don't put trials or probes in `veloverse/out/qa/`.
- To keep files past 24 hours, run `touch <scratch>/<ticket>/.keep`. See [Scratch cleanup](.ai/engine-notes.md#scratch-cleanup) for caps and prune rules.

## Crash rules (don't work around them)

Some originated on the old laptop; keep those protecting data and re-test size limits here before raising them.

- **One Unreal at a time:** check with `scripts/editor_slot.py` or `pgrep -a UnrealEditor` (`pgrep -x` misses `UnrealEditor-Cmd`). Never kill an editor except your own confirmed-hung run.
- Never rebuild the ground material while a landscape that uses it is loaded (GPU resets).
- Never reload an open level (`L_World` or `L_Hero`; segfaults).
- Do heavy work across frames with generators, and take stills from the editor viewport.
- A RAM killer acts near 3 GB free (`oc_server.py` holds queued jobs below 6 GB free, except restarts).
- Skeletal PVE trees overflow the GPU skinning buffer; use static Nanite bakes (`oc.py static-trees`).

## Standing constraints

- **Git:** follow the root [AGENTS.md](../AGENTS.md) (stay on current branch, commit only your paths, never push/amend/`--no-verify`). Use Conventional Commits with scope `veloverse` and your own model's `Co-Authored-By` line. Because the editor reads `/workspace/veloverse`, never edit or commit scripts there while a build is running.
- **Not yours:** leave `scripts/make_trial_world.py` and `scripts/trial_world.py` alone. Don't enable the Epic MCP plugin.
- **Which Python to use:**
  - `nix develop -c python3` (numpy, scipy, pillow, shapely, pytest, playwright) for scripts, checks and tests.
  - `uv`'s own Python doesn't start on NixOS, and `vv`'s `python3` has no numpy (use `vv` only to launch Unreal sandbox scripts).
  - Blender's Python is wrapped inside `nix develop`; Unreal's embedded Python runs editor scripts via `oc.py`/`ue_run.sh`.
  - Website screenshots: `nix develop -c site-shot docs/index.html OUT.png 1440x900` (or `python3 scripts/site_shot.py`; headless Chromium from nixpkgs, local files only).
- **Lint and tests:** run from `veloverse/` inside `nix develop`:
  - `nix develop -c ruff check`
  - `nix develop -c ruff format --check` (line length 100 in [ruff.toml](ruff.toml))
  - `nix develop -c pytest -q scripts/test_oc.py`
  - `./tests/run.sh` runs both engine-free groups; select `cpp` (~2 min) or `scripts` / `shell` (~3 min).
  - Run long suites or `scripts/syntax_check.sh --all` in the background with a log and exit marker: `(timeout 8m ./tests/run.sh; echo "exit=$?") >"$LOG" 2>&1 &`.
  - A new test that needs numpy starts with `np = pytest.importorskip("numpy")`: the commit hook runs without numpy.
- **Cloud:** none (Runpod and R2 dropped 5 Dec); everything builds on this machine.
- **Credentials:** fal key is in `~/.config/opencycle/fal.key`. Never pass the GitHub/ghcr token through the agent, don't look for other credentials, and never send the user's email anywhere.
- **Files:** no stray `.py` files in `/workspace/ue` (probes go in `<scratch>/<ticket>/qa`). Don't delete `/workspace/ue/out` without the user's OK. Run Python with `-I` on downloaded files.
- **Shell:** foreground `sleep` is blocked. Never `pkill -f` a pattern that matches your own command.
- **Subagents:** only when the user asks.

## Specialized docs (read when your task touches them)

- **World generation, `oc.py` hub commands, riding:** [Building the world](.ai/engine-notes.md#building-the-world)
- **Fast single-biome visual checks (`snow`/`gravel`/`street`):** [Small test levels](.ai/engine-notes.md#small-test-levels) — never run `rebuild-ground` or `road-look` on a test `OC_LEVEL` (materials are shared).
- **Queue (`oc_queue.sh`), `oc_watch.sh`, `step_review.sh`, build/OOM gotchas:** [Build queue and monitoring](.ai/engine-notes.md#build-queue-and-monitoring) and [Builds and the editor](.ai/engine-notes.md#builds-and-the-editor)
- **Evaluating stills, look references, Gemini review:** [Judging the look](.ai/engine-notes.md#judging-the-look)
- **Grass, plants, blades, road fold, vegetation rules:** [Grass and plants](.ai/engine-notes.md#grass-and-plants)
- **New Fab downloads:** [Importing Fab assets](.ai/engine-notes.md#importing-fab-assets)
- **Scratch retention and pruning:** [Scratch cleanup](.ai/engine-notes.md#scratch-cleanup)
- **Packaging a release (only on request):** [Packaging](.ai/engine-notes.md#packaging)
- **Updating the storybook after a look change:** [Storybook](.ai/engine-notes.md#storybook)
- **Windows builds / user graphics guide / release notes:** [.ai/windows-build.md](.ai/windows-build.md), [.ai/graphics-guide.md](.ai/graphics-guide.md), [.ai/release-notes.md](.ai/release-notes.md)
