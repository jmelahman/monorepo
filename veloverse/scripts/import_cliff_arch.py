"""CliffArch asset only. See bridges/README.md for two-pass editor import."""

import sys
from pathlib import Path

here = Path(globals().get("__file__") or "/workspace/ue/scripts/x.py").parent
sys.path.insert(0, str(here))
from bridge_asset import Bridge  # noqa: E402

kit = Bridge(
    "CliffArch",
    ("Concrete", "Zinc", "Macadam", "Iron", "Lantern"),
    ("Concrete", "Zinc", "Macadam"),
    (28000, 13000, 5000),
    ((95.99, 96.01), (7.39, 7.41), (29.37, 29.38)),
    {i: [i - 48, 0, 22] for i in range(97)},
)
preflight = kit.preflight

if __name__ == "__main__":
    kit.run("OC_CLIFF_ARCH")
