"""Guard veloverse's dev shell against leaking PYTHONPATH into git hooks."""

from __future__ import annotations

from pathlib import Path

FLAKE = Path(__file__).resolve().parent.parent / "flake.nix"


def test_dev_shell_does_not_export_pythonpath() -> None:
    text = FLAKE.read_text(encoding="utf-8")
    _, marker, dev_shell = text.partition("devShells.${system}.default")
    assert marker, "devShells.${system}.default not found in flake.nix"
    shell_hook = dev_shell.partition("shellHook = ''")[2]
    assert shell_hook, "shellHook not found in devShells.${system}.default"
    code_lines = [line for line in shell_hook.splitlines() if not line.lstrip().startswith("#")]
    assert not any("export PYTHONPATH" in line for line in code_lines), (
        "devShell shellHook must not export PYTHONPATH; it leaks into prek's "
        "Python hooks (pytest/ty) and Blender's Python."
    )


def test_dev_shell_includes_ffmpeg() -> None:
    text = FLAKE.read_text(encoding="utf-8")
    _, marker, dev_shell = text.partition("devShells.${system}.default")
    assert marker, "devShells.${system}.default not found in flake.nix"
    packages = dev_shell.partition("shellHook = ''")[0]
    assert "pkgs.ffmpeg" in packages, "pkgs.ffmpeg missing from devShells.${system}.default"
