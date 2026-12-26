#!/usr/bin/env python3
"""Pull a package that the Windows VM serves over HTTP, and check every file of it.

Usage: vm_fetch.py URL DEST [--min-free-gb N]

URL/manifest.tsv lists the files as "sha256<TAB>size<TAB>path". DEST ends up holding exactly
those files (and the manifest). A file already there with the right hash isn't fetched again, so
a stopped copy resumes. Exit 7: the copy would leave less than N GB free.
"""

import argparse
import hashlib
import shutil
import sys
import urllib.parse
import urllib.request
from pathlib import Path, PurePosixPath

CHUNK = 1 << 22
DISK_LOW = 7


def read_manifest(text: str) -> dict[str, tuple[str, int]]:
    files = {}
    for line in text.splitlines():
        digest, size, name = line.split("\t")
        path = PurePosixPath(name)
        if path.is_absolute() or ".." in path.parts or "\\" in name or ":" in name:
            sys.exit(f"vm_fetch: unsafe path in the manifest: {name!r}")
        files[name] = (digest.lower(), int(size))
    if not files:
        sys.exit("vm_fetch: the manifest is empty")
    return files


def digest_of(path: Path) -> str:
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def fetch(url: str, dest: Path, min_free_gb: float) -> int:
    # The VM is on the libvirt NAT: never through a proxy.
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(f"{url}/manifest.tsv", timeout=60) as reply:
        manifest = reply.read()
    files = read_manifest(manifest.decode("utf-8-sig"))
    dest.mkdir(parents=True, exist_ok=True)
    for old in dest.rglob("*"):
        if old.is_file() and old.relative_to(dest).as_posix() not in files:
            old.unlink()
    wanted = [
        (name, digest, size)
        for name, (digest, size) in files.items()
        if not ((dest / name).is_file() and digest_of(dest / name) == digest)
    ]
    for name, _, _ in wanted:
        (dest / name).unlink(missing_ok=True)
    total = sum(size for _, _, size in wanted)
    floor = min_free_gb * 1e9
    free = shutil.disk_usage(dest).free
    print(f"vm_fetch: {len(wanted)} of {len(files)} files, {total / 1e9:.1f} GB to copy", end="")
    print(f", {free / 1e9:.1f} GB free", flush=True)
    if free - total < floor:
        print(f"vm_fetch: that leaves under {min_free_gb} GB free; not copying", file=sys.stderr)
        return DISK_LOW
    for name, digest, size in wanted:
        target = dest / name
        target.parent.mkdir(parents=True, exist_ok=True)
        seen, got = hashlib.sha256(), 0
        source = f"{url}/{urllib.parse.quote(name)}"
        with opener.open(source, timeout=120) as reply, target.open("wb") as out:
            while chunk := reply.read(CHUNK):
                # Something else may be filling the disk too.
                if shutil.disk_usage(dest).free - len(chunk) < floor:
                    print(f"vm_fetch: under {min_free_gb} GB free; stopped", file=sys.stderr)
                    target.unlink()
                    return DISK_LOW
                out.write(chunk)
                seen.update(chunk)
                got += len(chunk)
        if got != size or seen.hexdigest() != digest:
            target.unlink()
            sys.exit(f"vm_fetch: {name} arrived damaged ({got} of {size} bytes)")
    (dest / "manifest.tsv").write_bytes(manifest)
    whole = sum(size for _, size in files.values())
    print(f"vm_fetch: {len(files)} files, {whole} bytes, all hashes match")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.partition("\n")[0])
    parser.add_argument("url")
    parser.add_argument("dest", type=Path)
    parser.add_argument("--min-free-gb", type=float, default=12)
    args = parser.parse_args()
    return fetch(args.url.rstrip("/"), args.dest, args.min_free_gb)


if __name__ == "__main__":
    sys.exit(main())
