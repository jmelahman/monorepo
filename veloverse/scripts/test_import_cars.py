"""Engine-free checks for the Harbour fleet handoff."""

import hashlib
import json
import runpy
from pathlib import Path

import pytest

module = runpy.run_path(str(Path(__file__).with_name("import_cars.py")))
preflight = module["preflight"]


@pytest.fixture
def export(tmp_path):
    for plate, name in enumerate(("Saloon", "Taxi", "Hatch", "Estate", "Van")):
        folder = tmp_path / name
        folder.mkdir()
        wheel = ("Saloon" if name == "Taxi" else name) + "Wheel"
        item = dict(
            car=name,
            wheel=wheel,
            plate=plate,
            tint=[0.3, 0.4, 0.5],
            hub_m=[[x, y, 0.34] for x in (-0.8, 0.8) for y in (-1.3, 1.3)],
            assembled_triangles={},
        )
        (folder / "Registrations.png").write_bytes(
            b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR" + (512).to_bytes(4, "big") + (1024).to_bytes(4, "big")
        )
        for i, suffix in enumerate(("", "_LOD1", "_LOD2")):
            for stem in (name, wheel):
                key = stem + suffix
                (folder / (key + ".fbx")).write_bytes(
                    b"Kaydara FBX Binary  \x00\x1a\x00" + key.encode()
                )
                if stem == name:
                    item[key] = dict(
                        slots=["Trim", "Paint", "Glass", "Head", "Tail"],
                        triangles=[45000, 14000, 4400][i],
                        size_m=[2.1, 4.0, 1.55],
                    )
                else:
                    item[key] = dict(
                        slots=["Wheel"], triangles=[6000, 1000, 400][i], size_m=[0.23, 0.68, 0.68]
                    )
            item["assembled_triangles"][f"LOD{i}"] = [69000, 18000, 6000][i]
        item["sha256"] = {
            p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in folder.iterdir()
        }
        (folder / "stats.json").write_text(json.dumps(item))
    return tmp_path


def test_import_plan_at_limits(export):
    fleet = preflight(export)
    plan = list(module["meshes"](fleet))
    assert len(plan) == len({stem for _, stem in plan}) == 9
    assert [owner for owner, stem in plan if stem == "SaloonWheel"] == ["Saloon"]
    assert fleet["Taxi"]["wheel"] == "SaloonWheel"


@pytest.mark.parametrize(
    ("path", "bad", "message"),
    [
        (("Hatch", "size_m"), [2, 4.11, 1.5], "envelope"),
        (("Hatch_LOD2", "slots"), ["Paint"], "slots"),
        (("HatchWheel", "triangles"), 6001, "budget"),
        (("Hatch", "triangles"), 45001, "budget"),
        (("HatchWheel_LOD1", "triangles"), 1001, "assembled"),
        (("Hatch_LOD2", "triangles"), 4401, "assembled"),
        (("HatchWheel_LOD2", "size_m"), [0.2, 0.7, 0.7], "road"),
        (("hub_m", 1), [0.8, 1.3, 0.34], "hubs"),
        (("tint", 1), float("nan"), "Tint"),
        (("plate",), 0, "plate"),
        (("wheel",), "SaloonWheel", "wheel"),
    ],
)
def test_bad_manifest(export, path, bad, message):
    file = export / "Hatch" / "stats.json"
    item = json.loads(file.read_text())
    parent = item
    for key in path[:-1]:
        parent = parent[key]
    parent[path[-1]] = bad
    file.write_text(json.dumps(item))
    with pytest.raises(ValueError, match=message):
        preflight(export)


def test_missing_last_lod(export):
    (export / "Van" / "VanWheel_LOD2.fbx").unlink()
    with pytest.raises(FileNotFoundError, match="VanWheel_LOD2"):
        preflight(export)


@pytest.mark.parametrize("file", ["Estate_LOD1.fbx", "Registrations.png"])
def test_stale_file(export, file):
    path = export / "Estate" / file
    path.write_bytes(path.read_bytes() + b"changed")
    with pytest.raises(ValueError, match=r"atlas|stale"):
        preflight(export)
