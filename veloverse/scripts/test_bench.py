"""Unit tests for bench_summary, bench_telemetry, bench_compare and bench_ab.sh."""

from __future__ import annotations

import csv
import gzip
import json
import os
import shlex
import subprocess
from pathlib import Path

import bench_compare
import bench_summary
import bench_telemetry
import cache_dir
import pytest

HERE = Path(__file__).resolve().parent
SAVED_ROOT = Path(cache_dir.ue_dir()) / "backups" / "promenade-vael-keep"
JOB286_SCRATCH = (
    Path(cache_dir.ue_dir())
    / "scratch"
    / "the-high-quality-frame-time-bench-can-tell-a-1-ms-change-from-noise"
    / "bench_ab"
    / "self-check"
)
JOB286_FIXTURE = HERE.parent / "tests" / "data" / "bench_job286"


def _write_csv(path: Path, frames: list[dict[str, float]]) -> Path:
    headers = ["EVENTS", "FrameTime", "GPUTime", "GameThreadTime", "RenderThreadTime"]
    pass_keys = sorted({k for row in frames for k in row if k.startswith("GPU/")})
    headers.extend(pass_keys)
    with path.open("w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        w.writerow(headers)
        for row in frames:
            w.writerow([""] + [f"{row.get(k, 0.0):.3f}" for k in headers[1:]])
    return path


def _make_frames(
    count: int,
    gpu_ms: float,
    passes: dict[str, float] | None = None,
    *,
    frame_extra: float = 2.0,
) -> list[dict[str, float]]:
    out = []
    for i in range(count):
        # Small deterministic per-frame view variation so pairing actually matters.
        wave = (i % 5 - 2) * 0.4
        row = {
            "FrameTime": gpu_ms + frame_extra + wave,
            "GPUTime": gpu_ms + wave,
            "GameThreadTime": 8.0,
            "RenderThreadTime": 12.0,
        }
        for k, v in (passes or {}).items():
            row[k] = v + wave * 0.25
        out.append(row)
    return out


def _write_telemetry(path: Path, samples: list[dict]) -> Path:
    path.write_text(
        "".join(json.dumps(s) + "\n" for s in samples),
        encoding="utf-8",
    )
    return path


def _steady_samples(
    *,
    sclk: float = 2400.0,
    power_level: str = "auto",
    temp: float = 70.0,
    vram_mb: float = 1200.0,
    gtt_mb: float = 2000.0,
    load1: float = 3.0,
    cpu_util: float = 35.0,
    busy: float = 95.0,
    count: int = 8,
) -> list[dict]:
    return [
        {
            "ts": 1000.0 + i,
            "gpu_sclk_mhz": sclk,
            "gpu_power_level": power_level,
            "gpu_power_w": 35.0,
            "gpu_temp_c": temp,
            "gpu_busy_pct": busy,
            "gpu_vram_used_mb": vram_mb,
            "gpu_gtt_used_mb": gtt_mb,
            "cpu_load1": load1,
            "cpu_util_pct": cpu_util,
        }
        for i in range(count)
    ]


def test_bench_summary_read_csv_frames_and_table(tmp_path):
    p = _write_csv(
        tmp_path / "run.csv",
        _make_frames(15, 20.0, {"GPU/Basepass": 5.0}),
    )
    header, data = bench_summary.read_csv_frames(p, skip=5)
    assert "GPUTime" in header
    assert len(data) == 10
    assert bench_summary.column(header, data, "GPU/Basepass")[0] == pytest.approx(5.0, abs=0.25)
    assert bench_summary.main([str(p), "--skip=5", "--table"]) == 0


def test_bench_telemetry_reads_fake_sysfs_and_proc(tmp_path):
    drm = tmp_path / "drm"
    dev = drm / "card1" / "device"
    hwmon = dev / "hwmon" / "hwmon7"
    hwmon.mkdir(parents=True)
    (dev / "vendor").write_text("0x1002\n")
    (dev / "pp_dpm_sclk").write_text("0: 800Mhz\n1: 1100Mhz\n2: 2799Mhz *\n")
    (dev / "pp_dpm_mclk").write_text("0: 1000Mhz\n1: 2800Mhz *\n")
    (dev / "power_dpm_force_performance_level").write_text("high\n")
    (dev / "gpu_busy_percent").write_text("97\n")
    (dev / "mem_info_vram_used").write_text(str(1024 * 1024 * 1500))
    (dev / "mem_info_vram_total").write_text(str(1024 * 1024 * 3072))
    (dev / "mem_info_gtt_used").write_text(str(1024 * 1024 * 2048))
    (hwmon / "freq1_input").write_text("2799000000\n")
    (hwmon / "power1_average").write_text("42500000\n")
    (hwmon / "temp1_input").write_text("73500\n")

    proc = tmp_path / "proc"
    proc.mkdir()
    (proc / "loadavg").write_text("4.25 3.80 3.10 4/1000 1234\n")
    (proc / "stat").write_text("cpu  100 0 50 850 0 0 0 0 0 0\n")
    (proc / "meminfo").write_text("MemTotal: 65536000 kB\nMemAvailable: 32768000 kB\n")

    cpu_root = tmp_path / "cpu"
    for idx, khz in ((0, 3500000), (1, 3700000)):
        cdir = cpu_root / f"cpu{idx}" / "cpufreq"
        cdir.mkdir(parents=True)
        (cdir / "scaling_cur_freq").write_text(f"{khz}\n")

    sample, prev = bench_telemetry.read_sample(
        drm_root=drm,
        proc_root=proc,
        cpu_root=cpu_root,
        prev_cpu_stat=(50, 500),
        now=123.456,
    )
    assert prev == (150, 1000)
    assert sample["gpu_sclk_mhz"] == 2799.0
    assert sample["gpu_mclk_mhz"] == 2800.0
    assert sample["gpu_power_level"] == "high"
    assert sample["gpu_power_w"] == 42.5
    assert sample["gpu_temp_c"] == 73.5
    assert sample["gpu_busy_pct"] == 97.0
    assert sample["gpu_vram_used_mb"] == 1500.0
    assert sample["gpu_vram_total_mb"] == 3072.0
    assert sample["gpu_gtt_used_mb"] == 2048.0
    assert sample["cpu_load1"] == 4.25
    assert sample["cpu_util_pct"] == 20.0
    assert sample["cpu_freq_mhz"] == 3600.0
    assert sample["mem_available_mb"] == 32000.0


def test_bench_telemetry_summarize_prefers_steady_window():
    idle = _steady_samples(sclk=800.0, busy=5.0, count=3)
    active = _steady_samples(sclk=2400.0, busy=95.0, count=8)
    summary = bench_telemetry.summarize_samples(idle + active, steady_only=True)
    assert summary["count"] == 11
    assert summary["steady_count"] == 6
    assert summary["metrics"]["gpu_sclk_mhz"]["median"] == 2400.0
    line = bench_telemetry.format_summary_line(summary)
    assert "sclk 2400 MHz" in line
    assert "p10-p90" in line
    assert "pwr=auto" in line


def test_job286_trimmed_telemetry_ignores_loading_shutdown_and_single_dip():
    ta_samples = bench_telemetry.load_jsonl(JOB286_FIXTURE / "vael_q3_r2_A.telemetry.jsonl")
    tb_samples = bench_telemetry.load_jsonl(JOB286_FIXTURE / "vael_q3_r2_B.telemetry.jsonl")
    ta = bench_telemetry.summarize_samples(ta_samples, measured_duration_s=18.8)
    tb = bench_telemetry.summarize_samples(tb_samples, measured_duration_s=18.8)
    assert ta["window_mode"] == "measured_frames"
    assert tb["window_mode"] == "measured_frames"
    assert ta["steady_count"] == 19
    assert tb["steady_count"] == 19
    # Loading/shutdown 800 MHz and the single 1517 MHz sample do not skew p10-p90 or median.
    assert ta["metrics"]["gpu_sclk_mhz"]["median"] >= 2700.0
    assert ta["metrics"]["gpu_sclk_mhz"]["p10"] >= 2600.0
    status, flags = bench_compare.check_pair_telemetry(ta, tb)
    assert status == "ok"
    assert flags == []


def test_measured_window_ignores_outside_load_temp_power_but_flags_inside():
    # Loading/shutdown samples have huge load/temp/power diffs, measured window is steady.
    base_loading = _steady_samples(sclk=800.0, temp=50.0, load1=15.0, power_level="low", busy=10.0)
    ok_mid = _steady_samples(sclk=2750.0, temp=80.0, load1=3.0, power_level="auto", busy=95.0)
    for i, s in enumerate(base_loading):
        s["ts"] = 100.0 + i
    for i, s in enumerate(ok_mid):
        s["ts"] = 110.0 + i
    a_samples = base_loading + ok_mid
    b_samples = _steady_samples(
        sclk=2750.0, temp=80.0, load1=3.0, power_level="auto", busy=95.0, count=18
    )
    for i, s in enumerate(b_samples):
        s["ts"] = 100.0 + i

    ta = bench_telemetry.summarize_samples(a_samples, window_ts=(110.0, 117.0))
    tb = bench_telemetry.summarize_samples(b_samples, window_ts=(110.0, 117.0))
    assert ta["window_mode"] == "explicit_ts"
    assert bench_compare.check_pair_telemetry(ta, tb) == ("ok", [])

    # Sustained clock drop inside the measured window must still flag.
    dropped = [dict(s) for s in ok_mid]
    for s in dropped[:4]:
        s["gpu_sclk_mhz"] = 1600.0
    tb_drop = bench_telemetry.summarize_samples(dropped, measured_duration_s=8.0)
    ta_ok = bench_telemetry.summarize_samples(ok_mid, measured_duration_s=8.0)
    status, flags = bench_compare.check_pair_telemetry(ta_ok, tb_drop)
    assert status == "flagged"
    assert any("sclk unstable" in f for f in flags)

    # Real clock median difference inside the measured window must still flag.
    slower_clk = _steady_samples(sclk=2200.0, temp=80.0, load1=3.0, power_level="auto", busy=95.0)
    tb_slow = bench_telemetry.summarize_samples(slower_clk, measured_duration_s=8.0)
    status2, flags2 = bench_compare.check_pair_telemetry(ta_ok, tb_slow)
    assert status2 == "flagged"
    assert any("sclk 2750->2200" in f for f in flags2)


def test_compare_synthetic_plus_3ms_is_slower(tmp_path):
    passes = {"GPU/Basepass": 10.0, "GPU/ShadowDepths": 20.0}
    a1 = _write_csv(tmp_path / "a1.csv", _make_frames(20, 50.0, passes))
    a2 = _write_csv(tmp_path / "a2.csv", _make_frames(20, 50.0, passes))
    b1 = _write_csv(tmp_path / "b1.csv", _make_frames(20, 53.0, {**passes, "GPU/Basepass": 13.0}))
    b2 = _write_csv(tmp_path / "b2.csv", _make_frames(20, 53.1, {**passes, "GPU/Basepass": 13.1}))
    for p in (a1, a2, b1, b2):
        _write_telemetry(p.with_suffix(".telemetry.jsonl"), _steady_samples(sclk=2750.0))
    res = bench_compare.compare_pairs([(a1, b1), (a2, b2)], skip=5, limit_ms=1.0)
    assert res["overall_verdict"] == "slower"
    by_name = {m["name"]: m for m in res["metrics"]}
    assert by_name["GPUTime"]["median_diff_ms"] == pytest.approx(3.05, abs=0.05)
    assert by_name["GPU/Basepass"]["verdict"] == "slower"
    assert by_name["GPU/ShadowDepths"]["verdict"] == "no difference"


def test_compare_verdicts_no_diff_slower_faster_and_cant_tell(tmp_path):
    passes = {"GPU/Basepass": 10.0, "GPU/ShadowDepths": 20.0}
    # No difference: +0.2 and -0.1 ms
    a1 = _write_csv(tmp_path / "a1.csv", _make_frames(20, 50.0, passes))
    b1 = _write_csv(tmp_path / "b1.csv", _make_frames(20, 50.2, passes))
    a2 = _write_csv(tmp_path / "a2.csv", _make_frames(20, 50.0, passes))
    b2 = _write_csv(tmp_path / "b2.csv", _make_frames(20, 49.9, passes))
    for p in (a1, b1, a2, b2):
        _write_telemetry(p.with_suffix(".telemetry.jsonl"), _steady_samples())
    res = bench_compare.compare_pairs([(a1, b1), (a2, b2)], skip=5, limit_ms=1.0)
    assert res["overall_verdict"] == "no difference"
    assert res["telemetry_status"] == "ok"

    # Real +2.0 ms regression (spread 0.2 <= 1.0)
    b1_s = _write_csv(
        tmp_path / "b1_s.csv",
        _make_frames(20, 52.0, {"GPU/Basepass": 12.0, "GPU/ShadowDepths": 20.0}),
    )
    b2_s = _write_csv(
        tmp_path / "b2_s.csv",
        _make_frames(20, 52.2, {"GPU/Basepass": 12.2, "GPU/ShadowDepths": 20.0}),
    )
    _write_telemetry(b1_s.with_suffix(".telemetry.jsonl"), _steady_samples())
    _write_telemetry(b2_s.with_suffix(".telemetry.jsonl"), _steady_samples())
    res_s = bench_compare.compare_pairs([(a1, b1_s), (a2, b2_s)], skip=5, limit_ms=1.0)
    assert res_s["overall_verdict"] == "slower"
    by_name = {m["name"]: m for m in res_s["metrics"]}
    assert by_name["GPU/Basepass"]["verdict"] == "slower"
    assert by_name["GPU/ShadowDepths"]["verdict"] == "no difference"

    # Real -1.8 ms win
    b1_f = _write_csv(tmp_path / "b1_f.csv", _make_frames(20, 48.2, passes))
    b2_f = _write_csv(tmp_path / "b2_f.csv", _make_frames(20, 48.0, passes))
    _write_telemetry(b1_f.with_suffix(".telemetry.jsonl"), _steady_samples())
    _write_telemetry(b2_f.with_suffix(".telemetry.jsonl"), _steady_samples())
    res_f = bench_compare.compare_pairs([(a1, b1_f), (a2, b2_f)], skip=5, limit_ms=1.0)
    assert res_f["overall_verdict"] == "faster"

    # Spread > limit -> can't tell even if median is near 0
    b1_n = _write_csv(tmp_path / "b1_n.csv", _make_frames(20, 48.5, passes))
    b2_n = _write_csv(tmp_path / "b2_n.csv", _make_frames(20, 51.5, passes))
    _write_telemetry(b1_n.with_suffix(".telemetry.jsonl"), _steady_samples())
    _write_telemetry(b2_n.with_suffix(".telemetry.jsonl"), _steady_samples())
    res_n = bench_compare.compare_pairs([(a1, b1_n), (a2, b2_n)], skip=5, limit_ms=1.0)
    assert res_n["overall_verdict"] == "can't tell"
    assert "spread" in res_n["overall_reason"]

    # Single pair -> can't tell
    res_1 = bench_compare.compare_pairs([(a1, b1_s)], skip=5, limit_ms=1.0)
    assert res_1["overall_verdict"] == "can't tell"
    assert "only 1 pair" in res_1["overall_reason"]


def test_compare_flags_clock_power_temp_mem_and_load(tmp_path):
    a1 = _write_csv(tmp_path / "a1.csv", _make_frames(20, 50.0, {"GPU/Basepass": 10.0}))
    b1 = _write_csv(tmp_path / "b1.csv", _make_frames(20, 52.0, {"GPU/Basepass": 12.0}))
    a2 = _write_csv(tmp_path / "a2.csv", _make_frames(20, 50.0, {"GPU/Basepass": 10.0}))
    b2 = _write_csv(tmp_path / "b2.csv", _make_frames(20, 52.0, {"GPU/Basepass": 12.0}))

    base = _steady_samples(sclk=2400.0, power_level="auto", temp=68.0, vram_mb=1200.0, load1=2.0)
    bad = _steady_samples(sclk=2000.0, power_level="low", temp=80.0, vram_mb=2000.0, load1=9.0)
    _write_telemetry(a1.with_suffix(".telemetry.jsonl"), base)
    _write_telemetry(b1.with_suffix(".telemetry.jsonl"), bad)
    _write_telemetry(a2.with_suffix(".telemetry.jsonl"), base)
    _write_telemetry(b2.with_suffix(".telemetry.jsonl"), base)

    res = bench_compare.compare_pairs([(a1, b1), (a2, b2)], skip=5, limit_ms=1.0)
    assert res["telemetry_status"] == "flagged"
    assert res["flagged"] is True
    assert res["overall_verdict"] == "can't tell"
    joined = " ".join(res["flags"])
    assert "sclk" in joined
    assert "power state" in joined
    assert "temp" in joined
    assert "gpu mem" in joined
    assert "cpu load" in joined

    report = bench_compare.format_report(res)
    assert "FLAGS:" in report


def test_compare_flags_uniform_shift_when_telemetry_missing(tmp_path):
    passes_a = {
        "GPU/VolumetricCloud": 35.0,
        "GPU/ShadowDepths": 20.0,
        "GPU/NaniteVisBuffer": 8.0,
        "GPU/Basepass": 7.0,
        "GPU/TemporalSuperResolution": 4.0,
    }
    passes_b = {k: v * 1.15 for k, v in passes_a.items()}
    a1 = _write_csv(tmp_path / "a1.csv", _make_frames(20, 80.0, passes_a))
    b1 = _write_csv(tmp_path / "b1.csv", _make_frames(20, 92.0, passes_b))
    a2 = _write_csv(tmp_path / "a2.csv", _make_frames(20, 80.0, passes_a))
    b2 = _write_csv(tmp_path / "b2.csv", _make_frames(20, 92.0, passes_b))

    res = bench_compare.compare_pairs([(a1, b1), (a2, b2)], skip=5, limit_ms=1.0)
    assert res["telemetry_status"] == "missing"
    assert res["overall_verdict"] == "can't tell"
    assert any("uniform pass shift" in f for f in res["flags"])


def test_saved_job_278_samples_report_cant_tell():
    harbor = [SAVED_ROOT / "bench_after_high" / f"harbor_q3_{i}.csv" for i in (1, 2, 3)]
    vael = [SAVED_ROOT / "bench_after_high" / f"vael_q3_{i}.csv" for i in (1, 2, 3)]
    if not all(p.is_file() for p in harbor + vael):
        pytest.skip("saved job 278 samples not present")

    res_h = bench_compare.compare_pairs(
        bench_compare.self_check_pairs([str(p) for p in harbor]),
        skip=300,
        limit_ms=1.0,
        label="job 278 harbor",
    )
    assert res_h["overall_verdict"] == "can't tell"
    assert res_h["telemetry_status"] == "missing"
    assert any(p["uniform_shift_hint"] for p in res_h["pairs"])
    by_h = {m["name"]: m for m in res_h["metrics"]}
    assert by_h["GPUTime"]["spread_ms"] > 30.0
    assert by_h["GPU/VolumetricCloud"]["verdict"] == "can't tell"
    assert by_h["GPU/TemporalSuperResolution"]["verdict"] == "can't tell"

    res_v = bench_compare.compare_pairs(
        bench_compare.self_check_pairs([str(p) for p in vael]),
        skip=300,
        limit_ms=1.0,
        label="job 278 vael",
    )
    assert res_v["overall_verdict"] == "can't tell"
    assert any(p["uniform_shift_hint"] for p in res_v["pairs"])
    by_v = {m["name"]: m for m in res_v["metrics"]}
    assert by_v["GPUTime"]["spread_ms"] > 10.0


def test_saved_before_after_samples():
    before_h = [SAVED_ROOT / "bench_before" / f"harbor_q3_{i}.csv" for i in (1, 2)]
    after_h = [SAVED_ROOT / "bench_after" / f"harbor_q3_{i}.csv" for i in (1, 2)]
    before_v = [SAVED_ROOT / "bench_before" / f"vael_q3_{i}.csv" for i in (1, 2)]
    after_v = [SAVED_ROOT / "bench_after" / f"vael_q3_{i}.csv" for i in (1, 2)]
    before_hq0 = [SAVED_ROOT / "bench_before" / f"harbor_q0_{i}.csv" for i in (1, 2)]
    after_hq0 = [SAVED_ROOT / "bench_after" / f"harbor_q0_{i}.csv" for i in (1, 2)]
    if not all(
        p.is_file() for p in before_h + after_h + before_v + after_v + before_hq0 + after_hq0
    ):
        pytest.skip("saved before/after samples not present")

    res_h = bench_compare.compare_pairs(
        list(zip(before_h, after_h, strict=True)), skip=300, limit_ms=1.0
    )
    assert res_h["overall_verdict"] == "can't tell"
    # Pair 2 had a uniform +6% shift with missing telemetry, so VolumetricCloud must not be
    # reported as a confident regression either.
    by_h = {m["name"]: m for m in res_h["metrics"]}
    assert by_h["GPU/VolumetricCloud"]["verdict"] == "can't tell"

    res_v = bench_compare.compare_pairs(
        list(zip(before_v, after_v, strict=True)), skip=300, limit_ms=1.0
    )
    assert res_v["overall_verdict"] == "can't tell"

    res_q0 = bench_compare.compare_pairs(
        list(zip(before_hq0, after_hq0, strict=True)), skip=300, limit_ms=1.0
    )
    assert res_q0["overall_verdict"] == "no difference"


def test_saved_job_286_self_check_reports_no_difference():
    manifest = JOB286_SCRATCH / "manifest.json"
    if not manifest.is_file():
        pytest.skip("saved job 286 self-check files not present")
    grouped = bench_compare.pairs_from_manifest(manifest)
    assert set(grouped) == {"harbor", "vael"}
    for scene, (csv_pairs, tel_pairs) in grouped.items():
        res = bench_compare.compare_pairs(
            csv_pairs, telemetry_pairs=tel_pairs, skip=300, limit_ms=1.0, label=scene
        )
        assert res["telemetry_status"] == "ok", f"{scene}: {res['flags']}"
        assert res["overall_verdict"] == "no difference", f"{scene}: {res['overall_reason']}"


def test_bench_ab_interleaves_and_writes_manifest(tmp_path):
    order_log = tmp_path / "order.txt"
    args_log = tmp_path / "args.txt"
    fake_ride = tmp_path / "fake_ride.sh"
    fake_ride.write_text(
        f"""#!/usr/bin/env bash
set -eu
echo "${{OC_RIDE_CSV##*/}}" >> "{order_log}"
echo "ride_test: size 640x360, level $OC_MAP, cvars ${{OC_CVARS:-local=1}}"
printf '%s\\n' "$*" >> "{args_log}"
mkdir -p "$OC_OUT"
touch "$OC_OUT/dummy.png"
python3 - "$OC_RIDE_CSV" <<'PY'
import csv, sys
with open(sys.argv[1], "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["EVENTS", "FrameTime", "GPUTime", "GPU/Basepass"])
    for i in range(20):
        w.writerow(["", "52.0", "50.0", "10.0"])
PY
""",
        encoding="utf-8",
    )
    fake_ride.chmod(0o755)
    fake_ue = tmp_path / "fake_ue"
    fake_ue.mkdir()
    out_dir = tmp_path / "ab_out"

    env = {
        **os.environ,
        "UE_ROOT": str(fake_ue),
        "OC_UE_DIR": str(fake_ue),
        "OC_RIDE_SCRIPT": str(fake_ride),
        "OC_EDITOR_NAMES": "no-such-test-editor",
        "OC_SLOT_WAIT": "1",
        "OC_TIMEOUT": "30",
        "OC_CVARS": "mine=1",
    }
    env.pop("OC_MAP", None)
    proc = subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "smoke",
            "--reps",
            "2",
            "--scenes",
            "harbor:900,vael:33700",
            "--skip",
            "5",
            "--limit",
            "1.0",
            "--sample-interval",
            "0.2",
            "--route",
            "Mainland Classic",
            "--b-args",
            "-RideView=2",
            "--out",
            str(out_dir),
            "--no-build",
        ],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    assert "bench_ab: comparing pairs" in proc.stdout
    order = order_log.read_text(encoding="utf-8").splitlines()
    assert order == [
        "harbor_q3_r1_A.csv",
        "harbor_q3_r1_B.csv",
        "vael_q3_r1_A.csv",
        "vael_q3_r1_B.csv",
        "harbor_q3_r2_A.csv",
        "harbor_q3_r2_B.csv",
        "vael_q3_r2_A.csv",
        "vael_q3_r2_B.csv",
    ]
    # The game takes the first match, so a side's own arguments come before the bench's.
    a_line, b_line = args_log.read_text(encoding="utf-8").splitlines()[:2]
    assert "-RideRoute=Mainland Classic" in a_line and "-RideView=2" not in a_line
    assert b_line.index("-RideView=2") < b_line.index("-RideView=1")
    assert not (out_dir / "tmp_frames").exists()
    # The report starts with what each side ran with; the caller's OC_CVARS reaches both.
    text = (out_dir / "report.txt").read_text(encoding="utf-8")
    used = "size 640x360, level /Game/World/L_World, cvars mine=1"
    assert f"  A: {used}\n" in text and f"  B: {used}, game args -RideView=2\n" in text
    manifest = json.loads((out_dir / "manifest.json").read_text(encoding="utf-8"))
    assert len(manifest["runs"]) == 8
    for run in manifest["runs"]:
        assert Path(run["csv"]).is_file()
        assert Path(run["telemetry"]).is_file()
    report = json.loads((out_dir / "report.json").read_text(encoding="utf-8"))
    assert len(report["scenes"]) == 2
    for scene_res in report["scenes"]:
        assert scene_res["overall_verdict"] in ("no difference", "can't tell")


def _make_fake_ride_with_log(tmp_path: Path, *, b_log_lines: str, fail_r2_b: bool = False) -> Path:
    b_fixture = tmp_path / "b_log_fixture.txt"
    b_fixture.write_text(b_log_lines + "\n", encoding="utf-8")
    fake_ride = tmp_path / "fake_ride_log.sh"
    fake_ride.write_text(
        f"""#!/usr/bin/env bash
set -eu
echo "ride_test: size 1920x1080, level $OC_MAP, cvars ${{OC_CVARS:-none}}"
if [ -n "${{OC_DRY_RUN:-}}" ]; then
    echo "ride_test: would run: dry $OC_RIDE_CSV $OC_RIDE_LOG"
    exit 0
fi
mkdir -p "$OC_OUT"
python3 - "$OC_RIDE_CSV" <<'PY'
import csv, sys
with open(sys.argv[1], "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["EVENTS", "FrameTime", "GPUTime", "GPU/Basepass"])
    for i in range(20):
        w.writerow(["", "52.0", "50.0", "10.0"])
PY
if [ -n "${{OC_RIDE_LOG:-}}" ]; then
    base=${{OC_RIDE_CSV##*/}}
    if [[ $base == *_B.csv ]]; then
        if [ "{1 if fail_r2_b else 0}" = "1" ] && [[ $base == *_r2_B.csv ]]; then
            printf 'LogInit: no cattle line here\\n' >"$OC_RIDE_LOG"
        else
            cp -- {shlex.quote(str(b_fixture))} "$OC_RIDE_LOG"
        fi
    else
        printf 'LogInit: baseline A run\\n' >"$OC_RIDE_LOG"
    fi
fi
""",
        encoding="utf-8",
    )
    fake_ride.chmod(0o755)
    return fake_ride


def _bench_ab_env(tmp_path: Path, fake_ride: Path, **extra: str) -> dict[str, str]:
    fake_ue = tmp_path / "fake_ue"
    fake_ue.mkdir(exist_ok=True)
    env = {
        **os.environ,
        "UE_ROOT": str(fake_ue),
        "OC_UE_DIR": str(fake_ue),
        "OC_RIDE_SCRIPT": str(fake_ride),
        "OC_EDITOR_NAMES": "no-such-test-editor",
        "OC_SLOT_WAIT": "1",
        "OC_TIMEOUT": "30",
        **extra,
    }
    env.pop("OC_MAP", None)
    return env


def test_bench_ab_keeps_game_log_and_gzips_large_logs(tmp_path):
    big_text = "RideCattle: site 16165 shown, nearest 95 m off\n" + ("x" * 200)
    fake_ride = _make_fake_ride_with_log(tmp_path, b_log_lines=big_text)

    # Small threshold compresses B logs (and leaves smaller A logs uncompressed).
    out_dir = tmp_path / "ab_gz"
    req_pat = r"^RideCattle: site [0-9]+ shown, nearest 95 m off$"
    subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "gz-test",
            "--reps",
            "2",
            "--scenes",
            "moor:11900",
            "--skip",
            "5",
            "--limit",
            "1.0",
            "--sample-interval",
            "0.2",
            "--require",
            req_pat,
            "--out",
            str(out_dir),
            "--no-build",
        ],
        env=_bench_ab_env(tmp_path, fake_ride, OC_BENCH_LOG_GZIP_BYTES="128"),
        capture_output=True,
        text=True,
        check=True,
    )
    manifest = json.loads((out_dir / "manifest.json").read_text(encoding="utf-8"))
    assert manifest["require"] == [req_pat]
    for run in manifest["runs"]:
        log_path = Path(run["log"])
        assert log_path.is_file()
        if run["side"] == "A":
            assert log_path.suffix == ".log"
            assert "baseline A run" in log_path.read_text(encoding="utf-8")
        else:
            assert log_path.name.endswith(".log.gz")
            assert not Path(str(log_path).removesuffix(".gz")).exists()
            with gzip.open(log_path, "rt", encoding="utf-8") as f:
                lines = f.read().splitlines()
                assert "RideCattle: site 16165 shown, nearest 95 m off" in lines

    report_txt = (out_dir / "report.txt").read_text(encoding="utf-8")
    assert f"Require (B log): /{req_pat}/ (status=ok)" in report_txt
    assert "B log=ok" in report_txt
    assert "RideCattle: site 16165 shown, nearest 95 m off" in report_txt
    assert "B INVALID" not in report_txt

    report_json = json.loads((out_dir / "report.json").read_text(encoding="utf-8"))
    assert report_json["require_status"] == "ok"
    assert report_json["overall_verdict"] in ("no difference", "can't tell")


def test_bench_ab_require_marks_invalid_b_run(tmp_path):
    # Rep 1 B matches, rep 2 B does not -> report.txt marks pair 2 B INVALID and verdict invalid.
    fake_ride = _make_fake_ride_with_log(
        tmp_path,
        b_log_lines=(
            "RideCattle: site 16165 has a calf 2.8 m from a cow\n"
            "RideCattle: site 16165 shown, nearest 95 m off"
        ),
        fail_r2_b=True,
    )
    out_dir = tmp_path / "ab_invalid"
    calf_pat = r"^RideCattle: site [0-9]+ has a calf 2\.8 m from a cow$"
    shown_pat = r"^RideCattle: site [0-9]+ shown, nearest 95 m off$"
    subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "req-fail",
            "--reps",
            "2",
            "--scenes",
            "moor:11900",
            "--skip",
            "5",
            "--limit",
            "1.0",
            "--sample-interval",
            "0.2",
            "--require",
            calf_pat,
            "--require",
            shown_pat,
            "--out",
            str(out_dir),
            "--no-build",
        ],
        env=_bench_ab_env(tmp_path, fake_ride),
        capture_output=True,
        text=True,
        check=True,
    )
    report_txt = (out_dir / "report.txt").read_text(encoding="utf-8")
    assert "status=invalid" in report_txt
    assert "Verdict: invalid" in report_txt
    assert "pair 1:" in report_txt and "B log=ok" in report_txt
    assert f"B INVALID: no line matching /{calf_pat}/" in report_txt
    assert f"no line matching /{shown_pat}/" in report_txt

    report_json = json.loads((out_dir / "report.json").read_text(encoding="utf-8"))
    assert report_json["require_status"] == "invalid"
    assert report_json["overall_verdict"] == "invalid"
    assert report_json["pairs"][0]["require_status"] == "ok"
    assert report_json["pairs"][1]["require_status"] == "invalid"
    assert all(m["verdict"] == "invalid" for m in report_json["metrics"])


def test_bench_ab_require_rejects_missing_log_and_bad_regex_and_supports_dry_run(tmp_path):
    # Fake ride that does NOT write OC_RIDE_LOG at all.
    no_log_ride = tmp_path / "no_log_ride.sh"
    no_log_ride.write_text(
        """#!/usr/bin/env bash
set -eu
echo "ride_test: size 640x360, level $OC_MAP, cvars none"
if [ -n "${OC_DRY_RUN:-}" ]; then
    echo "ride_test: would run: dry"
    exit 0
fi
mkdir -p "$OC_OUT"
python3 - "$OC_RIDE_CSV" <<'PY'
import csv, sys
with open(sys.argv[1], "w", newline="") as f:
    w = csv.writer(f)
    w.writerow(["EVENTS", "FrameTime", "GPUTime"])
    for _ in range(15):
        w.writerow(["", "52.0", "50.0"])
PY
""",
        encoding="utf-8",
    )
    no_log_ride.chmod(0o755)
    env = _bench_ab_env(tmp_path, no_log_ride)

    # Missing B log with --require marks runs invalid.
    out_missing = tmp_path / "ab_missing_log"
    subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "missing-log",
            "--reps",
            "2",
            "--scenes",
            "moor:11900",
            "--skip",
            "5",
            "--require",
            "RideCattle: site [0-9]+ shown",
            "--out",
            str(out_missing),
            "--no-build",
        ],
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    report_txt = (out_missing / "report.txt").read_text(encoding="utf-8")
    assert "Verdict: invalid" in report_txt
    assert "B INVALID: B log missing" in report_txt

    # Invalid regex fails immediately with exit 2.
    bad = subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "bad-rx",
            "--require",
            "[unclosed",
            "--out",
            str(tmp_path / "ab_bad"),
            "--no-build",
        ],
        env=env,
        capture_output=True,
        text=True,
    )
    assert bad.returncode == 2
    assert "invalid --require regex" in bad.stderr
    assert not (tmp_path / "ab_bad").exists()

    # OC_DRY_RUN=1 validates and writes nothing.
    dry_out = tmp_path / "ab_dry"
    dry = subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "dry-test",
            "--reps",
            "5",
            "--scenes",
            "moor:11900",
            "--require",
            "RideCattle: site [0-9]+ shown",
            "--out",
            str(dry_out),
        ],
        env={**env, "OC_DRY_RUN": "1"},
        capture_output=True,
        text=True,
        check=True,
    )
    assert "bench_ab: dry run" in dry.stdout
    assert "would run: dry" in dry.stdout
    assert not dry_out.exists()


def test_compare_require_reads_plain_and_gzipped_logs_and_ignore_telemetry_keeps_invalid(tmp_path):
    passes = {"GPU/Basepass": 10.0}
    a1 = _write_csv(tmp_path / "a1.csv", _make_frames(20, 50.0, passes))
    b1 = _write_csv(tmp_path / "b1.csv", _make_frames(20, 50.0, passes))
    a2 = _write_csv(tmp_path / "a2.csv", _make_frames(20, 50.0, passes))
    b2 = _write_csv(tmp_path / "b2.csv", _make_frames(20, 50.0, passes))
    for p in (a1, b1, a2, b2):
        _write_telemetry(p.with_suffix(".telemetry.jsonl"), _steady_samples())

    b1.with_suffix(".log").write_text(
        "LogRideCattle: RideCattle: site 42 shown\n", encoding="utf-8"
    )
    with gzip.open(b2.with_suffix(".log.gz"), "wt", encoding="utf-8") as f:
        f.write("LogRideCattle: RideCattle: site 42 shown\n")

    ok = bench_compare.compare_pairs(
        [(a1, b1), (a2, b2)],
        require=[r"RideCattle: site \d+ shown"],
        skip=5,
        limit_ms=1.0,
    )
    assert ok["require_status"] == "ok"
    assert ok["overall_verdict"] == "no difference"

    # Overwrite b2.log.gz without the required line; even ignore_telemetry=True must stay invalid.
    with gzip.open(b2.with_suffix(".log.gz"), "wt", encoding="utf-8") as f:
        f.write("LogInit: nothing drawn\n")
    bad = bench_compare.compare_pairs(
        [(a1, b1), (a2, b2)],
        require=[r"RideCattle: site \d+ shown"],
        skip=5,
        limit_ms=1.0,
        ignore_telemetry=True,
    )
    assert bad["require_status"] == "invalid"
    assert bad["overall_verdict"] == "invalid"
    assert "B INVALID" in bench_compare.format_report(bad)


def test_bench_ab_relative_out_with_spaces_and_bad_args(tmp_path):
    fake_ride = _make_fake_ride_with_log(
        tmp_path,
        b_log_lines="LogInit: start\nRideCattle: site 16165 shown, nearest 95 m off",
    )
    env = _bench_ab_env(tmp_path, fake_ride)
    rel_out = "rel out dir"
    expected_out = (tmp_path / rel_out).resolve()

    # Dry run resolves relative --out with spaces to an absolute path and writes nothing.
    dry = subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "rel-dry",
            "--scenes",
            "moor:11900",
            "--out",
            rel_out,
            "--no-build",
        ],
        cwd=tmp_path,
        env={**env, "OC_DRY_RUN": "1"},
        capture_output=True,
        text=True,
        check=True,
    )
    assert f"out={expected_out}" in dry.stdout
    assert not expected_out.exists()

    # Real run writes CSV, log, manifest, and reports into the absolute path.
    subprocess.run(
        [
            "bash",
            str(HERE / "bench_ab.sh"),
            "rel-real",
            "--reps",
            "1",
            "--scenes",
            "moor:11900",
            "--skip",
            "5",
            "--sample-interval",
            "0.2",
            "--require",
            r"^RideCattle: site [0-9]+ shown, nearest 95 m off$",
            "--out",
            rel_out,
            "--no-build",
        ],
        cwd=tmp_path,
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    manifest = json.loads((expected_out / "manifest.json").read_text(encoding="utf-8"))
    for run in manifest["runs"]:
        assert Path(run["csv"]).is_file()
        assert Path(run["log"]).is_file()
        assert Path(run["log"]).parent == expected_out
    assert "B log=ok" in (expected_out / "report.txt").read_text(encoding="utf-8")

    # Missing --require argument exits 2 cleanly instead of unbound variable.
    missing_arg = subprocess.run(
        ["bash", str(HERE / "bench_ab.sh"), "missing-req", "--require"],
        env=env,
        capture_output=True,
        text=True,
    )
    assert missing_arg.returncode == 2
    assert "--require requires a REGEX argument" in missing_arg.stderr

    # Invalid OC_BENCH_LOG_GZIP_BYTES fails upfront in both dry-run and real mode.
    for mode_env in (
        {**env, "OC_BENCH_LOG_GZIP_BYTES": "notanumber", "OC_DRY_RUN": "1"},
        {**env, "OC_BENCH_LOG_GZIP_BYTES": "12.5"},
    ):
        bad_gz_out = tmp_path / "should_not_exist"
        bad_gz = subprocess.run(
            [
                "bash",
                str(HERE / "bench_ab.sh"),
                "bad-gz",
                "--out",
                str(bad_gz_out),
                "--no-build",
            ],
            env=mode_env,
            capture_output=True,
            text=True,
        )
        assert bad_gz.returncode == 2
        assert "OC_BENCH_LOG_GZIP_BYTES" in bad_gz.stderr
        assert not bad_gz_out.exists()


def test_compare_require_corrupt_gzip_and_invalid_without_metrics(tmp_path):
    passes = {"GPU/Basepass": 10.0}
    a1 = _write_csv(tmp_path / "a1.csv", _make_frames(10, 50.0, passes))
    b1 = _write_csv(tmp_path / "b1.csv", _make_frames(10, 50.0, passes))
    # Valid gzip header followed by truncated stream triggers EOFError/BadGzipFile.
    gz_path = b1.with_suffix(".log.gz")
    raw_gz = gzip.compress(b"RideCattle: site 42 shown\n" * 50)
    gz_path.write_bytes(raw_gz[: len(raw_gz) // 2])

    corrupt = bench_compare.compare_pairs(
        [(a1, b1)],
        require=[r"^RideCattle: site \d+ shown$"],
        skip=2,
        limit_ms=1.0,
    )
    assert corrupt["require_status"] == "invalid"
    assert corrupt["overall_verdict"] == "invalid"
    assert gz_path.name in corrupt["overall_reason"]
    assert gz_path.name in bench_compare.format_report(corrupt)

    # No headline metric survives warm-up (skip >= frames) and requirement fails -> still invalid.
    gz_path.unlink()
    b1.with_suffix(".log").write_text("LogInit: nothing here\n", encoding="utf-8")
    no_metrics = bench_compare.compare_pairs(
        [(a1, b1)],
        require=[r"^RideCattle: site \d+ shown$"],
        skip=100,
        limit_ms=1.0,
    )
    assert no_metrics["metrics"] == []
    assert no_metrics["require_status"] == "invalid"
    assert no_metrics["overall_verdict"] == "invalid"
    assert "Verdict: invalid" in bench_compare.format_report(no_metrics)
