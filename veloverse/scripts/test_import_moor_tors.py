"""Check the Moor export contract without Blender, Unreal or a local scan."""

import hashlib
import json
import runpy
from pathlib import Path

import pytest

module = runpy.run_path(str(Path(__file__).with_name("import_moor_tors.py")))
preflight = module["preflight"]


@pytest.fixture
def export(tmp_path):
    stats = dict(source_triangles=94300 * 256, atlas_texels=7947429, texture_bytes=0)
    for name in module["MAPS"]:
        stats["texture_bytes"] += (tmp_path / (name + ".png")).write_bytes(
            b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR" + (4096).to_bytes(4, "big") * 2 + name.encode()
        )
    for name, count in zip(module["STEMS"], (94300, 19200, 4760), strict=True):
        stats[name] = dict(slots=["WeatheredGranite"], size_m=[87, 49, 42], triangles=count)
        (tmp_path / (name + ".fbx")).write_bytes(b"Kaydara FBX Binary  \0\x1a\0" + name.encode())
    stats["sha256"] = {
        p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in tmp_path.iterdir()
    }
    (tmp_path / "stats.json").write_text(json.dumps(stats))
    return tmp_path


@pytest.mark.parametrize("name", ["Granite_N.png", "MoorTors_LOD2.fbx"])
def test_stale_file(export, name):
    preflight(export)
    with (export / name).open("ab") as f:
        f.write(b"stale")
    with pytest.raises(ValueError, match="Stale"):
        preflight(export)


@pytest.mark.parametrize(
    ("stem", "key", "bad", "message"),
    [
        ("MoorTors_LOD2", "triangles", 5001, "budget"),
        ("MoorTors_LOD1", "slots", ["Rock"], "slot"),
        ("MoorTors", "size_m", [8700, 4900, 4200], "scale"),
        ("MoorTors", "triangles", 93000, "bake"),
    ],
)
def test_wrong_export(export, stem, key, bad, message):
    path = export / "stats.json"
    stats = json.loads(path.read_text())
    stats[stem][key] = bad
    path.write_text(json.dumps(stats))
    with pytest.raises(ValueError, match=message):
        preflight(export)
