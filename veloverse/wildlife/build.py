"""Generate one family or all wildlife in a fresh Blender process."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).parents[2]))
    from veloverse.wildlife.birds import Bird
    from veloverse.wildlife.cow_groom import CoatedCow
    from veloverse.wildlife.deer import Deer
    from veloverse.wildlife.fauna import Sheep, args

    families = {
        "sheep": lambda: [Sheep(lamb, d) for lamb in (False, True) for d in (False, True)],
        "birds": lambda: [Bird(False), Bird(True)],
        "cattle": lambda: [CoatedCow()],
        "deer": lambda: [Deer(True), Deer(False)],
    }
    target = next((a for a in args[1:] if not a.startswith("--")), None)
    built = False
    for family, make in families.items():
        if target in families and family != target:
            continue
        bpy.ops.object.select_all(action="SELECT")
        bpy.ops.object.delete()
        for animal in make():
            if target in (None, family, animal.name):
                animal.export()
                built = True
    if not built:
        raise ValueError(f"Unknown animal or family {target}")
