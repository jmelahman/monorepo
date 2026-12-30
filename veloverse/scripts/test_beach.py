"""The beach is a finish over an intact two-lane road, not a new route."""

import itertools
import json
import math
import os
from pathlib import Path

import beach
import pytest

SRC = Path(os.environ.get("OC_SRC", "/workspace/ue/world_gen/ride_hub"))


def test_banks_stay_outside_both_lanes():
    line = [[950, y, 3] for y in range(beach.START, beach.END + 1)]
    mesh, tufts = beach.banks(line, 1.75)
    bank = mesh.parts["Sand"]
    assert min(abs(x - 95000) for x, _, _ in bank.positions) >= 175
    assert tufts and min(abs(p[0] - 95000) for p, *_ in tufts) > 240
    assert all(beach.START + beach.FADE < p[1] / 100 < beach.END - beach.FADE for p, *_ in tufts)
    assert all(z < 290 for _, y, z in bank.positions if y in (beach.START * 100, beach.END * 100))
    assert beach.banks(line, 1.75)[1] == tufts


@pytest.mark.skipif(not (SRC / "routes.json").exists(), reason="needs generated hub")
def test_only_the_big_sur_approach_crosses_the_sand():
    routes = json.loads((SRC / "routes.json").read_text())
    network = routes["network"]
    line = beach.strand(network)
    assert all(a[1] < b[1] for a, b in itertools.pairwise(line))
    for road in network["roads"] + network["turns"]:
        if (road.get("a"), road.get("b")) != ("URB_W", "BIGSUR"):
            assert not any(
                820 <= x <= 1000 and beach.START <= y <= beach.END for x, y, _ in road["xyz"]
            )
    for key in ("tour", "mainland_classic"):
        assert min(math.dist(line[len(line) // 2], p) for p in routes["routes"][key]) < 1
