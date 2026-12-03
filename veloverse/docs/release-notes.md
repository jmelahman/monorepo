# Veloverse 0.3.0 preview

Veloverse is a free, open cycling sim. Its world is five islands: **Harbour Isle** in the middle,
and four more round it, one for each biome, each joined to Harbour Isle by two bridges. It is
still a preview. The world is complete end to end, but much of it is a first pass.

- **Harbour Isle:** the coast, and a harbour town with boats, piers and a lighthouse. A coast
  road rings it, much of it along cliff tops, and every route starts on the quay.
- **Greenwood** (southwest): forest.
- **Vael** (northwest): the mountain, about 1,150 m high; its road tops out at about 435 m.
- **The Moor** (northeast): open heath, with tors and a wind farm.
- **Red Sands** (southeast): desert, with mesas and hoodoos.

## Routes

Because every island hangs off Harbour Isle, a route can visit any of them without the others,
and none rides a road twice. Pick one under "Route" on the start page.

| Route | km | Climb m | Islands |
| --- | --- | --- | --- |
| The Grand Tour | 87.6 | 1483 | all four (the default) |
| Harbour Isle | 28.1 | 180 | the coast road alone |
| Greenwood Loop | 43.3 | 448 | Greenwood |
| Vael Loop | 37.9 | 588 | Vael |
| Moor Loop | 44.7 | 558 | The Moor |
| Red Sands Loop | 46.0 | 428 | Red Sands |
| Woods and Peaks | 53.1 | 856 | Greenwood, Vael |
| The Highlands | 54.5 | 966 | Vael, The Moor |
| Heath and Sand | 62.6 | 806 | The Moor, Red Sands |

Each route's climbs are timed separately, so a best on one doesn't count on another. The roads
were rerouted in 0.3.0, so segment bests from 0.2.0 stay in your history but start over here.

## Installing

You need Linux x86-64 with a Vulkan GPU. The build is a tarball, `veloverse-linux-<date>.tar.gz`.

```sh
tar -xzf veloverse-linux-<date>.tar.gz          # unpacks to package_snap/Linux
cd package_snap/Linux && ./Veloverse.sh
```

The game folder can sit anywhere, and you can delete it to uninstall. Your profile, rides and
segment bests are kept in `~/.config/Veloverse`, so they survive a new build. Delete that folder
to start over.

Extra arguments pass through to the game, for example:

- `./Veloverse.sh -RideRoute="Woods and Peaks"` picks a route by its name.
- `-RideFrom=Vael` starts on Vael. Any island on the route works, or "The Coast".
- `-RideFtp=230` sets your FTP for one ride.

## Riding

- **W / Up** adds power and **S / Down** takes it away.
- **Esc, P or Space** pauses.
- In a workout, **[** and **]** make it easier or harder by 5 %, **N** skips a step, and **E**
  turns ERG on and off.

The start page sets up a ride:

- **Power** comes from the keyboard, or from a simulated smart trainer that behaves like a real
  one, ERG included. **Bluetooth** (experimental) connects a smart trainer or power meter, and a
  heart-rate strap, through BlueZ; pick the trainer under "Trainer", or start with
  `-RideTrainer=ble`. It needs BlueZ and libdbus, and hasn't been tried on many trainers yet.
- **Route preview:** the route's profile, its timed climbs, and where you start ("Start in": any
  island on the route).
- **Workouts:** pick one, or just ride.
- **Your level** and XP are shown.

Video settings are on the start and pause menus: an overall quality, each scalability group,
render scale, a frame-rate cap, VSync and the window.

## New in this preview

- **A lakefront start and a raised city trail.** Every route leaves the quay on a smoother
  lakefront trail beside the water, then turns at a square junction onto a raised rail-trail
  through the city, after Chicago's 606. Its deck is nearly level now (no stretch over about 4%),
  with planted beds down both sides: turf, prairie grasses, shrubs and young birch and beech.
- **A city instead of towers on a hillside.** Street grids of brick walk-ups and townhouses,
  front yards, parkways, driveways, street trees, lamps and parked cars, with a skyline beyond.
- **Fixes from the last QA ride:** level lawns beside the harbour street (no more pits), even
  grass on both sides of it, no cars sunk in the road, no plants on the lakefront promenade, and
  birches standing in their beds rather than on the trail.
- **A lighter evening.** The evening sun sits a little higher and warmer than before.
- **Lamps at dawn and dusk.** The street and trail lamps light on mornings, evenings and under
  heavy cloud, and the bike's headlight comes on with them (and still in deep shade).
- **A wild belt below the raised trail:** tall trees and long grass whose crowns rise past the
  deck, and a paved lakefront promenade right up to the trail's edge.
- **The eyes view looks 3 degrees higher**, as does the over-the-bars view.
- **Menus:** routes list "Regions" rather than "Islands", the stats header lines up, and the Kit
  preview stands before a neutral grey backdrop.

## New in 0.3.0

- **Redesigned menus.** The start page, route picker, sensors, settings, stats and ride review
  were redrawn and set in Inter.
  - The route picker draws the island map, with each route's line and profile.
  - The start screen looks out over Vael's road.
  - Stats show your power curve over time. The ride review adds the ride's power curve, time in
    zones, cadence and form.
  - Sensors lists the Bluetooth devices it finds.
- **Settings:** new World and Ride pages, upscaling presets, and imperial units throughout,
  the HUD included.
- **A reshaped world.**
  - The islands are carved by erosion, and Vael is far taller.
  - The roads bend round the land instead of cutting through it.
  - Half of Harbour Isle's shore is sea cliff, with the coast road along the top and sea stacks
    standing off it.
  - Denser, more varied ground: wildflowers, woodland floor, verge turf, scree and shore debris.
  - Meadows of knee-high grass run right up to the road, with a deep green floor beneath that
    no longer shows through, and no green grass on the desert or the beaches.
  - Dirt and gravel paths sit flush in the ground with soft, wandering edges; across the dunes
    they're a packed track in the sand.
- **Morning and evening light.** Pick a morning for a low, pale sun, cool blue shadows and mist
  over the sea, or an evening for a warm, low sun, haze and stronger light shafts.
- **Roads that age.** Near the harbour the road is smooth and freshly lined. Toward the wilds it
  wears to cracks, patches and soil at the edges.
- **Harbour Town and the bike trail.** Out of the harbour and back in, the route rides a
  concrete promenade trail with rubber shoulders, a yellow centre line, steel railings and lit
  swan-neck lamps, framed by stone entrance arches and 35 coastal houses, with fishing boats,
  sailboats and a launch moored at the quay.
- **Real trees.** Beech, birch, pine, windswept pine and dead snags, planted by species: pine
  climbs above the beech, birch grows in stands, and the windswept pines and snags gather toward
  the treeline.
- **A new bike and rider.** An aero road bike whose wheels roll, cranks turn, pedals tilt with the
  rider's ankling and fork steers into bends, and a rider with stitched jersey pockets, bib
  grippers and sock cuffs whose effort shows: easy, steady or hard by your watts per kilo.
- **Your rider, your kit.** Settings has a new Kit page: pick a skin tone and hair colour, and the
  colours of the jersey, its accent, bib shorts, socks, helmet and shoes. Your picks are kept in
  your profile.
- **Signs of people and landmarks.** Fields fenced along the coast roads, with timber gates (some
  left open), stone bridge pylons, alpine lookouts with timber pavilions, wooden signposts,
  kilometre milestones, desert arches, hamlets on each island, cairns on the Moor's knolls and a
  ruined tower on Vael.
- **The Moor's heath:** heather, crowberry and sedge on its open ground.
- **A moving sea with shore surf.** Wind waves drift across the water and break in foam bands along
  beaches and piers.
- **Over the bars.** A cockpit view from the rider's eyes, with the bars and hands in front of you.
  Pick it from the ride dock.
- You ride, and the camera sits, in the right-hand lane.

## New in 0.2.0

- **Profile and ride log.** Set your FTP, weight and bike weight; the first run asks for them.
  - Every ride is saved with its summary: time, distance, climbing, average and normalised power,
    TSS, and best efforts.
  - The profile page lists recent rides and the past week's load.
  - Each ride is also written as a `.fit` file in `~/.config/Veloverse/Rides`, ready to upload to
    Strava or Garmin Connect. It is placed at Point Nemo, since the islands aren't on a real map.
- **Workouts with ERG.**
  - There are eight built in: sweet spot, VO2 max, threshold, over-unders, an endurance hour,
    sprints, a ramp test and a recovery spin.
  - Your own `.zwo`, `.erg` or `.mrc` files can go in `~/.config/Veloverse/Workouts`.
  - A HUD bar shows the blocks, the target, the time left in the step and what comes next. ERG
    holds the target on a trainer that supports it.
- **Segments.** Each route's climbs are timed segments.
  - A banner shows the next one coming up.
  - On a climb, the banner shows your time and your gap to your best (the ghost).
  - At the top, it shows your result: a new best, or where the effort ranks.
  - The ride summary lists every segment you rode.
- **Points and levels.** Rides earn XP:
  - for distance and climbing;
  - for each segment, with more for a new best;
  - for a finished workout.

  XP adds up to levels, and levels unlock HUD colours, which you pick on the profile page.
- The start page shows the version, so you can quote it in bug reports.

## Known faults

- Bluetooth is experimental. It has been tested against a simulated trainer, not yet a real one.
- The `.fit` file leaves out paused time. A ride paused halfway shows as one continuous effort.
- Segment bests are tied to the route as generated. Rerouted roads start them over, so 0.2.0's
  bests don't carry across.
- The landscape is 7 m a sample, so far slopes are still a little coarse.
- A precision warning about the sea plane may show in the log.
- Performance is 32–44 fps at 1080p on a Radeon 890M (integrated) at the default settings, and
  much lower through the city (about 11 fps in offscreen test rides there). Low is faster. There
  is no tuning yet.
- The city is a first pass: its buildings repeat, some windows are placeholder textures, and the
  trail's paving is plain.

## Credits

- **Five Birch trees pack (lowpoly, LODs)** by LOLIPOP,
  https://www.fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29, licensed under
  [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Its bark and leaf textures were
  resized and repacked, and its lower LODs dropped, for Nanite.
- The other trees, plants, rocks and ground scans are from Fab under its Standard License.
