"""The demo rides agree with themselves and stay out of a real rider's folder."""

import datetime as dt
import math
import os
import pwd
from pathlib import Path

import make_demo_rides as demo
import pytest

DAY = dt.date(2026, 12, 26)


@pytest.fixture(scope="module")
def made():
    # A ring for every route, with two hills round it.
    ring = [
        (900 * math.cos(a), 900 * math.sin(a), 60 - 50 * math.cos(2 * a))
        for a in (math.tau * i / 720 for i in range(721))
    ]
    roads = {title: demo.Road(ring, length) for title, (length, _) in demo.ROUTES.items()}
    return demo.make(DAY, roads)


def test_rides_run_up_to_the_date(made):
    days = [dt.datetime.fromisoformat(r["started"]).date() for _, r in made[0]]
    assert len(days) == 48
    assert days == sorted(days)
    assert days[-1] == DAY - dt.timedelta(days=1)


def test_a_monday_has_a_ride_this_week():
    assert demo.RIDES[-1][0] == 1
    monday = dt.date(2026, 12, 28)
    assert monday.weekday() == 0
    roads = {
        t: demo.Road([(0, 0, 0), (900, 0, 0), (0, 0, 0)], n[0]) for t, n in demo.ROUTES.items()
    }
    newest = demo.make(monday, roads)[0][-1][1]["started"]
    assert dt.datetime.fromisoformat(newest).date() == monday


def test_bests_and_curve_come_from_the_samples(made):
    for _, ride in made[0]:
        watts = ride["samples"]["w"]
        for seconds, best in zip(demo.BEST_S, ride["summary"]["best_w"], strict=True):
            assert best == demo.best_average(watts, seconds)
            assert ride["curve_w"][demo.CURVE_S.index(seconds)] == round(best)


def test_the_newest_ride_has_the_summary_efforts(made):
    best = made[0][-1][1]["summary"]["best_w"]
    assert best[1] == pytest.approx(470, abs=8)
    assert best[2] == pytest.approx(325, abs=8)
    assert best[3] == pytest.approx(280, abs=8)


def test_xp_adds_up_and_climbs_have_watts(made):
    rides, profile, history = made
    assert profile["xp"] == sum(r["xp"] for _, r in rides)
    names = {name for _, climbs in demo.ROUTES.values() for *_, name in climbs}
    ridden = [c for _, r in rides for c in r["climbs"]]
    assert {c["name"] for c in ridden} == names
    assert all(c["w"] > 0 for c in ridden)
    assert len(ridden) == sum(len(h["efforts"]) for h in history.values())


def test_levels_match_the_game():
    assert demo.level_of(499) == (1, 499, 500)
    assert demo.level_of(500) == (2, 0, 600)
    assert demo.level_of(1100) == (3, 0, 700)


def test_refuses_a_real_home(tmp_path):
    with pytest.raises(SystemExit):
        demo.folder_of(pwd.getpwuid(os.getuid()).pw_dir)
    with pytest.raises(SystemExit):
        demo.folder_of(Path.home())
    (tmp_path / ".config" / "Veloverse").mkdir(parents=True)
    with pytest.raises(SystemExit):
        demo.folder_of(tmp_path)
