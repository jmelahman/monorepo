#!/usr/bin/env python3
"""Compile-check this checkout's Unreal C++ without an Unreal job or an editor. Run it through
scripts/syntax_check.sh, which enters vv.

It borrows from the last real build, read only: the engine's clang, the flags and definitions in
the project's response files, the shared precompiled header and the UHT manifest. Generated headers
are never borrowed: UnrealHeaderTool makes them from this checkout into a private folder, so
another worktree's build can't poison the check. UHT and clang run in a bwrap where only that
folder is writable, so nothing in the engine or the shared project can change.

Checked: changed .cpp files, the .cpp files that include a changed header (directly or not) and
the generated code of a module whose reflected headers that reaches. "Changed" is against the
merge base with master, including uncommitted and untracked files. Nothing is linked.
"""

import argparse
import concurrent.futures
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

VELOVERSE = Path(__file__).resolve().parent.parent
PROJECT = Path(os.environ.get("OC_SYNTAX_PROJECT") or "/workspace/ue/Veloverse")
SOURCE = VELOVERSE / "Veloverse" / "Source"
INCLUDE = re.compile(r'^\s*#\s*include\s+["<]([^">]+)[">]', re.M)
REFLECTED = re.compile(r"^\s*U(CLASS|STRUCT|ENUM|INTERFACE|DELEGATE)\b", re.M)
PCH_TROUBLE = re.compile(r"PCH file|precompiled header|has been modified since the precompiled")
HEADERS = (".h", ".inl")


class Unavailable(Exception):
    """The check can't run; the message says why."""


def git(*args):
    done = subprocess.run(["git", "-C", str(VELOVERSE), *args], capture_output=True, text=True)
    if done.returncode:
        raise Unavailable(f"git {' '.join(args)}: {done.stderr.strip()}")
    return done.stdout


def changed_files(base):
    """Paths under veloverse/Veloverse that differ from `base`, relative to Source."""
    if base is None:
        base = git("merge-base", "HEAD", "master").strip()
    out = git("diff", "--name-only", "--no-renames", "--relative", "-z", base, "--", "Veloverse")
    out += git("ls-files", "--others", "--exclude-standard", "-z", "--", "Veloverse")
    paths = [VELOVERSE / p for p in out.split("\0") if p]
    return [p for p in paths if p.is_relative_to(SOURCE) or p.suffix == ".uproject"]


def select(changed, sources, modules, everything=False):
    """What to compile for the changed paths.

    `sources` maps each existing source file to its text, `modules` lists the module folders.
    Returns (cpp files, modules whose generated code to compile, {path: why it isn't checked}).
    """
    unchecked = {}
    touched = set()
    for path in changed:
        if path.suffix in HEADERS or path.suffix == ".cpp":
            if not any(path.is_relative_to(m) for m in modules):
                unchecked[path] = "not in a module of the last build"
            else:
                touched.add(path)
        else:
            unchecked[path] = "not C++; the flags used are the last real build's"
    includes = {p: {Path(i).name for i in INCLUDE.findall(t)} for p, t in sources.items()}
    affected = set(sources) if everything else includers(touched, includes)
    cpps = sorted(p for p in affected if p.suffix == ".cpp")
    generated = sorted(
        m
        for m in modules
        if any(
            p.suffix == ".h"
            and p.is_relative_to(m)
            and (everything or REFLECTED.search(sources[p]))
            for p in affected
        )
    )
    for path in touched:
        plain = path in sources and not REFLECTED.search(sources[path])
        orphan = not any(p.suffix == ".cpp" for p in includers({path}, includes))
        if plain and orphan and path.suffix in HEADERS:
            unchecked[path] = "no .cpp includes it"
    return cpps, generated, unchecked


def includers(touched, includes):
    """The existing files among `touched`, and every file that includes a touched header.

    Matched by file name, which can only add files. A deleted header still counts.
    """
    found = {p for p in touched if p in includes}
    names = {p.name for p in touched if p.suffix in HEADERS}
    while names:
        more = {p for p, inc in includes.items() if inc & names} - found
        found |= more
        names = {p.name for p in more if p.suffix in HEADERS}
    return found


def response_lines(template, source, renames):
    """A real compile's response file, turned into a syntax check of `source`.

    `renames` moves quoted paths: the shared UHT folders to the private ones.
    """
    lines = []
    for line in template.splitlines():
        if line == "-c" or line.startswith(("-MD", "-MF", "-o ")):
            continue
        if line.startswith('"') and line.endswith('.cpp"'):
            continue
        for old, new in renames.items():
            line = line.replace(f'"{old}"', f'"{new}"')
        lines.append(line)
    lines += ["-fsyntax-only", "-fno-color-diagnostics", "-Wno-unused-command-line-argument"]
    return "\n".join([*lines, f'"{source}"']) + "\n"


def sandbox(private):
    """The command prefix under which only `private` (and a /tmp inside it) can be written."""
    if os.environ.get("OC_SYNTAX_NO_SANDBOX"):  # for the tests
        return []
    bwrap = shutil.which("bwrap")
    if not bwrap:
        raise Unavailable("bwrap not found, so the shared folders can't be protected")
    (private / "tmp").mkdir(exist_ok=True)
    return [
        bwrap,
        "--die-with-parent",
        *("--ro-bind", "/", "/"),
        *("--dev-bind", "/dev", "/dev"),
        *("--proc", "/proc"),
        *("--bind", str(private / "tmp"), "/tmp"),
        *("--bind", str(private), str(private)),
        "--",
    ]


def run(command, private, cwd, limit):
    env = dict(
        os.environ,
        HOME=str(private / "home"),
        XDG_CONFIG_HOME=str(private / "home/.config"),
        TMPDIR="/tmp",
        DOTNET_CLI_TELEMETRY_OPTOUT="1",
    )
    if os.environ.get("OC_SYNTAX_NO_SANDBOX"):
        env["TMPDIR"] = str(private)
    try:
        done = subprocess.run(
            [*sandbox(private), *command],
            cwd=cwd,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            errors="replace",
            timeout=limit,
        )
    except subprocess.TimeoutExpired:
        raise Unavailable(f"{Path(command[0]).name} ran over {limit} s") from None
    return done.returncode, done.stdout


def generate_headers(engine, private, manifest, limit):
    """Runs UHT over this checkout's headers into `private`. Returns {shared folder: private}."""
    renames = {}
    for module in manifest["Modules"]:
        if not module["SaveExportedHeaders"]:
            continue  # An engine module: UHT only reads it.
        name, base = module["Name"], SOURCE / module["Name"]
        seen = Path(module["BaseDirectory"])
        lists = {k: [] for k in ("ClassesHeaders", "PublicHeaders", "InternalHeaders")}
        lists["PrivateHeaders"] = []
        for header in sorted(base.rglob("*.h")):
            if REFLECTED.search(header.read_text(errors="replace")):
                relative = header.relative_to(base)
                key = f"{relative.parts[0]}Headers"
                lists[key if key in lists else "PrivateHeaders"].append(str(seen / relative))
        out = private / "uht" / name
        out.mkdir(parents=True)
        renames[module["OutputDirectory"]] = str(out)
        module.update(
            lists, OutputDirectory=str(out), GeneratedCPPFilenameBase=str(out / f"{name}.gen")
        )
    manifest["ExternalDependenciesFile"] = str(private / "uht" / "deps")
    (private / "manifest.uhtmanifest").write_text(json.dumps(manifest))
    # A private project file, or UnrealBuildTool writes its config cache into the shared one.
    (private / "project").mkdir()
    shutil.copyfile(PROJECT / "Veloverse.uproject", private / "project" / "Veloverse.uproject")
    dotnet = sorted((engine / "Binaries/ThirdParty/DotNet").glob("*/linux-x64/dotnet"))
    if not dotnet:
        raise Unavailable(f"no dotnet under {engine}")
    code, output = run(
        [
            str(dotnet[-1]),
            str(engine / "Binaries/DotNET/UnrealBuildTool/UnrealBuildTool.dll"),
            "-Mode=UnrealHeaderTool",
            str(private / "project" / "Veloverse.uproject"),
            str(private / "manifest.uhtmanifest"),
            "-NoMutex",
            "-NoLog",
        ],
        private,
        engine / "Source",
        limit,
    )
    return code, output, renames


def parallel_jobs(wanted):
    """At most `wanted`, and one per 3 GB of free memory."""
    try:
        meminfo = Path("/proc/meminfo").read_text()
        free = int(re.search(r"MemAvailable:\s+(\d+)", meminfo).group(1)) // (3 << 20)
    except (OSError, AttributeError):
        return 1
    return max(1, min(wanted, free))


def shown(text):
    """Paths as the worker knows them."""
    for seen in (str(PROJECT / "Source"), str(SOURCE)):
        text = text.replace(seen, "veloverse/Veloverse/Source")
    return text


def checkout_path(name):
    """A FILE argument as a path under this checkout, which vv also shows at /workspace."""
    path = Path(name).resolve()
    host = os.environ.get("VV_WORKSPACE")
    if host and path.is_relative_to(host):
        path = VELOVERSE.parent / path.relative_to(host)
    return path


def check(args, private):
    start = time.monotonic()
    engine = Path(os.environ.get("UE_ROOT") or "") / "Engine"
    build = PROJECT / "Intermediate/Build/Linux"
    manifest_path = build / "VeloverseEditor/VeloverseEditor.uhtmanifest"
    if not manifest_path.is_file():
        raise Unavailable(f"no {manifest_path}: build_editor.sh has to have run once")
    if not (PROJECT / "Source").samefile(SOURCE):
        raise Unavailable(f"{PROJECT}/Source isn't this checkout's {SOURCE}")
    manifest = json.loads(manifest_path.read_text())
    modules = [SOURCE / m["Name"] for m in manifest["Modules"] if m["SaveExportedHeaders"]]
    sources = {
        p: p.read_text(errors="replace")
        for m in modules
        for p in m.rglob("*")
        if p.suffix in (".cpp", *HEADERS)
    }
    if args.files:
        changed = [checkout_path(f) for f in args.files]
        if missing := [str(p) for p in changed if p not in sources]:
            raise Unavailable(f"not a source file of this checkout: {', '.join(missing)}")
    else:
        changed = [] if args.all else changed_files(args.base)
    cpps, generated, unchecked = select(changed, sources, modules, args.all)
    for path, why in sorted(unchecked.items()):
        print(f"NOT CHECKED {path.relative_to(VELOVERSE)}: {why}")
    if not cpps and not generated:
        if not unchecked:
            print("no changed C++ to check (--all checks everything)")
        return 2 if unchecked else 0

    code, output, renames = generate_headers(engine, private, manifest, args.timeout)
    if code:
        lines = [x for x in output.splitlines() if re.search(r"error|exception", x, re.I)]
        print(shown("\n".join(lines or output.splitlines()[-20:])))
        print(f"FAILED: UnrealHeaderTool (exit {code}); no C++ was compiled")
        return 1
    print(f"generated headers in {time.monotonic() - start:.0f} s")

    units = []  # (label, module, source)
    for cpp in cpps:
        module = next(m.name for m in modules if cpp.is_relative_to(m))
        seen = PROJECT / "Source" / cpp.relative_to(SOURCE)
        units.append((str(cpp.relative_to(VELOVERSE)), module, seen))
    for m in generated:
        files = sorted((private / "uht" / m.name).glob("*.gen.cpp"))
        unit = private / f"Module.{m.name}.gen.cpp"
        unit.write_text("".join(f'#include "{f}"\n' for f in files))
        units.append((f"{m.name} generated code", m.name, unit))

    commands = []
    for index, (label, module, source) in enumerate(units):
        folder = build / "x64/UnrealEditor/Development" / module
        # Any of the module's real compiles will do: they differ only in the file names.
        real = sorted(p for p in folder.glob("*.cpp.o.rsp") if ".gen." not in p.name)
        if not real:
            raise Unavailable(f"no response file in {folder}: build_editor.sh has to have run")
        template = real[0].read_text()
        flags = template
        # The include paths are in a second, shared response file.
        for shared in re.findall(r'^@"(.+)"$', template, re.M):
            text = Path(shared).read_text()
            flags += text
            for old, new in renames.items():
                text = text.replace(f'"{old}"', f'"{new}"')
            (private / f"{module}.Shared.rsp").write_text(text)
            template = template.replace(f'@"{shared}"', f'@"{private}/{module}.Shared.rsp"')
        rsp = private / f"{index}.rsp"
        rsp.write_text(response_lines(template, source, renames))
        sysroot = re.search(r'--sysroot="(.+)"', flags)
        if not sysroot:
            raise Unavailable(f"no --sysroot in {real[0]}, so no compiler")
        clang = (engine / "Source" / sysroot.group(1) / "bin/clang++").resolve()
        commands.append((label, [str(clang), f"@{rsp}"]))

    def compile_one(item):
        label, command = item
        began = time.monotonic()
        code, output = run(command, private, engine / "Source", args.timeout)
        return label, code, output, time.monotonic() - began

    jobs = parallel_jobs(args.jobs)
    print(f"checking {len(commands)} translation units, {jobs} at a time", flush=True)
    failed, stale = [], False
    with concurrent.futures.ThreadPoolExecutor(jobs) as pool:
        for label, code, output, took in pool.map(compile_one, commands):
            print(f"{'ok  ' if not code else 'FAIL'} {label} ({took:.0f} s)", flush=True)
            if code:
                print(shown(output.rstrip()))
                failed.append(label)
                stale = stale or bool(PCH_TROUBLE.search(output))
    took = time.monotonic() - start
    if stale:
        print("NOT CHECKED: the shared precompiled header doesn't match; run build_editor.sh")
        return 2
    if failed:
        print(f"FAILED: {len(failed)} of {len(commands)} in {took:.0f} s")
        return 1
    print(f"PASSED: {len(commands)} in {took:.0f} s (not linked: build_editor.sh still has to)")
    return 2 if unchecked else 0


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    parser.add_argument("files", nargs="*", help="check these, as if only they had changed")
    parser.add_argument("--all", action="store_true", help="check every source file")
    parser.add_argument("--base", help="compare with this commit (default: merge base with master)")
    parser.add_argument("-j", "--jobs", type=int, default=3, help="compiles at once (default 3)")
    parser.add_argument("--timeout", type=int, default=300, help="seconds for each step")
    parser.add_argument("--keep", action="store_true", help="keep the private folder")
    args = parser.parse_args(argv)
    private = Path(tempfile.mkdtemp(prefix="syntax-check-")).resolve()
    (private / "home/.config").mkdir(parents=True)
    try:
        return check(args, private)
    except (Unavailable, OSError) as error:
        print(f"NOT CHECKED: {error}")
        return 2
    finally:
        if args.keep:
            print(f"kept {private}")
        else:
            shutil.rmtree(private, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
