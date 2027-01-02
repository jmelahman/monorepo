"""Who made each sound the game ships, and what was done to it. No third-party modules.

prepare_audio.py writes Veloverse/Content/Audio/CREDITS.txt from this, and Settings > Credits
(Veloverse/Source/Veloverse/Private/SoundCredits.h) must name the same sources:
scripts/test_audio_credits.py checks both. CC BY 4.0 asks for the changes to be said, so a new
filter, cut or level change in prepare_audio.py belongs here too.
"""

from __future__ import annotations

from typing import NamedTuple

LICENCES = {
    "CC BY 3.0": "licensed under CC BY 3.0 (https://creativecommons.org/licenses/by/3.0/)",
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
    # The world's sounds, cut by world_sounds.py.
    Source(
        849934,
        "High Force Waterfall, Bottom of Gorge, Massive Roar, Teesdale UK - Stereo",
        "Hear_it_use_it",
        "CC BY 4.0",
        (
            ("waterfall_near.wav", "excerpt, high-passed, made into a loop, level set"),
            (
                "waterfall_far.wav",
                "excerpt, high-passed and low-passed, made into a loop, level set",
            ),
        ),
    ),
    Source(
        181955,
        "Felix Blume - Cows Mooing 1 min",
        "qubodup",
        "CC0 1.0",
        (("cow_1.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        233130,
        "Cow - Moo 1 - 96kHz.wav",
        "JarredGibb",
        "CC0 1.0",
        (("cow_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        233133,
        "Cow - Moo 6 - 96kHz.wav",
        "JarredGibb",
        "CC0 1.0",
        (("cow_3.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        581240,
        "Single Goat Bleating 2x",
        "Kinoton",
        "CC0 1.0",
        (("goat_1.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        722658,
        "Bleating Goat",
        "aisselles",
        "CC0 1.0",
        (("goat_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        200333,
        "Baby goat bleating",
        "jsbarrett",
        "CC0 1.0",
        (("goat_3.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        710300,
        "Sheep baaing 5 - Norwegian sheep expressing itself concisely",
        "michaelperfect",
        "CC0 1.0",
        (("sheep_1.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        692900,
        "Ewe Shetland Sheep Baa",
        "satoristudios3",
        "CC0 1.0",
        (("sheep_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        210511,
        "sheep bleat outdoors",
        "Yuval",
        "CC0 1.0",
        (("sheep_3.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        530978,
        "Crickets in a grass field at night",
        "TimoSchmied",
        "CC BY 4.0",
        (("night_crickets.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        701473,
        "230819_2537_FR_Summer_twilight_in_the_mountains.wav",
        "kevp888",
        "CC BY 4.0",
        (("evening_insects.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        202917,
        "Tawny Owl - Male",
        "sean.townsend",
        "CC BY 3.0",
        (("night_owl_1.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        59229,
        "tawnyhoot.wav",
        "Sparrer",
        "CC BY 4.0",
        (("night_owl_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        361112,
        "Soutuvene, liplatus venettä vasten "
        "/ Rowing boat, wooden, small waves "
        "lapping against the boat, holding still on a lake when fishing, autumn",
        "YleArkisto",
        "CC BY 4.0",
        (("hull_lap.wav", "excerpt, mixed to mono, high-passed, made into a loop, level set"),),
    ),
    Source(
        658517,
        "221101_2231_FR_WindyMarina.wav",
        "kevp888",
        "CC BY 4.0",
        (("rigging.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        145721,
        "Mooring Rope.wav",
        "Rmutt",
        "CC0 1.0",
        (
            ("rope_creak_1.wav", "excerpt, mixed to mono, high-passed, faded, level set"),
            ("rope_creak_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),
        ),
    ),
    Source(
        682200,
        "Lakefront waves.wav",
        "HenKonen",
        "CC0 1.0",
        (("waterfront_quiet.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        861335,
        "260705- Tram passing by - Liège, Belgium (Stereo, to the right)",
        "Valerie-Vivegnis",
        "CC0 1.0",
        (("tram_pass.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        688276,
        "230502_2413FR_DistantUrbanAtmosphere.wav",
        "kevp888",
        "CC BY 4.0",
        (("city_hum.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        689548,
        "Quiet and calm street (Switzerland)",
        "xkeril",
        "CC0 1.0",
        (("people_quiet_street.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        659242,
        "Square people city NL 1228PM 220620_0418.wav",
        "klankbeeld",
        "CC BY 4.0",
        (("people_square.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        194860,
        "Bicycle Passes 2.WAV",
        "jakobthiesen",
        "CC BY 3.0",
        (("pass_bike_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),),
    ),
    Source(
        715694,
        "130914 Brook, babbling small stream water bird, Sarah's cottage",
        "TRP",
        "CC0 1.0",
        (("stream_1.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        136403,
        "Stream Nov.wav",
        "juskiddink",
        "CC BY 4.0",
        (("stream_2.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        660252,
        "Flowing river.",
        "Tom_Kaszuba",
        "CC0 1.0",
        (("river.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        569009,
        "waves small close 07 190515_1380.wav",
        "klankbeeld",
        "CC BY 4.0",
        (("cay_surf.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        346106,
        "Palm Trees in the Wind.wav",
        "StrangeAcoustics",
        "CC BY 4.0",
        (("cay_palms.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        805467,
        "Crickets - Jungle & Summer day",
        "Vrymaa",
        "CC0 1.0",
        (("terraces_insects_a.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        198549,
        "Cicadas_mono_3.wav",
        "shiversmedia",
        "CC BY 4.0",
        (
            (
                "terraces_insects_b.wav",
                "excerpt, mixed to mono, high-passed, made into a loop, level set",
            ),
        ),
    ),
    Source(
        812934,
        "Birds near a jungle stream (with Montezuma oropendola)",
        "zachrau",
        "CC0 1.0",
        (("jade_birds_stream.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        473572,
        "Cloud Forest Frogs",
        "RTB45",
        "CC BY 4.0",
        (("jade_frogs.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        829623,
        "Ambiance_Hot_Spring_Furnas_Caldeiras_Loop_Stereo_04",
        "Nox_Sound",
        "CC0 1.0",
        (("steam_bubbling.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        79275,
        "20090828.krisuvik.hotspring.03.wav",
        "dobroide",
        "CC BY 4.0",
        (("steam_hiss.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        454092,
        "mountain wind heavy strong gusts Swiss Alps.flac",
        "kyles",
        "CC0 1.0",
        (("crown_wind.wav", "excerpt, high-passed, made into a loop, level set"),),
    ),
    Source(
        376184,
        "2015-04-09 Svínafellsjökull glacier top.flac",
        "drelliott0net",
        "CC BY 4.0",
        (
            ("glacier_crack_1.wav", "excerpt, mixed to mono, high-passed, faded, level set"),
            ("glacier_crack_2.wav", "excerpt, mixed to mono, high-passed, faded, level set"),
        ),
    ),
    Source(
        402929,
        "Drops in the small cave",
        "Selector",
        "CC0 1.0",
        (("cave_drips.wav", "excerpt, high-passed, made into a loop, level set"),),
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
