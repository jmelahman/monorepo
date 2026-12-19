"""Unit tests for the coastal guardrail run planner and offline guardrail QA."""

import json
import math
import os
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import qa_guardrails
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


def test_side_flip_splits_runs_before_min_run_length():
    def side_station(k, side):
        st = _station(k)
        st["sea_side"] = side
        return st

    # A long +1 shoulder followed by a short -1 stub: the stub must not ride along on the long
    # run (old behaviour) and is dropped only after the split, leaving the long run intact.
    stations = [side_station(i, 1.0) for i in range(5)] + [
        side_station(5 + i, -1.0) for i in range(3)
    ]
    runs = rail_plan.plan_rail_runs(stations)
    assert [[s["k"] for s in r] for r in runs] == [[0, 1, 2, 3, 4]]

    # Two real shoulders each get their own run and endpoints.
    stations = [side_station(i, 1.0) for i in range(5)] + [
        side_station(5 + i, -1.0) for i in range(5)
    ]
    runs = rail_plan.plan_rail_runs(stations)
    assert [[s["k"] for s in r] for r in runs] == [list(range(5)), list(range(5, 10))]
    assert {s["sea_side"] for s in runs[0]} == {1.0}
    assert {s["sea_side"] for s in runs[1]} == {-1.0}


def test_side_flip_splits_even_across_a_bridged_soft_hole():
    st_a = _station(0)
    st_a["sea_side"] = 1.0
    soft = _station(1, soft=True)
    soft["sea_side"] = -1.0
    st_b = _station(2)
    st_b["sea_side"] = 1.0
    stations = [st_a, soft, st_b]
    runs = rail_plan.plan_rail_runs(stations, min_panels=1)
    assert [[s["k"] for s in r] for r in runs] == [[0], [1], [2]]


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


def test_exposed_tip_uses_local_panel_orientation_on_curved_runs():
    # A U-shaped run: the first panel points into the run (+X toward station 2), but the
    # endpoint chord from first to last points backwards. The old chord test picked the wrong
    # end; local panel orientation picks the first station.
    run = [
        {"px": 0.0, "py": 0.0, "pz": 10.0, "yaw": 0.0},
        {"px": 3.0, "py": 0.0, "pz": 10.0, "yaw": 15.0},
        {"px": 5.5, "py": 2.5, "pz": 10.0, "yaw": 60.0},
        {"px": 3.0, "py": 6.0, "pz": 10.0, "yaw": 150.0},
        {"px": -2.0, "py": 5.0, "pz": 10.0, "yaw": 180.0},
    ]
    yaw_of = lambda s: s["yaw"]  # noqa: E731
    # Endpoint chord (first -> last) has negative X against the first panel's +X.
    assert run[-1]["px"] - run[0]["px"] < 0
    assert rail_plan.exposed_tip(run, yaw_of) is run[0]


def test_terminal_placements_forward_and_reversed_use_local_panel_axes():
    forward = [
        {"gx": 10.0, "gy": 20.0, "pz": 30.0, "yaw": 0.0, "road_pitch": 3.0, "sea_side": 1},
        {"gx": 13.0, "gy": 20.0, "pz": 30.0, "yaw": 0.0, "road_pitch": 4.0, "sea_side": 1},
        {"gx": 16.0, "gy": 20.0, "pz": 31.0, "yaw": 0.0, "road_pitch": 5.0, "sea_side": 1},
    ]
    yaw_of = lambda s: rail_plan.rail_yaw(s["yaw"], s["sea_side"])  # noqa: E731
    pitch_of = lambda s: rail_plan.rail_pitch(s["road_pitch"], s["sea_side"])  # noqa: E731
    ends = rail_plan.terminal_placements(forward, yaw_of, pitch_of)
    tip, far = ends["tip"], ends["far"]
    assert tip["station"] is forward[0] and tip["has_post"]
    assert tip["x"] == 10.0 and tip["y"] == 20.0 and tip["z"] == 30.0 - 0.12
    assert tip["yaw"] == 0.0 and tip["pitch"] == 3.0
    # Far nose anchors at the last panel's baked post and faces back into the run.
    assert far["station"] is forward[-1] and not far["has_post"]
    assert math.isclose(far["x"], 16.0 + rail_plan.RAIL_POST_X, abs_tol=1e-9)
    assert math.isclose(far["y"], 20.0, abs_tol=1e-9)
    assert math.isclose(
        far["z"],
        31.0 - 0.12 + math.sin(math.radians(5.0)) * rail_plan.RAIL_POST_X,
        abs_tol=1e-9,
    )
    assert far["yaw"] == 180.0 and far["pitch"] == -5.0

    reversed_run = [
        {"gx": 10.0, "gy": 20.0, "pz": 30.0, "yaw": 0.0, "road_pitch": 3.0, "sea_side": -1},
        {"gx": 13.0, "gy": 20.0, "pz": 30.0, "yaw": 0.0, "road_pitch": 4.0, "sea_side": -1},
        {"gx": 16.0, "gy": 20.0, "pz": 31.0, "yaw": 0.0, "road_pitch": 5.0, "sea_side": -1},
    ]
    ends = rail_plan.terminal_placements(reversed_run, yaw_of, pitch_of)
    tip, far = ends["tip"], ends["far"]
    # Reversed run: local +X points back along the route, so the free tip is the last station.
    assert tip["station"] is reversed_run[-1]
    assert tip["x"] == 16.0 and tip["y"] == 20.0 and tip["yaw"] == 180.0
    assert tip["pitch"] == -5.0
    # Far nose sits at the first panel's baked post, 3.445 m along its reversed local +X (-X).
    assert far["station"] is reversed_run[0]
    assert math.isclose(far["x"], 10.0 - rail_plan.RAIL_POST_X, abs_tol=1e-9)
    assert far["yaw"] == 0.0 and far["pitch"] == 3.0


def test_terminal_placements_follow_each_boundary_panel_on_a_bend():
    # The far boundary panel points at 130 deg, not along the endpoint chord (about 90 deg).
    run = [
        {"gx": 0.0, "gy": 0.0, "pz": 5.0, "yaw": 0.0, "pitch": 0.0},
        {"gx": 3.0, "gy": 1.0, "pz": 5.5, "yaw": 30.0, "pitch": 2.0},
        {"gx": 4.0, "gy": 4.0, "pz": 6.5, "yaw": 90.0, "pitch": 4.0},
        {"gx": 3.0, "gy": 6.5, "pz": 7.5, "yaw": 130.0, "pitch": 6.0},
    ]
    yaw_of = lambda s: s["yaw"]  # noqa: E731
    pitch_of = lambda s: s["pitch"]  # noqa: E731
    ends = rail_plan.terminal_placements(run, yaw_of, pitch_of)
    assert ends["tip"]["station"] is run[0]
    far = ends["far"]
    assert far["station"] is run[-1]
    ux, uy = math.cos(math.radians(130.0)), math.sin(math.radians(130.0))
    assert math.isclose(far["x"], 3.0 + ux * rail_plan.RAIL_POST_X, abs_tol=1e-9)
    assert math.isclose(far["y"], 6.5 + uy * rail_plan.RAIL_POST_X, abs_tol=1e-9)
    assert far["yaw"] == 310.0 and far["pitch"] == -6.0


def _qa_case(curved=True, reversed_run=False, side_flip=None, merged_bug=False):
    """Build a features.json/routes.json pair with clean two-ended rail run(s).

    side_flip=N flips the shoulder after N stations; merged_bug emits terminals for the old
    merged single-run layout so QA must detect the missing inner ends.
    """
    line = []
    stations = []
    for k in range(80):
        if curved:
            # Gentle curve turning from east toward north-east over 40 m.
            x = k * math.cos(math.radians(k * 0.8))
            y = k * math.sin(math.radians(k * 0.8)) * 0.6
        else:
            x, y = float(k), 0.0
        line.append([x, y, 10.0 + 0.02 * k])
    for j, station in enumerate(range(10, 61, 3)):
        st = {"px": line[station][0], "py": line[station][1], "pz": line[station][2]}
        if curved:
            yaw = math.degrees(
                math.atan2(
                    line[station + 1][1] - line[station][1], line[station + 1][0] - line[station][0]
                )
            )
        else:
            yaw = 0.0
        side = -1 if reversed_run else 1
        if side_flip is not None and j >= side_flip:
            side = -side
        nx, ny = -math.sin(math.radians(yaw)), math.cos(math.radians(yaw))
        gx, gy = st["px"] + nx * side * 3.65, st["py"] + ny * side * 3.65
        st.update(gx=gx, gy=gy, yaw=yaw, road_pitch=1.0, sea_side=side)
        stations.append(st)
    yaw_of = lambda s: rail_plan.rail_yaw(s["yaw"], s["sea_side"])  # noqa: E731
    pitch_of = lambda s: rail_plan.rail_pitch(s["road_pitch"], s["sea_side"])  # noqa: E731
    items = []
    for st in stations:
        items.append(
            [
                "PCHCoast",
                "xb1icckdw_LOD0_TIER1_000",
                st["gx"] * 100.0,
                st["gy"] * 100.0,
                (st["pz"] - 0.12) * 100.0,
                yaw_of(st),
                [1.0, -1.0, 1.0],
                pitch_of(st),
                0.0,
            ]
        )
    if side_flip is not None and not merged_bug:
        groups = [stations[:side_flip], stations[side_flip:]]
    else:
        groups = [stations]
    for group in groups:
        ends = rail_plan.terminal_placements(group, yaw_of, pitch_of)
        for end, mesh in (("tip", "pch_rail_terminal"), ("far", "pch_rail_terminal_nose")):
            p = ends[end]
            items.append(
                [
                    "PCHCoast",
                    mesh,
                    p["x"] * 100.0,
                    p["y"] * 100.0,
                    p["z"] * 100.0,
                    p["yaw"],
                    1.0,
                    p["pitch"],
                    0.0,
                ]
            )
    features = {"items": items}
    routes = {"island": line}
    tmp = tempfile.mkdtemp()
    fp, rp = os.path.join(tmp, "features.json"), os.path.join(tmp, "routes.json")
    with open(fp, "w") as f:
        json.dump(features, f)
    with open(rp, "w") as f:
        json.dump(routes, f)
    return fp, rp, items


def test_qa_accepts_both_ends_on_curved_and_reversed_runs():
    for curved, reversed_run in ((True, False), (False, True), (True, True)):
        fp, rp, _ = _qa_case(curved, reversed_run)
        stats = qa_guardrails.analyze(fp, rp)
        assert stats["runs"] == 1
        assert stats["terminals"] == 2
        assert stats["terminal_tips"] == 1 and stats["terminal_fars"] == 1
        assert stats["terminal_ends"] == 2 and stats["terminal_runs"] == 1
        assert stats["missing_terminal_ends"] == 0
        assert stats["misoriented_terminals"] == 0
        assert stats["extra_terminals"] == 0


def test_qa_detects_side_flip_runs_and_requires_both_ends_independently():
    # Curved and straight routes with a shoulder swap mid-route: each physical run needs its
    # own two oriented terminals, detected from panel geometry alone.
    for curved in (False, True):
        fp, rp, _ = _qa_case(curved=curved, side_flip=8)
        stats = qa_guardrails.analyze(fp, rp)
        assert stats["runs"] == 2
        assert stats["terminals"] == 4
        assert stats["terminal_tips"] == 2 and stats["terminal_fars"] == 2
        assert stats["terminal_ends"] == 4 and stats["terminal_runs"] == 2
        assert stats["missing_terminal_ends"] == 0
        assert stats["misoriented_terminals"] == 0
        assert stats["extra_terminals"] == 0

        # Old layout emitted only the merged run's two ends; QA must flag the missing inner ends.
        fp_bad, rp_bad, _ = _qa_case(curved=curved, side_flip=8, merged_bug=True)
        bad = qa_guardrails.analyze(fp_bad, rp_bad)
        assert bad["runs"] == 2
        assert bad["missing_terminal_ends"] > 0


def test_qa_flags_missing_misoriented_and_extra_terminals():
    fp, rp, items = _qa_case(curved=True)
    # Drop the far nose: one exposed end is missing.
    fp2 = fp.replace("features.json", "missing.json")
    with open(fp2, "w") as f:
        json.dump({"items": [it for it in items if "terminal_nose" not in it[1]]}, f)
    stats = qa_guardrails.analyze(fp2, rp)
    assert stats["missing_terminal_ends"] == 1 and stats["terminal_runs"] == 0

    # Turn the far nose around: position matches but orientation is wrong.
    fp3 = fp.replace("features.json", "wrong_yaw.json")
    bad = [list(it) for it in items]
    for it in bad:
        if "terminal_nose" in it[1]:
            it[5] = (it[5] + 25.0) % 360.0
    with open(fp3, "w") as f:
        json.dump({"items": bad}, f)
    stats = qa_guardrails.analyze(fp3, rp)
    assert stats["misoriented_terminals"] == 1 and stats["terminal_runs"] == 0
    assert stats["extra_terminals"] == 0

    # A stray third terminal is extra and cannot stand in for an end.
    fp4 = fp.replace("features.json", "extra.json")
    extra = [list(it) for it in items]
    extra.append(["PCHCoast", "pch_rail_terminal_nose", 0.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0])
    with open(fp4, "w") as f:
        json.dump({"items": extra}, f)
    stats = qa_guardrails.analyze(fp4, rp)
    assert stats["extra_terminals"] == 1 and stats["terminal_runs"] == 1


def test_panel_mirror_keeps_beam_roadward_and_posts_seaward():
    # The scan's beam sits on local +Y; placements put local +Y seaward, so mirroring local Y
    # puts the beam road-side and the posts seaward behind it.
    assert rail_plan.PANEL_Y_SCALE < 0
    assert rail_plan.RAIL_PANEL_LEN > 3.4
