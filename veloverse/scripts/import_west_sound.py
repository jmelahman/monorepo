"""WestSound asset only. See bridges/README.md for two-pass editor import."""

import sys
from pathlib import Path

here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
sys.path.insert(0, str(here))
from bridge_asset import Bridge  # noqa: E402

kit = Bridge(
    "WestSound",
    ("Vermilion", "Marine", "Ivory", "Concrete", "Macadam", "Brass", "Lantern", "Beacon"),
    ("Vermilion", "Marine", "Ivory", "Concrete", "Macadam"),
    (270000, 210000, 120000),
    ((1302, 1302.5), (22.99, 23.01), (115.02, 115.04)),
    {
        0: [-3470.84, 816.01, 10.54],
        321: [-3558.76, 507.28, 15.53],
        651: [-3649.15, 189.9, 19.22],
        981: [-3739.53, -127.48, 15.23],
        1302: [-3827.46, -436.2, 8.84],
    },
)
preflight = kit.preflight

if __name__ == "__main__":
    kit.run("OC_WEST_SOUND")
