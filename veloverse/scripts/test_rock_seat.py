"""rock_seat: no placed rock's base may hang clear of the ground (#1251)."""

import importlib
import math
import os
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
import rock_seat as rs  # noqa: E402

SPACING = 7.0


def block(length=4.0, width=3.0, tall=2.0):
    """The vertices of a box standing on z = 0, its faces filled in."""
    n = np.linspace(-0.5, 0.5, 13)
    x, y, z = np.meshgrid(n * length, n * width, (n + 0.5) * tall)
    return np.column_stack([x.ravel(), y.ravel(), z.ravel()])


BLOCK = rs.shape_of(block())
SLAB = rs.shape_of(block(6.0, 6.0, 1.0))


def land(height):
    """A ground(x, y) over a 41 x 41 landscape with `height(x, y)` at its vertices."""
    at = (np.arange(41) - 20) * SPACING
    x, y = np.meshgrid(at, at)
    h = np.broadcast_to(height(x, y), x.shape).astype(np.float32)
    return lambda px, py: rs.surface(h, SPACING, px, py)


def rock(z=0.0, yaw=0.0, scale=1.0, pitch=0.0, roll=0.0, group="Cliffs", key="/Game/SM_Block"):
    return [group, key, 0.0, 0.0, z * 100, yaw, scale, pitch, roll]


FLAT = land(lambda x, y: 0 * x)
CREST = land(lambda x, y: -0.35 * np.abs(x))


def test_shape_keeps_the_outer_rim_and_the_top():
    rim, top = np.array(BLOCK["rim"]), np.array(BLOCK["top"])
    assert np.ptp(rim[:, 0]) == pytest.approx(4.0) and np.ptp(rim[:, 1]) == pytest.approx(3.0)
    assert rim[:, 2].max() == 0 and top[:, 2].min() == 2.0


def test_axes_turn_as_unreal_does():
    # FRotator: yaw turns X towards Y, a positive pitch lifts X, a positive roll drops Y.
    assert rs.axes(90, 0, 0)[0] == pytest.approx([0, 1, 0])
    assert rs.axes(0, 30, 0)[0] == pytest.approx([math.cos(math.radians(30)), 0, 0.5])
    assert rs.axes(0, 0, 30)[1] == pytest.approx([0, math.cos(math.radians(30)), -0.5])


def test_surface_splits_the_quad_like_the_landscape():
    h = np.zeros((3, 3), np.float32)
    h[1, 2] = 7.0  # the vertex at (7, 0)
    assert rs.surface(h, SPACING, 7.0, 0.0) == pytest.approx(7.0)
    assert rs.surface(h, SPACING, 3.5, 3.5) == pytest.approx(0.0)  # on the diagonal
    assert rs.surface(h, SPACING, 3.5, 0.0) == pytest.approx(3.5)


def test_a_bedded_rock_stays_as_it_is():
    item = rock(z=-0.5)
    assert rs.seat(item, BLOCK, FLAT) is item


def test_the_far_side_counts_on_a_crest():
    """The centre is on the ground and level; both ends hang. This is moor_back's slab."""
    item = rock(z=0.0)
    assert rs.gap(item, BLOCK, CREST) == pytest.approx(0.7, abs=0.05)
    got = rs.seat(item, BLOCK, CREST)
    assert rs.gap(got, BLOCK, CREST) <= -rs.BED + 1e-6
    assert got[:4] == item[:4] and got[5:] == item[5:]


def test_a_rock_that_would_sink_too_far_is_dropped():
    assert rs.seat(rock(z=1.5), BLOCK, FLAT) is None


def test_a_flat_slab_lies_along_the_slope_instead():
    for yaw in (0, 40, 130, 250):
        for height in (lambda x, y: 0.5 * x, lambda x, y: -0.4 * y, lambda x, y: 0.3 * x + 0.4 * y):
            ground = land(height)
            assert rs.sink(rock(yaw=yaw), SLAB, ground) is None
            got = rs.seat(rock(yaw=yaw), SLAB, ground)
            assert got is not None
            assert rs.gap(got, SLAB, ground) <= -rs.BED + 1e-6
            assert got[4] > -60  # laid on the slope, not pushed under it


def test_scale_pitch_and_roll_are_posed():
    for scale in (0.5, 1.4, [1.2, 0.7, 0.9]):
        for pitch, roll in ((0, 0), (12, 0), (0, -9), (8, 7)):
            got = rs.seat(rock(0.1, 35, scale, pitch, roll), BLOCK, CREST)
            assert got is None or rs.gap(got, BLOCK, CREST) <= rs.SLACK


def test_seat_all_leaves_the_rest_alone():
    shapes = {"SM_Block": BLOCK}
    other = ["Trees", "/Game/SM_Tree", 0, 0, 900, 0, 1, 0, 0]
    away = rock(z=5.0)
    away[2] = 5000.0
    items = [other, away, rock(z=0.1), rock(z=9.0)]
    kept, counts = rs.seat_all(items, shapes, FLAT, lambda x, y: x < 10)
    assert kept[0] is other and kept[1] is away and len(kept) == 3
    row = counts["Cliffs", "SM_Block"]
    assert (row["placed"], row["hung"], row["sunk"], row["dropped"], row["hang"]) == (2, 2, 1, 1, 0)


def test_rocks_in_the_way_of_the_outcrop_go():
    shapes = {"SM_Block": BLOCK}
    tree = ["Trees", "/Game/SM_Tree", 0, 0, 0, 0, 1, 0, 0]
    far = rock()
    far[2] = 1500.0
    kept = rs.clear_of([tree, rock(), far], shapes, [[0.0, 0.0], [1.0, 0.0]], 1.5)
    assert kept == [tree, far]


def test_seat_hung_moves_only_what_hangs():
    stands = rock(z=0.0)
    assert rs.seat_hung(stands, BLOCK, FLAT) is stands
    got = rs.seat_hung(rock(z=0.5), BLOCK, FLAT)
    assert rs.gap(got, BLOCK, FLAT) <= -rs.BED + 1e-6
    assert rs.seat_hung(rock(z=5.0), BLOCK, FLAT) is None
    mat = rs.shape_of(block(3.0, 1.5, 0.2))  # BED alone would hide three quarters of it
    got = rs.seat_hung(rock(z=0.055), mat, FLAT)
    assert rs.gap(got, mat, FLAT) == pytest.approx(-0.06, abs=2e-3)


def test_an_open_back_must_be_in_the_ground_too():
    """A sheet whose back edge is 1.8 m up can't be hidden on flat ground, only under a bank."""
    sheet = {**BLOCK, "open": [[-2.0, 0.0, 1.8], [-2.0, 1.0, 1.8]]}
    item = rock(z=0.0)
    assert rs.seat_hung(item, sheet, FLAT) is None
    bank = lambda x, y: np.where(np.asarray(x) < -1.5, 3.0, 0.0)  # noqa: E731
    assert rs.seat_hung(item, sheet, bank) is item


def test_a_rock_without_a_shape_is_an_error():
    with pytest.raises(KeyError, match="SM_New"):
        rs.seat_all([rock(key="/Game/SM_New")], {}, FLAT, lambda x, y: x == x)


@pytest.fixture(scope="module")
def world(load_features_json):
    """(items, meshes, on the heath?, ground) of the world data's features.json, where that is on
    this machine."""
    for name in ("shapely", "scipy", "PIL"):
        pytest.importorskip(name)
    base = Path.home() / ".cache"
    data = Path(os.environ.get("OC_SRC") or base / "opencycle/world_gen/ride_hub")
    if not os.environ.get("OC_SRC") and not data.exists():
        data = base / "veloverse/world_gen/ride_hub"
    plan = Path(os.environ.get("OC_PLAN") or data.parent / "hub")
    if not (data / "features.json").exists() or not plan.exists():
        pytest.skip("no world data here")
    make_features = importlib.import_module("make_features")
    with pytest.MonkeyPatch.context() as patch:
        patch.setattr(make_features, "SRC", str(data))
        patch.setattr(make_features, "PLAN", str(plan))
        ground, biomes = make_features.Ground(), make_features.Biomes()
        spec = load_features_json(data)
        rocks = [item for item in spec["items"] if item[0] in rs.GROUPS]
        at = np.array([item[2:4] for item in rocks], float) / 100
        heath = biomes.best(at[:, 0], at[:, 1]) == "heath"

    def land(x, y):
        return np.maximum(rs.surface(ground.h, ground.spacing, x, y), 0.0)

    return rocks, spec["meshes"], heath, land


def _batch_gaps(items, rim, land):
    """Vectorised equivalent of [rs.gap(it, {'rim': rim}, land) for it in items]."""
    arr = np.array([it[2:5] for it in items], float) / 100
    y = np.radians([it[5] for it in items])
    p = np.radians([it[7] for it in items])
    r = np.radians([it[8] for it in items])
    cy, sy, cp, sp, cr, sr = np.cos(y), np.sin(y), np.cos(p), np.sin(p), np.cos(r), np.sin(r)
    rot = np.empty((len(items), 3, 3))
    rot[:, 0, 0], rot[:, 0, 1], rot[:, 0, 2] = cp * cy, cp * sy, sp
    rot[:, 1, 0], rot[:, 1, 1], rot[:, 1, 2] = (
        sr * sp * cy - cr * sy,
        sr * sp * sy + cr * cy,
        -sr * cp,
    )
    rot[:, 2, 0], rot[:, 2, 1], rot[:, 2, 2] = (
        -(cr * sp * cy + sr * sy),
        cy * sr - cr * sp * sy,
        cr * cp,
    )
    scales = np.array(
        [it[6] if isinstance(it[6], (list, tuple)) else (it[6],) * 3 for it in items], float
    )
    rim_arr = np.asarray(rim, float)
    posed = (rim_arr[None, :, :] * scales[:, None, :]) @ rot + arr[:, None, :]
    return (posed[:, :, 2] - land(posed[:, :, 0], posed[:, :, 1])).max(axis=1)


def test_no_rock_hangs_in_the_built_world(world):
    """One that these rules didn't seat was placed after make_features.seat_rest, or by hand. Off
    the Moor the sea cliffs' Rock_A and Rock_C are left out: they stand on one another."""
    rocks, meshes, heath, land = world
    shapes = rs.load_shapes()
    grouped = {}
    for item, moor in zip(rocks, heath, strict=True):
        name = item[1].rsplit("/", 1)[-1]
        if not moor and item[0] == "Cliffs" and name in ("SM_Rock_A", "SM_Rock_C"):
            continue
        use_open = item[0] != "Stacks" and not moor
        grouped.setdefault((name, use_open), []).append(item)
    hang = []
    for (name, use_open), group in grouped.items():
        shape = shapes[name]
        rim = shape["rim"] + shape.get("open", []) if use_open else shape["rim"]
        gaps = _batch_gaps(group, rim, land)
        bad = np.flatnonzero(gaps > rs.SLACK)
        if len(bad):
            hang.extend(group[k] for k in bad.tolist())
    assert heath.sum() > 30000 and (~heath).sum() > 20000
    assert not hang, f"{len(hang)} rocks hang, the first {hang[0]}"
    assert not [k for k in {item[1] for item in rocks} if meshes[k].endswith("/SM_snow_embankment")]
