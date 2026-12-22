#!/usr/bin/env bash
# Tours the menus on the hub world with a seeded profile, so the unlock screens have something
# real to show: seven rides covering every route but the Grand Tour (so the tour's own ride
# finishes "Ride every route"), a climb PR, and an 18 km ride this week. The profile's XP sits
# just under level 2 (UNLOCK_XP, default 495) so the ride crosses it. Everything runs in a
# private home: the user's own profile and rides are never touched, and the tour's ride is kept
# only there (Automated rides save with -RideRecord).
# Usage (inside vv): scripts/unlock_stills.sh [MAP]
# UNLOCK_CHECK=1 only checks that the derived data cache is writable and warm.
# Stills land in OC_OUT (default the shared scratch's unlock_stills/); the log beside them.
# Exits non-zero when the setup or the game fails, or a still the unlock screens need is missing.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
UE=${UE_ROOT:?run inside vv}/Engine/Binaries/Linux
PROJECT=/workspace/ue/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path unlock_stills)}
python3 "$here/scratch.py" prune >/dev/null 2>&1 || true
# The private home must not mean an empty derived data cache: building every mesh again outlasts
# the timeout. As ride_test.sh does, fall back to the workers' persistent cache under the real home,
# and as package_job.sh does, refuse one too small to be warm.
ddc=${UE_LocalDataCachePath:-/workspace/ddc}
if [ ! -w "$ddc" ]; then
	ddc=${XDG_CACHE_HOME:-$HOME/.cache}/veloverse/unreal/ddc
fi
min=${UNLOCK_DDC_MIN_MB:-4000}
size=$(du -sm "$ddc" 2>/dev/null | cut -f1)
if [ ! -d "$ddc" ] || [ ! -w "$ddc" ] || [ "${size:-0}" -lt "$min" ]; then
	echo "unlock_stills: no writable warm cache at $ddc (${size:-0} MB, want $min)" >&2
	exit 1
fi
echo "unlock_stills: cache $ddc (${size} MB)"
[ -z "${UNLOCK_CHECK:-}" ] || exit 0
MAP=${1:-/Game/World/L_World}
rm -rf "$OUT" && mkdir -p "$OUT" && chmod a+rwx "$OUT"
home=$OUT/home
mkdir -p "$home/.config/Veloverse/Rides"

# Unreal needs a writable Epic config; the private home gets a seeded copy of the real one's
# files (ue_config.py's seeding, which skips the caches), or nothing when there is none to copy.
python3 -c '
import pathlib, sys
sys.path.insert(0, "'"$here"'")
from ue_config import seed_epic
src = pathlib.Path.home() / ".config" / "Epic"
dst = pathlib.Path("'"$home"'") / ".config" / "Epic"
# seed_epic creates dst itself, so only its parent is made here.
dst.parent.mkdir(parents=True, exist_ok=True)
if src.is_dir():
	seed_epic(src, dst)
' || exit 1

# The profile and the seven rides the goals read.
python3 - "$home" "$OUT" "${UNLOCK_XP:-495}" <<'PYEOF' || exit 1
import datetime as dt
import json
import pathlib
import sys

home = pathlib.Path(sys.argv[1])
xp = int(sys.argv[3])

(home / ".config/Veloverse/profile.json").write_text(json.dumps({"xp": xp, "set_up": True}) + "\n")

now = dt.datetime.now().astimezone()
week_ride = now - dt.timedelta(hours=2)  # this week: the bar on the start menu shows it
old = now - dt.timedelta(days=30)

# Every route but the Grand Tour, which the tour's own ride rides last.
titles = [
	("Harbor & Viaduct Loop", 4200.0, 30.0, old - dt.timedelta(days=1)),
	("Greenwood Forest Loop", 3600.0, 45.0, old - dt.timedelta(days=2)),
	("Moor & Sea Cliffs", 18400.0, 60.0, week_ride),
	("Mainland Classic", 5200.0, 70.0, old - dt.timedelta(days=4)),
	("Vael & Frostholm Pass", 6100.0, 55.0, old - dt.timedelta(days=6)),
	("Vael Alpine Loop", 4800.0, 40.0, old - dt.timedelta(days=8)),
	("Frostholm Snow Loop", 3000.0, 25.0, old - dt.timedelta(days=10)),
]
for i, (title, metres, climbed, when) in enumerate(titles):
	ride = {
		"started": when.strftime("%Y-%m-%dT%H:%M:%S"),
		"route": title,
		"summary": {"metres": metres, "climbed_m": climbed},
		"climbs": [],
	}
	if i == 0:  # one real climb PR, kept in its file
		ride["climbs"] = [{"name": "Quarry Climb", "seconds": 412.0, "w": 252.0, "pr": True}]
	name = when.strftime("%Y%m%d-%H%M%S") + f"-{i}.json"
	(home / ".config/Veloverse/Rides" / name).write_text(json.dumps(ride) + "\n")
PYEOF

# The engine saves the live scalability to the editor's GameUserSettings.ini as the game exits;
# put the player's copy back afterwards, as ride_test.sh does.
gus=${UNLOCK_GUS:-/workspace/ue/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini}
gus_keep=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f -- "$gus_keep"
	fi
}
trap cleanup EXIT
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi

# A game stopped by the timeout can crash on the way out; its core dump takes about 20 GB.
ulimit -c 0
timeout "${OC_TIMEOUT:-900}" env HOME="$home" XDG_CONFIG_HOME="$home/.config" \
	UE_LocalDataCachePath="$ddc" SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy \
	"$UE/UnrealEditor" "$PROJECT" "$MAP" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx="${UNLOCK_RESX:-1920}" -resy="${UNLOCK_RESY:-1080}" -nosplash -log -stdout -FullStdOutLogOutput \
	-RideTrainer=sim -RideRecord -RideTour="$OUT" -RideTourRide=60 -RideTourSettle=30 \
	>"$OUT/unlock_stills.log" 2>&1 </dev/null
status=$?
echo "exit $status"
grep -a -E "RIDE (saved|shot|tour|look)|Unlock|Error|Fatal" "$OUT/unlock_stills.log" | cut -c30- | tail -30
ls "$OUT"
for shot in menu_0_start menu_10_summary menu_11_kit; do
	if [ ! -s "$OUT/$shot.png" ]; then
		echo "unlock_stills: no $shot.png" >&2
		[ "$status" -ne 0 ] || status=1
	fi
done
exit "$status"
