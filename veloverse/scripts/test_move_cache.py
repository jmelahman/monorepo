"""Tests for move_cache.py and cache_dir, on made-up trees. Nothing real is touched."""

from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

import cache_dir
import move_cache
import pytest

HERE = Path(__file__).resolve().parent


def tree(home: Path) -> tuple[Path, Path]:
    """The shape of the real folders: veloverse already holds unreal/."""
    old, new = home / ".cache" / "opencycle", home / ".cache" / "veloverse"
    hub = old / "world_gen" / "ride_hub"
    hub.mkdir(parents=True)
    (hub / "road.gltf").write_text("road")
    test = old / "world_gen" / "ride_test"
    test.mkdir()
    (test / "road.gltf").symlink_to(hub / "road.gltf")
    (test / "hub").symlink_to(hub)
    (old / "fab").mkdir()
    (old / "local.env").write_text("A=1")
    (old / "README.md").symlink_to("/workspace/veloverse/README.md")
    (new / "unreal" / "ddc").mkdir(parents=True)
    return old, new


def empty_proc(tmp_path: Path) -> str:
    proc = tmp_path / "proc"
    proc.mkdir(exist_ok=True)
    return str(proc)


def run(home: Path, tmp_path: Path, *args: str) -> int:
    return move_cache.main(["--home", str(home), "--proc", empty_proc(tmp_path), *args])


def snapshot(root: Path) -> list[tuple[str, str]]:
    out = []
    for folder, dirs, files in os.walk(root):
        for name in dirs + files:
            path = os.path.join(folder, name)
            what = os.readlink(path) if os.path.islink(path) else str(os.lstat(path).st_ino)
            out.append((os.path.relpath(path, root), what))
    return sorted(out)


def test_dry_run_lists_and_changes_nothing(tmp_path, capsys):
    tree(tmp_path)
    before = snapshot(tmp_path / ".cache")
    assert run(tmp_path, tmp_path) == 0
    out = capsys.readouterr().out
    assert "would rename opencycle/fab -> veloverse/fab" in out
    assert "would make 2 links relative" in out
    assert "0 clashes" in out
    assert snapshot(tmp_path / ".cache") == before


def test_apply_moves_by_rename_fixes_links_and_leaves_the_old_path(tmp_path):
    old, new = tree(tmp_path)
    inode = (old / "world_gen" / "ride_hub" / "road.gltf").stat().st_ino
    assert run(tmp_path, tmp_path, "--apply") == 0
    assert os.readlink(old) == "veloverse"
    assert (new / "unreal" / "ddc").is_dir()
    assert (new / "local.env").read_text() == "A=1"
    assert (new / "world_gen" / "ride_hub" / "road.gltf").stat().st_ino == inode
    test = new / "world_gen" / "ride_test"
    assert os.readlink(test / "road.gltf") == "../ride_hub/road.gltf"
    assert os.readlink(test / "hub") == "../ride_hub"
    assert (test / "road.gltf").read_text() == "road"
    assert os.readlink(new / "README.md") == "/workspace/veloverse/README.md"
    assert (old / "local.env").read_text() == "A=1"
    after = snapshot(tmp_path / ".cache")
    assert run(tmp_path, tmp_path, "--apply") == 0
    assert snapshot(tmp_path / ".cache") == after


def test_folders_in_both_are_merged(tmp_path):
    old, new = tree(tmp_path)
    (old / "unreal" / "other").mkdir(parents=True)
    assert run(tmp_path, tmp_path, "--apply") == 0
    assert (new / "unreal" / "other").is_dir()
    assert (new / "unreal" / "ddc").is_dir()


@pytest.mark.parametrize("kind", ["file", "folder_over_file", "link"])
def test_a_clash_stops_everything(tmp_path, capsys, kind):
    _, new = tree(tmp_path)
    if kind == "file":
        (new / "local.env").write_text("B=2")
    elif kind == "folder_over_file":
        (new / "fab").write_text("B=2")
    else:
        (new / "local.env").symlink_to("nowhere")
    before = snapshot(tmp_path / ".cache")
    assert run(tmp_path, tmp_path) == 1
    assert run(tmp_path, tmp_path, "--apply") == 1
    assert "CLASH" in capsys.readouterr().err
    assert snapshot(tmp_path / ".cache") == before


def test_rename_never_replaces(tmp_path):
    (tmp_path / "a").write_text("a")
    (tmp_path / "b").write_text("b")
    with pytest.raises(FileExistsError):
        move_cache.rename_new(str(tmp_path / "a"), str(tmp_path / "b"))
    assert (tmp_path / "b").read_text() == "b"


def test_an_interrupted_move_is_finished_by_running_again(tmp_path):
    old, new = tree(tmp_path)
    (old / "world_gen").rename(new / "world_gen")
    assert run(tmp_path, tmp_path, "--apply") == 0
    assert os.readlink(old) == "veloverse"
    assert (new / "world_gen" / "ride_test" / "road.gltf").read_text() == "road"


def test_without_a_new_folder_the_old_one_is_renamed(tmp_path):
    old = tmp_path / ".cache" / "opencycle"
    (old / "fab").mkdir(parents=True)
    assert run(tmp_path, tmp_path, "--apply") == 0
    assert os.readlink(old) == "veloverse"
    assert (tmp_path / ".cache" / "veloverse" / "fab").is_dir()


def test_an_old_link_to_somewhere_else_is_refused(tmp_path):
    (tmp_path / ".cache" / "veloverse").mkdir(parents=True)
    (tmp_path / "disk").mkdir()
    (tmp_path / ".cache" / "opencycle").symlink_to(tmp_path / "disk")
    assert run(tmp_path, tmp_path, "--apply") == 1


def held(home: Path, code: str, *argv: str, env: dict | None = None):
    """A process that uses the tree until its stdin closes."""
    script = f"import sys\n{code}\nprint('ready', flush=True)\nsys.stdin.read()"
    child = subprocess.Popen(
        [sys.executable, "-c", script, *argv],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        env={"PATH": os.environ["PATH"], **(env or {})},
        cwd=home,
    )
    assert child.stdout.readline() == b"ready\n"
    return child


def uses_of(home: Path, child) -> tuple[list[str], list[str]]:
    cache = home / ".cache"
    uses, sessions, _ = move_cache.busy([str(cache / "opencycle"), str(cache / "veloverse")])
    return [u for u in uses if u.startswith(f"pid {child.pid} ")], sessions


@pytest.mark.parametrize("how", ["open", "cwd", "argument", "job"])
def test_a_process_using_the_folder_is_found(tmp_path, how):
    old, _ = tree(tmp_path)
    code, argv, env = "", [], None
    if how == "open":
        code = f"f = open({str(old / 'local.env')!r})"
    elif how == "cwd":
        code = f"import os; os.chdir({str(old / 'fab')!r})"
    elif how == "argument":
        argv = [f"--shared-dir={old / 'fab'}"]
    else:
        env = {"KANBAN_JOB_ID": "7"}
    child = held(tmp_path, code, *argv, env=env)
    try:
        assert uses_of(tmp_path, child)[0]
    finally:
        child.communicate()
    assert not uses_of(tmp_path, child)[0]


def test_a_mention_in_a_text_is_no_use_and_sessions_are_listed(tmp_path):
    old, _ = tree(tmp_path)
    prompt = f"please look at {old} today"
    child = held(tmp_path, "", prompt, env={"KANBAN_SESSION_ID": "made-up-session"})
    try:
        uses, sessions = uses_of(tmp_path, child)
    finally:
        child.communicate()
    assert not uses
    assert "made-up-session" in sessions


def test_apply_refuses_what_is_in_use(tmp_path, capsys):
    tree(tmp_path)
    proc = tmp_path / "proc"
    (proc / "42" / "fd").mkdir(parents=True)
    (proc / "42" / "cmdline").write_bytes(b"/engine/UnrealEditor-Cmd\0")
    before = snapshot(tmp_path / ".cache")
    assert move_cache.main(["--home", str(tmp_path), "--proc", str(proc), "--apply"]) == 1
    assert "in use" in capsys.readouterr().err
    assert snapshot(tmp_path / ".cache") == before


def test_apply_refuses_sessions_unless_told_they_are_idle(tmp_path):
    old, _ = tree(tmp_path)
    proc = tmp_path / "proc"
    (proc / "42" / "fd").mkdir(parents=True)
    (proc / "42" / "cmdline").write_bytes(b"claude\0")
    (proc / "42" / "environ").write_bytes(b"KANBAN_SESSION_ID=s1\0")
    args = ["--home", str(tmp_path), "--proc", str(proc), "--apply"]
    assert move_cache.main(args) == 1
    assert not old.is_symlink()
    assert move_cache.main([*args, "--idle-sessions-ok"]) == 0
    assert old.is_symlink()


def test_a_bind_mount_of_the_folder_is_found(tmp_path):
    proc = tmp_path / "proc"
    (proc / "self").mkdir(parents=True)
    (proc / "42" / "fd").mkdir(parents=True)
    (proc / "self" / "mountinfo").write_text("1 0 8:1 / / rw - ext4 /dev/x rw\n")
    (proc / "42" / "cmdline").write_bytes(b"virtiofsd\0")
    (proc / "42" / "mountinfo").write_text(
        "9 0 8:1 /home/u/.cache/opencycle/Veloverse/Content / ro - ext4 /dev/x rw\n"
    )
    uses, _, _ = move_cache.busy(["/home/u/.cache/opencycle"], str(proc))
    assert uses == ["pid 42 (virtiofsd) has it mounted at /"]


@pytest.mark.parametrize("state", ["neither", "old", "both", "moved", "old_gone", "relocated"])
def test_shell_and_python_resolve_the_same_folder(tmp_path, state):
    cache = tmp_path / ".cache"
    cache.mkdir()
    if state in ("old", "both"):
        (cache / "opencycle").mkdir()
    if state in ("both", "moved", "old_gone", "relocated"):
        (cache / "veloverse").mkdir()
    if state == "moved":
        (cache / "opencycle").symlink_to("veloverse")
    if state == "relocated":
        (tmp_path / "disk").mkdir()
        (cache / "opencycle").symlink_to(tmp_path / "disk")
    want = str(cache / ("opencycle" if state in ("old", "both", "relocated") else "veloverse"))
    shell = subprocess.run(
        ["bash", str(HERE / "cache_dir.sh"), str(tmp_path)],
        capture_output=True,
        text=True,
        check=True,
    ).stdout.strip()
    assert shell == cache_dir.ue_dir(str(tmp_path)) == want
