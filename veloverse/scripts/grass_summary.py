"""Compare grass_qa.sh uncapped runs, including startup and switch peaks."""

import csv
import re
import statistics
import sys
from pathlib import Path


def summary(path):
    csv.field_size_limit(sys.maxsize)
    with path.open(newline="") as stream:
        rows = csv.DictReader(stream)
        frames = []
        for row in rows:
            try:
                frames.append(
                    tuple(float(row[k]) for k in ("FrameTime", "GPUTime", "GPUSceneInstanceCount"))
                )
            except (ValueError, TypeError):
                continue  # trailing CSV metadata
    if len(frames) <= 300:
        raise ValueError(f"{path}: insufficient frames")
    ms, gpu, _ = zip(*frames[300:], strict=True)
    peak = max(frame[2] for frame in frames)
    samples = re.findall(
        r"RIDE grass t=([\d.]+).*?effective=([\d.]+).*?instances=(\d+).*?added=(\d+)",
        path.with_suffix(".log").read_text(errors="replace"),
    )
    if not samples:
        raise ValueError(f"{path}: missing -RideGrassLog")
    reach = float(samples[-1][1])
    grass = max(int(row[2]) for row in samples)
    mean = statistics.mean(ms)
    return (
        f"| {path.parent.name} {path.stem} | {reach:.2f} | {grass:,} | {peak:,.0f} | "
        f"{mean:.2f} | {1000 / mean:.2f} | {statistics.median(gpu):.2f} |"
    )


if __name__ == "__main__":
    print("| Run | Reach | Peak grass | Peak GPU Scene | Mean ms | FPS | Median GPU ms |")
    print("|---|---:|---:|---:|---:|---:|---:|")
    for filename in sys.argv[1:]:
        print(summary(Path(filename)))
