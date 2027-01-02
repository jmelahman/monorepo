#!/usr/bin/env bash
# Rides the shipped level unattended and offscreen at a held power, taking screenshots with the HUD, and
# reports how far and fast it got. Usage: scripts/ride_test.sh [WATTS] [SHOTS] [START_METRES] [ARGS...]
# Captures first-person by default; pass -RideView=2 for chase view.
# e.g. scripts/ride_test.sh 220 10,40,80 0 -RideTrainer=sim. Extra arguments go to the game. Shots land in OC_OUT (default shared scratch/<ticket>/ride_test).
# A flag that does nothing without another one (-RideMoments without -RideSway, say) is refused.
# The size is the caller's OC_RES, else local.env's, else 1920x1080; the caller's OC_CVARS and
# OC_MAP win over local.env's too. The run prints all three as it starts.
# OC_DRY_RUN=1 starts no Unreal: it makes the checks, prints the command the real run would use
# and exits non-zero on anything that run would refuse (and on an unknown -RideTrainer=).
# OC_MAP picks the level (default /Game/World/L_World). OC_TOUR=1 instead tours the menus (ARidePlayerController's -RideTour) and screenshots each.
# Runs with an isolated clean profile by default (ue_private_home --isolate); OC_PROFILE=FILE uses FILE as profile.json instead.
# OC_CUSTOM_ROUTES=FILE seeds CustomRoutes.json there for -RideRoute on off-itinerary roads.
# OC_RIDE_LOG=FILE copies this run's full ride_test.log to FILE (even on failure or timeout).
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# Flags that do nothing without another, as FLAG:NEEDED (a trailing = takes a value). The game
# warns about the same pairs (RidePawn.cpp); scripts/test_ride_flags.py keeps the lists alike.
needs=(
	RideMoments=:RideSway
	RideStand=:RideSway
	RideClipStart=:RideClip=
	RideClipFrames=:RideClip=
	RideClipHud=:RideClip=
	RideClipMenu=:RideClip=
	RideCine=:RideClip=
	RideDrone=:RideClip=
	RideDroneDelay=:RideDrone=
	RideExecAt=:RideExec=
	RideWorkoutSkip=:RideWorkout=
	RideTourRide=:RideTour=
	RideTourRoute=:RideTour=
	RideTourSettle=:RideTour=
	RideTourKit:RideTour=
	RideTourGoal:RideTour=
	RideTourDelete:RideTour=
	RideTourReview:RideTour=
	RideTourCredits:RideTour=
	RideTourShared:RideTour=
	RideTourRoutesOnly:RideTour=
	RideTourEveryRoute:RideTour=
	RideTourShareCheck:RideTour=
	RideTourWorkshopOffSteam:RideTour=
	RideTourPause:RideTour=
	RideTourRace:RideTour=
	RideFakeWorkshopDelay=:RideFakeWorkshop=
	RideRaceSeed=:RideRace=
	RideRaceWkg=:RideRace=
)
game_args=("${@:4}")
[ -z "${OC_TOUR:-}" ] || game_args+=(-RideTour=on)
# Whether the game is given this flag, matched as the engine does: in any case, a switch only
# with its one dash, a flag with a value wherever its name starts a word.
given() {
	local arg name=${1,,}
	for arg in "${game_args[@]}"; do
		arg=${arg,,}
		if [[ $name == *= ]]; then
			[[ ! $arg =~ (^|[^a-z0-9])"$name". ]] || return 0
		else
			[[ $arg != "-$name" ]] || return 0
		fi
	done
	return 1
}
refused=
for pair in "${needs[@]}"; do
	flag=${pair%:*} need=${pair#*:}
	if given "$flag" && ! given "$need"; then
		why=
		[ "$need" != RideSway ] || why=" (body motion is off in unattended rides)"
		echo "ride_test: -${flag%=} does nothing without -${need%=}$why" >&2
		refused=1
	fi
done
[ -z "$refused" ] || exit 2
# The value of the first FLAG= among the game's arguments, lower-cased, as the engine reads it.
value() {
	local arg name=${1,,}
	for arg in "${game_args[@]}"; do
		arg=${arg,,}
		if [[ $arg =~ (^|[^a-z0-9])"$name"([^, ]*) ]]; then
			echo "${BASH_REMATCH[2]}"
			return 0
		fi
	done
	return 1
}
# The value of the first -FLAG= argument with its original case (used for filesystem paths).
raw_value() {
	local arg name=${1,,}
	for arg in "${game_args[@]}"; do
		if [[ ${arg,,} == -"$name"* ]]; then
			echo "${arg#*=}"
			return 0
		fi
	done
	return 1
}
# Whether LOG shows the known VulkanQuery SyncPoint assert (same line or within 8 lines).
is_vulkan_syncpoint_assert() {
	python3 "$here/vulkan_recovery.py" is-vulkan-assert "$1"
}
# Populates EXPECTED_FRAMES with every asked-for PNG path (exit 0), or prints why unknown (exit 2).
expected_frame_paths() {
	local clip_dir clip_frames shots_arg
	EXPECTED_FRAMES=()
	if [ -n "${OC_TOUR:-}" ] || given RideTour=; then
		echo "tour mode (expected frame list unknown)"
		return 2
	fi
	if clip_dir=$(raw_value RideClip=) && clip_frames=$(value RideClipFrames=) && [[ $clip_frames =~ ^[1-9][0-9]*$ ]]; then
		local i
		for ((i = 0; i < clip_frames; i++)); do
			EXPECTED_FRAMES+=("$(printf '%s/f_%05d.png' "${clip_dir%/}" "$i")")
		done
	else
		shots_arg=${1:-10,40,80}
		local part count=0 i
		IFS=',' read -r -a parts <<<"$shots_arg"
		for part in "${parts[@]}"; do
			[ -z "$part" ] || count=$((count + 1))
		done
		if [ "$count" -eq 0 ]; then
			echo "no asked-for shots"
			return 2
		fi
		for ((i = 0; i < count; i++)); do
			EXPECTED_FRAMES+=("$(printf '%s/ride_%02d.png' "${OUT%/}" "$i")")
		done
	fi
	return 0
}
# Checks that every asked-for PNG frame exists, is complete (PNG signature + IEND chunk), and was
# written or replaced since this attempt's baseline snapshot (when present).
# Prints the count on success (exit 0), or a short reason on failure (exit 1; 2 if unknown set).
check_png_with_baseline() {
	local -a base_args=()
	[ -z "${frame_snap:-}" ] || [ ! -f "$frame_snap" ] || base_args=(--baseline "$frame_snap")
	python3 "$here/vulkan_recovery.py" check-png "${base_args[@]}" "$@"
}
check_expected_frames() {
	expected_frame_paths "$1" || return $?
	check_png_with_baseline "${EXPECTED_FRAMES[@]}"
}
# Fast bash-only precheck before calling python3 check-png in the polling loop.
all_expected_frames_present() {
	local f
	[ "${#EXPECTED_FRAMES[@]}" -gt 0 ] || return 1
	for f in "${EXPECTED_FRAMES[@]}"; do
		[ -s "$f" ] || return 1
	done
	return 0
}
any_expected_frame_present() {
	local f
	for f in "${EXPECTED_FRAMES[@]}"; do
		[ -e "$f" ] && return 0
	done
	return 1
}
duration_ms() {
	awk -v v="$1" 'BEGIN {
		if (match(v, /^([0-9]+(\.[0-9]+)?)([smhd]?)$/)) {
			unit = substr(v, length(v))
			mult = 1000
			if (unit == "m") mult = 60000
			else if (unit == "h") mult = 3600000
			else if (unit == "d") mult = 86400000
			else if (unit != "s") unit = ""
			num = (unit == "") ? v : substr(v, 1, length(v) - 1)
			printf "%.0f\n", num * mult
			exit 0
		}
		exit 1
	}'
}
now_ms() {
	date +%s%3N
}
stop_game_pid() {
	local pid=$1 kill_ms=$2 start
	kill -0 "$pid" 2>/dev/null || return 0
	kill -TERM "$pid" 2>/dev/null || return 0
	start=$(now_ms)
	while kill -0 "$pid" 2>/dev/null; do
		if [ $(($(now_ms) - start)) -ge "$kill_ms" ]; then
			kill -KILL "$pid" 2>/dev/null || true
			break
		fi
		sleep 0.2 &
		wait $! || true
	done
}
# The game silently rides the simulator for a trainer it doesn't list (friction 313).
if trainer=$(value RideTrainer=); then
	known=$(sed -n 's/^const TArray<FString> ARidePawn::TrainerSources = {\(.*\)};.*/\1/p' \
		"$here/../Veloverse/Source/Veloverse/Private/RidePawn.cpp" | grep -o '"[a-z]*"' | tr -d '"')
	if ! grep -qx -- "$trainer" <<<"$known"$'\n'keyboard; then
		echo "ride_test: -RideTrainer=$trainer is not one the game knows (${known//$'\n'/, }): it would ride the simulator" >&2
		[ -z "${OC_DRY_RUN:-}" ] || exit 2
	fi
fi
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path ride_test)}
[ -n "${OC_DRY_RUN:-}" ] || python3 "$here/scratch.py" prune >/dev/null || true
# Resolve OC_PROFILE, OC_CUSTOM_ROUTES and OC_RIDE_LOG before changing into $UE_DIR.
profile=${OC_PROFILE:-}
if [ -n "$profile" ]; then
	[[ $profile == /* ]] || profile=$PWD/$profile
fi
routes=${OC_CUSTOM_ROUTES:-}
if [ -n "$routes" ]; then
	[[ $routes == /* ]] || routes=$PWD/$routes
	if [ ! -f "$routes" ] || [ ! -r "$routes" ]; then
		echo "ride_test: OC_CUSTOM_ROUTES $routes is not a readable file" >&2
		exit 1
	fi
fi
ride_log=${OC_RIDE_LOG:-}
if [ -n "$ride_log" ]; then
	[[ $ride_log == /* ]] || ride_log=$PWD/$ride_log
fi
cd "$UE_DIR" || exit 1
caller_res=${OC_RES:-} caller_cvars=${OC_CVARS:-} caller_map=${OC_MAP:-}
# shellcheck source=/dev/null
[ -f local.env ] && . ./local.env
# Before the last run's results are removed.
ue_ddc
res=${caller_res:-${OC_RES:-1920x1080}}
map=$(oc_map_level "${caller_map:-${OC_MAP:-}}") || exit 1
used_cvars=${caller_cvars:-${OC_CVARS:-}}
echo "ride_test: size $res, level $map, cvars ${used_cvars:-none}"
echo "ride_test: profile ${profile:-clean}"
# Effective resolution, render scale and grass density at start (friction 337), so before/after
# comparisons notice when settings differ.
eff_w=${res%x*} eff_h=${res#*x}
for arg in "${game_args[@]}"; do
	arg_lc=${arg,,}
	if [[ $arg_lc =~ ^-resx=([0-9]+)$ ]]; then eff_w=${BASH_REMATCH[1]}; fi
	if [[ $arg_lc =~ ^-resy=([0-9]+)$ ]]; then eff_h=${BASH_REMATCH[1]}; fi
done
eff_res="${eff_w}x${eff_h}"
if [ -n "${OC_TOUR:-}" ]; then
	eff_quality=1 eff_upscaling=2
	if [ -n "$profile" ] && [ -r "$profile" ]; then
		p_q=$(sed -n 's/.*"graphics_quality"[[:space:]]*:[[:space:]]*\(-\{0,1\}[0-9][0-9]*\).*/\1/p' "$profile" | head -1)
		p_u=$(sed -n 's/.*"upscaling"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' "$profile" | head -1)
		[ -z "$p_q" ] || eff_quality=$p_q
		[ -z "$p_u" ] || eff_upscaling=$p_u
	fi
	if q=$(value RideQuality=); then
		[[ $q =~ ^-?[0-9]+$ ]] && eff_quality=$q
	fi
	((eff_quality < 0)) && eff_quality=2
	((eff_quality > 3)) && eff_quality=3
	case $eff_upscaling in
	0) eff_scale=100 ;;
	2) eff_scale=67 ;;
	3) eff_scale=50 ;;
	*) eff_scale=75 ;;
	esac
else
	eff_quality=3
	if q=$(value RideQuality=); then
		[[ $q =~ ^-?[0-9]+$ ]] && eff_quality=$q
	fi
	((eff_quality < 0)) && eff_quality=0
	((eff_quality > 4)) && eff_quality=4
	# BaseScalability.ini PerfIndexValues_ResolutionQuality="50 71 87 100 100"
	case $eff_quality in
	0) eff_scale=50 ;;
	1) eff_scale=71 ;;
	2) eff_scale=87 ;;
	*) eff_scale=100 ;;
	esac
fi
foliage_q=$eff_quality
((foliage_q > 3)) && foliage_q=3
eff_grass=$(awk -v sec="[FoliageQuality@$foliage_q]" '
	$0 == sec { in_sec = 1; next }
	/^\[/ { in_sec = 0 }
	in_sec && /^grass\.DensityScale=/ { sub(/^grass\.DensityScale=/, ""); sub(/[[:space:]]*$/, ""); print; exit }
' "$here/../Veloverse/Config/DefaultScalability.ini" 2>/dev/null)
[ -n "$eff_grass" ] || eff_grass=unknown
# Explicit cvar overrides in launch order: OC_CVARS (-dpcvars), -RideCVars, -ExecCmds.
cvar_sources=("$used_cvars")
for arg in "${game_args[@]}"; do
	arg_lc=${arg,,}
	if [[ $arg_lc == -ridecvars=* ]]; then cvar_sources+=("${arg#*=}"); fi
done
for arg in "${game_args[@]}"; do
	arg_lc=${arg,,}
	if [[ $arg_lc == -execcmds=* ]]; then cvar_sources+=("${arg#*=}"); fi
done
for src in "${cvar_sources[@]}"; do
	[ -n "$src" ] || continue
	v=$(grep -Eoi '(^|[^a-zA-Z0-9.])r\.ScreenPercentage[= ][0-9.]+' <<<"$src" | tail -1 | sed 's/.*[= ]//')
	[ -z "$v" ] || eff_scale=$v
	v=$(grep -Eoi '(^|[^a-zA-Z0-9.])grass\.DensityScale[= ][0-9.]+' <<<"$src" | tail -1 | sed 's/.*[= ]//')
	[ -z "$v" ] || eff_grass=$v
done
echo "ride_test: effective res $eff_res, render scale ${eff_scale}%, grass density $eff_grass"
ride=(-RideWatts="${1:-220}" -RideShots="${2:-10,40,80}" -RideStart="${3:-0}" -RideShotDir="$OUT")
[ -n "${OC_TOUR:-}" ] && ride=(-RideTour="$OUT")
# The game quits 2 s after its last screenshot, even part way through a CSV capture.
if [ -z "${OC_TOUR:-}" ] && frames=$(value csvCaptureFrames=); then
	# Frames a second of ride time: fixed by -Benchmark -FPS=, else t.MaxFPS, else taken as 30.
	rate=
	! given Benchmark || rate=$(value FPS=) || rate=
	if [ -z "$rate" ]; then
		# The console commands of -ExecCmds come after, and so win over, OC_CVARS.
		rate=$(grep -o -i 't\.maxfps[= ][0-9]*' <<<"$used_cvars ${game_args[*]}" | tail -1 | grep -o '[0-9]*$')
		[ "${rate:-0}" -gt 0 ] || rate=30
	fi
	awk -v shots="${2:-10,40,80}" -v frames="$frames" -v rate="$rate" 'BEGIN {
		n = split(shots, at, ",")
		for (i = 1; i <= n; i++) if (at[i] + 0 > last) last = at[i] + 0
		if (rate > 0 && last + 2 < frames / rate)
			printf "ride_test: warning: the last shot (%g s) ends the run before %d CSV frames at %g fps (%.0f s); add a late shot such as 999\n", last, frames, rate, frames / rate
	}' >&2
fi
cvars=${used_cvars:+-dpcvars=${used_cvars//;/,}}
# shellcheck disable=SC2206 # cvars is empty or one word
game=("$UE/UnrealEditor" "$PROJECT" "$map" -game -RenderOffscreen -Unattended -NoLoadingScreen
	-windowed -ForceRes -resx="${res%x*}" -resy="${res#*x}" -nosplash -log -stdout -FullStdOutLogOutput $cvars
	"${ride[@]}" "${@:4}")
if [ -n "${OC_DRY_RUN:-}" ]; then
	bad=
	refuse() {
		echo "ride_test: $*" >&2
		bad=1
	}
	[ -x "$UE/UnrealEditor" ] || refuse "no editor at $UE/UnrealEditor"
	# Where the run would write (relative paths are from $UE_DIR, as in the run).
	near=$OUT
	while [ ! -e "$near" ]; do near=$(dirname -- "$near"); done
	[ -d "$near" ] && [ -w "$near" ] || refuse "cannot make the output folder $OUT: $near is not a writable folder"
	log=ride_test.log
	[ -e "$log" ] || log=.
	[ -w "$log" ] || refuse "cannot write $UE_DIR/ride_test.log"
	if [ -n "${OC_RIDE_CSV:-}" ]; then
		dir=$(dirname -- "$OC_RIDE_CSV")
		# OUT is made by the run; any other folder has to be there.
		[ "$dir" = "${OUT%/}" ] || { [ -d "$dir" ] && [ -w "$dir" ]; } ||
			refuse "OC_RIDE_CSV's folder $dir is not a writable folder"
		[[ ${game_args[*],,} == *csvcaptureframes=* || ${game_args[*],,} == *csvprofile* ]] ||
			refuse "OC_RIDE_CSV is set but nothing asks for a capture (-csvCaptureFrames=N)"
	fi
	if [ -n "$ride_log" ]; then
		dir=$(dirname -- "$ride_log")
		[ "$dir" = "${OUT%/}" ] || { [ -d "$dir" ] && [ -w "$dir" ]; } ||
			refuse "OC_RIDE_LOG's folder $dir is not a writable folder"
	fi
	if [ -n "$profile" ] && { [ ! -f "$profile" ] || [ ! -r "$profile" ]; }; then
		refuse "OC_PROFILE $profile is not a readable file"
	fi
	[[ ${OC_TIMEOUT:-900} =~ ^[0-9]+(\.[0-9]+)?[smhd]?$ ]] || refuse "OC_TIMEOUT=$OC_TIMEOUT is not a time"
	printf 'ride_test: would run: timeout %s' "${OC_TIMEOUT:-900}"
	printf ' %q' "${game[@]}"
	printf ' >%q\n' "$UE_DIR/ride_test.log"
	why=$(python3 "$here/library_stamp.py" check "$UE_DIR/Veloverse" 2>/dev/null) ||
		echo "ride_test: note: the run would first rebuild the editor library (${why:-cannot check it})"
	[ -z "$bad" ] || exit 1
	exit 0
fi
# Before the last run's results are removed.
ue_library || exit 1
rm -rf "$OUT" && mkdir -p "$OUT" && chmod a+rwx "$OUT"
# The engine saves the live scalability to the editor's GameUserSettings.ini as the game exits, so
# a test ride on another preset (or one the graphics suggestion stepped) would leave it for the
# next on-screen play.sh. Put the player's copy back afterwards.
gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# Always run with a private home and clean profile (or OC_PROFILE) so the user's own settings and
# rides never leak into capture frames or get modified.
profile_args=(--isolate)
[ -z "$profile" ] || profile_args+=(--profile "$profile")
ue_private_home "$here" "${profile_args[@]}" || exit 1
config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
# A worker's CSV profiles are written under the temporary home: copy this run's to OUT before
# that goes, however the run ends.
started=
frame_snap=
first_log=
ran=0
log_saved=0
save_csv() {
	[ -n "$started" ] || return 0
	local file
	{
		sed -n 's/^.*Writing CSV to file : //p' ride_test.log
		# One cut short by the time limit is never announced.
		[ -z "$ue_home" ] || find "$ue_home" -path '*/Profiling/CSV/*' -name '*.csv*' -newer "$started"
	} | tr -d '\r' | while IFS= read -r file; do
		[[ $file == /* ]] || file=$UE/$file
		[ ! -f "$file" ] || cp -- "$file" "$OUT/"
	done
}
save_log() {
	[ "$ran" -eq 1 ] && [ -n "$ride_log" ] && [ -f ride_test.log ] || return 0
	cp -- ride_test.log "$ride_log" && log_saved=1
}
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	save_csv
	[ "$log_saved" -eq 1 ] || save_log || true
	rm -f -- "$started"
	[ -z "$frame_snap" ] || rm -f -- "$frame_snap"
	[ -z "$first_log" ] || rm -f -- "$first_log"
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f "$gus_keep"
	fi
	ue_home_release
}
trap cleanup EXIT
if [ -n "$routes" ]; then
	cp -- "$routes" "$ue_home/.config/Veloverse/CustomRoutes.json" || exit 1
fi
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi
shots_spec=${2:-10,40,80}
clip_out=$(raw_value RideClip= || true)
csv_requested=0
if [[ -n ${OC_RIDE_CSV:-} || " ${*:4}" == *" -csvCaptureFrames="* ]]; then
	csv_requested=1
fi
timeout_raw=${OC_TIMEOUT:-900}
timeout_ms=$(duration_ms "$timeout_raw") || timeout_ms=900000
exit_grace_s=${OC_EXIT_GRACE:-10}
exit_grace_ms=$(duration_ms "$exit_grace_s") || exit_grace_ms=10000
kill_grace_s=${OC_KILL_GRACE:-5}
kill_grace_ms=$(duration_ms "$kill_grace_s") || kill_grace_ms=5000
poll_s=1
if { [ "$timeout_ms" -gt 0 ] && [ "$timeout_ms" -lt 10000 ]; } || [ "$exit_grace_ms" -lt 3000 ]; then
	poll_s=0.25
fi
game_pid=
# shellcheck disable=SC2329 # run by TERM/INT trap
on_signal() {
	local code=$1
	[ -z "$game_pid" ] || stop_game_pid "$game_pid" "$kill_grace_ms"
	exit "$code"
}
trap 'on_signal 143' TERM
trap 'on_signal 130' INT
retried=0
first_detail=
vulkan_ok=0
vulkan_note=
attempt=1
while true; do
	ran=0
	early_stopped=0
	timed_out=0
	complete_seen=0
	complete_at_ms=0
	complete_info=
	have_expected=0
	expected_frame_paths "$shots_spec" >/dev/null && have_expected=1
	[ -z "$frame_snap" ] || rm -f -- "$frame_snap"
	frame_snap=
	if [ "$have_expected" -eq 1 ]; then
		frame_snap=$(mktemp)
		python3 "$here/vulkan_recovery.py" snapshot-files --out "$frame_snap" "${EXPECTED_FRAMES[@]}" || exit 1
	fi
	# shellcheck disable=SC2024 # the log is opened as the caller before marking this run active
	if ! : >ride_test.log; then
		echo "ride_test: failed to open $UE_DIR/ride_test.log for writing" >&2
		exit 1
	fi
	started=$(mktemp)
	ran=1
	# Run Unreal directly (no timeout wrapper) so stopping by PID never orphans a child.
	# shellcheck disable=SC2024 # the log is written as the caller
	env "${config_env[@]}" "${game[@]}" >>ride_test.log 2>&1 </dev/null &
	game_pid=$!
	deadline_ms=0
	[ "$timeout_ms" -le 0 ] || deadline_ms=$(($(now_ms) + timeout_ms))
	while kill -0 "$game_pid" 2>/dev/null; do
		now=$(now_ms)
		if [ "$deadline_ms" -gt 0 ] && [ "$now" -ge "$deadline_ms" ]; then
			timed_out=1
			stop_game_pid "$game_pid" "$kill_grace_ms"
			break
		fi
		if [ "$csv_requested" -eq 0 ] && [ "$have_expected" -eq 1 ]; then
			if [ "$complete_seen" -eq 0 ] && all_expected_frames_present; then
				if frame_info=$(check_png_with_baseline "${EXPECTED_FRAMES[@]}"); then
					complete_seen=1
					complete_at_ms=$now
					complete_info=$frame_info
				fi
			elif [ "$complete_seen" -eq 1 ] && [ $((now - complete_at_ms)) -ge "$exit_grace_ms" ]; then
				if frame_info=$(check_png_with_baseline "${EXPECTED_FRAMES[@]}"); then
					echo "ride_test: game still running after all $frame_info asked-for frame(s) were written and complete; stopping it"
					early_stopped=1
					stop_game_pid "$game_pid" "$kill_grace_ms"
					break
				else
					complete_seen=0
				fi
			fi
		fi
		sleep "$poll_s" &
		wait $! || true
	done
	wait "$game_pid"
	status=$?
	game_pid=
	[ "$timed_out" -eq 0 ] || status=124
	if [ "$attempt" -eq 1 ]; then
		echo "exit $status"
	else
		echo "attempt $attempt exit $status"
	fi
	save_csv
	if [ "$early_stopped" -eq 1 ]; then
		if frame_info=$(check_expected_frames "$shots_spec"); then
			vulkan_ok=1
			vulkan_note="ride_test: stopped game after all $frame_info asked-for frame(s) were written and complete (exit $status); treating capture as passed"
			echo "$vulkan_note"
		else
			vulkan_note="ride_test: stopped game after $complete_info frame(s) looked complete, but post-exit check failed ($frame_info)"
			echo "$vulkan_note" >&2
			[ "$status" -ne 0 ] || status=1
		fi
	elif [ "$status" -eq 139 ] && is_vulkan_syncpoint_assert ride_test.log; then
		if frame_info=$(check_expected_frames "$shots_spec"); then
			vulkan_ok=1
			vulkan_note="ride_test: VulkanQuery SyncPoint assert (exit 139) after all $frame_info asked-for frame(s) were written and complete; treating capture as passed"
			echo "$vulkan_note"
			break
		fi
		if [ "$attempt" -eq 1 ]; then
			first_detail=$frame_info
			retried=1
			first_log=$(mktemp)
			cp -- ride_test.log "$first_log"
			echo "ride_test: VulkanQuery SyncPoint assert (exit 139) with frames not complete ($first_detail); retrying once" >&2
			rm -f -- "$started"
			started=
			rm -rf "$OUT" && mkdir -p "$OUT" && chmod a+rwx "$OUT"
			if [ -n "$clip_out" ] && [ "${clip_out%/}" != "${OUT%/}" ] && [ -d "$clip_out" ]; then
				rm -f -- "${clip_out%/}"/f_*.png
			fi
			attempt=2
			continue
		fi
		vulkan_note="ride_test: retry also died with VulkanQuery SyncPoint assert (exit 139) with frames not complete ($frame_info); not retrying again"
		echo "$vulkan_note" >&2
		break
	elif [ "$status" -eq 124 ]; then
		if frame_info=$(check_expected_frames "$shots_spec"); then
			vulkan_ok=1
			vulkan_note="ride_test: stopped at its ${OC_TIMEOUT:-900} s limit (exit 124) after all $frame_info asked-for frame(s) were written and complete; treating capture as passed"
			echo "$vulkan_note"
		else
			msg="ride_test: stopped at its ${OC_TIMEOUT:-900} s limit (exit 124) with frames not complete ($frame_info)"
			echo "$msg" >&2
			printf '%s\n' "$msg" >>ride_test.log
		fi
	elif [ "$status" -eq 0 ] && [ "$have_expected" -eq 1 ] && any_expected_frame_present; then
		if ! frame_info=$(check_png_with_baseline "${EXPECTED_FRAMES[@]}"); then
			msg="ride_test: the game exited 0 with incomplete frames ($frame_info)"
			echo "$msg" >&2
			printf '%s\n' "$msg" >>ride_test.log
			status=1
		fi
	fi
	break
done
trap - TERM INT
# A run that was asked for a CSV profile and left none has failed, whatever the game said.
missing=
if [[ -n ${OC_RIDE_CSV:-} || " ${*:4}" == *" -csvCaptureFrames="* ]]; then
	profile=$(sed -n 's/^.*Writing CSV to file : //p' ride_test.log | tail -1 | tr -d '\r')
	[[ -z $profile || $profile == /* ]] || profile=$UE/$profile
	if [ ! -f "$profile" ]; then
		echo "ride_test: no CSV profile was written; did the ride end before the capture did? (see $UE_DIR/ride_test.log)" >&2
		missing=1
	elif [ -n "${OC_RIDE_CSV:-}" ]; then
		cp -- "$profile" "$OC_RIDE_CSV" || exit 1
	fi
fi
grep -a -E "RIDE |Error|Fatal" ride_test.log | grep -v "LogPython" | cut -c30- | tail -30
ls "$OUT"
# The game draws the default material where one lacks a usage flag, which the editor hides.
if grep -a -q "missing usage flag" ride_test.log; then
	echo "ride_test: a material lacks a usage flag, so the game drew the default material:" >&2
	grep -a -o "Material [^ ]* missing usage flag [A-Za-z]*" ride_test.log | sort -u >&2
	missing=1
fi
if [ "$retried" -eq 1 ] && [ -n "$first_log" ] && [ -f "$first_log" ]; then
	merged=$(mktemp)
	{
		echo "ride_test: attempt 1 died with VulkanQuery SyncPoint assert (exit 139) with frames not complete ($first_detail); retried once"
		grep -a -E "VulkanQuery|SyncPoint" "$first_log" | head -n 5
		echo "ride_test: === attempt 2 ==="
		cat ride_test.log
	} >"$merged"
	mv -f -- "$merged" ride_test.log
	rm -f -- "$first_log"
	first_log=
fi
if [ "$vulkan_ok" -eq 1 ]; then
	printf '%s\n' "$vulkan_note" >>ride_test.log
	[ -n "$missing" ] || status=0
elif [ "$status" -eq 124 ]; then
	echo "ride_test: the game was stopped at its ${OC_TIMEOUT:-900} s limit (OC_TIMEOUT)" >&2
elif [ -n "$vulkan_note" ]; then
	printf '%s\n' "$vulkan_note" >>ride_test.log
	echo "ride_test: the game exited $status (see $UE_DIR/ride_test.log)" >&2
elif [ "$status" -ne 0 ]; then
	echo "ride_test: the game exited $status (see $UE_DIR/ride_test.log)" >&2
fi
if ! save_log; then
	echo "ride_test: failed to copy ride_test.log to $ride_log" >&2
	missing=1
fi
[ -z "$missing" ] || [ "$status" -ne 0 ] || status=1
exit "$status"
