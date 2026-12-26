"""Summer plants stay off painted snow (Frostholm's pass, 23 Dec)."""

import importlib.util
import json
import types
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
pytest.importorskip("shapely")
import make_features as mf  # noqa: E402

BOULDER = mf.ms("mountain", "tundra_boulder")
FERN = "/Game/Ferns/SM_lady_fern_VarA"


@pytest.fixture
def mw(tmp_path, monkeypatch):
    (tmp_path / "world.json").write_text(json.dumps({"extent_m": 28448.0}))
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    spec = importlib.util.spec_from_file_location(
        "world_for_winter_test", Path(__file__).with_name("make_world_level.py")
    )
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def item(group, key, x):
    return [group, key, x * 100.0, 0.0, 0.0, 30.0, 1.0, 0.0, 0.0]


def test_only_the_trees_on_snow_turn_to_their_winter_kind(mw, monkeypatch):
    monkeypatch.setattr(mw, "at_stem", lambda grid, x, y: grid(x))
    stems = [
        [kind, x * 100.0, 0.0, 0.0, 10.0, 1.0]
        for x in (-20.0, 20.0)
        for kind in ("birch", "windpine", "snag", "pine_snow")
    ]
    out = mw.winter_trees(stems, lambda x: 255.0 if x > 0 else 0.0, lambda x: 50.0)
    assert out[:4] == stems[:4]
    assert [r[0] for r in out[4:]] == ["pine_snow", "windpine_snow", "snag", "pine_snow"]
    assert [r[1:] for r in out] == [r[1:] for r in stems]


def test_a_conifer_that_would_reach_the_lane_is_dropped(mw, monkeypatch):
    monkeypatch.setattr(mw, "at_stem", lambda grid, x, y: grid)
    birch = ["birch", 0.0, 0.0, 0.0, 0.0, 1.0]
    assert mw.winter_trees([birch], 255.0, mw.mi.ROAD_HALF + 3.0) == []
    assert len(mw.winter_trees([birch], 255.0, mw.mi.ROAD_HALF + 6.0)) == 1


def test_ferns_and_moss_go_from_snow_and_nowhere_else(monkeypatch):
    monkeypatch.setattr(mf, "_snow_near", lambda g: None)
    monkeypatch.setattr(mf, "_litter_at", lambda snow, g, x, y: 255 if x > 0 else 0)
    monkeypatch.setattr(mf, "seated_boulder_z", lambda g, x, y, z, *a: z)
    g = types.SimpleNamespace(z=lambda x, y: 0.0)
    rows = [("Undergrowth", FERN), ("Roadside", BOULDER), ("Features", BOULDER)]
    green = [item(group, key, -20) for group, key in rows]
    white = [item(group, key, 20) for group, key in rows]
    out = mf.winter_only(green + white, g)
    assert out[:3] == green
    snowy, cairn = out[3:]
    assert snowy[1].endswith("/SM_Rock_12") and snowy[2:4] == [2000.0, 0.0]
    assert cairn == white[2]


def test_root_mats_go_from_snow_and_nowhere_else(tmp_path, monkeypatch):
    snow = np.zeros((21, 21), np.uint8)
    snow[:, 15:] = mf.WINTER_SNOW  # from x = 35 m at 7 m a sample
    snow.tofile(tmp_path / "Snow.r8")
    monkeypatch.setattr(mf, "SRC", str(tmp_path))
    g = types.SimpleNamespace(n=21, spacing=7.0)
    roots = mf.ms("forest", "nordic_forest_ground_patch_root")
    bare, edge, white = (item("TreeFeet", roots, x) for x in (0, 28, 40))
    fern = item("Undergrowth", FERN, 40)
    # The mat a sample from the snow goes too: the paint fades across it.
    assert mf.snowed_feet([bare, edge, white, fern], g) == [bare, fern]


def test_snow_a_few_samples_away_counts(mw, tmp_path, monkeypatch):
    snow = np.zeros((21, 21), np.uint8)
    snow[10, 10] = 200
    snow.tofile(tmp_path / "Snow.r8")
    monkeypatch.setattr(mf, "SRC", str(tmp_path))
    near = mf._snow_near(types.SimpleNamespace(n=21))
    assert (near == mw.snow_nearby(snow)).all()
    assert near[10, 13] == 200 and near[10, 14] == 0


def test_every_rule_stops_at_the_same_snow(mw):
    assert mf.WINTER_SNOW == mw.WINTER_SNOW
    assert mf.WINTER_REACH == mw.WINTER_REACH
