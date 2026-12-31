"""RiverTruss asset only. See bridges/README.md for two-pass editor import."""

import sys
from pathlib import Path

here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
sys.path.insert(0, str(here))
from bridge_asset import Bridge  # noqa: E402

kit = Bridge(
    "RiverTruss",
    ("Cedar", "Ashlar", "Macadam", "Iron", "Brass", "Lantern"),
    ("Cedar", "Ashlar", "Macadam"),
    (34000, 9500, 4500),
    ((19.99, 20.01), (6.95, 6.97), (14.21, 14.22)),
    {i: [i - 10, 0, 5] for i in range(21)},
)
preflight = kit.preflight

if __name__ == "__main__":
    kit.run("OC_RIVER_TRUSS")
