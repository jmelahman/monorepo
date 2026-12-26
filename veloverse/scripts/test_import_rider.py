"""Tests for import_rider.py's source note (provenance beside Rider/Body*)."""

import importlib.util
import json
import sys
from pathlib import Path
from unittest.mock import MagicMock

import pytest

SCRIPTS = Path(__file__).resolve().parent


def load_import_rider(monkeypatch, content_root):
    fake = MagicMock()
    logs = []
    fake.log.side_effect = logs.append
    fake.Paths.project_content_dir.return_value = str(content_root)
    fake.Texture = type("Texture", (), {"set_editor_property": lambda self, k, v: None})
    fake.Texture2D = type("Texture2D", (fake.Texture,), {})
    monkeypatch.setitem(sys.modules, "unreal", fake)
    spec = importlib.util.spec_from_file_location("import_rider", SCRIPTS / "import_rider.py")
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod, fake, logs


def make_export(root, tag="v1", bike="road", variant="male", kit="navy"):
    root.mkdir(parents=True, exist_ok=True)
    (root / "rider.fbx").write_bytes(f"fbx-{tag}".encode())
    for stem in ("Body", "Helmet", "Shoe"):
        for suffix in ("BaseColor", "Normal", "Mask"):
            (root / f"T_{stem}_{suffix}.png").write_bytes(f"{stem}-{suffix}-{tag}".encode())
    for name in ("T_Body_Mask2.png", "T_Body_Shade.png", "T_Body_NormalBare.png"):
        (root / name).write_bytes(f"{name}-{tag}".encode())
    stats = {
        "variant": variant,
        "kit": kit,
        "bike": bike,
        "masks": {
            "T_Body_Mask": {
                "jersey": [0.1, 0.2, 0.3],
                "accent": [0.4, 0.5, 0.6],
                "shorts": [0] * 3,
            },
            "T_Body_Mask2": {"socks": [1, 1, 1], "hair": [0.1] * 3, "skin": [0.7, 0.5, 0.4]},
            "T_Helmet_Mask": {"shell": [0.1] * 3, "rim": [0.2] * 3, "vents": [0.0] * 3},
            "T_Shoe_Mask": {"upper": [0.9] * 3, "trim": [0.1] * 3, "cleat": [0.0] * 3},
        },
    }
    (root / "stats.json").write_text(json.dumps(stats))
    return root


def test_import_writes_source_note_and_prints_previous_before_overwrite(tmp_path, monkeypatch):
    content = tmp_path / "Content"
    first = make_export(tmp_path / "export_v1", tag="v1", bike="endurance")
    second = make_export(tmp_path / "export_v2", tag="v2", bike="tt", variant="female", kit="berry")
    mod, fake, logs = load_import_rider(monkeypatch, content)
    monkeypatch.setenv("OC_RIDER_COMMIT", "abc123def456")
    monkeypatch.delenv("OC_RIDER_BIKE", raising=False)
    monkeypatch.delenv("OC_BIKE_FBX", raising=False)

    mod.SRC = str(first)
    mod.FOLDER = "/Game/Rider/Body"
    events = []
    fake.EditorAssetLibrary.does_directory_exist.return_value = True

    def delete_dir(folder):
        events.append(("delete", folder))
        # Simulate Unreal removing the entire folder including source.json.
        target = content / "Rider" / "Body"
        if target.exists():
            for child in target.iterdir():
                child.unlink()
            target.rmdir()

    fake.EditorAssetLibrary.delete_directory.side_effect = delete_dir
    fake.EditorAssetLibrary.list_assets.return_value = []
    fake.load_asset.return_value = fake.Texture()

    mod.import_stage()
    note_path = content / "Rider" / "Body" / "source.json"
    assert note_path.is_file()
    note1 = json.loads(note_path.read_text())
    assert note1["stage"] == "import"
    assert note1["export_path"] == str(first.resolve())
    assert len(note1["export_hash"]) == 64
    assert note1["fbx_sha256"] == note1["files"]["rider.fbx"]
    assert note1["bike"] == "endurance"
    assert note1["commit"] == "abc123def456"
    assert note1["date"].endswith("Z")
    assert note1["variant"] == "male"
    assert note1["kit"] == "navy"
    assert any("no current source note" in line for line in logs)

    logs.clear()
    events.clear()
    fake.log.side_effect = lambda msg: (events.append(("log", msg)), logs.append(msg))
    mod.SRC = str(second)
    mod.import_stage()

    note2 = json.loads(note_path.read_text())
    assert note2["export_path"] == str(second.resolve())
    assert note2["export_hash"] != note1["export_hash"]
    assert note2["bike"] == "tt"
    assert note2["variant"] == "female"
    assert note2["kit"] == "berry"

    printed_idx = next(
        i for i, (kind, msg) in enumerate(events) if kind == "log" and "current source note" in msg
    )
    delete_idx = next(i for i, (kind, _) in enumerate(events) if kind == "delete")
    assert printed_idx < delete_idx
    assert str(first.resolve()) in events[printed_idx][1]
    assert note1["export_hash"][:12] in events[printed_idx][1]
    assert "bike=endurance" in events[printed_idx][1]


def test_textures_stage_prints_current_and_preserves_mesh_source(tmp_path, monkeypatch):
    content = tmp_path / "Content"
    first = make_export(tmp_path / "export_v1", tag="v1", bike="aero")
    repaint = make_export(tmp_path / "export_repaint", tag="v2", bike="aero")
    mod, fake, logs = load_import_rider(monkeypatch, content)
    monkeypatch.setenv("OC_RIDER_COMMIT", "deadbeef0001")
    mod.FOLDER = "/Game/Rider/Body_Female"
    fake.EditorAssetLibrary.does_directory_exist.return_value = True
    fake.EditorAssetLibrary.list_assets.return_value = []
    fake.load_asset.return_value = fake.Texture()

    mod.SRC = str(first)
    mod.import_stage()
    note_path = content / "Rider" / "Body_Female" / "source.json"
    original = json.loads(note_path.read_text())

    logs.clear()
    monkeypatch.setenv("OC_RIDER_COMMIT", "deadbeef0002")
    mod.SRC = str(repaint)
    mod.textures_stage()
    updated = json.loads(note_path.read_text())

    assert updated["stage"] == "textures"
    assert updated["export_path"] == str(repaint.resolve())
    assert updated["commit"] == "deadbeef0002"
    assert updated["mesh_source"]["export_path"] == original["export_path"]
    assert updated["mesh_source"]["export_hash"] == original["export_hash"]
    assert updated["mesh_source"]["commit"] == "deadbeef0001"
    assert any(
        "current source note" in line and original["export_hash"][:12] in line for line in logs
    )


def test_failed_import_leaves_existing_source_note(tmp_path, monkeypatch):
    content = tmp_path / "Content"
    note_path = content / "Rider" / "Body" / "source.json"
    note_path.parent.mkdir(parents=True)
    note_path.write_text(json.dumps({"stage": "import", "export_path": "/old", "bike": "road"}))
    mod, _, _ = load_import_rider(monkeypatch, content)
    mod.SRC = str(tmp_path / "incomplete")
    (tmp_path / "incomplete").mkdir()
    (tmp_path / "incomplete" / "stats.json").write_text('{"masks": {}}')
    with pytest.raises((KeyError, RuntimeError)):
        mod.import_stage()
    assert json.loads(note_path.read_text())["export_path"] == "/old"


def test_detect_bike_precedence(tmp_path, monkeypatch):
    mod, _, _ = load_import_rider(monkeypatch, tmp_path / "Content")
    monkeypatch.delenv("OC_RIDER_BIKE", raising=False)
    monkeypatch.delenv("OC_BIKE_FBX", raising=False)
    assert mod.detect_bike({}) == "unknown"
    assert mod.detect_bike({"bike_blend": "/foo/bar/gravel_bike.blend"}) == "gravel_bike"
    monkeypatch.setenv("OC_BIKE_FBX", "/workspace/ue/fab_prep/bike_v90")
    assert mod.detect_bike({}) == "bike_v90"
    assert mod.detect_bike({"bike": "tt"}) == "tt"
    monkeypatch.setenv("OC_RIDER_BIKE", "custom_aero")
    assert mod.detect_bike({"bike": "tt"}) == "custom_aero"
