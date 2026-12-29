"""Compares paired A/B frame-time CSV profiles (total and per GPU pass).

Frames are matched by frame index after skipping warmup frames (so fixed-step `-Benchmark -FPS=24`
runs compare the same view in every pair). Reports each metric's median pair difference (B - A),
its spread across pairs (max - min), telemetry differences (clock, power state, temp, GPU memory,
CPU load), and a conservative verdict:
  - "faster"        if every pair is negative, median <= -limit, spread <= limit, no flags
  - "slower"        if every pair is positive, median >= +limit, spread <= limit, no flags
  - "no difference" if |median| < limit, spread <= limit, no flags
  - "can't tell"    when spread > limit, fewer than 2 pairs, or clock/load/power flags differed
  - "invalid"       when a B run's game log lacks a line matching any --require regex

Usage:
  python3 scripts/bench_compare.py --a A1.csv A2.csv --b B1.csv B2.csv [--limit 1.0] [--skip 300]
  python3 scripts/bench_compare.py --manifest OUT/manifest.json [--limit 1.0] [--require REGEX]
  python3 scripts/bench_compare.py --self-check r1.csv r2.csv r3.csv [--limit 1.0]
"""

from __future__ import annotations

import argparse
import gzip
import itertools
import json
import re
import statistics as st
import sys
import zlib
from pathlib import Path

HERE = Path(__file__).resolve().parent
if str(HERE) not in sys.path:
    sys.path.insert(0, str(HERE))

import bench_summary  # noqa: E402
import bench_telemetry  # noqa: E402

TOTAL_COLUMNS = (
    "FrameTime",
    "GPUTime",
    "GameThreadTime",
    "RenderThreadTime",
    "RHIThreadTime",
)

DEFAULT_THRESHOLDS = {
    "max_clock_diff_pct": 3.0,
    "max_clock_diff_mhz": 50.0,
    "max_temp_diff_c": 8.0,
    "max_vram_diff_mb": 512.0,
    "max_load_diff": 3.0,
    "max_cpu_util_diff": 15.0,
    "max_sclk_jitter_pct": 15.0,
}


def load_run_series(path: str | Path, skip: int = 300) -> dict[str, list[float]]:
    """Load FrameTime/GPUTime/thread times and GPU/* pass series from a CSV profile."""
    header, data = bench_summary.read_csv_frames(str(path), skip=skip)
    out: dict[str, list[float]] = {}
    for col in TOTAL_COLUMNS:
        if col in header:
            vals = bench_summary.column(header, data, col)
            if vals:
                out[col] = vals
    for col in header:
        if col.startswith("GPU/"):
            vals = bench_summary.column(header, data, col)
            if vals:
                out[col] = vals
    return out


def default_telemetry_path(csv_path: str | Path) -> Path | None:
    """Return `<csv_stem>.telemetry.jsonl` beside a CSV if it exists."""
    p = Path(csv_path)
    candidate = p.with_suffix(".telemetry.jsonl")
    return candidate if candidate.is_file() else None


def default_log_path(csv_path: str | Path) -> Path | None:
    """Return `<csv_stem>.log` or `<csv_stem>.log.gz` beside a CSV if it exists."""
    p = Path(csv_path)
    for suffix in (".log", ".log.gz"):
        candidate = p.with_suffix(suffix)
        if candidate.is_file():
            return candidate
    return None


def check_run_log(
    log_path: str | Path | None,
    require: list[str] | None,
) -> tuple[str, list[str], dict[str, dict[str, int | str | None]]]:
    """Verify every required regex matches at least one line in a run's game log.

    Returns (status, failures, matches) where status is 'unchecked', 'ok', or 'invalid'.
    """
    patterns = list(require or [])
    if not patterns:
        return "unchecked", [], {}
    compiled = [(pat, re.compile(pat)) for pat in patterns]
    if log_path is None:
        return "invalid", ["B log missing"], {}
    p = Path(log_path)
    if not p.is_file():
        return "invalid", [f"B log missing ({p.name})"], {}

    matches: dict[str, dict[str, int | str | None]] = {
        pat: {"count": 0, "first_line": None} for pat in patterns
    }
    opener = gzip.open if p.suffix == ".gz" else open
    try:
        with opener(p, "rt", encoding="utf-8", errors="replace") as f:
            for raw_line in f:
                line = raw_line.rstrip("\r\n")
                for pat, rx in compiled:
                    if rx.search(line):
                        entry = matches[pat]
                        entry["count"] = int(entry["count"] or 0) + 1
                        if entry["first_line"] is None:
                            entry["first_line"] = line.strip()
    except (OSError, EOFError, zlib.error) as exc:
        detail = f"{type(exc).__name__}: {exc}" if str(exc) else type(exc).__name__
        return "invalid", [f"B log unreadable ({p.name}: {detail})"], matches

    failures = [f"no line matching /{pat}/" for pat in patterns if not matches[pat]["count"]]
    if failures:
        return "invalid", failures, matches
    return "ok", [], matches


def load_telemetry_summary(
    csv_path: str | Path,
    telemetry_path: str | Path | None = None,
    *,
    measured_duration_s: float | None = None,
    window_ts: tuple[float, float] | None = None,
) -> dict | None:
    p = Path(telemetry_path) if telemetry_path else default_telemetry_path(csv_path)
    if p is None or not p.is_file():
        return None
    samples = bench_telemetry.load_jsonl(p)
    if not samples:
        return None
    return bench_telemetry.summarize_samples(
        samples,
        steady_only=True,
        measured_duration_s=measured_duration_s,
        window_ts=window_ts,
    )


def _metric_median(summary: dict | None, key: str) -> float | None:
    if not summary:
        return None
    entry = summary.get("metrics", {}).get(key)
    return float(entry["median"]) if entry and "median" in entry else None


def _metric_entry(summary: dict | None, key: str) -> dict | None:
    if not summary:
        return None
    return summary.get("metrics", {}).get(key)


def _gpu_mem_mb(summary: dict | None) -> float | None:
    """Total tracked GPU memory (VRAM + GTT on APUs when available)."""
    vram = _metric_median(summary, "gpu_vram_used_mb")
    gtt = _metric_median(summary, "gpu_gtt_used_mb")
    if vram is None and gtt is None:
        return None
    return (vram or 0.0) + (gtt or 0.0)


def check_pair_telemetry(
    tel_a: dict | None,
    tel_b: dict | None,
    thresholds: dict[str, float] | None = None,
) -> tuple[str, list[str]]:
    """Compare steady-state telemetry for one A/B pair.

    Returns (status, flags) where status is 'ok', 'missing', or 'flagged'.
    """
    if tel_a is None or tel_b is None:
        return "missing", []
    t = {**DEFAULT_THRESHOLDS, **(thresholds or {})}
    flags: list[str] = []

    sclk_a = _metric_entry(tel_a, "gpu_sclk_mhz")
    sclk_b = _metric_entry(tel_b, "gpu_sclk_mhz")
    if sclk_a and sclk_b:
        ma, mb = sclk_a["median"], sclk_b["median"]
        diff_mhz = abs(mb - ma)
        base = max(ma, mb, 1.0)
        diff_pct = 100.0 * diff_mhz / base
        if diff_pct > t["max_clock_diff_pct"] and diff_mhz >= t["max_clock_diff_mhz"]:
            flags.append(f"sclk {ma:.0f}->{mb:.0f} MHz ({diff_pct:.1f}%)")
        for label, entry in (("A", sclk_a), ("B", sclk_b)):
            if entry["median"] > 0:
                lo = entry.get("p10", entry["min"])
                hi = entry.get("p90", entry["max"])
                jitter = 100.0 * (hi - lo) / entry["median"]
                if jitter > t["max_sclk_jitter_pct"]:
                    flags.append(f"sclk unstable in {label} (p10-p90 {lo:.0f}-{hi:.0f} MHz)")

    pwr_a = tel_a.get("power_level")
    pwr_b = tel_b.get("power_level")
    if pwr_a and pwr_b and pwr_a != pwr_b:
        flags.append(f"power state {pwr_a}->{pwr_b}")

    temp_a = _metric_median(tel_a, "gpu_temp_c")
    temp_b = _metric_median(tel_b, "gpu_temp_c")
    if temp_a is not None and temp_b is not None and abs(temp_b - temp_a) > t["max_temp_diff_c"]:
        flags.append(f"temp {temp_a:.1f}->{temp_b:.1f} C")

    mem_a = _gpu_mem_mb(tel_a)
    mem_b = _gpu_mem_mb(tel_b)
    if mem_a is not None and mem_b is not None and abs(mem_b - mem_a) > t["max_vram_diff_mb"]:
        flags.append(f"gpu mem {mem_a:.0f}->{mem_b:.0f} MB")

    load_a = _metric_median(tel_a, "cpu_load1")
    load_b = _metric_median(tel_b, "cpu_load1")
    if load_a is not None and load_b is not None and abs(load_b - load_a) > t["max_load_diff"]:
        flags.append(f"cpu load {load_a:.1f}->{load_b:.1f}")

    cpu_a = _metric_median(tel_a, "cpu_util_pct")
    cpu_b = _metric_median(tel_b, "cpu_util_pct")
    if cpu_a is not None and cpu_b is not None and abs(cpu_b - cpu_a) > t["max_cpu_util_diff"]:
        flags.append(f"cpu util {cpu_a:.0f}->{cpu_b:.0f}%")

    return ("flagged" if flags else "ok"), flags


def detect_uniform_pass_shift(
    series_a: dict[str, list[float]],
    series_b: dict[str, list[float]],
    min_base_ms: float = 1.0,
    min_passes: int = 4,
    min_rel_shift: float = 0.05,
    min_agreement: float = 0.8,
) -> str | None:
    """Detect when nearly every substantial GPU pass shifted in the same direction by a similar %.

    Useful even without telemetry: a GPU clock/power change scales unrelated passes together.
    """
    rels = []
    for name in series_a:
        if not name.startswith("GPU/") or name not in series_b:
            continue
        va, vb = series_a[name], series_b[name]
        n = min(len(va), len(vb))
        if n == 0:
            continue
        ma = st.median(va[:n])
        mb = st.median(vb[:n])
        if ma < min_base_ms:
            continue
        rels.append((mb - ma) / ma)
    if len(rels) < min_passes:
        return None
    pos = sum(1 for r in rels if r > 0)
    neg = sum(1 for r in rels if r < 0)
    agree = max(pos, neg)
    med_rel = st.median(rels)
    if agree / len(rels) >= min_agreement and abs(med_rel) >= min_rel_shift:
        return f"uniform pass shift {med_rel * 100:+.1f}% ({agree}/{len(rels)} passes same sign)"
    return None


def _iqr(values: list[float]) -> float:
    if len(values) < 4:
        return 0.0
    s = sorted(values)
    q1 = s[len(s) // 4]
    q3 = s[(3 * len(s)) // 4]
    return q3 - q1


def classify_verdict(
    pair_meds: list[float],
    limit_ms: float,
    *,
    flagged_reasons: list[str] | None = None,
    invalid_reasons: list[str] | None = None,
) -> tuple[str, str]:
    """Return (verdict, reason) for a metric's per-pair median diffs (B - A)."""
    invalids = list(invalid_reasons or [])
    if invalids:
        return "invalid", "B run invalid: " + "; ".join(invalids)
    reasons = list(flagged_reasons or [])
    if len(pair_meds) < 2:
        why = f"only {len(pair_meds)} pair(s); need >= 2"
        if reasons:
            why += "; " + ", ".join(reasons)
        return "can't tell", why
    med = float(st.median(pair_meds))
    spread = max(pair_meds) - min(pair_meds)
    if spread > limit_ms:
        why = f"spread {spread:.2f} ms > limit {limit_ms:.2f} ms"
        if reasons:
            why += "; " + ", ".join(reasons)
        return "can't tell", why
    if reasons:
        return "can't tell", "clock/load differed: " + ", ".join(reasons)
    if med >= limit_ms and all(d > 0 for d in pair_meds):
        return "slower", f"median {med:+.2f} ms, spread {spread:.2f} ms <= {limit_ms:.2f} ms"
    if med <= -limit_ms and all(d < 0 for d in pair_meds):
        return "faster", f"median {med:+.2f} ms, spread {spread:.2f} ms <= {limit_ms:.2f} ms"
    if abs(med) < limit_ms:
        return "no difference", f"within ±{limit_ms:.2f} ms (spread {spread:.2f} ms)"
    return (
        "can't tell",
        f"crosses zero (median {med:+.2f} ms, range {min(pair_meds):+.2f}..{max(pair_meds):+.2f})",
    )


def compare_pairs(
    pairs: list[tuple[str | Path, str | Path]],
    *,
    telemetry_pairs: list[tuple[str | Path | None, str | Path | None]] | None = None,
    log_pairs: list[tuple[str | Path | None, str | Path | None]] | None = None,
    require: list[str] | None = None,
    skip: int = 300,
    limit_ms: float = 1.0,
    top_passes: int = 15,
    all_passes: bool = False,
    ignore_telemetry: bool = False,
    thresholds: dict[str, float] | None = None,
    label: str | None = None,
) -> dict:
    """Compare paired A/B CSVs and return a structured comparison result dict."""
    if not pairs:
        raise ValueError("no A/B pairs given")

    require_list = list(require or [])
    for pat in require_list:
        re.compile(pat)

    loaded_pairs = []
    pair_notes = []
    all_flag_reasons: list[str] = []
    all_invalid_reasons: list[str] = []
    telemetry_statuses = []

    for idx, (path_a, path_b) in enumerate(pairs):
        sa = load_run_series(path_a, skip=skip)
        sb = load_run_series(path_b, skip=skip)
        loaded_pairs.append((sa, sb))
        ta_path, tb_path = (
            telemetry_pairs[idx] if telemetry_pairs and idx < len(telemetry_pairs) else (None, None)
        )
        la_path, lb_path = log_pairs[idx] if log_pairs and idx < len(log_pairs) else (None, None)
        la_resolved = Path(la_path) if la_path else default_log_path(path_a)
        lb_resolved = Path(lb_path) if lb_path else default_log_path(path_b)
        req_status, req_failures, req_matches = check_run_log(lb_resolved, require_list)
        if req_status == "invalid":
            all_invalid_reasons.extend(f"pair {idx + 1}: {r}" for r in req_failures)

        dur_a = (sum(sa["FrameTime"]) / 1000.0) if sa.get("FrameTime") else None
        dur_b = (sum(sb["FrameTime"]) / 1000.0) if sb.get("FrameTime") else None
        ta = load_telemetry_summary(path_a, ta_path, measured_duration_s=dur_a)
        tb = load_telemetry_summary(path_b, tb_path, measured_duration_s=dur_b)
        tel_status, tel_flags = check_pair_telemetry(ta, tb, thresholds=thresholds)
        telemetry_statuses.append(tel_status)
        uniform_hint = detect_uniform_pass_shift(sa, sb)
        pair_flags = list(tel_flags)
        if not ignore_telemetry and tel_flags:
            all_flag_reasons.extend(f"pair {idx + 1}: {f}" for f in tel_flags)
        elif not ignore_telemetry and tel_status == "missing" and uniform_hint:
            all_flag_reasons.append(f"pair {idx + 1}: {uniform_hint} (no telemetry)")
        pair_notes.append(
            {
                "pair": idx + 1,
                "a": str(path_a),
                "b": str(path_b),
                "log_a": str(la_resolved) if la_resolved else None,
                "log_b": str(lb_resolved) if lb_resolved else None,
                "require_status": req_status,
                "require_failures": req_failures,
                "require_matches": req_matches,
                "telemetry_status": tel_status,
                "telemetry_flags": pair_flags,
                "uniform_shift_hint": uniform_hint,
                "telemetry_a": ta,
                "telemetry_b": tb,
            }
        )

    common_keys = set(loaded_pairs[0][0].keys()) & set(loaded_pairs[0][1].keys())
    for sa, sb in loaded_pairs[1:]:
        common_keys &= set(sa.keys()) & set(sb.keys())

    totals = [k for k in TOTAL_COLUMNS if k in common_keys]
    gpu_passes = [k for k in common_keys if k.startswith("GPU/")]

    def _pass_sort_key(name: str) -> float:
        meds = [st.median(sa[name]) for sa, _sb in loaded_pairs if sa.get(name)]
        diffs = [
            abs(st.median(sb[name]) - st.median(sa[name]))
            for sa, sb in loaded_pairs
            if sa.get(name) and sb.get(name)
        ]
        return max(max(meds, default=0.0), max(diffs, default=0.0))

    gpu_passes.sort(key=_pass_sort_key, reverse=True)
    if not all_passes and top_passes > 0:
        gpu_passes = gpu_passes[:top_passes]

    metrics = []
    for name in totals + gpu_passes:
        a_meds = []
        b_meds = []
        pair_meds = []
        within_iqrs = []
        min_frames = None
        for sa, sb in loaded_pairs:
            va, vb = sa[name], sb[name]
            n = min(len(va), len(vb))
            if n == 0:
                continue
            va, vb = va[:n], vb[:n]
            diffs = [vb[j] - va[j] for j in range(n)]
            a_meds.append(float(st.median(va)))
            b_meds.append(float(st.median(vb)))
            pair_meds.append(float(st.median(diffs)))
            within_iqrs.append(float(_iqr(diffs)))
            min_frames = n if min_frames is None else min(min_frames, n)
        if not pair_meds:
            continue
        med_diff = float(st.median(pair_meds))
        spread = (max(pair_meds) - min(pair_meds)) if len(pair_meds) >= 2 else None
        verdict, reason = classify_verdict(
            pair_meds,
            limit_ms,
            flagged_reasons=[] if ignore_telemetry else all_flag_reasons,
            invalid_reasons=all_invalid_reasons,
        )
        metrics.append(
            {
                "name": name,
                "frames_per_pair": min_frames or 0,
                "a_median_ms": round(float(st.median(a_meds)), 3),
                "b_median_ms": round(float(st.median(b_meds)), 3),
                "pair_diffs_ms": [round(d, 3) for d in pair_meds],
                "median_diff_ms": round(med_diff, 3),
                "spread_ms": round(spread, 3) if spread is not None else None,
                "within_iqr_ms": round(float(st.median(within_iqrs)), 3),
                "verdict": verdict,
                "reason": reason,
            }
        )

    gpu_metric = next((m for m in metrics if m["name"] == "GPUTime"), None)
    frame_metric = next((m for m in metrics if m["name"] == "FrameTime"), None)
    headline = gpu_metric or frame_metric
    if all(s == "missing" for s in telemetry_statuses):
        tel_overall = "missing"
    elif any(s == "flagged" for s in telemetry_statuses):
        tel_overall = "flagged"
    elif any(s == "missing" for s in telemetry_statuses):
        tel_overall = "partial"
    else:
        tel_overall = "ok"

    if not require_list:
        req_overall = "unchecked"
    elif all_invalid_reasons:
        req_overall = "invalid"
    else:
        req_overall = "ok"

    if all_invalid_reasons:
        overall_verdict = "invalid"
        overall_reason = "B run invalid: " + "; ".join(all_invalid_reasons)
    elif headline:
        overall_verdict = headline["verdict"]
        overall_reason = headline["reason"]
    else:
        overall_verdict = "can't tell"
        overall_reason = "no frame metrics"

    return {
        "label": label or "",
        "num_pairs": len(pairs),
        "skip": skip,
        "limit_ms": limit_ms,
        "telemetry_status": tel_overall,
        "require": require_list,
        "require_status": req_overall,
        "invalid_reasons": all_invalid_reasons,
        "flagged": bool(all_flag_reasons),
        "flags": all_flag_reasons,
        "pairs": pair_notes,
        "overall_verdict": overall_verdict,
        "overall_reason": overall_reason,
        "metrics": metrics,
    }


def _short_pair_label(path: str | Path) -> str:
    p = Path(path)
    return f"{p.parent.name}/{p.name}" if p.parent.name else p.name


def _truncate_line(text: str, limit: int = 120) -> str:
    if len(text) <= limit:
        return text
    return text[: limit - 3] + "..."


def format_report(result: dict) -> str:
    """Format a comparison result dict as a readable text/markdown report."""
    lines = []
    title = f"Comparison: {result['label']}" if result.get("label") else "Comparison"
    lines.append(
        f"{title} ({result['num_pairs']} pair(s), skip={result['skip']}, "
        f"limit={result['limit_ms']:.2f} ms, telemetry={result['telemetry_status']})"
    )
    if result.get("require"):
        pats = ", ".join(f"/{p}/" for p in result["require"])
        req_st = result.get("require_status", "unchecked")
        lines.append(f"Require (B log): {pats} (status={req_st})")
    lines.append(f"Verdict: {result['overall_verdict']} — {result['overall_reason']}")
    for pn in result["pairs"]:
        bits = [f"pair {pn['pair']}: {_short_pair_label(pn['a'])} -> {_short_pair_label(pn['b'])}"]
        bits.append(f"telemetry={pn['telemetry_status']}")
        if pn["telemetry_flags"]:
            bits.append("FLAGS: " + "; ".join(pn["telemetry_flags"]))
        if pn["uniform_shift_hint"]:
            bits.append("NOTE: " + pn["uniform_shift_hint"])
        req_status = pn.get("require_status", "unchecked")
        if req_status == "invalid":
            bits.append("B INVALID: " + "; ".join(pn.get("require_failures", [])))
        elif req_status == "ok":
            matched_bits = []
            for entry in (pn.get("require_matches") or {}).values():
                first = entry.get("first_line") or ""
                count = entry.get("count") or 0
                matched_bits.append(f"{count}x: {_truncate_line(str(first))}")
            bits.append("B log=ok (" + "; ".join(matched_bits) + ")")
        lines.append("  " + " | ".join(bits))
    lines.append("")
    lines.append("| metric | A ms | B ms | diff med ms | spread ms | pair diffs ms | verdict |")
    lines.append("| --- | --- | --- | --- | --- | --- | --- |")
    for m in result["metrics"]:
        spread_s = f"{m['spread_ms']:.2f}" if m["spread_ms"] is not None else "n/a"
        diffs_s = ", ".join(f"{d:+.2f}" for d in m["pair_diffs_ms"])
        lines.append(
            f"| {m['name']} | {m['a_median_ms']:.2f} | {m['b_median_ms']:.2f} "
            f"| {m['median_diff_ms']:+.2f} | {spread_s} | {diffs_s} | {m['verdict']} |"
        )
    return "\n".join(lines)


def _resolve_manifest_file(raw: str | None, manifest_dir: Path) -> str | None:
    if not raw:
        return None
    p = Path(raw)
    if p.is_file():
        return str(p)
    local = manifest_dir / p.name
    if local.is_file():
        return str(local)
    if p.suffix == ".log":
        for candidate in (Path(str(p) + ".gz"), manifest_dir / (p.name + ".gz")):
            if candidate.is_file():
                return str(candidate)
    return None


def manifest_groups(
    manifest_path: str | Path,
) -> tuple[dict[str, tuple[list, list, list]], list[str]]:
    """Group manifest runs into per-scene (csv_pairs, telemetry_pairs, log_pairs) and require."""
    mp = Path(manifest_path)
    manifest_dir = mp.parent
    data = json.loads(mp.read_text(encoding="utf-8"))
    runs = data.get("runs", [])
    manifest_require = [str(p) for p in (data.get("require") or [])]
    by_scene: dict[str, dict[int, dict[str, dict]]] = {}
    for run in runs:
        if run.get("exit_code", 0) != 0:
            continue
        csv_path = _resolve_manifest_file(run.get("csv"), manifest_dir)
        if not csv_path:
            continue
        resolved = dict(run)
        resolved["csv"] = csv_path
        resolved["telemetry"] = _resolve_manifest_file(run.get("telemetry"), manifest_dir)
        log_path = _resolve_manifest_file(run.get("log"), manifest_dir)
        if not log_path:
            default_log = default_log_path(csv_path)
            log_path = str(default_log) if default_log else None
        resolved["log"] = log_path
        scene = str(run["scene"])
        rep = int(run["rep"])
        side = str(run["side"]).upper()
        by_scene.setdefault(scene, {}).setdefault(rep, {})[side] = resolved

    grouped: dict[str, tuple[list, list, list]] = {}
    for scene, reps in sorted(by_scene.items()):
        csv_pairs = []
        tel_pairs = []
        log_pairs = []
        for rep in sorted(reps):
            pair = reps[rep]
            if "A" in pair and "B" in pair:
                csv_pairs.append((pair["A"]["csv"], pair["B"]["csv"]))
                tel_pairs.append((pair["A"].get("telemetry"), pair["B"].get("telemetry")))
                log_pairs.append((pair["A"].get("log"), pair["B"].get("log")))
        if csv_pairs:
            grouped[scene] = (csv_pairs, tel_pairs, log_pairs)
    return grouped, manifest_require


def pairs_from_manifest(manifest_path: str | Path) -> dict[str, tuple[list, list]]:
    """Group manifest.json runs into per-scene (csv_pairs, telemetry_pairs)."""
    grouped, _require = manifest_groups(manifest_path)
    return {scene: (csv_p, tel_p) for scene, (csv_p, tel_p, _log_p) in grouped.items()}


def self_check_pairs(paths: list[str]) -> list[tuple[str, str]]:
    """Build adjacent non-self pairs from repeated identical runs (r1,r2,r3 -> (r1,r2),(r2,r3))."""
    if len(paths) < 2:
        raise ValueError("--self-check needs at least 2 CSV files")
    return list(itertools.pairwise(paths))


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Compare paired A/B Unreal CSV profiles with spread and telemetry checks."
    )
    parser.add_argument("--manifest", help="manifest.json written by scripts/bench_ab.sh.")
    parser.add_argument("--a", nargs="+", help="Baseline (A) CSV files.")
    parser.add_argument("--b", nargs="+", help="Candidate (B) CSV files.")
    parser.add_argument(
        "--self-check",
        nargs="+",
        help="Repeated identical runs to compare against each other (r1->r2, r2->r3, ...).",
    )
    parser.add_argument("--label", default="", help="Label for the report.")
    parser.add_argument("--skip", type=int, default=300, help="Warmup frames to skip.")
    parser.add_argument(
        "--limit", type=float, default=1.0, help="Max spread / change threshold in ms."
    )
    parser.add_argument("--top", type=int, default=15, help="Number of largest GPU passes to show.")
    parser.add_argument("--all-passes", action="store_true", help="Show every GPU pass.")
    parser.add_argument(
        "--require",
        action="append",
        default=[],
        help="Regex that must match at least one line in every B run's game log (repeatable).",
    )
    parser.add_argument(
        "--ignore-telemetry",
        action="store_true",
        help="Still print telemetry flags, but don't turn them into can't tell.",
    )
    parser.add_argument("--max-clock-diff-pct", type=float, default=3.0)
    parser.add_argument("--max-temp-diff-c", type=float, default=8.0)
    parser.add_argument("--max-vram-diff-mb", type=float, default=512.0)
    parser.add_argument("--max-load-diff", type=float, default=3.0)
    parser.add_argument("--json", action="store_true", help="Emit JSON instead of Markdown table.")
    args = parser.parse_args(argv)

    for pat in args.require:
        try:
            re.compile(pat)
        except re.error as exc:
            print(f"bench_compare: invalid --require regex {pat!r}: {exc}", file=sys.stderr)
            return 2

    thresholds = {
        "max_clock_diff_pct": args.max_clock_diff_pct,
        "max_temp_diff_c": args.max_temp_diff_c,
        "max_vram_diff_mb": args.max_vram_diff_mb,
        "max_load_diff": args.max_load_diff,
    }

    results = []
    if args.manifest:
        grouped, manifest_require = manifest_groups(args.manifest)
        if not grouped:
            print(f"bench_compare: no completed A/B pairs in {args.manifest}", file=sys.stderr)
            return 2
        merged_require = list(dict.fromkeys([*manifest_require, *args.require]))
        for pat in merged_require:
            try:
                re.compile(pat)
            except re.error as exc:
                print(f"bench_compare: invalid --require regex {pat!r}: {exc}", file=sys.stderr)
                return 2
        for scene, (csv_pairs, tel_pairs, log_pairs) in grouped.items():
            results.append(
                compare_pairs(
                    csv_pairs,
                    telemetry_pairs=tel_pairs,
                    log_pairs=log_pairs,
                    require=merged_require,
                    skip=args.skip,
                    limit_ms=args.limit,
                    top_passes=args.top,
                    all_passes=args.all_passes,
                    ignore_telemetry=args.ignore_telemetry,
                    thresholds=thresholds,
                    label=scene if not args.label else f"{args.label} / {scene}",
                )
            )
    elif args.self_check:
        csv_pairs = self_check_pairs(args.self_check)
        results.append(
            compare_pairs(
                csv_pairs,
                require=args.require,
                skip=args.skip,
                limit_ms=args.limit,
                top_passes=args.top,
                all_passes=args.all_passes,
                ignore_telemetry=args.ignore_telemetry,
                thresholds=thresholds,
                label=args.label or "self-check",
            )
        )
    elif args.a and args.b:
        if len(args.a) != len(args.b):
            print("bench_compare: --a and --b must list the same number of CSVs", file=sys.stderr)
            return 2
        csv_pairs = list(zip(args.a, args.b, strict=True))
        results.append(
            compare_pairs(
                csv_pairs,
                require=args.require,
                skip=args.skip,
                limit_ms=args.limit,
                top_passes=args.top,
                all_passes=args.all_passes,
                ignore_telemetry=args.ignore_telemetry,
                thresholds=thresholds,
                label=args.label,
            )
        )
    else:
        parser.error("provide --manifest, --self-check, or both --a and --b")

    if args.json:
        payload = results[0] if len(results) == 1 else {"scenes": results}
        print(json.dumps(payload, indent=2))
    else:
        print("\n\n".join(format_report(r) for r in results))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
