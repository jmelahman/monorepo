"""Summarises pkg_bench.sh's and the archived bench script's CSVs: frame, game, render and GPU
times after a warm-up, as mean and percentiles. --table prints one Markdown row per CSV instead,
with the hitches (frames over twice the median, and over 100 ms).
Usage: python3 bench_summary.py out/bench/*.csv [--skip=300] [--table]"""

import csv
import sys

csv.field_size_limit(sys.maxsize)

skip = 300
table = False
paths = []
for arg in sys.argv[1:]:
    if arg == "--table":
        table = True
    elif arg.startswith("--skip="):
        skip = int(arg.split("=", 1)[1])
    else:
        paths.append(arg)


def pct(values, p):
    values = sorted(values)
    return values[min(len(values) - 1, int(p / 100 * len(values)))]


def is_frame(header, row):
    """A frame's row: at least the header's length (stats first seen later are appended) and a
    number in its FrameTime column (newer CSVs start with an EVENTS column)."""
    if len(row) < len(header):
        return False
    try:
        float(row[header.index("FrameTime") if "FrameTime" in header else 0])
    except ValueError:
        return False
    return True


def column(header, data, name):
    if name not in header:
        return []
    i = header.index(name)
    return [float(r[i]) for r in data if r[i]]


if table:
    print(
        "| run | frames | fps mean | frame p50 / p95 / p99 ms | GPU p50 / p95 | game p95 "
        "| render p95 | >2x p50 | >100 ms |"
    )
    print("| --- | --- | --- | --- | --- | --- | --- | --- | --- |")

for path in paths:
    with open(path, newline="") as f:
        rows = [r for r in csv.reader(f)]
    header = rows[0]
    data = [r for r in rows[1:] if is_frame(header, r)][skip:]
    if table:
        frame = column(header, data, "FrameTime")
        if not frame:
            print(f"| {path.rsplit('/', 1)[-1]} | 0 | | | | | | | |")
            continue
        gpu = column(header, data, "GPUTime") or [0.0]
        game = column(header, data, "GameThreadTime") or [0.0]
        render = column(header, data, "RenderThreadTime") or [0.0]
        print(
            f"| {path.rsplit('/', 1)[-1].removesuffix('.csv')} | {len(frame)} "
            f"| {1000 * len(frame) / sum(frame):.1f} "
            f"| {pct(frame, 50):.1f} / {pct(frame, 95):.1f} / {pct(frame, 99):.1f} "
            f"| {pct(gpu, 50):.1f} / {pct(gpu, 95):.1f} | {pct(game, 95):.1f} "
            f"| {pct(render, 95):.1f} "
            f"| {sum(v > 2 * pct(frame, 50) for v in frame)} | {sum(v > 100 for v in frame)} |"
        )
        continue
    print(f"{path}: {len(data)} frames after skipping {skip}")
    for column in ("FrameTime", "GameThreadTime", "RenderThreadTime", "GPUTime", "RHIThreadTime"):
        if column not in header:
            continue
        i = header.index(column)
        values = [float(r[i]) for r in data if r[i]]
        if not values:
            continue
        mean = sum(values) / len(values)
        line = (
            f"  {column:17s} mean {mean:6.2f} ms  p50 {pct(values, 50):6.2f}  "
            f"p95 {pct(values, 95):6.2f}  p99 {pct(values, 99):6.2f}"
        )
        if column == "FrameTime":
            line += f"   -> {1000 / mean:5.1f} fps mean, {1000 / pct(values, 95):5.1f} fps at p95"
        print(line)
