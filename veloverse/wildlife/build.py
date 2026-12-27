"""Generate one family or all wildlife in a fresh Blender process."""

import sys
from collections.abc import Callable
from pathlib import Path

import bpy  # ty: ignore[unresolved-import]

if __name__ == "__main__":
    sys.path.insert(0, str(Path(__file__).parents[2]))
    from veloverse.wildlife.cow_groom import CoatedCow
    from veloverse.wildlife.fauna import Animal, args
    from veloverse.wildlife.sheep import Sheep

    families: dict[str, dict[str, Callable[[], Animal]]] = {
        "cattle": {"Cow": CoatedCow},
        "sheep": {
            age + face: (lambda a=age, f=face: Sheep(a == "Lamb", f == "Peat"))
            for age in ("Ewe", "Lamb")
            for face in ("Chalk", "Peat")
        },
    }
    targets = {a for a in args[1:] if not a.startswith("--")}
    # The white-faced study is not approved for the batch export.
    if "--cheviot-review" in args:
        if targets != {"EweChalk"}:
            raise ValueError("Use EweChalk --cheviot-review in a separate output directory")
        from veloverse.wildlife.cheviot import Cheviot

        families["sheep"]["EweChalk"] = Cheviot
    unknown = targets - set(families) - {name for animals in families.values() for name in animals}
    if unknown:
        raise ValueError(f"Not in the production set: {unknown}")
    for family, animals in families.items():
        for name, make in animals.items():
            if targets and not targets.intersection((family, name)):
                continue
            bpy.ops.object.select_all(action="SELECT")
            bpy.ops.object.delete()
            bpy.ops.outliner.orphans_purge(do_recursive=True)
            animal = make()
            assert animal.name == name
            animal.export()
