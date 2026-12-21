#!/usr/bin/env python3
"""The one "is an editor running?" check. One Unreal runs at a time, so a launch script asks here
first: it waits for an editor that is closing, then names the process holding the slot and fails.
It never signals anything.

    python3 scripts/editor_slot.py [--wait SECONDS] [--also NAME] [--quiet]

Exit 0 when the slot is free, 1 when it is still held. The wait is OC_SLOT_WAIT seconds (default
120). --also counts another program as holding the slot (the packaged game).
"""

import argparse
import os
import sys
import time

# Matched on argv[0], not `pgrep -x`: that sees 15 characters, so "UnrealEditor-Cmd" never matched.
# OC_EDITOR_NAMES is for tests, which must not see a real editor.
NAMES = tuple((os.environ.get("OC_EDITOR_NAMES") or "UnrealEditor,UnrealEditor-Cmd").split(","))
WAIT = 120.0


def _read(pid, name):
    try:
        with open(f"/proc/{pid}/{name}", "rb") as f:
            return f.read()
    except OSError:
        return b""


def _stat(pid):
    """The fields of /proc/PID/stat after the command name: state, ppid, pgrp, session, ..."""
    return _read(pid, "stat").rpartition(b")")[2].split()


def session_of(pid):
    """The process's session id, or None if it has exited (a zombie has)."""
    fields = _stat(pid)
    return int(fields[3]) if len(fields) > 3 and fields[0] != b"Z" else None


def editor_pids(also=()):
    names = {os.fsencode(n) for n in (*NAMES, *also)}
    pids = []
    for entry in os.listdir("/proc"):
        if entry.isdigit() and int(entry) != os.getpid():
            argv0 = _read(entry, "cmdline").split(b"\0")[0]
            if os.path.basename(argv0) in names:
                pids.append(int(entry))
    return sorted(pids)


def describe(pid):
    """'pid 12 (kanban job 198, up 340 s): UnrealEditor ...', as much as /proc lets us read."""
    about = []
    for item in _read(pid, "environ").split(b"\0"):
        if item.startswith(b"KANBAN_JOB_ID="):
            about.append(f"kanban job {item.split(b'=', 1)[1].decode(errors='replace')}")
    fields = _stat(pid)
    if len(fields) > 19:
        with open("/proc/uptime") as f:
            uptime = float(f.read().split()[0])
        about.append(f"up {uptime - int(fields[19]) / os.sysconf('SC_CLK_TCK'):.0f} s")
    command = _read(pid, "cmdline").replace(b"\0", b" ").decode(errors="replace").strip()
    return f"pid {pid}{f' ({", ".join(about)})' if about else ''}: {command[:200] or '(exited)'}"


def slot_wait():
    return float(os.environ.get("OC_SLOT_WAIT") or WAIT)


def wait_free(limit=None, probe=editor_pids, poll=1.0):
    """Waits up to `limit` seconds for `probe` to find no process. Returns those still there."""
    limit = slot_wait() if limit is None else limit
    pids = probe()
    if pids and limit > 0:
        print(f"waiting up to {limit:.0f} s for the editor to close:", flush=True)
        for pid in pids:
            print(f"  {describe(pid)}", flush=True)
    deadline = time.monotonic() + limit
    while pids and time.monotonic() < deadline:
        time.sleep(min(poll, max(0.0, deadline - time.monotonic())))
        pids = probe()
    return pids


def busy_message(pids, waited):
    holders = "\n".join(f"  {describe(pid)}" for pid in pids)
    return (
        f"An editor is running (still there after {waited:.0f} s). Holding the slot:\n{holders}\n"
        "Not starting another, and not stopping it: let it finish, or its owner stops it "
        "(`oc.py stop` for a warm editor)."
    )


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--wait", type=float, default=None)
    parser.add_argument("--also", action="append", default=[])
    parser.add_argument("--quiet", action="store_true")
    ns = parser.parse_args(argv)
    limit = slot_wait() if ns.wait is None else ns.wait
    pids = wait_free(0 if ns.quiet else limit, lambda: editor_pids(ns.also))
    if pids and not ns.quiet:
        print(busy_message(pids, limit), file=sys.stderr)
    return 1 if pids else 0


if __name__ == "__main__":
    sys.exit(main())
