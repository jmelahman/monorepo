# Research: continuous coastal guardrails on uneven terrain

## Question

Why do the Big Sur coastal guardrails in `scripts/make_features.py` (`pch_coast`, around line
5610) break into non-contiguous runs, large gaps and 1–2 panel orphans? More importantly, how is
continuous barrier placement normally solved in road/game/procedural tools, what concrete change
fits this codebase, and what cheap checks and fixed-camera stills let the user validate the result
in minutes?

This is a read-only report: no generator code was changed. All numbers below were computed
offline from the already-generated `ride_hub` data (`height.r16`, `weights.npz`, `world.json`,
`routes.json`, `graph.json`) without running Unreal or the world generator. Replaying the current
`pch_coast` decisions reproduced the existing `features.json` exactly: **8,335 rail panels and 12
turnouts**.

## Context

### What `pch_coast` does today

`road.line` is the default ride's 1 m centreline (`routes.json["island"]`, 73,967 points).
`pch_coast` visits every third point, `range(30, n - 30, 3)`: **24,636 candidate sample stations**,
about 3 m apart. A rail panel is 3.45 m long, so adjacent accepted samples overlap by about 0.45 m
(`make_features.py:5752`). The rail sits `RAIL_OUT = 3.65` m seaward of the centreline
(`make_features.py:2069`), and its height is currently:

```python
on_road = abs(gz - (pz - 0.15)) < RAIL_FOLLOW  # RAIL_FOLLOW = 1.5 m
z = (pz - 0.08 if on_road else gz) - 0.04  # pz = road centreline z, gz = ground at rail
```

The placement is a per-station `if/continue` filter. There is no global notion of a "run" while
the loop runs, so any single skipped station cuts a run, and a run that happens to have only 1–3
stations around the skip is left as an orphan.

### Reproduced skip counts

In priority order, the 24,636 stations are consumed as follows:

| Outcome | Stations | Notes |
| --- | ---: | --- |
| Harbour exclusion (`hypot(px-hx, py-hy) < 1550 m`) | 998 | Chicago/Lakefront zone |
| Biome not in `meadow`, `forest`, `heath` | 9,270 | mountain 4,941; snow 3,998; town 331 |
| `pz < 5.5` | 1,511 | low coastal / sea-level stretches |
| `inland > 135` | 3,899 | interior stretches |
| `gz < 4.0` | 329 | all inside broad non-coastal/alpine stretches; none creates a rail-to-rail gap |
| `road.dist(gx, gy) < RAIL_OUT - 0.6` (3.05 m) | 238 | **main source of local gaps and orphans** |
| Rail suppressed within 12 m of a turnout (`turnout_12m`) | 44 | 12 exclusion bands / 12 turnouts |
| Turnout itself (`continue`) | 12 | k = 2,427 … 7,875, spaced 450 m |
| **Rail panels placed** | **8,335** | 99.2% `on_road` |

`road.dist` is not harmless here. `Road.__init__` (`make_features.py:575-614`) builds its KD-tree
from the driven line, `extra` raw road edges, every route, **and raw `hub/graph.json` edges
densified to ≤ 2 m**. Those representations are not geometrically identical: the raw graph edge
can be offset in plan and, because it is not the detailed road profile, in z too. At `k = 5787`
(`px,py,pz = 2124.75, 7109.0, 13.92`):

- the candidate rail point is exactly `3.65 m` from its own centreline;
- `road.dist(gx, gy)` returns **2.956 m**, because a raw graph edge (`URB_W`–`BIGSUR`, z ≈ 16.70)
  lies about 0.85 m closer to that point than the driven line (z = 13.92);
- therefore the `road.dist < 3.05` test rejects an otherwise valid rail station.

This is a registration/threshold false positive, not a real road conflict: **181 of the 238
`road.dist` skips are bounded by rail panels within 15 m**, and 97 of the 142 inter-run gaps are
exactly one skipped station (6 m first-to-first panel spacing, leaving ~2.55 m uncovered between
the 3.45 m panels). `road.dist` accounts for **117 pure gaps**, plus 2 mixed with turnouts and 1
mixed with `inland > 135`; i.e. **120 of the 142 gaps** touch it.

### Resulting run and gap statistics (current code)

- **143 runs**, 8,335 panels.
- Run length in panels: min **1**, median **13**, mean **58.3**, max **731**.
- Runs shorter than 4 panels: **48 runs (33.6% of runs)**: 16 × 1-panel, 21 × 2-panel, 11 ×
  3-panel — **91 orphan panels (1.1% of all panels)**. The remaining 95 runs (≥ 4 panels) contain
  8,244 panels.
- Inter-run gaps (142): 117 pure `road.dist`, 10 pure turnout gaps (12 turnouts, 10 separate
  gaps; 2 turnouts overlap `road.dist`), 7 `pz < 5.5` gaps (1,387 skipped stations), 4
  `inland > 135` gaps (3,894 stations), and 1 broad alpine/non-coast gap (9,268 stations).
- Gap histogram (centre-to-centre along the road, metres): 0–3: 0; 3–10: **97**; 10–30: **30**;
  30–100: 4; 100–300: 1; ≥300: 10. Median gap = **6.0 m**, p75 = 12.0 m, p90 = 40.5 m, max
  = 27.8 km (the gap across the non-coastal part of the Grand Tour).

The regional conditions (`pz < 5.5`, `inland > 135`, biome, harbour) make only a handful of long
gaps and are expected boundaries, not the orphan problem. **Almost all small gaps and orphans are
created by the noisy `road.dist` test being evaluated independently at every 3 m station.**

### The second structural problem: beam height on uneven ground

`on_road` does not skip a panel; it chooses between road height and ground height. Of the 8,335
placed panels:

- **8,267 are `on_road`** (99.18%); only **68 (0.82%) are off-road**;
- `abs(gz - (pz - 0.15))` over placed panels: median 0.007 m, p95 0.041 m, p99 1.263 m, **max
  5.739 m**;
- the vertical jump between adjacent placed panels has p99 = 0.241 m but **max 5.247 m**;
- examples: `k = 67314–67449` (road z ≈ 31–33 m, rail ground gz ≈ 27–31 m), `k = 26520`
  (road 10.8 m, ground 9.0 m), `k = 54330` (road 12.2 m, ground 6.8 m).

Those off-road panels drop the beam onto the terrain while still using `road_pitch` for pitch.
That produces the remaining visible step/snag: the beam follows the road on most panels, then
suddenly sits metres lower on a steep shoulder. The fix for this is orthogonal to run filtering
(see the options and recommendation).

### Fence dedup and wall suppression are not causing rail gaps

- `make_world_level.py:1119-1122` sets `RAIL_SHORE = 140.0`. In `field_fences`
  (`make_world_level.py:1210`), `coastal = shore_at <= RAIL_SHORE` suppresses **fences** on the
  seaward side of coastal roads. This is deliberately slightly wider than guardrail's `inland >
  135` limit so a fence cannot stand beside a guardrail; it never removes guardrails and does not
  affect the pch loop.
- The "never double up" check near `make_features.py:4117` builds a `barrier_tree` from already
  placed guardrail/fence items and is used only by `roadside_dressing` to reject **dry-stone
  walls** within 8.5 m of a barrier (`make_features.py:4153`). `pch_coast` is called before
  `roadside_dressing` in `main()` (`make_features.py:6748` vs `6758`), so the wall dedup sees
  the rails, not the reverse. It does not create rail gaps or orphans.

## How it is usually solved

### 1. Decide runs over the whole alignment first, then place geometry

Road/games tools separate **warrant/eligibility evaluation** from **mesh emission**:

1. evaluate the whole road polyline into candidate stations and hard/soft exclusions;
2. split the alignment into accepted intervals/runs in a pre-pass;
3. apply minimum-run and gap-bridging rules to those intervals;
4. only then emit a continuous spline/sweep or tile per run.

Unreal's PCG Spline Sampler is exactly this pattern: it samples points along a spline with uniform
or adaptive spacing, and downstream PCG nodes/grammar rules decide which pieces become rails,
posts, gates or breaks along the spline. Epic's PCG shape-grammar fence generator takes a spline
and grammar rules for "fence run", "gate" and "post", so edits to the spline reflow whole runs
rather than leaving isolated pieces. Houdini uses the same pipeline: `Resample` turns a road
curve into evenly spaced samples/length, `Orient Along Curve` or explicit `up`/tangent attributes
define a stable frame, and `Sweep` / copy-to-points emits geometry along the chosen intervals
after run-length filtering.

Sources: Unreal PCG node reference, PCG shape grammar fence generator, Houdini Resample/Sweep/
Orient Along Curve (see Sources).

### 2. Hysteresis, gap bridging and a minimum run length

Real road practice and procedural tools both avoid short isolated runs and tiny mid-run holes:

- **Gap bridging / hysteresis:** instead of closing a run on the first failed sample, require
  `K` consecutive failures (or a minimum hole length) to break a run; backfill short soft holes.
  A one-sample hole is usually a sampling/threshold wobble, not a design decision.
- **Minimum run length:** after runs are formed, drop runs shorter than a minimum number of
  connected panels. This is the user's suggested 4-panel minimum; it is also the direct analogue
  of highway rules that discourage short barrier lengths and short gaps.
  - Montana DOT's Length of Need training: "Short runs of barrier have limited value and should
    be avoided. Generally, a barrier should have at least 100 feet of standard rail section
    exclusive of terminal sections."
  - PennDOT Pub. 652: "Consider eliminating short lengths of guide rail since these sections are
    often more undesirable than no barrier at all. Avoid short gaps between guide rail
    installations…"
  - KYTC's guardrail guidance cites a minimum guardrail installation of 200 feet including end
    treatments (state-specific; the exact number varies, but the principle is universal).
  - For this game, 4 panels (roughly 12 m of panel coverage on a 3 m pitch) is a reasonable
    visual floor; 100 ft in the real world is ~10 panels at the same pitch, so 4 is deliberately
    a game minimum. If stills still show abrupt ends, tune the constant up (6–8) rather than
    adding per-site exceptions.

### 3. Real highway practice: length of need and end terminals

Highway barrier layout first determines **where** a barrier is needed using length of need from the
hazard, runout length and flare rate (AASHTO Roadside Design Guide; FHWA Federal Lands Highway
Barrier Guide formula `X = LA + (b/a)(L1) - L2`). Then the barrier is laid out as a continuous run
between proper end treatments, not as independently sampled decorative panels. FHWA guidance notes
that length of need normally begins about 12.5 ft from the terminal's beginning, and end
treatments have flared, buried/turned-down or energy-absorbing variants; grading around a terminal
must be smoothly transitioned so the end is traversable. A run whose ends are just cut off looks
as wrong as an orphan run.

For the game, the practical takeaway is:

- determine one run per accepted road interval over the whole polyline;
- give every kept run proper start/end treatment (even a simple flared/buried or capped terminal
  panel) instead of an arbitrary cut;
- never leave a 1–3 panel fragment with two abrupt ends.

### 4. Spline-mesh / deformed guardrail that follows the road profile

Rigid panels with per-sample yaw/pitch are fine for straight-ish sections, but the robust game
solution is a deformed mesh/sweep along the road line:

- Unreal's `USplineMeshComponent` deforms a static mesh between start/end transforms and
  tangents; a beam section can follow a road spline/grade smoothly instead of stepping through
  disconnected rigid placements.
- Houdini's `Sweep` orients a cross-section along a curve and lets `up`/roll/pitch follow the
  path; Houdini's Resample/Curve U attributes provide consistent spacing and UVs.
- The beam elevation should come from the **smooth 3D road profile** (`line[:, 2]` plus a fixed
  beam offset), not from `g.z()` at the shoulder. That is the same axis as the road's vertical
  curve and grade. In this codebase, that means computing beam `z` from `pz` and `road_pitch`
  across the whole run, with no `on_road`/`gz` fallback.

### 5. Posts extend to terrain while the beam follows the road grade

On real fill slopes, posts are driven/embedded to a required depth and the visible post height
varies; the rail line still follows the design grade (AASHTO/FHWA standard drawings show the
rail/groundline relationship on fill slopes). In a procedural scene the same separation is the
key rule:

- **beam**: continuous, fixed offset above the road profile along the run;
- **posts**: sampled at panel joints/regular spacing, extended downward to `g.z(gx, gy)` (or
  `g.surface(gx, gy)`) minus an embed depth; lengthen the post when the terrain drops away (or
  add a short extension/skirt below the standard post) rather than lowering the beam;
- never switch the beam from road height to ground height when `gz` diverges — that creates a
  step at the exact spot the terrain is uneven.

This directly fixes the 68 off-road panels and the 5.2 m adjacent-panel jumps without making the
rail look like it is floating: the beam stays level with the road, and a longer visible post/embed
absorbs the ground drop.

## Options compared

| Option | What changes | Pros | Cons | Effort / risk |
| --- | --- | --- | --- | --- |
| **A. Minimum-run post-filter only** | Collect current per-`k` placements, group into runs by k-step, drop every run `< 4` panels (and perhaps keep the existing geometry code unchanged). | Trivial (~20 lines), immediately satisfies "never shorter than 4 connected panels"; removes 48 orphan runs / 91 panels (1.1% of rails) with almost no visual change. | Leaves all 118 remaining gaps (including the 120 `road.dist`-affected gaps) and all 68 off-road height jumps; dropping orphans can even widen holes. Does not address uneven-terrain beam placement. | Very low effort; very low risk, but only a cosmetic floor, not a continuity fix. |
| **B. Run-based planner + honest road clearance + bridge short holes + road-profile beam (recommended)** | Pre-pass over the whole `line` forms candidate runs; replace `road.dist` in `pch_coast` with a built-road-lines-only clearance query (or exclude raw `graph.json`/raw edges); bridge short soft holes; drop runs `< 4` panels; emit panels at road-profile z with posts extended to terrain. | Fixes the actual cause: simulated removal/bridging of isolated `road.dist` holes collapses **143 runs → 34**, restores 153 panels, and leaves **0 orphan runs**; min-run rule is still enforced for genuine short stretches; road-grade beam removes the 68 off-road drops / 5.2 m steps; keeps existing kit/asset and fast iteration. | Needs a careful pre-pass so RNG order and deterministic scenery stays the same; requires deciding post extension/skirt visuals in the kit; still uses discrete panels rather than a truly deformed continuous beam (overlap masks most joints, but a future spline pass is cleaner). | Low–medium effort; low–medium risk. Best value for the ticket. |
| **C. Per-run deformed beam (SplineMesh/glTF strip) + separate terrain posts + end terminals** | Same run planner as B, then generate each accepted run as one continuous spline/sweep mesh along the road-offset 3D polyline; place post meshes at regular intervals extending from beam to `g.z`; add flared/buried terminal caps at run ends. | Eliminates panel seams, stair-stepping and height flips completely; closest to AAA/pro road tool workflow; end terminals read professionally. | New mesh/import or Unreal SplineMesh actor wiring, UV/material work, more complex collision/LOD handling; longer feedback loop than instancing existing rail kit; touches editor-side pipeline. | Medium–high effort; medium risk. Best as the follow-up structural upgrade once B's run plan is in place. |
| **D. Flatten a coastal shoulder corridor in the terrain** | Change `make_world_level`/`make_chain` height shaping to flatten a strip around coastal roads so `gz ≈ pz` along the rail. | Existing placement code behaves more consistently; perhaps improves shoulder readability too. | Requires regenerating landscape/weights/heights and all L_World build steps; changes the desired Big Sur cliff/steep terrain character; does not fix the per-station `road.dist` false positives or the lack of run filtering; slowest validation loop. | High effort/risk; rejected for this visual problem. |

## Recommendation

**Adopt Option B now**, with three parts kept as explicit constants/functions so Option C can
replace only the mesh emitter later:

1. **Run planner over the whole polyline (before emitting any rail).**
   Make a pure pre-pass that evaluates every `k in range(30, n - 30, 3)` and stores candidate
   station data `(k, x, y, pz, yaw, side, road_pitch, gz)` plus a validity reason. Do this
   **without consuming `rng`**, or keep the existing loop's RNG calls in the same order, so the
   coastal cliffs/boulders/signs and their stills do not re-roll (the existing loop consumes `rng`
   for cut cliffs, boulders and signs; changing that order would invalidate A/B stills).
   Place turnouts in a separate deterministic pass (same conditions: `pz > 9.0`, max 12, 450 m
   spacing, `tz2 > 7.5`, `road.dist(tx2,ty2) > 7.6`), then mark stations within 12 m of a turnout
   as excluded.

2. **Fix the clearance check and add hysteresis + minimum run length.**
   - Add a route-lines-only distance query (e.g. `Road.dist_route(x, y)` over
     `routes.json["routes"]` / the built `line` KD-tree, **excluding** raw `graph.json` and raw
     `extra` edge duplicates) and use it in `pch_coast` for the `RAIL_OUT - 0.6` test. Keep
     `Road.dist` unchanged for rocks/walls/other props unless separately validated. At the
     example `k = 5787`, this removes the false 2.956 m hit because the driven line is 3.65 m
     away.
   - Define `MIN_RAIL_PANELS = 4` and `GAP_BRIDGE_K = 2` (or 3; ~6–9 m of soft hole). When
     splitting the boolean mask, only close a run after `RUN_BREAK = GAP_BRIDGE_K + 1`
     consecutive invalid stations, and fill stations whose *only* failure is the soft
     `road.dist`/clearance check. Never bridge hard failures: biome, `pz < 5.5`, `inland > 135`,
     `gz < 4`, or turnout band. Then discard every resulting run with `< MIN_RAIL_PANELS`
     stations. (Simulated on current data: soft `road.dist` holes of ≤ 3 samples bounded by
     rails are 153 panels; treating them as placeable gives 143 → **34 runs**, all ≥ 4 panels,
     0 orphans, 8,488 panels. Real implementation should produce the same or fewer gaps because
     the route-only clearance removes most false hits outright.)
   - Consider `MIN_RAIL_PANELS = 6–8` only if stills still read as stubby; 4 is the requested
     floor. Add a small `terminal` treatment at the first/last panel of each kept run if the kit
     has a flared/buried end variant.

3. **Make the beam follow the road profile, not the ground.**
   Replace:
   ```python
   (pz - 0.08 if on_road else gz) - 0.04
   ```
   with a single beam rule based on the road, e.g.
   ```python
   RAIL_DZ = -0.12  # same as current accepted-road placement: (pz - 0.08) - 0.04
   beam_z = pz + RAIL_DZ
   ```
   and always pitch from `road_pitch` as today. Keep `gz` only for the post base:
   - if `beam_z - gz` is within the kit's normal post allowance, place as now;
   - if terrain drops below it (the 68 off-road cases, up to ~5.7 m), extend the post / add a
     buried post extension down to `g.z(gx, gy) - embed`; if terrain rises into the rail, keep
     the beam at road height and let the post sit in the bank.
   This changes 0.8% of panels' placement rule but removes the visible jump-at-terrain bug. If
   the rail kit mesh has posts baked in and cannot be lengthened cheaply, use Option C's
   SplineMesh/beam-strip next; do **not** return to the ground-height fallback.

4. **Keep `pch_coast`'s deterministic output ordering.**
   Emit the planned rail items in run order with the existing `ms_rails[rails % len(ms_rails)]`
   alternation, and leave `out.add`/RNG calls for cliffs, boulders and signs in their original
   order so only rail placement changes between before/after stills. `taken` is not currently used
   by `pch_coast`, so no allocation logic depends on rail placement.

**Why not Option C first?** B is two orders of magnitude less invasive, directly fixes the measured
orphans/gaps, and gives the user a fast before/after validation loop. Once B's run plan is proven
in stills, replacing the per-panel emitter with a continuous spline/sweep (C) is a clean follow-up
with the same run intervals.

## Validation plan

### 1. Cheap offline metrics (seconds, no Unreal)

Add (or run ad hoc in `out/qa`) a small script that reads the generator's output only:
`$OC_SRC/features.json` plus `$OC_SRC/routes.json` and `$OC_SRC/info.json` / `height.r16` if
needed. Identify rail items in `features.json` where:

- group is `PCHCoast`; and
- mesh key contains `xb1icckdw` (the two modular guardrail variants).

Project each item centre `(x / 100, y / 100)` to the nearest station on `routes.json["island"]`
(1 m samples), sort by station, and group consecutive items into runs where station gap is ≤ 4.5 m
(3 m pitch plus tolerance). Emit JSON and check these gates:

| Metric | Current baseline | After-fix gate |
| --- | ---: | ---: |
| Rail panels | 8,335 | ~8,300–8,500 (must be reported) |
| Runs | 143 | report; expect ~34 after clearance+bridge |
| Min run (panels) | 1 | **≥ 4** |
| Median run (panels) | 13 | ≥ 13 (report) |
| Runs < 4 panels | 48 (16/21/11 by 1/2/3) | **0** |
| Orphan panels | 91 | **0** |
| Inter-run gaps histogram | 0–3:0, 3–10:97, 10–30:30, 30–100:4, 100–300:1, ≥300:10 | no 3–10 m single-hole cluster beyond genuine turnouts; report all bins |
| Max `abs(rail_z - pz)` (beam-road vertical error) | 5.74 m | **≤ 0.25 m** (all panels on road profile) |
| Off-road panels by current rule (`abs(gz-(pz-0.15)) >= 1.5`) | 68 | **0** (or explicitly post-extended; report `max(pz - gz)` for post length) |
| Max adjacent-panel Δz within a run | 5.25 m | **≤ 0.35 m** and no jump from `gz` fallback; compare `(z2-z1)` vs `(pz2-pz1)` |

Also produce a **top-down PNG**, e.g. `out/qa/coast_rails_topdown.png` (matplotlib or PIL):

- grey polyline = `routes.json["island"]` (or coastal subsets);
- green dots/lines = runs ≥ 4 panels, red = runs < 4 panels, orange/yellow = gap endpoints;
- annotate panel count per run or gap length; save the baseline and after-fix images side by side.

This script can run in seconds against the cached `ride_hub` outputs; it should be the default
gate in the implementation ticket. For unit-level safety, extract the planner as a pure function
`plan_rail_runs(stations, min_panels=4, bridge_k=2)` and add tests to `scripts/test_oc.py`:
synthetic 1–3 panel runs are dropped; a one/two-sample soft clearance hole bridges; a hard
`pz < 5.5`/turnout gap does not; kept runs always have ≥ 4 panels; beam z equals road z + constant.

### 2. Progress-tab stills (fixed cameras and captions)

Use the same `--shots` names, same order and same eye/target for before and after (the first view
in a session renders brighter, so keep ordering identical). Add these deterministic views with
fixed captions rather than letting a camera pick the first turnout dynamically:

1. `feat_pch_coast` — existing overview at the first turnout, caption
   **"Big Sur coast guardrails — overview, first turnout (k≈2427)"**.
2. `feat_coast_rails_gaps` — eye `line[k-26] + 1.8 m`, target `line[k+20] + 0.8 m` at
   `k ≈ 5790` (current eye ≈ `(2123.5, 7083.2, 15.6)`, target ≈ `(2119.0, 7128.1, 15.0)`),
   caption **"Coast guardrails — road.dist gap cluster (k≈5790)"**. This is the densest cluster
   of 1–3 panel orphans; baseline shows the small gaps/orphans.
3. `feat_coast_rails_grade` — same construction at `k ≈ 67320` (eye ≈
   `(7120.5, 317.1, 32.2)`, target ≈ `(7085.2, 346.6, 32.9)`), caption **"Coast guardrails —
   embankment height mismatch (k≈67320)"**. Baseline shows off-road panels dropping ~4 m below
   the road.
4. `feat_coast_rails_end` — same construction at `k ≈ 2625` (eye ≈
   `(844.5, 4995.2, 17.8)`, target ≈ `(835.9, 5040.0, 17.3)`), caption **"Coast guardrails —
   single-panel orphan (k≈2625)"**.

Shoot full-resolution crops of the foreground as `AGENTS.md` requires, compare the same
before/after crop stacks, and attach the four stills to the Progress tab with these exact
captions. `ride_01_the_coast` / `ride_06_the_coast` can be attached as broader context but are
not a substitute for the fixed-camera views above.

## Sources

- Local code: `scripts/make_features.py` (`RAIL_OUT`, `RAIL_FOLLOW` at 2069–2070; `pch_coast`
  5610–5770; `roadside_dressing` 4117–4155; `main` order 6748–6758), `Road` 575–614,
  `scripts/make_world_level.py` (`RAIL_SHORE`, `field_fences` 1119–1210).
- AASHTO Roadside Design Guide, 4th edition (length of need, barrier placement/terminals):
  https://publicworks.omaha.gov/wp-content/uploads/2024/12/AASHTO-Roadside-Design-Guide-2011-with-2012-and-2015-errata.pdf
  and errata: https://downloads.transportation.org/Errata-RSDG-3.pdf
- FHWA, Frequently Asked Questions: Barriers, Terminals, Transitions, Attenuators, and Bridge
  Railings (length of need starts ~12.5 ft from terminal; terminal types):
  https://highways.dot.gov/safety/rwd/reduce-crash-severity/frequently-asked-questions-barriers-terminals-transitions-attenuators-and
- FHWA Federal Lands Highway Barrier Guide (length-of-need formula, barrier selection, terminal
  grading):
  https://highways.dot.gov/sites/fhwa.dot.gov/files/docs/federal-lands/resources/highway-safety/12791/flh-barrier-guide.pdf
- FHWA Standard Drawing 617-21 (W-beam guardrail on fill slopes; rail/groundline):
  https://highways.fhwa.dot.gov/federal-lands/std-drawings/Std617-21.pdf
  and 617-19 (guardrail length of need):
  https://highways.fhwa.dot.gov/federal-lands/std-drawings/Std617-19.pdf
- New Hampshire DOT, Roadside Safety Field Guide (flared terminals, length of need, flare rates):
  https://dot.nh.gov/sites/g/files/ehbemt811/files/inline-documents/nhdot-hwy-barrier-pk-guide-03122024.pdf
- Montana DOT Designer Training, Length of Need (short runs have limited value; generally at least
  100 ft of standard rail exclusive of terminals):
  https://mdt.mt.gov/other/webdata/external/cadd/rsh/MDT_Designer_Session_6-Length_of_Need.PDF
- PennDOT Publication 652, Highway Design (eliminate short guide-rail lengths; avoid short gaps):
  https://pa.gov/content/dam/copapwp-pagov/en/penndot/documents/public/pubsforms/publications/pub%20652.pdf
- Kentucky Transportation Center knowledge portal, Guardrail (state minimum length example,
  200 ft including end treatments):
  https://kykp.gov/knowledge-portal/articles/guardrail/
- Unreal Engine `USplineMeshComponent` (mesh deformed along a spline between start/end
  positions/tangents):
  https://dev.epicgames.com/documentation/unreal-engine/API/Runtime/Engine/USplineMeshComponent
- Unreal Engine PCG Framework Node Reference (Spline Sampler / sampling along splines):
  https://dev.epicgames.com/documentation/unreal-engine/procedural-content-generation-framework-node-reference-in-unreal-engine
- Epic Games, Using Shape Grammar With PCG in Unreal Engine (spline fence generator with
  grammar rules for posts, sections and gates):
  https://dev.epicgames.com/documentation/unreal-engine/using-shape-grammar-with-pcg-in-unreal-engine
- SideFX Houdini documentation: Resample SOP
  https://www.sidefx.com/docs/houdini/nodes/sop/resample.html ; Sweep SOP
  https://www.sidefx.com/docs/houdini/nodes/sop/sweep.html ; Orient Along Curve SOP
  https://www.sidefx.com/docs/houdini/nodes/sop/orientalongcurve.html
