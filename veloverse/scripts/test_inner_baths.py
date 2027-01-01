"""Measure the generated meshes, not just the nominal radii of the baths."""

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("PIL")
pytest.importorskip("shapely")
pytest.importorskip("scipy")
baths = pytest.importorskip("v2_1.baths")
terrain = pytest.importorskip("v2_1.terrain")
roads = pytest.importorskip("v2_1.roads")
atlas = pytest.importorskip("v2_1.atlas")


def survey():
    # NS is one of the fixed alignments, not laterally fitted to the relief.
    xy = roads.metres(atlas.edges["NS"][1])
    s = roads.along(xy)
    return np.column_stack([np.interp(np.arange(s[-1]), s, col) for col in xy.T])


def test_bench_and_approaches(tmp_path):
    from scipy.interpolate import LinearNDInterpolator
    from scipy.spatial import cKDTree

    ns = survey()
    ij, delta = baths.patch()
    h = np.zeros((terrain.SIZE, terrain.SIZE), dtype="f")
    h[ij] = 28.4 + 0.0045 * delta[:, :, 0]
    before = h[ij].copy()
    with pytest.raises(ValueError):
        baths.cut(h, roads.metres(atlas.edges["SN"][1]))
    baths.cut(h, ns)
    h[ij] = np.rint(h[ij] / 0.04) * 0.04
    tree = cKDTree(ns)
    changed = delta[abs(h[ij] - before) > 0.021] + baths.CENTRE
    assert tree.query(changed)[0].min() > roads.HALF + terrain.STEP * np.sqrt(2)
    water, bank = baths.surfaces(h)

    def vertices(mesh, name):
        return np.array(mesh.parts[name].positions) / 100

    pool = vertices(water, "Spring")
    rim = vertices(bank, "Sinter")
    vapour = vertices(baths.steam(), "Vapour")
    assert np.allclose(pool[:, 2], baths.LEVEL)
    assert (terrain.sample(h, pool[:, :2]) < baths.LEVEL - 0.5).all()
    assert rim[:, 2].min() < baths.LEVEL < rim[:, 2].max()
    assert tree.query(np.vstack([pool, rim, vapour])[:, :2])[0].min() > roads.HALF + 2.5
    assert tree.query(vapour[:, :2])[0].min() > 14
    assert vapour[:, 2].min() == baths.LEVEL
    assert vapour[:, 2].max() < baths.LEVEL + 4.3

    # Check a fan of rays to the central water, including the raised mineral lips.
    shelf = LinearNDInterpolator(rim[:, :2], rim[:, 2])
    for eye in ([-2576.874, -3173.293, 30.120], [-2640.786, -3175.616, 29.827]):
        assert tree.query(eye[:2])[0] < 0.6
        rays = np.linspace(eye, pool[:193], 150)
        z = terrain.sample(h, rays[:, :, :2].reshape(-1, 2)).reshape(rays.shape[:2])
        assert (rays[:, :, 2] > z).all()
        assert np.nanmin(rays[:, :, 2] - shelf(rays[:, :, :2])) > 0.05

    baths.write(tmp_path, h)
    first = {p.name: p.read_bytes() for p in tmp_path.glob("*.gltf")}
    assert set(first) == {"Spring.gltf", "Sinter.gltf", "Vapour.gltf"}
    baths.write(tmp_path, h)
    assert all((tmp_path / name).read_bytes() == data for name, data in first.items())


def test_crowns_leave_water_and_eye_lines_open():
    trees = [
        ["pine", x * 100, y * 100, 2800, 0, 1.24]
        for x, y in [
            (-2609, -3156),
            (-2640, -3166),
            (-2578, -3166),
            (-2588, -3140),
            (-2609, -3110),
        ]
    ]
    assert baths.clear_trees(trees) == trees[-1:]
