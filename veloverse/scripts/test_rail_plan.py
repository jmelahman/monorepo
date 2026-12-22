"""Unit tests for the coastal guardrail run planner and offline guardrail QA."""

import itertools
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


def test_panel_positive_scale_keeps_beam_roadward_and_posts_seaward():
    # Negative-determinant HISM instances render near-black in -game/packaged builds, so panels
    # keep positive scale and flip yaw by 180 deg (and pitch sign) to put the beam roadward and
    # the posts seaward behind it.
    assert rail_plan.PANEL_Y_SCALE > 0
    assert rail_plan.RAIL_PANEL_LEN > 3.3
    assert rail_plan.RAIL_BEAM_END_X - rail_plan.RAIL_BEAM_START_X > 3.4
    assert rail_plan.PANEL_SCALE_MIN == 0.97
    assert rail_plan.PANEL_SCALE_MAX == 1.03

    # Verify both sea_side signs place local +Y roadward (opposite sea_side) with det > 0.
    for side in (1.0, -1.0):
        run = [{"gx": i * 3.3, "gy": 0.0, "pz": 10.0, "sea_side": side} for i in range(6)]
        planned = rail_plan.plan_panel_run(run)
        assert planned is not None
        for p in planned["panels"]:
            assert p["sx"] * p["sy"] * p["sz"] > 0
            _, ay, az = rail_plan.panel_axes(p)
            # ay.y * side < 0 means local +Y points opposite the seaward shoulder (toward road).
            assert p["sy"] * ay[1] * side < -0.99
            assert p["sz"] * az[2] > 0.99


def test_panel_local_point_uses_all_three_origin_coords():
    panel = {
        "x": 10.0,
        "y": 200.0,
        "z": 35.0,
        "yaw": 0.0,
        "pitch": 0.0,
        "sx": 1.0,
        "sy": -1.0,
        "sz": 1.0,
    }
    pt = rail_plan.panel_local_point(panel, 2.0, 0.5, 0.66)
    assert math.isclose(pt[0], 12.0, abs_tol=1e-9)
    assert math.isclose(pt[1], 199.5, abs_tol=1e-9)
    assert math.isclose(pt[2], 35.66, abs_tol=1e-9)


def test_planned_terminals_match_bent_and_reversed_boundary_panels():
    for side in (1.0, -1.0):
        # Gentle curve turning CCW so panels get non-zero bent meshes.
        run = []
        for i in range(10):
            ang = math.radians(i * 12.0)
            r = 12.0
            run.append(
                {
                    "gx": r * math.cos(ang),
                    "gy": r * math.sin(ang),
                    "pz": 20.0 + 0.1 * i,
                    "sea_side": side,
                }
            )
        planned = rail_plan.plan_panel_run(run)
        assert planned is not None
        panels = planned["panels"]
        assert any(p["mesh"] is not None for p in panels)
        ends = rail_plan.planned_terminal_placements(planned)
        tip_p = panels[0] if side < 0 else panels[-1]
        far_p = panels[-1] if side < 0 else panels[0]
        assert (
            math.dist(
                (ends["tip"]["x"], ends["tip"]["y"], ends["tip"]["z"]),
                (tip_p["x"], tip_p["y"], tip_p["z"]),
            )
            < 1e-9
        )
        assert math.isclose(ends["tip"]["yaw"], rail_plan.panel_start_yaw(tip_p), abs_tol=1e-9)
        post = rail_plan.panel_post_world(far_p)
        assert math.dist((ends["far"]["x"], ends["far"]["y"], ends["far"]["z"]), post) < 1e-9
        expected_far_yaw = (rail_plan.panel_end_yaw(far_p) + 180.0) % 360.0
        assert math.isclose(ends["far"]["yaw"], expected_far_yaw, abs_tol=1e-9)


def test_bend_solver_keeps_tight_hairpin_under_three_degrees():
    # R = 7 m 90-degree hairpin (matches the tightest Big Sur inside-bend hairpins).
    run = []
    for k in range(20):
        run.append({"gx": float(k * 3), "gy": 0.0, "pz": 30.0, "sea_side": -1.0})
    cx, cy, r = 57.0, 7.0, 7.0
    for deg in range(15, 91, 15):
        a = -math.pi * 0.5 + math.radians(deg)
        run.append(
            {"gx": cx + r * math.cos(a), "gy": cy + r * math.sin(a), "pz": 30.0, "sea_side": -1.0}
        )
    for k in range(1, 20):
        run.append({"gx": cx + r, "gy": cy + float(k * 3), "pz": 30.0, "sea_side": -1.0})
    planned = rail_plan.plan_panel_run(run)
    assert planned is not None
    panels = planned["panels"]
    assert all(rail_plan.PANEL_SCALE_MIN <= p["sx"] <= rail_plan.PANEL_SCALE_MAX for p in panels)
    assert all(p["sx"] * p["sy"] * p["sz"] > 0 for p in panels)
    max_kink = 0.0
    for i in range(len(panels) - 1):
        p0, p1 = panels[i], panels[i + 1]  # sea_side == -1 runs forward with PANEL_Y_SCALE == +1
        end0 = rail_plan.panel_anchor_end_world(p0)
        start1 = rail_plan.panel_anchor_start_world(p1)
        assert math.dist(end0, start1) < 1e-6
        b_end0 = rail_plan.panel_beam_end_world(p0)
        b_start1 = rail_plan.panel_beam_start_world(p1)
        ey = math.radians(rail_plan.panel_end_yaw(p0))
        sy = math.radians(rail_plan.panel_start_yaw(p1))
        ep, sp = math.radians(p0["pitch"]), math.radians(p1["pitch"])
        t0 = (math.cos(ep) * math.cos(ey), math.cos(ep) * math.sin(ey), math.sin(ep))
        t1 = (math.cos(sp) * math.cos(sy), math.cos(sp) * math.sin(sy), math.sin(sp))
        beam_gap = sum((b_start1[m] - b_end0[m]) * t0[m] for m in range(3))
        assert -0.10 <= beam_gap <= -0.02, f"unexpected beam gap {beam_gap:.4f} m"
        dot = max(-1.0, min(1.0, sum(t0[m] * t1[m] for m in range(3))))
        max_kink = max(max_kink, math.degrees(math.acos(dot)))
    assert max_kink <= 3.0, f"hairpin kink {max_kink:.2f} deg > 3.0 deg"


def test_short_run_extends_trims_or_drops_within_three_percent():
    # ~12.0 m run (short of 4 * 0.97 * 3.4925 = 13.55 m):
    short_run = [{"gx": i * 3.0, "gy": 0.0, "pz": 20.0, "sea_side": 1.0} for i in range(5)]
    # Without extend budget and too short to trim to 4 panels -> dropped.
    assert rail_plan.plan_panel_run(short_run) is None
    # With extend budget -> extended to 4 panels within +/-3%.
    ext = rail_plan.plan_panel_run(short_run, allow_extend_start_m=1.5, allow_extend_end_m=1.5)
    assert ext is not None and ext["mode"] == "extended" and len(ext["panels"]) == 4
    assert all(
        rail_plan.PANEL_SCALE_MIN <= p["sx"] <= rail_plan.PANEL_SCALE_MAX for p in ext["panels"]
    )

    # ~19.0 m run between hard boundaries: trims to 5 panels within +/-3%.
    mid_run = [{"gx": i * 3.166, "gy": 0.0, "pz": 20.0, "sea_side": 1.0} for i in range(7)]
    trimmed = rail_plan.plan_panel_run(mid_run, allow_extend_start_m=0.0, allow_extend_end_m=0.0)
    assert trimmed is not None and trimmed["mode"] == "trimmed" and len(trimmed["panels"]) == 5
    assert all(
        rail_plan.PANEL_SCALE_MIN <= p["sx"] <= rail_plan.PANEL_SCALE_MAX for p in trimmed["panels"]
    )


def _qa_joint_fitted_case(side=1.0, bend=False):
    line = []
    run = []
    for k in range(100):
        if bend:
            ang = math.radians(k * 1.2)
            r = 16.0
            x, y = r * math.cos(ang), r * math.sin(ang)
        else:
            x, y = float(k), 0.0
        line.append([x, y, 15.0 + 0.02 * k])
    for k in range(10, 65, 3):
        px, py, pz = line[k]
        tx = line[k + 1][0] - line[k - 1][0]
        ty = line[k + 1][1] - line[k - 1][1]
        nt = math.hypot(tx, ty) or 1.0
        nx, ny = -ty / nt, tx / nt
        run.append(
            {"gx": px + nx * side * 3.65, "gy": py + ny * side * 3.65, "pz": pz, "sea_side": side}
        )
    planned = rail_plan.plan_panel_run(run)
    assert planned is not None
    items = []
    for p in planned["panels"]:
        mesh = p["mesh"] if p["mesh"] is not None else "xb1icckdw_LOD0_TIER1_000"
        items.append(
            [
                "PCHCoast",
                mesh,
                p["x"] * 100.0,
                p["y"] * 100.0,
                p["z"] * 100.0,
                p["yaw"],
                [p["sx"], p["sy"], p["sz"]],
                p["pitch"],
                0.0,
            ]
        )
    ends = rail_plan.planned_terminal_placements(planned)
    for end, mesh in (("tip", "pch_rail_terminal"), ("far", "pch_rail_terminal_nose")):
        pl = ends[end]
        items.append(
            [
                "PCHCoast",
                mesh,
                pl["x"] * 100.0,
                pl["y"] * 100.0,
                pl["z"] * 100.0,
                pl["yaw"],
                1.0,
                pl["pitch"],
                0.0,
            ]
        )
    tmp = tempfile.mkdtemp()
    fp, rp = os.path.join(tmp, "features.json"), os.path.join(tmp, "routes.json")
    with open(fp, "w") as f:
        json.dump({"items": items}, f)
    with open(rp, "w") as f:
        json.dump({"island": line}, f)
    return fp, rp, items


def test_qa_passes_joint_fitted_and_fails_on_every_violation():
    import pytest

    for side, bend in ((1.0, False), (-1.0, False), (1.0, True), (-1.0, True)):
        fp, rp, _ = _qa_joint_fitted_case(side=side, bend=bend)
        stats = qa_guardrails.analyze(fp, rp)
        assert stats["failures"] == [], (side, bend, stats["failures"])
        assert stats["joints_over_gap_1cm"] == 0
        assert stats["joints_over_top_step_1cm"] == 0
        assert stats["joints_over_kink_3deg"] == 0
        assert stats["orphan_runs"] == 0
        assert stats["scale_out_of_band"] == 0

    fp, rp, items = _qa_joint_fitted_case(side=1.0, bend=False)

    # Gap > 1 cm fails (shift panel 2 by 8 cm to open a 2 cm slit past the 6 cm lap)
    bad_gap = [list(it) for it in items]
    bad_gap[1] = list(bad_gap[1])
    bad_gap[1][2] += 8.0
    fp_gap = fp.replace("features.json", "gap.json")
    with open(fp_gap, "w") as f:
        json.dump({"items": bad_gap}, f)
    assert qa_guardrails.analyze(fp_gap, rp)["joints_over_gap_1cm"] >= 1
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp_gap, rp])

    # Top step > 1 cm fails (shift panel 2 up by 2 cm)
    bad_top = [list(it) for it in items]
    bad_top[1] = list(bad_top[1])
    bad_top[1][4] += 2.0
    fp_top = fp.replace("features.json", "top.json")
    with open(fp_top, "w") as f:
        json.dump({"items": bad_top}, f)
    assert qa_guardrails.analyze(fp_top, rp)["joints_over_top_step_1cm"] >= 1
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp_top, rp])

    # Kink > 3 deg fails (yaw panel 2 by 5 deg)
    bad_kink = [list(it) for it in items]
    bad_kink[1] = list(bad_kink[1])
    bad_kink[1][5] += 5.0
    fp_kink = fp.replace("features.json", "kink.json")
    with open(fp_kink, "w") as f:
        json.dump({"items": bad_kink}, f)
    assert qa_guardrails.analyze(fp_kink, rp)["joints_over_kink_3deg"] >= 1
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp_kink, rp])

    # Run < 4 panels fails
    bad_short = [list(it) for it in items if "xb1icckdw" in it[1]][:3]
    fp_short = fp.replace("features.json", "short.json")
    with open(fp_short, "w") as f:
        json.dump({"items": bad_short}, f)
    assert qa_guardrails.analyze(fp_short, rp)["orphan_runs"] == 1
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp_short, rp])

    # Scale outside +/-3% fails
    bad_scale = [list(it) for it in items]
    bad_scale[0] = list(bad_scale[0])
    bad_scale[0][6] = [1.05, 1.0, 1.0]
    fp_scale = fp.replace("features.json", "scale.json")
    with open(fp_scale, "w") as f:
        json.dump({"items": bad_scale}, f)
    assert qa_guardrails.analyze(fp_scale, rp)["scale_out_of_band"] == 1
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp_scale, rp])

    # Negative-determinant scale fails (renders black in -game/packaged builds)
    bad_neg = [list(it) for it in items]
    bad_neg[0] = list(bad_neg[0])
    bad_neg[0][6] = [1.0, -1.0, 1.0]
    fp_neg = fp.replace("features.json", "neg.json")
    with open(fp_neg, "w") as f:
        json.dump({"items": bad_neg}, f)
    assert qa_guardrails.analyze(fp_neg, rp)["negative_scale_panels"] == 1
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp_neg, rp])


def test_gentle_curve_uses_no_bent_panels():
    # R = 100 m curve: at 3.4925 m panel spacing, turn per joint is ~2.0 deg (well under 3 deg).
    run = []
    r = 100.0
    for i in range(40):
        ang = i * 3.0 / r
        run.append(
            {
                "gx": r * math.cos(ang),
                "gy": r * math.sin(ang),
                "pz": 25.0 + 0.03 * i,
                "sea_side": 1.0,
            }
        )
    planned = rail_plan.plan_panel_run(run)
    assert planned is not None
    assert all(p["mesh"] is None for p in planned["panels"])
    assert all(p["theta_local"] == 0.0 for p in planned["panels"])


def test_tight_bend_clusters_bent_panels_contiguously():
    # Long straight -> tight R=7 m 90-degree corner -> long straight.
    # Bent panels should appear only around the corner in one contiguous block (2 switches).
    run = [{"gx": float(k * 3), "gy": 0.0, "pz": 30.0, "sea_side": -1.0} for k in range(20)]
    cx, cy, r = 57.0, 7.0, 7.0
    for deg in range(15, 91, 15):
        a = -math.pi * 0.5 + math.radians(deg)
        run.append(
            {
                "gx": cx + r * math.cos(a),
                "gy": cy + r * math.sin(a),
                "pz": 30.0,
                "sea_side": -1.0,
            }
        )
    run.extend(
        {"gx": cx + r, "gy": cy + float(k * 3), "pz": 30.0, "sea_side": -1.0} for k in range(1, 20)
    )
    planned = rail_plan.plan_panel_run(run)
    assert planned is not None
    flags = [p["mesh"] is not None for p in planned["panels"]]
    assert any(flags) and not all(flags)
    switches = sum(1 for a, b in itertools.pairwise(flags) if a != b)
    assert switches == 2, f"expected one contiguous bent cluster, got {switches} switches"


def test_qa_reports_bent_and_switch_counts():
    fp, rp, _ = _qa_joint_fitted_case(side=1.0, bend=True)
    stats = qa_guardrails.analyze(fp, rp)
    assert stats["bent_panels"] > 0
    assert stats["straight_bent_switches"] == 0 or stats["straight_bent_switches"] >= 2
    assert stats["failures"] == []
    assert stats["min_beam_gap_m"] >= -0.10 and stats["max_beam_gap_m"] <= 0.0


def test_qa_fails_on_unshifted_seven_cm_scan_slit():
    # Reproduces the job 251 fault: straight Megascans panels placed at 3.4925 m intervals
    # assuming the beam spans [0, 3.4925] m. Because the scan's beam actually starts at
    # x = 0.0736 m and ends at x = 3.4829 m, every joint has a ~8.3 cm daylight slit.
    import pytest

    line = [[float(k), 0.0, 15.0] for k in range(40)]
    items = []
    for i in range(6):
        items.append(
            [
                "PCHCoast",
                "xb1icckdw_LOD0_TIER1_000",
                (i * 3.4925) * 100.0,
                365.0,
                1488.0,
                0.0,
                [1.0, -1.0, 1.0],
                0.0,
                0.0,
            ]
        )
    tmp = tempfile.mkdtemp()
    fp, rp = os.path.join(tmp, "slit.json"), os.path.join(tmp, "routes.json")
    with open(fp, "w") as f:
        json.dump({"items": items}, f)
    with open(rp, "w") as f:
        json.dump({"island": line}, f)
    stats = qa_guardrails.analyze(fp, rp)
    assert stats["joints_over_gap_1cm"] == 5
    assert stats["max_beam_gap_m"] > 0.07
    assert any("real beam-end gap" in msg for msg in stats["failures"])
    with pytest.raises(SystemExit):
        qa_guardrails.main([fp, rp])


def _load_make_features():
    import importlib

    import pytest

    pytest.importorskip("numpy")
    pytest.importorskip("scipy")
    pytest.importorskip("PIL")
    pytest.importorskip("shapely")
    return importlib.import_module("make_features")


def test_guardrail_post_ext_uses_railsteel_material():
    mf = _load_make_features()
    post_ext = mf._rail_post_ext_mesh()
    end_ext = mf._rail_end_post_ext_mesh()
    assert list(post_ext.parts.keys()) == ["railsteel"]
    assert list(end_ext.parts.keys()) == ["railsteel"]


def test_missing_guardrail_fbx_fails_unless_fallback_allowed(tmp_path, monkeypatch, capsys):
    import pytest

    mf = _load_make_features()
    missing_src = tmp_path / "custom_world" / "world_gen" / "ride_hub"
    missing_fab = tmp_path / "empty_fab_prep"
    monkeypatch.setattr(mf, "SRC", str(missing_src))
    monkeypatch.setenv("OC_FAB_PREP", str(missing_fab))

    expected_src_fbx = str(tmp_path / "custom_world" / "fab_prep" / mf._GUARDRAIL_FBX_REL)
    expected_env_fbx = str(missing_fab / mf._GUARDRAIL_FBX_REL)

    with pytest.raises(FileNotFoundError) as exc:
        mf._load_guardrail_fbx_corners()
    msg = str(exc.value)
    assert expected_src_fbx in msg
    assert expected_env_fbx in msg
    assert "--allow-guardrail-fallback" in msg

    with pytest.raises(FileNotFoundError) as exc2:
        mf._rail_bent_panel_mesh(10.0)
    assert expected_env_fbx in str(exc2.value)

    assert mf._load_guardrail_fbx_corners(allow_fallback=True) is None
    err = capsys.readouterr().err
    assert expected_env_fbx in err

    fallback_mesh = mf._rail_bent_panel_mesh(10.0, allow_fallback=True)
    assert "railsteel" in fallback_mesh.parts
    assert len(fallback_mesh.parts["railsteel"].positions) > 0


def test_bad_guardrail_fbx_header_fails_unless_fallback_allowed(tmp_path, monkeypatch):
    import pytest

    mf = _load_make_features()
    bad_fbx = tmp_path / "fab_prep" / mf._GUARDRAIL_FBX_REL
    bad_fbx.parent.mkdir(parents=True)
    bad_fbx.write_bytes(b"not a binary fbx file")
    monkeypatch.setenv("OC_FAB_PREP", str(tmp_path / "fab_prep"))
    mf._GUARDRAIL_FBX_CACHE.clear()

    with pytest.raises(ValueError) as exc:
        mf._load_guardrail_fbx_corners()
    assert str(bad_fbx) in str(exc.value)

    assert mf._load_guardrail_fbx_corners(allow_fallback=True) is None


def test_make_features_cli_fails_with_missing_fbx_path(tmp_path):
    import subprocess

    _load_make_features()
    missing_fab = tmp_path / "no_fab"
    env = dict(os.environ, OC_SRC=str(tmp_path / "wg" / "ride_hub"), OC_FAB_PREP=str(missing_fab))
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "make_features.py")
    proc = subprocess.run(
        [sys.executable, script],
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert proc.returncode != 0
    combined = proc.stdout + proc.stderr
    assert "Modular_Metal_Guardrail_Kit_xb1icckdw_High.fbx" in combined
    assert str(missing_fab) in combined

    proc_fb = subprocess.run(
        [sys.executable, script, "--allow-guardrail-fallback"],
        env=env,
        capture_output=True,
        text=True,
        timeout=30,
    )
    combined_fb = proc_fb.stdout + proc_fb.stderr
    assert "WARNING:" in combined_fb
    assert "missing 11 city kit source(s)" in combined_fb


def test_rail_plant_clearance_constants():
    mf = _load_make_features()
    assert mf.RAIL_CLEAR_BUSH >= 2.5
    assert mf.RAIL_CLEAR_FLOWER >= 2.0
    assert mf.RAIL_CLEAR_FERN >= 2.0


def test_rail_clearance_only_removes_the_plants_near_the_rail(tmp_path, monkeypatch):
    """With a rail planned, every other plant keeps its exact place, turn, size and mesh."""
    mf = _load_make_features()
    np = mf.np
    rail_y = 9.0  # a rail line beside a road along y = 0

    class Ground:
        n, spacing, slope, inland = 64, 40.0, "slope", "inland"

        def at(self, field, x, y):
            return np.full(np.shape(x), 0.1 if field == "slope" else 10.0)

        def z(self, x, y):
            return np.full(np.shape(x), 5.0)

    class Road:
        shore = None

        def __init__(self, rail):
            self.rail = rail
            self.tree = type("Tree", (), {})()
            self.tree.data = np.array([[5.0 * k, 0.0] for k in range(400)])

        def dist(self, x, y):
            return np.abs(y)

        def rail_dist(self, x, y):
            y = np.asarray(y, dtype=float)
            return np.abs(y - rail_y) if self.rail else np.full(y.shape, np.inf)

    class Biomes:
        def best(self, x, y):
            return np.where(np.asarray(x) < 1000.0, "heath", "snow")

    stems = [["beech", 100.0 * x, 100.0 * y, 0, 0, 1.0] for x in range(0, 200, 3) for y in (8, 11)]
    (tmp_path / "trees.json").write_text(json.dumps(stems))
    monkeypatch.setattr(mf, "SRC", str(tmp_path))
    monkeypatch.setattr(mf, "_litter_layer", lambda g: np.full((g.n, g.n), 255, np.uint8))

    def scatter(rail):
        out = mf.Out()
        rng = np.random.default_rng(3)
        mf.undergrowth(out, Ground(), Road(rail), rng, [])
        mf.fab_foliage(out, Ground(), Biomes(), Road(rail), rng, [])
        return out.items

    def cleared(item):
        group, mesh = item[0], item[1]
        radius = {
            "Undergrowth": mf.RAIL_CLEAR_FERN,
            "FabWildflowers": mf.RAIL_CLEAR_FLOWER,
            "FabBushes": mf.RAIL_CLEAR_BUSH if "beach_rose" in mesh else 0.0,
        }.get(group, 0.0)
        return abs(item[3] / 100.0 - rail_y) < radius

    without, with_rail = scatter(False), scatter(True)
    for group in ("Undergrowth", "FabWildflowers", "FabBushes"):
        assert any(i[0] == group and cleared(i) for i in without), group
    assert with_rail == [i for i in without if not cleared(i)]


def test_roadside_walls_keep_clear_of_the_same_point_whichever_way_a_panel_faces():
    mf = _load_make_features()
    x, y, yaw, pitch, sx = 100.0, 50.0, 30.0, 4.0, 1.01
    reach = (rail_plan.RAIL_BEAM_START_X + rail_plan.RAIL_BEAM_END_X) * sx
    reach *= math.cos(math.radians(pitch))
    far_x = x + reach * math.cos(math.radians(yaw))
    far_y = y + reach * math.sin(math.radians(yaw))
    # The panel as it was placed, from (x, y), and as it is now, turned round at the far end.
    turned = ["PCHCoast", "/Game/x/modular_metal_guardrail_kit/p", far_x * 100, far_y * 100, 0]
    turned += [yaw + 180.0, [sx, 1.0, 1.0], -pitch, 0.0]
    assert math.dist(mf._barrier_xy(turned), (x, y)) < 1e-6
    fence = ["Roadside", "/Game/x/SM_wooden_fence_A", 100.0, 200.0, 0, 0.0, 1.0, 0.0, 0.0]
    assert mf._barrier_xy(fence) == (1.0, 2.0)


def _full_inputs(mf, tmp_path):
    """Empty stand-ins for every input file main() requires, as (src, plan) folders."""
    src, plan = tmp_path / "ride_hub", tmp_path / "plan"
    paths = [plan / name for name in mf.PLAN_INPUTS]
    paths += [src / name for name in mf.SRC_INPUTS]
    paths += [
        src / folder / f"feat_{name}.gltf"
        for folder, names in mf.KIT_INPUTS.items()
        for name in names
    ]
    paths += [src / folder / f"feat_{name}.gltf" for name, (folder, *_r) in mf.CITY_KITS.items()]
    for path in paths:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("{}")
    return src, plan


def test_make_features_stops_on_a_missing_input_before_touching_the_folder(tmp_path, monkeypatch):
    import pytest

    mf = _load_make_features()
    src, plan = _full_inputs(mf, tmp_path)
    assert mf._missing_inputs(str(src), str(plan)) == []
    old_mesh = src / "feat_old.gltf"
    old_mesh.write_text("{}")
    monkeypatch.setattr(mf, "SRC", str(src))
    monkeypatch.setattr(mf, "PLAN", str(plan))
    for missing in (
        plan / "graph.json",
        src / "roundabouts.json",
        src / "trail.json",
        src / "harbour_kit/feat_lighthouse.gltf",
        src / "world_props/feat_bridge_pylon.gltf",
        src / "bloomingdale_kit/feat_606_planter_box.gltf",
        src / "alpine_chalet_kit/feat_alpine_chalet_a.gltf",
    ):
        missing.unlink()
        with pytest.raises(SystemExit) as exc:
            mf.main(allow_guardrail_fallback=True)
        assert str(missing) in str(exc.value)
        assert old_mesh.exists()
        missing.write_text("{}")


def test_make_features_looks_for_graph_json_in_the_default_plan_folder(tmp_path):
    """Without OC_PLAN, a hub/graph.json beside OC_SRC is not what gets read."""
    import subprocess

    mf = _load_make_features()
    src, _plan = _full_inputs(mf, tmp_path)
    env = dict(os.environ, OC_SRC=str(src))
    env.pop("OC_PLAN", None)
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "make_features.py")
    code = (
        "import runpy, sys; "
        f"sys.path.insert(0, {os.path.dirname(script)!r}); "
        f"print(runpy.run_path({script!r})['PLAN'])"
    )
    proc = subprocess.run(
        [sys.executable, "-c", code], env=env, capture_output=True, text=True, timeout=60
    )
    assert proc.stdout.strip() == "/workspace/ue/world_gen/hub", proc.stderr
