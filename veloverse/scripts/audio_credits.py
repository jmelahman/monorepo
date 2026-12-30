"""Who made each sound the game ships, and what was done to it. No third-party modules.

prepare_audio.py writes Veloverse/Content/Audio/CREDITS.txt from this, and Settings > Credits
(Veloverse/Source/Veloverse/Private/SoundCredits.h) must name the same sources:
scripts/test_audio_credits.py checks both. CC BY 4.0 asks for the changes to be said, so a new
filter, cut or level change in prepare_audio.py belongs here too.
"""

from __future__ import annotations

from typing import NamedTuple

LICENCES = {
    "CC BY 4.0": "licensed under CC BY 4.0 (https://creativecommons.org/licenses/by/4.0/)",
    "CC0 1.0": "CC0 1.0 (https://creativecommons.org/publicdomain/zero/1.0/)",
}


class Source(NamedTuple):
    """One Freesound recording and the sounds cut from it."""

    sound_id: int
    title: str
    author: str
    licence: str
    cuts: tuple[tuple[str, str], ...]  # (file in Content/Audio, what was changed)


BED = "excerpt, filtered, made into a loop, level set"
BIRD = "excerpt, mixed to mono, filtered, faded, level set"

FREESOUND = (
    Source(
        522222,
        "Vehicle_Car_Passby_Exterior_Mono.wav",
        "Nox_Sound",
        "CC0 1.0",
        (("car_roll.wav", "excerpt, resampled, high-passed, levelled, looped"),),
    ),
    Source(
        743342,
        "Gentle lapping waves - Sand Point Beach 6-20-24",
        "Ambient-X",
        "CC BY 4.0",
        (("bed_harbour_lake.wav", BED),),
    ),
    Source(
        711903, "Cliffside Ocean Waves", "black_trillium", "CC0 1.0", (("bed_coast_surf.wav", BED),)
    ),
    Source(
        849627,
        "Wind in Pine Trees, Soft Rustle, Slaley Forest, ORTF Stereo",
        "Hear_it_use_it",
        "CC BY 4.0",
        (("bed_forest.wav", BED),),
    ),
    Source(
        768388,
        "wind blows through marram grass 1229 PM 240726_0842",
        "klankbeeld",
        "CC BY 4.0",
        (("bed_moor.wav", BED),),
    ),
    Source(
        180235, "Kalgoorlie Wind #4", "kangaroovindaloo", "CC BY 4.0", (("bed_desert.wav", BED),)
    ),
    Source(
        81187,
        "Storm wind on bridge.wav",
        "juskiddink",
        "CC BY 4.0",
        (("bed_bridge.wav", "high-passed, made into a loop, level set"),),
    ),
    Source(
        584268,
        "Rain on grass and leaves",
        "SamsterBirdies",
        "CC0 1.0",
        (("bed_rain.wav", BED + ", loud drops limited"),),
    ),
    Source(
        191427, "bicycle ride clean.wav", "klankbeeld", "CC BY 4.0", (("tire_asphalt.wav", BED),)
    ),
    Source(
        715789,
        "VEHBike_Bicycle Wheel Rides On Fine gravel.Close Up_EM",
        "newlocknew",
        "CC BY 4.0",
        (("tire_gravel.wav", BED),),
    ),
    Source(
        593690,
        "edge forest 726AM 210221_0257",
        "klankbeeld",
        "CC BY 4.0",
        tuple((f"bird_wood_{n}.wav", BIRD) for n in range(1, 7)),
    ),
    Source(510917, "Seagulls_short.wav", "Lydmakeren", "CC0 1.0", (("bird_gull_1.wav", BIRD),)),
    Source(
        744592,
        "Herring Gull passing over roof",
        "genghisattenborough",
        "CC0 1.0",
        (("bird_gull_2.wav", BIRD),),
    ),
    Source(
        147380,
        "Bike Pedal and Chain",
        "JZProductions",
        "CC BY 4.0",
        (
            ("bike_ticking_loop.wav", "excerpt, resampled, level raised, made into a loop"),
            ("bike_spindown.wav", "excerpt, resampled, level raised, faded"),
        ),
    ),
    Source(
        719482,
        "Bicycle Pedalling Rolling Braking_01",
        "Rudmer_Rotteveel",
        "CC0 1.0",
        (
            ("bike_pedal_loop.wav", "excerpt, level lowered, made into a loop"),
            ("bike_coast_loop.wav", "excerpt, level raised, made into a loop"),
            ("bike_brake.wav", "excerpt, level raised, faded"),
        ),
    ),
)

SUNO_HEADING = (
    "Music and cues generated with Suno (paid plan), 2026-12-21 to 2026-12-26. "
    "Details: docs/audio/suno-tracks.md"
)
SUNO = (
    ("menu_alt", "Canopy Pause, generated with Suno (paid plan), 2026-12-24."),
    (
        "trailer_open_quest",
        "Open Quest, generated with Suno (paid plan), 2026-12-26 (Steam trailer).",
    ),
    ("ride_complete", "Generated with Suno (paid plan), 2026-12-21."),
    ("workout_complete", "Generated with Suno (paid plan), 2026-12-21."),
    ("pr_chime", "Generated with Suno (paid plan), 2026-12-21."),
    ("ui_countdown_tick.wav", "Generated with Suno (paid plan), 2026-12-21."),
    ("ui_lap_start.wav", "Generated with Suno (paid plan), 2026-12-21."),
)


def url(source: Source) -> str:
    return f"https://freesound.org/people/{source.author}/sounds/{source.sound_id}/"


def text() -> str:
    """CREDITS.txt."""
    lines = ["Veloverse Audio Credits (Freesound.org)", "=" * 40, ""]
    for source in FREESOUND:
        for name, changes in source.cuts:
            lines.append(
                f'[{name}] "{source.title}" by {source.author} ({url(source)}), '
                f"{LICENCES[source.licence]}. Changes: {changes}."
            )
    lines += ["", SUNO_HEADING]
    lines += [f"[{name}] {line}" for name, line in SUNO]
    return "\n".join(lines) + "\n"
