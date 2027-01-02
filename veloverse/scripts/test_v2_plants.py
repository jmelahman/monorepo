"""Tests for Inner Sound v2.1 ecological vegetation, road edges, clearances, and budget."""

from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
shapely = pytest.importorskip("shapely")
pytest.importorskip("scipy")
pytest.importorskip("PIL")

from scipy.spatial import cKDTree  # noqa: E402

atlas = pytest.importorskip("v2_1.atlas")
baths = pytest.importorskip("v2_1.baths")
falls = pytest.importorskip("v2_1.falls")
plants = pytest.importorskip("v2_1.plants")
roads = pytest.importorskip("v2_1.roads")
terrain = pytest.importorskip("v2_1.terrain")


def _synthetic_world(tmp_path: Path):
    """Build a compact valid v2_1 fixture covering all 8 regions without running make_v2_1."""
    out = tmp_path / "v2"
    out.mkdir(exist_ok=True)
    # Use the actual fitted road network & jade river so all 8 regions and landmarks match.
    h0, coast0, _, lake0, _rough0, _, _ = atlas.field()
    net, lines = roads.fit(h0, lake0)
    river = falls.channel(terrain.jade())
    sites, decks = terrain.placements(lines, terrain.full(coast0), river)
    spec = roads.write(net, lines, out, decks)
    # Fast coarse height/layer grids matching SIZE x SIZE so plants.scatter exercises real coords.
    rng = np.random.default_rng(7)
    h = np.clip(terrain.full(h0), -20.0, 990.0).astype(np.float32)
    q = np.rint(h / 0.04 + 32768.0).clip(0, 65535).astype("<u2")
    q.tofile(out / "height.r16")
    gy, gx = np.gradient(h, terrain.STEP)
    slope = np.degrees(np.arctan(np.hypot(gx, gy)))
    (np.clip(np.rint(slope / 90.0 * 255), 0, 255).astype("u1")).tofile(out / "slope.r8")
    east = np.linspace(-30, 630, terrain.SIZE, dtype=np.float32)[None, :]
    wet = np.broadcast_to(
        np.clip(0.75 - 0.55 * terrain.smooth((east - 320.0) / 120.0), 0.0, 1.0), h.shape
    )
    np.rint(wet * 255).astype("u1").tofile(out / "moisture.r8")
    np.rint(terrain.full(lake0) * 255).astype("u1").tofile(out / "crater_lake.r8")
    rock = np.clip(terrain.smooth((slope - 24.0) / 10.0) * 255, 0, 255).astype("u1")
    snow = np.clip(terrain.smooth((h - 328.0) / 55.0) * 255, 0, 255).astype("u1")
    sand = np.clip(
        terrain.carbonate(east, east.T, 0.0) * terrain.smooth((5.0 - h) / 2.0) * 255, 0, 255
    ).astype("u1")
    heath = np.clip(terrain.smooth((h - 110.0) / 80.0) * 180, 0, 255).astype("u1")
    desert = np.clip(terrain.dune_pocket(east, east.T, 0.0) * 255, 0, 255).astype("u1")
    forest = np.clip(
        terrain.smooth((wet - 0.42) / 0.36) * terrain.smooth((h - 5.0) / 12.0) * 255, 0, 255
    ).astype("u1")
    grass = np.clip(
        255 - np.minimum(255, rock.astype(int) + snow + sand + heath + desert + forest), 0, 255
    ).astype("u1")
    for name, arr in (
        ("Rock", rock),
        ("Snow", snow),
        ("Sand", sand),
        ("Heath", heath),
        ("Desert", desert),
        ("Forest", forest),
        ("Grass", grass),
    ):
        arr.tofile(out / f"{name}.r8")
    (out / "info.json").write_text(
        '{"size":4065,"spacing":288.71391076115486,"road_half":2.25,"biome":"world",'
        '"layers":["Rock","Snow","Sand","Heath","Desert","Forest","Grass"],'
        '"asset_root":"/Game/World_v2"}'
    )
    del rng
    return out, spec, sites, river


@pytest.fixture(scope="module")
def world_fixture(tmp_path_factory):
    return _synthetic_world(tmp_path_factory.mktemp("plants"))


@pytest.fixture(scope="module")
def built_plants(world_fixture):
    out, spec, sites, river = world_fixture
    trees, cover, report = plants.scatter(out, spec, sites, river, update_layers=False)
    return out, spec, sites, river, trees, cover, report


def test_deterministic_output(world_fixture, built_plants):
    out, spec, sites, river = world_fixture
    _out, _spec, _sites, _river, t1, c1, r1 = built_plants
    t2, c2, r2 = plants.scatter(out, spec, sites, river, update_layers=False)
    assert t1 == t2
    assert c1 == c2
    assert r1["peak_trees_300m"] == r2["peak_trees_300m"]
    assert r1["clustering_r_all"] == r2["clustering_r_all"]


def test_nothing_on_roads_water_or_clearances(built_plants):
    _out, spec, sites, river, trees, cover, _report = built_plants
    assert trees
    assert cover
    corridors = plants._road_corridors(spec, sites)
    stree = shapely.STRtree(corridors)

    t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    reach = (
        np.array([plants.CROWN[r[0]] * r[5] for r in trees], dtype=np.float64) + roads.HALF + 0.5
    )
    _, rd = stree.query_nearest(shapely.points(t_xy), return_distance=True, all_matches=False)
    assert np.all(rd > reach), f"Tree encroaches road: min margin {(rd - reach).min():.2f} m"

    # Nothing in Jade river channel or crater lake.
    jd, jidx = cKDTree(river[:, :2]).query(t_xy)
    assert np.all(jd > river[jidx, 3] / 2.0 + 4.0)
    assert np.all(plants._crater_distance_world(t_xy) > 9.0)

    # Thermal baths clearance preserved.
    assert len(baths.clear_trees(trees)) == len(trees)

    # Ground cover never sits on asphalt/bridges/pads.
    g_xy = np.array([[it["xyz_cm"][0], it["xyz_cm"][1]] for it in cover], dtype=np.float64) / 100.0
    _, grd = stree.query_nearest(shapely.points(g_xy), return_distance=True, all_matches=False)
    assert np.all(grd > roads.HALF + 0.5)

    # Palms strictly on Turquoise Cay or Dune Well oasis hollow.
    palms = [it for it in cover if "palm" in it["slug"]]
    assert palms, "Expected palm groves on cay and oasis"
    p_xy = np.array([[it["xyz_cm"][0], it["xyz_cm"][1]] for it in palms], dtype=np.float64) / 100.0
    allowed = plants._cay_mask(p_xy) | (plants._oasis_weight(p_xy) > 0.1)
    assert np.all(allowed), f"{int((~allowed).sum())} palms placed outside cay/oasis"


def test_groups_are_clustered_against_random(built_plants):
    _out, _spec, _sites, _river, trees, _cover, report = built_plants
    t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    r_stat = plants.clark_evans_r(t_xy)
    assert r_stat < 0.72, f"Expected clustered groves (R < 0.72), got R={r_stat:.3f}"
    assert report["clustering_r_all"] == pytest.approx(r_stat, abs=0.01)


def test_every_region_covered_and_within_budget(built_plants):
    _out, _spec, _sites, _river, trees, _cover, report = built_plants
    # Every canonical region must have vegetation (trees or cay palms/instances).
    for rname in plants.REGIONS:
        info = report["per_region"][rname]
        assert info["trees"] + info["instances"] > 0, f"Region {rname} has zero cover"
    # Zero forest trees physically on the Turquoise Cay sandbar itself; palms on cay & oasis.
    t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    assert not plants._cay_mask(t_xy).any(), "Forest tree placed on Turquoise Cay sandbar"
    assert report["per_region"]["Turquoise Cay"]["palms"] > 0
    assert report["per_region"]["Dune Well"]["palms"] > 0
    # Peak within 300 m of any road point must never exceed live world (1,422 near / 1,424 total).
    assert report["peak_trees_300m"] <= plants.MAX_TREES_300M
    assert len(trees) <= plants.TARGET_TOTAL_TREES
    # Species variety goes well beyond the old beech/birch/pine set.
    assert set(report["species_total"]).issuperset({"beech", "birch", "pine", "windpine", "snag"})


def test_exclusion_hook_for_cay_sites(world_fixture):
    out, spec, sites, river = world_fixture
    # Place a fake #1507 exclusion zone right over a Dune Well oasis palm spot.
    zone = (4327.0, 3091.0, 120.0)
    trees, cover, _ = plants.scatter(
        out, spec, sites, river, exclusions=[zone], update_layers=False
    )
    for r in trees:
        assert np.hypot(r[1] / 100.0 - zone[0], r[2] / 100.0 - zone[1]) > zone[2]
    for it in cover:
        x, y = it["xyz_cm"][0] / 100.0, it["xyz_cm"][1] / 100.0
        assert np.hypot(x - zone[0], y - zone[1]) > zone[2]


def test_upstream_river_bed_raised_without_touching_1km_or_roads():
    h0, coast0, dr0, lake0, rough0, _, _ = atlas.field()
    _, lines = roads.fit(h0, lake0)
    river = falls.channel(terrain.jade())
    coast = terrain.full(coast0)
    sites, _ = terrain.placements(lines, coast, river)
    sa = next(m for m in sites["landmarks"] if m["asset"] == "SeaArch")
    graded = terrain.grade(h0, coast0, rough0, dr0, lines, sites["bridges"])
    carved = terrain.carve(graded.copy(), river, sites["bridges"], arch_xyz=sa["xyz"])
    fixed = carved.copy()
    falls.raise_upstream_bed(fixed, river, list(lines.values()), terrain.STEP)

    cut = int(np.argmin(np.diff(river[:, 2]))) + 1
    step_u = np.hypot(*np.diff(river[: cut + 1, :2], axis=0).T)
    back = np.cumsum(step_u[::-1])[::-1]

    # Within 1 km of the lip: strictly untouched.
    up = river[:cut]
    near = back <= 1000.0
    diff_near = terrain.sample(fixed, up[near, :2]) - terrain.sample(carved, up[near, :2])
    assert np.allclose(diff_near, 0.0, atol=1e-4)

    # More than 1.09 km upstream: no floating > 3.2 m remains.
    far = back > 1090.0
    gz_far = terrain.sample(fixed, up[far, :2])
    float_far = up[far, 2] - gz_far
    assert float_far.max() <= 3.2, f"Far upstream still floats {float_far.max():.2f} m"
    assert float_far.min() > 0.0, f"Far upstream created dry bed ({float_far.min():.2f} m)"

    # Every road sample stays strictly untouched.
    for key, line in lines.items():
        delta = terrain.sample(fixed, line[:, :2]) - terrain.sample(carved, line[:, :2])
        assert np.allclose(delta, 0.0, atol=1e-4), (
            f"Road {key} moved by {delta.min()}..{delta.max()}"
        )
