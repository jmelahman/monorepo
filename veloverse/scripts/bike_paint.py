"""Each bike folder's frame and decal colour, read from bike/build_bike.py's COLORWAYS.

build_bike.py needs Blender's modules, so its literal is parsed rather than imported.
"""

import ast
import os

LIVE = "/Game/Rider/Bike"  # the starter bike, road midnight
VARIANTS = "/Game/Rider/Bikes"
BUILD_BIKE = os.path.join(
    os.path.dirname(os.path.realpath(__file__)), os.pardir, "bike", "build_bike.py"
)


def colorways():
    with open(BUILD_BIKE, encoding="utf-8") as source:
        tree = ast.parse(source.read())
    for node in tree.body:
        if isinstance(node, ast.Assign) and any(
            isinstance(t, ast.Name) and t.id == "COLORWAYS" for t in node.targets
        ):
            return ast.literal_eval(node.value)
    raise RuntimeError(f"no COLORWAYS in {BUILD_BIKE}")


def paint_of(folder):
    """(frame, decal), linear: /Game/Rider/Bikes/Road_Coral is shape road, name coral."""
    table = colorways()
    if folder == LIVE:
        return table["road"]["midnight"]
    parent, _, leaf = folder.rpartition("/")
    shape, _, name = leaf.lower().partition("_")
    pair = table.get(shape, {}).get(name)
    if parent != VARIANTS or pair is None or (shape, name) == ("road", "midnight"):
        raise RuntimeError(f"unknown bike variant folder: {folder}")
    return pair
