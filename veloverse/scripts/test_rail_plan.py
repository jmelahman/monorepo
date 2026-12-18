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
