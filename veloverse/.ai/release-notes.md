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
beside an earlier build's `package_snap` without touching it:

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

## What's new since the last test build (21 December)

- **Unlocks:** riding now earns bikes and kits. Road Midnight is open from the start; the other
  bikes open at rider levels 2, 3, 5, 7, 10, 13 and 16, three kits at levels 4, 6 and 9, and four
  more kits for goals (ride every route, PRs on 3 climbs, 30 km in a week, 1,000 m climbed).
  Settings > Kit says what opens each, the start menu and ride summary show goal progress, and the
  summary offers "Try it on". A bike your profile already rides stays yours.
- **Rider movement:** the rider now leans into bends, pedals through the shoulders, breathes and
  reacts to speed and effort, with hands on the bars and feet on the pedals. The Motion setting
  scales it; Off keeps the plain animation.
- **Rider's hips:** the pinch at the hips and the faceted shorts are fixed, the shorts are matte,
  and the rider's textures stay sharp.
- **Power panel:** a grid of four stats you choose, under power, W/kg and zone. Set them in
  Settings > Power panel, or click one while paused. A stat with no sensor shows a dash.
- **Harbor promenade:** laid in concrete slabs with straight lawn edges, and a sharper dirt path.
- **Coast guardrails:** fitted end to end, bent round tight corners, with their tops in line.
- **Vael:** darker, more varied grass with no mint or blue cast, and more broken-up rock.
- **Sea sound:** the surf now fades with distance, height and trees as you leave the coast.
- **Grass:** how far grass is drawn is now separate from what is kept loaded, nearby grass arrives
  first, and the Moor keeps more graphics memory free.
## Please check

1. **Unlocks:** finish a ride and read the summary. Do the level, unlock and goal bars make sense
   and fit on screen? Open Settings > Kit: does each locked bike and kit say how to get it? To
   look at a locked bike anyway, start with `-RideBike=tt_ion` (or another bike's name).
2. **Rider** (Chase view, and look left or right): hips, thighs and shorts through the pedal
   stroke, for both riders. Does the movement look natural in bends, at speed and coasting? Do
   hands or feet slip off?
3. **Power panel:** choose your four stats, quit and start again. Are they still there?
4. **Harbor promenade:** ride the Harbor & Viaduct Loop. Do the slabs and lawn edges look real up
   close?
5. **Coast guardrails** (Grand Tour, from about 2.5 km): any gaps, steps, overlaps or rails
   floating off the road?
6. **Vael:** is the grass a believable colour, and the rock less blotchy?
7. **Sea sound:** ride from the coast into Greenwood. Does the surf fade away smoothly?
8. **Frame rate and grass:** especially on the Moor and on High, does it stay comfortable, and can
   you see where the grass ends?
## Not in yet

- **Standing pedalling:** the rider stays in the saddle.
- **Wind on the bridges.**
- **Vael's slopes:** only its grass and rock changed; the slopes themselves are still to do.
- **Walkers:** no new ones since the last build.
- **Gestures:** the rider doesn't wave or gesture.
- **A brake sound:** the game has no braking to play it on.
- **Windows:** this test build is Linux only.
## Known issues

- **East bridge** (Moor to Frostholm): there is no road surface for about 400 m mid-span. A fix is
  under way and is not in this build.
- **Grey-white leaves:** some shrubs and flower leaves along the harbour viaduct, and some plants at
  Vael, have no colour. The 21 December build has the same viaduct shrubs.
- **Black coast rail:** the coast guardrail looks near-black in the game. The 21 December build has
  it too.
- Rare GPU device loss (about 1 in 50 rides).
- Rare hang on load and rare crash on quit.
- Small patches can show behind the female rider's knees.
- The world's look is still being improved toward its target: verge grass is thin in places, and
  harbour buildings still repeat.

## Credits

- **Five Birch trees pack (lowpoly, LODs)** by LOLIPOP,
  https://www.fab.com/listings/b993c6a4-09bc-4cb4-a0a3-0cfa68299d29, licensed under
  [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Its bark and leaf textures were
  resized and repacked, and its lower LODs dropped, for Nanite.
- Other trees, plants, rocks and ground scans are from Fab under its Standard License. See
  **Settings > Credits** in-game for full asset credits.
