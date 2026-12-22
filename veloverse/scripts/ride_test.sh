#!/usr/bin/env bash
# Rides the coast unattended and offscreen at a held power, taking screenshots with the HUD, and
# reports how far and fast it got. Usage: scripts/ride_test.sh [WATTS] [SHOTS] [START_METRES] [ARGS...]
# e.g. scripts/ride_test.sh 220 10,40,80 0 -RideTrainer=sim. Extra arguments go to the game. Shots land in OC_OUT (default shared scratch/<ticket>/ride_test).
# OC_MAP picks the level (default /Game/Coast/L_Coast). OC_TOUR=1 instead tours the menus (ARidePlayerController's -RideTour) and screenshots each.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
UE=${UE_ROOT:?run inside vv}/Engine/Binaries/Linux
PROJECT=/workspace/ue/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path ride_test)}
python3 "$here/scratch.py" prune >/dev/null || true
cd /workspace/ue || exit 1
# shellcheck source=/dev/null
[ -f local.env ] && . ./local.env
res=${OC_RES:-1920x1080}
ride=(-RideWatts="${1:-220}" -RideShots="${2:-10,40,80}" -RideStart="${3:-0}" -RideShotDir="$OUT")
[ -n "${OC_TOUR:-}" ] && ride=(-RideTour="$OUT")
rm -rf "$OUT" && mkdir -p "$OUT" && chmod a+rwx "$OUT"
# The engine saves the live scalability to the editor's GameUserSettings.ini as the game exits, so
# a test ride on another preset (or one the graphics suggestion stepped) would leave it for the
# next on-screen play.sh. Put the player's copy back afterwards.
gus=/workspace/ue/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# Workers' ~/.config/Epic is read-only: give Unreal a private writable home, as ue_run.sh does.
ue_home=$(python3 "$here/ue_config.py") || exit 1
config_env=()
ddc=${UE_LocalDataCachePath:-/workspace/ddc}
if [ -n "$ue_home" ]; then
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
	if [ "$ddc" = /workspace/ddc ] && [ ! -w "$ddc" ]; then
		ddc="${ue_home%/*}/ddc"
		mkdir -p -- "$ddc" || exit 1
	fi
fi
cleanup() {
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f "$gus_keep"
	fi
	if [ -n "$ue_home" ]; then
		rm -rf -- "$ue_home"
	fi
}
trap cleanup EXIT
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi
cvars=${OC_CVARS:+-dpcvars=${OC_CVARS//;/,}}
# shellcheck disable=SC2024,SC2086 # the log is written as the caller; cvars is empty or one word
timeout "${OC_TIMEOUT:-900}" env "${config_env[@]}" UE_LocalDataCachePath="$ddc" \
	"$UE/UnrealEditor" "$PROJECT" "${OC_MAP:-/Game/Coast/L_Coast}" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx="${res%x*}" -resy="${res#*x}" -nosplash -log -stdout -FullStdOutLogOutput $cvars \
	"${ride[@]}" "${@:4}" \
	>ride_test.log 2>&1 </dev/null
echo "exit $?"
# Editor CSV captures live under the disposable Epic home in worker jobs. Save
# only this run's profile before cleanup, including on engine version changes.
if [ -n "${OC_RIDE_CSV:-}" ]; then
	profile=$(sed -n 's/^.*Writing CSV to file : //p' ride_test.log | tail -1)
	[ -n "$profile" ] || {
		echo "No CSV capture in ride_test.log" >&2
		exit 1
	}
	[[ $profile == /* ]] || profile=$UE/$profile
	cp -- "$profile" "$OC_RIDE_CSV" || exit 1
fi
grep -a -E "RIDE |Error|Fatal" ride_test.log | grep -v "LogPython" | cut -c30- | tail -30
ls "$OUT"
