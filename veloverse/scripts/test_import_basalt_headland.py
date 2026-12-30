"""Check the basalt export contract without Blender, Unreal or a local scan."""

import hashlib
import json
import runpy
from pathlib import Path

import pytest

module = runpy.run_path(str(Path(__file__).with_name("import_basalt_headland.py")))
preflight = module["preflight"]


@pytest.fixture
def export(tmp_path):
    stats = dict(
        sea_level_m=6, source_triangles=43978 * 256, atlas_texels=10362698, texture_bytes=0
    )
    for name in module["MAPS"]:
        stats["texture_bytes"] += (tmp_path / (name + ".png")).write_bytes(
            b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR" + (4096).to_bytes(4, "big") * 2 + name.encode()
        )
    for name, count in zip(module["STEMS"], (43978, 19600, 4988), strict=True):
        stats[name] = dict(slots=["Basalt"], size_m=[98.5, 55.74, 46.95], triangles=count)
        (tmp_path / (name + ".fbx")).write_bytes(b"Kaydara FBX Binary  \0\x1a\0" + name.encode())
    stats["sha256"] = {
        p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in tmp_path.iterdir()
    }
    (tmp_path / "stats.json").write_text(json.dumps(stats))
    return tmp_path


@pytest.mark.parametrize("name", ["Basalt_N.png", "BasaltHeadland_LOD2.fbx"])
def test_stale_file(export, name):
    preflight(export)
    with (export / name).open("ab") as f:
        f.write(b"stale")
    with pytest.raises(ValueError, match="Stale"):
        preflight(export)


@pytest.mark.parametrize(
    ("stem", "key", "bad", "message"),
    [
        ("BasaltHeadland_LOD2", "triangles", 5001, "budget"),
        ("BasaltHeadland_LOD1", "slots", ["Rock"], "slot"),
        ("BasaltHeadland", "size_m", [8700, 4900, 4200], "scale"),
        ("BasaltHeadland", "triangles", 93000, "bake"),
    ],
)
def test_wrong_export(export, stem, key, bad, message):
    path = export / "stats.json"
    stats = json.loads(path.read_text())
    stats[stem][key] = bad
    path.write_text(json.dumps(stats))
    with pytest.raises(ValueError, match=message):
        preflight(export)


def test_tide_datum(export):
    path = export / "stats.json"
    stats = json.loads(path.read_text())
    stats["sea_level_m"] = 0
    path.write_text(json.dumps(stats))
    with pytest.raises(ValueError, match="bake"):
        preflight(export)


def test_column_contacts_and_apron(tmp_path, monkeypatch):
    np = pytest.importorskip("numpy")
    pytest.importorskip("scipy")
    monkeypatch.syspath_prepend(str(Path(__file__).resolve().parents[1] / "landmarks"))
    import basalt

    basalt.generate(tmp_path)
    source = np.load(tmp_path / "source.npz")
    faces = source["faces"]
    assert len(faces) == len(source["columns"])
    # Every oriented triangle edge, including the skirt, must have one
    # opposite edge. Duplicated faces cannot pass the multiplicity check.
    edges = np.column_stack((faces.ravel(), np.roll(faces, -1, axis=1).ravel()))
    assert len(np.unique(edges, axis=0)) == len(edges)
    assert np.array_equal(np.unique(edges, axis=0), np.unique(edges[:, ::-1], axis=0))
    counts = json.loads((tmp_path / "columns.json").read_text())
    assert counts["6"] > max(counts["5"], counts["7"]) and min(counts["5"], counts["7"]) > 0
    heights = np.zeros(sum(counts.values()))
    np.maximum.at(heights, source["columns"], source["points"][faces, 2].max(axis=1))
    assert heights.min() < basalt.SEA < heights.max() - 38
    assert (abs(heights - basalt.SEA) < 2).sum() > 30


def test_tidal_finish(monkeypatch):
    np = pytest.importorskip("numpy")
    pytest.importorskip("scipy")
    pytest.importorskip("PIL")
    monkeypatch.syspath_prepend(str(Path(__file__).resolve().parents[1] / "landmarks"))
    import basalt_bake

    points = np.zeros((512, 3))
    points[:, 0] = np.linspace(-30, 30, len(points))
    normals = np.zeros_like(points)
    normals[:, 1] = 1
    stone = np.zeros((4, 4))
    columns = np.zeros((len(points), 2))

    def finish(height):
        points[:, 2] = basalt_bake.SEA + height
        _, rgb, roughness, _ = basalt_bake.basalt(points, normals, stone, columns)
        return rgb.mean(), roughness.mean()

    wet, gloss = finish(0.15)
    dry, matte = finish(9.0)
    assert wet < 0.7 * dry
    assert gloss < 0.35 < 0.7 < matte
