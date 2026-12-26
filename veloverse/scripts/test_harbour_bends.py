"""make_chain's harbour bends: gentle, and clear of the junctions at both ends."""

import pytest

np = pytest.importorskip("numpy")
mc = pytest.importorskip("make_chain")


def length(xy):
    return np.hypot(*np.diff(xy, axis=0).T).sum()


@pytest.mark.parametrize("edge", sorted(mc.HARBOUR_BENDS))
def test_bend_is_gentle_and_leaves_both_ends(edge):
    bends = mc.HARBOUR_BENDS[edge]
    end = max(b for _, b, _ in bends) + 180.0  # every harbour edge runs at least this far
    xy = np.column_stack([np.arange(0.0, end + 1, mc.STEP), np.zeros(int(end // mc.STEP) + 1)])
    xy[-1, 0] = end
    out = mc.bend(xy, bends)
    assert np.array_equal(out[0], xy[0]) and np.array_equal(out[-1], xy[-1])
    clear = (out[:, 0] < 200.0) | (out[:, 0] > end - 150.0)
    assert np.abs(out[clear, 1]).max() < 0.01
    assert 20.0 < np.abs(out[:, 1]).max() < 40.0
    assert length(out) / length(xy) - 1 < 0.01
    assert mc.radii(out).min() > 350.0
