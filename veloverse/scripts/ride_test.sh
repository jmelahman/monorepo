#!/usr/bin/env bash
# Rides the coast unattended and offscreen at a held power, taking screenshots with the HUD, and
# reports how far and fast it got. Usage: scripts/ride_test.sh [WATTS] [SHOTS] [START_METRES] [ARGS...]
# e.g. scripts/ride_test.sh 220 10,40,80 0 -RideTrainer=sim. Extra arguments go to the game. Shots land in OC_OUT (default shared scratch/<ticket>/ride_test).
# OC_MAP picks the level (default /Game/Coast/L_Coast). OC_TOUR=1 instead tours the menus (ARidePlayerController's -RideTour) and screenshots each.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path ride_test)}
python3 "$here/scratch.py" prune >/dev/null || true
cd "$UE_DIR" || exit 1
# shellcheck source=/dev/null
[ -f local.env ] && . ./local.env
# Before the last run's results are removed.
ue_ddc
res=${OC_RES:-1920x1080}
ride=(-RideWatts="${1:-220}" -RideShots="${2:-10,40,80}" -RideStart="${3:-0}" -RideShotDir="$OUT")
[ -n "${OC_TOUR:-}" ] && ride=(-RideTour="$OUT")
rm -rf "$OUT" && mkdir -p "$OUT" && chmod a+rwx "$OUT"
# The engine saves the live scalability to the editor's GameUserSettings.ini as the game exits, so
# a test ride on another preset (or one the graphics suggestion stepped) would leave it for the
# next on-screen play.sh. Put the player's copy back afterwards.
gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# Workers' ~/.config/Epic is read-only: give Unreal a private writable home, as ue_run.sh does.
ue_private_home "$here" || exit 1
config_env=()
if [ -n "$ue_home" ]; then
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
fi
# A worker's CSV profiles are written under the temporary home: copy this run's to OUT before
# that goes, however the run ends.
started=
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
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	save_csv
	rm -f -- "$started"
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f "$gus_keep"
	fi
	ue_home_release
}
trap cleanup EXIT
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi
started=$(mktemp)
cvars=${OC_CVARS:+-dpcvars=${OC_CVARS//;/,}}
# shellcheck disable=SC2024,SC2086 # the log is written as the caller; cvars is empty or one word
timeout "${OC_TIMEOUT:-900}" env "${config_env[@]}" \
	"$UE/UnrealEditor" "$PROJECT" "${OC_MAP:-/Game/Coast/L_Coast}" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx="${res%x*}" -resy="${res#*x}" -nosplash -log -stdout -FullStdOutLogOutput $cvars \
	"${ride[@]}" "${@:4}" \
	>ride_test.log 2>&1 </dev/null
status=$?
echo "exit $status"
save_csv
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
if [ "$status" -eq 124 ]; then
	echo "ride_test: the game was stopped at its ${OC_TIMEOUT:-900} s limit (OC_TIMEOUT)" >&2
elif [ "$status" -ne 0 ]; then
	echo "ride_test: the game exited $status (see $UE_DIR/ride_test.log)" >&2
fi
[ -z "$missing" ] || [ "$status" -ne 0 ] || status=1
exit "$status"
