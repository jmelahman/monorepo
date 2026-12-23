"""The ground round raised roads and junctions: decks that don't flicker, banks that land."""

import importlib.util
import json
from pathlib import Path
from types import SimpleNamespace

import pytest

# The generators have a separate uv environment; the monorepo's default pytest does not.
np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
shapely = pytest.importorskip("shapely")

import city as city_plan  # noqa: E402


@pytest.fixture
def mwl(tmp_path, monkeypatch):
    """make_world_level on a small empty world (it reads its plan and grid when imported)."""
    (tmp_path / "world.json").write_text(json.dumps({"extent_m": 7112.0, "islands": []}))
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    monkeypatch.setenv("OC_RIDE_OUT", str(tmp_path))
    monkeypatch.setenv("OC_RES", "1017")
    path = Path(__file__).with_name("make_world_level.py")
    spec = importlib.util.spec_from_file_location("junction_ground_world", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_a_raised_road_stays_up_where_it_strays_from_the_plan(mwl, monkeypatch):
    """The built 606 wandered 4..8 m off its planned line; a 6 m cut-off dropped it to the ground
    and back every few metres. A road beside it with no lift takes none from it."""
    x = np.arange(0.0, 401.0, 10.0)
    plan = {"xyz": np.column_stack([x, 0 * x, 0 * x]).tolist(), "lift": [5.0] * len(x)}
    flat = {"xyz": np.column_stack([x, 0 * x + 5, 0 * x]).tolist()}
    monkeypatch.setattr(mwl, "graph_edges", lambda: [plan, flat])
    s = np.arange(0.0, 401.0)
    built = np.column_stack([s, 8 * np.sin(s / 30), 0 * s])
    beside = np.column_stack([s, 0 * s + 5, 0 * s])
    edges = {0: SimpleNamespace(xyz=built), 1: SimpleNamespace(xyz=beside)}
    net = SimpleNamespace(edges=edges, chain={0: [(0, True)], 1: [(1, True)]})
    up = mwl.edge_raise(net)
    assert up[0].min() == pytest.approx(5.0)
    assert up[1] is None


def test_the_city_grade_leaves_the_ground_round_a_pad(mwl):
    """Smoothing sank the bank round the 606's roundabout 1.5 m under its rim."""
    n = mwl.RES
    h = np.full((n, n), 5.0, np.float32)
    at = mwl.coords(np.arange(n))
    near = np.abs(at) < 40
    h[np.ix_(near, near)] = 12.0  # a raised junction in a low city
    foot = shapely.box(-600, -600, 600, 600)
    c = {"footprint": foot, "blocks": [], "streets": []}
    pad = shapely.Point(0, 0).buffer(17)
    was = h.copy()
    mwl.grade_city(h, c, [pad])
    y, x = np.meshgrid(at, at, indexing="ij")
    r = np.hypot(x, y)
    held = r < 17 + mwl.CITY_PAD_HOLD[0] - 1
    assert np.abs(h - was)[held].max() < 1e-3
    assert np.abs(h - was)[(r > 60) & (r < 100)].max() > 0.1  # and still graded past it


def test_no_street_or_block_stands_on_a_pads_bank():
    corners = [(0.0, 0.0), (1500.0, 0.0), (1500.0, 1500.0), (0.0, 1500.0)][: len(city_plan.LOOP)]
    edges = []
    for k, node in enumerate(city_plan.LOOP):
        a, b = np.array(corners[k]), np.array(corners[(k + 1) % len(corners)])
        t = np.linspace(0, 1, 151)[:, None]
        xyz = np.column_stack([a + (b - a) * t, np.zeros(151)])
        after = city_plan.LOOP[(k + 1) % len(corners)]
        edges.append(
            {"a": node, "b": after, "xyz": xyz.tolist(), "bridges": [], "lift": [8.0] * 151}
        )
    graph = {"nodes": [], "edges": edges}
    pad = shapely.Point(750, 750).buffer(17)
    free = city_plan.plan(graph)
    held = city_plan.plan(graph, pads=[pad])
    assert free["footprint"].distance(pad) == 0
    pieces = [b["poly"] for b in held["blocks"]]
    pieces += [shapely.LineString(s["line"]).buffer(s["width"] / 2) for s in held["streets"]]
    assert pieces and min(p.distance(pad) for p in pieces) > 5.0
