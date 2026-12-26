"""road_clear: nothing placed may stand on the road (#1266)."""

import importlib
import json
import os
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
import road_clear as rc  # noqa: E402

CUBE = "/Engine/BasicShapes/Cube"  # 1 m, centred


def surface(z=0.0):
    """A straight asphalt road along x at height z."""
    line = np.array([[-50.0, 0.0, z], [50.0, 0.0, z]])
    return rc.Surface([rc.densify(line, rc.HALF["asphalt"])])


def check(meshes=None, library=None):
    return rc.Check(surface(), rc.Shapes("", meshes or {}, library or {}))


def thing(x, y, z=0.5, key=CUBE, group="Roadside", scale=1.0, yaw=0.0):
    return [group, key, x * 100, y * 100, z * 100, yaw, scale, 0.0, 0.0]


def test_what_reaches_past_the_margin_is_found():
    edge = rc.HALF["asphalt"] + rc.MARGIN
    assert check().depth(thing(0, edge + 0.55)) == 0
    assert check().depth(thing(0, edge + 0.3)) == pytest.approx(0.2, abs=0.05)
    # A long thing whose middle is well off the road, turned across it.
    assert check().depth(thing(0, 5, scale=[8.0, 0.5, 1.0], yaw=90)) > 0.9


def test_overhead_underfoot_allowed_and_soft_pass():
    c = check()
    assert c.depth(thing(0, 0, z=3.0)) == 0
    assert c.depth(thing(0, 0, z=-0.45)) == 0
    assert c.depth(thing(0, 0, group="RoadMarkings")) == 0
    assert c.depth(thing(0, 0, key="/Game/Climb/Blades/blade_mid_A")) == 0


def test_an_unknown_mesh_is_reported_not_passed_quietly():
    c = check()
    assert c.overlaps([thing(0, 0, key="/Game/SM_New")]) == []
    assert c.shapes.unknown == {"/Game/SM_New"}


def test_clear_moves_off_drops_what_cannot_and_keeps_the_rest():
    far, near, middle = thing(0, 9), thing(3, 1.9), thing(6, 0.0)
    items, changes = check().clear([far, near, middle])
    assert items[0] == far and len(items) == 2
    moved = items[1]
    assert moved[2] == near[2] and moved[3] / 100 >= rc.HALF["asphalt"] + rc.MARGIN + 0.49
    assert check().overlaps(items) == []
    assert [new is None for _, new in changes] == [False, True]


def test_parts_at_one_spot_move_together_and_a_post_from_below_is_dropped():
    post, glass = thing(0, 1.6), thing(0, 1.6, scale=0.2)
    items, _ = check().clear([post, glass])
    assert items[0][2:5] == items[1][2:5] != post[2:5]
    buried = thing(0, 1.0, z=-4.0, scale=[0.3, 0.3, 10.0])
    assert check().clear([buried])[0] == []


def test_a_moved_thing_keeps_its_height_over_the_land():
    items, _ = check().clear([thing(0, 1.9)], ground=lambda x, y: y / 10)
    assert items[0][4] - 50 == pytest.approx((items[0][3] - 190) / 10, abs=0.2)


def test_a_tree_counts_its_trunk_and_not_its_crown():
    def box(half, low, high):
        v = np.array([[x, y, z] for x in (-half, half) for y in (-half, half) for z in (low, high)])
        return v, rc.hull_triangles(v)[1]

    tree = rc.shape_of([("M_Bark", *box(0.2, 0, 4)), ("M_Leaves", *box(5, 1, 6))])
    assert np.abs(np.array(tree)[:, :2]).max() < 0.3
    bush = rc.shape_of([("M_Leaves", *box(1.5, 0, 2))])
    assert np.abs(np.array(bush)[:, :2]).max() > 1.4


def test_trees_json_stems():
    c = check()
    trees = [["pine", 0, 200, 0, 0, 1.0], ["pine", 0, 600, 0, 0, 1.0]]
    assert c.stems(trees) == trees[:1]


def test_the_lighthouse_takes_a_clear_islet_over_the_shore_by_the_road():
    for name in ("scipy", "PIL", "shapely"):
        pytest.importorskip(name)
    mf = importlib.import_module("make_features")

    class Ground:
        spacing, n = 7.0, 401
        h = np.zeros((401, 401), np.float32)
        h[:200] = 5.0  # land to the north
        h[230:236, 290:296] = 3.0  # an islet
        sea = inland = np.zeros_like(h)

    class Road:
        def dist(self, x, y):
            return np.abs(np.asarray(y) + 14)  # along the shore

    x, y, _ = mf.lighthouse_spot(Ground(), Road(), 0.0, 0.0)
    assert 630 <= x <= 665 and 210 <= y <= 245


def test_the_built_world_has_nothing_on_the_road(load_features_json):
    """The same check over the generated world, where this machine has it."""
    places = [os.environ.get("OC_SRC"), "/workspace/ue/world_gen/ride_hub"]
    places.append(str(Path.home() / ".cache/opencycle/world_gen/ride_hub"))
    src = next((p for p in places if p and os.path.isfile(f"{p}/features.json")), None)
    if src is None:
        pytest.skip("no generated world here")
    features, world = rc.load(src, features=load_features_json(src))
    items = features["items"]
    hits = world.overlaps(items)
    assert not hits, f"{len(hits)} in the lane:\n{rc.summary(items, hits)}"
    with open(f"{src}/trees.json") as f:
        assert world.stems(json.load(f)) == []
    assert world.shapes.unknown == set(), "add their shapes: road_clear.py shapes"
