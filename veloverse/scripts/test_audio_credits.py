"""The sound credits agree everywhere: audio_credits.py, CREDITS.txt and Settings > Credits."""

import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import audio_credits  # noqa: E402

PROJECT = os.path.join(os.path.dirname(HERE), "Veloverse")


def read(*parts: str) -> str:
    with open(os.path.join(PROJECT, *parts), encoding="utf-8") as f:
        return f.read()


def test_credits_txt_is_current():
    assert read("Content", "Audio", "CREDITS.txt") == audio_credits.text()


def test_the_menu_names_every_recording():
    header = read("Source", "Veloverse", "Private", "SoundCredits.h")
    table = header.split("RideSoundCredits[] = {")[1].split("\n};")[0]
    rows = re.findall(r"^\s*\{(.*)\},$", table, re.MULTILINE)
    shown = []
    for row in rows:
        title, author, licence, changes, link = re.findall(r'TEXT\("((?:[^"\\]|\\.)*)"\)', row)
        assert changes
        shown.append((title, author, licence, link))
    assert sorted(shown) == sorted(
        (s.title, s.author, s.licence, f"freesound.org/s/{s.sound_id}")
        for s in audio_credits.FREESOUND
    )


def test_every_sound_the_game_loads_is_credited():
    source = read("Source", "Veloverse", "Private", "RideAudio.cpp")
    loaded = set(re.findall(r'TEXT\("(\w+)\.wav"\)', source))
    credited = {name for s in audio_credits.FREESOUND for name, _ in s.cuts}
    credited |= {name for name, _ in audio_credits.SUNO}
    assert loaded
    assert not {n for n in loaded if f"{n}.wav" not in credited and n not in credited}
