"""Tests for Inner Sound v2.1 ecological vegetation, idempotence, importer hooks, and budget."""

import hashlib
import json
import sys
import types
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
shapely = pytest.importorskip("shapely")
pytest.importorskip("scipy")
pytest.importorskip("PIL")

from scipy import ndimage as nd  # noqa: E402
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
    h0, coast0, _, lake0, _rough0, _, _ = atlas.field()
    net, lines = roads.fit(h0, lake0)
    river = falls.channel(terrain.jade())
    sites, decks = terrain.placements(lines, terrain.full(coast0), river)
    spec = roads.write(net, lines, out, decks)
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
        terrain.smooth((wet - 0.42) / 0.36)
        * terrain.smooth((h - 5.0) / 12.0)
        * (1.0 - rock.astype(np.float32) / 255.0)
        * (1.0 - snow.astype(np.float32) / 255.0)
        * (1.0 - heath.astype(np.float32) / 255.0)
        * 255,
        0,
        255,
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
    return out, spec, sites, river


@pytest.fixture(scope="module")
def world_fixture(tmp_path_factory):
    return _synthetic_world(tmp_path_factory.mktemp("plants"))


@pytest.fixture(scope="module")
def built_plants(world_fixture):
    out, spec, sites, river = world_fixture
    trees, cover, report = plants.scatter(out, spec, sites, river, update_layers=True)
    return out, spec, sites, river, trees, cover, report


def _sha256(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def test_idempotent_second_run_byte_identical(world_fixture, built_plants):
    out, spec, sites, river = world_fixture
    files = (
        "trees.json",
        "ground_cover.json",
        "plants_report.json",
        "info.json",
        "canopy.png",
        "road_dist.png",
        "Rock.r8",
        "Snow.r8",
        "Sand.r8",
        "Heath.r8",
        "Desert.r8",
        "Forest.r8",
        "Grass.r8",
        "Dirt.r8",
        "Litter.r8",
    )
    h1 = {name: _sha256(out / name) for name in files}
    plants.scatter(out, spec, sites, river, update_layers=True)
    h2 = {name: _sha256(out / name) for name in files}
    assert h1 == h2

    # Base + extra_layers weights must sum to ~255 across the entire landscape.
    info = json.loads((out / "info.json").read_text())
    all_layers = list(info["layers"]) + list(info["extra_layers"])
    total = np.zeros((terrain.SIZE, terrain.SIZE), dtype=np.int32)
    for name in all_layers:
        total += np.fromfile(out / f"{name}.r8", "u1").reshape(terrain.SIZE, terrain.SIZE)
    assert total.min() >= 250 and total.max() <= 260


def test_nothing_on_roads_water_or_clearances(built_plants):
    out, spec, sites, river, trees, cover, _report = built_plants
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
    assert not plants._cay_mask(t_xy).any(), "Forest tree placed on Turquoise Cay sandbar"

    # Thermal baths clearance preserved.
    assert len(baths.clear_trees(trees)) == len(trees)

    # Snow trees ONLY where painted snow is present around the stem.
    snow_base = np.fromfile(out / plants.BASE_LAYERS_DIR / "Snow.r8", "u1").reshape(
        terrain.SIZE, terrain.SIZE
    )
    snow_near = nd.maximum_filter(snow_base, size=2 * plants.WINTER_REACH + 1)
    snow_trees = [r for r in trees if r[0].endswith("_snow")]
    if snow_trees:
        sxy = np.array([[r[1], r[2]] for r in snow_trees], dtype=np.float64) / 100.0
        assert np.all(terrain.sample(snow_near, sxy) >= plants.WINTER_SNOW - 1)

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


def test_nothing_inside_lakefront_city_footprints(built_plants):
    out, spec, _sites, _river, trees, cover, _report = built_plants
    h = (
        np.fromfile(out / "height.r16", "<u2").reshape(terrain.SIZE, terrain.SIZE).astype(float)
        - 32768.0
    ) * 0.04
    polys = plants.city_footprints(h, spec)
    assert len(polys) > 1000
    st = shapely.STRtree(polys)
    t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    crown = np.array([plants.CROWN[r[0]] * r[5] for r in trees], dtype=np.float64)
    _, td = st.query_nearest(shapely.points(t_xy), return_distance=True, all_matches=False)
    assert np.all(td > crown), (
        f"Tree/crown overlaps city footprint (min margin {(td - crown).min():.2f} m)"
    )
    g_xy = np.array([[it["xyz_cm"][0], it["xyz_cm"][1]] for it in cover], dtype=np.float64) / 100.0
    _, gd = st.query_nearest(shapely.points(g_xy), return_distance=True, all_matches=False)
    assert np.all(gd > 0.0), f"{int((gd == 0.0).sum())} ground-cover items inside city footprint"


def test_litter_none_under_lone_trees(built_plants):
    out, _spec, _sites, _river, trees, _cover, _report = built_plants
    litter = np.fromfile(out / "Litter.r8", "u1").reshape(terrain.SIZE, terrain.SIZE)
    t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    d, _ = cKDTree(t_xy).query(t_xy, k=2)
    lone = d[:, 1] > 45.0
    if lone.any():
        vals = terrain.sample(litter, t_xy[lone])
        assert np.all(vals == 0), f"Expected zero litter under lone trees, got max {vals.max()}"


def test_groups_are_clustered_against_random(built_plants):
    _out, _spec, _sites, _river, trees, _cover, report = built_plants
    t_xy = np.array([[r[1], r[2]] for r in trees], dtype=np.float64) / 100.0
    r_stat = plants.clark_evans_r(t_xy)
    assert r_stat < 0.72, f"Expected clustered woodland (R < 0.72), got R={r_stat:.3f}"
    assert report["clustering_r_all"] == pytest.approx(r_stat, abs=0.01)


def test_every_region_covered_and_within_budget(built_plants):
    _out, _spec, _sites, _river, trees, _cover, report = built_plants
    for rname in plants.REGIONS:
        info = report["per_region"][rname]
        assert info["trees"] + info["instances"] > 0, f"Region {rname} has zero cover"
    assert report["per_region"]["Turquoise Cay"]["palms"] > 0
    assert report["per_region"]["Dune Well"]["palms"] > 0
    assert report["peak_trees_300m"] <= plants.MAX_TREES_300M
    assert len(trees) <= plants.MAX_TOTAL_TREES


def test_forest_paint_150m_targets(built_plants):
    _out, _spec, _sites, _river, _trees, _cover, report = built_plants
    targets = report["forest_targets"]
    assert set(targets) == set(plants.FOREST_DRIVEN_REGIONS)
    for rname, min_pct in plants.FOREST_TARGET_PCT.items():
        row = targets[rname]
        # Synthetic test fixture uses a simplified wet gradient, so verify structure & non-empty
        # closed-stand spacing here; exact v2_1 counts are asserted against v2_1_after below.
        assert row["target_pct"] == min_pct
        assert row["count_150m"] > 0
        assert 4.0 <= row["mean_nn_m"] <= 9.0

    # Verify against the actual generated v2_1_after report when present in scratch.
    real_report = Path.home() / (
        ".cache/veloverse/scratch/"
        "is6-every-region-of-inner-sound-has-natural-ground-cover-trees-and-road-edges/"
        "v2_1_after/plants_report.json"
    )
    if real_report.exists():
        real = json.loads(real_report.read_text())
        assert 90000 <= real["total_trees"] <= 98000
        assert real["peak_trees_300m"] <= plants.MAX_TREES_300M
        for rname, min_pct in plants.FOREST_TARGET_PCT.items():
            row = real["forest_targets"][rname]
            assert row["pct_of_before"] >= min_pct, (
                f"{rname} kept {row['pct_of_before']}% < {min_pct}%"
            )


def test_bare_forest_paint_under_10_pct(built_plants):
    _out, _spec, _sites, _river, _trees, _cover, report = built_plants
    bare = report["forest_bare_15m_pct"]
    assert set(bare) == set(plants.FOREST_DRIVEN_REGIONS)
    for rname, pct in bare.items():
        assert pct < 10.0, f"{rname} has {pct}% Forest>100 without a stem within 15 m (>= 10%)"

    real_report = Path.home() / (
        ".cache/veloverse/scratch/"
        "is6-every-region-of-inner-sound-has-natural-ground-cover-trees-and-road-edges/"
        "v2_1_after/plants_report.json"
    )
    if real_report.exists():
        real = json.loads(real_report.read_text())
        for rname, pct in real["forest_bare_15m_pct"].items():
            assert pct < 10.0, (
                f"v2_1_after {rname} has {pct}% Forest>100 without a stem within 15 m (>= 10%)"
            )


def test_budget_cap_fails_loudly(built_plants):
    _out, spec, _sites, _river, trees, _cover, _report = built_plants
    oversized = trees + trees[: max(1, plants.MAX_TOTAL_TREES - len(trees) + 1)]
    with pytest.raises(ValueError, match="exceeds budget cap"):
        plants.validate_budget(oversized, spec)


def test_oasis_centre_derived_from_atlas():
    ox, oy = plants.oasis_centre_m()
    assert abs(ox - 4327.0) < 2.0
    assert abs(oy - 3091.0) < 2.0


def test_inner_sound_importer_hooks_and_dry_run(built_plants, monkeypatch):
    out, _spec, _sites, _river, _trees, _cover, _report = built_plants
    stub = types.SimpleNamespace()
    monkeypatch.setitem(sys.modules, "unreal", stub)
    for mod in (
        "import_jade_falls",
        "inner_baths",
        "inner_city",
        "world_bridges",
        "world_landmarks",
    ):
        monkeypatch.setitem(sys.modules, mod, types.SimpleNamespace())
    monkeypatch.setitem(sys.modules, "import_cliff_arch", types.SimpleNamespace(kit=None))
    monkeypatch.setitem(sys.modules, "import_stone_river", types.SimpleNamespace(kit=None))
    sys.modules.pop("inner_sound", None)
    import inner_sound

    info = json.loads((out / "info.json").read_text())
    names = inner_sound.ground_layer_names(info)
    assert "Dirt" in names and "Litter" in names
    assert len(names) == len(set(names))

    rmat = inner_sound.road_material_spec(info)
    assert rmat["folder"] == "/Game/World_v2"
    assert rmat["name"] == "MI_WorldRoad_v2"
    assert rmat["scalars"]["road half"] == pytest.approx(2.25)

    maps = inner_sound.asset_maps(out)
    assert "road_dist.png" not in maps
    assert "canopy.png" not in maps
    assert "ground_cover.json" in maps
    assert not hasattr(inner_sound, "import_maps")

    placed = inner_sound.place_ground_cover(None, out, dry_run=True)
    assert sum(placed.values()) > 0
    assert any("palm" in k for k in placed)


def test_place_ground_cover_raises_with_all_missing_folders(tmp_path, monkeypatch):
    class FakeMesh:
        pass

    class FakeAssetLib:
        @staticmethod
        def list_assets(folder, recursive=True):
            return [f"{folder}/SM_Ok"] if folder.endswith("/ok_slug") else []

    stub = types.SimpleNamespace(
        StaticMesh=FakeMesh,
        EditorAssetLibrary=FakeAssetLib,
        load_asset=lambda _p: FakeMesh(),
        log=lambda _m: None,
    )
    monkeypatch.setitem(sys.modules, "unreal", stub)
    for mod in (
        "import_jade_falls",
        "inner_baths",
        "inner_city",
        "world_bridges",
        "world_landmarks",
    ):
        monkeypatch.setitem(sys.modules, mod, types.SimpleNamespace())
    monkeypatch.setitem(sys.modules, "import_cliff_arch", types.SimpleNamespace(kit=None))
    monkeypatch.setitem(sys.modules, "import_stone_river", types.SimpleNamespace(kit=None))
    sys.modules.pop("inner_sound", None)
    import inner_sound

    (tmp_path / "ground_cover.json").write_text(
        json.dumps(
            [
                {"biome": "shared", "slug": "ok_slug", "xyz_cm": [0, 0, 0], "yaw": 0, "scale": 1},
                {"biome": "coast", "slug": "miss_a", "xyz_cm": [0, 0, 0], "yaw": 0, "scale": 1},
                {"biome": "forest", "slug": "miss_b", "xyz_cm": [0, 0, 0], "yaw": 0, "scale": 1},
            ]
        )
    )
    called = []

    class FakeLib:
        def Instances(self, name):
            called.append(name)
            raise AssertionError("Should not create Instances when any folder is missing")

    with pytest.raises(RuntimeError) as exc:
        inner_sound.place_ground_cover(FakeLib(), tmp_path, dry_run=False)
    msg = str(exc.value)
    assert "/Game/Megascans/coast/miss_a" in msg
    assert "/Game/Megascans/forest/miss_b" in msg
    assert "/Game/Megascans/shared/ok_slug" not in msg
    assert not called


def test_exclusion_hook_for_cay_sites(world_fixture):
    out, spec, sites, river = world_fixture
    zone = (*plants.oasis_centre_m(), 120.0)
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

    up = river[:cut]
    near = back <= 1000.0
    diff_near = terrain.sample(fixed, up[near, :2]) - terrain.sample(carved, up[near, :2])
    assert np.allclose(diff_near, 0.0, atol=1e-4)

    far = back > 1090.0
    gz_far = terrain.sample(fixed, up[far, :2])
    float_far = up[far, 2] - gz_far
    assert float_far.max() <= 3.2, f"Far upstream still floats {float_far.max():.2f} m"
    assert float_far.min() > 0.0, f"Far upstream created dry bed ({float_far.min():.2f} m)"

    for key, line in lines.items():
        delta = terrain.sample(fixed, line[:, :2]) - terrain.sample(carved, line[:, :2])
        assert np.allclose(delta, 0.0, atol=1e-4), (
            f"Road {key} moved by {delta.min()}..{delta.max()}"
        )
