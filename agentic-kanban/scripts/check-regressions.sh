#!/usr/bin/env sh
set -eu

# Verify that every quoted title in `See REGRESSIONS.md: "<title>"` (or
# `REGRESSIONS.md: "<title>"` / `REGRESSIONS.md "<title>"`) matches a `### `
# heading in REGRESSIONS.md.

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
repo_root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$repo_root"

exec python3 - <<'PY'
import re
import subprocess
import sys

with open("REGRESSIONS.md", encoding="utf-8") as f:
    headings = {
        line[4:].strip()
        for line in f
        if line.startswith("### ")
    }

def norm(s: str) -> str:
    return " ".join(s.replace("`", "").split())

norm_headings = {norm(h): h for h in headings}

files = subprocess.check_output(
    ["git", "ls-files"], text=True
).splitlines()

comment_prefix = re.compile(r"^\s*(?:(?:///|//!|//|#|\*+)\s*)")
ref_re = re.compile(r"(?:see\s+)?REGRESSIONS\.md[:\s]+", re.IGNORECASE)
quote_re = re.compile(r'"([^"\n]+)"')
# Strip trailing non-title text after closing quote when scanning wrapped lines.
and_quote_re = re.compile(r'^\s*(?:,|and|&)\s*"([^"\n]+)"', re.IGNORECASE)
skip_files = {
    "AGENTS.md",
    "REGRESSIONS.md",
    "scripts/check-regressions.sh",
}

missing = []
for path in files:
    if path in skip_files or path.startswith(("docs/", "evals/")):
        continue
    if path.endswith(".md"):
        continue
    try:
        with open(path, encoding="utf-8") as f:
            lines = f.read().splitlines()
    except (OSError, UnicodeDecodeError):
        continue

    for i, line in enumerate(lines):
        if "regressions.md" not in line.lower():
            continue
        # Only inspect comment lines (plus Go string literals that embed a ref).
        m = ref_re.search(line)
        if not m:
            continue
        if not (comment_prefix.match(line) or path.endswith("_test.go")):
            continue

        # Join contiguous comment continuation lines to capture wrapped titles.
        chunk = line[m.end():]
        for j in range(1, 3):
            if i + j >= len(lines):
                break
            nxt = lines[i + j]
            if comment_prefix.match(nxt):
                chunk += " " + comment_prefix.sub("", nxt).strip()
            elif path.endswith("_test.go") and nxt.strip().startswith('"'):
                chunk += " " + nxt.strip()
            else:
                break

        # Extract the first quoted title immediately following REGRESSIONS.md,
        # plus any chained `, "<title>"` or `and "<title>"`.
        # Skip printf format placeholders like %q.
        pos = 0
        titles = []
        qm = quote_re.match(chunk.lstrip())
        if qm:
            titles.append(qm.group(1))
            pos = len(chunk) - len(chunk.lstrip()) + qm.end()
            while True:
                am = and_quote_re.match(chunk[pos:])
                if not am:
                    break
                titles.append(am.group(1))
                pos += am.end()

        for title in titles:
            if title == "%q" or title.startswith("%"):
                continue
            cleaned = title.rstrip("\\")
            if cleaned not in headings and norm(cleaned) not in norm_headings:
                missing.append((path, i + 1, cleaned))

if missing:
    print("Broken REGRESSIONS.md title references:", file=sys.stderr)
    for path, ln, title in missing:
        print(f"  {path}:{ln}: {title!r}", file=sys.stderr)
    sys.exit(1)
PY
