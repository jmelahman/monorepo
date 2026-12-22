#!/usr/bin/env bash
# Tours the menus on the hub world with a seeded profile, so the unlock screens have something
# real to show: seven rides covering every route but the Grand Tour (so the tour's own ride
# finishes "Ride every route"), a climb PR, and an 18 km ride this week. The profile's XP sits
# just under level 2 (UNLOCK_XP, default 495) so the ride crosses it. Everything runs in a
# private home: the user's own profile and rides are never touched, and the tour's ride is kept
# only there (Automated rides save with -RideRecord).
# Usage (inside vv): scripts/unlock_stills.sh [MAP]
# Stills land in OC_OUT (default the shared scratch's unlock_stills/); the log beside them.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
UE=${UE_ROOT:?run inside vv}/Engine/Binaries/Linux
PROJECT=/workspace/ue/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path unlock_stills)}
python3 "$here/scratch.py" prune >/dev/null 2>&1 || true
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
dst.mkdir(mode=0o700, parents=True, exist_ok=True)
if src.is_dir():
	seed_epic(src, dst)
' || exit 1

# The profile and the seven rides the goals read.
python3 - "$home" "$OUT" "${UNLOCK_XP:-495}" <<'PYEOF'
import datetime as dt
import json
import pathlib
import sys

home = pathlib.Path(sys.argv[1])
xp = int(sys.argv[3])

(home / ".config/Veloverse/profile.json").write_text(json.dumps({"xp": xp}) + "\n")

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
gus=/workspace/ue/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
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

ddc=${UE_LocalDataCachePath:-/workspace/ddc}
if [ ! -w "$ddc" ]; then
	ddc="$home-ddc"
	mkdir -p "$ddc"
fi

timeout "${OC_TIMEOUT:-900}" env HOME="$home" XDG_CONFIG_HOME="$home/.config" \
	UE_LocalDataCachePath="$ddc" SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy \
	"$UE/UnrealEditor" "$PROJECT" "$MAP" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx="${UNLOCK_RESX:-1920}" -resy="${UNLOCK_RESY:-1080}" -nosplash -log -stdout -FullStdOutLogOutput \
	-RideTrainer=sim -RideRecord -RideTour="$OUT" -RideTourRide=60 -RideTourSettle=30 \
	>"$OUT/unlock_stills.log" 2>&1 </dev/null
echo "exit $?"
grep -a -E "RIDE (saved|shot|tour|look)|Unlock|Error|Fatal" "$OUT/unlock_stills.log" | cut -c30- | tail -30
ls "$OUT"
