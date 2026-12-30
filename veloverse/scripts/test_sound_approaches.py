"""Test the replacement bank meshes themselves (road_cover sees the pre-import road strips)."""

import json
import os
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")

import cache_dir  # noqa: E402
import sound_approaches as banks  # noqa: E402
from road_cover import covered, triangles  # noqa: E402

SRC = Path(os.environ.get("OC_SRC", Path(cache_dir.ue_dir()) / "world_gen/ride_hub"))


@pytest.mark.skipif(not (SRC / "routes.json").exists(), reason="needs Ride Hub")
def test_banks_end_at_kit_and_graph_stays_on_deck(tmp_path):
    banks.build(SRC, tmp_path)
    routes = json.loads((SRC / "routes.json").read_text())
    tour = np.asarray(routes["island"])
    roads = {r["id"]: np.asarray(r["xyz"]) for r in routes["network"]["roads"]}
    for site, road, step, a, b, paths in (
        (banks.EAST, 24, -1, 53886, 54018, ["road_bridge_EastBanks"] * 2),
        (banks.WEST, 42, 1, 26493, 27795, [s + "_Sound" for s in banks.BANKS]),
    ):
        # The network runs opposite the tour on road 24, along it on road 42.
        xyz = roads[road]
        i = np.argmin(np.linalg.norm(xyz - tour[a], axis=1))
        segment = xyz[i + step * np.arange(b - a + 1)]
        assert np.linalg.norm(segment - tour[a : b + 1], axis=1).max() < 0.30
        for sign, station, path in zip((-1, 1), (a, b), paths, strict=True):
            tris = triangles(tmp_path / (path + ".gltf"))
            x = sign * (b - a) / 2
            # At each seam all three wheel lines must hit the approach outside
            # the kit, and none may hit an old asphalt triangle underneath it.
            for delta in (0.01, 0.5, 1, 2, 4):
                points = np.array(
                    [
                        banks.plan(site, x + sign * d, y, 0)[:2]
                        for d in (delta, -delta)
                        for y in (-1.55, 0, 1.55)
                    ]
                )
                assert covered(points, tris).tolist() == [True] * 3 + [False] * 3
            assert np.linalg.norm(tour[station, :2] - banks.plan(site, x, 0, 0)[:2]) < 0.02
