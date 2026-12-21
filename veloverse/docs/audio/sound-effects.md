# Veloverse sound effects

Sound effects chosen by ear for the game. Music and cues are in `suno-tracks.md`.
Prepared WAVs (44.1 kHz 16-bit) go in `~/.cache/veloverse-sfx/`; audio is not in git.

## Chosen

### Bike (Freesound), picked 2026-12-21

The user picked both source recordings from the Freesound previews ("pretty clean", "sounds
good") and called the five cuts below "okay". Files are in `~/.cache/veloverse-sfx/`
(`~/Music` was read-only), with the originals in `originals/` there.

Sources:

- **P**: "Bike Pedal and Chain" by JZProductions,
  https://freesound.org/people/JZProductions/sounds/147380/, CC BY 4.0, AIFF 48 kHz 16-bit.
- **R**: "Bicycle Pedalling Rolling Braking_01" by Rudmer_Rotteveel,
  https://freesound.org/people/Rudmer_Rotteveel/sounds/719482/, CC0, WAV 44.1 kHz 16-bit.

All are 44.1 kHz 16-bit stereo, peak -6 dBFS. Cut times are seconds in the source (P after
resampling to 44.1 kHz). Loops play whole (loop points 0 to the last sample); the join is an
80 ms equal-power crossfade folding the audio after the cut into the loop's start, with the end
point chosen by correlation. The piece names come from the waveform and the author's
description. Gains are untested starting points for wiring, as linear playback gain.

| File | Use | Source and cut | Edits | Length | Gain |
| --- | --- | --- | --- | --- | --- |
| `bike_ticking_loop.wav` | fast ticking, replaces the synth freehub | P 2.600-6.649 | resampled, +8.4 dB, loop crossfade | 4.05 s | 0.08 |
| `bike_pedal_loop.wav` | chain and pedals under load | R 14.000-20.430 | -4.0 dB, loop crossfade | 6.43 s | 0.10 |
| `bike_coast_loop.wav` | coasting | R 9.800-11.894 | +1.8 dB, loop crossfade | 2.09 s | 0.10 |
| `bike_spindown.wav` | clicks slowing to a stop | P 7.30-10.00 | resampled, +9.6 dB, 150 ms in / 50 ms out fades | 2.70 s | 0.10 |
| `bike_brake.wav` | braking (the game has no brake event yet) | R 25.70-26.70 | +3.9 dB, 100 ms in / 150 ms out fades | 1.00 s | 0.20 |

Not covered: gear shift, brake rub, wet-road tyre (the game synthesises wet spray).

### Ride interface (Suno Sounds), picked 2026-12-21

4 credits for two takes each. Loop off, model chosen by Suno. Made on the paid Pro plan.
The user's picks "don't sound bad". Downloaded as WAV (48 kHz 16-bit stereo; 2 download
credits), originals in `~/.cache/veloverse-sfx/originals/suno_*.wav`. Author: the user, with
Suno. Prepared as 44.1 kHz 16-bit stereo one-shots, peak -6 dBFS, no loop. Gains are untested
starting points; wiring should put these under Music, beside the ride cues.

| File | Use | Source and cut | Edits | Length | Gain |
| --- | --- | --- | --- | --- | --- |
| `ui_countdown_tick.wav` | interval countdown, once per second | tick A, 0.047-0.245 s (drops a second hit at 1.1 s) | resampled, -3.5 dB, 2 ms in / 50 ms out fades | 0.20 s | 0.35 |
| `ui_lap_start.wav` | lap or segment start | lap A, 0.115-2.800 s | resampled, -0.8 dB, 2 ms in / 300 ms out fades | 2.69 s | 0.35 |

- Countdown tick, take A: `6aa7b0dd-2c28-4395-8aa5-79b5e7d8a3ad` (2 s). Prompt:
  `single short dry woodblock tick, one hit only, warm natural wood, clean, no reverb tail, no music, no voices`.
  Not chosen: `108d5b6b-05f6-41d0-a289-bdba9c46a2f9`.
- Lap or segment start, take A: `f9d2fb66-ae11-47d2-8268-130caa252db8` (2.8 s). Prompt:
  `short warm two note rising kalimba and marimba signal for the start of a lap, bright but gentle, all acoustic, natural short ring-out, no synth, no voices`.
  Not chosen: `9ddd0eb6-379a-40ec-b52f-eae5d73c49c0`.

## Rejected rounds (not downloaded)

### Bike, Suno Sounds, loop on, 2026-12-21 (user: "pretty bad")

6 credits. Private Suno playlist "Veloverse SFX - to pick". Song pages:
`https://suno.com/song/<ID>`.

- Freehub: `road bicycle coasting, freehub ratchet clicking fast and even, crisp mechanical clicks, very close microphone, quiet outdoors, field recording, no music, no voices`:
  `51e1aa14-b039-41b1-8f73-44074f8dcda0`, `5b8d8040-f9d6-4d5b-8c4c-272a6314efb7`
- Chain under load: `bicycle chain running over the cassette under hard pedalling, soft metallic whirr with slow rhythmic pedal strokes, close microphone, field recording, no music, no voices`:
  `40debfc1-04ab-4871-bd41-569f2a93c389`, `c6f3a8c4-11ee-415c-848f-bb458ac34fdc`
- Wet-road tyre: `bicycle tyres hissing on a wet road, steady fine water spray, close microphone near the wheel, no rainfall, no cars, field recording, no music, no voices`:
  `2ba9bc3b-18a9-4540-9411-fd2aba32df35`, `008f0d36-36f2-43bc-8fcc-70a1c945ab45`
