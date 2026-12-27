# Veloverse Suno tracks

Music and cue tracks generated with Suno on the **paid Pro plan**, model `v6.1`, Custom mode,
Instrumental on, on **2026-12-21** (Canopy Pause on **2026-12-24**; Open Quest on **2026-12-26**). That date is the evidence that they were made under the paid
plan's commercial rights. Song pages: `https://suno.com/song/<ID>`.

The WAVs are not in git. Chosen takes are in `~/Music/veloverse-suno/` (until it could be created
they sit in `~/.cache/veloverse-suno/`). Take numbers in file names count chosen takes, not
generations.

## Direction

The user steered away from the ticket's synth prompts: the first set sounded synth-heavy and
obviously AI. Final direction: organic, all-acoustic, mellow jazz-folk with a jungle feel, light
bongos, no synths, no brass or Latin colour. Every prompt below also sent a negative style
(see each entry).

## Chosen tracks

### menu_main (not in the game) — take 1, backup take 2

- Style (both): `mellow acoustic jazz-folk, 100 BPM, soft bongos played lightly in the background, upright bass, vibraphone, felt piano, fingerpicked nylon guitar, bamboo flute, brushed drums, warm and easygoing, shady tropical jungle trail, dappled light, gentle, nostalgic animated TV soundtrack charm, relaxed groove, all acoustic live band, no vocals, seamless loop, ends on the opening chord`
- Negative style: `Latin, salsa, congas, synthesizer, synth pads, electronic, EDM, chillhop, lo-fi beats, drum machine, arpeggiator, vocals`
- Take 1 (`menu_main_take1.wav`): `3b8288fa-ed70-4d73-9e7d-99a7d5711bbb`, 2:12 (user's first pick)
- Take 2 (`menu_main_take2.wav`): `f9d4898c-1e4d-4da2-a3b0-27aa5d88e2ef`, 2:03 (second pick)
- Loop points (take 1, prepared as `menu_main.wav`): 0.200 s to 127.400 s, a 127.200 s loop,
  with a 1.5 s equal-power crossfade folding the final chord (from 127.400 s) into
  the opening phrase. The seam as built:
  first/last 50 ms RMS 0.1420/0.1445 (-0.16 dB level jump) and waveform jump 0.0009 at the join,
  against normal adjacent-sample step RMS 0.0143 (p99.9 0.0999). Take 2 was not looped.
- Was the start screen's loop until 2026-12-22. To bring it back, set these points and take in
  `scripts/prepare_audio.py` and the file name there, in `RideAudio.cpp` and in
  `scripts/package_job.sh`, and drop the `menu_main.wav` removal from `scripts/package_snapshot.sh`
  and `scripts/windows/build.ps1`.

### menu_canopy_pause — "Canopy Pause", the start screen's music

Chosen by the user; replaced menu_alt take 1. Prepared under the old name, `menu_alt.wav`, which
the game and `scripts/package_job.sh` load.

- Style: `organic downtempo game menu, 96 BPM, kalimba ostinato, interlocking woodblock and shaker polyrhythm, warm dub bass, bamboo flute motif, subtle jungle canopy ambience, dry punchy mix, loopable`
- Negative style: `smooth jazz, electric piano, Rhodes, saxophone, elevator music, lounge, cheesy synth`
- Take 1 (`canopy_pause_take1.wav`): `9b57f7eb-4c07-4f2f-b9d5-3e81df755320`, 1:17.2, 48 kHz. An unchanged copy of the download
  (in `~/.cache/veloverse-suno/`).
- The song: 96 BPM, 2.5 s bars, the first beat at 0.12 s. Soft opening without bass to 10.1 s,
  groove from there, the fullest bars just before 64.5 s, a two-bar quiet break to 70.1 s with a
  rise into a loud closing tag, the last hit at 74.5 s, then a ring-out.
- Loop points (A, the default): 0.115 s to 65.115 s, 26 bars, a 65.000 s loop. It leaves at the
  quiet break, before the closing tag, and comes back to the soft opening. cos^2 fade from
  65.115 s to 67.615 s (one bar), laid over the loop's first 2.5 s.
- Join B: 10.113 s to 70.113 s, a 60.000 s loop (fade 70.113 s to 70.120 s). The rise at the end
  of the break lands on the groove instead of the tag. The opening and the tag are never heard.
- Join C: 0.115 s to 75.115 s, a 75.000 s loop (fade 75.0 s to 77.19 s). The whole song: the
  opening comes back on the bar line after the last hit, over the ring-out.
- To use B or C, set the four `MENU_LOOP_*_SEC` points in `scripts/prepare_audio.py`, and
  `MENU_LOOP_TARGET_RMS` to 0.1507 (B) or 0.1497 (C).
- Seam as built (A): waveform jump 0.0014, against normal adjacent-sample step RMS 0.0179
  (p99.9 0.1529). The first 50 ms are 5.0 dB above the last 50 ms: that is the downbeat's own
  attack, 7 ms into the loop.
- Loudness: -15.2 LUFS integrated (true peak -1.9 dBFS), the same as menu_alt take 1.

### trailer_open_quest — "Open Quest", the Steam trailer's music

Generated with Suno on the user's paid plan (confirmed 2026-12-26) and chosen for the v1.1 Steam gameplay trailer (`scripts/build_trailer.py`, `steam-release/trailer/SHOTS.md`). Not loaded by the game client itself.

- Source file (`Open-Quest.wav`): 1:34.64, 48 kHz stereo. An unchanged copy of the download sits outside git in `~/.cache/veloverse-suno/` (fallback `~/Music/veloverse-suno/` or `~/Downloads/`).
- The song: **105.87 BPM** (2.267 s/bar, 1.133 s half-bar), first downbeat at `0.130 s`. Warm intro across Bars 0–3, bass drop at Bar 4 (`9.07 s`), groove across Bars 4–19, lift at Bar 19.5 into the final drop at Bar 20 (`45.34 s`), mastered to −16.0 LUFS (true peak −2.8 dBFS) over 22.0 bars (`49.87 s`).

### menu_alt (not in the game) — take 1, the start screen's music before Canopy Pause

Chosen as the menu music by the user on 2026-12-22: "it's a bit like elevator music, but it's
more neutral and less distracting".

- Style: `calm sparse acoustic jazz-folk, 80 BPM, felt piano, soft upright bass, light brushed drums, quiet vibraphone, gentle nylon guitar, warm and focused, jungle clearing at dusk, steady dynamics, unobtrusive background music, all acoustic live band, no vocals, seamless loop, ends on the opening chord`
- Negative style: `bongos, Latin, congas, synthesizer, synth pads, electronic, EDM, chillhop, lo-fi beats, drum machine, arpeggiator, vocals`
- Take 1 (`menu_alt_take1.wav`): `6e657174-3de3-4dc6-a193-0ec9d3ad13d6`, 2:55
- Not chosen: `030a943a-acc6-432a-ae1d-3912c11c3389` (2:48)
- Loop points (prepared as `menu_alt.wav`, `MENU_LOOP_TARGET_RMS` 0.14): 0.039 s to 119.509 s, a 119.469 s loop. The beat
  stops at 117.6 s and the last notes ring out; the opening comes back on the next bar line while
  they are still fading (the user's choice by ear).
- Fade: cos^2 from full level at 118.0 s to silence at 120.9 s. The part after the loop end
  (119.509 s to 120.9 s) is added on top of the loop's first 1.39 s. The opening keeps its full
  level: no fade-in and no crossfade.
- Seam as built, measured by `scripts/prepare_audio.py`: first/last 50 ms RMS 0.0335/0.0368
  (-0.81 dB) and waveform jump 0.0027 at the join, against normal adjacent-sample step RMS 0.0110
  (p99.9 0.1078).
- Loudness: -15.2 LUFS integrated (true peak -2.1 dBFS), the same as `menu_main.wav` was.
- To bring it back, set `MENU_LOOP_TAKE` to `menu_alt_take1.wav` in `scripts/prepare_audio.py`,
  with these four points (start 0.03939, end 119.50889, fade 118.0 to 120.9) and that RMS.

### ride_complete — chosen take 1

- Style: `uplifting acoustic cinematic resolve, swelling warm strings, harp, soft woodwinds and bamboo flute, gentle timpani, rising then settling into a warm major chord, triumphant but understated, jungle sunrise, all acoustic, no vocals, short ending` (duration target 30 s)
- Negative style: `synthesizer, synth pads, electronic, EDM, drum machine, vocals`
- Take 1 (`ride_complete_take1.wav`): `717a489d-cdf7-4526-97aa-adfe78542de2`, 0:30
- Not chosen: `ec22f02d-9a07-48be-a2a4-df1b4e6727ad` (0:30)

### workout_complete — chosen take 1

- Style: `short warm victory sting, rounded plucked marimba and kalimba, rising five note major run, low marimba note underneath, soft hand drum, gentle swell into a final held major chord with a short natural ring-out, satisfying and proud, warm and natural, all acoustic, no vocals` (duration target 15 s, the minimum; Suno returned 3 s)
- Negative style: `brass, horns, strummed guitar, glockenspiel, bells, chimes, synthesizer, electronic, EDM, drum machine, fanfare, orchestral, vocals`
- Take 1 (`workout_complete_take1.wav`): `a3cd7ff0-26c6-467a-9077-3848cc59d663`, 0:03.0 (user: "okay")
- Runner-up: `5b5f0aa3-d9ba-40d5-8186-42d70d801603` (0:03.1, "close but not quite right").
  Rejected directions: bells/glockenspiel, brass and strummed guitar (sounded like a
  Renaissance fair), jazz-combo button.

### pr_chime — chosen take 1

- Style: `tiny sparkling achievement chime, two or three note upward kalimba and soft vibraphone, gentle bright shimmer, short natural ring-out, warm and natural, all acoustic, no vocals` (duration target 15 s; Suno returned 4 s)
- Negative style: `brass, horns, strummed guitar, glockenspiel, synthesizer, electronic, EDM, drum machine, fanfare, orchestral, drums, vocals`
- Take 1 (`pr_chime_take1.wav`): `8986b024-409e-4bd6-a664-6e7a73c33060`, 0:04.0
- Not chosen: `3995420a-f867-47c5-9bd4-b14bf3e205dc` (0:02.8)

## Rejected first rounds (not downloaded)

Other menu_main rounds, none chosen. Each was 2 + 2 takes of the style named; all are still in the
Suno library.

- Synth-heavy "warm cinematic ambient electronica, 92 BPM" (ticket prompt): `de794c15-8c86-4ae1-ba6d-be5f3ac19ab4`, `599f0c07-1462-4830-82cc-ce4f1a6dcdcc`, `1e546a6f-29cd-4568-8d24-71e8946be16a`, `2b5451e2-1738-487c-8e6b-76c230faf5a6`. Too synthetic.
- Organic jungle world ambient, 92 BPM: `91fe8965-8344-4b6c-9de7-c15a20e6e1ca`, `5fd27db4-7960-4a45-91eb-b4e1e25f8e3e`, `340e9978-9008-4b5f-b9c5-59f00dfe79bf`, `4c3a4c51-e1ad-4481-b06c-b7deaac0fdb2`. Better, but wanted more tempo.
- Latin jazz with bongos and congas, 112 BPM: `0f84189c-81ed-4629-840e-91f8914814c0`, `6b3a6edc-885f-475f-a3f4-53db730ab1eb`, `7651656e-6ab5-4327-8344-cd9e5e7fd184`, `e6637aef-6c56-4e6a-8417-1b3bbb2e942c`. Too Latin, too fast.
- Mellow jazz-folk, 100 BPM, other takes: `38e38ed9-cd66-44d3-b391-71b4188a1ef5`, `0c9b2ea1-c86c-4812-8ce2-bdb4d2cb523e`.

## Not made

The optional `ride_*` playlist tracks were skipped (user has not asked for them).

## Prepared files

`scripts/prepare_audio.py` (run with `--suno-only` to skip the Freesound beds) reads the chosen
takes from `~/Music/veloverse-suno/` (fallback `~/.cache/veloverse-suno/`) without modifying
them and writes 44.1 kHz 16-bit stereo WAVs into `Veloverse/Content/Audio/`:

- `menu_alt.wav` from `canopy_pause_take1.wav`: the start screen's loop above.
- `ride_complete.wav` from `ride_complete_take1.wav`: ride finish cue.
- `workout_complete.wav` from `workout_complete_take1.wav`: workout done cue.
- `pr_chime.wav` from `pr_chime_take1.wav`: new-PR cue.

That folder is gitignored for `*.wav`, so the prepared files live only in the working checkout
(and in packaged snapshots, which copy `Veloverse/Content/Audio/*`); the originals stay in
`~/Music/veloverse-suno/`. The editor and game read Audio from the shared cache
(`Veloverse/Content/Audio` under the folder `scripts/cache_dir.sh` prints, `/workspace/ue` in
the sandbox), so when running
from a checkout also copy the four WAVs there and add their `CREDITS.txt` lines. In the game the menu loop plays on the start screen and fades out when
a ride starts; the three cues play one at a time, never stacked, under Master and the saved Music
volume (Settings > Sounds). Missing WAVs stay silent, and automated/bench runs play no music.
