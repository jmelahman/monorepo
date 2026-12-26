"""Tests for steam_delta.py, on made-up files and container listings."""

import steam_delta as sd


def chunk(name, size, digest=None, **more):
    return {
        "id": name,
        "hash": digest or name,
        "size": size,
        "disk": size,
        "name": name,
        "file": "",
        "type": "ExportBundleData",
        "offset": 0,
    } | more


def write(folder, name, data):
    path = folder / name
    path.write_bytes(data)
    return path


def test_compare_tells_in_place_moved_and_new_pieces_apart(tmp_path):
    old = {"a": write(tmp_path, "old", b"AAAABBBBCCCC")}
    new = {"a": write(tmp_path, "new", b"AAAACCCCDDDD" + b"E")}

    (row,) = sd.compare(sd.digests(old, 4), new, size=4)

    assert (row["same"], row["moved"], row["new"], row["resent"]) == (1, 1, 2, 5)


def test_compare_finds_a_piece_in_another_file(tmp_path):
    old = {"a": write(tmp_path, "a", b"AAAA")}
    new = {"b": write(tmp_path, "b", b"AAAA")}

    assert sd.compare(sd.digests(old, 4), new, size=4)[0]["moved"] == 1


def test_an_insert_shifts_every_later_piece(tmp_path):
    old = {"a": write(tmp_path, "old", b"ABCDEFGH")}
    new = {"a": write(tmp_path, "new", b"xABCDEFGH")}

    assert sd.compare(sd.digests(old, 4), new, size=4)[0]["new"] == 3


def test_layout_pads_only_a_chunk_that_would_cross_a_boundary():
    placed = sd.layout([chunk("a", 48), chunk("b", 16), chunk("c", 80), chunk("d", 16)], 64)

    assert [c["offset"] for c in placed] == [0, 48, 64, 144]


def test_aligned_layout_keeps_an_insert_local():
    old = [chunk(name, 48) for name in "abcd"]
    new = [chunk("a", 48), chunk("new", 16), *old[1:]]

    loose = sd.simulate([sd.layout(old, 16)], [sd.layout(new, 16)], size=64)
    aligned = sd.simulate([sd.layout(old, 64)], [sd.layout(new, 64)], size=64)

    assert loose[0] == loose[1]
    assert aligned[0] == 64


def test_changes_by_group_and_state():
    old = [chunk("/Game/Rider/a", 1), chunk("/Game/World/b", 2), chunk("/Game/c", 4)]
    new = [chunk("/Game/Rider/a", 1), chunk("/Game/World/b", 8, "other"), chunk("/Game/d", 16)]

    assert dict(sd.changes(old, new)) == {
        ("rider", "same"): [1, 1],
        ("world", "changed"): [1, 8],
        ("shared art", "added"): [1, 16],
        ("shared art", "removed"): [1, 4],
    }


def test_read_containers_orders_one_container_by_disk_offset(tmp_path):
    listing = write(
        tmp_path,
        "containers.csv",
        b"ChunkId, PackageName, Filename, ContainerName, OffsetOnDisk, CompressedSize, Hash,"
        b" ChunkType, Size\n"
        b"2, , ../b.ubulk, Veloverse-Linux, 64, 5, 0x2, BulkData, 5\n"
        b"1, /Game/a, ../a.uasset, Veloverse-Linux, 0, 3, 0x1, ExportBundleData, 3\n"
        b"3, /Game/g, ../g, global, 0, 3, 0x3, ScriptObjects, 3\n",
    )

    assert [(c["id"], c["name"]) for c in sd.read_containers(listing)] == [
        ("1", "/Game/a"),
        ("2", "../b.ubulk"),
    ]


def test_disk_size_takes_the_gap_to_an_unaligned_neighbour_or_adds_block_padding():
    first = {"offset": 0, "size": 100, "raw": 3 * sd.KIB64}

    assert sd.disk_size(first, {"offset": 128}) == 128
    assert sd.disk_size(first, {"offset": sd.KIB64}) == 128
    assert sd.disk_size(first, None) == 128


def test_like_keeps_the_old_order_and_appends_what_is_new():
    old = [chunk("b", 1), chunk("a", 1)]
    new = [chunk("a", 1), chunk("c", 1), chunk("b", 1)]

    assert [c["id"] for c in sd.like(old, new)] == ["b", "a", "c"]


def test_a_signature_stands_in_for_the_old_package(tmp_path, capsys):
    for name in ("old", "new"):
        game = tmp_path / name / "Veloverse" / "Binaries" / "Linux"
        game.mkdir(parents=True)
        write(tmp_path / name, "Veloverse.sh", b"#!/bin/sh\n")
        write(game, "Veloverse", name.encode())
    sd.main([str(tmp_path / "old"), "--sign", str(tmp_path / "old.json")])

    sd.main([str(tmp_path / "old.json"), str(tmp_path / "new")])

    assert "Veloverse/Binaries/Linux/Veloverse" in capsys.readouterr().out
