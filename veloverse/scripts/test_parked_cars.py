"""Engine-free unit tests for parked HarbourCars placement in make_features.py."""

import importlib
import math

import pytest

np = pytest.importorskip("numpy")


def _mf():
    for dep in ("scipy", "PIL", "shapely"):
        pytest.importorskip(dep)
    return importlib.import_module("make_features")


def test_harbour_cars_fleet_and_weights():
    mf = _mf()
    names = [c[0] for c in mf.HARBOUR_CARS]
    assert names == ["Saloon", "Hatch", "Estate", "Taxi", "Van"]
    weights = {c[0]: c[1] for c in mf.HARBOUR_CARS}
    # Common cars outweigh rarer Taxi and Van.
    assert weights["Saloon"] == weights["Hatch"] == weights["Estate"] == 3.0
    assert weights["Taxi"] == weights["Van"] == 1.0
    # Four unique wheel meshes (Taxi shares SaloonWheel).
    wheels = {c[2] for c in mf.HARBOUR_CARS}
    assert wheels == {"SaloonWheel", "HatchWheel", "EstateWheel", "VanWheel"}
    taxi = next(c for c in mf.HARBOUR_CARS if c[0] == "Taxi")
    assert taxi[2] == "SaloonWheel"


def test_parked_car_parts_hub_rotation_and_opposite_wheel_yaw():
    mf = _mf()
    estate = next(c for c in mf.HARBOUR_CARS if c[0] == "Estate")
    # car_yaw = 90 deg rotates local -Y (nose) onto world +X, and local +X (right) onto world +Y.
    parts = mf.parked_car_parts(estate, 100.0, 200.0, 15.0, 90.0)
    assert len(parts) == 5
    body = parts[0]
    assert body == (f"{mf.HARBOUR_CAR_FOLDER}/Estate", 100.0, 200.0, 15.0, 90.0)

    wheels = parts[1:]
    assert all(w[0] == f"{mf.HARBOUR_CAR_FOLDER}/EstateWheel" for w in wheels)
    # Every wheel hub sits at road z + tyre radius (34.3 cm -> tyre bottom touches z=15.0).
    assert all(math.isclose(w[3], 15.343, abs_tol=1e-6) for w in wheels)

    # Left wheels (-Y in world at yaw=90) must be yawed +180 deg (270 deg) to face outwards.
    left = [w for w in wheels if w[2] < 200.0]
    right = [w for w in wheels if w[2] > 200.0]
    assert len(left) == 2 and len(right) == 2
    assert all(math.isclose(w[4], 270.0, abs_tol=1e-6) for w in left)
    assert all(math.isclose(w[4], 90.0, abs_tol=1e-6) for w in right)
    assert all(math.isclose(abs(w[2] - 200.0), 0.792, abs_tol=1e-6) for w in wheels)

    # Front axle (+1.380 m along +X) vs Estate rear axle (-1.468 m along -X).
    xs = sorted(round(w[1] - 100.0, 4) for w in wheels)
    assert xs == [-1.468, -1.468, 1.38, 1.38]


def test_parked_car_parts_hatch_dimensions_and_arbitrary_yaw():
    mf = _mf()
    hatch = next(c for c in mf.HARBOUR_CARS if c[0] == "Hatch")
    parts = mf.parked_car_parts(hatch, 10.0, -20.0, 5.0, 37.5)
    body_x, body_y, body_z = parts[0][1:4]
    expected_dist = math.hypot(0.7524, 1.150)
    for mesh_path, wx, wy, wz, wyaw in parts[1:]:
        assert mesh_path.endswith("/HatchWheel")
        assert math.isclose(math.hypot(wx - body_x, wy - body_y), expected_dist, abs_tol=1e-6)
        assert math.isclose(wz - body_z, 0.31556, abs_tol=1e-6)
        assert wyaw in (37.5, 217.5)
