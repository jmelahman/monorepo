"""Generate one family or all wildlife in a fresh Blender process."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).parents[2]))
    from veloverse.wildlife.birds import Bird
    from veloverse.wildlife.cattle import Cattle
    from veloverse.wildlife.deer import Deer
    from veloverse.wildlife.fauna import Sheep, args, render

    families = {
        "sheep": lambda: [Sheep(lamb, d) for lamb in (False, True) for d in (False, True)],
        "birds": lambda: [Bird(False), Bird(True)],
        "cattle": lambda: [Cattle(False), Cattle(True)],
        "deer": lambda: [Deer(True), Deer(False)],
    }
    if args[1:] and args[1] not in (*families, "--stills"):
        raise ValueError(f"Unknown family {args[1]}")
    for family, make in families.items():
        if args[1:] and args[1] not in (family, "--stills"):
            continue
        bpy.ops.object.select_all(action="SELECT")
        bpy.ops.object.delete()
        for animal in make():
            animal.export()
        if "--stills" in args:
            render(family)
