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
    assert body == (f"{mf.HARBOUR_CAR_FOLDER}/Estate", 100.0, 200.0, 15.0, 90.0, 0.0, 0.0)

    wheels = parts[1:]
    assert all(w[0] == f"{mf.HARBOUR_CAR_FOLDER}/EstateWheel" for w in wheels)
    # Every wheel hub sits at road z + tyre radius (34.3 cm -> tyre bottom touches z=15.0).
    assert all(math.isclose(w[3], 15.343, abs_tol=1e-6) for w in wheels)
    assert all(w[5] == 0.0 and w[6] == 0.0 for w in wheels)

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
    for mesh_path, wx, wy, wz, wyaw, wpitch, wroll in parts[1:]:
        assert mesh_path.endswith("/HatchWheel")
        assert math.isclose(math.hypot(wx - body_x, wy - body_y), expected_dist, abs_tol=1e-6)
        assert math.isclose(wz - body_z, 0.31556, abs_tol=1e-6)
        assert wyaw in (37.5, 217.5)
        assert wpitch == 0.0 and wroll == 0.0


def test_parked_car_sloped_avenue_pitch_and_axle_contact():
    """On a sloped harbour avenue, body and all four wheels tilt with grade so every tyre
    touches the sloped slab plane (both forward and reversed, including asymmetric Estate)."""
    mf = _mf()
    rock_seat = importlib.import_module("rock_seat")
    estate = next(c for c in mf.HARBOUR_CARS if c[0] == "Estate")
    radius = estate[6]

    for heading_deg, grade, reversed_dir in (
        (0.0, 0.08, False),  # +8% uphill along +X
        (0.0, 0.08, True),  # reversed on +8% grade (nose pointing downhill)
        (-84.4, -0.10, False),  # -10% downhill on harbour city grid angle
        (37.5, 0.12, True),  # 12% grade, arbitrary heading, reversed
    ):
        rad = math.radians(heading_deg)
        along = np.array([math.cos(rad), math.sin(rad)])
        out_dir = np.array([-along[1], along[0]])
        cp = np.array([1750.0, 2150.0])
        base_z = 20.0

        def road_z(pt, cp=cp, along=along, grade=grade, base_z=base_z):
            return base_z + grade * float(np.dot(np.asarray(pt, float) - cp, along))

        body_z, car_yaw, slope_deg = mf.parked_car_pose(
            estate, cp, along, out_dir, road_z, heading_deg, reversed_dir=reversed_dir
        )
        expected_slope = math.degrees(math.atan(-grade if reversed_dir else grade))
        assert math.isclose(slope_deg, expected_slope, abs_tol=1e-6)
        assert math.isclose(body_z, base_z, abs_tol=1e-6)

        parts = mf.parked_car_parts(estate, cp[0], cp[1], body_z, car_yaw, slope_deg)
        body = parts[0]
        b_rot = rock_seat.axes(body[4], body[5], body[6])
        # Car transverse axis (+X) stays perfectly horizontal across the flat slab.
        assert math.isclose(float(b_rot[0, 2]), 0.0, abs_tol=1e-6)
        # Car nose (-Y) tilts with the road slope in the direction the car faces.
        car_fwd = -along if reversed_dir else along
        nose_world = -b_rot[1]
        assert math.isclose(
            float(nose_world[2]), math.sin(math.radians(expected_slope)), abs_tol=1e-6
        )
        assert float(np.dot(nose_world[:2], car_fwd)) > 0.9

        # Every wheel's bottom contact patch lies on the sloped road plane with < 1 um error,
        # and every wheel's axle (+X) stays horizontal and points outward from the body.
        for _mesh, wx, wy, wz, wyaw, wpitch, wroll in parts[1:]:
            w_rot = rock_seat.axes(wyaw, wpitch, wroll)
            assert math.isclose(float(w_rot[0, 2]), 0.0, abs_tol=1e-6)
            assert np.allclose(w_rot[2], b_rot[2], atol=1e-6)
            contact = np.array([wx, wy, wz]) + np.array([0.0, 0.0, -radius]) @ w_rot
            assert math.isclose(float(contact[2]), road_z(contact[:2]), abs_tol=1e-6)

    # Extreme kerb discontinuity spike is safely clamped to +-PARKED_CAR_MAX_PITCH_DEG.
    along = np.array([1.0, 0.0])
    out_dir = np.array([0.0, 1.0])
    cp = np.array([0.0, 0.0])

    def cliff_z(pt):
        return 25.0 if pt[0] > 0.0 else 10.0

    _, _, clamped_slope = mf.parked_car_pose(estate, cp, along, out_dir, cliff_z, 0.0, False)
    assert math.isclose(clamped_slope, mf.PARKED_CAR_MAX_PITCH_DEG, abs_tol=1e-6)
