"""syntax_check.py on a throwaway checkout and engine: no Unreal, no vv."""

import json
import os
import subprocess

import pytest
import syntax_check

REFLECTED = "USTRUCT()\nstruct FThing {};\n"


def test_a_changed_header_reaches_its_includers_and_generated_code(tmp_path):
    module = tmp_path / "Ride"
    units, pawn, cpp, other, alone = (
        module / n for n in ("Units.h", "Pawn.h", "Pawn.cpp", "Other.cpp", "Alone.h")
    )
    sources = {
        units: "",
        pawn: '#include "Units.h"\n' + REFLECTED,
        cpp: '#include "Pawn.h"\n',
        other: "",
        alone: "",
    }

    assert syntax_check.select([units], sources, [module]) == ([cpp], [module], {})
    assert syntax_check.select([other], sources, [module]) == ([other], [], {})
    assert syntax_check.select([], sources, [module]) == ([], [], {})
    assert syntax_check.select([], sources, [module], True) == ([other, cpp], [module], {})

    rules = module / "Ride.Build.cs"
    cpps, generated, unchecked = syntax_check.select([alone, rules], sources, [module])
    assert (cpps, generated, sorted(unchecked)) == ([], [], [alone, rules])


def test_a_deleted_header_still_checks_its_includers(tmp_path):
    cpp = tmp_path / "Pawn.cpp"
    gone = tmp_path / "Gone.h"
    assert syntax_check.select([gone], {cpp: '#include "Gone.h"\n'}, [tmp_path])[0] == [cpp]


def test_the_real_compile_becomes_a_check_that_writes_nothing():
    template = "\n".join(
        [
            "-c",
            '-I"/shared/UHT"',
            '-include-pch "/shared/pch.gch"',
            '"/shared/Old.cpp"',
            '-MD -MF"/shared/Old.cpp.d"',
            '-o "/shared/Old.cpp.o"',
        ]
    )
    lines = syntax_check.response_lines(template, "/mine/New.cpp", {"/shared/UHT": "/private"})

    assert '-I"/private"' in lines and "-fsyntax-only" in lines
    assert '-include-pch "/shared/pch.gch"' in lines
    assert lines.endswith('"/mine/New.cpp"\n')
    assert not any(x in lines for x in ("Old.cpp", "-MD", "-o ", "\n-c\n"))


def test_the_sandbox_only_lets_the_private_folder_be_written(tmp_path, monkeypatch):
    monkeypatch.delenv("OC_SYNTAX_NO_SANDBOX", raising=False)
    monkeypatch.setattr(syntax_check.shutil, "which", lambda name: "bwrap")
    command = syntax_check.sandbox(tmp_path)

    writable = [command[i + 1] for i, word in enumerate(command) if word == "--bind"]
    assert writable == [str(tmp_path / "tmp"), str(tmp_path)]
    assert command[command.index("--ro-bind") + 1] == "/"


def script(path, body):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(f"#!/bin/sh\n{body}\n")
    path.chmod(0o755)


@pytest.fixture
def checkout(tmp_path, monkeypatch):
    """A checkout with one module, a project built from it, and an engine whose clang fails on
    any source that says BROKEN."""
    # A git hook exports GIT_DIR and friends, which would aim the test's git at the real repository.
    for name in [n for n in os.environ if n.startswith("GIT_")]:
        monkeypatch.delenv(name)
    monkeypatch.setenv("GIT_CONFIG_GLOBAL", os.devnull)
    veloverse = tmp_path / "checkout" / "veloverse"
    source = veloverse / "Veloverse" / "Source"
    (source / "Ride" / "Private").mkdir(parents=True)
    (source / "Ride" / "Private" / "Ride.cpp").write_text("int Ride;\n")
    project = tmp_path / "project"
    build = project / "Intermediate/Build/Linux"
    (build / "VeloverseEditor").mkdir(parents=True)
    (project / "Source").symlink_to(source)
    (project / "Veloverse.uproject").write_text("{}")
    module = {
        "Name": "Ride",
        "SaveExportedHeaders": True,
        "BaseDirectory": str(project / "Source/Ride"),
        "OutputDirectory": "/shared/UHT",
    }
    manifest = build / "VeloverseEditor/VeloverseEditor.uhtmanifest"
    manifest.write_text(json.dumps({"Modules": [module]}))
    responses = build / "x64/UnrealEditor/Development/Ride"
    responses.mkdir(parents=True)
    (responses / "Ride.cpp.o.rsp").write_text('--sysroot="../sdk"\n-c\n"Ride.cpp"\n')

    engine = tmp_path / "ue" / "Engine"
    (engine / "Source").mkdir(parents=True)
    script(engine / "Binaries/ThirdParty/DotNet/1/linux-x64/dotnet", "exit 0")
    script(
        engine / "sdk/bin/clang++",
        'src=$(tail -n 1 "${1#@}" | tr -d \'"\')\n! grep -H BROKEN "$src"',
    )
    monkeypatch.setattr(syntax_check, "VELOVERSE", veloverse)
    monkeypatch.setattr(syntax_check, "SOURCE", source)
    monkeypatch.setattr(syntax_check, "PROJECT", project)
    monkeypatch.setenv("UE_ROOT", str(tmp_path / "ue"))
    monkeypatch.setenv("OC_SYNTAX_NO_SANDBOX", "1")
    return veloverse


def test_checks_what_git_says_changed_and_reports_failures(checkout, capsys):
    def git(*args):
        identity = ["-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"]
        subprocess.run(["git", "-C", checkout.parent, *identity, *args], check=True)

    git("init", "-q", "-b", "master")
    git("add", "veloverse")
    git("commit", "-qm", "base")
    assert syntax_check.main([]) == 0
    assert "no changed C++" in capsys.readouterr().out

    new = checkout / "Veloverse/Source/Ride/Private/New.cpp"
    new.write_text("int New;\n")  # untracked
    assert syntax_check.main([]) == 0
    assert "PASSED: 1 " in capsys.readouterr().out

    new.write_text("BROKEN\n")
    assert syntax_check.main([]) == 1
    out = capsys.readouterr().out
    assert "FAIL Veloverse/Source/Ride/Private/New.cpp" in out and "Ride.cpp (" not in out


def test_a_project_built_from_elsewhere_is_not_checked(checkout, capsys):
    link = syntax_check.PROJECT / "Source"
    link.unlink()
    link.symlink_to(checkout)
    assert syntax_check.main(["--all"]) == 2
    assert "NOT CHECKED" in capsys.readouterr().out
