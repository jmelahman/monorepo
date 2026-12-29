#!/usr/bin/env bash
# Interleaved A/B fixed-step frame-time bench (A B A B ... per scene), recording GPU clock,
# power state, temperature, GPU memory use and CPU load beside every run, then comparing pairs
# with scripts/bench_compare.py (median diff, spread, telemetry flags and "can't tell").
#
# Usage (inside vv, from veloverse/):
#   scripts/bench_ab.sh TAG [options]
#
# Options:
#   --reps N              number of A/B pairs per scene (default: 3)
#   --scenes "S:M,..."    comma- or space-separated scene:start_metres pairs (default: "harbor:900,vael:33700")
#   --quality N           -RideQuality preset (default: 3, High)
#   --frames N            -csvCaptureFrames count (default: 600)
#   --fps N               fixed -Benchmark -FPS rate (default: 24)
#   --skip N              warmup frames skipped in comparison (default: 300)
#   --limit MS            spread / change threshold in ms (default: 1.0)
#   --sample-interval S   telemetry sample interval in seconds (default: 1.0)
#   --a-args "ARGS"       extra game arguments for A runs; they win over the ones set here
#                         (e.g. -RideView=2 for the chase view)
#   --b-args "ARGS"       extra game arguments for B runs
#   --a-cvars "CVARS"     OC_CVARS for A runs (semicolon or comma separated; default: OC_CVARS)
#   --b-cvars "CVARS"     OC_CVARS for B runs (semicolon or comma separated; default: OC_CVARS)
#   --a-map MAP           level for A runs (default: OC_MAP or /Game/World/L_World)
#   --b-map MAP           level for B runs (default: OC_MAP or /Game/World/L_World)
#   --route TITLE         ride this route (its title, e.g. "Mainland Classic"; default: the level's first)
#   --require REGEX       require each B run's game log (ride_test.log) to have a line matching REGEX
#                         (repeatable; a B run with no match is marked invalid in report.txt)
#   --out DIR             output directory (default: shared scratch/<ticket>/bench_ab/<tag>)
#   --no-build            skip scripts/build_editor.sh
#
# Environment: OC_TIMEOUT (default 420 s per run), OC_RIDE_SCRIPT (default scripts/ride_test.sh),
# OC_BENCH_LOG_GZIP_BYTES (default 1048576: compress a run's full game log to .log.gz at or above
# this size), OC_DRY_RUN=1 (validate options and dry-run each side once without starting Unreal).
# The size and console variables are OC_RES and OC_CVARS (or --a-cvars/--b-cvars) when given, else
# /workspace/ue/local.env's. report.txt starts with what each side really ran with.
set -euo pipefail
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"

tag=
reps=3
scenes="harbor:900,vael:33700"
quality=3
frames=600
fps=24
skip=300
limit=1.0
sample_interval=1.0
a_args=
b_args=
a_cvars=${OC_CVARS:-}
b_cvars=${OC_CVARS:-}
a_map=$(oc_map_level "${OC_MAP:-}")
b_map=$(oc_map_level "${OC_MAP:-}")
route=()
requires=()
out=
do_build=1
ride_script=${OC_RIDE_SCRIPT:-$here/ride_test.sh}
log_gzip_bytes=${OC_BENCH_LOG_GZIP_BYTES:-1048576}

while [ $# -gt 0 ]; do
	case "$1" in
	--reps)
		reps=$2
		shift 2
		;;
	--scenes)
		scenes=$2
		shift 2
		;;
	--quality)
		quality=$2
		shift 2
		;;
	--frames)
		frames=$2
		shift 2
		;;
	--fps)
		fps=$2
		shift 2
		;;
	--skip)
		skip=$2
		shift 2
		;;
	--limit)
		limit=$2
		shift 2
		;;
	--sample-interval)
		sample_interval=$2
		shift 2
		;;
	--a-args)
		a_args=$2
		shift 2
		;;
	--b-args)
		b_args=$2
		shift 2
		;;
	--a-cvars)
		a_cvars=$2
		shift 2
		;;
	--b-cvars)
		b_cvars=$2
		shift 2
		;;
	--a-map)
		a_map=$2
		shift 2
		;;
	--b-map)
		b_map=$2
		shift 2
		;;
	--route)
		route=(-RideRoute="$2")
		shift 2
		;;
	--require)
		if [ $# -lt 2 ]; then
			echo "bench_ab: --require requires a REGEX argument" >&2
			exit 2
		fi
		requires+=("$2")
		shift 2
		;;
	--out)
		out=$2
		shift 2
		;;
	--no-build)
		do_build=0
		shift
		;;
	-h | --help)
		sed -n '2,36p' "$0"
		exit 0
		;;
	-*)
		echo "bench_ab: unknown option: $1" >&2
		exit 2
		;;
	*)
		if [ -z "$tag" ]; then
			tag=$1
			shift
		else
			echo "bench_ab: unexpected argument: $1" >&2
			exit 2
		fi
		;;
	esac
done

[ -n "$tag" ] || {
	echo "usage: bench_ab.sh TAG [options]" >&2
	exit 2
}

if ! [[ $log_gzip_bytes =~ ^-?[0-9]+$ ]]; then
	echo "bench_ab: invalid OC_BENCH_LOG_GZIP_BYTES='$log_gzip_bytes' (expected an integer byte threshold; negative disables compression)" >&2
	exit 2
fi

if [ "${#requires[@]}" -gt 0 ]; then
	python3 - "${requires[@]}" <<'PY' || exit 2
import re, sys
for pat in sys.argv[1:]:
    if not pat:
        print("bench_ab: invalid --require regex '': must not be empty", file=sys.stderr)
        sys.exit(2)
    try:
        re.compile(pat)
    except re.error as exc:
        print(f"bench_ab: invalid --require regex {pat!r}: {exc}", file=sys.stderr)
        sys.exit(2)
PY
fi

if [ -z "$out" ]; then
	out=$(python3 "$here/scratch.py" path bench_ab "$tag")
fi
out=$(python3 -c 'import os, sys; print(os.path.abspath(sys.argv[1]))' "$out")

read -ra scene_list <<<"${scenes//,/ }"
a_extra=()
[ -z "$a_args" ] || read -ra a_extra <<<"$a_args"
b_extra=()
[ -z "$b_args" ] || read -ra b_extra <<<"$b_args"

if [ -n "${OC_DRY_RUN:-}" ]; then
	echo "bench_ab: dry run tag=$tag out=$out reps=$reps scenes=$scenes quality=$quality frames=$frames fps=$fps skip=$skip limit=$limit"
	if [ "${#requires[@]}" -gt 0 ]; then
		printf 'bench_ab: dry run require:'
		printf ' %q' "${requires[@]}"
		printf '\n'
	fi
	if [ "$do_build" -eq 1 ]; then
		echo "bench_ab: dry run would run $here/build_editor.sh"
	fi
	for entry in "${scene_list[@]}"; do
		scene=${entry%%:*}
		start=${entry##*:}
		for side in A B; do
			name=${scene}_q${quality}_r1_${side}
			if [ "$side" = A ]; then
				map=$a_map
				cvars=$a_cvars
				side_extra=("${a_extra[@]+"${a_extra[@]}"}")
			else
				map=$b_map
				cvars=$b_cvars
				side_extra=("${b_extra[@]+"${b_extra[@]}"}")
			fi
			echo "=== bench_ab (dry run): $name (map=$map start=$start q=$quality) ==="
			OC_DRY_RUN=1 \
				OC_MAP="$map" \
				OC_CVARS="$cvars" \
				OC_TIMEOUT="${OC_TIMEOUT:-420}" \
				OC_OUT="$out" \
				OC_RIDE_CSV="$out/${name}.csv" \
				OC_RIDE_LOG="$out/${name}.log" \
				bash "$ride_script" 250 999 "$start" \
				"${side_extra[@]+"${side_extra[@]}"}" "${route[@]+"${route[@]}"}" \
				-RideQuality="$quality" -RideTimeOfDay=2 -RideWeather=1 -RideView=1 \
				-Benchmark -FPS="$fps" -csvCaptureFrames="$frames" -ExitAfterCsvProfiling \
				-csvGpuStats '-ExecCmds=t.MaxFPS 0,r.VSync 0'
		done
	done
	exit 0
fi

python3 "$here/scratch.py" prune >/dev/null || true
mkdir -p "$out" && chmod a+rwx "$out"

if [ "$do_build" -eq 1 ]; then
	"$here/build_editor.sh"
fi
python3 "$here/editor_slot.py" || exit 1

manifest=$out/manifest.json
tmp_frames=$out/tmp_frames
tel_pid=
tel_stop=

# shellcheck disable=SC2329 # invoked by EXIT trap
cleanup() {
	if [ -n "${tel_stop:-}" ]; then
		: >"$tel_stop" 2>/dev/null || true
	fi
	if [ -n "${tel_pid:-}" ] && kill -0 "$tel_pid" 2>/dev/null; then
		wait "$tel_pid" 2>/dev/null || true
	fi
	rm -f -- "${tel_stop:-}"
	rm -rf -- "$tmp_frames"
}
trap cleanup EXIT

python3 - "$manifest" "$tag" "$reps" "$quality" "$frames" "$fps" "$skip" "$limit" "${requires[@]+"${requires[@]}"}" <<'PY'
import json, sys
from pathlib import Path
path, tag, reps, quality, frames, fps, skip, limit = sys.argv[1:9]
require = sys.argv[9:]
Path(path).write_text(json.dumps({
    "tag": tag,
    "reps": int(reps),
    "quality": int(quality),
    "frames": int(frames),
    "fps": int(fps),
    "skip": int(skip),
    "limit_ms": float(limit),
    "require": require,
    "runs": [],
}, indent=2) + "\n", encoding="utf-8")
PY

failures=0
for ((rep = 1; rep <= reps; rep++)); do
	for entry in "${scene_list[@]}"; do
		scene=${entry%%:*}
		start=${entry##*:}
		for side in A B; do
			name=${scene}_q${quality}_r${rep}_${side}
			csv_path=$out/${name}.csv
			log_path=$out/${name}.log
			tel_path=$out/${name}.telemetry.jsonl
			tel_stop=$out/.${name}.stop
			rm -f -- "$tel_stop" "$log_path" "${log_path}.gz"

			if [ "$side" = A ]; then
				map=$a_map
				cvars=$a_cvars
				side_extra=("${a_extra[@]+"${a_extra[@]}"}")
			else
				map=$b_map
				cvars=$b_cvars
				side_extra=("${b_extra[@]+"${b_extra[@]}"}")
			fi

			echo "=== bench_ab: $name (map=$map start=$start q=$quality) ==="
			t_start=$(date +%s.%N)
			python3 "$here/bench_telemetry.py" record \
				--out "$tel_path" --interval "$sample_interval" --stop-file "$tel_stop" \
				--max-seconds "$((${OC_TIMEOUT:-420} + 60))" &
			tel_pid=$!

			set +e
			OC_MAP="$map" \
				OC_CVARS="$cvars" \
				OC_TIMEOUT="${OC_TIMEOUT:-420}" \
				OC_OUT="$tmp_frames" \
				OC_RIDE_CSV="$csv_path" \
				OC_RIDE_LOG="$log_path" \
				bash "$ride_script" 250 999 "$start" \
				"${side_extra[@]+"${side_extra[@]}"}" "${route[@]+"${route[@]}"}" \
				-RideQuality="$quality" -RideTimeOfDay=2 -RideWeather=1 -RideView=1 \
				-Benchmark -FPS="$fps" -csvCaptureFrames="$frames" -ExitAfterCsvProfiling \
				-csvGpuStats '-ExecCmds=t.MaxFPS 0,r.VSync 0' | tee "$out/${name}.ride.log"
			rc=${PIPESTATUS[0]}
			set -e

			: >"$tel_stop"
			wait "$tel_pid" 2>/dev/null || true
			tel_pid=
			rm -f -- "$tel_stop" "$tmp_frames"/*.png 2>/dev/null || true
			tel_stop=
			rm -rf -- "$tmp_frames"
			t_end=$(date +%s.%N)

			saved_log=$(
				python3 - "$log_path" "$log_gzip_bytes" <<'PY'
import gzip, shutil, sys
from pathlib import Path
p = Path(sys.argv[1])
threshold = int(sys.argv[2])
if not p.is_file():
    sys.exit(0)
if threshold >= 0 and p.stat().st_size >= threshold:
    gz = Path(str(p) + ".gz")
    with p.open("rb") as src, gzip.open(gz, "wb", compresslevel=6) as dst:
        shutil.copyfileobj(src, dst)
    p.unlink()
    print(gz)
else:
    print(p)
PY
			)

			tel_line=$(python3 "$here/bench_telemetry.py" summarize --steady --line "$tel_path" 2>/dev/null || echo "telemetry: unavailable")
			echo "  exit=$rc $tel_line"
			if [ "$rc" -ne 0 ] || [ ! -f "$csv_path" ]; then
				failures=$((failures + 1))
			fi

			# What ride_test.sh says it used, local.env's included.
			used=$(sed -n 's/^ride_test: \(size .*\)$/\1/p' "$out/${name}.ride.log" | head -1)
			python3 - "$manifest" "$scene" "$rep" "$side" "$name" "$csv_path" "$saved_log" "$tel_path" "$rc" "$t_start" "$t_end" "$map" "$cvars" "$used" "${side_extra[*]-}" <<'PY'
import json, sys
from pathlib import Path
mpath, scene, rep, side, name, csv_p, log_p, tel_p, rc, ts, te, mp, cv, used, extra = sys.argv[1:]
p = Path(mpath)
data = json.loads(p.read_text(encoding="utf-8"))
data["runs"].append({
    "scene": scene,
    "rep": int(rep),
    "side": side,
    "name": name,
    "csv": csv_p,
    "log": log_p or None,
    "telemetry": tel_p,
    "exit_code": int(rc),
    "start_ts": float(ts),
    "end_ts": float(te),
    "map": mp,
    "cvars": cv,
    "used": used,
    "game_args": extra,
})
p.write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
PY
		done
	done
done

echo "=== bench_ab: comparing pairs ==="
python3 - "$manifest" <<'PY' | tee "$out/report.txt"
import json, sys
from pathlib import Path
runs = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))["runs"]
print("Settings used (every run also: -ExecCmds t.MaxFPS 0,r.VSync 0):")
seen = []
for run in runs:
    used = run["used"] or "unknown (the ride script printed no settings)"
    line = f"  {run['side']}: {used}"
    if run["game_args"]:
        line += f", game args {run['game_args']}"
    if line not in seen:
        seen.append(line)
print("\n".join(sorted(seen)) + "\n")
PY
python3 "$here/bench_compare.py" --manifest "$manifest" --skip "$skip" --limit "$limit" | tee -a "$out/report.txt"
python3 "$here/bench_compare.py" --manifest "$manifest" --skip "$skip" --limit "$limit" --json >"$out/report.json"

[ "$failures" -eq 0 ] || {
	echo "bench_ab: $failures run(s) failed; see $manifest" >&2
	exit 1
}
