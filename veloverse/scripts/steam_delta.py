#!/usr/bin/env python3
"""How much Steam would resend between two packaged builds. Reads only; copies nothing.

Usage: steam_delta.py OLD NEW [--containers OLD.csv NEW.csv]

OLD and NEW are package folders (as for steam-release/make_depot.py); only the files a depot gets
are compared. OLD may also be a .json signature that --sign wrote, so the old package can go:
`steam_delta.py OLD --sign OLD.json`.
Each new file is cut into fixed 1 MiB pieces and a piece counts as resent when no
piece anywhere in OLD has the same bytes. The "zlib" figure estimates its compressed download.

--containers adds what changed inside the IoStore container, from the containers.csv that
package_job.sh writes (UnrealPak -ListContainer), and replays the block placement of UE's
IoStoreWriter.cpp with other alignments, orders and container splits.
"""

import argparse
import csv
import hashlib
import json
import sys
import zlib
from collections import defaultdict
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "steam-release"))
from make_depot import find_game, shipped

MIB = 1 << 20
KIB64 = 64 << 10


def pieces(path: Path, size: int = MIB):
    with path.open("rb") as stream:
        while piece := stream.read(size):
            yield piece


def depot_files(package: Path) -> dict[str, Path]:
    root, _ = find_game(package)
    return {
        path.relative_to(root).as_posix(): path
        for path in sorted(root.rglob("*"))
        if path.is_file() and shipped(path.relative_to(root))
    }


def digests(files: dict[str, Path], size: int = MIB) -> dict[str, list[str]]:
    """Each file's piece hashes: all that compare needs of the old build."""
    return {
        name: [hashlib.sha1(piece).hexdigest() for piece in pieces(path, size)]
        for name, path in files.items()
    }


def compare(old: dict[str, list[str]], new: dict[str, Path], size: int = MIB) -> list[dict]:
    """One row per new file: bytes, pieces, pieces in place, moved and resent."""
    anywhere = {digest for file in old.values() for digest in file}
    rows = []
    for name, path in new.items():
        row = dict.fromkeys(("bytes", "pieces", "same", "moved", "new", "resent", "zlib"), 0)
        row["name"] = name
        before = old.get(name, [])
        for index, piece in enumerate(pieces(path, size)):
            digest = hashlib.sha1(piece).hexdigest()
            row["bytes"] += len(piece)
            row["pieces"] += 1
            if index < len(before) and before[index] == digest:
                row["same"] += 1
            elif digest in anywhere:
                row["moved"] += 1
            else:
                row["new"] += 1
                row["resent"] += len(piece)
                row["zlib"] += len(zlib.compress(piece, 1))
        rows.append(row)
    return rows


def read_containers(path: Path) -> list[dict]:
    """The chunks of every container but global, container by container in disk order."""
    with path.open(newline="", encoding="utf-8-sig") as stream:
        rows = [
            {
                "id": row["ChunkId"],
                "hash": row["Hash"],
                "offset": int(row["OffsetOnDisk"]),
                "size": int(row["CompressedSize"]),
                "name": row["PackageName"] or row["Filename"],
                "file": row["Filename"],
                "container": row["ContainerName"],
                "type": row["ChunkType"],
                "raw": int(row["Size"]),
            }
            for row in csv.DictReader(stream, skipinitialspace=True)
            if row["ContainerName"] != "global"
        ]
    rows.sort(key=lambda chunk: (chunk["container"], chunk["offset"]))
    for chunk, after in zip(rows, [*rows[1:], None], strict=True):
        same = after and after["container"] == chunk["container"]
        chunk["disk"] = disk_size(chunk, after if same else None)
    return rows


def disk_size(chunk: dict, after: dict | None) -> int:
    """A chunk's bytes in the .ucas: CompressedSize leaves out each block's padding to 16."""
    if after and after["offset"] % KIB64:
        return after["offset"] - chunk["offset"]  # no alignment gap can precede an unaligned chunk
    blocks = -(-chunk["raw"] // KIB64)
    return (chunk["size"] + 8 * (blocks - 1) + 15) & ~15


def layout(chunks: list[dict], alignment: int) -> list[dict]:
    """IoStoreWriter's placement: a chunk that would cross an alignment boundary starts on one."""
    placed, offset = [], 0
    for chunk in chunks:
        size = chunk["disk"]
        if offset // alignment != (offset + size - 1) // alignment:
            offset = -(-offset // alignment) * alignment
        placed.append({**chunk, "offset": offset})
        offset += size
    return placed


def piece_keys(chunks: list[dict], size: int = MIB) -> list[tuple]:
    """What each fixed piece of a container holds: equal keys mean equal bytes."""
    keys = defaultdict(list)
    end = 0
    for chunk in chunks:
        stop = chunk["offset"] + chunk["disk"]
        end = max(end, stop)
        for index in range(chunk["offset"] // size, (stop - 1) // size + 1):
            keys[index].append((chunk["offset"] - index * size, chunk["hash"], chunk["disk"]))
    return [tuple(keys[index]) for index in range(-(-end // size))]


def simulate(old: list[list[dict]], new: list[list[dict]], size: int = MIB) -> tuple[int, int]:
    """(resent bytes, total bytes) for builds given as lists of placed containers."""
    known = {key for container in old for key in piece_keys(container, size)}
    keys = [key for container in new for key in piece_keys(container, size)]
    return sum(key not in known for key in keys) * size, len(keys) * size


def group(chunk: dict) -> str:
    """The container a chunk would go to under the split in .ai/steam-updates.md."""
    path = chunk["file"] + chunk["name"]
    if chunk["type"].startswith("Shader"):
        return "shaders"
    if "/Rider/" in path or "/Kit/" in path:
        return "rider"
    if "L_World" in path or "/World/" in path:
        return "world"
    return "shared art"


def shipped_containers(chunks: list[dict]) -> list[list[dict]]:
    containers = defaultdict(list)
    for chunk in chunks:
        containers[chunk["container"]].append(chunk)
    return list(containers.values())


def split(chunks: list[dict]) -> list[list[dict]]:
    groups = defaultdict(list)
    for chunk in chunks:
        groups[group(chunk)].append(chunk)
    return [groups[name] for name in sorted(groups)]


def by_name(chunks: list[dict]) -> list[dict]:
    return sorted(chunks, key=lambda chunk: (chunk["name"].lower(), chunk["id"]))


def like(old: list[dict], new: list[dict]) -> list[dict]:
    """New's chunks in old's order, those old lacks at the end: what a kept order file aims for."""
    rank = {chunk["id"]: index for index, chunk in enumerate(old)}
    return sorted(new, key=lambda chunk: rank.get(chunk["id"], len(rank)))


def changes(old: list[dict], new: list[dict]) -> dict[tuple[str, str], list[int]]:
    """(group, state) -> [chunks, compressed bytes]."""
    before = {chunk["id"]: chunk["hash"] for chunk in old}
    total = defaultdict(lambda: [0, 0])
    now = set()
    for chunk in new:
        now.add(chunk["id"])
        if chunk["id"] not in before:
            state = "added"
        else:
            state = "same" if before[chunk["id"]] == chunk["hash"] else "changed"
        entry = total[group(chunk), state]
        entry[0] += 1
        entry[1] += chunk["size"]
    for chunk in old:
        if chunk["id"] not in now:
            entry = total[group(chunk), "removed"]
            entry[0] += 1
            entry[1] += chunk["size"]
    return total


def mb(value: int) -> str:
    return f"{value / 1e6:,.1f}"


def report_files(rows: list[dict]) -> None:
    print("| New file | MB | 1 MiB pieces | in place | moved | resent | resent MB | zlib MB |")
    print("| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |")
    total = {key: sum(row[key] for row in rows) for key in rows[0] if key != "name"} | {
        "name": "**whole depot**"
    }
    changed = [row for row in rows if row["new"] or row["moved"]]
    for row in [*sorted(changed, key=lambda row: -row["resent"]), total]:
        print(
            f"| {row['name']} | {mb(row['bytes'])} | {row['pieces']} | {row['same']} |"
            f" {row['moved']} | {row['new']} | {mb(row['resent'])} | {mb(row['zlib'])} |"
        )
    print(f"\n{len(rows) - len(changed)} of {len(rows)} files need nothing.")


def report_containers(old: list[dict], new: list[dict]) -> None:
    print("\n| Group | chunk state | chunks | compressed MB |\n| --- | --- | ---: | ---: |")
    for (name, state), (count, size) in sorted(changes(old, new).items()):
        print(f"| {name} | {state} | {count} | {mb(size)} |")

    print("\n| Layout of the containers | resent MB | size MB |\n| --- | ---: | ---: |")

    def row(label: str, before: list[list[dict]], after: list[list[dict]]) -> None:
        resent, total = simulate(before, after)
        print(f"| {label} | {mb(resent)} | {mb(total)} |")

    row("as shipped (measured offsets)", shipped_containers(old), shipped_containers(new))
    for label, alignment in (("64 KiB", KIB64), ("1 MiB", MIB)):
        row(
            f"{label} alignment, previous release's order",
            [layout(old, alignment)],
            [layout(like(old, new), alignment)],
        )
        for suffix, order in (("", list), (", name order", by_name)):
            row(
                f"{label} alignment{suffix}",
                [layout(order(old), alignment)],
                [layout(order(new), alignment)],
            )
            row(
                f"{label} alignment{suffix}, split",
                [layout(part, alignment) for part in split(order(old))],
                [layout(part, alignment) for part in split(order(new))],
            )


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__.partition("\n")[0])
    parser.add_argument("old", type=Path)
    parser.add_argument("new", type=Path, nargs="?")
    parser.add_argument("--sign", type=Path, metavar="OUT.json", help="write OLD's signature")
    parser.add_argument("--containers", type=Path, nargs=2, metavar=("OLD.csv", "NEW.csv"))
    args = parser.parse_args(argv)
    if (args.new is None) == (args.sign is None):
        parser.error("give NEW to compare against, or --sign to keep OLD's signature")
    if args.old.suffix == ".json":
        old = json.loads(args.old.read_text())
    else:
        old = digests(depot_files(args.old))
    if args.sign:
        args.sign.write_text(json.dumps(old))
        return
    report_files(compare(old, depot_files(args.new)))
    if args.containers:
        report_containers(*(read_containers(path) for path in args.containers))


if __name__ == "__main__":
    main()
