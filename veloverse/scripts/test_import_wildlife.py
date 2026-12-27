"""Reject incomplete or mismatched exports before replacing editor asset folders."""

import json
import runpy
from pathlib import Path

import pytest

module = runpy.run_path(str(Path(__file__).with_name("import_wildlife.py")))


@pytest.fixture
def export(tmp_path):
    for name, clips in module["ANIMALS"].items():
        levels = 2 if name in (*module["CATTLE"], "Gull") else 3
        for suffix in ("", "_LOD1", "_LOD2")[:levels]:
            (tmp_path / f"{name}{suffix}.fbx").write_bytes(b"Kaydara FBX Binary")
        for path in module["textures"](name):
            (tmp_path / path).write_bytes(
                b"\x89PNG\r\n\x1a\n"
                + (13).to_bytes(4, "big")
                + b"IHDR"
                + (2048).to_bytes(4, "big") * 2
                + bytes([16 if name in (*module["CATTLE"], "Gull") else 8, 6])
            )
        stats = dict(
            materials=module["materials"](name),
            cards=[0, 0] if name == "Gull" else [100, 33, 0][:levels],
            switches_m=[22] if name == "Gull" else [15, 35][: levels - 1],
            triangles=[4000, 2500, 600][:levels],
            metres=[1.4, 0.5, 0.8],
            bones=13 if name == "Gull" else 8,
            clips=dict.fromkeys(clips, 60),
        )
        (tmp_path / f"{name}.json").write_text(json.dumps(stats))
    return tmp_path


def test_complete_export(export):
    assert len(module["preflight"](export)) == 7


@pytest.mark.parametrize(
    "file",
    [
        "EweChalk_LOD2.fbx",
        "T_EwePeat.png",
        "LambChalk.fbx",
        "Cow.json",
        "T_CowHair_N.png",
        "T_LambPeat_R.png",
    ],
)
def test_missing_input(export, file):
    (export / file).unlink()
    with pytest.raises(FileNotFoundError):
        module["preflight"](export)


@pytest.mark.parametrize(
    "field,value",
    [
        ("clips", {"Graze": 60}),
        ("triangles", [4, 6, 2]),
        ("bones", 30),
        ("metres", [1, 0, 1]),
        ("metres", [1, 2]),
        ("cards", [400, 100, 1]),
        ("materials", ["LambPeat"]),
        ("triangles", [20001, 5000, 500]),
    ],
)
def test_bad_stats(export, field, value):
    path = export / "LambPeat.json"
    path.write_text(json.dumps({**json.loads(path.read_text()), field: value}))
    with pytest.raises(ValueError, match="LambPeat"):
        module["preflight"](export)


def test_reject_lost_alpha(export):
    path = export / "T_CowHair.png"
    path.write_bytes(path.read_bytes()[:-1] + bytes([2]))
    with pytest.raises(ValueError, match="RGBA"):
        module["preflight"](export)


def test_reject_shorn_cow(export):
    path = export / "Cow.json"
    item = json.loads(path.read_text())
    item.update(triangles=[34000, 13000, 2200], cards=[2834, 945, 0], switches_m=[15, 35])
    path.write_text(json.dumps(item))
    with pytest.raises(ValueError, match="Cow"):
        module["preflight"](export)


def test_subset_needs_only_its_own_files(export):
    for path in export.iterdir():
        if "Cow" not in path.name:
            path.unlink()
    names = module["subset"]("Cow")
    assert list(module["preflight"](export, names)) == ["Cow"]
    with pytest.raises(FileNotFoundError):
        module["preflight"](export)


def test_calf_alone(export):
    for path in export.iterdir():
        if "Calf" not in path.name:
            path.unlink()
    assert list(module["preflight"](export, module["subset"]("Calf"))) == ["Calf"]


def test_subset_names():
    assert module["subset"]("") == list(module["ANIMALS"])
    assert module["subset"](" Cow ,EwePeat") == ["EwePeat", "Cow"]
    assert module["subset"]("Gull") == ["Gull"]
    with pytest.raises(ValueError, match="Sheep"):
        module["subset"]("Sheep")


def test_reject_gull_with_cards(export):
    path = export / "Gull.json"
    item = json.loads(path.read_text())
    item["cards"] = [10, 0]
    path.write_text(json.dumps(item))
    with pytest.raises(ValueError, match="Gull"):
        module["preflight"](export, ["Gull"])
