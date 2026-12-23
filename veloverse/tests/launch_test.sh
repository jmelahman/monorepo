#!/usr/bin/env bash
# The launch scripts (ue_env.sh and ride_test.sh) against a stub editor: flags, the cache checks,
# saved CSV profiles and the missing vv prefix. No Unreal. Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
scripts=$here/../scripts
tmp=$(mktemp -d)
trap 'chmod -R u+w "$tmp"; rm -rf "$tmp"' EXIT
# Nothing of the caller's may reach the scripts under test.
for name in $(env | sed -n 's/^\(OC_[A-Za-z0-9_]*\)=.*/\1/p') UE_ROOT UE_LocalDataCachePath XDG_CACHE_HOME XDG_CONFIG_HOME; do
	unset "$name"
done

fail() {
	echo "FAIL: $*" >&2
	sed 's/^/  | /' "$tmp/output" >&2
	exit 1
}
# run STATUS COMMAND...: runs it, keeping its output, and checks how it exited.
run() {
	local want=$1 got=0
	shift
	"$@" >"$tmp/output" 2>&1 || got=$?
	[ "$got" = "$want" ] || fail "exit $got, wanted $want: $*"
}
says() { grep -q -F -- "$1" "$tmp/output" || fail "did not say: $1"; }

mkdir -p "$tmp/engine/Engine/Binaries/Linux" "$tmp/workspace/ue/Veloverse" "$tmp/home/.config/Epic"
export HOME=$tmp/home OC_SCRATCH_ROOT=$tmp/scratch OC_SCRATCH_TICKET=launch
ue=$tmp/workspace/ue
# The stub records how it was started, and writes a CSV profile where a game would.
cat >"$tmp/engine/Engine/Binaries/Linux/UnrealEditor" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$@" >"$STUB/args"
ulimit -c >"$STUB/core"
printf '%s\n' "${UE_LocalDataCachePath:-}" >"$STUB/ddc"
csv=$HOME/.config/Epic/Saved/Profiling/CSV/run.csv
if [[ " $* " == *" -csvCaptureFrames="* && -z ${STUB_NO_CSV:-} ]]; then
	mkdir -p "${csv%/*}"
	echo "frame,ms" >"$csv"
	[ -n "${STUB_HANG:-}" ] || echo "LogCsvProfiler: Display: Capture Ended. Writing CSV to file : $csv"
fi
[ -z "${STUB_HANG:-}" ] || exec sleep 30
exit "${STUB_STATUS:-0}"
STUB
chmod +x "$tmp/engine/Engine/Binaries/Linux/UnrealEditor"
export STUB=$tmp

# Without the vv prefix: at once, with the command to use.
run 2 env OC_UE_DIR="$ue" bash "$scripts/ride_test.sh" 220 10
says "nix run --offline .#vv -- bash scripts/ride_test.sh '220' '10'"
for script in coast_ride play editor package package_snapshot build_editor grass_qa ue_run unlock_stills; do
	run 2 env OC_UE_DIR="$ue" bash "$scripts/$script.sh" x
	says "nix run --offline .#vv -- bash scripts/$script.sh"
done
run 4 env OC_UE_DIR="$ue" python3 "$scripts/oc.py" restart
says "nix run --offline .#vv -- python3 scripts/oc.py 'restart'"
export UE_ROOT=$tmp/engine
run 2 env OC_UE_DIR="$tmp/nowhere" bash "$scripts/ride_test.sh"
says "it runs inside vv"
export OC_UE_DIR=$ue

# The cache: missing, cold and read-only ones fail before anything is touched.
export OC_DDC_MIN_MB=1
shared=$tmp/workspace/ddc persistent=$HOME/.cache/veloverse/unreal/ddc
out=$tmp/scratch/launch/ride_test
mkdir -p "$out" && echo kept >"$out/last_run"
run 1 bash "$scripts/ride_test.sh"
says "$shared is missing"
says "$persistent is missing"
[ -e "$out/last_run" ] || fail "a failed start removed the last run's results"
[ ! -e "$tmp/args" ] || fail "the editor started without a cache"
mkdir -p "$persistent"
run 1 bash "$scripts/ride_test.sh"
says "$persistent is cold"
head -c 2000000 /dev/zero >"$persistent/data"
chmod a-w "$persistent"
if [ ! -w "$persistent" ]; then # root writes anyway
	run 1 bash "$scripts/ride_test.sh"
	says "$persistent is not writable"
fi
chmod u+w "$persistent"
# An asked-for cache is the only one considered.
run 1 env UE_LocalDataCachePath="$tmp/asked" bash "$scripts/ride_test.sh"
says "$tmp/asked is missing"

# A warm one: the persistent cache, or /workspace/ddc when that is warm; no core dumps.
ulimit -S -c unlimited 2>/dev/null || true
run 0 bash "$scripts/ride_test.sh" 250 5 100 -RideWeather=3
[ "$(cat "$tmp/ddc")" = "$persistent" ] || fail "cache: $(cat "$tmp/ddc")"
[ "$(cat "$tmp/core")" = 0 ] || fail "core dumps are on: $(cat "$tmp/core")"
for arg in -RideWatts=250 -RideShots=5 -RideStart=100 -RideWeather=3; do
	grep -qx -- "$arg" "$tmp/args" || fail "the editor wasn't given $arg"
done
mkdir -p "$shared" && cp "$persistent/data" "$shared/"
run 0 bash "$scripts/ue_env.sh" printenv UE_LocalDataCachePath
says "$shared"
rm -rf "$shared"
# Building a new cache is asked for.
run 0 env OC_DDC_MIN_MB=0 UE_LocalDataCachePath="$tmp/new" bash "$scripts/ue_env.sh" printenv UE_LocalDataCachePath
says "$tmp/new"

# ue_ddc works under the options of any caller that sources it (package_snapshot.sh: set -eu;
# package_job.sh: pipefail).
sourced() { # OPTIONS [VAR=VALUE...]
	local options=$1
	shift
	# shellcheck disable=SC2016 # expanded by the inner bash
	run 0 env -u UE-LocalDataCachePath "$@" bash -c "$options"'; . "$1"; ue_ddc; echo "$UE_LocalDataCachePath"' \
		caller "$scripts/ue_env.sh"
}
sourced "set -eu"
says "$persistent"
# Enough files that find is still writing (240 KB, past the pipe's buffer) when awk has seen
# enough and stops. They are sparse: no disk used.
mkdir "$tmp/many"
(cd "$tmp/many" && seq 30000 | xargs truncate -s 1M)
sourced "set -u -o pipefail" UE_LocalDataCachePath="$tmp/many"
says "$tmp/many"

# CSV profiles reach the scratch folder, from a writable home and from a worker's temporary one.
csv_run() { # STATUS [VAR=VALUE...]
	local want=$1
	shift
	run "$want" env "$@" bash "$scripts/ride_test.sh" 220 5 0 -csvCaptureFrames=10
}
csv_run 0
[ -s "$out/run.csv" ] || fail "no CSV in $out"
csv_run 0 OC_RIDE_CSV="$tmp/named.csv"
[ -s "$tmp/named.csv" ] || fail "no OC_RIDE_CSV"
csv_run 1 STUB_NO_CSV=1
says "no CSV profile was written"
csv_run 3 STUB_STATUS=3
says "the game exited 3"
[ -s "$out/run.csv" ] || fail "a failed game's CSV was lost"

# A flag that does nothing without another is refused before the editor starts.
rm -f "$tmp/args"
mkdir -p "$out" && echo kept >"$out/last_run"
refuses() { # FLAG NEEDED ARGS...
	local flag=$1 need=$2
	shift 2
	run 2 bash "$scripts/ride_test.sh" 220 10 0 "$@"
	says "$flag does nothing without $need"
	[ ! -e "$tmp/args" ] || fail "the editor started despite $flag"
}
refuses -RideMoments -RideSway -RideMoments=drink@12
says "body motion is off in unattended rides"
refuses -RideStand -RideSway -RideStand=2,8
refuses -RideCine -RideClip -RideCine=track,1,1,1,1,50
refuses -RideCine -RideClip --ridecine=track,1,1,1,1,50
refuses -RideMoments -RideSway -RideMoments=drink@12 --RideSway
refuses -RideDrone -RideClip -RideDrone=0,0,0,1,1,1,0,0,0,1,1,1
refuses -RideClipFrames -RideClip -RideClipFrames=72
refuses -RideDroneDelay -RideDrone -RideClip=x -RideDroneDelay=1
refuses -RideExecAt -RideExec -RideExecAt=5
refuses -RideWorkoutSkip -RideWorkout -RideWorkoutSkip=60
refuses -RideTourRide -RideTour -RideTourRide=60
[ -e "$out/last_run" ] || fail "a refused run removed the last run's results"
# With what they need they pass, in any case of letters.
run 0 bash "$scripts/ride_test.sh" 220 10 0 -ridemoments=drink@12 -RIDESWAY -RideCine=track,1,1,1,1 -RideClip=x
run 0 env OC_TOUR=1 bash "$scripts/ride_test.sh" 220 10 0 -RideTourRide=60

# The size: the caller's OC_RES, else local.env's, else the default.
size() { # WxH [VAR=VALUE...]
	local want=$1
	shift
	run 0 env "$@" bash "$scripts/ride_test.sh" 220 10
	says "ride_test: size $want"
	grep -qx -- "-resx=${want%x*}" "$tmp/args" || fail "not ${want%x*} wide"
	grep -qx -- "-resy=${want#*x}" "$tmp/args" || fail "not ${want#*x} high"
}
size 1920x1080
size 800x600 OC_RES=800x600
echo "OC_RES=1280x720" >"$ue/local.env"
size 1280x720
size 800x600 OC_RES=800x600
rm "$ue/local.env"

chmod a-w "$HOME/.config/Epic" "$HOME/.config"
if [ ! -w "$HOME/.config/Epic" ]; then
	rm -rf "$HOME/.config/Epic/Saved" 2>/dev/null || true
	# ue_private_home / ue_home_release work under set -eu and set -u -o pipefail, prune
	# unlocked leftovers, keep locked homes, and leave ddc/ untouched.
	unreal_cache=$HOME/.cache/veloverse/unreal
	mkdir -p "$unreal_cache/home-stale" "$unreal_cache/home-locked"
	: >"$unreal_cache/home-stale/.veloverse-lock"
	: >"$unreal_cache/home-locked/.veloverse-lock"
	exec {held_fd}>>"$unreal_cache/home-locked/.veloverse-lock"
	flock -x -n "$held_fd"
	for opts in "set -eu" "set -u -o pipefail"; do
		# shellcheck disable=SC2016 # expanded by the inner bash
		run 0 bash -c "$opts"'; . "$1/ue_env.sh"; ue_private_home "$1"; [ -n "$ue_home" ]; [ -d "$ue_home/.config/Epic" ]; ue_home_release; [ -z "$ue_home" ]; echo "stderr-after-release" >&2' \
			caller "$scripts"
		says "stderr-after-release"
	done
	# A failed flock inside ue_private_home must leave the caller's stderr intact.
	mkdir -p "$tmp/fakebin"
	cat >"$tmp/fakebin/flock" <<'FLOCK_STUB'
#!/usr/bin/env bash
for arg; do [ "$arg" = "-n" ] && exit 1; done
exit 0
FLOCK_STUB
	chmod +x "$tmp/fakebin/flock"
	# shellcheck disable=SC2016 # expanded by the inner bash
	run 0 env PATH="$tmp/fakebin:$PATH" bash -c 'set -u; . "$1/ue_env.sh"; if ue_private_home "$1"; then exit 99; fi; echo "stderr-after-fail" >&2' \
		caller "$scripts"
	says "stderr-after-fail"
	[ ! -e "$unreal_cache/home-stale" ] || fail "unlocked leftover home was not removed"
	[ -d "$unreal_cache/home-locked" ] || fail "locked home was removed"
	[ -d "$persistent" ] || fail "ddc was touched"
	mkdir -p "$unreal_cache/home-stale2"
	: >"$unreal_cache/home-stale2/.veloverse-lock"
	csv_run 0
	[ -s "$out/run.csv" ] || fail "the temporary home's CSV was lost"
	[ ! -e "$unreal_cache/home-stale2" ] || fail "ride_test did not remove unlocked leftover home"
	[ -d "$unreal_cache/home-locked" ] || fail "ride_test removed locked home"
	[ -d "$persistent" ] || fail "ride_test touched ddc"
	exec {held_fd}>&-
	rm -rf "$unreal_cache/home-locked"
	[ -z "$(find "$unreal_cache" -maxdepth 1 -name 'home-*')" ] || fail "temporary home left behind"
	csv_run 124 STUB_HANG=1 OC_TIMEOUT=2
	says "stopped at its 2 s limit"
	[ -s "$out/run.csv" ] || fail "a timed-out run's CSV was lost"
fi
echo "launch: ok"
