"""The black-patch check tells an unlit piece of ground from a dark tree or rock (#1302)."""

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
import black_patches as bp  # noqa: E402


def snow():
    rng = np.random.default_rng(1)
    return rng.integers(160, 180, (1080, 1920, 3)).astype(np.uint8)


def test_a_black_wedge_in_the_snow_is_found():
    still = snow()
    still[620:640, 120:215] = 3
    assert bp.patches(still) == [(168, 630, 20 * 95)]


def test_dark_things_that_are_not_unlit_ground_are_not():
    still = snow()
    still[620:640, 120:215] = 12  # a spruce's shaded side is dark, not black
    still[600:660, 900:940] = 0  # the rider
    still[100:200, 300:400] = 0  # above the ground
    still[700:704, 300:304] = 0  # a speck
    still[800:900, 1200:1300] = 20  # a rock's gaps: black, but ringed by the dark rock
    still[840:860, 1240:1260] = 0
    assert bp.patches(still) == []


def test_a_gap_in_a_frosted_bush_is_not():
    still = snow()
    twigs = np.random.default_rng(2).integers(40, 240, (200, 300, 1)).astype(np.uint8)
    still[600:800, 100:400] = twigs
    still[690:710, 220:260] = 0
    assert bp.patches(still) == []


def test_the_size_is_judged_by_the_still():
    still = snow()[::2, ::2]
    still[310:318, 60:80] = 0
    assert len(bp.patches(still)) == 1


def test_sightings_close_together_on_one_side_are_one_place():
    assert bp.places([(100, True), (120, True), (145, True), (120, False), (300, True)]) == 3
    assert bp.places([]) == 0


def test_the_log_gives_each_still_its_metre():
    log = "x: RIDE shot /a/b/ride_07.png at t=16.0 km=53.012 x=1 y=-4 m, texture pool 1 MB\n"
    assert bp.metres(log) == {"ride_07.png": 53012.0}
