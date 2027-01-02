"""world_sounds.py and the credits name the same recordings: no Unreal, no downloads."""

import os
import sys

import pytest

pytest.importorskip("numpy")
pytest.importorskip("scipy")
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import audio_credits
import world_sounds


def test_every_cut_is_credited_to_its_recording():
    credited = {
        name.removesuffix(".wav"): source.sound_id
        for source in audio_credits.FREESOUND
        for name, _ in source.cuts
    }
    for name, cut in world_sounds.SOUNDS.items():
        assert credited.get(name) == cut.sound_id, name


def test_every_recording_has_a_preview_address():
    assert {c.sound_id for c in world_sounds.SOUNDS.values()} == set(world_sounds.PREVIEW_USER)
