"""End-to-end tests for scripts/make_sound_field.py generation and oc.py regeneration."""

from __future__ import annotations

import json
import os
import pathlib
from unittest.mock import patch

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("scipy")
Image = pytest.importorskip("PIL.Image")

import make_sound_field  # noqa: E402
import oc  # noqa: E402


def _write_tiny_world(
    src: pathlib.Path, *, res: int = 16, water_cols: int = 4, forest_val: int = 200
):
    src.mkdir(parents=True, exist_ok=True)
    (src / "info.json").write_text(
        json.dumps({"size": res, "spacing": 700.0, "biome": "world"}),
        encoding="utf-8",
    )
    h = np.full((res, res), 34000, dtype="<u2")
    h[:, :water_cols] = 32000  # sea-level water on the left
    h.tofile(src / "height.r16")
    canopy = np.zeros((res, res), dtype=np.uint8)
    canopy[:, res // 2 :] = forest_val
    Image.fromarray(canopy, mode="L").save(src / "canopy.png")


def test_generate_writes_stamped_field_and_detects_input_edits(tmp_path):
    src = tmp_path / "world_gen" / "ride_hub"
    out = tmp_path / "Veloverse" / "Content" / "Audio" / "sound_field.bin"
    _write_tiny_world(src)

    make_sound_field.generate(src, out, grid_n=16)
    assert out.is_file()
    stamp = pathlib.Path(make_sound_field.stamp_path(out))
    assert stamp.is_file()
    assert make_sound_field.check_fresh(src, out) is None

    # Copying changes mtimes; content hashes still accept it.
    os.utime(out, (1_000_000_000, 1_000_000_000))
    os.utime(src / "canopy.png", (2_000_000_000, 2_000_000_000))
    assert make_sound_field.check_fresh(src, out) is None

    # Editing canopy.png (even backdated older than sound_field.bin) invalidates it.
    _write_tiny_world(src, forest_val=50)
    os.utime(src / "canopy.png", (900_000_000, 900_000_000))
    why = make_sound_field.check_fresh(src, out)
    assert why is not None and "canopy.png changed" in why


def test_oc_regenerates_stale_sound_field_end_to_end(tmp_path, monkeypatch):
    src = tmp_path / "world_gen" / "ride_hub"
    out = tmp_path / "Veloverse" / "Content" / "Audio" / "sound_field.bin"
    _write_tiny_world(src)

    monkeypatch.setenv("OC_UE_DIR", str(tmp_path))
    monkeypatch.setenv("OC_SCRATCH_ROOT", str(tmp_path / "scratch"))
    monkeypatch.setenv("OC_LEVEL", "/Game/World/L_World")
    monkeypatch.delenv("OC_SRC", raising=False)
    monkeypatch.setenv("OC_SOUND_FIELD", str(out))
    monkeypatch.setenv("OC_MAP_ASSETS", str(tmp_path / "assets"))

    assert make_sound_field.check_fresh(src, out) is not None

    with (
        patch.object(oc, "restart_clean"),
        patch.object(oc, "submit", return_value="1_build"),
        patch.object(oc, "wait", return_value=oc.OK),
    ):
        with pytest.raises(SystemExit) as exc:
            oc.main(["build-level", "--stage", "ground"])
        assert exc.value.code == oc.OK

    assert out.is_file()
    assert make_sound_field.check_fresh(src, out) is None
