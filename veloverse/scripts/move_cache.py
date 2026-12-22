#!/usr/bin/env python3
"""Moves ~/.cache/opencycle into ~/.cache/veloverse, by renames only.

    python3 -I scripts/move_cache.py                     # dry run: what it would do
    python3 -I scripts/move_cache.py --apply             # do it, from the host at a quiet moment
    python3 -I scripts/move_cache.py --apply --idle-sessions-ok

~/.cache/veloverse already exists, so the old folder's contents move into it: a folder both have
is merged, and anything else in both is a clash that stops the whole move. Nothing is overwritten
or copied. Absolute links under world_gen/ that point into the old folder become relative ones, and
the old path is left as a link to the new one. An interrupted move is finished by running it again.

--apply refuses while a kanban job, Unreal or a process uses either folder, while kanban sessions
are running (--idle-sessions-ok skips only that), and inside a sandbox, which can't see what the
host's processes hold. A session that holds nothing open in the folders is only found by the
session check, so run it at a quiet moment.

Exit status: 0 done or nothing in the way, 1 a clash, a busy folder or a failed step.
"""

import argparse
import contextlib
import ctypes
import errno
import os
import pwd
import re
import sys

OLD = "opencycle"
NEW = "veloverse"
# Where the absolute links are (world_gen/ride_test and its neighbours).
LINK_ROOT = "world_gen"
# Matched on the program's file name. The packaged game and Unreal's helpers, too.
UNREAL = re.compile(
    r"^(UnrealEditor(-Cmd)?|Veloverse(-Linux-\w+)?|ShaderCompileWorker|CrashReportClient(Editor)?"
    r"|UnrealPak|zenserver)$"
)
AT_FDCWD = -100
RENAME_NOREPLACE = 1


class Refused(Exception):
    """A state the move must not touch."""


def rename_new(src, dst):
    """os.rename that fails, instead of replacing, when dst exists."""
    libc = ctypes.CDLL(None, use_errno=True)
    args = (AT_FDCWD, os.fsencode(src), AT_FDCWD, os.fsencode(dst), RENAME_NOREPLACE)
    if libc.renameat2(*args) != 0:
        code = ctypes.get_errno()
        raise OSError(code, os.strerror(code), src, None, dst)


def real_dir(path):
    return os.path.isdir(path) and not os.path.islink(path)


def under(path, folders):
    return any(path == f or path.startswith(f + "/") for f in folders)


def plan_moves(src, dst, moves, merged, clashes):
    """Fills the renames, the folders to remove once emptied (deepest first) and the clashes."""
    try:
        names = sorted(os.listdir(src))
    except OSError as e:
        clashes.append(f"{src}: can't be read to merge it: {e.strerror}")
        return
    for name in names:
        s, d = os.path.join(src, name), os.path.join(dst, name)
        if not os.path.lexists(d):
            # Changing a folder's parent rewrites its "..", which needs write permission on it.
            if real_dir(s) and not os.access(s, os.W_OK):
                clashes.append(f"{s}: is not writable, so it can't be moved")
            moves.append((s, d))
        elif real_dir(s) and real_dir(d):
            plan_moves(s, d, moves, merged, clashes)
            merged.append(s)
        else:
            clashes.append(f"{s}: {d} already exists")


def plan_links(old, new):
    """[(link, absolute target, relative target)] for links that point into the old folder.

    Looks in both folders, so a move that stopped part way is finished. A link and its target
    keep their places relative to each other, so the relative form holds before and after.
    """
    links = []
    for root in (old, new):
        if os.path.islink(root):
            continue
        for folder, dirs, files in os.walk(os.path.join(root, LINK_ROOT)):
            for name in sorted(dirs + files):
                link = os.path.join(folder, name)
                if not os.path.islink(link):
                    continue
                target = os.readlink(link)
                if not target.startswith(old + "/"):
                    continue
                inside = os.path.relpath(link, root)
                goal = os.path.relpath(os.path.normpath(target), old)
                links.append((link, target, os.path.relpath(goal, os.path.dirname(inside))))
    return links


def mount_table(path):
    """[(device, root within it, mount point)] from a mountinfo file."""

    def unescape(field):
        return re.sub(r"\\([0-7]{3})", lambda m: chr(int(m[1], 8)), field)

    with open(path, errors="surrogateescape") as f:
        rows = [line.split() for line in f]
    return [(r[2], unescape(r[3]), unescape(r[4])) for r in rows]


def fs_location(path, mounts):
    """(device, path within that filesystem) of a path, or None."""
    over = [m for m in mounts if path == m[2] or path.startswith(m[2].rstrip("/") + "/")]
    if not over:
        return None
    # The longest mount point wins; of equals, the last, which covers the others.
    device, root, point = max(reversed(over), key=lambda m: len(m[2]))
    return device, os.path.normpath(os.path.join(root, os.path.relpath(path, point)))


def read(path):
    try:
        with open(path, "rb") as f:
            return f.read()
    except OSError:
        return b""


def ancestors(proc):
    """This process and its parents: their command lines and environment are ours."""
    pids, pid = set(), os.getpid()
    while pid > 1 and pid not in pids:
        pids.add(pid)
        fields = read(f"{proc}/{pid}/stat").rpartition(b")")[2].split()
        pid = int(fields[1]) if len(fields) > 1 else 0
    return pids


def held_paths(entry):
    """The paths a process holds open, or None if it may not be looked at."""
    paths = []
    try:
        fds = os.listdir(f"{entry}/fd")
    except FileNotFoundError:
        return paths
    except OSError:
        return None
    for name in ["cwd", "root", "exe", *(f"fd/{fd}" for fd in fds)]:
        with contextlib.suppress(OSError):
            paths.append(os.readlink(f"{entry}/{name}"))
    for line in read(f"{entry}/maps").splitlines():
        fields = line.split(None, 5)
        if len(fields) == 6:
            paths.append(os.fsdecode(fields[5]))
    return paths


def busy(folders, proc="/proc"):
    """(uses, sessions, unseen): why the folders are in use, the running kanban sessions, and
    how many of this user's processes could not be looked into."""
    uses, sessions, unseen = [], [], 0
    mine = ancestors(proc)
    try:
        own = mount_table(f"{proc}/self/mountinfo")
    except OSError:
        own = []
    places = [loc for loc in (fs_location(f, own) for f in folders) if loc]
    for pid in sorted(int(n) for n in os.listdir(proc) if n.isdigit()):
        entry = f"{proc}/{pid}"
        argv = [os.fsdecode(a) for a in read(f"{entry}/cmdline").split(b"\0") if a]
        if not argv:
            continue  # exited, or a kernel thread
        name = os.path.basename(argv[0])
        who = f"pid {pid} ({name})"
        why = []
        if UNREAL.match(name):
            why.append("is Unreal")
        if pid not in mine:
            env = dict(e.split(b"=", 1) for e in read(f"{entry}/environ").split(b"\0") if b"=" in e)
            if b"KANBAN_JOB_ID" in env:
                why.append(f"belongs to kanban job {os.fsdecode(env[b'KANBAN_JOB_ID'])}")
            if b"KANBAN_SESSION_ID" in env:
                sessions.append(os.fsdecode(env[b"KANBAN_SESSION_ID"]))
            # The path alone or after "key=", as in virtiofsd's and docker's options; not a
            # mention inside a longer text such as a prompt.
            if any(under(part, folders) for a in argv for part in re.split(r"[=,:]", a)):
                why.append("names it on its command line")
        if pid != os.getpid():
            paths = held_paths(entry)
            if paths is None:
                with contextlib.suppress(OSError):
                    unseen += os.stat(entry).st_uid == os.getuid()
            else:
                held = next((p for p in paths if under(p, folders)), None)
                if held:
                    why.append(f"holds {held}")
        # Containers and vv bind the folder elsewhere, so their paths don't name it.
        try:
            mounts = mount_table(f"{entry}/mountinfo")
        except OSError:
            mounts = []
        for device, root, point in mounts:
            if any(device == d and under(root, [p]) for d, p in places):
                why.append(f"has it mounted at {point}")
                break
        if why:
            uses.append(f"{who} {', '.join(why)}")
    return uses, sorted(set(sessions)), unseen


def in_sandbox():
    """Whether this is a user namespace other than the host's, or vv."""
    fields = read("/proc/self/uid_map").split()
    return fields[:3] != [b"0", b"0", b"4294967295"] or "VV_SANDBOX" in os.environ


def inspect(old, new):
    """(moves, merged, links, clashes, link the old path): everything the move would do."""
    moves, merged, clashes = [], [], []
    if os.path.lexists(new) and not real_dir(new):
        raise Refused(f"{new} is not a folder")
    if os.path.islink(old):
        if not (os.path.isdir(new) and os.path.realpath(old) == os.path.realpath(new)):
            raise Refused(f"{old} is a link to {os.readlink(old)}, not to {new}")
        return moves, merged, plan_links(old, new), clashes, False
    if not os.path.exists(old):
        if not os.path.isdir(new):
            raise Refused(f"neither {old} nor {new} exists")
        return moves, merged, plan_links(old, new), clashes, True
    if not real_dir(old):
        raise Refused(f"{old} is not a folder")
    device = os.stat(os.path.dirname(old)).st_dev
    for folder in (old, new):
        if os.path.exists(folder) and os.stat(folder).st_dev != device:
            raise Refused(f"{folder} is on another filesystem; renames can't cross it")
    if os.path.exists("/proc/self/mountinfo"):
        for _, _, point in mount_table("/proc/self/mountinfo"):
            if under(point, [old, new]):
                raise Refused(f"{point} is a mount point; unmount it first")
    if os.path.isdir(new):
        plan_moves(old, new, moves, merged, clashes)
    else:
        moves.append((old, new))
    return moves, merged, plan_links(old, new), clashes, True


def apply_move(old, moves, merged, links, add_link):
    for link, _, relative in links:
        temp = f"{link}.move-cache"
        os.symlink(relative, temp)  # fails if something is there
        os.replace(temp, link)  # replaces the link itself, never what it points to
    for src, dst in moves:
        rename_new(src, dst)
    for folder in merged:
        os.rmdir(folder)
    if add_link:
        if real_dir(old):
            os.rmdir(old)  # fails if something was written there meanwhile: run again
        os.symlink(NEW, old)


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--apply", action="store_true", help="move; without it, only list")
    parser.add_argument("--idle-sessions-ok", action="store_true")
    parser.add_argument("--verbose", action="store_true", help="list every link")
    parser.add_argument("--home", help="the home folder whose .cache to move (for tests)")
    parser.add_argument("--proc", default="/proc", help=argparse.SUPPRESS)
    ns = parser.parse_args(argv)
    real_home = os.path.realpath(pwd.getpwuid(os.getuid()).pw_dir)
    home = os.path.realpath(ns.home or real_home)
    cache = os.path.realpath(os.path.join(home, ".cache"))
    old, new = os.path.join(cache, OLD), os.path.join(cache, NEW)
    # Links and processes may spell it through a linked home or .cache.
    spelled = os.path.join(os.path.abspath(ns.home or real_home), ".cache")
    folders = sorted({old, new, os.path.join(spelled, OLD), os.path.join(spelled, NEW)})

    try:
        moves, merged, links, clashes, add_link = inspect(old, new)
    except (Refused, OSError) as e:
        print(f"refused: {e}", file=sys.stderr)
        return 1

    verb = "moving" if ns.apply else "would"
    print(f"{old} -> {new}")
    for src, dst in moves:
        print(f"{verb} rename {os.path.relpath(src, cache)} -> {os.path.relpath(dst, cache)}")
    for folder in merged:
        print(f"{verb} remove the emptied {os.path.relpath(folder, cache)}")
    if links:
        by_folder = {}
        for link, target, relative in links:
            by_folder.setdefault(os.path.dirname(link), []).append((link, target, relative))
        for folder, found in sorted(by_folder.items()):
            print(f"{verb} make {len(found)} links relative in {os.path.relpath(folder, cache)}")
            for link, target, relative in found if ns.verbose else found[:1]:
                print(f"    {os.path.basename(link)}: {target} -> {relative}")
    if add_link:
        print(f"{verb} link {OLD} -> {NEW}")
    if not (moves or links or add_link):
        print("already moved; nothing to do")
        return 0
    print(f"{len(moves)} renames, {len(links)} links, {len(clashes)} clashes")
    for clash in clashes:
        print(f"CLASH {clash}", file=sys.stderr)

    uses, sessions, unseen = busy(folders, ns.proc)
    for use in uses:
        print(f"in use: {use}")
    if sessions:
        print(f"{len(sessions)} kanban sessions running: {' '.join(sessions)}")
    if unseen:
        print(f"could not look into {unseen} of your processes")
    sandbox = ns.proc == "/proc" and home == real_home and in_sandbox()
    if sandbox:
        print("in a sandbox: processes on the host may use the folders unseen")

    if not ns.apply:
        print("dry run: nothing changed")
        return 1 if clashes else 0
    reasons = []
    if clashes:
        reasons.append("there are clashes")
    if uses:
        reasons.append("the folders are in use")
    if sessions and not ns.idle_sessions_ok:
        reasons.append("kanban sessions are running (--idle-sessions-ok if they are idle)")
    if sandbox:
        reasons.append("this is a sandbox; run it on the host")
    if reasons:
        print(f"refused: {'; '.join(reasons)}. Nothing changed.", file=sys.stderr)
        return 1
    try:
        apply_move(old, moves, merged, links, add_link)
    except OSError as e:
        hint = "it exists" if e.errno in (errno.EEXIST, errno.ENOTEMPTY) else e.strerror
        print(f"failed: {e.filename}: {hint}. Fix that and run it again.", file=sys.stderr)
        return 1
    print("moved")
    return 0


if __name__ == "__main__":
    sys.exit(main())
