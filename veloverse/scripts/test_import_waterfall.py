"""Engine-free checks for the paired Vael FBXs and their shared bake."""

import hashlib
import json
import runpy
from pathlib import Path

import pytest

module = runpy.run_path(str(Path(__file__).with_name("import_waterfall.py")))
preflight = module["preflight"]


@pytest.fixture
def export(tmp_path):
    stats = dict(source_triangles=82800 * 256, atlas_texels=8499570, texture_bytes=0)
    for label, size in module["MAPS"].items():
        stats["texture_bytes"] += (tmp_path / (label + ".png")).write_bytes(
            b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR"
            + size.to_bytes(4, "big") * 2
            + bytes([8, 6 if label == "Cascade" else 2])
        )
    for stem, slot, size, counts in [
        ("FallsRock", "Granite", [96, 140, 100], [82800, 16400, 4030]),
        ("FallsWater", "Cascade", [30, 128, 73], [16654, 3444, 852]),
    ]:
        for suffix, count in zip(("", "_LOD1", "_LOD2"), counts, strict=True):
            name = stem + suffix
            stats[name] = dict(slots=[slot], size_m=size, triangles=count)
            (tmp_path / (name + ".fbx")).write_bytes(
                b"Kaydara FBX Binary  \0\x1a\0" + name.encode()
            )
    stats["sha256"] = {
        p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in tmp_path.iterdir()
    }
    (tmp_path / "stats.json").write_text(json.dumps(stats))
    return tmp_path


def test_preflight_and_stale_pair(export):
    preflight(export)
    (export / "FallsWater_LOD1.fbx").write_bytes((export / "FallsWater.fbx").read_bytes())
    with pytest.raises(ValueError, match="FallsWater_LOD1"):
        preflight(export)


@pytest.mark.parametrize(
    ("stem", "key", "bad", "message"),
    [
        ("FallsWater_LOD2", "triangles", 971, "budget"),
        ("FallsRock_LOD1", "slots", ["Cascade"], "slot"),
        ("FallsWater", "size_m", [3000, 12800, 7300], "scale"),
        ("FallsRock", "triangles", 80000, "bake"),
    ],
)
def test_mismatched_export(export, stem, key, bad, message):
    path = export / "stats.json"
    stats = json.loads(path.read_text())
    stats[stem][key] = bad
    path.write_text(json.dumps(stats))
    with pytest.raises(ValueError, match=message):
        preflight(export)


def test_cascade_requires_alpha_even_with_matching_hash(export):
    path = export / "Cascade.png"
    data = path.read_bytes()[:-1] + b"\x02"
    path.write_bytes(data)
    manifest = export / "stats.json"
    stats = json.loads(manifest.read_text())
    stats["sha256"][path.name] = hashlib.sha256(data).hexdigest()
    manifest.write_text(json.dumps(stats))
    with pytest.raises(ValueError, match=r"Cascade\.png"):
        preflight(export)
