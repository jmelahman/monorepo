"""The cutting steps of world_sounds.py that shape a sound."""

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")

import world_sounds as W  # noqa: E402


def test_level_out_holds_a_loud_voice_down_and_leaves_the_rest():
    a = np.full(W.SR * 4, 0.05)
    a[W.SR : W.SR + W.SR // 2] = 0.5  # one voice 20 dB over the crowd
    out = W.level_out(a, *W.VOICES)
    gain = out / a
    assert gain[3 * W.SR] == pytest.approx(1.0)
    # 17 dB over the threshold, three to one.
    assert 20 * np.log10(gain[W.SR + W.SR // 4]) == pytest.approx(-17 * 2 / 3, abs=0.2)


def test_level_out_keeps_a_loop_seamless():
    a = np.full((W.SR * 2, 2), 0.05)
    a[:1000] = a[-1000:] = 0.5  # loud across the join
    gain = (W.level_out(a, *W.VOICES) / a)[:, 0]
    assert abs(gain[0] - gain[-1]) < 1e-3 and gain[0] < 0.7
