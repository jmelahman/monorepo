import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
pytest.importorskip("PIL")

import harbour_foam as hf  # noqa: E402

SPACING = 7.0


def _world():
    """A straight lakefront along y = 0 with water at y > 0, and an islet 40-60 m out."""
    n = 201
    y = (np.arange(n) - (n - 1) / 2) * SPACING
    h = np.full((n, n), -3.0)
    h[y <= 0] = 3.0
    h[np.ix_((y >= 40) & (y <= 60), np.abs(y) <= 100)] = 2.0
    run = np.column_stack([np.linspace(-200, 200, 41), np.zeros(41)])
    return h, [run]


def _at(rgb, origin, side, x, y):
    col, row = (int((v - o) / side * len(rgb)) for v, o in zip((x, y), origin, strict=True))
    return rgb[row, col].astype(float) / 255


def test_the_waterline_is_the_steps_face_and_the_channel_is_sheltered():
    h, runs = _world()
    rgb, origin, side = hf.foam_map(h, SPACING, runs, size=512)

    def metres(y):
        return _at(rgb, origin, side, 0, y)[0] * (hf.FAR_M - hf.NEAR_M) + hf.NEAR_M

    assert metres(hf.STEPS_OUT) == pytest.approx(0, abs=1.5)
    assert metres(hf.STEPS_OUT + 6) == pytest.approx(6, abs=1.5)
    channel = _at(rgb, origin, side, 0, 25)
    assert channel[1] == 1 and channel[2] < 0.1
    assert _at(rgb, origin, side, 0, 110)[2] > 0.9


def test_the_map_counts_for_nothing_far_from_the_lakefront():
    h, runs = _world()
    rgb, origin, side = hf.foam_map(h, SPACING, runs, size=512)
    assert _at(rgb, origin, side, 0, hf.FADE_M + 10)[1] == 0
    edge = np.concatenate([rgb[0, :, 1], rgb[-1, :, 1], rgb[:, 0, 1], rgb[:, -1, 1]])
    assert edge.max() == 0


def test_a_source_without_a_lakefront_gets_no_map(tmp_path):
    (tmp_path / "routes.json").write_text("{}")
    hf.write(str(tmp_path))
    assert not (tmp_path / "harbour_foam.png").exists()
