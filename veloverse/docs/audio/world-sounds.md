# The world's recorded sounds

The waterfall, animals, harbour, town, night and Inner Sound recordings the user approved by ear
on 1 Jan 2027 (from preview cuts). [world_sounds.py](../../scripts/world_sounds.py) cuts them
all, as 44.1 kHz 16-bit WAVs, with one command from `veloverse/`:

```sh
nix develop -c python3 scripts/world_sounds.py
```

It uses the Freesound original when one is anywhere under `OC_FAB_AUDIO` (downloads go in
`originals/` there, keeping Freesound's file names) and the public MP3 preview otherwise.
`OC_AUDIO_OUT` moves the output from `Veloverse/Content/Audio`. Recordings stay out of git.

Licences were re-read from each Freesound page on 1 Jan 2027. Titles and the attribution CC BY
needs are in [audio_credits.py](../../scripts/audio_credits.py), `CREDITS.txt` and Settings >
Credits. klankbeeld (`cay_surf`, `people_square`) also asks that the raw files are not
redistributed as stock.

**In the game today:** `hull_lap` and `cow_1..3` play wherever their slots do, and 28 more
play on Inner Sound ([how](../inner-sound-audio.md)). `goat_1..3` and `sheep_1..3` have slots
but no herd. `pass_bike_2` and `tram_pass` have no code. A recording plays only when the WAV and
a `CREDITS.txt` naming it are both in the game's `Content/Audio`.

Gains are the suggested linear starting points; Inner Sound's have since been balanced
([levels](../inner-sound-audio.md#levels)). "Levelled" holds loud moments down. A loop quieter than its group was held back by the peak limit.

| File | Code | Where | Shape | Gain | Source | Licence | Cut |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `waterfall_near` | Inner Sound, plays | at waterfalls: near within a few tens of metres, far beyond; crossfade by distance | 60 s loop, stereo, -15.0 LUFS | near 0.30, far 0.15 | [849934](https://freesound.org/people/Hear_it_use_it/sounds/849934/) Hear_it_use_it | CC BY 4.0 | from 13 s; high-passed, made into a loop, level set |
| `waterfall_far` | Inner Sound, plays | at waterfalls: near within a few tens of metres, far beyond; crossfade by distance | 60 s loop, stereo, -22.0 LUFS | near 0.30, far 0.15 | [849934](https://freesound.org/people/Hear_it_use_it/sounds/849934/) Hear_it_use_it | CC BY 4.0 | from 13 s; high-passed and low-passed, made into a loop, level set |
| `cow_1` | slot `cow_1..3`, plays | the live Highland herd | 1 s call, mono, peak 0.65 | the mixer's cow call gain | [181955](https://freesound.org/people/qubodup/sounds/181955/) qubodup | CC0 1.0 | from 43.3 s; mixed to mono, high-passed, faded, level set |
| `cow_2` | slot `cow_1..3`, plays | the live Highland herd | 2.52 s call, mono, peak 0.65 | the mixer's cow call gain | [233130](https://freesound.org/people/JarredGibb/sounds/233130/) JarredGibb | CC0 1.0 | from 0.78 s; mixed to mono, high-passed, faded, level set |
| `cow_3` | slot `cow_1..3`, plays | the live Highland herd | 1.88 s call, mono, peak 0.65 | the mixer's cow call gain | [233133](https://freesound.org/people/JarredGibb/sounds/233133/) JarredGibb | CC0 1.0 | from 0.52 s; mixed to mono, high-passed, faded, level set |
| `goat_1` | slot `goat_1..3`, no herd | goat herds, when there are any | 1.02 s call, mono, peak 0.65 | the mixer's goat call gain | [581240](https://freesound.org/people/Kinoton/sounds/581240/) Kinoton | CC0 1.0 | from 0.32 s; mixed to mono, high-passed, faded, level set |
| `goat_2` | slot `goat_1..3`, no herd | goat herds, when there are any | 1.4 s call, mono, peak 0.65 | the mixer's goat call gain | [722658](https://freesound.org/people/aisselles/sounds/722658/) aisselles | CC0 1.0 | from 0.9 s; mixed to mono, high-passed, faded, level set |
| `goat_3` | slot `goat_1..3`, no herd | goat herds, when there are any | 1.06 s call, mono, peak 0.65 | the mixer's goat call gain | [200333](https://freesound.org/people/jsbarrett/sounds/200333/) jsbarrett | CC0 1.0 | from 1.42 s; mixed to mono, high-passed, faded, level set |
| `sheep_1` | slot `sheep_1..3`, no herd | sheep on the Moor, when there are any | 1.8 s call, mono, peak 0.65 | the mixer's sheep call gain | [710300](https://freesound.org/people/michaelperfect/sounds/710300/) michaelperfect | CC0 1.0 | from 0 s; mixed to mono, high-passed, faded, level set |
| `sheep_2` | slot `sheep_1..3`, no herd | sheep on the Moor, when there are any | 1.75 s call, mono, peak 0.65 | the mixer's sheep call gain | [692900](https://freesound.org/people/satoristudios3/sounds/692900/) satoristudios3 | CC0 1.0 | from 0.15 s; mixed to mono, high-passed, faded, level set |
| `sheep_3` | slot `sheep_1..3`, no herd | sheep on the Moor, when there are any | 1.3 s call, mono, peak 0.65 | the mixer's sheep call gain | [210511](https://freesound.org/people/Yuval/sounds/210511/) Yuval | CC0 1.0 | from 1.29 s; mixed to mono, high-passed, faded, level set |
| `night_crickets` | Inner Sound, plays | grassland at night | 40 s loop, stereo, -24.0 LUFS | 0.15 | [530978](https://freesound.org/people/TimoSchmied/sounds/530978/) TimoSchmied | CC BY 4.0 | from 13.5 s; high-passed, made into a loop, level set |
| `evening_insects` | Inner Sound, plays | meadows at dusk | 40 s loop, stereo, -24.0 LUFS | 0.15 | [701473](https://freesound.org/people/kevp888/sounds/701473/) kevp888 | CC BY 4.0 | from 158.5 s; high-passed, made into a loop, level set |
| `night_owl_1` | Inner Sound, plays | woods at night, one call every 20 to 60 s | 2.31 s call, mono, peak 0.65 | as a woodland bird call | [202917](https://freesound.org/people/sean.townsend/sounds/202917/) sean.townsend | CC BY 3.0 | from 6.66 s; mixed to mono, high-passed, faded, level set |
| `night_owl_2` | Inner Sound, plays | woods at night, one call every 20 to 60 s | 2.5 s call, mono, peak 0.65 | as a woodland bird call | [59229](https://freesound.org/people/Sparrer/sounds/59229/) Sparrer | CC BY 4.0 | from 19.3 s; mixed to mono, high-passed, faded, level set |
| `hull_lap` | slot `hull_lap`, plays | moored hulls in the harbour | 30 s loop, mono, -28.2 LUFS | the mixer's hull gain | [361112](https://freesound.org/people/YleArkisto/sounds/361112/) YleArkisto | CC BY 4.0 | from 135.5 s; mixed to mono, high-passed, made into a loop, level set |
| `rigging` | Inner Sound, plays | marina, near masts, in wind | 40 s loop, stereo, -23.0 LUFS | 0.15 | [658517](https://freesound.org/people/kevp888/sounds/658517/) kevp888 | CC BY 4.0 | from 1 s; high-passed, made into a loop, level set |
| `rope_creak_1` | Inner Sound, plays | moored boats, now and then | 3 s call, mono, peak 0.65 | as a bird call | [145721](https://freesound.org/people/Rmutt/sounds/145721/) Rmutt | CC0 1.0 | from 31.1 s; mixed to mono, high-passed, low-passed, faded, level set |
| `rope_creak_2` | Inner Sound, plays | moored boats, now and then | 2.8 s call, mono, peak 0.65 | as a bird call | [145721](https://freesound.org/people/Rmutt/sounds/145721/) Rmutt | CC0 1.0 | from 54.2 s; mixed to mono, high-passed, low-passed, faded, level set |
| `waterfront_quiet` | Inner Sound, plays | Harbour Isle lakefront | 40 s loop, stereo, -24.2 LUFS | 0.22 | [682200](https://freesound.org/people/HenKonen/sounds/682200/) HenKonen | CC0 1.0 | from 6.5 s; high-passed, made into a loop, level set |
| `tram_pass` | none yet | Tram Yard, one per tram | 8.38 s call, mono, peak 0.65 | 0.25 | [861335](https://freesound.org/people/Valerie-Vivegnis/sounds/861335/) Valerie-Vivegnis | CC0 1.0 | from 5.35 s; mixed to mono, high-passed, faded, level set |
| `city_hum` | Inner Sound, plays | town, heard from a distance | 45 s loop, stereo, -24.0 LUFS | 0.15 | [688276](https://freesound.org/people/kevp888/sounds/688276/) kevp888 | CC BY 4.0 | from 64.5 s; high-passed, made into a loop, level set |
| `people_quiet_street` | Inner Sound, plays | quiet town streets | 45 s loop, stereo, -23.0 LUFS | 0.18 | [689548](https://freesound.org/people/xkeril/sounds/689548/) xkeril | CC0 1.0 | from 114 s; high-passed, levelled, made into a loop, level set |
| `people_square` | Inner Sound, plays | the busy waterfront and squares | 40 s loop, stereo, -22.0 LUFS | 0.18 | [659242](https://freesound.org/people/klankbeeld/sounds/659242/) klankbeeld | CC BY 4.0 | from 24 s; high-passed, levelled, made into a loop, level set |
| `pass_bike_2` | none yet | passing or being passed by a rider, once | 6.5 s call, mono, peak 0.65 | 0.25 | [194860](https://freesound.org/people/jakobthiesen/sounds/194860/) jakobthiesen | CC BY 3.0 | from 6 s; mixed to mono, high-passed, faded, level set |
| `stream_1` | Inner Sound, plays | beside streams, by distance | 30 s loop, stereo, -21.8 LUFS | 0.22 | [715694](https://freesound.org/people/TRP/sounds/715694/) TRP | CC0 1.0 | from 8 s; high-passed, low-passed, made into a loop, level set |
| `stream_2` | Inner Sound, plays | beside streams, by distance | 40 s loop, stereo, -20.0 LUFS | 0.22 | [136403](https://freesound.org/people/juskiddink/sounds/136403/) juskiddink | CC BY 4.0 | from 17 s; high-passed, made into a loop, level set |
| `river` | Inner Sound, plays | beside the river, by distance | 30 s loop, stereo, -19.0 LUFS | 0.22 | [660252](https://freesound.org/people/Tom_Kaszuba/sounds/660252/) Tom_Kaszuba | CC0 1.0 | from 9 s; high-passed, made into a loop, level set |
| `cay_surf` | Inner Sound, plays | Inner Sound: Cay shore | 40 s loop, stereo, -19.8 LUFS | 0.22 | [569009](https://freesound.org/people/klankbeeld/sounds/569009/) klankbeeld | CC BY 4.0 | from 1 s; high-passed, made into a loop, level set |
| `cay_palms` | Inner Sound, plays | Inner Sound: Cay, among palms | 45 s loop, stereo, -20.0 LUFS | 0.18 | [346106](https://freesound.org/people/StrangeAcoustics/sounds/346106/) StrangeAcoustics | CC BY 4.0 | from 202 s; high-passed, made into a loop, level set |
| `terraces_insects_a` | Inner Sound, plays | Inner Sound: Terraces, dry hills | 30 s loop, stereo, -23.0 LUFS | 0.18 | [805467](https://freesound.org/people/Vrymaa/sounds/805467/) Vrymaa | CC0 1.0 | from 10.5 s; high-passed, low-passed, made into a loop, level set |
| `terraces_insects_b` | Inner Sound, plays | Inner Sound: Terraces, dry hills | 40 s loop, mono, -23.0 LUFS | 0.18 | [198549](https://freesound.org/people/shiversmedia/sounds/198549/) shiversmedia | CC BY 4.0 | from 28 s; mixed to mono, high-passed, made into a loop, level set |
| `jade_birds_stream` | Inner Sound, plays | Inner Sound: Jade, wet gorge forest | 40 s loop, stereo, -22.2 LUFS | 0.20 | [812934](https://freesound.org/people/zachrau/sounds/812934/) zachrau | CC0 1.0 | from 9.5 s; high-passed, made into a loop, level set |
| `jade_frogs` | Inner Sound, plays | Inner Sound: Jade, wet gorge forest | 45 s loop, stereo, -22.0 LUFS | 0.20 | [473572](https://freesound.org/people/RTB45/sounds/473572/) RTB45 | CC BY 4.0 | from 1 s; high-passed, made into a loop, level set |
| `steam_bubbling` | Inner Sound, plays | Inner Sound: Steam, at vents and pools, by distance | 25 s loop, stereo, -20.0 LUFS | 0.20 | [829623](https://freesound.org/people/Nox_Sound/sounds/829623/) Nox_Sound | CC0 1.0 | from 0 s; high-passed, made into a loop, level set |
| `steam_hiss` | Inner Sound, plays | Inner Sound: Steam, at vents and pools, by distance | 30 s loop, stereo, -21.0 LUFS | 0.20 | [79275](https://freesound.org/people/dobroide/sounds/79275/) dobroide | CC BY 4.0 | from 12.5 s; high-passed, made into a loop, level set |
| `crown_wind` | Inner Sound, plays | Inner Sound: Crown, high ground | 45 s loop, stereo, -19.0 LUFS | 0.22 | [454092](https://freesound.org/people/kyles/sounds/454092/) kyles | CC0 1.0 | from 18.5 s; high-passed, made into a loop, level set |
| `glacier_crack_1` | Inner Sound, plays | Inner Sound: Crown glacier, rarely | 2.41 s call, mono, peak 0.65 | as a bird call | [376184](https://freesound.org/people/drelliott0net/sounds/376184/) drelliott0net | CC BY 4.0 | from 38.52 s; mixed to mono, high-passed, faded, level set |
| `glacier_crack_2` | Inner Sound, plays | Inner Sound: Crown glacier, rarely | 0.96 s call, mono, peak 0.65 | as a bird call | [376184](https://freesound.org/people/drelliott0net/sounds/376184/) drelliott0net | CC BY 4.0 | from 8.36 s; mixed to mono, high-passed, faded, level set |
| `cave_drips` | Inner Sound, plays | Inner Sound: Lantern Cut cave | 40 s loop, stereo, -29.8 LUFS | 0.25 | [402929](https://freesound.org/people/Selector/sounds/402929/) Selector | CC0 1.0 | from 81 s; high-passed, levelled, made into a loop, level set |
