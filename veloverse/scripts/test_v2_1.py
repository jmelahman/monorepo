"""Small checks of the Phase 1 inputs; no build or live world required."""

import json
import shlex
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
shapely = pytest.importorskip("shapely")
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
    road = dict(key="CR", xyz=line.tolist(), cross_slope=[0.0] * len(line))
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


def test_road_ends_meet_their_junction_pads(monkeypatch, tmp_path):
    h, _, _, lake, *_ = atlas.field()
    net, lines = roads.fit(h, lake)
    drawn = {}
    monkeypatch.setattr(
        roads.road_mesh.gltf_writer.Mesh,
        "write",
        lambda mesh, path: drawn.__setitem__(path.stem, np.array(mesh.part("Road").positions)),
    )
    roads.write(net, lines, tmp_path, {})
    assert {f"road_pad_{n}" for n in net.pads} == set(
        json.loads((tmp_path / "pads.json").read_text())
    )
    checked = 0
    for key, e in zip(lines, net.edges.values(), strict=True):
        pieces = [drawn[f"road_{key}_{i}"] for i in range(len(drawn)) if f"road_{key}_{i}" in drawn]
        for node, row in ((e.a, pieces[0][:4]), (e.b, pieces[-1][-4:])):
            if node not in net.pads:
                continue
            pad = drawn[f"road_pad_{node}"]
            middle = shapely.Point(row[1:3, :2].mean(axis=0) / 100)
            assert net.pads[node].contains(middle), (key, node)  # laps under it: no crack
            for corner in row[1:3]:  # the tarmac's two edges; the outer two are the skirt
                near = pad[np.linalg.norm(pad[:, :2] - corner[:2], axis=1) < 5]
                assert len(near), (key, node)  # no gap in plan
                assert abs(near[:, 2] - corner[2]).min() < 0.5, (key, node)  # cm: no lip
                checked += 1
    assert checked > 60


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
    assert terrain.dune_pocket(*atlas.nodes["K"][:2], 0) == 0
    assert terrain.dune_pocket(523, 439, 0) == 1
    assert terrain.dune_pocket(*atlas.nodes["D"][:2], 0) == 0
    assert terrain.oasis(*atlas.nodes["D"][:2]) == 1
    assert terrain.oasis(543.4, 473.9) == 0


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


def test_cliffarch_footings_seated_and_no_road_cell_lowered():
    h0, coast0, dr0, lake0, rough0, _, _ = atlas.field()
    _, lines = roads.fit(h0, lake0)
    river = terrain.jade()
    coast = terrain.full(coast0)
    sites, _ = terrain.placements(lines, coast, river)
    graded = terrain.grade(h0, coast0, rough0, dr0, lines, sites["bridges"])
    carved = terrain.carve(graded.copy(), river, sites["bridges"])

    # No non-bridge WA road sample lowered by the CliffArch gorge carve (only deck interiors
    # cross water). JC's bank incising at the RiverTruss abutment is reported separately.
    ca = next(b for b in sites["bridges"] if b["asset"] == "CliffArch")
    lo, hi = ca["indices"]
    wa = lines["WA"]
    keep = np.ones(len(wa), bool)
    keep[lo + 1 : hi] = False
    delta = terrain.sample(carved, wa[keep, :2]) - terrain.sample(graded, wa[keep, :2])
    assert np.all(delta >= -0.001), f"WA lowered by {delta.min():.3f} m"

    # Both piers, both arch rib ends (|x|=43.2, z=-19.45), and outermost columns (|x|=42,
    # z=-17.66) bear solidly in rock with zero floating samples; center span clears water.
    a_end, b_end = wa[lo], wa[hi]
    axis = (b_end - a_end) / np.linalg.norm(b_end - a_end)
    pivot = (a_end + b_end) / 2
    yaw = np.arctan2(axis[1], axis[0])
    pitch = np.arcsin(axis[2])
    c, s = np.cos(yaw), np.sin(yaw)
    cp, sp = np.cos(pitch), np.sin(pitch)

    def bridge_xy_z(lx, ly, lz):
        fx = lx * cp - lz * sp
        fz = lx * sp + lz * cp
        return (
            np.array([[pivot[0] + fx * c - ly * s, pivot[1] + fx * s + ly * c]]),
            pivot[2] - 0.02 + fz,
        )

    for label, xs, ys, lz in (
        ("neg pier", np.linspace(-48.0, -43.2, 5), np.linspace(-3.7, 3.7, 5), -28.0),
        ("pos pier", np.linspace(43.2, 48.0, 5), np.linspace(-3.7, 3.7, 5), -28.0),
        ("neg rib end", [-43.2], [-2.4, 2.4], -19.45),
        ("pos rib end", [43.2], [-2.4, 2.4], -19.45),
        ("neg outer col", [-42.0], [-2.4, 2.4], -17.66),
        ("pos outer col", [42.0], [-2.4, 2.4], -17.66),
    ):
        for lx in xs:
            for ly in ys:
                xy, fz = bridge_xy_z(lx, ly, lz)
                gz = float(terrain.sample(carved, xy)[0])
                assert fz <= gz, (
                    f"CliffArch {label} floats at ({lx:.1f},{ly:.1f}): {fz:.2f} > {gz:.2f}"
                )
    for lx in (-32.0, 0.0, 32.0):
        xy, _ = bridge_xy_z(lx, 0.0, 0.0)
        assert float(terrain.sample(carved, xy)[0]) < 0.0


def test_seaarch_cove_surf_and_legs_seated():
    from scipy import ndimage

    h0, coast0, dr0, lake0, rough0, _, _ = atlas.field()
    _, lines = roads.fit(h0, lake0)
    river = terrain.jade()
    coast = terrain.full(coast0)
    sites, _ = terrain.placements(lines, coast, river)
    sa = next(m for m in sites["landmarks"] if m["asset"] == "SeaArch")
    graded = terrain.grade(h0, coast0, rough0, dr0, lines, sites["bridges"])
    carved = terrain.carve(graded.copy(), river, sites["bridges"], arch_xyz=sa["xyz"])

    # Road heights on AB remain unchanged by the cove cut.
    ab = lines["AB"]
    ab_delta = terrain.sample(carved, ab[:, :2]) - terrain.sample(graded, ab[:, :2])
    assert np.all(np.abs(ab_delta) <= 0.001), f"AB changed: {ab_delta.min()}..{ab_delta.max()}"

    # Sea reaches within ~60 m west of AB beside the arch; deep surf (<= -6 m) within ~75 m.
    sx, sy, sz = sa["xyz"]
    assert float(terrain.sample(carved, np.array([[sx - 60.0, sy]]))[0]) < 0.0
    assert float(terrain.sample(carved, np.array([[sx - 75.0, sy]]))[0]) <= -6.0

    # Both SeaArch legs sit solidly in rock (0 floating samples).
    ayaw = np.radians(sa["yaw_deg"] - 90.0)
    c, s = np.cos(ayaw), np.sin(ayaw)
    ox, oy, oz = sx + c * (-1.95), sy + s * (-1.95), sz - 7.5
    scale = sa["scale"]
    for label, x0, x1 in (("landward neg leg", -31.0, -8.0), ("seaward pos leg", 10.0, 29.0)):
        for lx in np.linspace(x0, x1, 6):
            for ly in np.linspace(-10.0, 10.0, 5):
                wx = ox + c * lx * scale - s * ly * scale
                wy = oy + s * lx * scale + c * ly * scale
                gz = float(terrain.sample(carved, np.array([[wx, wy]]))[0])
                assert oz <= gz, f"SeaArch {label} floats at ({lx:.1f},{ly:.1f}): {oz} > {gz}"

    # Cove keeps exactly 3 land components (no stray detached islets).
    assert ndimage.label(carved > 0)[1] == 3


def test_inner_sound_landmark_copies_closed_and_within_budget():
    import json
    import os

    import import_inner_landmarks

    env = os.environ.get("OC_INNER_LANDMARKS")
    if not env:
        pytest.skip("Set OC_INNER_LANDMARKS to validate generated Inner Sound landmark copies")
    root = Path(env)
    import_inner_landmarks.preflight(root)
    budgets = (("sea_arch_is", "SeaArch_IS", 59800), ("moor_tors_is", "MoorTors_IS", 94300))
    for subdir, stem, exact_tris in budgets:
        data = json.loads((root / subdir / "stats.json").read_text())
        assert data[stem]["triangles"] == exact_tris
        if stem == "SeaArch_IS":
            assert "UVDetail" in data[stem]["uv_layers"]
        for suffix in ("", "_LOD1", "_LOD2"):
            info = data[f"{stem}{suffix}"]
            assert info["boundary_edges"] == 0
            assert info["non_manifold_edges"] == 0
            assert info["inward_polys"] == 0
            assert info["bad_tangents"] == 0
            assert info["bad_normals"] == 0
            assert info["signed_volume_m3"] > 0
