# Veloverse 1.0.0

Veloverse is a free, open cycling sim built in Unreal Engine 5.6 for Linux (Vulkan). Clip into a
Bluetooth smart trainer, bridge one through your phone, or ride with the keyboard.

## The world

The world is five connected regions linked by a single road network of 22 junctions and 37 roads,
with overpasses, a roundabout and no flat crossings.

- **Harbor Isle:** a harbour town and city whose waterfront draws from Chicago's Lakefront Trail
  and the raised 606 rail-trail, running past brick walk-ups, townhouses, parkways and a downtown
  skyline before climbing out onto a Big Sur-style coast road of cliffs, guardrails and turnouts
  above the sea.
- **Greenwood:** dense pine and broadleaf forest with short, punchy kickers.
- **Vael:** mountain terrain with long alpine cols, pine valleys and snowy peaks under a 1,100 m
  summit.
- **The Moor:** open heath with a wind farm, sea cliffs and softer rolling climbs.
- **Frostholm:** a snow island with plowed winter passes, steep ramps, a deep-snow chalet village
  and falling snow.

## Routes

Ride any of the eight built-in routes forward or in reverse, start from any named junction or
region transition, or lay out your own in the route builder. Pick a route on the Routes page.

| Route | km | Climb m | Top m | Regions |
| --- | --- | --- | --- | --- |
| The Grand Tour | 74.1 | 1507 | 520 | all five (default) |
| Mainland Classic | 52.5 | 755 | 168 | Harbor Isle, coast, Greenwood, The Moor |
| Vael & Frostholm Pass | 40.2 | 1034 | 556 | Harbor Isle, Vael, Frostholm |
| Greenwood Forest Loop | 25.6 | 400 | 138 | Greenwood |
| Moor & Sea Cliffs | 19.7 | 256 | 126 | The Moor |
| Vael Alpine Loop | 18.9 | 711 | 477 | Vael |
| Frostholm Snow Loop | 16.0 | 722 | 415 | Frostholm |
| Harbor & Viaduct Loop | 8.9 | 30 | 32 | Harbor Isle (lakefront and 606 viaduct) |

Each route's climbs are timed separately, so a best on one doesn't count on another. Because the
road network was rebuilt since 0.3.0, older segment bests stay in your history but start over on
the new routes.

## Installing

You need Linux x86-64 with a Vulkan GPU. The release is `Veloverse-1.0.0-linux-x86_64.tar.xz`
(with its checksum in `SHA256SUMS`). Debug symbols are packed separately in
`Veloverse-1.0.0-linux-x86_64-symbols.tar.xz` for crash reports; players do not need it.

```sh
tar -xJf Veloverse-1.0.0-linux-x86_64.tar.xz
cd Veloverse-1.0.0-linux-x86_64 && ./Veloverse.sh
```

The game folder can sit anywhere, and you can delete it to uninstall. Your profile, rides,
workouts and segment bests are kept in `~/.config/Veloverse`, so they survive a new build. Delete
that folder to start over.

Extra arguments pass through to the game, for example:

- `./Veloverse.sh -RideRoute="Vael Alpine Loop"` picks a route by name.
- `-RideFrom=Vael` starts on Vael.
- `-RideFtp=230` sets your FTP for one ride.
- `-RideTrainer=ble` starts with Linux Bluetooth (BlueZ).

## Riding

- **W / Up** adds power and **S / Down** takes it away when riding without a trainer.
- **Left / Right**, **A / D** or a click picks your turn at a junction fork.
- **Esc, P or Space** pauses.
- In a workout, **[** and **]** adjust intensity by 5%, **N** skips a step, and **E** toggles ERG.

Pair a Bluetooth FTMS smart trainer, power meter and heart-rate strap directly over Linux
Bluetooth (BlueZ / libdbus), or bridge them through your phone over Wi-Fi. Video settings are on
the start and pause menus: overall quality, individual scalability groups, render scale,
frame-rate cap and VSync.

## What's new since 0.3.0

### World

- **Frostholm replaces Red Sands:** a snow island with snow-capped pines, roadside snowbanks, a
  deep-snow chalet village, plowed winter passes and falling snow.
- **Chicago-style Harbor Isle and Big Sur coast:** a Lakefront Trail with revetments, boathouses
  and park groves; an elevated, nearly level 606-style viaduct trail with planted beds and a wild
  belt below; a street-grid city of brick walk-ups, greystone three-flats, storefronts, street
  lamps, furniture and parked cars beneath a downtown skyline; and a Big Sur-style coast road with
  guardrails, gravel shoulders, turnouts and dense Megascans sea cliffs.
- **Connected road network:** a single 22-junction, 37-road planar graph with overpasses, a
  roundabout, no flat crossings and sharper climbing character per region.
- **Dynamic daylight, weather and world life:** an automatic daylight arc from sunrise through
  dusk to night (with street lamps throwing warm light pools and an automatic bike headlight), 3D
  world-space rain with wet roads, puddles, road splashes and tyre spray, plus bobbing harbour
  boats, soaring birds and wind gusts in the trees and grass.
- **Richer roadsides:** 4K Megascans dirt paths, 3D wildflowers, woodland deadfall and leaf
  litter, aged forest stands with glades, road stencils and junction markings.

### Riding and trainers

- **Junction turns and free riding:** choose your direction at multi-way forks mid-ride, and keep
  riding seamlessly past the end of a one-way route.
- **Reverse routes and route builder:** ride any built-in route in reverse, start from any named
  junction or region transition, or build custom routes over the road network.
- **RoboPacers and 3D PR ghosts:** ride solo, with one RoboPacer or in a group of five (tunable
  W/kg, drafting, smooth overtakes and a 10-second lead-in assist), and race 3D PR ghosts
  replaying your best climb efforts.
- **Updated bike feel and cameras:** Chase is now the default view alongside Cockpit (with a live
  stem-mounted bike computer showing power, speed, cadence, grade and heart rate), Eyes and
  Steady/Dolly, with cadence-synced bike sway scaled by effort zone, speed-scaled FOV, Free Look
  mouse panning and automatic head-pitch lift on climbs.
- **Trainer controls:** manage your trainer from the pause menu, click an active sensor to
  disconnect it, and see a clear prompt if you start a ride with no trainer connected.

### Workouts and training

- **Workout library and compliance:** categorised built-in workouts, live interval compliance
  tracking and a Finish Workout summary.
- **Workout builder:** create custom block and ramp workouts in-game and save them as Zwift
  `.zwo` files.
- **Multi-week training plans:** follow structured plans with progress tracking, out-of-order
  session completion and direct session launch.
- **FTP tools:** automatic FTP detection from rides, ramp tests scored to failure and a
  weight-based starting FTP suggestion on first launch.

### Menus and HUD

- **First-run setup:** a welcome modal lets you choose metric or imperial units and suggests a
  starting FTP.
- **Routes page and ride dock:** compact route cards with descriptions, completion badges,
  reverse toggle, satellite biome map and grade-coloured elevation profiles, plus an in-ride dock
  for camera views, graphs, HUD toggle, Free Look, time of day, weather and mid-ride route
  switching.
- **HUD and stats:** HUD scale slider (70–125%), responsive layout on narrow screens, optional
  frame-rate counter, all HUD colours unlocked from the start, Ride History on the main menu, an
  Advanced Statistics view and a Settings > Credits tab.
- **Kit and language:** the menus use American English; the Kit tab adds two darker skin tones
  and fingerless gloves you can switch on or off, previewed against a neutral grey backdrop.

### Phone companion

- **Zero-install phone bridge:** the game serves a local HTTPS web app over Wi-Fi (installable to
  your home screen as a PWA) to pair Bluetooth trainers and heart-rate straps through your phone.
- **Second bike computer and remote:** works even with no sensors paired, showing 3-second power
  with zone bar, speed, cadence, grade, heart rate and the route profile, plus one-tap controls
  for pause, camera view, HUD toggle, trainer difficulty, mid-ride route switching and workout
  controls (intensity +/-5%, skip step, ERG on/off).

### Graphics and performance

- **Automatic preset suggestions:** on your first rides the game watches your frame rate and
  suggests a better quality preset without stopping the ride (you choose whether to apply it, or
  turn suggestions off).
- **Frame-rate and streaming improvements:** Lumen, virtual shadow map, volumetric cloud, TSR and
  texture pool tuning; progressive staggered grass fade and long-range shrub loading; view-switch
  stutter removed; returning to the start menu no longer reloads the whole level; and frozen menu
  backdrops capped at 60 FPS.
- **Leaner release tarballs:** production builds strip debug symbols into a separate archive and
  exclude Vulkan debug and validation layers (~0.55 GB smaller).

### Audio

- **Directional biome soundscape:** real-time cycling and environmental audio with smooth
  crossfades between town, forest, sea and snow, elevation-faded surf, time-of-day songbirds
  scaled by biome and distinct tyre sound on dirt and gravel.
- **Sounds tab:** balance audio levels in Settings > Sounds.

### History and export

- **Import and export:** import FIT, GPX and Zwift rides; export rides as GPX (alongside FIT) and
  custom workouts as `.zwo`.
- **Strava:** a ride's Upload to Strava opens Strava's upload page beside the folder holding the
  ride's `.fit` file (or uploads it directly if you've set up a Strava API token).
- **Ride review:** ride history and post-ride summaries show power curves beside power zones,
  along with ride time, regions and XP.

## Known issues

- Rare GPU device loss (about 1 in 50 rides).
- Rare hang on load and rare crash on quit.
- The world's look is still being improved toward its target: verge grass is thin in places, and
  harbour buildings still repeat.

## Credits

- **Five Birch trees pack (lowpoly, LODs)** by LOLIPOP,
  https://www.fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29, licensed under
  [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Its bark and leaf textures were
  resized and repacked, and its lower LODs dropped, for Nanite.
- Other trees, plants, rocks and ground scans are from Fab under its Standard License. See
  **Settings > Credits** in-game for full asset credits.
