"""Reject incomplete or mismatched exports before replacing editor asset folders."""

import json
import runpy
from pathlib import Path

import pytest

module = runpy.run_path(str(Path(__file__).with_name("import_wildlife.py")))


@pytest.fixture
def export(tmp_path):
    for name, clips in module["ANIMALS"].items():
        for suffix in ("", "_LOD1", "_LOD2"):
            (tmp_path / f"{name}{suffix}.fbx").write_bytes(b"Kaydara FBX Binary")
        (tmp_path / f"T_{name}.png").write_bytes(b"\x89PNG\r\n\x1a\n")
        stats = dict(triangles=[6000, 2500, 600], bones=8, clips=dict.fromkeys(clips, 60))
        (tmp_path / f"{name}.json").write_text(json.dumps(stats))
    return tmp_path


def test_complete_export(export):
    assert len(module["preflight"](export)) == 10


@pytest.mark.parametrize("file", ["Hind_LOD2.fbx", "T_Crow.png", "Gull.fbx", "Cow.json"])
def test_missing_input(export, file):
    (export / file).unlink()
    with pytest.raises(FileNotFoundError):
        module["preflight"](export)


@pytest.mark.parametrize(
    "field,value", [("clips", {"Graze": 60}), ("triangles", [4, 6, 2]), ("bones", 30)]
)
def test_bad_stats(export, field, value):
    path = export / "LambPeat.json"
    path.write_text(json.dumps({**json.loads(path.read_text()), field: value}))
    with pytest.raises(ValueError, match="LambPeat"):
        module["preflight"](export)
