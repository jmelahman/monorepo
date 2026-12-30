"""Run once per OC_STAGE (import, then assign) in separate full editor sessions."""

import os
import runpy
from pathlib import Path

import unreal

root = Path("/workspace/ue/scratch/each-region-has-a-large-natural-landmark-as-a-3d-asset")
for name, folder in (
    ("sea_arch", "v2/final"),
    ("glacier", "ice/clean"),
    ("waterfall", "falls"),
    ("moor_tors", "tors/jointed"),
    ("basalt_headland", "basalt"),
):
    os.environ["OC_" + name.upper()] = str(root / folder)
    runpy.run_path(str(Path(__file__).with_name(f"import_{name}.py")), run_name="__main__")
    unreal.log(f"Landmark {os.environ['OC_STAGE']} complete: {name}")
