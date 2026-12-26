#!/usr/bin/env bash
# Tours the rider's own goal (-RideTourGoal): the start screen's card off, under way and reached,
# its editor with a distance and with 1 h 00, 6 h 30 and 12 h 00 min of time, and the summary of
# the ride that reaches it. The profile has one ride this week, 42 km and 30 s short of three
# hours, so the tour's own minute of riding reaches a 3 h goal. Everything runs in a private home:
# the user's own profile and rides are never touched.
# Usage (inside vv): scripts/goal_stills.sh [MAP]
# Stills land in OC_OUT (default the shared scratch's goal_stills/); the log beside them.
# Exits non-zero when the setup or the game fails, or an editor still is missing.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path goal_stills)}
python3 "$here/scratch.py" prune >/dev/null 2>&1 || true
ue_ddc # before HOME is replaced
MAP=$(oc_map_level "${1:-${OC_MAP:-}}") || exit 1
mkdir -p "$OUT" && rm -f "$OUT"/goal_*.png && chmod a+rwx "$OUT" || exit 1
seed=$(mktemp -d) || exit 1
trap 'rm -rf -- "$seed"' EXIT
mkdir -p "$seed/Rides" || exit 1

python3 - "$seed" <<'PYEOF' || exit 1
import datetime as dt
import json
import pathlib
import sys

seed = pathlib.Path(sys.argv[1])
(seed / "profile.json").write_text(json.dumps({"set_up": True}) + "\n")
# Just now, so it falls in this week and this month.
when = dt.datetime.now() - dt.timedelta(minutes=2)
ride = {
	"started": when.strftime("%Y-%m-%dT%H:%M:%S"),
	"route": "Moor & Sea Cliffs",
	"summary": {"metres": 42000.0, "seconds": 3 * 3600 - 30},
	"climbs": [],
}
(seed / "Rides" / when.strftime("%Y%m%d-%H%M%S.json")).write_text(json.dumps(ride) + "\n")
PYEOF

# The engine saves the live scalability to the editor's GameUserSettings.ini as the game exits;
# put the player's copy back afterwards, as ride_test.sh does.
gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	rm -rf -- "$seed"
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f -- "$gus_keep"
	fi
	ue_home_release
}
trap cleanup EXIT
ue_library || exit 1
ue_private_home "$here" --profile "$seed/profile.json" --rides-dir "$seed/Rides" || exit 1
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi

timeout "${OC_TIMEOUT:-600}" env HOME="$ue_home" XDG_CONFIG_HOME="$ue_home/.config" \
	SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy \
	"$UE/UnrealEditor" "$PROJECT" "$MAP" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx=1920 -resy=1080 -nosplash -log -stdout -FullStdOutLogOutput \
	-RideTrainer=sim -RideRecord -RideTour="$OUT" -RideTourGoal -RideTourRide=60 -RideTourSettle=30 \
	>"$OUT/goal_stills.log" 2>&1 </dev/null
status=$?
echo "exit $status"
grep -a -E "RIDE (saved|shot|goal)|Error:|Fatal" "$OUT/goal_stills.log" | cut -c30- | tail -90
ls "$OUT"
for shot in editor_time_0100 editor_time_0630 editor_time_1200; do
	if [ ! -s "$OUT/goal_$shot.png" ]; then
		echo "goal_stills: no goal_$shot.png" >&2
		[ "$status" -ne 0 ] || status=1
	fi
done
exit "$status"
