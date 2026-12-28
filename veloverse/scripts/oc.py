#!/usr/bin/env python3
"""The one entry point to the climb's Unreal pipeline. Synchronous: it returns only when the work
is done, failed, crashed, or a hard timeout passed, and says which, in the last line.

    python3 scripts/oc.py status
    python3 scripts/oc.py look --tint Dirt=0.58,0.6,0.63 [--grey Dirt=0.8] [--shots road_50]
    python3 scripts/oc.py stills [--shots road_08,hairpin_above]
    python3 scripts/oc.py rebuild-ground [--no-stills] [--rebuild-grass]
    python3 scripts/oc.py ride-track
    python3 scripts/oc.py road-look
    python3 scripts/oc.py wait JOB | log [N] | restart | stop
    python3 scripts/oc.py route-regions [KEY] [--src DIR]
    python3 scripts/oc.py job-end [--wait SECONDS] [--after PID] [--run MARKER]

It makes sure one supervised warm editor is up (oc_supervisor.sh runs oc_server.py in it; a second
Unreal is never started), writes a job file, and polls for the result. No log watcher to forget.
Exit status: 0 done, 1 failed (traceback printed), 2 crashed (log tail printed), 3 timed out (the
job is NOT cancelled: `oc.py wait JOB` resumes), 4 no usable editor.

--timeout is the limit in seconds for waiting on the job (default 360), --boot-timeout for the
editor to start (default 600). job-end (run by job_run.sh after a kanban job's command) stops the
editor and any game or commandlet that job_run invocation started, identified by its own
VV_JOB_RUN marker, and waits for them to exit. rebuild-ground is two jobs, each with its own
limit: the rebuild, on an editor restarted onto the empty map, then stills (the first opening of
the level after a rebuild compiles the landscape's shaders, which can take minutes).
"""

import argparse
import collections
import contextlib
import fcntl
import importlib.util
import json
import os
import pathlib
import re
import shlex
import shutil
import signal
import subprocess
import sys
import time

import cache_dir
import editor_slot
import make_sound_field
import oc_map
import route_regions
import scratch
import vulkan_recovery

# Shared scratch helpers, re-exported here so callers and tests can reach them through oc.py.
scratch_root = scratch.scratch_root
scratch_ticket = scratch.current_ticket
scratch_path = scratch.scratch_path
stills_dir = scratch.stills_dir
prune_scratch = scratch.prune_scratch
prune_scratch_now = scratch.prune_scratch

DEFAULT_DIR = "/workspace/ue/out/oc"
DIR = os.environ.get("OC_DIR") or DEFAULT_DIR
JOBS = f"{DIR}/jobs"
STATE = f"{DIR}/state.json"
OWNER = f"{DIR}/supervisor.owner"
LOG = f"{DIR}/editor.log"
SUPERVISOR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "oc_supervisor.sh")
OK, FAILED, CRASHED, TIMEOUT, NO_EDITOR = 0, 1, 2, 3, 4
# A stale heartbeat is only a hint in the timeout message: long job steps pump frames themselves
# and can leave the slate tick (and its heartbeat) minutes old while the editor works normally.
HEARTBEAT_STALE = 120.0
# Only a heartbeat this old can mean the editor is actually frozen, so only this triggers a kill.
FROZEN_KILL = 600.0
# How long a frozen editor gets to exit after SIGTERM before SIGKILL.
KILL_WAIT = float(os.environ.get("OC_KILL_WAIT") or 20.0)
# How long job-end waits for the editor to close by itself. A teardown that hangs takes ue_run.sh
# a minute or two to kill.
JOB_END_WAIT = 300.0
# How long processes the job launched directly (a game from ride_test.sh) get after SIGTERM before
# job-end sends SIGKILL.
JOB_KILL_WAIT = float(os.environ.get("OC_JOB_KILL_WAIT") or 5.0)
# The environment marker job_run.sh gives one invocation's command, distinct from KANBAN_JOB_ID
# (which everything in the job shares). job-end stops only processes carrying that invocation's
# marker, so a sibling vv call, a tee or a nested run's watcher is never mistaken for its own.
JOB_RUN_ENV = "VV_JOB_RUN"
# What in a log tail says why an editor died. (r.GPUCrashDebugging is a config line, not a crash.)
CRASH_WORDS = re.compile(
    r"Fatal error|DEVICE_LOST|VkResult\s*=\s*-4|vkQueueSubmit|SIGSEGV|signal 11"
    r"|Assertion failed|Ensure condition|out of memory"
    r"|Killed|VK_ERROR|GPU crash|double free|Unhandled Exception",
    re.IGNORECASE,
)


def say(message):
    print(message, flush=True)


# --- pure helpers (tested in test_oc.py) -----------------------------------------------------


def parse_tint(text):
    """'Dirt=0.58,0.6,0.63' -> ('Dirt', [0.58, 0.6, 0.63])."""
    name, sep, rgb = text.rpartition("=")
    try:
        values = [float(v) for v in rgb.split(",")]
    except ValueError:
        values = []
    if not sep or not name.strip() or len(values) != 3:
        raise ValueError(f"tint {text!r}: expected NAME=R,G,B, e.g. Dirt=0.58,0.6,0.63")
    return name.strip(), values


def parse_grey(text):
    """'Dirt=0.8' -> ('Dirt', 0.8): how far that surface's colour goes to grey, 0 to 1."""
    name, sep, amount = text.rpartition("=")
    try:
        value = float(amount)
    except ValueError:
        value = -1.0
    if not sep or not name.strip() or not 0.0 <= value <= 1.0:
        raise ValueError(f"grey {text!r}: expected NAME=F with F from 0 to 1, e.g. Dirt=0.8")
    return name.strip(), value


def clean_log(raw):
    """Log text from bytes: NUL bytes removed (the editor log holds them), undecodable bytes
    replaced, and the r.GPUCrashDebugging config lines (a false 'crash' match) dropped."""
    text = raw.replace(b"\0", b"").decode("utf-8", errors="replace")
    return [line for line in text.splitlines() if "r.GPUCrash" not in line]


def crash_lines(lines):
    return [line for line in lines if CRASH_WORDS.search(line)]


def job_status(names, jid):
    """queued, running, done, failed, crashed or None, from the file names in the jobs folder."""
    for status, suffix in (
        ("done", "done"),
        ("failed", "failed"),
        ("crashed", "crashed"),
        ("running", "running"),
        ("queued", "json"),
    ):
        if f"{jid}.{suffix}" in names:
            return status
    return None


# --- the editor ------------------------------------------------------------------------------


def tail(path, count=60):
    try:
        with open(path, "rb") as f:
            f.seek(0, os.SEEK_END)
            f.seek(max(0, f.tell() - 400_000))
            return clean_log(f.read())[-count:]
    except OSError:
        return []


def editor_pids():
    return editor_slot.editor_pids()


def read_state():
    try:
        with open(STATE) as f:
            return json.load(f)
    except (OSError, ValueError):
        return None


def our_server(pids):
    """The heartbeat of our server if it belongs to a live editor, else None."""
    state = read_state()
    return state if state and state.get("pid") in pids else None


def supervisor_running():
    os.makedirs(DIR, exist_ok=True)
    with open(f"{DIR}/supervisor.lock", "a") as f:
        try:
            fcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            return True
        return False


def current_namespace(environ=None):
    """The worktree/workspace this job belongs to, stable across jobs from the same checkout.

    vv binds VV_WORKSPACE at /workspace, so /workspace itself looks identical from every job.
    VV_WORKSPACE is the host path of the worktree that owns the sandbox; outside vv fall back to
    the checkout containing this script."""
    env = os.environ if environ is None else environ
    workspace = env.get("VV_WORKSPACE")
    if workspace:
        return os.path.realpath(workspace)
    repo = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    return os.path.realpath(repo)


def write_supervisor_owner():
    os.makedirs(DIR, exist_ok=True)
    tmp = f"{OWNER}.tmp"
    with open(tmp, "w") as f:
        f.write(current_namespace() + "\n")
    os.chmod(tmp, 0o666)
    os.replace(tmp, OWNER)


def read_supervisor_owner():
    try:
        with open(OWNER) as f:
            return f.read().strip()
    except OSError:
        return None


def clear_stale_jobs():
    """Drop queued job files left by a dead client, and temp files, before an editor runs them."""
    try:
        names = os.listdir(JOBS)
    except OSError:
        return []
    removed = []
    for name in names:
        if not name.endswith((".json", ".tmp")):
            continue
        path = f"{JOBS}/{name}"
        try:
            os.remove(path)
        except FileNotFoundError:
            continue
        removed.append(name)
    return removed


# The level a run works on. The supervisor keeps the environment it was started with, so these
# reach the editor through a file it sources before each start: set them on the command that
# restarts (`OC_SRC=... oc.py restart`), and a restart without them goes back to the hero.
LEVEL_ENV = (
    "OC_SRC",
    "OC_LEVEL",
    "OC_STILLS",
    "OC_PATH",
    "OC_SCRATCH_ROOT",
    "OC_SCRATCH_TICKET",
)


def write_level_env():
    os.makedirs(DIR, exist_ok=True)
    with open(f"{DIR}/level.env", "w") as f:
        for k in LEVEL_ENV:
            if os.environ.get(k):
                v = os.environ[k]
                # Paths absolute: the editor runs from Engine/Binaries/Linux (g3e_expo, 24 Nov).
                v = os.path.abspath(v) if k in ("OC_SRC", "OC_STILLS", "OC_SCRATCH_ROOT") else v
                f.write(f"{k}={shlex.quote(v)}\n")
    os.chmod(f"{DIR}/level.env", 0o666)
    # Said at every start: a stale or empty env silently builds the hero instead of the world.
    level = os.environ.get("OC_LEVEL") or "L_Hero (default)"
    say(f"level {level} from {os.environ.get('OC_SRC') or 'world_gen/climb (default)'}")


def prepare_scratch_env():
    """Pin the shared scratch root and this worker's ticket key for the editor too."""
    os.environ["OC_SCRATCH_ROOT"] = scratch.scratch_root()
    if not os.environ.get("OC_SCRATCH_TICKET"):
        os.environ["OC_SCRATCH_TICKET"] = scratch.current_ticket()


def prune_scratch_quiet():
    try:
        removed = scratch.prune_scratch()
    except (OSError, ValueError) as exc:
        say(f"scratch cleanup skipped: {exc}")
        return []
    if removed:
        say(f"pruned {len(removed)} old scratch file(s) under {scratch.scratch_root()}")
    return removed


def start_supervisor():
    write_level_env()
    os.makedirs(JOBS, exist_ok=True)
    clear_stale_jobs()
    write_supervisor_owner()
    os.chmod(DIR, 0o777)
    os.chmod(JOBS, 0o777)
    with open(f"{DIR}/supervisor.log", "a") as log:
        supervisor = subprocess.Popen(
            ["bash", SUPERVISOR],
            stdout=log,
            stderr=log,
            stdin=subprocess.DEVNULL,
            start_new_session=True,
            env={**os.environ, "OC_DIR": DIR},
        )
    write_starter(supervisor.pid)


def write_starter(pid):
    """Which kanban job (if any) started the supervisor, and its pid, which is also the session
    id of everything it runs."""
    with open(f"{DIR}/supervisor.job", "w") as f:
        f.write(f"{os.environ.get('KANBAN_JOB_ID', '')} {pid}\n")
    os.chmod(f"{DIR}/supervisor.job", 0o666)


def started_by(job):
    """The session of the supervisor that kanban job `job` started, else None."""
    try:
        with open(f"{DIR}/supervisor.job") as f:
            starter, _, pid = f.read().rstrip("\n").partition(" ")
        return int(pid) if job and starter == job else None
    except (OSError, ValueError):
        return None


def session_processes(sid):
    """The supervisor `sid` and the editors in its session that are still alive."""
    pids = [p for p in editor_pids() if editor_slot.session_of(p) == sid]
    if editor_slot.session_of(sid) == sid:
        pids.append(sid)
    return pids


def wait_session_gone(sid, seconds):
    deadline = time.monotonic() + seconds
    while session_processes(sid):
        if time.monotonic() >= deadline:
            return False
        time.sleep(0.2)
    return True


def heartbeat_age(state):
    """Seconds since our server last wrote its heartbeat."""
    return time.time() - state.get("time", 0)


def heartbeat_stale(state, limit=HEARTBEAT_STALE):
    beat = state.get("time", 0)
    return beat > 0 and time.time() - beat > limit


def heartbeat_frozen(state):
    """Old enough to kill: a busy job step can legitimately stall the heartbeat for minutes."""
    return heartbeat_stale(state, FROZEN_KILL)


def mark_crashed():
    """A .running job whose editor is gone is .crashed, with the log tail (the supervisor does
    this too; whichever is first)."""
    try:
        names = os.listdir(JOBS)
    except OSError:
        return
    for name in names:
        if name.endswith(".running"):
            base = f"{JOBS}/{name[:-8]}"
            with open(f"{base}.crashed", "w") as f:
                f.write("\n".join(tail(LOG, 80)) + "\n")
            os.chmod(f"{base}.crashed", 0o666)
            os.remove(f"{base}.running")


def write_stop_file():
    """Ask the supervisor not to restart the editor (it removes the file when it exits)."""
    os.makedirs(DIR, exist_ok=True)
    open(f"{DIR}/stop", "w").close()
    os.chmod(f"{DIR}/stop", 0o666)


def live_editor_pids(pids):
    """Only pids that editor_pids() still identifies as an Unreal editor, never anything else."""
    current = set(editor_pids())
    return [p for p in pids if p in current and p > 1]


def signal_editor_pids(pids, sig):
    """Send sig to the subset of pids that are still Unreal editors; returns those signalled."""
    targets = live_editor_pids(pids)
    for pid in targets:
        with contextlib.suppress(ProcessLookupError):
            os.kill(pid, sig)
    return targets


def kill_frozen_editor(pids, age):
    """Force-stop a frozen editor owned by this pipeline's supervisor: stop file, SIGTERM, wait
    KILL_WAIT seconds, SIGKILL survivors, mark running jobs crashed, and confirm the supervisor
    exits. Returns True when the supervisor is gone."""
    pids = [p for p in pids if p > 1]
    write_stop_file()
    say(
        f"editor frozen (heartbeat {age:.0f} s old): stopping Unreal pid(s) "
        f"{', '.join(map(str, pids)) or 'none'}"
    )
    sent = signal_editor_pids(pids, signal.SIGTERM)
    say(f"SIGTERM sent to Unreal pid(s) {', '.join(map(str, sent)) or 'none'}")
    for _ in range(int(KILL_WAIT)):
        if not live_editor_pids(pids):
            break
        time.sleep(1)
    survivors = live_editor_pids(pids)
    if survivors:
        killed = signal_editor_pids(survivors, signal.SIGKILL)
        say(f"SIGKILL sent to Unreal pid(s) {', '.join(map(str, killed)) or 'none'}")
        for _ in range(5):
            if not live_editor_pids(survivors):
                break
            time.sleep(1)
    mark_crashed()
    for _ in range(30):
        if not supervisor_running():
            say(f"killed frozen Unreal pid(s) {', '.join(map(str, pids)) or 'none'}")
            return True
        time.sleep(1)
    say("the supervisor is still running after the frozen editor was killed")
    return False


def stop_pipeline(boot_timeout):
    """Stop our editor (gracefully, via a stop job) and its supervisor, including a supervisor
    that has no editor of ours running. A frozen editor that never reads the stop job is killed."""
    pids = editor_pids()
    ours = our_server(pids)
    up = supervisor_running()
    if not ours and not up:
        say("no editor of ours is running")
        return OK
    write_stop_file()
    if ours:
        # A booting editor (the supervisor restarting one that died on its way out, as at 18:04 on
        # 27 Nov) takes the stop only once it's up: a fixed 60 s failed h3c_v166_retry.
        jid = submit("stop", {})
        code = wait(jid, max(60.0, boot_timeout))
        if code != OK:
            names = set(os.listdir(JOBS)) if os.path.isdir(JOBS) else set()
            pids = editor_pids()
            state = our_server(pids)
            if job_status(names, jid) == "queued" and state and heartbeat_frozen(state):
                if not kill_frozen_editor([state["pid"]], heartbeat_age(state)):
                    return TIMEOUT
            else:
                say("stop failed")
                return code
    else:
        say("stopping the supervisor (no editor of ours is running)")
    # Wait for them to be gone: a ride or restart started while the editor is still quitting
    # shares the GPU with it (7 fps rides) or finds a dead server (the 11 Nov bisect timed out).
    for _ in range(90):  # 180 s
        if not supervisor_running() and not (ours and editor_pids()):
            break
        time.sleep(2)
    else:
        say("stop: the editor is still quitting after 180 s")
        return TIMEOUT
    say("DONE: the editor and supervisor have stopped")
    return OK


def _job_ancestors(pid=None):
    """This process and the ones that started it: job-end must never signal its caller."""
    chain = set()
    pid = os.getpid() if pid is None else pid
    while pid > 1 and pid not in chain:
        chain.add(pid)
        fields = editor_slot._stat(pid)
        if len(fields) < 2:
            break
        try:
            pid = int(fields[1])
        except ValueError:
            break
    return chain


def job_processes(marker, exclude_session=None):
    """Live processes carrying the VV_JOB_RUN marker of one job_run.sh invocation, never matched
    by name or by the job-wide KANBAN_JOB_ID. job-end itself and its ancestors are left alone."""
    if not marker:
        return []
    entry = f"{JOB_RUN_ENV}={marker}".encode()
    skip = _job_ancestors() | {os.getpid()}
    pids = []
    for name in os.listdir("/proc"):
        if not name.isdigit():
            continue
        pid = int(name)
        if pid <= 1 or pid in skip:
            continue
        fields = editor_slot._stat(pid)
        if not fields or fields[0] == b"Z":
            continue
        if exclude_session is not None and editor_slot.session_of(pid) == exclude_session:
            continue
        if entry in editor_slot._read(pid, "environ").split(b"\0"):
            pids.append(pid)
    return sorted(pids)


def marker_editor_session(marker):
    """The session of a warm editor that carries this invocation's marker, else None. A warm
    editor started inside the command inherits the run marker; closing it stays graceful even
    when started_by() cannot name the session."""
    editors = set(editor_slot.editor_pids())
    for pid in job_processes(marker):
        if pid in editors:
            sid = editor_slot.session_of(pid)
            if sid:
                return sid
    return None


def stop_job_processes(marker, exclude_session=None, limit=None):
    """TERM, then KILL after `limit` seconds, every process this invocation started that is still
    here. Only processes carrying its unique VV_JOB_RUN marker are ever signalled, so siblings
    in the same kanban job (a tee, another vv step), another job's or the user's own game is left
    alone. Returns OK when none remain."""
    limit = JOB_KILL_WAIT if limit is None else limit
    if not job_processes(marker, exclude_session):
        return OK
    say("job-end: stopping the processes this job step started")
    for sig in (signal.SIGTERM, signal.SIGKILL):
        pids = job_processes(marker, exclude_session)
        if not pids:
            return OK
        say(f"job-end: sending {sig.name} to:")
        for pid in pids:
            say(f"  {editor_slot.describe(pid)}")
            with contextlib.suppress(ProcessLookupError):
                os.kill(pid, sig)
        deadline = time.monotonic() + max(0.0, limit)
        while time.monotonic() < deadline:
            if not job_processes(marker, exclude_session):
                return OK
            time.sleep(min(0.1, max(0.0, deadline - time.monotonic())))
    left = job_processes(marker, exclude_session)
    if left:
        say(f"FAILED: job-end could not stop pid(s) {left}")
        return TIMEOUT
    return OK


def end_job(limit, marker=None):
    """Stops everything this kanban job started: its supervisor and warm editor, and any Unreal
    process the command launched directly (ride_test.sh, ue_run.sh), and waits for them to exit.
    `marker` is this job_run.sh invocation's VV_JOB_RUN value (the warm editor path still finds
    the editor by KANBAN_JOB_ID, and a marker-bearing editor is never TERMed before it is asked
    to stop). The editor gets `limit` seconds to close; anything still here is terminated, then
    killed after a short wait. Touches nothing another job, a session or the user started."""
    job = os.environ.get("KANBAN_JOB_ID")
    sid = started_by(job)
    pids = session_processes(sid) if sid else []
    if not pids and marker:
        sid = marker_editor_session(marker)
        pids = session_processes(sid) if sid else []
    code = OK
    # A game launched directly by a job step is outside the warm editor's session: stop it now,
    # by this invocation's marker, rather than waiting for the editor to close first.
    if stop_job_processes(marker, exclude_session=sid) != OK:
        code = TIMEOUT
    if pids:
        say("job-end: closing the editor this job started")
        if sid in pids:
            write_stop_file()
        state = our_server(pids)
        if state and not heartbeat_stale(state):
            submit("stop", {})
        if not wait_session_gone(sid, limit):
            for sig in (signal.SIGTERM, signal.SIGKILL):
                say(f"job-end: still running; sending {sig.name} to:")
                for pid in session_processes(sid):
                    say(f"  {editor_slot.describe(pid)}")
                    with contextlib.suppress(ProcessLookupError):
                        os.kill(pid, sig)
                if wait_session_gone(sid, KILL_WAIT):
                    break
            else:
                say(f"FAILED: job-end could not stop pid(s) {session_processes(sid)}")
                code = TIMEOUT
            mark_crashed()
        if code == OK:
            say("DONE: the editor this job started has exited")
    return code


def require_runtime():
    """Fails at once outside vv or without a warm cache, not after the editor's boot timeout.
    A test's own OC_DIR has no editor to check for."""
    if DIR != DEFAULT_DIR:
        return
    env_sh = os.path.join(os.path.dirname(os.path.abspath(__file__)), "ue_env.sh")
    check = '. "$1"; ue_require_vv oc.py "${@:2}"; ue_ddc'
    if subprocess.run(["bash", "-c", check, "oc.py", env_sh, *sys.argv[1:]]).returncode:
        sys.exit(NO_EDITOR)


def require_library():
    """Rebuilds the editor library if another branch built it (ue_env.sh's ue_library)."""
    if DIR != DEFAULT_DIR:
        return
    env_sh = os.path.join(os.path.dirname(os.path.abspath(__file__)), "ue_env.sh")
    if subprocess.run(["bash", "-c", '. "$1"; ue_library', "oc.py", env_sh]).returncode:
        sys.exit(NO_EDITOR)


def ensure_editor(boot_timeout):
    """Returns the server's state once a supervised editor of ours is up, or exits with NO_EDITOR.
    Never starts an Unreal itself, and the supervisor never starts a second."""
    require_runtime()
    os.makedirs(JOBS, exist_ok=True)
    deadline = time.time() + boot_timeout
    started = 0.0  # when we started the supervisor
    last = 0.0
    while True:
        pids = editor_pids()
        state = our_server(pids)
        up = supervisor_running()
        owner = read_supervisor_owner()
        if (state or up) and owner != current_namespace():
            say(
                f"supervisor belongs to {owner or 'an unknown worktree'}, not "
                f"{current_namespace()}: stopping it and starting our own"
            )
            code = stop_pipeline(boot_timeout)
            if code != OK:
                say("NO EDITOR: could not stop the supervisor from another worktree")
                sys.exit(NO_EDITOR)
            clear_stale_jobs()
            pids = editor_pids()
            state = our_server(pids)
            up = supervisor_running()
        if state:
            age = heartbeat_age(state)
            if not heartbeat_stale(state):
                return state
            if heartbeat_frozen(state):
                say(f"editor heartbeat is {age:.0f} s old: recovering the frozen editor")
                if not kill_frozen_editor([state["pid"]], age):
                    say("NO EDITOR: could not stop the frozen editor and its supervisor")
                    sys.exit(NO_EDITOR)
                clear_stale_jobs()
                started = 0.0
                pids = editor_pids()
                state = our_server(pids)
                up = supervisor_running()
                if state:
                    return state
        if pids and not up:
            # Most often an editor on its way out: give it time before giving up.
            waiting = time.time()
            left = editor_slot.wait_free(
                probe=lambda: [] if supervisor_running() else editor_pids()
            )
            if left:
                say(f"NO EDITOR: {editor_slot.busy_message(left, editor_slot.slot_wait())}")
                sys.exit(NO_EDITOR)
            deadline += time.time() - waiting
            continue
        if not up:
            if started and time.time() - started > 15:
                say("NO EDITOR: the supervisor stopped (three exits in ten minutes?). Its log:")
                say(supervisor_tail())
                say("Editor log tail:\n" + "\n".join(tail(LOG, 40)))
                sys.exit(NO_EDITOR)
            if not started:
                if not pids:
                    mark_crashed()
                # Here, not in the supervisor's ue_run.sh: a build would use up the boot timeout.
                building = time.time()
                require_library()
                deadline += time.time() - building
                say("starting the supervised editor (a minute or two to load)")
                start_supervisor()
                started = time.time()
        if time.time() > deadline:
            say(f"NO EDITOR: not ready after {boot_timeout:.0f} s. Editor log tail:")
            say("\n".join(tail(LOG, 40)))
            sys.exit(NO_EDITOR)
        if time.time() - last > 20:
            last = time.time()
            say(f"waiting for the editor ({int(boot_timeout - (deadline - time.time()))} s)")
        time.sleep(2)


def supervisor_tail():
    try:
        with open(f"{DIR}/supervisor.log", "rb") as f:
            return "\n".join(clean_log(f.read())[-15:])
    except OSError:
        return "(no supervisor log)"


# --- jobs ------------------------------------------------------------------------------------


def submit(op, args=None):
    jid = f"{int(time.time() * 1000)}_{op.replace('-', '_')}"
    tmp = f"{JOBS}/{jid}.tmp"
    with open(tmp, "w") as f:
        json.dump({"op": op, "args": args or {}}, f)
    os.chmod(tmp, 0o666)
    os.replace(tmp, f"{JOBS}/{jid}.json")
    return jid


def _probe_log_lines(log_path, start_offset, jid, already=()):
    """New probe log lines from `log_path` after `start_offset`, minus any already echoed."""
    try:
        size = os.path.getsize(log_path)
        offset = start_offset if start_offset is not None and 0 <= start_offset <= size else 0
        with open(log_path, "rb") as f:
            f.seek(offset)
            raw = f.read()
    except OSError:
        return []
    lines = clean_log(raw)
    run_marker = f"OC run {jid}"
    end_markers = (f"OC done {jid}", f"OC FAILED {jid}")
    start_idx = None
    for i, line in enumerate(lines):
        if run_marker in line:
            start_idx = i + 1
    if start_idx is not None:
        lines = lines[start_idx:]
        for i, line in enumerate(lines):
            if any(m in line for m in end_markers):
                lines = lines[:i]
                break
    remaining = collections.Counter(str(n) for n in already)
    out = []
    for line in lines:
        if "LogPython:" in line:
            msg = line.split("LogPython:", 1)[1].lstrip()
        elif line.startswith("OC "):
            msg = line
        else:
            continue
        if msg.startswith("OC "):
            msg = msg[3:]
        if msg in (f"run {jid}", f"done {jid}", f"FAILED {jid}"):
            continue
        if remaining[msg] > 0:
            remaining[msg] -= 1
            continue
        out.append(msg)
    return out


def report(jid, status, *, log_offset=None, echo_probe_log=False):
    base = f"{JOBS}/{jid}"
    if status == "crashed":
        with open(f"{base}.crashed", errors="replace") as f:
            lines = clean_log(f.read().encode())
        hints = crash_lines(lines)
        say(f"CRASHED: the editor died running {jid}. Likely lines:")
        say("\n".join(hints[-10:]) or "(none matched; see the tail)")
        say("--- log tail ---\n" + "\n".join(lines[-40:]))
        say("The supervisor is restarting the editor on the empty map.")
        return CRASHED
    with open(f"{base}.{status}") as f:
        result = json.load(f)
    if status == "failed":
        if echo_probe_log:
            for line in _probe_log_lines(LOG, log_offset, jid):
                say(line)
        say(f"FAILED: {jid}\n{result.get('error', '(no traceback)')}")
        return FAILED
    notes = result.get("notes", [])
    for note in notes:
        say(note)
    if echo_probe_log:
        for line in _probe_log_lines(LOG, log_offset, jid, already=notes):
            say(line)
    missing = [p for p in result.get("files", []) if not os.path.exists(p)]
    for path in result.get("files", []):
        say(f"still {path}")
    if missing:
        say(f"FAILED: reported but missing: {missing}")
        return FAILED
    say(f"DONE: {jid}")
    return OK


def _wait_job(jid, timeout):
    """Block until `jid` finishes, its editor dies, or `timeout` passes.

    Returns one of: 'done', 'failed', 'crashed', 'timeout', 'missing'.
    """
    start = time.time()
    beat = start
    gone = 0
    while True:
        names = set(os.listdir(JOBS))
        status = job_status(names, jid)
        if status in ("done", "failed", "crashed"):
            return status
        if status is None:
            return "missing"
        pids = editor_pids()
        gone = 0 if pids else gone + 1
        if gone >= 5 and status == "running":
            time.sleep(3)  # the supervisor marks it; otherwise do it here
            if job_status(set(os.listdir(JOBS)), jid) == "running":
                mark_crashed()
            continue
        if time.time() - start > timeout:
            state = our_server(pids) or {}
            age = heartbeat_age(state)
            say(
                f"TIMEOUT: {jid} is still {status} after {timeout:.0f} s (editor "
                f"{'up' if pids else 'DOWN'}, heartbeat {age:.0f} s old"
                f"{', frozen?' if pids and heartbeat_stale(state) else ''}). Not cancelled. "
                f"Resume with `oc.py wait {jid}`; `oc.py log` shows the editor; `oc.py restart` "
                "abandons it. A first open of the level after a ground rebuild compiles the "
                "landscape's shaders for minutes."
            )
            return "timeout"
        if time.time() - beat > 30:
            beat = time.time()
            notes = [ln for ln in tail(LOG, 200) if "OC " in ln]
            say(
                f"... {jid} {status}, {time.time() - start:.0f} s"
                + (f"; last: {notes[-1].strip()[-120:]}" if notes else "")
            )
        time.sleep(1)


def wait(jid, timeout):
    """Blocks until the job has a result, its editor died, or `timeout` seconds pass."""
    status = _wait_job(jid, timeout)
    if status == "timeout":
        return TIMEOUT
    if status == "missing":
        say(f"FAILED: no job {jid}")
        return FAILED
    return report(jid, status)


def _log_size(path):
    try:
        return os.path.getsize(path)
    except OSError:
        return 0


def _device_lost_lines_for_job(jid, log_offset=0):
    """Vulkan device lost lines for `jid`, from its .crashed file or new bytes in LOG."""
    lines = vulkan_recovery.file_device_lost_lines(f"{JOBS}/{jid}.crashed")
    if lines:
        return lines
    if log_offset is not None:
        return vulkan_recovery.file_device_lost_lines(LOG, start_offset=log_offset)
    return []


def _expected_view_names(only=None, src=None):
    """View names oc_climb.cameras(only) would shoot, or None if the set is unknown."""
    src = os.environ.get("OC_SRC") if src is None else src
    views = None
    if src:
        try:
            with open(f"{src}/info.json") as f:
                raw = json.load(f).get("views")
            if os.path.exists(f"{src}/features.json"):
                with open(f"{src}/features.json") as f:
                    raw = list(raw or []) + list(json.load(f).get("views", []))
            if raw:
                views = [v[0] for v in raw]
        except (OSError, ValueError, TypeError, IndexError):
            views = None
        if views is None and os.path.exists(f"{src}/routes.json"):
            views = [f"road_{round(f * 100):02d}" for f in (0.08, 0.3, 0.5, 0.72, 0.95)]
            views.append("hairpin_above")
            try:
                if os.path.exists(f"{src}/props.json"):
                    with open(f"{src}/props.json") as f:
                        if any(p[0] == "bench" for p in json.load(f)):
                            views.append("bench")
            except (OSError, ValueError, TypeError, IndexError):
                pass
    if not only:
        return views
    if not views:
        return list(only)
    want = {s.replace(" ", "_") for s in only}
    return [name for name in views if name.replace(" ", "_") in want]


def expected_still_paths(op, args, src=None):
    """Absolute PNG paths expected from `op`, [] if none expected, or None if unknown."""
    if op == "stills":
        want_stills, variants = True, {}
    elif op == "look":
        want_stills = bool(args.get("stills", True))
        variants = args.get("variants") or {}
    else:
        return []
    if not want_stills and not variants:
        return []
    names = _expected_view_names(args.get("shots"), src=src)
    if not names:
        return None
    out = args.get("out") or stills_dir()
    paths = [f"{out}/{name}.png" for name in names] if want_stills else []
    for vname in variants:
        paths.extend(f"{out}/{vname}/{name}.png" for name in names)
    return paths


def run(op, args, ns):
    """Run `op` on the warm editor, retrying once on Vulkan device lost for repeat-safe ops.

    If a retryable look/stills job dies with Vulkan device lost after all expected stills were
    already written and complete, keep them and return OK with a warning instead of redoing them.
    """
    retryable = vulkan_recovery.is_retryable_op(op)
    expected = expected_still_paths(op, args) if retryable else []
    max_attempts = 2 if retryable else 1
    for attempt in range(1, max_attempts + 1):
        ensure_editor(ns.boot_timeout)
        log_offset = _log_size(LOG)
        baseline = vulkan_recovery.snapshot_files(expected) if expected else None
        jid = submit(op, args)
        status = _wait_job(jid, ns.timeout)
        if status == "timeout":
            return TIMEOUT
        if status == "missing":
            say(f"FAILED: no job {jid}")
            return FAILED
        if status != "crashed":
            return report(jid, status, log_offset=log_offset, echo_probe_log=(op == "probe"))
        lost_lines = _device_lost_lines_for_job(jid, log_offset)
        if not lost_lines:
            return report(jid, status)
        if not retryable:
            code = report(jid, status)
            say(
                f"oc: Vulkan device lost running {jid} ({op}); "
                f"not retrying because {op} is not safe to repeat"
            )
            return code
        if expected:
            complete, detail = vulkan_recovery.check_png_files(expected, baseline=baseline)
            if complete:
                say(
                    f"WARNING: Vulkan device lost running {jid} ({op}) after all {detail} "
                    "expected still(s) were written and complete; keeping them and reporting "
                    "success"
                )
                for line in lost_lines[:5]:
                    say(line)
                for path in expected:
                    say(f"still {path}")
                say(f"DONE: {jid}")
                return OK
            incomplete_note = f" (stills incomplete: {detail})"
        else:
            incomplete_note = ""
        code = report(jid, status)
        if attempt < max_attempts:
            say(f"oc: Vulkan device lost running {jid} ({op}){incomplete_note}; retrying once")
            continue
        say(f"oc: retry {jid} ({op}) also died with Vulkan device lost; not retrying again")
        return code
    return CRASHED


def restart_clean(ns):
    """Restart the editor onto the empty startup map and wait until it is back."""
    state = ensure_editor(ns.boot_timeout)
    write_level_env()
    say("restarting the editor onto the empty map")
    # A just-started editor takes minutes to pick up its first job, so wait as long as a boot.
    # A restart left queued after giving up would quit a later editor mid-step (30 Nov: three
    # piled up behind a booting editor and cascaded), so withdraw it.
    jid = submit("restart", {})
    code = wait(jid, max(60, ns.boot_timeout))
    if code != OK:
        try:
            os.remove(f"{JOBS}/{jid}.json")
            say(f"withdrew {jid}, which never started")
        except FileNotFoundError:
            pass  # it started after all
        sys.exit(code)
    deadline = time.time() + ns.boot_timeout
    while time.time() < deadline:
        new = our_server(editor_pids())
        if new and new["boot"] != state["boot"]:
            return new
        time.sleep(2)
    say("NO EDITOR: it did not come back after the restart. Editor log tail:")
    say("\n".join(tail(LOG, 40)))
    sys.exit(NO_EDITOR)


# --- commands --------------------------------------------------------------------------------


def cmd_job_end(ns):
    while ns.after and editor_slot.session_of(ns.after) is not None:
        time.sleep(0.5)
    return end_job(ns.wait, ns.run)


def cmd_scratch_prune(ns):
    removed = prune_scratch_quiet()
    if not removed:
        say("DONE: nothing to prune")
    else:
        say(f"DONE: pruned {len(removed)} file(s)")
    return OK


def cmd_route_regions(ns):
    src = ns.src or route_regions.default_src()
    try:
        info, routes = route_regions.load_source(src)
    except OSError as e:
        say(f"error: could not read {src}: {e}")
        return FAILED
    entries = route_regions.route_boundaries(info, routes, route_key=ns.route)
    say(route_regions.format_route_boundaries(entries))
    return OK


def cmd_status(ns):
    pids = editor_pids()
    state = our_server(pids)
    say(f"editor pids: {pids or 'none'}; supervisor: {'up' if supervisor_running() else 'down'}")
    if state:
        say(
            f"our server: boot {state['boot']}, map {state['map'] or '(none)'}, "
            f"heartbeat {time.time() - state['time']:.0f} s ago, job {state['job']}"
        )
    elif pids:
        say("the running Unreal is not ours (no oc heartbeat)")
    os.makedirs(JOBS, exist_ok=True)
    names = set(os.listdir(JOBS))
    ids = sorted({n.split(".")[0] for n in names if n.split(".")[-1] != "tmp"})[-5:]
    for jid in ids:
        say(f"job {jid}: {job_status(names, jid)}")
    say("log tail:\n" + "\n".join(tail(LOG, 5)))
    return OK


def parse_post(text):
    """`exposure=-0.5` as ("exposure", -0.5): see oc_climb.POST_KEYS."""
    key, _, value = text.partition("=")
    try:
        return key.strip(), float(value)
    except ValueError:
        raise SystemExit(f"--post {text!r}: use KEY=NUMBER") from None


def parse_param(text):
    """NAME=F or NAME=R,G,B: a material parameter (names may have spaces: quote them)."""
    name, _, value = text.partition("=")
    if not name or not value:
        raise SystemExit(f"want NAME=F or NAME=R,G,B, not {text!r}")
    return name, [float(v) for v in value.split(",")]


def parse_prop_params(texts):
    """SLUG:NAME=F|R,G,B, repeatable: {slug: {name: value}} for M_MS_Prop MIs."""
    out = {}
    for text in texts:
        slug, sep, rest = text.partition(":")
        if not sep:
            raise SystemExit(f"want SLUG:NAME=F|R,G,B, not {text!r}")
        name, value = parse_param(rest)
        out.setdefault(slug, {})[name] = value
    return out


def cmd_look(ns):
    tints = dict(parse_tint(t) for t in ns.tint or [])
    greys = dict(parse_grey(t) for t in ns.grey or [])
    args = {
        "tint": tints,
        "grey": greys,
        "grass": ns.grass,
        "grass_layers": ns.grass_layer,
        "grass_slugs": ns.grass_slug,
        "fog": ns.fog,
        "post": dict(parse_post(t) for t in ns.post or []),
        "plants": [float(v) for v in ns.plants.split(",")] if ns.plants else None,
        "plant_params": dict(parse_param(t) for t in ns.plant_param or []),
        "ground_params": dict(parse_param(t) for t in ns.ground_param or []),
        "prop_params": parse_prop_params(ns.prop_param or []),
        "blade_params": dict(parse_param(t) for t in ns.blade_param or []),
        "stills": not ns.no_stills,
        "shots": shots(ns),
        "variants": parse_variants(ns.variant or []),
        # Per look: the editor read OC_STILLS only at its restart, so a look with its own
        # OC_STILLS after a restart without it shot into climb_stills (g2a_lean, 24 Nov).
        # Absolute: the editor's cwd is Engine/Binaries/Linux, so a relative OC_STILLS landed
        # there and the look failed "reported but missing" (g3e_expo, 24 Nov).
        "out": stills_dir(),
    }
    return run("look", args, ns)


def parse_variants(texts):
    """NAME:PARAM=F|R,G,B[;PARAM=...]: parameters per variant, in order. A PARAM is the
    ground's, or "blade.", "plant." or "post." then a name (`--post` keys for post)."""
    out = {}
    for text in texts:
        name, sep, rest = text.partition(":")
        if not sep or not name:
            raise SystemExit(f"want NAME:PARAM=F[;PARAM=F], not {text!r}")
        out[name] = dict(parse_param(p) for p in rest.split(";") if p)
    return out


def cmd_stills(ns):
    return run("stills", {"shots": shots(ns), "out": stills_dir()}, ns)


# Small test levels (make_test_levels.py): one cropped biome/feature of the hub, with the hub's
# fixed view and production materials and lighting. Each name maps to /Game/World/L_Test_<Name>
# and its source under OC_TEST_ROOT (world_gen/ride_test_levels/<name> in /workspace/ue).
TEST_LEVELS = {
    "snow": "L_Test_Snow",
    "gravel": "L_Test_Gravel",
    "street": "L_Test_Street",
}
TEST_ROOT = "/workspace/ue/world_gen/ride_test_levels"


def test_target(name, root=None, stills=None):
    """(source dir, level path, stills dir) for test level NAME, from OC_TEST_ROOT/OC_TEST_STILLS
    unless given. Raises ValueError for a name not in TEST_LEVELS."""
    if name not in TEST_LEVELS:
        raise ValueError(f"unknown test level {name!r}: choose from {sorted(TEST_LEVELS)}")
    root = root or os.environ.get("OC_TEST_ROOT") or TEST_ROOT
    src = os.path.abspath(os.path.join(root, name))
    level = f"/Game/World/{TEST_LEVELS[name]}"
    out = stills or os.environ.get("OC_TEST_STILLS") or scratch.scratch_path("test_stills", name)
    return src, level, os.path.abspath(out)


def use_test_level(name, out=None):
    """Point this process's level env (OC_SRC, OC_LEVEL, OC_STILLS) at test level NAME and return
    its source dir and stills dir. Checks the generated source exists."""
    src, level, stills = test_target(name, stills=out)
    if not os.path.exists(f"{src}/info.json"):
        raise ValueError(
            f"no test source {src}: run scripts/make_test_levels.py first (or set OC_TEST_ROOT)"
        )
    os.environ["OC_SRC"] = src
    os.environ["OC_LEVEL"] = level
    os.environ["OC_STILLS"] = stills
    os.environ.pop("OC_PATH", None)
    return src, stills


def cmd_build_test(ns):
    """Build test level NAME from its generated source: ground (landscape + production light)
    then dress (roads, features, trees), each on a restarted editor, no stills. Follow with
    render-test NAME to shoot its fixed view under the production look."""
    use_test_level(ns.name, ns.out)
    for stage in ("ground", "dress"):
        restart_clean(ns)
        args = {"stage": stage}
        if stage == "dress":
            args["stills"] = False
        code = wait(submit("build-level", args), ns.timeout)
        if code != OK:
            return code
    say(f"DONE: built {os.environ['OC_LEVEL']}; render it with `oc.py render-test {ns.name}`")
    return OK


def cmd_render_test(ns):
    """Render test level NAME at its one fixed view under the production look: restart onto the
    empty map, open the test level, apply the hub's light/fog and shoot into OC_STILLS. A cold
    job starts the editor directly on this level's env, skipping a redundant second boot."""
    _src, stills = use_test_level(ns.name, ns.out)
    if editor_pids():
        restart_clean(ns)  # a warm editor may be holding another level's env
    else:
        write_level_env()
        ensure_editor(ns.boot_timeout)
    # op_look's defaults: production LIGHT_LOOK and FOG_LOOK, no parameter changes, all the
    # source's views (the one fixed view make_test_levels.py kept).
    return run("look", {"stills": True, "out": stills}, ns)


CONTENT = os.environ.get("OC_CONTENT") or "/workspace/ue/Veloverse/Content"
GROUND_BACKUP = os.environ.get("OC_GROUND_BACKUP") or "/workspace/ue/out/oc/ground_backup"


def ue_root(environ=None):
    """The UE workspace root: $OC_UE_DIR, /workspace/ue inside vv, else ~/.cache/veloverse."""
    env = os.environ if environ is None else environ
    if env.get("OC_UE_DIR"):
        return env["OC_UE_DIR"]
    if env.get("VV_SANDBOX") == "1" or os.path.isdir("/workspace/ue"):
        return "/workspace/ue"
    return cache_dir.ue_dir()


def _test_level_name(level):
    """Test level key ('snow', 'gravel', 'street') for /Game/World/L_Test_*, else None."""
    for name, map_name in TEST_LEVELS.items():
        if level.lower() == f"/game/world/{map_name.lower()}":
            return name
    return None


def default_src_for_level(level, environ=None):
    """Derive the canonical OC_SRC directory for a known OC_LEVEL, or None if unknown."""
    env = os.environ if environ is None else environ
    low = level.lower()
    if low == "/game/world/l_world":
        return os.path.join(ue_root(env), "world_gen", "ride_hub")
    if low == "/game/climb/l_hero":
        return os.path.join(ue_root(env), "world_gen", "climb")
    test_name = _test_level_name(level)
    if test_name is not None:
        root = env.get("OC_TEST_ROOT") or os.path.join(
            ue_root(env), "world_gen", "ride_test_levels"
        )
        return os.path.join(root, test_name)
    return None


def known_source_level(src, environ=None):
    """The level a well-known world_gen folder belongs to, or None for an arbitrary folder."""
    env = os.environ if environ is None else environ
    abs_src = os.path.abspath(src)
    p = pathlib.Path(abs_src)
    name = p.name.lower()
    parent = p.parent.name.lower()
    test_root = env.get("OC_TEST_ROOT")
    if test_root:
        for test_name, map_name in TEST_LEVELS.items():
            if abs_src == os.path.abspath(os.path.join(test_root, test_name)):
                return f"/Game/World/{map_name}"
    if parent == "ride_test_levels" and name in TEST_LEVELS:
        return f"/Game/World/{TEST_LEVELS[name]}"
    if parent == "world_gen":
        if name == "climb":
            return "/Game/Climb/L_Hero"
        if name == "ride_hub" or name.startswith("ride_hub") or name in ("ride_net", "ride_test"):
            return "/Game/World/L_World"
    return None


def validate_level_source(level, src, environ=None):
    """Refuse an OC_LEVEL / OC_SRC pair that do not belong together, naming both."""
    env = os.environ if environ is None else environ
    owner = known_source_level(src, environ=env)
    if owner is not None and owner.lower() != level.lower():
        expected = default_src_for_level(level, environ=env)
        hint = f"; expected {expected}" if expected else ""
        raise ValueError(
            f"mismatched level and data: OC_LEVEL={level} cannot use OC_SRC={src} "
            f"(belongs to {owner}{hint})"
        )
    info_path = os.path.join(src, "info.json")
    if not os.path.isfile(info_path):
        raise ValueError(f"OC_SRC={src} has no info.json for OC_LEVEL={level}")
    try:
        with open(info_path, encoding="utf-8") as f:
            info = json.load(f)
    except (OSError, ValueError) as exc:
        raise ValueError(
            f"unreadable info.json in OC_SRC={src} for OC_LEVEL={level}: {exc}"
        ) from None
    if not isinstance(info, dict):
        raise ValueError(f"unreadable info.json in OC_SRC={src} for OC_LEVEL={level}")
    root = info.get("asset_root")
    if root and not level.lower().startswith(f"{root.lower()}/"):
        raise ValueError(
            f"mismatched level and data: OC_SRC={src} builds only under {root}, "
            f"not OC_LEVEL={level}"
        )
    biome = info.get("biome")
    low = level.lower()
    if low == "/game/world/l_world" and biome == "alpine":
        raise ValueError(
            f"mismatched level and data: OC_LEVEL={level} cannot use alpine data "
            f"OC_SRC={src} (belongs to /Game/Climb/L_Hero)"
        )
    if low == "/game/climb/l_hero" and biome == "world":
        raise ValueError(
            f"mismatched level and data: OC_LEVEL={level} cannot use world data "
            f"OC_SRC={src} (belongs to /Game/World/L_World)"
        )
    if _test_level_name(level) is not None and biome == "alpine":
        raise ValueError(
            f"mismatched level and data: OC_LEVEL={level} cannot use alpine data "
            f"OC_SRC={src} (belongs to /Game/Climb/L_Hero)"
        )
    if (
        biome in ("world", "alpine")
        and not root
        and not (low.startswith("/game/world/") or low.startswith("/game/climb/"))
    ):
        raise ValueError(
            f"mismatched level and data: OC_LEVEL={level} cannot use OC_SRC={src} "
            f"(biome={biome!r} without asset_root)"
        )


def resolve_build_target(environ=None):
    """Resolve (OC_LEVEL, OC_SRC) for build-level/patch-ground/rebuild-ground.

    Derives OC_SRC from OC_LEVEL when unset (defaulting OC_LEVEL to /Game/World/L_World via
    oc_map.resolve_level), and refuses mismatched pairs before any job or Unreal starts.
    """
    env = os.environ if environ is None else environ
    raw_level = env.get("OC_LEVEL") or env.get("OC_MAP")
    level = oc_map.resolve_level(raw_level)
    raw_src = env.get("OC_SRC")
    if raw_src:
        src = os.path.abspath(raw_src)
    else:
        derived = default_src_for_level(level, environ=env)
        if not derived:
            raise ValueError(f"OC_LEVEL={level} has no default OC_SRC: set OC_SRC explicitly")
        src = os.path.abspath(derived)
    validate_level_source(level, src, environ=env)
    return level, src


def apply_build_target():
    """Resolve, validate and export OC_LEVEL and OC_SRC before a build/ground command."""
    level, src = resolve_build_target()
    os.environ["OC_LEVEL"] = level
    os.environ["OC_SRC"] = src
    return level, src


def sound_field_path(environ=None):
    """Path to Content/Audio/sound_field.bin for L_World."""
    env = os.environ if environ is None else environ
    if env.get("OC_SOUND_FIELD"):
        return os.path.abspath(env["OC_SOUND_FIELD"])
    if env.get("OC_CONTENT"):
        return os.path.join(os.path.abspath(env["OC_CONTENT"]), "Audio", "sound_field.bin")
    return os.path.join(ue_root(env), "Veloverse", "Content", "Audio", "sound_field.bin")


def touches_l_world_sound_field(level, cmd, *, stage=None, only=None):
    """Whether this command changes ground, coast or trees of /Game/World/L_World."""
    if level.lower() != "/game/world/l_world":
        return False
    if cmd in ("patch-ground", "rebuild-ground"):
        return True
    if cmd == "build-level":
        if stage == "dress" and only:
            return "trees" in only
        return True
    return False


def sound_field_regen_command(src, out):
    """Command to regenerate sound_field.bin from `src` into `out`, or None if unavailable."""
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "make_sound_field.py")
    if all(importlib.util.find_spec(mod) is not None for mod in ("numpy", "scipy", "PIL")):
        return [sys.executable, script, "--src", src, "--out", out]
    nix = shutil.which("nix")
    if nix:
        veloverse = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
        return [
            nix,
            "develop",
            "--offline",
            veloverse,
            "-c",
            "python3",
            script,
            "--src",
            src,
            "--out",
            out,
        ]
    return None


def ensure_sound_field(level, src, cmd, *, stage=None, only=None, dry_run=False):
    """Keep Content/Audio/sound_field.bin current with `src` when changing L_World's ground,
    coast or trees. Regenerates when stale, or fails with one plain message naming the exact
    fix command. In dry_run mode, writes nothing and prints the regeneration step."""
    if not touches_l_world_sound_field(level, cmd, stage=stage, only=only):
        return OK
    out = sound_field_path()
    why = make_sound_field.check_fresh(src, out)
    if dry_run:
        fix = make_sound_field.fix_command(src)
        if why is None:
            say(f"dry run: sound_field.bin is current ({out}); regeneration step: `{fix}`")
        else:
            say(f"dry run: regenerate sound_field.bin from {src} -> {out} (`{fix}`)")
        return OK
    if why is None:
        say(f"sound_field.bin is current ({out})")
        return OK
    regen_cmd = sound_field_regen_command(src, out)
    if regen_cmd is not None:
        say(f"regenerating sound_field.bin from {src} -> {out}")
        proc = subprocess.run(regen_cmd, capture_output=True, text=True)
        if proc.returncode == 0:
            for line in proc.stdout.splitlines():
                say(line)
            why_after = make_sound_field.check_fresh(src, out)
            if why_after is None:
                return OK
            why = why_after
    say(why)
    return FAILED


def ground_files(level=None, content=CONTENT):
    """The level's ground material and instance on disk, named as oc_climb._ground_names names
    them: L_Hero's /Game/Climb/M_ClimbGround, any other level's M_<name>Ground beside it."""
    level = level or os.environ.get("OC_LEVEL") or "/Game/Climb/L_Hero"
    folder, name = level.rsplit("/", 1)
    if level.lower() == "/game/climb/l_hero":
        stems = ("M_ClimbGround", "MI_ClimbGround")
    else:
        stem = name.removeprefix("L_")
        stems = (f"M_{stem}Ground", f"MI_{stem}Ground")
    folder = content + folder.removeprefix("/Game")
    return [f"{folder}/{s}.uasset" for s in stems]


def backup_ground(files, backup=GROUND_BACKUP):
    """Copies the ground's files aside: op_rebuild_ground deletes both before it builds the new
    ones, and an editor crash between the two left the world on WorldGridMaterial (zd11, zd13)."""
    os.makedirs(backup, exist_ok=True)
    for f in files:
        if os.path.exists(f):
            shutil.copy2(f, os.path.join(backup, os.path.basename(f)))


def restore_ground(files, backup=GROUND_BACKUP):
    """Puts back any of the ground's files the rebuild deleted and didn't save again, with
    their owner; returns the names restored."""
    restored = []
    for f in files:
        saved = os.path.join(backup, os.path.basename(f))
        if not os.path.exists(f) and os.path.exists(saved):
            shutil.copy2(saved, f)
            st = os.stat(saved)
            os.chown(f, st.st_uid, st.st_gid)
            restored.append(os.path.basename(f))
    return restored


def cmd_rebuild_ground(ns):
    level, src = apply_build_target()
    dry = bool(getattr(ns, "dry_run", False) or os.environ.get("OC_DRY_RUN"))
    code = ensure_sound_field(level, src, "rebuild-ground", dry_run=dry)
    if code != OK:
        return code
    if dry:
        say(f"dry run: would rebuild-ground on {level} from {src}")
        return OK
    restart_clean(ns)  # no landscape is loaded on a fresh editor: the one safe time to rebuild
    files = ground_files(level, content=os.environ.get("OC_CONTENT") or CONTENT)
    backup_ground(files)
    code = wait(submit("rebuild-ground", {"rebuild_grass": ns.rebuild_grass}), ns.timeout)
    restored = restore_ground(files)
    if restored:
        print(f"restored {', '.join(restored)} from {GROUND_BACKUP}: the rebuild didn't save them")
    if code != OK or ns.no_stills:
        return code
    return run("stills", {"shots": shots(ns), "out": stills_dir()}, ns)


def cmd_reimport_plants(ns):
    restart_clean(ns)  # no level loaded: no grass is drawing with the textures being replaced
    return wait(submit("reimport-plants", {}), ns.timeout)


def cmd_probe(ns):
    return run("probe", {"path": os.path.abspath(ns.path)}, ns)


def cmd_fps(ns):
    args = {"quality": ns.quality, "frames": ns.frames, "shots": shots(ns)}
    args.update(tree_cull=ns.tree_cull, tree_shadows=ns.tree_shadows, tree_wpo=ns.tree_wpo)
    args["tries"] = ns.tries or []
    return run("fps", args, ns)


def cmd_static_trees(ns):
    restart_clean(ns)  # no level loaded: the skeletal trees aren't in use
    return wait(submit("static-trees", {}), ns.timeout)


# The source maps the blade, plant and prop materials read (oc_climb._map_texture). Only
# rebuild-ground --rebuild-grass imports them, so a build after a road change folded the grass
# along the old roads and grew it on the new tarmac (Greenwood 15.1 km, p4_midday, 5 Dec).
# Not canopy.png: no material reads it since it hung the grass build (g7f, v130).
MAPS = ("road_dist", "road_fine", "road_town")
MAP_ASSETS = os.environ.get("OC_MAP_ASSETS") or "/workspace/ue/Veloverse/Content/Climb/Road"


def stale_maps(src, assets=None):
    """The maps in `src` newer than their imports in `assets` (or never imported). None for a
    source with its own asset_root: the shared materials never read its maps."""
    if oc_map.has_asset_root(src):
        return []
    if assets is None:
        assets = os.environ.get("OC_MAP_ASSETS") or MAP_ASSETS
    stale = []
    for name in MAPS:
        png, asset = f"{src}/{name}.png", f"{assets}/{name}.uasset"
        if os.path.exists(png) and (
            not os.path.exists(asset) or os.path.getmtime(png) > os.path.getmtime(asset)
        ):
            stale.append(name)
    return stale


def cmd_build_level(ns):
    """Rebuild OC_LEVEL from OC_SRC (default /Game/World/L_World from world_gen/ride_hub): each
    stage on a freshly restarted editor."""
    if ns.only and ns.stage != "dress":
        # The ground stage starts a fresh level: everything --only leaves out would be lost.
        print("--only needs --stage dress", file=sys.stderr)
        return 2
    level, src = apply_build_target()
    only = [g.strip() for g in ns.only.split(",") if g.strip()] if ns.only else None
    stale = [] if ns.stale_maps_ok else stale_maps(src)
    if stale:
        print(
            f"{', '.join(stale)} changed since the materials imported them: run "
            "rebuild-ground --rebuild-grass first (or pass --stale-maps-ok)",
            file=sys.stderr,
        )
        return 2
    dry = bool(getattr(ns, "dry_run", False) or os.environ.get("OC_DRY_RUN"))
    code = ensure_sound_field(level, src, "build-level", stage=ns.stage, only=only, dry_run=dry)
    if code != OK:
        return code
    stages = [ns.stage] if ns.stage else ("ground", "dress")
    if dry:
        say(f"dry run: would build-level ({', '.join(stages)}) on {level} from {src}")
        return OK
    for stage in stages:
        restart_clean(ns)
        args = {"stage": stage}
        if stage == "dress":
            args["stills"] = not ns.no_stills
            if only:
                args["only"] = only
        code = wait(submit("build-level", args), ns.timeout)
        if code != OK:
            return code
    return OK


def cmd_patch_ground(ns):
    level, src = apply_build_target()
    env_dry = bool(os.environ.get("OC_DRY_RUN"))
    dry = bool(ns.dry_run or env_dry)
    code = ensure_sound_field(level, src, "patch-ground", dry_run=dry)
    if code != OK:
        return code
    if env_dry:
        say(f"dry run: would patch-ground on {level} from {src}")
        return OK
    restart_clean(ns)  # the level loads whole, once
    return wait(submit("patch-ground", {"dry_run": ns.dry_run}), ns.timeout)


def cmd_ride_track(ns):
    restart_clean(ns)  # the track is saved over: the level using it mustn't be open
    return wait(submit("ride-track", {}), ns.timeout)


def cmd_road_look(ns):
    restart_clean(ns)  # materials rebuild on the empty map, never with the road in view
    return wait(submit("road-look", {}), ns.timeout)


def cmd_wait(ns):
    return wait(ns.job, ns.timeout)


def cmd_log(ns):
    say("\n".join(tail(LOG, ns.lines)))
    return OK


def cmd_restart(ns):
    restart_clean(ns)
    say("DONE: the editor is back on the empty map")
    return OK


def cmd_stop(ns):
    return stop_pipeline(ns.boot_timeout)


def known_views():
    """The view names OC_SRC offers (info.json's and features.json's), or None if unreadable."""
    src = os.environ.get("OC_SRC")
    if not src:
        return None
    names = set()
    try:
        with open(f"{src}/info.json") as f:
            info = json.load(f)
        names |= {v[0] for v in info.get("views", [])}
        if os.path.exists(f"{src}/features.json"):
            with open(f"{src}/features.json") as f:
                names |= {v[0] for v in json.load(f).get("views", [])}
    except (OSError, ValueError, TypeError, IndexError):
        return None
    return names


def shots(ns):
    """The --shots list, less any view OC_SRC lacks: a renamed view (feat_sidewalk, h4b on 27
    Nov) failed a whole look after the build instead of losing one still."""
    want = [s for s in (getattr(ns, "shots", None) or "").split(",") if s]
    names = known_views() if want else None
    if names:
        missing = [s for s in want if s not in names]
        if missing:
            say(f"skipping unknown views: {', '.join(missing)}")
            want = [s for s in want if s in names]
            if not want:  # None would shoot every view
                raise SystemExit("none of --shots is a view of OC_SRC")
    return want or None


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawTextHelpFormatter)
    sub = p.add_subparsers(dest="cmd", required=True)

    def add(name, fn, **kw):
        s = sub.add_parser(name, help=kw.pop("help", None))
        s.set_defaults(fn=fn)
        s.add_argument("--timeout", type=float, default=360.0)
        s.add_argument("--boot-timeout", type=float, default=600.0)
        return s

    add("scratch-prune", cmd_scratch_prune, help="prune old/over-cap files in the scratch root")
    s = add(
        "route-regions",
        cmd_route_regions,
        help="print each route's snapped region boundaries in m (no Unreal)",
    )
    s.add_argument("route", nargs="?", help="optional route key (default: all routes)")
    s.add_argument(
        "--src",
        help="world_gen directory with info.json and routes.json (default: $OC_SRC or ride_hub)",
    )
    add("status", cmd_status, help="what is running; starts nothing")
    s = add("look", cmd_look, help="set ground tints (parameters only), then stills")
    s.add_argument("--tint", action="append", metavar="NAME=R,G,B")
    s.add_argument("--grey", action="append", metavar="NAME=F", help="0 keeps the hue, 1 is grey")
    s.add_argument(
        "--grass", nargs=2, type=float, metavar=("DENSITY", "CULL"), help="factors on the table"
    )
    s.add_argument(
        "--grass-layer",
        action="append",
        metavar="LAYER",
        help="apply --grass to this layer only (repeatable), e.g. '--grass 0 1 --grass-layer "
        "Grass' to see what one layer grows",
    )
    s.add_argument(
        "--grass-slug",
        action="append",
        metavar="SLUG",
        help="apply --grass to this scan only (repeatable), e.g. '--grass 0 1 --grass-slug fern' "
        "to see what one scan grows",
    )
    s.add_argument(
        "--fog",
        type=float,
        nargs="+",
        metavar="F",
        help="height fog: DENSITY [FALLOFF]; the defaults are 0.02 and 0.2",
    )
    s.add_argument(
        "--post",
        action="append",
        metavar="KEY=F",
        help="light and grade: exposure, contrast, saturation, vignette, fog_start (m),"
        " volumetric (0/1), shafts, sky, sun (see oc_climb.POST_KEYS)",
    )
    s.add_argument("--plants", metavar="R,G,B", help="every plant's colour multiplier, 1 neutral")
    s.add_argument(
        "--plant-param",
        action="append",
        metavar="NAME=F|R,G,B",
        help="a parameter on every plant MI, e.g. TranslucencyTint=0.3,0.35,0.2 or Grey=0.4",
    )
    s.add_argument(
        "--blade-param",
        action="append",
        metavar="NAME=F|R,G,B",
        help="a parameter on MI_Blade, the blade grass, e.g. 'Tip colour=0.2,0.35,0.06'",
    )
    s.add_argument(
        "--ground-param",
        action="append",
        metavar="NAME=F|R,G,B",
        help="a parameter on the level's ground instance (MI_ClimbGround on L_Hero), "
        "e.g. 'Forest steep=0.5,0.42,0.35'",
    )
    s.add_argument(
        "--prop-param",
        action="append",
        metavar="SLUG:NAME=F|R,G,B",
        help="a parameter on one prop's MI (M_MS_Prop), e.g. tundra_boulder:Tint=1,0,0",
    )
    s.add_argument(
        "--variant",
        action="append",
        metavar="NAME:PARAM=F|R,G,B[;...]",
        help="after the stills, set these parameters (the ground's, or blade./plant./post. "
        "then a name) and shoot the same views into OC_STILLS/NAME, in the same editor; repeat "
        "for an A/B/C or a grid in one look",
    )
    s.add_argument("--no-stills", action="store_true")
    s.add_argument("--shots")
    add(
        "reimport-plants",
        cmd_reimport_plants,
        help="re-import the plants' D textures from fab_prep",
    )
    s = add("stills", cmd_stills, help="stills from the editor viewport")
    s.add_argument("--shots")
    s = add("rebuild-ground", cmd_rebuild_ground, help="restart on the empty map, rebuild, stills")
    s.add_argument("--no-stills", action="store_true")
    s.add_argument("--rebuild-grass", action="store_true")
    s.add_argument(
        "--dry-run",
        action="store_true",
        help="validate level/data and show the sound-field step without starting Unreal",
    )
    s.add_argument("--shots")
    s = add(
        "build-level",
        cmd_build_level,
        help="rebuild OC_LEVEL from OC_SRC (default L_World from ride_hub)",
    )
    s.set_defaults(timeout=1800.0)  # the ground stage imports the landscape: minutes
    s.add_argument("--stage", choices=("ground", "dress"), help="only this stage (default both)")
    s.add_argument(
        "--no-stills", action="store_true", help="skip the stills: a look after it shoots them"
    )
    s.add_argument(
        "--only",
        help="with --stage dress: rebuild only these groups (roads, features, trees; comma "
        "separated) and leave the rest standing",
    )
    s.add_argument(
        "--stale-maps-ok",
        action="store_true",
        help="build even though a road or canopy map is newer than its imported texture",
    )
    s.add_argument(
        "--dry-run",
        action="store_true",
        help="validate level/data and show the sound-field step without starting Unreal",
    )
    s = add("build-test", cmd_build_test, help="build a small test level (snow, gravel, street)")
    s.set_defaults(timeout=1800.0)
    s.add_argument("name", choices=tuple(TEST_LEVELS))
    s.add_argument(
        "--out",
        help="stills dir for a later render-test (default scratch/<ticket>/test_stills/NAME)",
    )
    s = add("render-test", cmd_render_test, help="render a named test level at its fixed view")
    s.set_defaults(timeout=1200.0)
    s.add_argument("name", choices=tuple(TEST_LEVELS))
    s.add_argument(
        "--out", help="output dir for the still (default scratch/<ticket>/test_stills/NAME)"
    )
    add("static-trees", cmd_static_trees, help="static Nanite copies of the PVE trees")
    s = add(
        "patch-ground",
        cmd_patch_ground,
        help="bring the level's landscape to OC_SRC's heights and weights where they differ",
    )
    s.add_argument("--dry-run", action="store_true", help="only log what differs")
    add("ride-track", cmd_ride_track, help="rewrite the level's DA_RideTrack only")
    add("road-look", cmd_road_look, help="rebuild the road and path materials only")
    s = add("probe", cmd_probe, help="run a read-only inspection script from scratch/qa")
    s.add_argument("path")
    s = add("fps", cmd_fps, help="frame times at each still's view (quality 0 Low .. 3 Epic)")
    s.add_argument("--quality", type=int, default=0)
    s.add_argument("--frames", type=int, default=240)
    s.add_argument("--tree-cull", type=float, help="tree draw distance in m for this run")
    s.add_argument("--tree-shadows", type=int, choices=(0, 1))
    s.add_argument("--tree-wpo", type=int, choices=(0, 1), help="tree wind (world position offset)")
    s.add_argument(
        "--try",
        dest="tries",
        action="append",
        metavar="LABEL=CVAR VALUE[;CVAR VALUE]",
        help="also measure each view with these cvars, one --try at a time (repeatable)",
    )
    s.add_argument("--shots")
    s = add("wait", cmd_wait, help="resume waiting for a job after a timeout")
    s.add_argument("job")
    s = add("log", cmd_log, help="the editor log tail")
    s.add_argument("lines", nargs="?", type=int, default=60)
    add("restart", cmd_restart, help="restart the editor onto the empty map")
    add("stop", cmd_stop, help="stop the editor and the supervisor")
    s = add("job-end", cmd_job_end, help="close the editor this kanban job started")
    s.add_argument("--wait", type=float, default=JOB_END_WAIT)
    s.add_argument("--after", type=int, help="first wait for this process to exit")
    s.add_argument("--run", help="this job_run invocation's VV_JOB_RUN marker to stop")
    ns = p.parse_args(argv)
    prepare_scratch_env()
    if ns.cmd in (
        "look",
        "stills",
        "rebuild-ground",
        "build-level",
        "build-test",
        "render-test",
        "fps",
    ):
        prune_scratch_quiet()
    try:
        code = ns.fn(ns)
    except ValueError as e:
        say(f"error: {e}")
        code = FAILED
    sys.exit(code)


if __name__ == "__main__":
    main()
