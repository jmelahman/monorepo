# Veloverse

**A world built to ride.** A free, open-source indoor cycling simulator built in Unreal Engine 5 — five connected regions, Bluetooth FTMS smart trainer support, structured ERG workouts, and local training analytics, with no subscription.

**[veloverse.app](https://veloverse.app)** · **[Source](https://github.com/Veloverse/Veloverse)**

**Rider help:** [Connect Strava](docs/strava.html) · [Use your phone as a bike computer](docs/phone.html)

### Coming to Steam

Veloverse is coming to Steam for Windows and Linux.

Clip into a Bluetooth smart trainer, or try it with just a keyboard (`W`/`S` for watts, `A`/`D` at forks).

![Rider on the coast road above the sea, with a guardrail, a stone shelter in the grass, and cliffs across the bay](docs/img/ride-coast.jpg)

## The world

Five connected regions form a single 156 km road network (22 junctions, 37 roads, overpasses, a roundabout, and no flat crossings). Pick turns on the fly, ride any of the eight built-in routes forward or in reverse, or lay out your own loops in the route builder.

- **Harbor Isle** — Waterfront bike paths and elevated rail-trail viaducts inspired by Chicago's Lakefront Trail and the 606, climbing out onto a Big Sur-style coast road of cliffs, guardrails, and ocean descents.
- **Greenwood** — Dense pine and broadleaf forest lined with wildflowers and punchy rollers.
- **Vael** — Long alpine climbs through sunlit pine valleys toward snowy peaks.
- **The Moor** — Open coastal heath, boulders, wind turbines, and sea cliffs.
- **Frostholm** — Plowed winter roads between deep snowbanks, frosted pines, and falling snow.

An automatic daylight arc moves from morning through midday to a low evening sun. Set the time to Evening, or ride under cloud or rain, and your headlight switches on. Weather brings 3D rain with wet reflective asphalt, puddles, and road splashes, plus snow on Frostholm.

<p>
  <img src="docs/img/ride-lakefront.jpg" width="32%" alt="Rider on the Harbor Isle lakefront trail between open water and a tree-lined lawn, city towers ahead" />
  <img src="docs/img/ride-greenwood.jpg" width="32%" alt="Rider on a Greenwood road through tall grass and broadleaf trees, with water on the left" />
  <img src="docs/img/ride-vael.jpg" width="32%" alt="Cockpit view of a dirt road climbing through Vael between tall grass, a scree slope, and dark pines, the bike computer showing 230 W" />
</p>
<p>
  <img src="docs/img/ride-moor.jpg" width="32%" alt="Rider on a dirt road on The Moor beside the sea, passing boulders and a sea stack" />
  <img src="docs/img/ride-frostholm.jpg" width="32%" alt="Rider on a cleared road through a snowy Frostholm valley of frosted trees, snow falling" />
  <img src="docs/img/ride-dusk.jpg" width="32%" alt="Rider on the lakefront trail in low evening sun, street lamps lit and boats out on the water" />
</p>

| Route | Distance |
| --- | --- |
| The Grand Tour | 73.4 km |
| Mainland Classic | 51.5 km |
| Vael & Frostholm Pass | 40.4 km |
| Greenwood Forest Loop | 25.4 km |
| Moor & Sea Cliffs | 19.5 km |
| Vael Alpine Loop | 18.9 km |
| Frostholm Snow Loop | 16.1 km |
| Harbor & Viaduct Loop | 8.9 km |

## Structured workouts & phone companion

Pair Bluetooth FTMS smart trainers (ERG control and grade simulation), power meters, and heart-rate straps directly, or bridge them over Wi-Fi through your phone.

- **ERG workouts & plans:** Pick from a categorised workout library, import or build `.zwo`/`.mrc` interval workouts, follow multi-week training plans, and track FTP auto-detection.
- **Company on the road:** Ride with tunable RoboPacers (solo, one pacer, or a group of five with drafting and overtakes) and race 3D PR ghosts on timed climb segments.
- **Zero-install phone bike computer:** Open the local Wi-Fi page served by the game (installable to your home screen) for a live 3-second power display, elevation profile, mid-ride route switching, interval controls (+/-5% intensity, skip step, ERG toggle), and Bluetooth sensor bridging.

![Sweet Spot 3x10 workout in evening rain, the HUD showing target watts, interval blocks, and a countdown](docs/img/ride-workout.jpg)

<p>
  <img src="docs/img/phone_ride.jpg" width="260" alt="Phone bike computer in ride mode showing power, speed, cadence, grade, heart rate, elevation profile, and ride controls" />
  <img src="docs/img/phone_workout.jpg" width="260" alt="Phone bike computer in workout mode showing Sweet Spot 3x10 target watts, interval blocks, intensity controls, and ERG toggle" />
</p>

## Local training analytics

Every ride feeds an in-game analytics dashboard stored locally on your machine — weekly distance, 90-day power curve with FTP line, fitness and form, aerobic decoupling, Efficiency Factor, W/kg rider-profile radar, and timed climb bests. Import FIT, GPX, or Zwift rides; export GPX and `.zwo` files; or upload directly to Strava.

![In-game Stats Overview dashboard with weekly distance, 90-day power curve, fitness and form, regions ridden, and climb bests](docs/img/stats-overview.jpg)

<p>
  <img src="docs/img/stats-advanced-year.jpg" width="49%" alt="Advanced Stats dashboard showing aerobic decoupling, Efficiency Factor, Variability Index, 5-axis W/kg radar, and 3-zone distribution" />
  <img src="docs/img/ride-summary-moor.jpg" width="49%" alt="Post-ride summary for Moor &amp; Sea Cliffs showing power, heart rate, cadence, and elevation traces, Z1 to Z7 zones, power curve, climb times, and Strava upload" />
</p>

## Controls & graphics

- **Physics & cameras:** Speed comes from power, weight, and grade, with a Climb difficulty slider (50% default) for how much of each uphill the trainer and bike feel: at 0% any pedaling climbs anything, at 100% it is real physics and too little power stalls you. Switch between Chase, Cockpit (over the bars with a stem computer), Eyes, and Steady with `V`.
- **Keyboard:** `W`/`Up` and `S`/`Down` adjust watts without a trainer; `A`/`D` or arrows pick turns at junctions; `Esc`, `P`, or `Space` pauses.
- **Performance:** Rendered with Nanite, Lumen, and virtual shadow maps. On your first rides, Veloverse watches frame rate and offers a better quality preset without stopping the ride, with full scalability, render scale, FPS cap, and VSync controls in video settings.

## Building from source

Veloverse builds against an Unreal Engine 5 source build in a Linux container.

- `Veloverse/`: Unreal project (`Veloverse.uproject`, C++ module in `Veloverse/Source/Veloverse`, and config).
- `scripts/`: Python/numpy world generators and build/run tooling.
- `tests/`: engine-free C++ tests for physics, Bluetooth protocol, and workouts (`tests/run.sh`).

Heavy content (Unreal `Content/`, Fab Megascans downloads, and generated assets, totalling tens of GB) lives outside git. Everything outside git is pinned: the engine by container digest, and every asset by hash in `assets.lock.toml` (verified with `scripts/assets_lock.py check`). `reproduce.toml` declares the pipeline from an empty project to a packaged build, driven by `scripts/reproduce.py` (`--list`, `--from`, `--to`, `--only`). Because Fab assets cannot be redistributed, the `assets` stage lists the Fab listings to download manually.

The level `/Game/World/L_World` is generated in three stages before building and packaging:

```sh
# 1. Generate the archipelago, landscape layers, roads, trees, and features
py="uv run -q --no-project --with numpy --with scipy --with pillow --with shapely python -I"
$py scripts/make_chain.py
$py scripts/make_world_level.py
$py scripts/make_features.py

# 2. Build, test, and run
tests/run.sh                              # engine-free C++ tests
scripts/build_editor.sh                   # compile the editor module
scripts/play.sh                           # ride in the editor's game mode
scripts/package_snapshot.sh               # package a standalone Linux build
scripts/game.sh                           # launch the packaged build
scripts/ride_test.sh WATTS SHOTS START_M  # offscreen test ride with screenshots
scripts/capture_spots.sh NAME:METRES ...  # HUD-off stills at several places
```

## Licence

MIT: see [LICENSE](LICENSE). Megascans and other Fab content are governed by Fab's licence and are not included in this repository.
