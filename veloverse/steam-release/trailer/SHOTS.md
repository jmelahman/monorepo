# Veloverse v1.1 Steam Gameplay Trailer — Shot List (`SHOTS.md`)

**Status:** Final. The user picked the cut with the cockpit `s12` (26 Dec); it is `steam-release/trailer/veloverse_steam_1080p.mp4`, and `docs/media/teaser-1080p.mp4` is encoded from it.
**Target spec (Steam):** 1920×1080 MP4, **30 fps** (matching capture rate — no frame-doubling), H.264 High (`yuv420p`), **9,000 kbps target / 6,500 kbps min / 14,000 kbps max** (comfortably above Steam's 5,000 kbps floor), AAC stereo 48 kHz 256 kbps, **49.87 s** (exact **22.0 bars** at 105.87 BPM), mastered to **−16.0 LUFS** with true peak **< −1.5 dBFS**. All ages.
**Music:** `Open-Quest.wav` ("Open Quest", generated with Suno on the user's paid plan, 2026-12-26, 94.64 s, 48 kHz stereo, **105.87 BPM** = 2.267 s/bar, 1.133 s half-bar, first downbeat at `0.130 s`). Kept outside git in `~/.cache/veloverse-suno/Open-Quest.wav` (resolved via `OC_STEAM_MUSIC` / `~/.cache/veloverse-suno/` / `~/Music/veloverse-suno/` / `~/Downloads/` / `--music`) and credited in `docs/audio/suno-tracks.md`, `Veloverse/Content/Audio/CREDITS.txt`, `scripts/audio_credits.py`, and `steam-release/STORE-FACTS.md`.

---

## Step 1 sound & Step 2 picture changes applied

### Sound (Step 1 fixes carried into Step 2)
- **No freewheel clicking while pedalling:** `bike_coast_loop.wav` removed from the Steam mix (all riding shots `s01`–`s12` pedal continuously).
- **Equal-power crossfades & continuous biome beds:** 0.80–1.00 s sin/cos equal-power overlaps across cuts; continuous beds across adjacent same-biome shots (`s03`+`s04` coast surf, phase-coherent `bed_moor` across `s06`–`s09` with snow low-pass on `s08`, crisp rain on `s10`, continuous calm `bed_harbour_lake` across dry `s11`–`s13`). Every bed slice is shorter than its source loop (zero audible loop repeats).
- **Rain clarity without resonance:** `bed_rain.wav` is high-passed at 550 Hz (removing sub-300 Hz rumble), notched at 6.95 kHz (removing the helmet-baffle ring), and plays only on `s10_coast_rain_spray` (not on dry midday `s11_harbor_workout`).
- **Surface- and speed-matched tyres + ultra-subtle drivetrain:** `tire_asphalt.wav` (concrete, bridge, dry asphalt, wet asphalt), `tire_gravel.wav` + low roll (Vael & Moor), damped snow road (Frostholm), scaled by speed and camera distance, with band-limited `bike_pedal_loop.wav` (500–4200 Hz).
- **Music-led mastering:** dynamic music-following ducking (up to 4.5 dB), BS.1770-4 integrated loudness target `−16.0 LUFS`, soft-knee true-peak ceiling `−1.8 dBFS`, warm 3.2 s ending fade.

### Picture, pacing & typography (user & director choices)
- **Whole-bar beat-locked to Open Quest (22.0 bars = 49.87 s):** every cut lands on an exact whole bar (`0, 2, 4, 5, 6, 8, 10, 12, 14, 15, 16, 18, 20, 22`) and every 2-bar scene sits on an even-bar phrase boundary:
  - **Bar 4.0 (`9.07 s`) bass drop** cuts directly onto the sweeping Coast cliff bend (`s03_coast_turnout_hud`).
  - **Bar 8.0 (`18.14 s`) `s06_vael_valley_wide` holds full 2.0 bars (`4.53 s`)** per user preference, with the high bird's-eye camera above pine tops (`z = 8.5 m`, `lookZ = 4.2 m`, valley-side offset `−3.5 m`) and alpine midday sun shining down the valley (`SunYaw=-35`, `SunPitch=54`) instead of backlit `SunYaw=144` so it stays brightly lit with zero tree wipe.
  - **Bar 12.0 (`27.20 s`)** phrase downbeat lands on `s08_frostholm_snow` (2.0 bars), and **Bar 16.0 (`36.27 s`)** lands on `s11_harbor_workout` (2.0 bars).
  - **Bar 18.0 (`40.80 s`) `s12_harbor_peloton_eve` (2.0 bars = `4.53 s`)** is a calm 2-rider Harbor lakefront glide leading into the final drop.
  - **Bar 20.0 (`45.34 s`) final drop = Outro (`s13_finale_lighthouse` + upper-sky title card)** spanning Bars 20–22 (`45.34–49.87 s`).
- **Typography & title card (user choice — Option 3):**
  - Story captions use **Source Serif 4 Semibold** (`62 px` at 1080p) at `y_frac=0.24` over a wide, soft feathered blur scrim (`alpha=125`, `blur=36`) and crisp shadow, clearing the top-centre telemetry panel, RoboPacer pill, side HUD panels, and riders.
  - End title card (`Fraunces-SemiBold` wordmark + `Inter-Medium` subtitle *"Open-world indoor cycling"*) uses a gentle upper-sky gradient over the **top 42% only**, leaving the lower 58% (horizon, bay water, and lighthouse) 100% transparent and bright.
- **Group & 2-rider scenes:** `s02` (West Bridge) uses the staggered 5-rider echelon (`-RidePacer=2`, `142 W`, max 2 abreast, never 3-wide / 3-deep). `s12` (Harbor lakefront) is a **2-rider scene** from the in-game cockpit view with the HUD: `-RidePacer=1` solo lead pacer `4.5 m` up (`-RidePacerAhead=4.5`) and `80 cm` toward the middle (`-RidePacerOut=-80`), player at `145 W`, `12 s` settle from `73170 m`, lit by warm late-afternoon sun from the water side with **no headlight** (`TimeOfDay=2`, `SunPitch=16`, `SunYaw=235`, `FogMul=0.5`). Capture only: `r.Lumen.ScreenProbeGather.Temporal 0`, because Lumen's temporal history left black crescents behind the moving wheels; the game keeps it on (it steadies bounce light).
- **Bright midday workout showcase (`s11_harbor_workout`):** moved from dark evening rain to bright midday clear (`TimeOfDay=2`, `Weather=1`, `SunPitch=32`) on the Harbor approach curve (`71100 m`) so the structured workout HUD reads clearly; rain remains showcased in `s10_coast_rain_spray`.
- **Real gameplay camera on most shots (user feedback):** 10 of 13 shots (`s01`, `s03`, `s04`, `s05`, `s07`, `s08`, `s09`, `s10`, `s11`, `s12`) use the real in-game Chase (`-RideView=2`) or Cockpit (`-RideView=1`) camera on curving stretches rather than rigid cinematic tracking rails. Only 3 shots use offset/drone framing (`s02` West Bridge cables, `s06` high bird's-eye Vael, `s13` lighthouse drone outro).

---

## Shot list (49.87 s, 22.0 bars @ 105.87 BPM)

All starts live in one table (`STEAM_START_METRES` in `scripts/build_trailer.py`) along **The Grand Tour** closed loop so they are trivial to adjust if the rebuilt world shifts road metres slightly (or override at runtime via `--starts shot=metre,...` / `OC_STEAM_STARTS=...`).
`TimeOfDay`: `1` Morning, `2` Midday, `3` Evening. `Weather`: `1` Clear, `2` Overcast, `3` Rain (becomes **falling snow** automatically in Frostholm). `View`: `1` Cockpit, `2` Chase.

| # | Shot ID | Time (s) | Len | Bars | Batch | Scene / Region | Tour m (easy to edit) | Camera / View | Bike / Body | Light / Sun | Weather | HUD | Music cue (`Open-Quest.wav`, offset `0.130 s`) & SFX | On-screen text |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 01 | `s01_harbor_open` | 0.00–4.53 | 4.53 | 2.0 | 1 | **Harbor Isle** · Lakefront Trail & skyline | `72680` | Chase (`-RideView=2`), real gameplay | `road_midnight` / `male` | Midday (`2`) | Clear (`1`) | **ON** | Bars 0–2: warm intro; `bed_harbour_lake` + concrete `tire_asphalt` | *"Ride a whole world from home."* (0.25–3.85 s, upper) |
| 02 | `s02_vael_bridge_pack` | 4.53–9.07 | 4.53 | 2.0 | 1 | **West Bridge → Vael** · 2-abreast RoboPacer crossing | `26750` | Rear-above track (`track,-24,0.3,5.2,4.2,54`), `-RidePacer=2`, `142 W` (strictly 2 abreast) | `road_midnight` / `male` | Morning (`1`), yaw `-41`, pitch `16`, fog `0.6` | Clear (`1`) | **ON** | Bars 2–4: intro builds to bass pickup (Bar 3.5); `bed_bridge` + bridge `tire_asphalt` | *"Five regions. One open road."* (0.30–3.85 s, upper) |
| 03 | `s03_coast_turnout_hud` | 9.07–11.33 | 2.27 | 1.0 | 1 | **The Coast** · Big Sur cliff bend (`+38.7°`) | `13000` *(alt `14500`)* | Chase (`-RideView=2`), real gameplay | `gravel_ochre` / `female` | Midday (`2`), pitch `34` | Clear (`1`) | **ON** | **Bar 4.0 bass drop (9.07 s):** main groove enters; `bed_coast_surf` + `tire_asphalt` | — |
| 04 | `s04_greenwood_descent` | 11.33–13.60 | 2.27 | 1.0 | 2 | **Greenwood → Coast** · sea stacks S-bend descent | `19535` | Chase (`-RideView=2`), `-RideSway -RideMotion=2`, leaning into turn | `road_coral` / `male` | Midday (`2`), pitch `34`, fog `2.6`, tree cull `800` | Clear (`1`) | **ON** | Bars 5–6: groove flows; continuous `bed_coast_surf` + fast `tire_asphalt` | — |
| 05 | `s05_greenwood_cockpit` | 13.60–18.14 | 4.53 | 2.0 | 2 | **Greenwood** · sunlit forest climb, cockpit view | `25500` | Cockpit (`-RideView=1`), bike computer + power panel | `endurance_jade` / `female` | Midday (`2`), pitch `38` | Clear (`1`) | **ON** | Bars 6–8: groove continues; `bed_forest` + climbing `tire_asphalt` | *"Connect your smart trainer."* (0.30–3.85 s, upper) |
| 06 | `s06_vael_valley_wide` | 18.14–22.67 | 4.53 | 2.0 | 2 | **Vael** · high bird's-eye alpine valley bend | `36200` *(alt `36000`/`36450`)* | High bird's-eye above pines (`track,-20,-3.5,8.5,4.2,52`) | `road_midnight` / `female` | Midday (`2`), down-valley yaw `-35`, pitch `54` | Clear (`1`) | OFF | **Bar 8.0 (full 2 bars):** wide alpine sweep; `bed_moor` + soft `tire_gravel` | — |
| 07 | `s07_vael_tower_hud` | 22.67–27.20 | 4.53 | 2.0 | 3 | **Vael** · sunlit alpine valley descent & distant snow peaks | `38850` | Chase (`-RideView=2`), real gameplay | `endurance_jade` / `male` | Midday (`2`), down-valley yaw `-25`, pitch `54` | Clear (`1`) | **ON** | Bars 10–12: continuous `bed_moor` + `tire_gravel` | — |
| 08 | `s08_frostholm_snow` | 27.20–31.74 | 4.53 | 2.0 | 3 | **Frostholm** · snow bend (`−40.3°`) & **falling snow** | `40265` | Chase (`-RideView=2`), real gameplay | `gravel_ochre` / `female` | Midday (`2`) | **Snow** (`3`) | **ON** | **Bar 12.0 downbeat (27.20 s):** hushed snow `bed_moor` (LP 2.6 kHz) + damped snow tyres | *"Sun, rain and snow."* (0.30–3.85 s, upper) |
| 09 | `s09_moor_hud` | 31.74–34.00 | 2.27 | 1.0 | 3 | **The Moor** · coastal heath & rocky cliffs | `62950` | Chase (`-RideView=2`), real gameplay | `gravel_ochre` / `male` | Midday (`2`), pitch `30`, tree cull `900` | Clear (`1`) | **ON** | Bars 14–15: `bed_moor` + distant `bed_coast_surf` + `tire_gravel` | — |
| 10 | `s10_coast_rain_spray` | 34.00–36.27 | 2.27 | 1.0 | 4 | **The Coast** · rain, puddles & **wet tyre spray** | `10050` *(alt `10500`)* | Chase (`-RideView=2`), `-RideWatts=240` for visible spray | `road_coral` / `female` | Midday (`2`) | **Rain** (`3`) | **ON** | Bars 15–16: crisp rain patter (`bed_rain` HP 550 Hz, notch 6.95 kHz) + surf + wet tyres | — |
| 11 | `s11_harbor_workout` | 36.27–40.80 | 4.53 | 2.0 | 4 | **Harbor approach** · bright midday **Sweet spot 3x10** | `71100` | Cockpit (`-RideView=1`), `-RideWorkout=Sweet -RideWorkoutSkip=615` | `endurance_jade` / `male` | Midday (`2`), pitch `32` | Clear (`1`) | **ON** | **Bar 16.0 phrase shift:** dry Harbor water `bed_harbour_lake` begins + dry `tire_asphalt` | *"Structured workouts. Built in."* (0.30–3.85 s, upper) |
| 12 | `s12_harbor_peloton_eve` | 40.80–45.34 | 4.53 | 2.0 | 4 | **Harbor Isle** · Lakefront 2-rider late-afternoon glide | `73170` | Cockpit (`-RideView=1`), `-RidePacer=1` (`4.5 m` up, `80 cm` to the middle), `145 W`, `12 s` settle | `road_midnight` / `female` | Midday (`2`, no headlight), pitch `16`, yaw `235`, fog `0.5` | Clear (`1`) | **ON** | Bars 18–20: builds through Bar 19 lift into final drop; continuous `bed_harbour_lake` + concrete tyres | — |
| 13 | `s13_finale_lighthouse` | 45.34–49.87 | 4.53 | 2.0 | 4 | **Harbor Bay** · bright blue-to-gold **relocated lighthouse** & skyline | Drone (`STEAM_FINALE_DRONE`) | `3780,2020,38 → 3700,2060,44` looking `3340,2250,18 → 3280,2270,20` | n/a | Midday (`2`), side-lit yaw `20`, pitch `16`, fog `0.35`, tree cull `900` | Clear (`1`) | OFF | **Bar 20.0 final drop (45.34 s):** outro + title card; `bed_harbour_lake` + gentle `bed_coast_surf`, 3.2 s fade-out | **Veloverse** · *"Open-world indoor cycling"* (upper-sky gradient top 42% only) |

### Coverage & taste check

- **Regions (5/5, across two landmasses joined by two bridges):** Harbor Isle (`s01`, `s11`, `s12`, `s13`), The Coast (`s03`, `s10`), Greenwood (`s04`, `s05`), Vael (`s02`, `s06`, `s07`), Frostholm (`s08`), The Moor (`s09`).
- **HUD split:** **11 of 13 shots = 18.0 / 22.0 bars = 40.80 s / 49.87 s (81.8%) HUD ON**, **2 hero/outro shots (18.2%) HUD OFF**.
- **Opening muted test (~9.1 s):** `s01` (Harbor Lakefront, HUD ON, *"Ride a whole world from home."*, no fade from black) + `s02` (West Bridge 2-abreast RoboPacers, HUD ON, *"Five regions. One open road."*) read cleanly muted before the Bar 4 bass drop.
- **Known bad spots avoided:** Every start metre stays > 500 m clear of tour metre `6190`; zero `-RideLookYaw` face close-ups; zero spaces in Unreal CLI arguments (`-RideWorkout=Sweet`).

---

## Resumable capture & cut workflow

Frames and intermediate WAV/MP4 files live in shared scratch (keep past 24 h with `.keep`):

```bash
SCRATCH=~/.cache/veloverse/scratch/the-steam-trailer-sounds-natural-and-its-weak-shots-are-retaken/trailer
mkdir -p "$SCRATCH" && touch "$(dirname "$SCRATCH")/.keep"
```

### Adjusting start points

Update `STEAM_START_METRES` (and `STEAM_FINALE_DRONE` if needed) in `scripts/build_trailer.py`, or override on the command line for quick checks without editing code:

```bash
# Dry-run with default starts or ad-hoc start overrides (no Unreal, no ffmpeg):
nix develop -c python3 scripts/build_trailer.py --steam --dry-run
nix develop -c python3 scripts/build_trailer.py --steam --dry-run \
  --starts s03_coast_turnout_hud=13120,s06_vael_valley_wide=36450
nix develop -c bash scripts/capture_steam_trailer.sh --dry-run 1
```

### Capture jobs (resumable via `--skip-existing`)

```bash
# Batch 1: s01, s02, s03 (340 frames @ 30 fps)
kanban job submit --resource unreal --expect 8m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 1

# Batch 2: s04, s05, s06 (340 frames @ 30 fps)
kanban job submit --resource unreal --expect 8m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 2

# Batch 3: s07, s08, s09 (340 frames @ 30 fps)
kanban job submit --resource unreal --expect 8m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 3

# Batch 4: s10, s11, s12, s13 (476 frames @ 30 fps)
kanban job submit --resource unreal --expect 10m -- nix run --offline .#vv -- bash scripts/capture_steam_trailer.sh 4

# Assemble final cut on the host (uses nix develop + ffmpeg; no Unreal editor launched)
bash scripts/capture_steam_trailer.sh cut
```

### Audio asset note

- In-game SFX and biome ambience beds live under `Veloverse/Content/Audio/` (`$(bash scripts/cache_dir.sh)/Veloverse/Content/Audio`) and are credited in `Veloverse/Content/Audio/CREDITS.txt`, `scripts/audio_credits.py`, and `SoundCredits.h`.
- `Open-Quest.wav` ("Open Quest", Suno paid plan, 2026-12-26) is kept outside git in `~/.cache/veloverse-suno/Open-Quest.wav` (like `canopy_pause_take1.wav`) and credited in `docs/audio/suno-tracks.md`, `Veloverse/Content/Audio/CREDITS.txt`, `scripts/audio_credits.py`, and `steam-release/STORE-FACTS.md`.
