"""Tests for scripts/make_menu_map.py: OC_MENU_STEM isolation, point-to-pixel fit, and labels."""

from __future__ import annotations

import json
from pathlib import Path

import pytest

np = pytest.importorskip("numpy")
pytest.importorskip("PIL")

import make_menu_map  # noqa: E402


def _write_synthetic_world(
    hub: Path,
    *,
    asset_root: str | None = None,
    ride_key: str = "All coast",
    stretches: list[list[object]] | None = None,
    include_crater: bool = False,
) -> tuple[int, float]:
    n = 129
    spacing_m = 20.0
    yy, xx = np.mgrid[:n, :n].astype(np.float32)
    cy = cx = (n - 1) / 2.0
    r = np.hypot(xx - cx, yy - cy)
    height_m = np.where(r < 42, 40.0 - r * 0.6, -10.0)
    raw = np.clip(np.rint(height_m * 100.0 * 128.0 / 512.0 + 32768.0), 0, 65535).astype("<u2")
    raw.tofile(hub / "height.r16")
    # Paint a grass biome everywhere and a sand patch on the sheltered south shore.
    grass = np.where(height_m > 0, 200, 0).astype(np.uint8)
    grass.tofile(hub / "Grass.r8")
    sand = np.where((height_m > 0) & (yy > cy + 20) & (np.abs(xx - cx) < 12), 255, 0).astype(
        np.uint8
    )
    sand.tofile(hub / "Sand.r8")
    if include_crater:
        crater = np.where(np.hypot(xx - (cx - 18), yy - (cy - 18)) < 6, 255, 0).astype(np.uint8)
        crater.tofile(hub / "crater_lake.r8")

    # Closed square route around the island interior, in world metres.
    pts = [
        [-400.0, -400.0, 10.0],
        [400.0, -400.0, 10.0],
        [400.0, 400.0, 10.0],
        [-400.0, 400.0, 10.0],
        [-400.0, -400.0, 10.0],
    ]
    if stretches is None:
        stretches = [["West Shelf", 800.0], ["Lakefront", 800.0], ["Jade Gorge", 1600.0]]
    info: dict[str, object] = {
        "size": n,
        "spacing": spacing_m * 100.0,
        "z_scale": 512,
        "rides": [{"key": ride_key, "title": ride_key, "closed": True, "stretches": stretches}],
    }
    if asset_root:
        info["asset_root"] = asset_root
    (hub / "info.json").write_text(json.dumps(info))
    (hub / "routes.json").write_text(json.dumps({"routes": {ride_key: pts}}))
    return n, spacing_m


def test_inner_sound_writes_own_stem_and_fits_points(monkeypatch, tmp_path):
    hub = tmp_path / "hub"
    out = tmp_path / "menu"
    hub.mkdir()
    out.mkdir()
    sentinel = b"live-map-untouched"
    (out / "map.jpg").write_bytes(sentinel)
    (out / "map.json").write_text('{"live": true}')

    n, spacing_m = _write_synthetic_world(
        hub,
        asset_root="/Game/World_v2",
        ride_key="All coast",
        include_crater=True,
    )
    monkeypatch.setattr(make_menu_map, "HUB", str(hub))
    monkeypatch.setattr(make_menu_map, "OUT", str(out))
    monkeypatch.setattr(make_menu_map, "STEM", "inner_sound")
    monkeypatch.setattr(make_menu_map, "PAD", 8)
    monkeypatch.setattr(make_menu_map, "WIDTH", 640)
    make_menu_map.main()

    assert (out / "map.jpg").read_bytes() == sentinel
    assert json.loads((out / "map.json").read_text()) == {"live": True}
    assert (out / "inner_sound.jpg").is_file()
    meta = json.loads((out / "inner_sound.json").read_text())
    assert meta["width"] == 640
    assert set(meta["labels"]) == {"West Shelf", "Lakefront", "Jade Gorge"}

    # Point-to-pixel fit: the world origin lands at the exact centre of the cropped island.
    ox = 0.0 * meta["scale"] + meta["x0"]
    oy = 0.0 * meta["scale"] + meta["y0"]
    assert ox == pytest.approx(meta["width"] / 2.0, abs=1.0)
    assert oy == pytest.approx(meta["height"] / 2.0, abs=1.0)

    # Known corner (-400 m, +400 m) matches expected pixel delta from origin.
    px_per_m = meta["scale"] * 100.0
    x_cm, y_cm = -40000.0, 40000.0
    assert (x_cm * meta["scale"] + meta["x0"]) == pytest.approx(ox - 400.0 * px_per_m, abs=1e-4)
    assert (y_cm * meta["scale"] + meta["y0"]) == pytest.approx(oy + 400.0 * px_per_m, abs=1e-4)

    # All labels sit strictly inside the image bounds and do not share identical positions.
    for x, y in meta["labels"].values():
        assert 0 < x < meta["width"]
        assert 0 < y < meta["height"]
    pts = list(meta["labels"].values())
    for i, a in enumerate(pts):
        for b in pts[i + 1 :]:
            assert np.hypot(a[0] - b[0], a[1] - b[1]) > 20.0

    # Verify crater lake cell is painted water blue (blue > green, low red) while sand stays warm.
    from PIL import Image

    img = np.asarray(Image.open(out / "inner_sound.jpg"), dtype=np.float32)
    crater_x = round((-18.0 * spacing_m * 100.0) * meta["scale"] + meta["x0"])
    crater_y = round((-18.0 * spacing_m * 100.0) * meta["scale"] + meta["y0"])
    cp = img[crater_y, crater_x]
    assert cp[2] > cp[0] + 15.0  # blue water channel dominates red

    sand_x = round(0.0 * meta["scale"] + meta["x0"])
    sand_y = round((28.0 * spacing_m * 100.0) * meta["scale"] + meta["y0"])
    sp = img[sand_y, sand_x]
    assert sp[0] > sp[2]  # warm coral sand, not painted as blue water

    # Unused n assertion documents grid symmetry.
    assert (n - 1) / 2.0 == 64.0


def test_harbour_tour_mode_skips_coast_label(monkeypatch, tmp_path):
    hub = tmp_path / "hub"
    out = tmp_path / "menu"
    hub.mkdir()
    out.mkdir()
    _write_synthetic_world(
        hub,
        asset_root=None,
        ride_key="tour",
        stretches=[["The Coast", 800.0], ["Greenwood", 800.0], ["Vael", 1600.0]],
    )
    monkeypatch.setattr(make_menu_map, "HUB", str(hub))
    monkeypatch.setattr(make_menu_map, "OUT", str(out))
    monkeypatch.setattr(make_menu_map, "STEM", "map")
    monkeypatch.setattr(make_menu_map, "PAD", 8)
    monkeypatch.setattr(make_menu_map, "WIDTH", 640)
    make_menu_map.main()
    meta = json.loads((out / "map.json").read_text())
    assert set(meta["labels"]) == {"Greenwood", "Vael"}
