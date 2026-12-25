"""scripts/still_stats.py on a picture with a black half and a white half."""

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("PIL")

import still_stats  # noqa: E402
from PIL import Image  # noqa: E402


def test_crushed_clipped_and_mean_for_the_whole_and_a_crop(tmp_path, capsys):
    pixels = np.zeros((10, 20, 3), dtype=np.uint8)
    pixels[:, 10:] = 255
    Image.fromarray(pixels).save(tmp_path / "half.png")

    assert still_stats.main([str(tmp_path), "--crop", "right=0.5,0,1,1"]) == 0
    whole, right = [line.split()[:4] for line in capsys.readouterr().out.splitlines()[1:]]
    assert whole == ["50.00", "50.00", "127.5", "whole"]
    assert right == ["0.00", "100.00", "255.0", "right"]

    with pytest.raises(SystemExit):
        still_stats.main([str(tmp_path), "--crop", "bad=1,0,0.5,1"])
