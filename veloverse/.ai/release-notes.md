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
`veloverse-linux-<date>-<time>.tar.gz`. It unpacks to one folder, `package_<date>`, so it sits
beside an earlier build's folder without touching it:

```sh
tar -xzf veloverse-linux-<date>-<time>.tar.gz
cd package_<date>/Linux && ./Veloverse.sh
```

NixOS can't start the game directly. Run it through the repo's build environment instead, from
`veloverse/` in a checkout:

```sh
nix run . -- --here /full/path/to/package_<date>/Linux/Veloverse.sh
```

The folder can sit anywhere, and you can delete it to uninstall. Your profile, rides, workouts
and segment bests are kept in `~/.config/Veloverse`, shared with other builds of the game. Copy
that folder first if you want to go back to exactly how it was.

Extra arguments pass through to the game, for example:

- `./Veloverse.sh -RideRoute="Vael Alpine Loop"` picks a route by name.
- `-RideFrom=Vael` starts on Vael.
- `-RideFtp=230` sets your FTP for one ride.
- `-RideTrainer=ble` starts with Bluetooth (BlueZ on Linux, Windows' own on Windows).

## Riding

- **W / Up** adds power and **S / Down** takes it away when riding without a trainer.
- **Left / Right**, **A / D** or a click picks your turn at a junction fork.
- **Esc, P or Space** pauses.
- In a workout, **[** and **]** adjust intensity by 5%, **N** skips a step, and **E** toggles ERG.

Pair a Bluetooth FTMS smart trainer, power meter and heart-rate strap directly over
Bluetooth (BlueZ / libdbus on Linux; on Windows its own Bluetooth, not yet tried with a real
trainer), or bridge them through your phone over Wi-Fi. Video settings are on
the start and pause menus: overall quality, individual scalability groups, render scale,
frame-rate cap and VSync.

## What's new since the last test build (22 December, 19:25)

- **Rider:** drinks from a bottle, looks back and changes grip now and then. Cleaner sleeve hems,
  wrists and thumbs, and the female rider's arms on the TT bike are fixed.
- **Power panel:** power on the left and zone on the right, an optional 3 s average, and the bike
  computer shows your choice of stats. Edit it in Settings > Power panel.
- **Pacer:** legs turn at a normal cadence, the bike sits on the road, and drafting is fairer:
  a follower settles behind and it takes real effort to pass.
- **Climb difficulty:** now changes how hard climbs feel to the bike as well as on the trainer;
  at 0% any pedalling gets you up.
- **Kits:** every kit colourway is open from level 1. Bikes still unlock by level.
- **Music:** a calm song on the start screen.
- **Camera:** higher and wider on fast descents; the rear wheel no longer shakes sideways.
- **Midday light:** brighter shade on a clear day.
- **The Moor:** rocks sit on the ground, and a broken rock outcrop stands beside the road.
- **Road:** nothing stands on it; the lighthouse is now on its own islet.
- **Frame rate:** faded-out grass is no longer drawn (much faster on some crests), and still
  plants' shadows are cached.

## Please check

1. **Rider moments:** ride for several minutes in Chase and cockpit view. Do the drink, the look
   back and the grip change look natural?
2. **Descent** (Vael Alpine Loop, about 10.5 km): can you see the road ahead? Does the rear wheel
   run true?
3. **The Moor** (Grand Tour, about 58.7 km): does the outcrop look like rock?
4. **Pacer:** does drafting and passing feel right?
5. **Power panel:** is it easy to read while riding?
6. **Music:** does the start screen song loop cleanly?
7. **Frame rate:** does it stay comfortable, especially on crests?

## Not in yet

- **Frostholm pass ground and green shrub, thicker grass by the lane, the 606 intersection, wheel
  spray, walkers' clothes, the new goal and the harbour curves.**
- **Vael's slopes:** still to do.
- **Gestures:** the rider doesn't wave or gesture.
- **A brake sound:** the game has no braking to play it on.
- **Windows:** this test build is Linux only.

## Known issues

- Rare GPU device loss (about 1 in 50 rides).
- Rare hang on load and rare crash on quit.
- Small patches can show behind the female rider's knees.
- The world's look is still being improved toward its target: verge grass is thin in places, and
  harbour buildings still repeat.

## Credits

- **"Storm wind on bridge.wav"** (the wind on the bridges) by juskiddink,
  https://freesound.org/people/juskiddink/sounds/81187/, licensed under
  [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). High-passed, looped and level set.
- **Five Birch trees pack (lowpoly, LODs)** by LOLIPOP,
  https://www.fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29, licensed under
  [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Its bark and leaf textures were
  resized and repacked, and its lower LODs dropped, for Nanite.
- Other trees, plants, rocks and ground scans are from Fab under its Standard License. See
  **Settings > Credits** in-game for full asset credits.
