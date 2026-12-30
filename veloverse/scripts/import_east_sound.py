"""EastSound asset only. See bridges/README.md for two-pass editor import."""

import sys
from pathlib import Path

here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
sys.path.insert(0, str(here))
from bridge_asset import Bridge  # noqa: E402

kit = Bridge(
    "EastSound",
    ("Ashlar", "Freestone", "Macadam", "Iron", "Brass", "Lantern", "Tide"),
    ("Ashlar", "Freestone", "Macadam", "Tide"),
    (60000, 40000, 18000),
    ((132, 132.1), (10.19, 10.21), (32.74, 32.76)),
    {0: [1984.26, -3554.11, 19.53], 66: [2036.81, -3514.18, 19.95], 132: [2089.36, -3474.25, 19.6]},
)
preflight = kit.preflight

if __name__ == "__main__":
    kit.run("OC_EAST_SOUND")
