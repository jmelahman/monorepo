"""Generate one family or all wildlife in a fresh Blender process."""

import sys
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).parents[2]))
    from veloverse.wildlife.birds import Bird
    from veloverse.wildlife.cow_groom import Calf, CoatedCow
    from veloverse.wildlife.deer import Deer
    from veloverse.wildlife.fauna import Sheep, args

    families = {
        "cattle": {"Cow": CoatedCow, "Calf": Calf},
        "sheep": {
            age + face: (lambda a=age, f=face: Sheep(a == "Lamb", f == "Peat"))
            for age in ("Ewe", "Lamb")
            for face in ("Chalk", "Peat")
        },
        "deer": {"Stag": lambda: Deer(True), "Hind": lambda: Deer(False)},
        "birds": {"Gull": lambda: Bird(False), "Crow": lambda: Bird(True)},
    }
    target = next((a for a in args[1:] if not a.startswith("--")), None)
    built = False
    for family, animals in families.items():
        for name, make in animals.items():
            if target not in (None, family, name):
                continue
            bpy.ops.object.select_all(action="SELECT")
            bpy.ops.object.delete()
            bpy.ops.outliner.orphans_purge(do_recursive=True)
            animal = make()
            assert animal.name == name
            animal.export()
            built = True
    if not built:
        raise ValueError(f"Unknown animal or family {target}")
