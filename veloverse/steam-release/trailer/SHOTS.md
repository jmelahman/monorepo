# Veloverse v1.1 Steam Gameplay Trailer — Shot List (`SHOTS.md`)

**Status:** Captured, inspected, and cut (26 Dec) — final MP4 at `steam-release/trailer/veloverse_steam_1080p.mp4` (1920×1080, 30 fps, 59.97 s, 8,827 kbps total, 63.1 MB; `ffprobe.txt` and `contact-sheet.jpg` attached to ticket).
**Target deliverable:** `veloverse/steam-release/trailer/veloverse_steam_1080p.mp4` (not captured yet).
**Target spec (Steam):** 1920×1080 MP4, **30 fps** (matching capture rate — no frame-doubling), H.264 High (`yuv420p`), **9,000 kbps target / 6,500 kbps min / 14,000 kbps max** (comfortably above Steam's 5,000 kbps floor), AAC stereo 48 kHz 256 kbps, **60.00 s** (exact 24 bars at 96 BPM). All ages.
**Music:** `canopy_pause_take1.wav` ("Canopy Pause", Suno paid Pro plan, 2026-12-24, 77.20 s, 48 kHz stereo, **96 BPM** = 2.500 s/bar, 1.250 s half-bar, first beat at `0.115 s`). Already the game's start-screen theme — chosen by the user for its warm, all-acoustic, non-synth feel (`docs/audio/suno-tracks.md`).

---

## Audit of existing `docs/media/teaser-1080p.mp4`

| Field | Value |
| --- | --- |
| File | `docs/media/teaser-1080p.mp4` (19,111,233 bytes / 18.2 MB, 8 Dec 2026) |
| Format | 1920×1080, H.264 High `yuv420p`, 60 fps, 30.43 s |
| Bitrate | 4,844 kbps video + 166 kbps AAC stereo 48 kHz = **5,023 kbps total** (barely above Steam's 5,000 kbps floor) |
| Music | `Nocturnal Pulse.wav` (146.3 BPM synth-forward track; superseded by the user's organic acoustic direction) |
| Why none is reused | Captured 5–8 Dec before: new female/male rider bodies and bikes (endurance, gravel, TT), kit page defaults, wet tyre spray, configurable power panel & 3 s power, weekly/monthly goals, Canopy Pause music, Frostholm black-patch/root-disc fixes (#1302), lighthouse relocation & foundations (#1266), near-rider grass thickening, and RoboPacer cadence fixes. Opening was a dark wheel-only fade-in with no HUD (fails muted autoplay), and only 1 of 12 shots (~15% runtime) showed the HUD. |

Per the ticket, `docs/media/teaser-1080p.mp4` is **left untouched** until the user approves the new cut.

---

## Taste & framing rules applied

- **World first (user note, 25 Dec 23:08):** Landscapes, roads, water, bridges, cliffs, trees, snow, weather and light lead every frame.
- **Rider small or from behind, no face close-ups:** Every shot uses chase view (`-RideView=2`), wide rear/three-quarter tracking (`-RideCine=track,...`), cockpit/handlebars view (`-RideView=1`), or drone. Zero front-facing or close-up rider angles.
- **No menus, settings, or stats pages:** Matches the user's 5 Dec feedback on teaser v3. In-ride HUD, bike computer, power panel, and structured workout bar carry the UI story.
- **First 10 s work without sound:** Shot 01 opens immediately (no fade from black) on live Harbor Isle Lakefront gameplay with full HUD and *"Ride a whole world from home."* Shot 02 sweeps across the West Bridge with a RoboPacer pack from behind, **HUD ON**, and *"Five regions. One open road."* Both are instantly legible muted in Steam autoplay.
- **Caption safe zone (verified on `steam-release/screenshots/02-robopacers-bridge.png`, 2560×1440):** `story_pos="upper"` renders at `y_frac=0.25` (`64 px` at 1080p scale, scrim `x = 29.4%–70.6%`, `y = 23.1%–32.6%`), completely clear of the top-centre telemetry panel (`y = 1.5%–9.5%`), the RoboPacer pill (`y = 9.2%–16.9%`), any stacked segment banner (`~21%`), the left/right HUD panels (`x <= 17%` / `>= 82%`), and the riders (`y >= 56%`).
- **Mostly real gameplay with HUD:** **10 of 13 shots (47.50 s / 60.00 s = 79.2%)** run with `-RideClipHud=1`. Only 3 world-first hero/peloton/title bookends (12.50 s = 20.8%) hide the HUD. (`RidePawn.cpp` confirms `-RideCine` does not hide the HUD — `bClipHud` controls `Profile.bHud` independently. If `s02`'s `-RideCine` frame looks awkward beside the HUD on capture, fall back to plain chase view `-RideView=2`, matching `steam-release/screenshots/02-robopacers-bridge.png`.)
- **Known bad spots avoided:** Every shot stays well clear of tour metre `6190` (floating wheel bend reported 25 Dec; nearest coast shots are `2407`+ → `8780` and `10050`). Frostholm uses the crest (`46450`, `+1.5%` grade) rather than the `-15.5%` drop at `47250`. Finale drone targets the **relocated lighthouse** at `(3451, 2212, 8)` (moved by #1266), not the stale `(1950, 2750)`.
- **No spaces in CLI arguments:** Uses `-RideWorkout=Sweet` (substring match for `"Sweet spot 3x10"` in `Workout.h`) so job commands never require quoted arguments with spaces.

---

## Shot list (60.00 s, 24 bars @ 96 BPM)

All starts are metres along **The Grand Tour** (74,000 m closed loop; verified against `~/.cache/veloverse/world_gen/ride_hub/routes.json`).
`TimeOfDay`: `1` Morning (10°), `2` Midday (40°), `3` Evening (6.5°). `Weather`: `1` Clear, `2` Overcast, `3` Rain (becomes **falling snow** automatically in Frostholm). `View`: `1` Cockpit, `2` Chase.

| # | Shot ID | Time (s) | Len | Bars | Batch | Scene / Island | Tour m (elev, grade) | Camera / View | Bike / Body | Light / Sun | Weather | HUD | Music cue (`canopy_pause_take1.wav`, offset `0.115 s`) & SFX | On-screen text |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 01 | `s01_harbor_open` | 0.00–5.00 | 5.00 | 2.0 | 1 | **Harbor Isle** · Lakefront Trail & skyline | `72705` (3 m, 0.0%) | Chase (`-RideView=2`), rider small from behind | `road_midnight` / `male` | Midday (`2`), clear | Clear (`1`) | **ON** | Bars 0–1: soft kalimba intro, no bass yet; `bed_harbour_lake` + `tire_asphalt` | *"Ride a whole world from home."* (0.25–4.15 s, upper) |
| 02 | `s02_vael_bridge_pack` | 5.00–10.00 | 5.00 | 2.0 | 1 | **West Bridge → Vael** · RoboPacer group crossing | `26750` (14 m, +3.0%) | Rear-above track (`track,-24,0.3,5.2,4.2,54`), group from behind (`-RidePacer=2`); fallback plain chase (`-RideView=2`) matching `02-robopacers-bridge.png` | `road_midnight` / `male` | Morning (`1`), yaw `-41`, pitch `16`, fog `0.6` | Clear (`1`) | **ON** | Bars 2–3: kalimba intro builds to groove entry; `bed_bridge` + `tire_asphalt` | *"Five regions. One open road."* (0.35–4.25 s, upper) |
| 03 | `s03_coast_turnout_hud` | 10.00–15.00 | 5.00 | 2.0 | 1 | **The Coast** · Big Sur cliffs & guardrails | `8780` (27 m, 0.0%) | Chase (`-RideView=2`), real gameplay | `gravel_ochre` / `female` | Midday (`2`), pitch `34` | Clear (`1`) | **ON** | **Bar 4 drop (10.0 s):** dub bass & woodblock groove enter; `bed_coast_surf` + `tire_asphalt` | — |
| 04 | `s04_greenwood_descent` | 15.00–20.00 | 5.00 | 2.0 | 2 | **Greenwood → Coast** · sea stacks bend descent | `19535` (21 m, −8.0%) | Chase (`-RideView=2`), `-RideSway -RideMotion=2`, leaning into turn | `road_coral` / `male` | Midday (`2`), pitch `34`, fog `2.6`, tree cull `800` | Clear (`1`) | **ON** | Bars 6–7: groove flows; `bed_coast_surf` + `bike_coast_loop` + `tire_asphalt` | — |
| 05 | `s05_greenwood_cockpit` | 20.00–23.75 | 3.75 | 1.5 | 2 | **Greenwood** · sunlit forest climb, cockpit view | `25500` (33 m, +6.5%) | Cockpit (`-RideView=1`), bike computer + default power panel (HR, cadence, AVG, NP) | `endurance_jade` / `female` | Midday (`2`) | Clear (`1`) | **ON** | Bars 8–9.5: flute motif enters; `bed_forest` + `tire_asphalt` | *"Connect your smart trainer."* (0.35–3.15 s, upper) |
| 06 | `s06_vael_valley_wide` | 23.75–28.75 | 5.00 | 2.0 | 2 | **Vael** · alpine valley silhouette | `36200` (416 m, −6.0%) | Rear-above track (`track,-26,2,5.5,5.2,48`) | `road_midnight` / `female` | Morning (`1`), yaw `144`, pitch `15` | Clear (`1`) | OFF | Bars 9.5–11.5: open flute phrase; `bed_moor` + `bike_coast_loop` | — |
| 07 | `s07_vael_tower_hud` | 28.75–33.75 | 5.00 | 2.0 | 3 | **Vael** · ruined stone tower valley descent | `38680` (243 m, −6.5%) | Chase (`-RideView=2`), real gameplay | `endurance_jade` / `male` | Midday (`2`), pitch `28` | Clear (`1`) | **ON** | Bars 11.5–13.5: mid-track groove; `tire_asphalt` + `bike_coast_loop` | — |
| 08 | `s08_frostholm_snow` | 33.75–38.75 | 5.00 | 2.0 | 3 | **Frostholm** · snow road, **falling snow** & headlight | `40265` (matches `10-frostholm-snow.png`) | Chase (`-RideView=2`), real gameplay | `gravel_ochre` / `female` | Midday (`2`) | **Snow** (`3`) | **ON** | Bars 13.5–15.5: crisp percussion layer; `tire_asphalt` (softened) | *"Sun, rain and snow."* (0.35–4.05 s, upper) |
| 09 | `s09_moor_hud` | 38.75–42.50 | 3.75 | 1.5 | 3 | **The Moor** · coastal heath & rocky cliffs | `62950` (matches `03-the-moor.png` / `steam_shots.sh`) | Chase (`-RideView=2`), real gameplay | `gravel_ochre` / `male` | Midday (`2`), pitch `30`, tree cull `900` | Clear (`1`) | **ON** | Bars 15.5–17: airy breakdown pulse; `bed_moor` + `tire_asphalt` | — |
| 10 | `s10_coast_rain_spray` | 42.50–47.50 | 5.00 | 2.0 | 4 | **The Coast** · rain, puddles & **wet tyre spray** | `10050` (20 m, 0.0%) | Chase (`-RideView=2`), `-RideWatts=240` (~36 km/h spray!) | `road_coral` / `female` | Midday (`2`) | **Rain** (`3`) | **ON** | Bars 17–19: full groove driving; `bed_rain` + `tire_asphalt` | — |
| 11 | `s11_harbor_workout_evening` | 47.50–52.50 | 5.00 | 2.0 | 4 | **Harbor approach** · **Sweet spot 3x10** + **headlight** | `71000` (18 m, −1.0%) | Cockpit (`-RideView=1`), `-RideWorkout=Sweet -RideWorkoutSkip=615` (mid-interval 1) | `endurance_jade` / `male` | Evening (`3`), pitch `5.5`, headlight ON | **Rain** (`3`) | **ON** | Bars 19–21: peak intensity; `bed_rain` + `tire_asphalt` | *"Structured workouts. Built in."* (0.35–4.05 s, upper) |
| 12 | `s12_harbor_peloton_eve` | 52.50–55.00 | 2.50 | 1.0 | 4 | **Harbor Isle** · Lakefront skyline, **10-rider peloton** | `73200` (3 m, 0.0%) | Chase (`-RideView=2`), `-RidePacer=3` from behind | `road_midnight` / `female` | Evening (`3`), pitch `6.5` | Clear (`1`) | OFF | Bar 21: golden-hour cadence lift; `bed_harbour_lake` + `tire_asphalt` | — |
| 13 | `s13_finale_lighthouse` | 55.00–60.00 | 5.00 | 2.0 | 4 | **Harbor Bay** · **new lighthouse** & skyline sunset | Drone | `3920,1980,32 → 3820,2040,40` looking `3320,2260,18 → 3100,2340,28` | n/a | Evening (`3`), yaw `342`, pitch `5`, fog `0.55` | Clear (`1`) | OFF | Bars 22–23: warm 3.2 s fade-out; `bed_harbour_lake` + `bed_coast_surf` | **Veloverse** · *"Open-world indoor cycling"* (fade in 1.2 s, fade out 1.3 s) |

### Coverage check

- **Regions (5/5, across two landmasses joined by two bridges):** Harbor Isle (`s01`, `s11`, `s12`, `s13`), The Coast (`s03`, `s10`), Greenwood (`s04`, `s05`), Vael (`s02`, `s06`, `s07`), Frostholm (`s08`), The Moor (`s09`).
- **Weather & light:** Clear morning, clear midday, clear golden evening, coastal rain with wet tyre spray, Frostholm falling snow, evening rain with bike headlight & street lamps.
- **Bikes & bodies (all from behind or cockpit, zero faces):** `road_midnight`, `road_coral`, `endurance_jade`, `gravel_ochre`; both `male` and `female` bodies.
- **v1.1 features shown:** Structured workout (`Sweet spot 3x10`), redesigned power panel (icons left of numbers, zone badge top right), RoboPacer group (`-RidePacer=2`) and peloton (`-RidePacer=3`), wet tyre spray, falling snow, headlight, relocated lighthouse, updated Frostholm ground.
- **HUD split:** **47.50 s ON (79.2%)** / **12.50 s OFF (20.8%)**.
- **First 10 s silent test:** Shot 01 (Harbor Lakefront HUD gameplay + *"Ride a whole world from home."*) + Shot 02 (West Bridge RoboPacer crossing, HUD ON + *"Five regions. One open road."*) communicate *what the game is*, *what it looks like*, and *where you ride* with audio completely muted.

---

## Step 2 — Resumable capture & cut plan (DO NOT RUN until director approves)

Frames and intermediate WAV/MP4 files live in shared scratch (keep past 24 h with `.keep`):

```bash
SCRATCH=~/.cache/veloverse/scratch/a-new-gameplay-trailer-shows-the-game-as-it-looks-now/trailer
mkdir -p "$SCRATCH" && touch "$(dirname "$SCRATCH")/.keep"
```

### Capture jobs (~15 min each, resumable via `--skip-existing`, no quoted spaces)

```bash
# Batch 1: s01, s02, s03 (450 frames @ 30 fps)
kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 1

# Batch 2: s04, s05, s06 (412 frames @ 30 fps)
kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 2

# Batch 3: s07, s08, s09 (412 frames @ 30 fps)
kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 3

# Batch 4: s10, s11, s12, s13 (525 frames @ 30 fps)
kanban job submit --resource unreal --expect 15m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 4

# Assemble final cut on the host (no Unreal editor launched; uses nix develop + vv's ffmpeg)
bash scripts/capture_steam_trailer.sh cut
```

Dry run (no Unreal, no ffmpeg, works inside `nix develop`):

```bash
nix develop -c python3 scripts/build_trailer.py --steam --dry-run
nix develop -c bash scripts/capture_steam_trailer.sh --dry-run 1
```

### Note on audio assets during assembly

`canopy_pause_take1.wav` lives at `~/.cache/veloverse-suno/canopy_pause_take1.wav` (not in git). Ambience beds live under `Veloverse/Content/Audio/` in the shared cache (`$(bash scripts/cache_dir.sh)/Veloverse/Content/Audio`, mounted at `/workspace/ue/Veloverse/Content/Audio` inside `vv`). `scripts/build_trailer.py` checks `/workspace/ue/Veloverse/Content/Audio` first, then the repo checkout.

---

## Director decisions applied (25 Dec)

1. **Music:** Approved `canopy_pause_take1.wav` ("Canopy Pause").
2. **Pacing:** Approved as listed (2.5–5.0 s cuts, 60.00 s total).
3. **Shot 08 caption:** Changed to *"Sun, rain and snow."* (weather does not affect resistance).
4. **End card & opening:** End card subtitle is *"Open-world indoor cycling"* (no `"Coming to Steam"`, reusable post-launch); `s01` caption changed to *"Ride a whole world from home."* to avoid repeating it.
5. **Shot 02 HUD & captions:** HUD turned ON (`-RideClipHud=1`). Verified in `RidePawn.cpp` that `-RideCine` does not hide the HUD; plain chase view (`-RideView=2`, matching `steam-release/screenshots/02-robopacers-bridge.png`) is the verified fallback if needed. Caption `upper` moved to `y_frac=0.25` (`64 px`) so it clears the top-centre panel, RoboPacer pill, and riders.
6. **Shot 11:** Keep evening (`-RideTimeOfDay=3 -RideSunPitch=5.5`) with headlight and rain; no extra evening test.
7. **Capture timing:** Hold Step 2 until the two Steam builds finish and the director gives the go-ahead.
