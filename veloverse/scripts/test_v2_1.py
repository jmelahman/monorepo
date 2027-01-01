"""Small checks of the Phase 1 inputs; no build or live world required."""

import shlex
from pathlib import Path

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
    info = {}
    dress.update_rides(info, spec)
    fitted = np.array(spec["island"])
    distance = roads.along(np.vstack((fitted, fitted[0])))[-1]
    assert info["rides"][0]["km"] == pytest.approx(distance / 1000)
    assert len(list(tmp_path.glob("approach_CR_*.gltf"))) == 2


def test_ride_measurements_use_plan_distance_and_wrap_only_laps():
    # The full 5 m climb spans the seam, from the last corner through the first.
    lap = [[0, 0, 2], [30, 0, 5], [30, 20, 5], [0, 20, 0]]
    ride = roads.ride_info("Jade", lap)
    assert ride["km"] == pytest.approx(0.1)
    assert ride["ascent_m"] == 5
    assert ride["max_up_50m_pct"] == 10
    assert ride["max_down_50m_pct"] == 10
    # The steepest window ends at a vertex but starts between irregular samples.
    climb = roads.ride_info("MU", [[0, 0, 0], [30, 0, 1], [65, 0, 8], [100, 0, 8]])
    assert not climb["closed"] and climb["ascent_m"] == 8
    assert climb["max_up_50m_pct"] == 15
    assert climb["max_down_50m_pct"] == 0


def test_fitted_circuits_and_picker():
    dress = pytest.importorskip("dress_v2_1")
    h, _, _, lake, *_ = atlas.field()
    net, lines = roads.fit(h, lake)
    seen = set()
    for name, route in net.routes.items():
        # Recover directed steps from the actual sampled path, skipping pad connectors.
        edges = route.edge[route.edge >= 0]
        ids = edges[np.r_[True, np.diff(edges) != 0]]
        keys = [list(atlas.edges)[i] for i in ids]
        assert keys == roads.RIDES[name].split()
        assert len(set(keys)) == len(keys)  # no backtracking, including at the seam
        assert not set(keys).intersection(roads.SUMMITS)
        assert frozenset(keys) not in seen  # also excludes rotated and reversed clones
        seen.add(frozenset(keys))
        node = start = "S" if name == "Rift traverse" else keys[0][0]
        for i, key in zip(ids, keys, strict=True):
            at = route.at[route.edge == i]
            src, dst = key if at[-1] > at[0] else key[::-1]
            assert src == node
            node = dst
        assert node == start
        assert np.linalg.norm(route.line[-1] - route.line[0]) < 1.6

    spec = dict(
        routes={k: r.line for k, r in net.routes.items()},
        network=dict(roads=[dict(key=k, xyz=p) for k, p in lines.items()]),
    )
    info = {}
    dress.update_rides(info, spec)
    rides = {r["key"]: r for r in info["rides"]}
    assert next(iter(rides)) == "All coast"
    assert set(rides) == set(roads.RIDES) | {"MU", "NQ"}
    assert all(r["title"] not in atlas.edges for r in rides.values())
    assert {k for k, r in rides.items() if r["cave"]} == {"Lantern Cut"}
    assert "Jade" in rides["Lantern Cut"]["blurb"]
    assert "Open falls shelf" in rides["Jade"]["blurb"]
    for key, km, gain in [
        ("Arch circuit", 4.6, 42),
        ("Falls market", 15.5, 92),
        ("Sound shores", 37.6, 204),
    ]:
        ride = rides[key]
        assert ride["closed"] and not ride["cave"]
        assert ride["km"] == pytest.approx(km, abs=0.1)
        assert ride["ascent_m"] == pytest.approx(gain, abs=1)
        assert max(ride["max_up_50m_pct"], ride["max_down_50m_pct"]) < 3

    assert len(rides) == len({r["title"] for r in rides.values()}) == 21
    assert sum(r["closed"] for r in rides.values()) == 19
    assert rides["MU"]["title"] == "Crown Summit"
    assert rides["NQ"]["title"] == "Caldera Rim"
    for key, ride in rides.items():
        path = np.asarray(spec["routes"][key])
        reverse = roads.ride_info(key, path[::-1])
        assert reverse["blurb"] == ride["reverse_blurb"]
        if ride["closed"]:
            assert reverse["ascent_m"] == pytest.approx(ride["ascent_m"])
        else:
            assert reverse["ascent_m"] < 1

    # Unreal silently falls back to All coast for a stale -RideRoute title.
    by_title = {r["title"]: spec["routes"][r["key"]] for r in rides.values()}
    for line in Path(__file__).with_name("inner_stills.sh").read_text().splitlines():
        if not line.startswith("shot upland "):
            continue
        _, _, name, start, title, camera, _ = shlex.split(line)
        point = np.asarray(by_title[title][int(start)])
        if name == "moor_tors":
            assert np.linalg.norm(point[:2] - np.fromstring(camera, sep=",")[:2]) < 0.5


def test_tree_clearance_uses_fitted_links_turns_pads_and_scaled_crowns():
    dress = pytest.importorskip("dress_v2_1")
    spec = dict(
        network=dict(
            roads=[dict(xyz=[[0, 0, 0], [100, 0, 0]])],
            turns=[dict(xyz=[[100, 0, 0], [120, 20, 0]])],
        ),
        junctions={"J": dict(curb=[[120, 0], [150, 0], [150, 30], [120, 30]])},
    )
    sites = dict(bridges=[dict(asset="CliffArch", xyz=[50, 0, 0], yaw_deg=0, span_m=20)])

    def oak(x, y, s=1):
        return ["beech", x * 100, y * 100, 0, 0, s]

    trees = [
        oak(15, 13),
        oak(15, 13, 0.7),
        oak(110, 16),
        oak(140, 20),
        oak(0, -40),
        oak(50, 22),
        oak(50, 35),
    ]
    expected = [trees[1], trees[-1]]
    for _ in range(2):
        assert dress.clear_trees(trees, spec, sites) == expected


@pytest.mark.parametrize(
    "key,run,gain,peak", [("NQ", 3280, 155, 9.5), ("FM", 6960, 406, 8.5), ("MU", 11775, 915, 11.2)]
)
def test_climb_shelves_and_pitches(key, run, gain, peak):
    station = np.arange(run + 1)
    z = roads.climb(key, station, 0, gain)
    assert z[-1] == pytest.approx(gain)
    assert np.all(np.diff(z) > 0)
    grade = (z[50:] - z[:-50]) * 2
    assert peak - 1.2 < grade.max() < peak
    assert grade.min() < grade.max() - 4


def test_crater_mesh_is_one_level_fan_buried_in_the_bank(monkeypatch, tmp_path):
    dress = pytest.importorskip("dress_v2_1")
    meshes = {}
    monkeypatch.setattr(
        dress.gltf_writer.Mesh, "write", lambda self, path: meshes.update({path.stem: self})
    )
    dress.water(tmp_path, terrain.jade())
    part = meshes["Crater"].parts["Water"]
    xyz = np.asarray(part.positions) / 100
    assert len(part.indices) == 3 * (len(xyz) - 1)
    assert np.allclose(xyz[:, 2], atlas.LAKE_LEVEL)
    d = atlas.crater_distance(*(xyz[:, :2] / atlas.UNIT + 300).T)
    assert d[0] < -250
    assert np.allclose(d[1:], 7.75)
    assert np.max(np.linalg.norm(np.diff(xyz[1:], axis=0), axis=1)) < 10


def test_dune_field_excludes_terraced_coast_and_spring():
    for key in ("NE", "ME"):
        assert not terrain.dune_pocket(*atlas.edges[key][1].T, 0).any()
    assert terrain.dune_pocket(*atlas.nodes["K"][:2], 0) > 0.5
    assert terrain.dune_pocket(523, 439, 0) == 1
    assert terrain.dune_pocket(543.4, 473.9, 0) == 0
    assert 0 < terrain.dune_pocket(543.4, 470.5, 0) < 1


def test_cover_excludes_ocean_and_crater_and_counts_mixed_cells(tmp_path):
    review = pytest.importorskip("v2_1.review")
    (tmp_path / "info.json").write_text('{"layers":["Grass","Desert"]}')
    for name, values in {
        "crater_lake": [0, 255, 0, 0],
        "biome": [1, 1, 0, 1],
        "Desert": [255, 255, 51, 153],
        "Grass": [0, 0, 204, 102],
    }.items():
        np.array(values, "u1").tofile(tmp_path / f"{name}.r8")
    cover = review.land_cover(tmp_path, np.array([0, 80, 15, 25]))
    assert cover["Desert"]["dominant_pct"] == 50
    assert cover["Desert"]["weight_pct"] == pytest.approx(40)


def test_place_names_and_regions_cover_every_node_and_link(monkeypatch, tmp_path):
    assert set(atlas.NODE_NAMES) == set(atlas.nodes)
    assert all(len(name) > 2 for name in atlas.NODE_NAMES.values())
    assert atlas.NODE_NAMES["H"] == "Lakefront"
    assert atlas.NODE_NAMES["U"] == "Crown Summit"
    assert atlas.NODE_NAMES["Q"] == "Caldera Rim"
    assert set(atlas.LINK_REGIONS) == set(atlas.edges)
    expected_regions = {
        "Lakefront",
        "Turquoise Cay",
        "Dune Well",
        "Olive Steps",
        "Jade Gorge",
        "West Shelf",
        "Basalt & Steam",
        "The Crown",
    }
    assert set(atlas.LINK_REGIONS.values()) == expected_regions

    # All coast crosses six distinct coastal regions, with no generic Inner Sound catch-all.
    coast = roads.ride_info("All coast", [[0, 0, 0], [100, 0, 0], [100, 100, 0], [0, 100, 0]])
    names = [name for name, _ in coast["stretches"]]
    assert "Inner Sound" not in names
    assert names == [
        "Lakefront",
        "West Shelf",
        "Basalt & Steam",
        "Olive Steps",
        "Dune Well",
        "Turquoise Cay",
        "Lakefront",
    ]
    assert sum(dist for _, dist in coast["stretches"]) == pytest.approx(400.0, abs=0.1)

    # Single-link summit climbs belong to their real region.
    assert [n for n, _ in roads.region_stretches("MU", 11700)] == ["The Crown"]
    assert [n for n, _ in roads.region_stretches("NQ", 3200)] == ["Basalt & Steam"]

    # Exported road-graph nodes carry real place names, not bare letter IDs.
    h, _, _, lake, *_ = atlas.field()
    net, lines = roads.fit(h, lake)
    monkeypatch.setattr(roads.road_mesh.gltf_writer.Mesh, "write", lambda self, path: None)
    spec = roads.write(net, lines, tmp_path, [])
    node_names = {n["id"]: n["name"] for n in spec["network"]["nodes"]}
    assert node_names == atlas.NODE_NAMES
