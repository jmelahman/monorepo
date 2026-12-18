"""Unit tests for the coastal guardrail run planner."""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import rail_plan


def _station(k, hard=None, soft=False):
    return {"k": k, "hard": hard, "soft": soft}


def _ok(k, n):
    return [_station(k + i) for i in range(n)]


def test_soft_one_and_two_sample_holes_bridge():
    assert rail_plan.GAP_BRIDGE_K == 2
    for hole in (1, 2):
        stations = _ok(0, 2) + [_station(2 + i, soft=True) for i in range(hole)] + _ok(2 + hole, 2)
        runs = rail_plan.plan_rail_runs(stations)
        assert len(runs) == 1
        assert len(runs[0]) == 4 + hole
        assert [s["k"] for s in runs[0]] == list(range(4 + hole))


def test_soft_hole_longer_than_bridge_k_splits():
    stations = _ok(0, 4) + [_station(4 + i, soft=True) for i in range(3)] + _ok(7, 4)
    runs = rail_plan.plan_rail_runs(stations)
    assert [len(r) for r in runs] == [4, 4]


def test_hard_failures_are_never_bridged():
    for reason in ("biome", "low", "inland", "ground", "turnout"):
        stations = [*_ok(0, 4), _station(4, hard=reason), *_ok(5, 4)]
        runs = rail_plan.plan_rail_runs(stations)
        assert [len(r) for r in runs] == [4, 4], reason
        assert runs[0][-1]["k"] == 3 and runs[1][0]["k"] == 5


def test_min_run_drops_short_runs():
    stations = [_station(i) for i in (0, 1, 2)] + [_station(3, hard="low")] + _ok(4, 4)
    runs = rail_plan.plan_rail_runs(stations)
    assert [len(r) for r in runs] == [4]
    assert [s["k"] for s in runs[0]] == [4, 5, 6, 7]
    # A bridged soft hole can bring a short-looking stub up to the minimum.
    stations = [*_ok(0, 2), _station(2, soft=True), *_ok(3, 1)]
    assert len(rail_plan.plan_rail_runs(stations)) == 1


def test_edge_soft_holes_are_not_bridged():
    stations = [_station(0, soft=True), *_ok(1, 4), _station(5, soft=True)]
    runs = rail_plan.plan_rail_runs(stations)
    assert [len(r) for r in runs] == [4]
    assert runs[0][0]["k"] == 1


def test_beam_follows_road_height():
    assert rail_plan.RAIL_DZ == -0.12
    for pz in (5.5, 10.83, 33.31, -2.0):
        assert rail_plan.rail_beam_z(pz) == pz + rail_plan.RAIL_DZ


def test_rail_yaw_and_pitch_follow_sea_side():
    assert rail_plan.rail_yaw(30.0, 1) == 30.0
    assert rail_plan.rail_yaw(30.0, -1) == 210.0
    assert rail_plan.rail_pitch(2.5, 1) == 2.5
    assert rail_plan.rail_pitch(2.5, -1) == -2.5


def test_exposed_tip_picks_the_unposted_run_end():
    run = [
        {"px": 0.0, "py": 0.0, "yaw": 0.0},
        {"px": 3.2, "py": 0.0, "yaw": 0.0},
        {"px": 6.4, "py": 0.0, "yaw": 0.0},
    ]
    forward = lambda s: rail_plan.rail_yaw(s["yaw"], 1)  # noqa: E731
    backward = lambda s: rail_plan.rail_yaw(s["yaw"], -1)  # noqa: E731
    # sea_side +1: local +X points along the run, so the start station's tip is exposed.
    assert rail_plan.exposed_tip(run, forward) is run[0]
    # sea_side -1: local +X points back along the run, so the end station's tip is exposed.
    assert rail_plan.exposed_tip(run, backward) is run[-1]


def test_panel_mirror_keeps_beam_roadward_and_posts_seaward():
    # The scan's beam sits on local +Y; placements put local +Y seaward, so mirroring local Y
    # puts the beam road-side and the posts seaward behind it.
    assert rail_plan.PANEL_Y_SCALE < 0
    assert rail_plan.RAIL_PANEL_LEN > 3.4
