# Veloverse test build (after 1.0.0)

Veloverse is a free, open cycling sim built in Unreal Engine 5.8 for Linux (Vulkan). Clip into a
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

Each route's climbs are timed separately, so a best on one doesn't count on another.

## Installing

This is a test build for Linux x86-64 with a Vulkan GPU, packed as
`veloverse-linux-<date>-<time>.tar.gz`. It unpacks to one folder, `package_snap`:

```sh
tar -xzf veloverse-linux-<date>-<time>.tar.gz
cd package_snap/Linux && ./Veloverse.sh
```

NixOS can't start the game directly. Run it through the repo's build environment instead, from
`veloverse/` in a checkout:

```sh
nix run . -- --here /full/path/to/package_snap/Linux/Veloverse.sh
```

The folder can sit anywhere, and you can delete it to uninstall. Your profile, rides, workouts
and segment bests are kept in `~/.config/Veloverse`, shared with other builds of the game. Copy
that folder first if you want to go back to exactly how it was.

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

## What's new since 1.0.0 (7 December)

- **Music:** a menu theme that fades out as you set off, short tunes when you finish a ride or a
  workout or set a new best, and a Music volume in Settings > Sounds.
- **New rider and bikes:** a more detailed rider and road bike. In Settings > Kit you can now
  choose a male or female rider and one of eight bikes (road, endurance, gravel and time trial,
  two colors each).
- **New sounds:** the bike now sounds like a bike. A pedalling loop follows your cadence and
  power, coasting and freewheel ticking fade in when you stop pedalling, and the wheel winds down
  as you roll to a stop. A tick counts down the last five seconds of each workout block, and a
  chime marks the start of a timed climb or a new lap of a looping route. The bike sounds follow
  the Bike slider; the ticks and chime follow Music volume.
- **Strava:** connect your account in Settings > Strava, then upload a ride from its review and
  open it with View on Strava, or turn on automatic upload. You need your own free Strava API app
  (Strava asks for a subscription); the page walks you through it.
- **Harbor Isle:** a walking pair and a passing cyclist on the promenade, and boats that keep
  bobbing when you arrive at the harbor in the middle of a ride.
- **Greenwood:** a floor of ferns and leaf litter under the trees.
- **Coast and mountains:** continuous guardrails with finished ends on the coast road, repaired
  sea cliffs at the turnouts, layered rock walls on Vael, and cleaner snow, rocks and road edges
  on Frostholm.
- **Paths:** grass now stops at the edge of the gravel paths.

## Please check

1. **Menu music and ride tunes:** the music loops without a jump, fades when you ride, and comes
   back afterwards. Finish a ride and a workout. Is the Music slider right?
2. **Rider and bikes** (Settings > Kit): try the male and the female rider, and all eight bikes:
   Road Midnight, Road Coral, Endurance Jade, Endurance Pearl, Gravel Ochre, Gravel Sage, TT Ion
   and TT Orchid. Look for hands, feet and hips coming off the bike, the bike computer sitting
   wrong, and colors landing on the wrong part. Every bike is open for now; unlocking by level
   comes later.
3. **Choices stick:** pick a rider and bike, quit, start again. Are both still chosen?
4. **Sounds** (nobody has listened to them in the game yet):
   - Can you hear the bike under the wind and tires, especially at speed?
   - Stop pedalling and start again. Is the crossfade between pedalling and coasting clean?
   - On a long pedal and a long coast, is there a click where a loop repeats?
   - Does the ticking sound right while coasting, and as you slow to a stop?
   - In a workout, listen for the countdown ticks; on a climb or a new lap, the chime. Are they
     the right volume? The chime lasts 2.7 seconds: is that too long?
5. **Strava:** connect, upload one ride, open the link, then upload the same ride again.
6. **Harbor boats:** start in Greenwood and ride into the harbor. Are the boats moving?
7. **Greenwood:** does the forest floor look right, is anything growing on the road, and is the
   frame rate still comfortable?

## Not in yet

- **Unlocks on screen:** every bike and kit is open. The levels and goals that will earn them
  aren't shown anywhere yet: no locks, progress or unlock messages.
- **A brake sound:** the game has no braking to play it on.
- **Windows:** this test build is Linux only.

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
