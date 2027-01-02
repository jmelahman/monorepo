"""Write InnerCityPaving.h: where Inner Sound's landscape grass must not grow through the city.

Run after make_v2_1.py and dress_v2_1.py whenever v2_1/city.py's paving changes:
  nix develop -c python3 scripts/make_city_paving.py [HEADER]   # OC_V2_OUT picks the survey
"""

import json
import os
import sys
import tempfile
from pathlib import Path

from v2_1 import city

HEADER = Path(__file__).parents[1] / "Veloverse/Source/Veloverse/Private/InnerCityPaving.h"


def text(survey):
    spec = json.loads((survey / "routes.json").read_text())
    with tempfile.TemporaryDirectory() as tmp:
        (Path(tmp) / "height.r16").symlink_to((survey / "height.r16").resolve())
        return city.paving_header(city.paved(city.write(Path(tmp), spec).paving))


if __name__ == "__main__":
    out = Path(sys.argv[1]) if len(sys.argv) > 1 else HEADER
    default = Path.home() / ".cache/veloverse/world_gen/v2_1"
    out.write_text(text(Path(os.environ.get("OC_V2_OUT", default))))
    print(out, out.read_text().count("\n\t{"), "rectangles")
