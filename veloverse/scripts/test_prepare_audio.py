"""prepare_audio.py's loops on made-up takes: no Unreal."""

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")

import prepare_audio  # noqa: E402

SR = prepare_audio.TARGET_SR


def test_the_fade_loop_folds_its_ringing_tail_into_the_start():
    level = 0.1
    take = np.full((6 * SR, 2), level)
    loop = prepare_audio.make_fade_loop(take, 1.0, 4.0, 3.5, 5.0, hp_hz=None, target_rms=level)
    assert len(loop) == 3 * SR

    def gain(t):
        return np.cos(0.5 * np.pi * np.clip((t - 3.5) / 1.5, 0.0, 1.0)) ** 2

    # The loop is normalised as a whole, so compare with its middle, which is the take as it was.
    got = loop[:, 0] / loop[2 * SR, 0]
    t = 1.0 + np.arange(3 * SR) / SR
    want = gain(t)
    # What rings past the end (4 to 5 s of the take) is on top of the first second, not faded in.
    want[:SR] += gain(4.0 + np.arange(SR) / SR)
    np.testing.assert_allclose(got, want, atol=1e-9)
    assert got[0] > 1.7


def test_rain_drop_at_the_join_ducks_both_channels_across_the_wrap():
    loop = np.full((4096, 2), 0.01, dtype=np.float32)
    loop[0, 0] = 1.0
    limited = prepare_audio.limit_rain_drops(loop)
    assert limited[0, 0] == pytest.approx(np.sqrt(np.mean(loop**2)) * 10 ** (17 / 20))
    assert limited[0, 1] == pytest.approx(0.01 * limited[0, 0])
    assert 0 < limited[-1, 1] < 0.01
    np.testing.assert_array_equal(limited[-1], limited[1])
    np.testing.assert_array_equal(limited[2048], loop[2048])
