#!/usr/bin/env python3
"""Which source the editor's C++ library was built from. All worktrees share one Binaries folder,
so a launch script asks before it starts Unreal (ue_env.sh's ue_library, which rebuilds on a
mismatch). source_stamp.sh records who last *started* a build, for the build's sake; this records
what the last *successful* one produced.

    library_stamp.py source PROJECT         print the hash of PROJECT's C++ source
    library_stamp.py record PROJECT HASH    after a successful build of the source with HASH
    library_stamp.py check PROJECT          exit 0 when the library is this source's, else say why

The record holds the libraries' sizes and times too, so a build that didn't write one (an older
branch's scripts, package.sh, a half-finished link) leaves it not matching.
"""

import hashlib
import json
import os
import pathlib
import subprocess
import sys


def stamp_path(proj):
    return pathlib.Path(proj) / "Intermediate" / "library_stamp.json"


def source_hash(proj):
    """Over the content, not the checkout: worktrees with the same C++ share one library."""
    proj = pathlib.Path(proj)
    files = [proj / "Veloverse.uproject"]
    for folder, _, names in os.walk(proj / "Source", followlinks=True):
        files += [pathlib.Path(folder) / name for name in names]
    digest = hashlib.sha256()
    for path in sorted(files):
        data = path.read_bytes()
        digest.update(f"{path.relative_to(proj)}\0{len(data)}\0".encode() + data)
    return digest.hexdigest()


def libraries(proj):
    found = sorted((pathlib.Path(proj) / "Binaries/Linux").glob("libUnrealEditor-Veloverse*.so"))
    return [[p.name, p.stat().st_size, p.stat().st_mtime_ns] for p in found]


def checkout():
    """This checkout's host path (in vv every checkout is /workspace)."""
    here = pathlib.Path(__file__).resolve().parents[2]
    return os.environ.get("VV_WORKSPACE") or str(here)


def branch_of(path):
    """'branch NAME (PATH)', as far as git can tell."""
    got = subprocess.run(
        ["git", "-C", path, "rev-parse", "--abbrev-ref", "HEAD"], capture_output=True, text=True
    )
    name = got.stdout.strip() if got.returncode == 0 else "unknown"
    return f"branch {name} ({path})"


def record(proj, source):
    stamp = stamp_path(proj)
    stamp.parent.mkdir(parents=True, exist_ok=True)
    stamp.write_text(
        json.dumps({"source": source, "libraries": libraries(proj), "checkout": checkout()})
    )


def mismatch(proj):
    """None when the library was built from PROJECT's source, else why not."""
    now = libraries(proj)
    try:
        last = json.loads(stamp_path(proj).read_text())
    except (OSError, ValueError):
        last = {}
    if now and last.get("libraries") == now:
        if last.get("source") == source_hash(proj):
            return None
        built = branch_of(last.get("checkout", "?"))
    else:
        # Built by something that records nothing: source_stamp.sh still knows who started it.
        try:
            starter = (stamp_path(proj).parent / "source_stamp").read_text().splitlines()[0]
            built = branch_of(starter)
        except (OSError, IndexError):
            built = "an unknown branch"
    if not now:
        return f"there is no editor library yet; this is {branch_of(checkout())}"
    return (
        f"the editor library was built by {built}, not from the source of {branch_of(checkout())}"
    )


def main(argv):
    match argv:
        case ["source", proj]:
            print(source_hash(proj))
        case ["record", proj, source]:
            record(proj, source)
        case ["check", proj]:
            why = mismatch(proj)
            if why:
                print(why)
                return 1
        case _:
            print(__doc__, file=sys.stderr)
            return 2
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
