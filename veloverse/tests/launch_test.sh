#!/usr/bin/env bash
# The launch scripts (ue_env.sh, ride_test.sh, capture_spots.sh, play.sh) against a stub editor: flags, the cache checks,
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

mkdir -p "$tmp/engine/Engine/Binaries/Linux" "$tmp/workspace/ue/Veloverse" "$tmp/home/.config/Epic" "$tmp/home/.config/Veloverse/Rides"
export HOME=$tmp/home OC_SCRATCH_ROOT=$tmp/scratch OC_SCRATCH_TICKET=launch
printf '{"fps": true, "imperial": true, "xp": 777}\n' >"$HOME/.config/Veloverse/profile.json"
printf '{"route": "User Ride"}\n' >"$HOME/.config/Veloverse/Rides/mine.json"
ue=$tmp/workspace/ue
# A library built from the project's source, so no launch rebuilds (library_stamp_test.sh).
mkdir -p "$ue/Veloverse/Source" "$ue/Veloverse/Binaries/Linux"
: >"$ue/Veloverse/Veloverse.uproject"
: >"$ue/Veloverse/Binaries/Linux/libUnrealEditor-Veloverse.so"
python3 "$scripts/library_stamp.py" record "$ue/Veloverse" \
	"$(python3 "$scripts/library_stamp.py" source "$ue/Veloverse")"
# The stub records how it was started, and writes a CSV profile where a game would.
cat >"$tmp/engine/Engine/Binaries/Linux/UnrealEditor" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$@" >"$STUB/args"
ulimit -c >"$STUB/core"
printf '%s\n' "${UE_LocalDataCachePath:-}" >"$STUB/ddc"
printf '%s\n' "$HOME" >"$STUB/seen_home"
printf '%s\n' "${XDG_CONFIG_HOME:-}" >"$STUB/xdg"
rm -f "$STUB/profile.json" "$STUB/rides"
cfg=${XDG_CONFIG_HOME:-$HOME/.config}
[ ! -f "$cfg/Veloverse/profile.json" ] || cp "$cfg/Veloverse/profile.json" "$STUB/profile.json"
[ ! -f "$cfg/Veloverse/CustomRoutes.json" ] || cp "$cfg/Veloverse/CustomRoutes.json" "$STUB/routes.json"
[ ! -d "$cfg/Veloverse/Rides" ] || ls "$cfg/Veloverse/Rides" >"$STUB/rides"
csv=$HOME/.config/Epic/Saved/Profiling/CSV/run.csv
if [[ " $* " == *" -csvCaptureFrames="* && -z ${STUB_NO_CSV:-} ]]; then
	mkdir -p "${csv%/*}"
	echo "frame,ms" >"$csv"
	[ -n "${STUB_HANG:-}" ] || echo "LogCsvProfiler: Display: Capture Ended. Writing CSV to file : $csv"
fi
for arg; do
	[[ $arg == -RideClip=* ]] || continue
	for ((i = 0; i < ${STUB_CLIP:-0}; i++)); do
		f="${arg#-RideClip=}/f_0000$i.png"
		if [ -n "${STUB_TRUNCATED_PNG:-}" ]; then
			printf '\211PNG\r\n\032\npartial' >"$f"
		elif [ -n "${STUB_VALID_PNG:-}" ]; then
			printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"$f"
		else
			echo frame >"$f"
		fi
	done
done
n=1
if [ -n "${STUB_COUNT:-}" ]; then
	n=$(cat "$STUB_COUNT" 2>/dev/null || echo 0)
	n=$((n + 1))
	echo "$n" >"$STUB_COUNT"
fi
if [ -n "${STUB_FIRST_FAIL_NO_FRAMES:-}" ]; then
	if [ "$n" -eq 1 ]; then
		printf '%b\n' "${STUB_ASSERT_LOG:-Assertion failed: SyncPoint [File:./Runtime/VulkanRHI/Private/VulkanQuery.cpp] [Line: 1]}"
		exit 139
	fi
	for arg; do
		if [[ $arg == -RideClip=* ]]; then
			mkdir -p "${arg#-RideClip=}"
			for ((i = 0; i < ${STUB_VALID_SHOTS:-1}; i++)); do
				printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"${arg#-RideClip=}/f_0000$i.png"
			done
		elif [[ $arg == -RideShotDir=* && -n ${STUB_RIDE_SHOTS:-} ]]; then
			mkdir -p "${arg#-RideShotDir=}"
			for ((i = 0; i < STUB_RIDE_SHOTS; i++)); do
				printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"${arg#-RideShotDir=}/$(printf 'ride_%02d.png' "$i")"
			done
		fi
	done
	exit 0
fi
if [ -n "${STUB_RIDE_SHOTS:-}" ]; then
	for arg; do
		[[ $arg == -RideShotDir=* ]] || continue
		for ((i = 0; i < STUB_RIDE_SHOTS; i++)); do
			f="${arg#-RideShotDir=}/$(printf 'ride_%02d.png' "$i")"
			if [ -n "${STUB_TRUNCATED_PNG:-}" ]; then
				printf '\211PNG\r\n\032\npartial' >"$f"
			else
				printf '\211PNG\r\n\032\n\000\000\000\000IEND\256B`\202' >"$f"
			fi
		done
	done
fi
[ -z "${STUB_KIND_FILE:-}" ] || echo editor >"$STUB_KIND_FILE"
[ -z "${STUB_ASSERT_LOG:-}" ] || printf '%b\n' "$STUB_ASSERT_LOG"
[ -z "${STUB_HANG:-}" ] || exec sleep 30
exit "${STUB_STATUS:-0}"
STUB
chmod +x "$tmp/engine/Engine/Binaries/Linux/UnrealEditor"
cat >"$tmp/engine/Engine/Binaries/Linux/UnrealEditor-Cmd" <<'CMDSTUB'
#!/usr/bin/env bash
[ -z "${STUB_KIND_FILE:-}" ] || echo cmd >"$STUB_KIND_FILE"
printf '%s\n' "$@" >"$STUB/cmd_args"
echo "LogExit: Exiting."
exit 0
CMDSTUB
chmod +x "$tmp/engine/Engine/Binaries/Linux/UnrealEditor-Cmd"
export STUB=$tmp

# Without the vv prefix: at once, with the command to use.
run 2 env OC_UE_DIR="$ue" bash "$scripts/ride_test.sh" 220 10
says "nix run --offline .#vv -- bash scripts/ride_test.sh '220' '10'"
for script in coast_ride play editor package package_snapshot build_editor grass_qa ue_run unlock_stills goal_stills; do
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
# Even with writable Epic config, ride_test.sh isolates the profile and never exposes user settings/rides.
[ "$(cat "$tmp/seen_home")" != "$HOME" ] || fail "ride_test ran with the user's HOME"
[ "$(cat "$tmp/xdg")" = "$(cat "$tmp/seen_home")/.config" ] || fail "ride_test XDG_CONFIG_HOME did not match private HOME"
grep -q '"fps": false' "$tmp/profile.json" || fail "clean profile did not set fps false"
grep -q '"imperial": false' "$tmp/profile.json" || fail "clean profile did not set imperial false"
[ ! -e "$tmp/rides" ] || fail "user rides leaked into ride_test"
grep -q '"fps": true' "$HOME/.config/Veloverse/profile.json" || fail "user profile was changed"
[ -f "$HOME/.config/Veloverse/Rides/mine.json" ] || fail "user ride was removed"
# OC_PROFILE overrides the clean profile (and relative paths resolve before cd).
printf '{"xp": 55, "set_up": true, "fps": false}\n' >"$tmp/custom_profile.json"
run 0 env OC_PROFILE="$tmp/custom_profile.json" bash "$scripts/ride_test.sh" 220 10
cmp -s "$tmp/custom_profile.json" "$tmp/profile.json" || fail "OC_PROFILE was not copied"
printf '{"routes":[{"title":"Bay","stops":["FROST_VAL","FROST_BAY"]}]}\n' >"$tmp/bay.json"
run 0 env OC_CUSTOM_ROUTES="$tmp/bay.json" bash "$scripts/ride_test.sh" 220 10 0 -RideRoute=Bay
cmp -s "$tmp/bay.json" "$tmp/routes.json" || fail "OC_CUSTOM_ROUTES was not copied"
# ue_env.sh --isolate / --profile isolate direct commands and clean up afterwards.
# shellcheck disable=SC2016 # expanded by the inner bash
run 0 bash "$scripts/ue_env.sh" --isolate -- bash -c 'grep -q "\"fps\": false" "$XDG_CONFIG_HOME/Veloverse/profile.json" && [ "$HOME" != "$1" ] && [ ! -d "$XDG_CONFIG_HOME/Veloverse/Rides" ]' _ "$HOME"
# shellcheck disable=SC2016 # expanded by the inner bash
run 0 bash "$scripts/ue_env.sh" --profile "$tmp/custom_profile.json" -- bash -c 'cmp -s "$1" "$XDG_CONFIG_HOME/Veloverse/profile.json"' _ "$tmp/custom_profile.json"
# shellcheck disable=SC2016 # expanded by the inner bash
run 0 bash -c 'set -u; . "$1/ue_env.sh"; ue_private_home "$1" --isolate; [ -n "$ue_home" ]; [ -f "$ue_home/.config/Veloverse/profile.json" ]; ue_home_release; [ -z "$ue_home" ]' caller "$scripts"
[ -z "$(find "$HOME/.cache/veloverse/unreal" -maxdepth 1 -name 'home-*' 2>/dev/null)" ] || fail "isolated home left behind"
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

# The level and console variables: the shipped level, and the caller's over local.env's.
says_used() { says "ride_test: size 1920x1080, level $1, cvars $2"; }
given_map() { grep -qx -- "$1" "$tmp/args" || fail "not on $1"; }
run 0 bash "$scripts/ride_test.sh" 220 10
says_used /Game/World/L_World none
given_map /Game/World/L_World
run 0 env OC_MAP=/Game/Other "OC_CVARS=a=1;b=2" bash "$scripts/ride_test.sh" 220 10
says_used /Game/Other "a=1;b=2"
given_map /Game/Other
grep -qx -- -dpcvars=a=1,b=2 "$tmp/args" || fail "cvars not given"
cat >"$ue/local.env" <<'ENV'
OC_CVARS=local=1
OC_MAP=/Game/Local
ENV
run 0 bash "$scripts/ride_test.sh" 220 10
says_used /Game/Local local=1
run 0 env OC_MAP=/Game/Other OC_CVARS=mine=1 bash "$scripts/ride_test.sh" 220 10
says_used /Game/Other mine=1
rm "$ue/local.env"

# Effective resolution, render scale and grass density printed at start (friction 337).
run 0 bash "$scripts/ride_test.sh" 220 10
says "ride_test: effective res 1920x1080, render scale 100%, grass density 0.38"
run 0 env OC_RES=1280x720 OC_CVARS="r.ScreenPercentage=66.6;grass.DensityScale=0.5" \
	bash "$scripts/ride_test.sh" 220 10 0 -RideQuality=1 -RideCVars=grass.DensityScale=0.25 -ExecCmds="r.TSR.History.ScreenPercentage 200,r.ScreenPercentage 80"
says "ride_test: effective res 1280x720, render scale 80%, grass density 0.25"
run 0 bash "$scripts/ride_test.sh" 220 10 0 -RideQuality=0 -resx=1600 -resy=900
says "ride_test: effective res 1600x900, render scale 50%, grass density 0.24"
cat >"$tmp/tour_profile.json" <<'JSON'
{"graphics_quality": 1, "upscaling": 2}
JSON
run 0 env OC_TOUR=1 OC_PROFILE="$tmp/tour_profile.json" bash "$scripts/ride_test.sh" 220 10
says "ride_test: effective res 1920x1080, render scale 67%, grass density 0.32"

# play.sh rides the shipped level too. It detaches, so wait for the stub.
played() { # MAP [VAR=VALUE...]
	local want=$1
	shift
	rm -f "$tmp/args"
	run 0 env "$@" bash "$scripts/play.sh"
	for _ in $(seq 100); do
		grep -qx -- "$want" "$tmp/args" 2>/dev/null && return 0
		sleep 0.1
	done
	fail "play.sh did not start on $want"
}
played /Game/World/L_World
played /Game/Other OC_MAP=/Game/Other

# A dry run starts and writes nothing, prints the command and fails on what the run would refuse.
rm -f "$tmp/args" "$ue/ride_test.log"
mkdir -p "$out" && echo kept >"$out/last_run"
dry() { # STATUS [VAR=VALUE...] -- ARGS...
	local want=$1 env=(OC_DRY_RUN=1)
	shift
	while [ "$1" != -- ]; do
		env+=("$1")
		shift
	done
	shift
	run "$want" env "${env[@]}" bash "$scripts/ride_test.sh" "$@"
	[ ! -e "$tmp/args" ] || fail "a dry run started the editor"
	[ ! -e "$ue/ride_test.log" ] || fail "a dry run wrote the log"
	[ -e "$out/last_run" ] || fail "a dry run removed the last run's results"
}
dry 0 -- 250 5 100 -RideWeather=3
says "would run: timeout 900 $tmp/engine/Engine/Binaries/Linux/UnrealEditor"
says "/Game/World/L_World -game"
says "-RideStart=100 -RideShotDir=$out -RideWeather=3 >$ue/ride_test.log"
dry 2 -- 220 10 0 -RideStand=2,8
says "does nothing without -RideSway"
dry 1 UE_LocalDataCachePath="$tmp/asked" -- 220 10
says "$tmp/asked is missing"
: >"$tmp/file"
dry 1 OC_OUT="$tmp/file/frames" -- 220 10
says "cannot make the output folder"
dry 1 OC_RIDE_CSV="$tmp/no/such.csv" -- 220 999 0 -csvCaptureFrames=10
says "OC_RIDE_CSV's folder $tmp/no is not a writable folder"
dry 0 OC_RIDE_CSV="$out/in_out.csv" -- 220 999 0 -csvCaptureFrames=10
dry 1 OC_RIDE_CSV="$tmp/named.csv" -- 220 999
says "nothing asks for a capture"
dry 1 OC_RIDE_LOG="$tmp/no/such.log" -- 220 10
says "OC_RIDE_LOG's folder $tmp/no is not a writable folder"
dry 0 OC_RIDE_LOG="$out/in_out.log" -- 220 10
dry 0 OC_RIDE_LOG="$tmp/saved_ride.log" -- 220 10
[ ! -e "$tmp/saved_ride.log" ] || fail "a dry run created OC_RIDE_LOG"
dry 1 OC_TIMEOUT=soon -- 220 10
says "is not a time"
dry 1 OC_PROFILE="$tmp/no-such-profile.json" -- 220 10
says "OC_PROFILE $tmp/no-such-profile.json is not a readable file"
dry 1 OC_CUSTOM_ROUTES="$tmp/missing.json" -- 220 10
says "OC_CUSTOM_ROUTES $tmp/missing.json is not a readable file"

# A trainer the game doesn't list is flagged: it would ride the simulator.
dry 2 -- 220 10 0 -RideTrainer=phony
says "it would ride the simulator"
dry 0 -- 220 10 0 -RideTrainer=BLE
dry 0 -- 220 10 0 -RideTrainer=sim
run 0 bash "$scripts/ride_test.sh" 220 10 0 -RideTrainer=phony
says "it would ride the simulator"
rm -f "$tmp/args" "$ue/ride_test.log"

# A CSV capture the last shot would cut short is warned about.
mkdir -p "$out" && echo kept >"$out/last_run"
short="ends the run before"
quiet() { ! grep -q -F -- "$short" "$tmp/output" || fail "warned: $1"; }
dry 0 -- 220 10,20 0 -csvCaptureFrames=600 -Benchmark -FPS=24
says "$short 600 CSV frames at 24 fps (25 s)"
dry 0 -- 220 10,999 0 -csvCaptureFrames=600 -Benchmark -FPS=24
quiet "despite a late shot"
dry 0 OC_CVARS=t.MaxFPS=5 -- 220 60 0 -csvCaptureFrames=600
says "at 5 fps"
dry 0 OC_CVARS=t.MaxFPS=5 -- 220 60 0 -csvCaptureFrames=600 "-ExecCmds=t.MaxFPS 0,r.VSync 0"
quiet "though -ExecCmds lifts the cap"

# The capture script: a HUD-off clip at each place, one still each; a dry run of each.
spots=$tmp/spots
rm -f "$tmp/args"
run 0 env OC_DRY_RUN=1 OC_OUT="$spots" bash "$scripts/capture_spots.sh" a:100 b:200 -- -RideView=2
says "-RideStart=100 -RideShotDir=$spots/a -RideClip=$spots/a"
says "-RideClipStart=8 -RideClipFrames=1 -RideClipHud=0 -RideView=2"
says "-RideStart=200 -RideShotDir=$spots/b"
[ ! -e "$spots" ] && [ ! -e "$tmp/args" ] || fail "a dry capture made something"
run 1 env OC_DRY_RUN=1 OC_OUT="$tmp/file/spots" bash "$scripts/capture_spots.sh" a:100
run 2 bash "$scripts/capture_spots.sh" a:100 a:200
says "two places named a"
run 2 bash "$scripts/capture_spots.sh" ../a:100
run 0 env OC_OUT="$spots" STUB_CLIP=1 STUB_VALID_PNG=1 bash "$scripts/capture_spots.sh" a:100 b:200
[ -s "$spots/a.png" ] && [ -s "$spots/b.png" ] && [ -e "$spots/a.log" ] && [ ! -e "$spots/a" ] ||
	fail "not one still and log a place"
grep -q '"fps": false' "$tmp/profile.json" || fail "capture_spots leaked user profile"
[ ! -e "$tmp/rides" ] || fail "capture_spots leaked user rides"
run 0 env OC_OUT="$spots" OC_FRAMES=2 STUB_CLIP=2 STUB_VALID_PNG=1 bash "$scripts/capture_spots.sh" c:1
[ -s "$spots/c/f_00001.png" ] || fail "no frames"
run 1 env OC_OUT="$spots" bash "$scripts/capture_spots.sh" d:1 e:2
says "capture_spots: failed: d e"

# VulkanQuery SyncPoint assert (exit 139): passes when every asked-for frame is complete, retries
# once when frames are missing or truncated, and never retries other crashes.
count=$tmp/run_count
rm -f "$count"
run 0 env STUB_COUNT="$count" STUB_RIDE_SHOTS=2 STUB_STATUS=139 \
	STUB_ASSERT_LOG="LogVulkanRHI: Error: Assertion failed: SyncPoint [File:./Runtime/VulkanRHI/Private/VulkanQuery.cpp] [Line: 123]" \
	bash "$scripts/ride_test.sh" 220 10,20 0
[ "$(cat "$count")" = 1 ] || fail "assert with complete frames retried ($(cat "$count"))"
says "VulkanQuery SyncPoint assert (exit 139) after all 2 asked-for frame(s) were written and complete"
grep -q "VulkanQuery SyncPoint assert (exit 139) after all 2 asked-for frame(s)" "$ue/ride_test.log" ||
	fail "ride_test.log did not explain assert pass"

# Same through capture_spots.sh, with the assert split across two log lines.
rm -f "$count"
run 0 env OC_OUT="$spots" STUB_COUNT="$count" STUB_CLIP=1 STUB_VALID_PNG=1 STUB_STATUS=139 \
	STUB_ASSERT_LOG="LogOutputDevice: Error: Assertion failed: SyncPoint != nullptr\n[File:./Runtime/VulkanRHI/Private/VulkanQuery.cpp] [Line: 456]" \
	bash "$scripts/capture_spots.sh" ok_assert:100
[ "$(cat "$count")" = 1 ] || fail "capture_spots assert with frame retried ($(cat "$count"))"
[ -s "$spots/ok_assert.png" ] || fail "capture_spots assert lost frame"
grep -q "VulkanQuery SyncPoint assert (exit 139) after all 1 asked-for frame(s)" "$spots/ok_assert.log" ||
	fail "capture_spots log did not explain assert pass"

# Assert without frames: retries once and succeeds on attempt 2.
rm -f "$count"
run 0 env STUB_COUNT="$count" STUB_FIRST_FAIL_NO_FRAMES=1 STUB_RIDE_SHOTS=2 \
	bash "$scripts/ride_test.sh" 220 10,20 0
[ "$(cat "$count")" = 2 ] || fail "assert without frames ran $(cat "$count") times, wanted 2"
says "retrying once"
grep -q "attempt 1 died with VulkanQuery SyncPoint assert (exit 139)" "$ue/ride_test.log" ||
	fail "ride_test.log did not explain retry"

# Same through capture_spots.sh (one retry, not double-retried).
rm -f "$count"
run 0 env OC_OUT="$spots" STUB_COUNT="$count" STUB_FIRST_FAIL_NO_FRAMES=1 STUB_VALID_SHOTS=1 \
	bash "$scripts/capture_spots.sh" retry_ok:100
[ "$(cat "$count")" = 2 ] || fail "capture_spots assert without frames ran $(cat "$count") times, wanted 2"
[ -s "$spots/retry_ok.png" ] || fail "capture_spots retry lost frame"
grep -q "attempt 1 died with VulkanQuery SyncPoint assert (exit 139)" "$spots/retry_ok.log" ||
	fail "capture_spots retry log did not explain retry"

# Assert with truncated PNG (no IEND) on both attempts: retries once and then fails.
rm -f "$count"
run 139 env STUB_COUNT="$count" STUB_RIDE_SHOTS=1 STUB_TRUNCATED_PNG=1 STUB_STATUS=139 \
	STUB_ASSERT_LOG="Assertion failed: SyncPoint [File:./Runtime/VulkanRHI/Private/VulkanQuery.cpp]" \
	bash "$scripts/ride_test.sh" 220 10 0
[ "$(cat "$count")" = 2 ] || fail "truncated assert ran $(cat "$count") times, wanted 2"
says "retrying once"
says "retry also died with VulkanQuery SyncPoint assert (exit 139)"
grep -q "retry also died with VulkanQuery SyncPoint assert (exit 139)" "$ue/ride_test.log" ||
	fail "ride_test.log did not explain final failure"

# Other crashes: fail immediately with no retry.
rm -f "$count"
run 139 env STUB_COUNT="$count" STUB_STATUS=139 \
	STUB_ASSERT_LOG="Signal 11 caught in unrelated renderer code" \
	bash "$scripts/ride_test.sh" 220 10 0
[ "$(cat "$count")" = 1 ] || fail "unrelated exit 139 retried ($(cat "$count"))"
says "the game exited 139"

rm -f "$count"
run 134 env STUB_COUNT="$count" STUB_STATUS=134 \
	STUB_ASSERT_LOG="Assertion failed: VulkanBindlessDescriptorManager.cpp:1269" \
	bash "$scripts/ride_test.sh" 220 10 0
[ "$(cat "$count")" = 1 ] || fail "unrelated assert retried ($(cat "$count"))"
says "the game exited 134"

# OC_RIDE_LOG copies this run's full ride_test.log on success, failure, timeout, and EXIT-trap-only
# exits, never a stale log when Unreal did not start or redirection failed.
rm -f "$tmp/copied_ok.log" "$tmp/copied_fail.log" "$tmp/copied_timeout.log" \
	"$tmp/copied_trap.log" "$tmp/copied_stale.log" "$tmp/copied_redir_fail.log"
run 0 env OC_RIDE_LOG="$tmp/copied_ok.log" bash "$scripts/ride_test.sh" 220 999 0 -csvCaptureFrames=10
if ! grep -q "Writing CSV to file" "$tmp/copied_ok.log" || ! cmp -s "$ue/ride_test.log" "$tmp/copied_ok.log"; then
	fail "OC_RIDE_LOG did not copy ride_test.log on success"
fi
run 134 env OC_RIDE_LOG="$tmp/copied_fail.log" STUB_STATUS=134 \
	STUB_ASSERT_LOG="Crash line for OC_RIDE_LOG" \
	bash "$scripts/ride_test.sh" 220 10 0
grep -q "Crash line for OC_RIDE_LOG" "$tmp/copied_fail.log" ||
	fail "OC_RIDE_LOG did not copy ride_test.log on failure"
run 124 env OC_TIMEOUT=1 OC_RIDE_LOG="$tmp/copied_timeout.log" STUB_HANG=1 \
	STUB_ASSERT_LOG="Line before timeout for OC_RIDE_LOG" \
	bash "$scripts/ride_test.sh" 220 10 0
grep -q "Line before timeout for OC_RIDE_LOG" "$tmp/copied_timeout.log" ||
	fail "OC_RIDE_LOG did not copy ride_test.log on timeout"
# Unwritable OC_RIDE_CSV destination hits `cp ... || exit 1` before the explicit save_log call,
# exercising the EXIT-trap-only copy path.
mkdir -p "$tmp/readonly_csv_dir"
chmod 555 "$tmp/readonly_csv_dir"
run 1 env OC_RIDE_CSV="$tmp/readonly_csv_dir/out.csv" OC_RIDE_LOG="$tmp/copied_trap.log" \
	STUB_ASSERT_LOG="Line for EXIT trap OC_RIDE_LOG" \
	bash "$scripts/ride_test.sh" 220 999 0 -csvCaptureFrames=10
chmod 755 "$tmp/readonly_csv_dir"
grep -q "Line for EXIT trap OC_RIDE_LOG" "$tmp/copied_trap.log" ||
	fail "OC_RIDE_LOG did not copy ride_test.log via EXIT trap"
run 1 env UE_LocalDataCachePath="$tmp/no-ddc" OC_RIDE_LOG="$tmp/copied_stale.log" \
	bash "$scripts/ride_test.sh" 220 10 0
[ ! -e "$tmp/copied_stale.log" ] || fail "OC_RIDE_LOG copied a stale log when Unreal did not start"
# Read-only pre-existing ride_test.log: redirection fails before ran=1, so stale content is never copied.
printf 'STALE SENTINEL\n' >"$ue/ride_test.log"
chmod 444 "$ue/ride_test.log"
if [ ! -w "$ue/ride_test.log" ]; then
	run 1 env OC_RIDE_LOG="$tmp/copied_redir_fail.log" \
		bash "$scripts/ride_test.sh" 220 10 0
	says "failed to open $ue/ride_test.log for writing"
	[ ! -e "$tmp/copied_redir_fail.log" ] || fail "OC_RIDE_LOG copied stale ride_test.log when redirection failed"
fi
chmod 644 "$ue/ride_test.log"
rm -f "$ue/ride_test.log"

# ue_run.sh refuses scripts that use StaticMeshEditorSubsystem unless OC_EDITOR=1 is set,
# before starting Unreal. Comments and docstrings alone do not trip it.
kind=$tmp/ue_run_kind
cat >"$tmp/reimport_roads.py" <<'PY'
import unreal

editor = unreal.get_editor_subsystem(unreal.StaticMeshEditorSubsystem)
editor.set_nanite_settings(None, None, True)
PY
cat >"$tmp/comment_only.py" <<'PY'
"""Notes that StaticMeshEditorSubsystem needs OC_EDITOR=1."""

# StaticMeshEditorSubsystem is only mentioned here.
print("ok")
PY
rm -f "$kind"
run 2 env STUB_KIND_FILE="$kind" bash "$scripts/ue_run.sh" "$tmp/reimport_roads.py" "$tmp/reimport.log"
says "StaticMeshEditorSubsystem"
says "OC_EDITOR=1"
[ ! -e "$kind" ] || fail "ue_run started Unreal without OC_EDITOR=1"

rm -f "$kind"
run 0 env OC_EDITOR=1 STUB_KIND_FILE="$kind" bash "$scripts/ue_run.sh" "$tmp/reimport_roads.py" "$tmp/reimport.log"
[ "$(cat "$kind")" = editor ] || fail "ue_run with OC_EDITOR=1 ran $(cat "$kind" 2>/dev/null), wanted editor"

rm -f "$kind"
run 0 env STUB_KIND_FILE="$kind" bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/comment.log"
[ "$(cat "$kind")" = cmd ] || fail "ue_run comment-only ran $(cat "$kind" 2>/dev/null), wanted cmd"

# ue_run.sh recognises Vulkan device lost (vkQueueSubmit VkResult=-4) via vulkan_recovery.py:
# never retries by default (content-writing scripts), and retries once when OC_RETRY_DEVICE_LOST=1.
cat >"$tmp/engine/Engine/Binaries/Linux/UnrealEditor-Cmd" <<'CMDSTUB'
#!/usr/bin/env bash
[ -z "${STUB_KIND_FILE:-}" ] || echo cmd >"$STUB_KIND_FILE"
printf '%s\n' "$@" >"$STUB/cmd_args"
n=1
if [ -n "${STUB_COUNT:-}" ]; then
	n=$(cat "$STUB_COUNT" 2>/dev/null || echo 0)
	n=$((n + 1))
	echo "$n" >"$STUB_COUNT"
fi
if [ -n "${STUB_DEVICE_LOST_MODE:-}" ]; then
	case "$STUB_DEVICE_LOST_MODE" in
	once)
		if [ "$n" -eq 1 ]; then
			echo "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4"
			exit 134
		fi
		;;
	always)
		echo "LogVulkanRHI: Error: vkQueueSubmit failed, VkResult=-4"
		exit 134
		;;
	other)
		echo "Signal 11 caught in unrelated renderer code"
		exit 139
		;;
	sdl-clean)
		printf '[test] LogExit: Exiting.\nLogInit: Tearing down SDL.\nSignal 11 caught.\n'
		exit 139
		;;
	sdl-before-exit)
		printf 'Signal 11 caught.\nLogExit: Exiting.\nLogInit: Tearing down SDL.\n'
		exit 139
		;;
	reporter-exit)
		printf 'reason: CrashReportClientApp RequestExit\nLogExit: Exiting.\nLogInit: Tearing down SDL.\nSignal 11 caught.\n'
		exit 139
		;;
	esac
fi
echo "LogExit: Exiting."
exit 0
CMDSTUB
chmod +x "$tmp/engine/Engine/Binaries/Linux/UnrealEditor-Cmd"

rm -f "$count"
run 134 env STUB_COUNT="$count" STUB_DEVICE_LOST_MODE=always \
	bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/dl_default.log"
[ "$(cat "$count")" = 1 ] || fail "ue_run retried without OC_RETRY_DEVICE_LOST ($(cat "$count"))"
says "not retrying"

rm -f "$count"
run 0 env OC_RETRY_DEVICE_LOST=1 STUB_COUNT="$count" STUB_DEVICE_LOST_MODE=once \
	bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/dl_once.log"
[ "$(cat "$count")" = 2 ] || fail "ue_run with OC_RETRY_DEVICE_LOST=1 ran $(cat "$count"), wanted 2"
says "retrying once"
grep -q "attempt 1 died with Vulkan device lost" "$tmp/dl_once.log" ||
	fail "ue_run log did not record attempt 1 summary"
grep -q "=== attempt 2 ===" "$tmp/dl_once.log" ||
	fail "ue_run log did not mark attempt 2"

rm -f "$count"
run 134 env OC_RETRY_DEVICE_LOST=1 STUB_COUNT="$count" STUB_DEVICE_LOST_MODE=always \
	bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/dl_twice.log"
[ "$(cat "$count")" = 2 ] || fail "ue_run retried more than once ($(cat "$count"))"
says "retrying once"
says "not retrying again"

rm -f "$count"
run 139 env OC_RETRY_DEVICE_LOST=1 STUB_COUNT="$count" STUB_DEVICE_LOST_MODE=other \
	bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/dl_other.log"
[ "$(cat "$count")" = 1 ] || fail "ue_run retried an unrelated crash ($(cat "$count"))"

run 0 env STUB_DEVICE_LOST_MODE=sdl-clean \
	bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/sdl.log"
says "Signal 11 during SDL teardown after clean exit"
for mode in sdl-before-exit reporter-exit; do
	run 139 env STUB_DEVICE_LOST_MODE="$mode" \
		bash "$scripts/ue_run.sh" "$tmp/comment_only.py" "$tmp/sdl.log"
done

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
