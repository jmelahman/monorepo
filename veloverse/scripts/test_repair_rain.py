"""repair_rain takes knocks out of rain, listed or only measured, and leaves the rest alone."""

import os
import sys

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import repair_rain  # noqa: E402

SR = 44100


# Loud single drops at times nothing lists, one of them on the loop join.
SINGLES = (2.97, 9.55, 11.999)


def rain_with_knocks():
    rng = np.random.default_rng(3)
    x = rng.standard_normal((12 * SR, 2)) * 0.03
    n = int(0.008 * SR)
    knock = rng.standard_normal((n, 1)) * np.exp(-np.arange(n) / (0.002 * SR))[:, None] * 0.4
    for t in repair_rain.DRIPS + SINGLES:
        x[(np.arange(n) + int(t * SR)) % len(x)] += knock
    return x


def test_the_knocks_go_and_the_rain_stays():
    x = rain_with_knocks()
    assert np.median(repair_rain.strength(x, SR)) > 12
    assert repair_rain.strength(x, SR, SINGLES).min() > 12
    y = repair_rain.mend(x, SR)
    assert y.shape == x.shape
    for low_hz in repair_rain.BANDS_HZ:
        assert repair_rain.over_rain(y, SR, low_hz).max() < repair_rain.KNOCK_DB
    assert repair_rain.knocks(y, SR) == []
    assert abs(repair_rain.loudness(y, SR) - repair_rain.loudness(x, SR)) < 0.02
    # Between hits only the loudness gain has touched it.
    quiet = slice(int(1.40 * SR), int(1.65 * SR))
    gain = (y[quiet] * x[quiet]).sum() / (x[quiet] ** 2).sum()
    assert np.allclose(y[quiet], x[quiet] * gain, atol=1e-9)
    assert np.abs(y[0] - y[-1]).max() < 0.15
