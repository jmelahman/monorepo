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

## What's new since the last test build (22 December, 06:44)

- **Standing pedalling:** the rider comes out of the saddle on sprints and steep climbs, and now
  and then on a long climb.
- **TT rider:** real fists on the aerobars, forearms on the arm rests, and elbows and hands turned
  properly when standing.
- **Wind on the bridges:** recorded storm wind fades in on each bridge deck.
- **Ride sound:** it is made on the audio thread, so slow frames no longer leave gaps.
- **Coast guardrails:** grey steel instead of near-black, with matching post feet and plants kept
  clear of the rail.
- **Plants:** shrubs, wildflowers and ferns no longer glare grey-white, and light comes through
  their leaves.
- **The Moor:** peat, stones and heather fill the gaps in the heath, tors sit on the slopes, the
  sand track carries on under the path, and the black heath clumps are lit like other leaves.
- **East bridge** (Moor to Frostholm): the missing 400 m of road surface is back.
- **Fence and bench timber:** drawn with its own material instead of the grey default.

## Please check

1. **Standing:** sprint, then ride a steep climb at a low cadence, in Chase and cockpit view, on a
   road bike and the TT bike (`-RideBike=tt_ion`). Does the rider rise and sit smoothly?
2. **TT rider:** do the hands and elbows look right on the aerobars and on the base bar?
3. **Coast guardrails** (Grand Tour, from about 2.5 km): grey steel, feet on the ground, no plants
   through the rail?
4. **The Moor:** are the gaps filled, and do the tors and sand track look like they belong?
5. **Leaves:** do any shrubs or ferns look white, or nearly black?
6. **Sound:** on a bridge, does the wind come and go smoothly? Do you hear any gaps or clicks?
7. **Frame rate:** especially on the Moor and on High, does it stay comfortable?

## Not in yet

- **Drinking, looking back and changing grip:** the rider doesn't do these yet.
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
