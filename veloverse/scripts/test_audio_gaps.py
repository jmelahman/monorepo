"""audio_gaps.py on made-up recordings: no Unreal."""

from array import array

import audio_gaps

RATE = audio_gaps.RATE


def tone(seconds):
    return array("h", [1000, -1000]) * int(seconds * RATE)


def zeros(seconds):
    return array("h", [0, 0]) * int(seconds * RATE)


def test_many_short_gaps_fail_and_name_their_share():
    passed, line = audio_gaps.check((tone(0.1) + zeros(0.025)) * 40 + tone(0.1))
    assert not passed
    assert "19.61% of 5.1 s" in line and "40 gaps" in line


def test_silence_around_the_clip_and_long_pauses_are_not_gaps():
    clip = zeros(3) + tone(2) + zeros(2.5) + tone(2) + zeros(1)
    passed, line = audio_gaps.check(clip)
    assert passed, line
    assert "0.00% of 6.5 s" in line and "0 gaps" in line


def test_a_sound_crossing_zero_or_quiet_on_one_side_is_no_gap():
    clip = (array("h", [0, 0]) * 8 + tone(0.001) + array("h", [0, 5]) * 4800) * 20
    assert audio_gaps.gaps(clip) == []


def test_a_silent_recording_fails():
    assert audio_gaps.check(zeros(5)) == (False, "the clip is silent")


def test_cuts_the_first_two_channels_from_a_raw_recording(tmp_path, capsys):
    frames = [[0.0] * 6] * RATE + [[0.25, -0.25, 0.9, 0.9, 0.9, 0.9]] * RATE
    raw = tmp_path / "raw.pcm"
    # A recording stopped mid-frame keeps its whole frames.
    raw.write_bytes(array("f", [v for f in frames for v in f]).tobytes() + b"\0" * 7)
    clip = tmp_path / "clip.wav"
    assert audio_gaps.main([str(raw), "--out", str(clip)]) == 0
    stereo, rate = audio_gaps.read_wav(str(clip))
    assert rate == RATE and len(stereo) == 2 * RATE
    assert list(stereo[:2]) == [8192, -8192]
    assert audio_gaps.main([str(clip)]) == 0
    assert "audio_gaps: ok" in capsys.readouterr().out
