"""world_sounds.py: its credits and the steps that shape a sound. No Unreal, no downloads."""

import os
import sys

import pytest

pytest.importorskip("numpy")
pytest.importorskip("scipy")
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import audio_credits
import numpy as np
import world_sounds

SR = world_sounds.SR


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


def test_level_out_holds_a_loud_voice_down_and_leaves_the_rest():
    a = np.full(SR * 4, 0.05)
    a[SR : SR + SR // 2] = 0.5  # one voice 20 dB over the crowd
    out = world_sounds.level_out(a, *world_sounds.VOICES)
    gain = out / a
    assert gain[3 * SR] == pytest.approx(1.0)
    # 17 dB over the threshold, three to one.
    assert 20 * np.log10(gain[SR + SR // 4]) == pytest.approx(-17 * 2 / 3, abs=0.2)


def test_level_out_keeps_a_loop_seamless():
    a = np.full((SR * 2, 2), 0.05)
    a[:1000] = a[-1000:] = 0.5  # loud across the join
    gain = (world_sounds.level_out(a, *world_sounds.VOICES) / a)[:, 0]
    assert abs(gain[0] - gain[-1]) < 1e-3 and gain[0] < 0.7
