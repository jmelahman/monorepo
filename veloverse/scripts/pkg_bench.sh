#!/usr/bin/env bash
# Benches the packaged game (out/package_snap): rides each route from points along it at a held
# power, offscreen at 1920x1080 and uncapped, and keeps the CSV profiler's frame, game, render and
# GPU times, the peak RAM and the load time: shared scratch/<ticket>/pkg_bench/<tag>/
# q<preset>_<route>_<metres>.{csv,log}.
# Each run starts on a fresh HOME, so no saved settings or first-launch prompt get in.
#   scripts/pkg_bench.sh TAG                    presets 0 and 2, every route at 25% and 65%
#   OC_PKG=/path/to/Linux overrides /workspace/ue/out/package_snap/Linux.
#   OC_PRESETS="2" OC_ROUTES="greenwood,moor" OC_FRACS="0.5" OC_FRAMES=1500 scripts/pkg_bench.sh TAG
#   OC_CVARS="r.ScreenPercentage=75,r.Nanite.MaxPixelsPerEdge=2" sets console variables over the preset.
#   OC_ARGS="-RideTreeSway=0" adds game arguments (split on spaces).
# Then: python3 scripts/bench_summary.py --table <scratch>/<ticket>/pkg_bench/TAG/*.csv
# Stop the editor first (one Unreal at a time). The local GPU is the Ryzen's 780M: compare runs
# with each other, not with a gaming GPU's numbers.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
tag=${1:?usage: pkg_bench.sh TAG}
PKG=${OC_PKG:-/workspace/ue/out/package_snap/Linux}
GAME=$PKG/Veloverse/Binaries/Linux/Veloverse
# A snapshot from before the project's rename (4 Dec 2026) is named VeloverseUE.
[ -x "$GAME" ] || [ ! -x "$PKG/VeloverseUE/Binaries/Linux/VeloverseUE" ] ||
	GAME=$PKG/VeloverseUE/Binaries/Linux/VeloverseUE
OUT=$(python3 "$here/scratch.py" path pkg_bench "$tag")
python3 "$here/scratch.py" prune >/dev/null || true
read -ra extra <<<"${OC_ARGS:-}"
CSVDIR=${GAME%/Binaries/*}/Saved/Profiling/CSV
[ -x "$GAME" ] || {
	echo "no package at $GAME"
	exit 1
}
python3 "$(dirname "$0")/editor_slot.py" --also "$(basename "$GAME")" || exit 1
mkdir -p "$OUT" && chmod a+rwx "$OUT"

# key, title, length in km (the routes' info.json; the game logs the exact length)
routes=(
	"harbor|Harbor & Viaduct Loop|8.9"
	"greenwood|Greenwood Forest Loop|25.4"
	"moor|Moor & Sea Cliffs|19.5"
	"vael|Vael Alpine Loop|18.9"
	"frostholm|Frostholm Snow Loop|16.1"
	"grand|The Grand Tour|74.0"
	"mainland|Mainland Classic|51.5"
	"pass|Vael & Frostholm Pass|40.4"
)
want_raw=${OC_ROUTES:-harbor greenwood moor vael frostholm grand mainland pass}
want=" ${want_raw//,/ } "
presets_raw=${OC_PRESETS:-0 2}
fracs_raw=${OC_FRACS:-0.25 0.65}

for preset in ${presets_raw//,/ }; do
	for entry in "${routes[@]}"; do
		IFS='|' read -r key title km <<<"$entry"
		[[ $want == *" $key "* ]] || continue
		for frac in ${fracs_raw//,/ }; do
			metres=$(awk -v k="$km" -v f="$frac" 'BEGIN { printf "%d", k * f * 1000 }')
			name=q${preset}_${key}_$metres
			home=$OUT/home_$name
			tel_path=$OUT/$name.telemetry.jsonl
			tel_stop=$OUT/.$name.stop
			rm -rf "$home" "$tel_stop" && mkdir -p "$home/.config"
			start=$(date +%s.%N)
			python3 "$here/bench_telemetry.py" record --out "$tel_path" --interval 1.0 --stop-file "$tel_stop" \
				--max-seconds "$((${OC_TIMEOUT:-600} + 60))" &
			tel_pid=$!
			# shellcheck disable=SC2024 # the log is written as the caller
			timeout "${OC_TIMEOUT:-600}" env HOME="$home" XDG_CONFIG_HOME="$home/.config" \
				"$GAME" "$(basename "$GAME")" -RenderOffscreen -Unattended -windowed -ForceRes -resx=1920 -resy=1080 \
				-nosplash -RideRoute="$title" -RideStart="$metres" -RideWatts=250 -RideQuality="$preset" \
				-csvCaptureFrames="${OC_FRAMES:-1800}" -ExitAfterCsvProfiling -csvGpuStats \
				-ExecCmds="t.MaxFPS 0, r.VSync 0" ${OC_CVARS:+-RideCVars="$OC_CVARS"} "${extra[@]}" -log -stdout \
				>"$OUT/$name.log" 2>&1 </dev/null &
			pid=$!
			# Peak resident memory of the game, sampled twice a second.
			peak=0
			while kill -0 "$pid" 2>/dev/null; do
				rss=$(ps -C "$(basename "$GAME")" -o rss= 2>/dev/null | sort -n | tail -1)
				[ -n "$rss" ] && [ "$rss" -gt "$peak" ] && peak=$rss
				sleep 0.5
			done
			wait "$pid"
			status=$?
			: >"$tel_stop"
			wait "$tel_pid" 2>/dev/null || true
			rm -f -- "$tel_stop"
			tel_line=$(python3 "$here/bench_telemetry.py" summarize --steady --line "$tel_path" 2>/dev/null || echo "telemetry: unavailable")
			secs=$(awk -v s="$start" -v e="$(date +%s.%N)" 'BEGIN { printf "%.0f", e - s }')
			# A packaged game writes its CSVs into the package's own Saved folder (or $home on read-only).
			csv=$(find "$CSVDIR" "$home" -name '*.csv' -newermt "@${start%.*}" -printf '%T@ %p\n' 2>/dev/null | sort -n | tail -1 | cut -d' ' -f2-)
			# Load: the log's first line to the route being set up, by the log's own clock.
			load=$(grep -a -oE "^\[[0-9.]+-[0-9.]+:[0-9]+\]" "$OUT/$name.log" | head -1)
			ready=$(grep -a -m1 "RIDE route" "$OUT/$name.log" | grep -oE "^\[[0-9.]+-[0-9.]+:[0-9]+\]")
			load=$(python3 -I -c '
import sys, datetime as d
f = lambda s: d.datetime.strptime(s.strip("[]"), "%Y.%m.%d-%H.%M.%S:%f")
print(f"load {(f(sys.argv[2]) - f(sys.argv[1])).total_seconds():.1f} s")' "$load" "$ready" 2>/dev/null)
			got=$(grep -a -m1 -oE "RIDE route .* of [0-9]+" "$OUT/$name.log" | cut -c12-)
			echo "$name exit $status after ${secs}s, peak RAM $((peak / 1024)) MB${load:+, $load}; route: ${got:-?}; $tel_line" |
				tee -a "$OUT/runs.txt"
			if [ -n "$csv" ]; then
				cp "$csv" "$OUT/$name.csv"
			else
				echo "  no CSV" | tee -a "$OUT/runs.txt"
				grep -a -E "Fatal|Ensure|Error:" "$OUT/$name.log" | head -5
			fi
			rm -rf "$home"
		done
	done
done
