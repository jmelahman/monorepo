"""StoneRiver asset only. See bridges/README.md for two-pass editor import."""

import sys
from pathlib import Path

here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
sys.path.insert(0, str(here))
from bridge_asset import Bridge  # noqa: E402

kit = Bridge(
    "StoneRiver",
    ("Ashlar", "Freestone", "Macadam", "Tide", "Iron", "Brass", "Lantern"),
    ("Ashlar", "Freestone", "Macadam", "Tide"),
    (6100, 2300, 1300),
    ((25.99, 26.01), (10.19, 10.21), (11.03, 11.05)),
    {i: [i - 10, 0, 5] for i in range(21)},
)
preflight = kit.preflight

if __name__ == "__main__":
    kit.run("OC_STONE_RIVER")
