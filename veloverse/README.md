# Veloverse

**An open-world cycling simulator built in Unreal Engine 5.**

Roll out along the lakefront trail at dawn, climb past the coast road's guardrail above the sea, or take on the 73 km Grand Tour across five connected islands. Ride through rain on dark tarmac, punchy forest climbs, alpine cols, and snow on Frostholm's steep ramps.

Veloverse is a free, open-source cycling simulator and indoor-training app. Clip into a Bluetooth smart trainer, or ride with the keyboard to try it.

![Two-lane coastal road curving above blue water with a white guardrail on the left and a grassy hillside dotted with boulders, trees, and red wildflowers on the right](docs/readme/ride_01_the_coast.jpg)

## The world

At the centre sits **Harbor Isle**: a harbour town and city whose waterfront trails draw from Chicago's Lakefront Trail and the 606 elevated rail trail, before climbing out onto a Big Sur-style coast road of cliffs, guardrails, and turnouts above the sea. Bridges link it to four distinct islands:

- **Greenwood**: dense pine and broadleaf forest with short, punchy kickers.
- **Vael**: mountains, long alpine cols, and snowy peaks.
- **The Moor**: open heath, sea cliffs, and softer rolling climbs.
- **Frostholm**: snow valley, steep ramps, and falling snow.

The road network is a single connected graph of 22 junctions and 37 roads, with overpasses, a roundabout, and no flat crossings. Pick your turn at any fork with the arrow keys, `A`/`D`, or a click. Along the tarmac: knee-high grass and wildflowers, Megascans rock and cliffs, parked cars, kiosks, lanterns, and street lamps throwing warm light pools after dark.

An automatic daylight arc moves from sunrise through dusk to night, when your headlight switches on. Weather brings 3D rain with wet roads, puddles, road splashes, and tyre spray, plus snow on Frostholm. Boats bob in the harbour, birds soar, wind gusts bend the grass, and directional ambient audio shifts between forest, sea, and town. Songbirds follow the time of day, and tyre sound changes on dirt and gravel.

<p>
  <img src="docs/readme/ride_00_harbor.jpg" width="32%" alt="Paved waterfront bike path with a dashed yellow centreline and curved street lamps along the sea wall on the left, green lawn, trees, and brick apartment buildings on the right" />
  <img src="docs/readme/ride_02_greenwood.jpg" width="32%" alt="Road winding through green broadleaf forest with a white guardrail on the left, tall roadside grass, wildflowers, and a pale boulder on the right" />
  <img src="docs/readme/ride_03_vael.jpg" width="32%" alt="Green alpine meadow with white wildflowers and tall grass flanked by pine trees on rocky slopes leading toward towering pale mountain peaks on Vael" />
</p>
<p>
  <img src="docs/readme/sea_cliffs.jpg" width="49%" alt="Sheer rocky coastal cliffs and sea stacks topped with trees rising from rippled blue water under a bright horizon" />
  <img src="docs/readme/ride_04_frostholm.jpg" width="49%" alt="Dark asphalt road climbing between deep snowbanks, frost-covered shrubs, and snow-capped rocky slopes under a blue sky" />
</p>

## Routes

Ride any of the eight built-in routes forward or in reverse, start from any junction, or lay out your own in the route builder.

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

## Riding and training

- **Real physics and four cameras:** Speed comes from your power, weight, and grade (about 28 km/h at 220 W on the flat), and your trainer feels the gradient through a trainer difficulty slider (50% by default). Switch between Chase (default), Cockpit (over the bars with a stem-mounted bike computer), Eyes (first person), and Steady. The HUD shows power and zone, speed, cadence, heart rate, time, climbing, a grade-coloured road profile, and a minimap in metric or imperial units.
- **Structured training:** Choose from a categorised workout library, ride structured intervals in ERG mode with compliance tracking and a finish summary, or build custom block workouts saved as Zwift `.zwo` files. Multi-week training plans track your progress, alongside FTP auto-detection and a suggested starting FTP.
- **Company on the road:** Ride with RoboPacers (solo, one pacer, or a group of five with tunable W/kg, drafting, and smooth overtakes) and race 3D PR ghosts replaying your best effort on timed climb segments.
- **After the ride:** Review ride history, statistics, and charts; import FIT, GPX, and Zwift rides; export GPX and `.zwo` files; and upload directly to Strava.

## Trainers and the phone bike computer

Veloverse pairs with Bluetooth FTMS smart trainers (ERG control and grade simulation), power meters, and heart-rate straps. On Linux it pairs directly over Bluetooth. You can also bridge sensors through your phone: open the page the game serves on your Wi-Fi (no app install required, and installable to your home screen) and pair your trainer and strap there.

That same page doubles as a second bike computer and remote, styled like the in-game stem computer, and works as a remote even with no sensors paired:

- Big 3-second power with zone bar, speed, cadence, grade, heart rate, and the route's elevation profile with your position.
- One-tap controls for pause, camera view, HUD toggle, and trainer difficulty.
- Mid-ride route switching while keeping your time, distance, and active workout running.
- Workout mode with current target, step timer, interval blocks, intensity +/-5%, skip step, and ERG on/off.

<p>
  <img src="docs/readme/phone_ride.jpg" width="260" alt="Veloverse phone bike computer in ride mode showing 247 W in zone 4, 32.4 km/h, 88 rpm, 5.8% grade, 142 bpm, route elevation profile, and trainer difficulty, pause, camera, and HUD controls" />
  <img src="docs/readme/phone_workout.jpg" width="260" alt="Veloverse phone bike computer in workout mode showing Sweet Spot 3x10 with a 225 W target, 247 W three-second power, 88 rpm, 142 bpm, interval blocks, intensity adjustment, skip step, and ERG toggle" />
</p>

## Getting started

Veloverse is approaching 1.0. It runs on Linux today, built from source (see [Building from source](#building-from-source)); a Windows build is being set up in CI.

Launch a packaged Linux build with `scripts/game.sh`. Without a trainer, use `W`/`Up` to add watts and `S`/`Down` to reduce them. `Esc`, `P`, or `Space` pauses the ride.

The renderer uses Nanite, Lumen, and virtual shadow maps. On your first rides the game watches your frame rate and suggests a better preset without stopping the ride (you choose, or turn the suggestions off), and the video settings page exposes overall quality, individual scalability groups, render scale, frame-rate cap, and VSync.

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
```

## Licence

MIT: see [LICENSE](LICENSE). Megascans and other Fab content are governed by Fab's licence and are not included in this repository.
