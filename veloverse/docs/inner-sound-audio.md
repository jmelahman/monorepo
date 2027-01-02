# Inner Sound's recorded sounds

Inner Sound (`/Game/World_v2/L_World_v2`) plays 28 of the
[recordings](audio/world-sounds.md). The live world does not load them. The runtime rules are
[world life audio](world-life-audio.md)'s: nothing touches an actor on the audio thread, and the
game thread hands over values only.

## Where each plays

The region is the HUD's stretch label. Beds cross over with a 4.5 s time constant and placed
sounds with 0.3 s; a teleport or map jump releases in 45 ms and rises again in about 1 s.

| Sound | Heard |
| --- | --- |
| `waterfront_quiet`, `city_hum`, `people_square`, `people_quiet_street` | Lakefront; the square by distance, the quiet street away from it |
| `cay_surf`, `cay_palms` | Turquoise Cay; surf by distance to the sea, palms by tree cover |
| `terraces_insects_a`, `_b` | Olive Steps and other dry hills, by day |
| `jade_birds_stream`, `jade_frogs` | Jade Gorge |
| `crown_wind` | The Crown and high ground |
| `night_crickets`, `evening_insects` | by time of day |
| `waterfall_near`, `_far` | Jade Falls: near fades out from 25 to 80 m, far carries to 340 m |
| `stream_1`, `_2`, `river` | distance to the headwater, the gorge stream and the river |
| `steam_bubbling`, `steam_hiss` | the vents |
| `rigging`, `rope_creak_1`, `_2` | the moorings |
| `night_owl_1`, `_2`, `glacier_crack_1`, `_2` | rare calls, one at a time |
| `cave_drips` | inside Lantern Cut |

The levels and ranges are in
[InnerSoundAudio.h](../Veloverse/Source/Veloverse/Public/InnerSoundAudio.h), tested by
`tests/inner_sound_audio_test.cpp`. With both falls recordings present the generated roar is
off; without them it plays. The moor, coast and harbour beds duck where Inner Sound's own beds
cover them, and the forest bed ducks in Jade Gorge and Basalt.

The headwater stream is over 150 m from every road away from the falls, so `stream_1` is in
practice heard only near the top of the falls.

`-RideLifeAudioLog` logs `RIDE inner start`, `stop` and `call` lines. Loading logs
`RIDE inner: loaded N/28 recordings, X MB`. All of it is under the Ambience slider.

## Levels

The gains are no longer the suggested ones. They were set with the bike, wind and tyres at
25 km/h in the mix, so that places sit within about 4 dB of each other, stay under the bike and
leave the falls clearly loudest. RMS dBFS of the offline render at the default volumes; the bike
is -43.2 throughout (-38.4 in the storm). "World" is everything but the bike.

| Place | World before | World after | Mix before | Mix after |
| --- | --- | --- | --- | --- |
| Lakefront | -36.5 | -32.4 | -34.7 | -31.1 |
| Moorings | -37.0 | -31.4 | -35.0 | -30.1 |
| Cay | -37.2 | -32.0 | -35.3 | -30.7 |
| Dune | -32.4 | -32.4 | -31.1 | -31.1 |
| Olive Steps, day | -33.4 | -33.0 | -31.9 | -31.6 |
| Olive Steps, night | -33.3 | -33.2 | -31.9 | -31.8 |
| Jade Gorge, day | -29.7 | -33.4 | -28.5 | -32.0 |
| Jade Gorge, night | -29.7 | -33.0 | -28.5 | -31.6 |
| West coast | -32.2 | -32.2 | -30.9 | -30.9 |
| Basalt | -29.6 | -33.0 | -28.5 | -31.6 |
| Crown | -37.0 | -31.6 | -35.0 | -30.3 |
| River | -36.6 | -32.6 | -34.7 | -31.2 |
| Stream | -29.2 | -30.9 | -28.0 | -29.6 |
| Cave | -39.3 | -34.7 | -36.9 | -33.1 |
| Falls ride-past | -24.6 | -24.7 | -23.6 | -23.7 |
| Falls, music and rain | -18.8 | -18.8 | -17.9 | -17.9 |

The loudest render, falls with music and rain, peaks at -3.9 dBFS (-3.3 before the soft clip).
"Before" is the mix of the first build, which the renderer could not yet compare with the bike.

## Treatment

- **Cuts** (`world_sounds.py`): high-passes against rumble on the town, crowd, rigging, birds,
  stream, steam, insect and drip cuts; low-passes on the stream, insects and rope creaks. The
  crowd loops are levelled 3:1 above their usual voice, and the drips' few loud hits are held
  down (10:1) so the quiet drips carry.
- **Air:** the falls, river, streams, vents and glacier cracks lose highs with distance, through
  one low-pass per sound.
- **Cave:** half the drips is sent into the existing cave echo.
- **Crowds:** one read head each, so a voice is never heard again half a loop later; the square
  is panned toward where it is.

`FMixer::Step()` with every loop, air filter and call sounding takes 15 ms per second of audio
(1.5% of one core, -O2 on the build machine); before this treatment it took 12 ms.

## Memory

76 MB with all 28 loaded: they are held as mono 16-bit and freed with the pawn's audio when the
world changes. A missing file or credit leaves that sound silent.

## Data

- `Content/Audio/inner_sound_field.bin`: the same grid as the live world's `sound_field.bin` (sea
  distance and direction, tree cover), from v2_1's height and placements. Rebuild after either
  changes: `nix develop -c python3 scripts/make_sound_field.py --inner-sound`. Nothing rebuilds
  it automatically; `OC_PKG_INNER_SOUND=1` packaging refuses to build without it or any of the
  28 recordings listed in `InnerSoundAudio.h`.
- [InnerSoundPlaces.h](../Veloverse/Source/Veloverse/Public/InnerSoundPlaces.h): river,
  moorings, square, vents and glacier, generated by `scripts/make_inner_sound_places.py`.
- `scripts/render_inner_sound.py` renders the mixing code offline to one WAV per place and a
  `listen.html`, with the bike, wind, tyres and cave echo, without birds or traffic. Its bike
  sounds are a copy of `RideAudio.cpp`'s formulas.

## Not covered

- **Goat and sheep:** herds placed on Inner Sound, with positions fed to the existing emitters.
- **`pass_bike_2`:** an event when the rider passes or is passed, with the other rider's side.
- **`tram_pass`:** a moving tram whose position reaches the audio state.
