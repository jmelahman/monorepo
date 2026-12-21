"""Small offline regressions for the hub's road-adjacent dressing."""

import importlib.util
from pathlib import Path

import pytest

# The generators have a separate uv environment; the monorepo's default pytest does not.
np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")
features = importlib.import_module("make_features")


def test_boulder_seats_on_low_triangle_not_bilinear_height():
    g = features.Ground.__new__(features.Ground)
    g.n, g.spacing = 2, 10
    g.h = np.array([[0, 4], [4, 0]], dtype=np.float32)
    assert g.z(0, 0) == 2
    assert g.surface(0, 0) == 0
    assert features.seated_boulder_z(g, 0, 0, 0.2, 1, 0, 0, 0) == pytest.approx(-0.06)
    assert features.seated_boulder_z(g, 0, 0, 1, 1, 0, 0, 0) is None


def test_boulder_checks_corners_after_rotation_and_tilt():
    g = features.Ground.__new__(features.Ground)
    g.n, g.spacing = 2, 10
    g.h = np.array([[-1, 1], [-1, 1]], dtype=np.float32)
    # A 90-degree yaw and positive pitch raise the uphill local X corners in Z;
    # local Y now spans the slope. Neither corner miss is visible at the pivot.
    seated = features.seated_boulder_z(g, 0, 0, -0.1, 1, 90, 10, 0)
    assert seated == pytest.approx(-0.2 - np.sin(np.radians(10)) - 0.06)


def test_stay_sweep_checks_between_stations_and_relative_to_grade():
    road = np.array([(0, 0, 0), (200, 0, 40), (400, 0, 80)])
    rider = (100, 0, 180)
    # This crossing is between the 2 m views and only 15 cm above the graded road.
    assert features.stay_clearance(road, (280, -300, 75), (320, 300, 75), rider) == -105
    assert features.stay_clearance(road, (280, 230, 75), (320, 300, 75), rider) == 125
    assert np.isinf(features.stay_clearance(road, (280, -300, 300), (320, 300, 300), rider))


def test_greenwood_fine_alpha_does_not_unfold_plants_at_oblique_edge(tmp_path, monkeypatch):
    pytest.importorskip("shapely")
    (tmp_path / "world.json").write_text('{"extent_m": 28448}')
    monkeypatch.setenv("OC_PLAN", str(tmp_path))
    spec = importlib.util.spec_from_file_location(
        "world_for_clearance_test", Path(__file__).with_name("make_world_level.py")
    )
    world = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(world)

    # Four coarse vertices around a 45 degree asphalt verge, one negative and
    # three positive offsets. The RG vector interpolates to 1.95 m from centre;
    # the old unsigned alpha interpolates to a larger value and unfolds the blade.
    spacing = 3.5
    corners = np.array([[0, 0], [spacing, 0], [0, spacing], [spacing, spacing]])
    signed = corners.sum(axis=1) / np.sqrt(2) - 1.2
    f = (1.95 + 1.2) / (spacing * np.sqrt(2))
    weights = np.array([(1 - f) ** 2, f * (1 - f), f * (1 - f), f**2])
    distances = np.abs(signed)
    scale = np.ones(4)  # asphalt; only stretched dirt paths are wider
    legacy = world.fine_distance_alpha(distances, False, spacing, scale)
    forest = world.fine_distance_alpha(distances, True, spacing, scale)
    assert weights @ signed == pytest.approx(1.95)
    assert weights @ legacy > 1.99
    assert weights @ forest < 1.95


def test_city_kits_missing_source_fails_before_silent_drop(tmp_path):
    # city() skips a building when its kit did not copy; a missing source folder once left
    # every avenue block without buildings. make_features must fail on the missing source.
    name, (folder, *_rest) = next(iter(features.CITY_KITS.items()))
    assert len(features._missing_city_kits(tmp_path)) == len(features.CITY_KITS)
    assert any(name in path for path in features._missing_city_kits(tmp_path))
    for kit, (kit_folder, *_rest) in features.CITY_KITS.items():
        path = tmp_path / kit_folder / f"feat_{kit}.gltf"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("{}")
    assert features._missing_city_kits(tmp_path) == []
    features._require_city_kits(tmp_path)
    (tmp_path / folder / f"feat_{name}.gltf").unlink()
    assert features._missing_city_kits(tmp_path) == [f"{folder}/feat_{name}.gltf"]
    with pytest.raises(SystemExit, match=f"{folder}/feat_{name}"):
        features._require_city_kits(tmp_path)
