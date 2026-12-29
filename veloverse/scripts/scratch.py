"""Shared scratch output layout and cleanup for renders, captures and probes.

Scratch output (viewport stills, test-level stills, ride frames, trailer clips, probes) goes to
one shared root outside every git worktree, under a directory keyed by ticket:

    ${OC_SCRATCH_ROOT:-/workspace/ue/scratch}/<ticket>/<area>/...

OC_STILLS / OC_OUT still override an explicit output path, so existing review commands and
hand-picked still folders keep working. Committed review stills stay in veloverse/out/.

Environment:
    OC_SCRATCH_ROOT             shared root (/workspace/ue/scratch or host cache/scratch)
    OC_SCRATCH_TICKET           ticket key (default: current git branch's last path part)
    OC_SCRATCH_MAX_GB           cap for the whole shared root (default 5)
    OC_SCRATCH_MAX_BYTES        cap in bytes, overrides OC_SCRATCH_MAX_GB
    OC_SCRATCH_MAX_AGE_DAYS     delete scratch files older than this (default 7)

A file that arrived less than 24 hours ago is never deleted, whatever the limits say, and nor is
anything in a ticket folder holding a keep marker (`touch <root>/<ticket>/.keep`). When that
leaves the root over its cap, cleanup warns on stderr, naming the largest ticket folders.

Cleanup only ever unlinks regular files under the shared root, walking no symlinks, skipping
.git and files tracked by git, removing files past the age limit first and then the oldest
files until the cap is met, subject to the 24-hour floor and keep markers above. A file's age is
judged by when it arrived in scratch: the newer of its mtime and ctime, so a freshly copied
backup with an old mtime is not pruned at once.
"""

from __future__ import annotations

import os
import re
import stat
import subprocess
import sys
import time

from cache_dir import ue_dir

WORKSPACE_UE = "/workspace/ue"
DEFAULT_MAX_GB = 5.0
DEFAULT_MAX_AGE_DAYS = 7.0
# Captures can wait over an hour for Unreal, so younger files may still be another ticket's inputs.
MIN_AGE_SECONDS = 86400.0
KEEP_MARKER = ".keep"
TICKET_ENVS = ("OC_SCRATCH_TICKET", "KANBAN_TICKET", "KANBAN_TICKET_SLUG", "OC_TICKET")


def _env(environ):
    return os.environ if environ is None else environ


def sanitize_ticket(text):
    """A filesystem-safe, single-component ticket key (never empty, never '.' or '..')."""
    text = str(text or "").strip()
    text = re.sub(r"[^A-Za-z0-9._-]+", "-", text)
    text = text.strip(".-_")
    while ".." in text:
        text = text.replace("..", "-")
    text = text[:100].strip(".-_")
    return text or "default"


def _git_env():
    # Pre-commit hooks and some shells set GIT_DIR/GIT_WORK_TREE for the outer repo; keep git
    # commands for the scratch root looking only at that directory.
    return {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}


def _git_branch(cwd):
    try:
        got = subprocess.run(
            ["git", "-C", cwd or os.getcwd(), "rev-parse", "--abbrev-ref", "HEAD"],
            capture_output=True,
            text=True,
            timeout=5,
            check=False,
            env=_git_env(),
        )
    except (OSError, subprocess.SubprocessError):
        return ""
    branch = got.stdout.strip() if got.returncode == 0 else ""
    return "" if branch in ("", "HEAD") else branch


def current_ticket(environ=None, cwd=None):
    """The ticket key for scratch: env first, then the current git branch's ticket slug."""
    env = _env(environ)
    for name in TICKET_ENVS:
        value = env.get(name)
        if value and str(value).strip():
            return sanitize_ticket(value)
    branch = _git_branch(cwd)
    if branch:
        # Branches are usually ticket/<slug> or kanban/<project>/<slug>; key on the slug.
        return sanitize_ticket(branch.rsplit("/", 1)[-1])
    return "default"


def scratch_root(environ=None):
    """The shared scratch root: OC_SCRATCH_ROOT, or the default outside any worktree."""
    env = _env(environ)
    root = env.get("OC_SCRATCH_ROOT")
    if not root:
        # vv binds the host's Unreal cache here; on the host use its real path.
        base = WORKSPACE_UE if os.path.isdir(WORKSPACE_UE) else ue_dir(env.get("HOME"))
        root = os.path.join(base, "scratch")
    return os.path.abspath(os.path.expanduser(root))


def _inside(root, path):
    root = os.path.abspath(root)
    path = os.path.abspath(path)
    try:
        return os.path.commonpath([root, path]) == root
    except ValueError:
        return False


def scratch_path(*parts, root=None, ticket=None, environ=None, cwd=None):
    """A scratch path `<root>/<ticket>/<parts...>`, refusing escapes outside the shared root."""
    env = _env(environ)
    base = os.path.abspath(os.path.expanduser(root)) if root else scratch_root(env)
    key = sanitize_ticket(ticket) if ticket is not None else current_ticket(env, cwd)
    ticket_dir = os.path.join(base, key)
    path = os.path.abspath(os.path.join(ticket_dir, *[str(p) for p in parts if str(p)]))
    if not _inside(ticket_dir, path):
        raise ValueError(f"scratch path {path!r} escapes the ticket directory {ticket_dir!r}")
    return path


def stills_dir(explicit=None, name="stills", environ=None, cwd=None):
    """Resolve a stills output directory: explicit/OC_STILLS wins, else shared scratch."""
    env = _env(environ)
    chosen = explicit or env.get("OC_STILLS")
    if chosen:
        return os.path.abspath(os.path.expanduser(chosen))
    return scratch_path(name, environ=env, cwd=cwd)


def _float_env(env, name, default):
    raw = env.get(name)
    if raw is None or str(raw).strip() == "":
        return default
    try:
        return float(raw)
    except ValueError:
        return default


def scratch_limits(environ=None):
    """(max_bytes, max_age_days) from the environment, with defaults."""
    env = _env(environ)
    max_bytes = env.get("OC_SCRATCH_MAX_BYTES")
    if max_bytes is not None and str(max_bytes).strip() != "":
        try:
            cap = int(float(max_bytes))
        except ValueError:
            cap = int(DEFAULT_MAX_GB * 1024**3)
    else:
        cap = int(_float_env(env, "OC_SCRATCH_MAX_GB", DEFAULT_MAX_GB) * 1024**3)
    age = _float_env(env, "OC_SCRATCH_MAX_AGE_DAYS", DEFAULT_MAX_AGE_DAYS)
    return cap, age


def _tracked_files(root):
    """Real paths of git-tracked files under ROOT, or an empty set when ROOT is not in git."""
    try:
        top_run = subprocess.run(
            ["git", "-C", root, "rev-parse", "--show-toplevel"],
            capture_output=True,
            text=True,
            timeout=5,
            check=False,
            env=_git_env(),
        )
    except (OSError, subprocess.SubprocessError):
        return set()
    if top_run.returncode != 0 or not top_run.stdout.strip():
        return set()
    top = os.path.realpath(top_run.stdout.strip())
    try:
        listed = subprocess.run(
            ["git", "-C", root, "ls-files", "-z", "--", "."],
            capture_output=True,
            timeout=15,
            check=False,
            env=_git_env(),
        )
    except (OSError, subprocess.SubprocessError):
        return set()
    if listed.returncode != 0:
        return set()
    tracked = set()
    for raw in listed.stdout.split(b"\0"):
        if not raw:
            continue
        rel = raw.decode("utf-8", "surrogateescape")
        # ls-files run in a subdirectory prints paths relative to that directory.
        tracked.add(os.path.realpath(os.path.join(root, rel)))
        tracked.add(os.path.realpath(os.path.join(top, rel)))
    return tracked


def _scratch_files(root):
    """Regular, untracked files under ROOT as (path, size, arrived); never follows symlinks.

    The arrival time is the newer of mtime and ctime: copying a file with cp -a keeps its old
    mtime, but ctime moves to now.
    """
    tracked = _tracked_files(root)
    files = []
    for dirpath, dirnames, filenames in os.walk(root, followlinks=False):
        kept_dirs = []
        for name in dirnames:
            full = os.path.join(dirpath, name)
            if name == ".git" or os.path.islink(full):
                continue
            if not _inside(root, os.path.realpath(full)):
                continue
            kept_dirs.append(name)
        dirnames[:] = kept_dirs
        for name in filenames:
            path = os.path.join(dirpath, name)
            try:
                info = os.lstat(path)
            except OSError:
                continue
            if not stat.S_ISREG(info.st_mode):
                continue
            real = os.path.realpath(path)
            if not _inside(root, real) or real in tracked:
                continue
            arrived = max(info.st_mtime, info.st_ctime)
            files.append((path, info.st_size, arrived))
    return files


def _ticket_of(root, path):
    """The ticket folder under ROOT that holds PATH, or "" for a file in ROOT itself."""
    parts = os.path.relpath(path, root).split(os.sep)
    return parts[0] if len(parts) > 1 else ""


def _kept(root, ticket):
    return bool(ticket) and os.path.lexists(os.path.join(root, ticket, KEEP_MARKER))


def _warn_over_cap(root, total, cap, files):
    """Say on stderr that ROOT stays over CAP, and which folders hold the most."""
    sizes = {}
    for path, size, _arrived in files:
        ticket = _ticket_of(root, path)
        sizes[ticket] = sizes.get(ticket, 0) + size
    gib = 1024**3
    print(
        f"scratch: WARNING: {root} stays at {total / gib:.2f} GiB, over its {cap / gib:.2f} GiB "
        f"cap: files under 24 hours old and folders with a {KEEP_MARKER} marker are not deleted. "
        "Largest ticket folders:",
        file=sys.stderr,
    )
    for ticket, size in sorted(sizes.items(), key=lambda item: (-item[1], item[0]))[:5]:
        kept = f" ({KEEP_MARKER})" if _kept(root, ticket) else ""
        name = ticket or "(files in the root)"
        print(f"scratch:   {size / gib:.2f} GiB  {name}{kept}", file=sys.stderr)


def prune_scratch(
    root=None,
    max_bytes=None,
    max_age_days=None,
    now=None,
    dry_run=False,
    environ=None,
):
    """Delete old/over-cap scratch files under ROOT, oldest first. Returns the deleted paths.

    Only regular, untracked files inside ROOT are ever unlinked. Files older than
    max_age_days go first; if the remaining total still exceeds max_bytes, the oldest files go
    until it fits. Symlinks, .git and files tracked by git are never touched, nor are files that
    arrived less than 24 hours ago or ticket folders with a keep marker; if those hold the root
    over the cap, that is reported on stderr.
    """
    env = _env(environ)
    root_arg = root if root is not None else scratch_root(env)
    root_real = os.path.realpath(os.path.abspath(os.path.expanduser(root_arg)))
    if not os.path.isdir(root_real):
        return []
    if root_real == os.path.dirname(root_real):
        raise ValueError(f"refusing to prune filesystem root {root_real!r}")
    if root_real == os.path.realpath(os.path.expanduser("~")):
        raise ValueError(f"refusing to prune home directory {root_real!r}")
    cap_default, age_default = scratch_limits(env)
    cap = cap_default if max_bytes is None else max(0, int(max_bytes))
    age_days = age_default if max_age_days is None else float(max_age_days)
    now = time.time() if now is None else float(now)

    files = _scratch_files(root_real)
    deleted = []

    def remove(entry):
        path, _size, _arrived = entry
        real = os.path.realpath(path)
        if not _inside(root_real, real) or real == root_real:
            return False
        try:
            info = os.lstat(path)
        except OSError:
            return False
        if not stat.S_ISREG(info.st_mode):
            return False
        # Judged from this lstat, so a file rewritten since the scan counts as fresh.
        if max(info.st_mtime, info.st_ctime) > now - MIN_AGE_SECONDS:
            return False
        if _kept(root_real, _ticket_of(root_real, path)):
            return False
        if not dry_run:
            try:
                os.unlink(path)
            except OSError:
                return False
        deleted.append(path)
        return True

    # Age first: files past the age limit are removed regardless of the cap.
    remaining = []
    if age_days >= 0:
        cutoff = now - age_days * 86400.0
        for entry in sorted(files, key=lambda f: (f[2], f[0])):
            if entry[2] < cutoff:
                if not remove(entry):
                    remaining.append(entry)
            else:
                remaining.append(entry)
    else:
        remaining = list(files)

    # Then the cap: oldest first until the total is within the size limit.
    total = sum(size for _path, size, _arrived in remaining)
    if cap >= 0 and total > cap:
        for entry in sorted(remaining, key=lambda f: (f[2], f[0])):
            if total <= cap:
                break
            if remove(entry):
                total -= entry[1]

    if cap >= 0 and total > cap:
        gone = set(deleted)
        _warn_over_cap(root_real, total, cap, [f for f in remaining if f[0] not in gone])

    return deleted


def main(argv=None):
    argv = list(sys.argv[1:] if argv is None else argv)
    if not argv or argv[0] in ("-h", "--help"):
        print(__doc__.strip())
        return 0
    cmd = argv[0]
    if cmd == "root":
        print(scratch_root())
    elif cmd == "ticket":
        print(current_ticket())
    elif cmd == "path":
        print(scratch_path(*argv[1:]))
    elif cmd in ("prune", "gc"):
        dry = "--dry-run" in argv[1:]
        removed = prune_scratch(dry_run=dry)
        verb = "would remove" if dry else "removed"
        print(f"scratch: {verb} {len(removed)} file(s)")
        for path in removed:
            print(path)
    else:
        print(f"unknown command {cmd!r}; use root|ticket|path|prune", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
