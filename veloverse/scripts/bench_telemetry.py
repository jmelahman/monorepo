"""Samples and summarizes Linux GPU and CPU telemetry alongside frame-time benchmark runs.

Reads AMDGPU DRM/hwmon sysfs files, cpufreq, /proc/loadavg, /proc/meminfo and /proc/stat with no
external dependencies. Missing sensors are omitted or recorded as null rather than failing.

Usage:
  python3 scripts/bench_telemetry.py sample
  python3 scripts/bench_telemetry.py record --out RUN.telemetry.jsonl [--interval 1.0]
      [--stop-file PATH] [--pid PID] [--max-seconds N]
  python3 scripts/bench_telemetry.py summarize RUN.telemetry.jsonl
"""

from __future__ import annotations

import argparse
import contextlib
import glob
import json
import os
import re
import signal
import statistics as st
import time
from collections import Counter
from pathlib import Path

NUMERIC_FIELDS = (
    "gpu_sclk_mhz",
    "gpu_mclk_mhz",
    "gpu_power_w",
    "gpu_temp_c",
    "gpu_busy_pct",
    "gpu_vram_used_mb",
    "gpu_vram_total_mb",
    "gpu_gtt_used_mb",
    "cpu_load1",
    "cpu_load5",
    "cpu_load15",
    "cpu_util_pct",
    "cpu_freq_mhz",
    "mem_available_mb",
)


def _read_text(path: Path) -> str | None:
    try:
        return path.read_text(encoding="utf-8", errors="replace").strip()
    except OSError:
        return None


def _read_int(path: Path) -> int | None:
    text = _read_text(path)
    if text is None or text == "":
        return None
    try:
        return int(text)
    except ValueError:
        return None


def _parse_active_dpm_mhz(text: str | None) -> float | None:
    """Parse active clock from amdgpu pp_dpm_* (e.g. '2: 2799Mhz *')."""
    if not text:
        return None
    for line in text.splitlines():
        if "*" in line:
            m = re.search(r"(\d+(?:\.\d+)?)\s*mhz", line, re.IGNORECASE)
            if m:
                return float(m.group(1))
    return None


def _find_hwmon_dir(device_dir: Path) -> Path | None:
    hwmon_root = device_dir / "hwmon"
    if not hwmon_root.is_dir():
        return None
    candidates = sorted(p for p in hwmon_root.iterdir() if p.is_dir())
    return candidates[0] if candidates else None


def find_gpu_device(drm_root: str | Path = "/sys/class/drm") -> Path | None:
    """Find the most likely GPU device directory under /sys/class/drm."""
    root = Path(drm_root)
    if not root.is_dir():
        return None
    cards = sorted(p for p in root.iterdir() if re.fullmatch(r"card\d+", p.name))
    fallback: Path | None = None
    for card in cards:
        device = card / "device"
        if not device.is_dir():
            continue
        vendor = (_read_text(device / "vendor") or "").lower()
        has_amd_files = any(
            (device / name).exists()
            for name in ("pp_dpm_sclk", "gpu_busy_percent", "mem_info_vram_used")
        )
        if vendor == "0x1002" or has_amd_files:
            return device
        if fallback is None and (device / "hwmon").is_dir():
            fallback = device
    return fallback


def read_proc_stat_cpu(proc_root: str | Path = "/proc") -> tuple[int, int] | None:
    """Return (busy_jiffies, total_jiffies) from /proc/stat aggregate cpu line."""
    text = _read_text(Path(proc_root) / "stat")
    if not text:
        return None
    for line in text.splitlines():
        if line.startswith("cpu "):
            parts = line.split()
            if len(parts) < 5:
                return None
            try:
                vals = [int(x) for x in parts[1:]]
            except ValueError:
                return None
            total = sum(vals)
            idle = vals[3] + (vals[4] if len(vals) > 4 else 0)
            return total - idle, total
    return None


def _cpu_freq_mean_mhz(cpu_root: str | Path = "/sys/devices/system/cpu") -> float | None:
    pattern = str(Path(cpu_root) / "cpu[0-9]*" / "cpufreq" / "scaling_cur_freq")
    freqs = []
    for path_str in sorted(glob.glob(pattern)):
        val = _read_int(Path(path_str))
        if val is not None and val > 0:
            freqs.append(val / 1000.0)
    return round(sum(freqs) / len(freqs), 1) if freqs else None


def read_sample(
    gpu_device: Path | None = None,
    *,
    drm_root: str | Path = "/sys/class/drm",
    proc_root: str | Path = "/proc",
    cpu_root: str | Path = "/sys/devices/system/cpu",
    prev_cpu_stat: tuple[int, int] | None = None,
    now: float | None = None,
) -> tuple[dict[str, float | int | str | None], tuple[int, int] | None]:
    """Read one telemetry snapshot and return (sample_dict, current_cpu_stat)."""
    device = gpu_device if gpu_device is not None else find_gpu_device(drm_root)
    proc = Path(proc_root)
    sample: dict[str, float | int | str | None] = {
        "ts": round(time.time() if now is None else float(now), 3),
    }

    if device is not None and device.is_dir():
        hwmon = _find_hwmon_dir(device)
        sclk = _parse_active_dpm_mhz(_read_text(device / "pp_dpm_sclk"))
        if sclk is None and hwmon is not None:
            freq_hz = _read_int(hwmon / "freq1_input")
            if freq_hz is not None:
                sclk = freq_hz / 1_000_000.0
        sample["gpu_sclk_mhz"] = round(sclk, 1) if sclk is not None else None

        mclk = _parse_active_dpm_mhz(_read_text(device / "pp_dpm_mclk"))
        sample["gpu_mclk_mhz"] = round(mclk, 1) if mclk is not None else None

        sample["gpu_power_level"] = _read_text(device / "power_dpm_force_performance_level")

        power_uw = None
        if hwmon is not None:
            power_uw = _read_int(hwmon / "power1_average")
            if power_uw is None:
                power_uw = _read_int(hwmon / "power1_input")
        sample["gpu_power_w"] = round(power_uw / 1_000_000.0, 2) if power_uw is not None else None

        temp_mc = _read_int(hwmon / "temp1_input") if hwmon is not None else None
        sample["gpu_temp_c"] = round(temp_mc / 1000.0, 1) if temp_mc is not None else None

        busy = _read_int(device / "gpu_busy_percent")
        sample["gpu_busy_pct"] = float(busy) if busy is not None else None

        vram_used = _read_int(device / "mem_info_vram_used")
        vram_total = _read_int(device / "mem_info_vram_total")
        gtt_used = _read_int(device / "mem_info_gtt_used")
        sample["gpu_vram_used_mb"] = (
            round(vram_used / (1024**2), 1) if vram_used is not None else None
        )
        sample["gpu_vram_total_mb"] = (
            round(vram_total / (1024**2), 1) if vram_total is not None else None
        )
        sample["gpu_gtt_used_mb"] = round(gtt_used / (1024**2), 1) if gtt_used is not None else None
    else:
        for key in (
            "gpu_sclk_mhz",
            "gpu_mclk_mhz",
            "gpu_power_level",
            "gpu_power_w",
            "gpu_temp_c",
            "gpu_busy_pct",
            "gpu_vram_used_mb",
            "gpu_vram_total_mb",
            "gpu_gtt_used_mb",
        ):
            sample[key] = None

    loadavg = _read_text(proc / "loadavg")
    if loadavg:
        parts = loadavg.split()
        try:
            sample["cpu_load1"] = float(parts[0])
            sample["cpu_load5"] = float(parts[1])
            sample["cpu_load15"] = float(parts[2])
        except (IndexError, ValueError):
            sample["cpu_load1"] = sample["cpu_load5"] = sample["cpu_load15"] = None
    else:
        sample["cpu_load1"] = sample["cpu_load5"] = sample["cpu_load15"] = None

    cur_cpu_stat = read_proc_stat_cpu(proc)
    cpu_util = None
    if prev_cpu_stat is not None and cur_cpu_stat is not None:
        db = cur_cpu_stat[0] - prev_cpu_stat[0]
        dt = cur_cpu_stat[1] - prev_cpu_stat[1]
        if dt > 0:
            cpu_util = round(100.0 * max(0.0, min(1.0, db / dt)), 1)
    sample["cpu_util_pct"] = cpu_util
    sample["cpu_freq_mhz"] = _cpu_freq_mean_mhz(cpu_root)

    meminfo = _read_text(proc / "meminfo")
    mem_avail_mb = None
    if meminfo:
        for line in meminfo.splitlines():
            if line.startswith("MemAvailable:"):
                parts = line.split()
                if len(parts) >= 2:
                    with contextlib.suppress(ValueError):
                        mem_avail_mb = round(int(parts[1]) / 1024.0, 1)
                break
    sample["mem_available_mb"] = mem_avail_mb
    return sample, cur_cpu_stat


def load_jsonl(path: str | Path) -> list[dict]:
    """Load non-empty JSON object lines from a telemetry JSONL file."""
    samples = []
    p = Path(path)
    if not p.is_file():
        return samples
    with p.open(encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if not line:
                continue
            try:
                obj = json.loads(line)
            except json.JSONDecodeError:
                continue
            if isinstance(obj, dict):
                samples.append(obj)
    return samples


def _pct(values: list[float], p: float) -> float:
    """Nearest-rank percentile matching integer index rounded to [0, n - 1]."""
    s = sorted(values)
    return float(s[min(len(s) - 1, max(0, round((p / 100.0) * (len(s) - 1))))])


def select_steady_samples(samples: list[dict]) -> list[dict]:
    """Select active/steady-state samples so idle boot seconds don't skew GPU clock stats.

    Prefers samples where GPU busy >= 50% (dropping the first 25% of those when enough exist),
    falling back to the second half of samples if GPU busy isn't available or never reached 50%.
    """
    if not samples:
        return []
    active = [
        s
        for s in samples
        if isinstance(s.get("gpu_busy_pct"), (int, float)) and s["gpu_busy_pct"] >= 50.0
    ]
    if len(active) >= 4:
        drop = len(active) // 4
        return active[drop:]
    if len(samples) >= 4:
        return samples[len(samples) // 2 :]
    return list(samples)


def select_measured_samples(
    samples: list[dict],
    *,
    measured_duration_s: float | None = None,
    window_ts: tuple[float, float] | None = None,
) -> tuple[list[dict], str]:
    """Select telemetry samples overlapping the measured frames.

    Priority:
      1. Explicit wall-clock window_ts=(start_ts, end_ts) when timestamps are provided.
      2. Anchor the end of the GPU-busy span (gpu_busy_pct >= 50, where -ExitAfterCsvProfiling
         finishes) and walk backward by measured_duration_s = sum(FrameTime[skip:]) / 1000.0.
      3. Fall back to select_steady_samples when timestamps or duration are unavailable (or the
         matched window has fewer than 2 samples).

    Returns (selected_samples, window_mode).
    """
    if not samples:
        return [], "empty"
    if window_ts is not None:
        start_ts, end_ts = window_ts
        chosen = [
            s
            for s in samples
            if isinstance(s.get("ts"), (int, float)) and start_ts <= float(s["ts"]) <= end_ts
        ]
        if chosen:
            return chosen, "explicit_ts"
    if measured_duration_s is not None and measured_duration_s > 0:
        active = [
            s
            for s in samples
            if isinstance(s.get("gpu_busy_pct"), (int, float))
            and s["gpu_busy_pct"] >= 50.0
            and isinstance(s.get("ts"), (int, float))
        ]
        if len(active) >= 2:
            end_ts = float(active[-1]["ts"])
            start_ts = end_ts - float(measured_duration_s)
            chosen = [s for s in active if start_ts <= float(s["ts"]) <= end_ts]
            if len(chosen) >= 2:
                return chosen, "measured_frames"
    return select_steady_samples(samples), "steady_fallback"


def summarize_samples(
    samples: list[dict],
    *,
    steady_only: bool = False,
    measured_duration_s: float | None = None,
    window_ts: tuple[float, float] | None = None,
) -> dict:
    """Summarize telemetry samples into medians, p10-p90, min/max, and power states."""
    if not samples:
        return {
            "count": 0,
            "steady_count": 0,
            "window_mode": "empty",
            "duration_s": 0.0,
            "metrics": {},
            "power_levels": {},
        }

    if steady_only or measured_duration_s is not None or window_ts is not None:
        chosen, window_mode = select_measured_samples(
            samples,
            measured_duration_s=measured_duration_s,
            window_ts=window_ts,
        )
    else:
        chosen, window_mode = samples, "all"
    ts_vals = [float(s["ts"]) for s in samples if isinstance(s.get("ts"), (int, float))]
    duration = (max(ts_vals) - min(ts_vals)) if len(ts_vals) >= 2 else 0.0

    metrics: dict[str, dict[str, float]] = {}
    for key in NUMERIC_FIELDS:
        vals = [float(s[key]) for s in chosen if isinstance(s.get(key), (int, float))]
        if not vals:
            continue
        metrics[key] = {
            "median": round(float(st.median(vals)), 2),
            "p10": round(_pct(vals, 10.0), 2),
            "p90": round(_pct(vals, 90.0), 2),
            "min": round(min(vals), 2),
            "max": round(max(vals), 2),
        }

    levels = Counter(
        str(s["gpu_power_level"]) for s in chosen if s.get("gpu_power_level") not in (None, "")
    )
    dominant_level = levels.most_common(1)[0][0] if levels else None
    return {
        "count": len(samples),
        "steady_count": len(chosen),
        "window_mode": window_mode,
        "duration_s": round(duration, 1),
        "power_level": dominant_level,
        "power_levels": dict(levels),
        "metrics": metrics,
    }


def format_summary_line(summary: dict) -> str:
    """Compact one-line telemetry summary for logs."""
    if not summary or summary.get("count", 0) == 0:
        return "telemetry: none"
    m = summary.get("metrics", {})
    parts = []
    if "gpu_sclk_mhz" in m:
        s = m["gpu_sclk_mhz"]
        lo = s.get("p10", s["min"])
        hi = s.get("p90", s["max"])
        parts.append(f"sclk {s['median']:.0f} MHz (p10-p90 {lo:.0f}-{hi:.0f})")
    if summary.get("power_level"):
        parts.append(f"pwr={summary['power_level']}")
    if "gpu_power_w" in m:
        parts.append(f"{m['gpu_power_w']['median']:.1f} W")
    if "gpu_temp_c" in m:
        parts.append(f"{m['gpu_temp_c']['median']:.0f} C")
    mem_parts = []
    if "gpu_vram_used_mb" in m:
        mem_parts.append(f"vram {m['gpu_vram_used_mb']['median']:.0f} MB")
    if "gpu_gtt_used_mb" in m:
        mem_parts.append(f"gtt {m['gpu_gtt_used_mb']['median']:.0f} MB")
    if mem_parts:
        parts.append("/".join(mem_parts))
    if "cpu_load1" in m:
        parts.append(f"load1 {m['cpu_load1']['median']:.1f}")
    if "cpu_util_pct" in m:
        parts.append(f"cpu {m['cpu_util_pct']['median']:.0f}%")
    return (
        f"telemetry ({summary['count']} samples, {summary['steady_count']} steady): "
        + ", ".join(parts)
    )


def _pid_alive(pid: int) -> bool:
    try:
        os.kill(pid, 0)
        return True
    except OSError:
        return False


def cmd_record(args: argparse.Namespace) -> int:
    out_path = Path(args.out)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    stop_file = Path(args.stop_file) if args.stop_file else None
    interval = max(0.1, float(args.interval))
    max_seconds = float(args.max_seconds) if args.max_seconds is not None else None
    gpu_device = find_gpu_device()
    stopping = False

    def _handle_stop(_signum, _frame):
        nonlocal stopping
        stopping = True

    signal.signal(signal.SIGTERM, _handle_stop)
    signal.signal(signal.SIGINT, _handle_stop)

    start = time.monotonic()
    prev_cpu = read_proc_stat_cpu()
    with out_path.open("w", encoding="utf-8") as f:
        while not stopping:
            if stop_file is not None and stop_file.exists():
                break
            if args.pid is not None and not _pid_alive(args.pid):
                break
            elapsed = time.monotonic() - start
            if max_seconds is not None and elapsed >= max_seconds:
                break
            sample, prev_cpu = read_sample(gpu_device, prev_cpu_stat=prev_cpu)
            sample["elapsed_s"] = round(elapsed, 2)
            f.write(json.dumps(sample, sort_keys=True) + "\n")
            f.flush()
            # Sleep in short steps so stop-file/SIGTERM responds promptly.
            deadline = time.monotonic() + interval
            while not stopping:
                if stop_file is not None and stop_file.exists():
                    stopping = True
                    break
                if args.pid is not None and not _pid_alive(args.pid):
                    stopping = True
                    break
                rem = deadline - time.monotonic()
                if rem <= 0:
                    break
                time.sleep(min(0.2, rem))
    return 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Sample and summarize GPU/CPU bench telemetry.")
    sub = parser.add_subparsers(dest="cmd", required=True)

    sub.add_parser("sample", help="Print one JSON telemetry sample.")

    rec = sub.add_parser("record", help="Record telemetry samples to a JSONL file.")
    rec.add_argument("--out", required=True, help="Output JSONL path.")
    rec.add_argument("--interval", type=float, default=1.0, help="Seconds between samples.")
    rec.add_argument("--stop-file", help="Stop recording when this file appears.")
    rec.add_argument("--pid", type=int, help="Stop recording when this PID exits.")
    rec.add_argument("--max-seconds", type=float, help="Maximum duration in seconds.")

    summ = sub.add_parser("summarize", help="Summarize a telemetry JSONL file.")
    summ.add_argument("path", help="Telemetry JSONL file.")
    summ.add_argument("--steady", action="store_true", help="Summarize active steady-state window.")
    summ.add_argument("--line", action="store_true", help="Print a compact one-line summary.")

    args = parser.parse_args(argv)
    if args.cmd == "sample":
        sample, _ = read_sample()
        print(json.dumps(sample, indent=2, sort_keys=True))
        return 0
    if args.cmd == "record":
        return cmd_record(args)
    if args.cmd == "summarize":
        samples = load_jsonl(args.path)
        summary = summarize_samples(samples, steady_only=args.steady)
        if args.line:
            print(format_summary_line(summary))
        else:
            print(json.dumps(summary, indent=2, sort_keys=True))
        return 0
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
