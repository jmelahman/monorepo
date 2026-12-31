"""Small checks of the Phase 1 inputs; no build or live world required."""

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("shapely")
pytest.importorskip("scipy")
pytest.importorskip("PIL")

atlas = pytest.importorskip("v2_1.atlas")
roads = pytest.importorskip("v2_1.roads")
terrain = pytest.importorskip("v2_1.terrain")


def test_rides_keep_parallel_links_distinct():
    net = roads.AtlasNetwork.__new__(roads.AtlasNetwork)
    net.chain = {i: [(i, True)] for i in range(len(atlas.edges))}
    used = set()
    for name, links in roads.RIDES.items():
        start = "S" if name == "Rift traverse" else links[0]
        steps = net.steps((start, links))
        assert [list(atlas.edges)[i] for i, _ in steps] == links.split()
        used.update(links.split())
    assert set(atlas.edges) - used == {"MU", "NQ"}


def test_single_falls_and_estuary():
    river = terrain.jade()
    drop = -np.diff(river[:, 2])
    assert np.all(drop > 0)
    (lip,) = np.flatnonzero(drop > 1)
    assert drop[lip] == 92
    assert np.array_equal(river[lip, :2], river[lip + 1, :2])
    assert river[0, 2] == 234 and river[-1, 2] == 0
    assert river[-1, 3] > 200


def test_landscape_units():
    assert roads.metres(300) == 0
    assert pytest.approx(660 * 1600 / 90) == (terrain.SIZE - 1) * terrain.STEP
    assert pytest.approx(2621.4) == 65535 * 0.04


def test_coral_sand_only_on_sheltered_south_coast():
    for key in ("AB", "BA", "BS", "SN", "DK"):
        assert not terrain.coral_zone(*atlas.edges[key][1].T).any()
    for key in ("HW", "CK"):
        assert terrain.coral_zone(*atlas.edges[key][1].T).any()


def test_v2_bridge_fits_deck_in_both_directions(tmp_path):
    dress = pytest.importorskip("dress_v2_1")
    x = np.arange(-30, 31, dtype=float)
    line = np.column_stack((x, x**2 / 300, x * 0.005))
    road = dict(key="CR", xyz=line.tolist())
    spec = dict(network=dict(roads=[road]), routes={"All coast": line[::-1].tolist()})
    site = dict(asset="StoneRiver", link="CR", xyz=line[30], span_m=20)
    dress.bridges(tmp_path, spec, dict(bridges=[site]))
    deck = np.array(road["xyz"])[20:41]
    assert np.linalg.norm(deck[-1] - deck[0]) == pytest.approx(20)
    assert np.allclose(deck[:, 1], site["xyz"][1])
    assert np.allclose(np.array(spec["island"])[20:41, 1], deck[:, 1], atol=1e-5)
    assert len(list(tmp_path.glob("approach_CR_*.gltf"))) == 2
