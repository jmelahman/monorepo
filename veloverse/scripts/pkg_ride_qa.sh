#!/usr/bin/env bash
# QA rides in the packaged game (out/package_snap): launches each route from a point every
# OC_STEP km (default 2.5), rides at OC_WATTS (default 300) and takes HUD stills at OC_SHOTS seconds
# (default "6,15"), offscreen at 1920x1080 on a fresh HOME. Keeps the stills as
# shared scratch/<ticket>/pkg_qa/<tag>/<route>_<metres>_<n>.png, each run's log, and runs.txt
# with each shot's km,
# the texture pool and any errors.
#   scripts/pkg_ride_qa.sh TAG
#   OC_ROUTES="grand" OC_STEP=1000 OC_WATTS=1500 OC_SHOTS="10,25,40,55" scripts/pkg_ride_qa.sh TAG
# OC_STEP above the route's length rides it once from the start. OC_TIME sets the light (0 the
# level's own, which is night on most routes; 1 morning, 2 midday, 3 evening). Stop the editor first.
# OC_CVARS="r.SSR.Quality=1" sets console variables for the ride (-RideCVars).
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
tag=${1:?usage: pkg_ride_qa.sh TAG}
PKG=/workspace/ue/out/package_snap/Linux
GAME=$PKG/Veloverse/Binaries/Linux/Veloverse
# A snapshot from before the project's rename (4 Dec 2026) is named VeloverseUE.
[ -x "$GAME" ] || [ ! -x "$PKG/VeloverseUE/Binaries/Linux/VeloverseUE" ] ||
	GAME=$PKG/VeloverseUE/Binaries/Linux/VeloverseUE
OUT=$(python3 "$here/scratch.py" path pkg_qa "$tag")
python3 "$here/scratch.py" prune >/dev/null || true
[ -x "$GAME" ] || {
	echo "no package at $GAME"
	exit 1
}
python3 "$(dirname "$0")/editor_slot.py" --also "$(basename "$GAME")" || exit 1
mkdir -p "$OUT" && chmod a+rwx "$OUT"

# key, title, length in km (as in pkg_bench.sh)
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
want=" ${OC_ROUTES:-harbor greenwood moor vael frostholm grand mainland pass} "
step=${OC_STEP:-2.5}
shots=${OC_SHOTS:-6,15}
last=${shots##*,}

# The container's OOM kills so far: a ride the kernel killed for memory reads "out of memory",
# not as a hang or a crash (5 Dec: nine kills, with the rest of the machine holding 28 GB).
oom_kills() { awk '$1 == "oom_kill" { print $2 }' /sys/fs/cgroup/memory.events 2>/dev/null || echo 0; }
for entry in "${routes[@]}"; do
	IFS='|' read -r key title km <<<"$entry"
	[[ $want == *" $key "* ]] || continue
	while read -r -u 3 metres; do
		name=${key}_$(printf %05d "$metres")
		home=$OUT/home_$name
		shotdir=$OUT/shots_$name
		rm -rf "$home" "$shotdir" && mkdir -p "$home/.config" "$shotdir"
		# shellcheck disable=SC2024 # the log is written as the caller
		env HOME="$home" XDG_CONFIG_HOME="$home/.config" \
			"$GAME" "$(basename "$GAME")" -RenderOffscreen -Unattended -windowed -ForceRes -resx=1920 -resy=1080 \
			-nosplash -RideRoute="$title" -RideStart="$metres" -RideWatts="${OC_WATTS:-300}" \
			-RideQuality="${OC_QUALITY:-2}" -RideShots="$shots" -RideShotDir="$shotdir" \
			${OC_TIME:+-RideTimeOfDay="$OC_TIME"} ${OC_CVARS:+-RideCVars="$OC_CVARS"} -log -stdout \
			>"$OUT/$name.log" 2>&1 </dev/null &
		run=$!
		ooms=$(oom_kills)
		# A watchdog instead of timeout: a run still going at the limit has hung (load hangs and
		# mid-ride freezes, 5 Dec), so every thread's stack goes to NAME.hang.txt before it's killed.
		limit=$(awk -v l="$last" 'BEGIN { printf "%d", l + 120 }')
		waited=0
		while kill -0 "$run" 2>/dev/null && [ "$waited" -lt "$limit" ]; do
			sleep 1
			waited=$((waited + 1))
		done
		if kill -0 "$run" 2>/dev/null; then
			game=$(pgrep -u "$(id -u)" -x "$(basename "$GAME")" | head -1)
			if [ -n "$game" ] && command -v gdb >/dev/null; then
				timeout 120 gdb -p "$game" -batch -nx -ex "set pagination off" -ex "thread apply all bt 30" \
					>"$OUT/$name.hang.txt" 2>&1 || true
			fi
			[ -n "$game" ] && kill -9 "$game" 2>/dev/null
			wait "$run"
			status=124
		else
			wait "$run"
			status=$?
		fi
		n=0
		for f in "$shotdir"/ride_*.png; do
			[ -e "$f" ] || continue
			mv "$f" "$OUT/${name}_$(basename "$f" .png | cut -c6-).png"
			n=$((n + 1))
		done
		rm -rf "$home" "$shotdir"
		{
			echo "$name exit $status, $n stills"
			[ "$(oom_kills)" -gt "$ooms" ] && echo "  out of memory: the kernel killed it (MemAvailable $(awk '/MemAvailable/ { print int($2 / 1024) }' /proc/meminfo) MB now)"
			grep -a -oE "RIDE shot .*" "$OUT/$name.log" | sed -E 's|RIDE shot [^ ]*/|  |'
			grep -a -E "Fatal|Ensure|Error:|Assertion" "$OUT/$name.log" | cut -c1-200 | head -5
		} | tee -a "$OUT/runs.txt"
	done 3< <(awk -v k="$km" -v s="$step" 'BEGIN { for (m = 0; m < k * 1000; m += s * 1000) printf "%d\n", m }')
done
