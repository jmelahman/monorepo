"""road_touch: the tyres touch the road that is drawn."""

import importlib
import json

import pytest

np = pytest.importorskip("numpy")
import road_touch as rt  # noqa: E402


def strip(height, step):
    """A 6 m wide road along x, 0-60 m, as triangles with `height(x)` every `step` m."""
    x = np.arange(0, 60 + step, step, float)
    z = height(x)
    out = []
    for a, b, c, d in zip(x, x[1:], z, z[1:], strict=False):
        p, q, r, s = (a, -3, c), (b, -3, d), (b, 3, d), (a, 3, c)
        out += [(p, q, r), (p, r, s)]
    return np.array(out, float)


def hill(x):
    return 0.2 * np.sin(np.asarray(x) / 60 * np.pi * 3)


LINE = np.array([[x, 0.0, float(hill(x))] for x in range(2, 58)])


def test_the_same_road_touches():
    road = rt.Roof(strip(hill, 1))
    gaps = rt.ride_gaps(LINE, road, road)
    assert not np.isnan(gaps).any() and np.abs(gaps).max() < 1e-6
    assert rt.worst(gaps) == []


def test_a_coarse_copy_lifts_and_sinks_the_bike():
    gaps = rt.ride_gaps(LINE, rt.Roof(strip(hill, 1)), rt.Roof(strip(hill, 20)))
    assert gaps.max() > 10 and gaps.min() < -10
    assert abs(rt.worst(gaps)[0][3]) == pytest.approx(np.abs(gaps).max())


def test_a_road_on_another_level_is_not_under_the_wheels():
    road, bridge = strip(hill, 1), strip(lambda x: hill(x) + 6, 1)
    both = rt.Roof(np.concatenate([road, bridge]))
    assert np.abs(rt.ride_gaps(LINE, rt.Roof(road), both)).max() < 1e-6


def test_no_road_in_the_dump_is_said(tmp_path, monkeypatch):
    (tmp_path / "routes.json").write_text(json.dumps({"routes": {"tour": LINE.tolist()}}))
    (tmp_path / "index.json").write_text(json.dumps({"meshes": {}}))
    monkeypatch.setattr(importlib.import_module("road_touch"), "drawn", lambda src: {})
    with pytest.raises(SystemExit, match="no road pieces"):
        rt.main([str(tmp_path), str(tmp_path)])
