#!/usr/bin/env bash
# Tours deleting rides from Ride history (-RideTourDelete) in a private home seeded by
# scripts/make_demo_rides.py: keeps 2 rides (this week boosted to 1,924.5 km so Stats shows it as
# the best week past 1,500 km, plus an older ride), adds .fit/.gpx/.strava sidecars and
# similar-named neighbour files, checks Cancel leaves the ride alone, deletes both rides, and
# verifies the deleted files are gone while neighbour files, profile.json and segments.json stay.
# Usage (inside vv): scripts/delete_stills.sh [MAP]
# Stills land in OC_OUT (default the shared scratch's delete_stills/); log beside them.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
OUT=${OC_OUT:-$(python3 "$here/scratch.py" path delete_stills)}
python3 "$here/scratch.py" prune >/dev/null 2>&1 || true
ue_ddc # before HOME is replaced
MAP=$(oc_map_level "${1:-${OC_MAP:-}}") || exit 1
mkdir -p "$OUT" && rm -f "$OUT"/delete_*.png && chmod a+rwx "$OUT" || exit 1
demo_home=$(mktemp -d) || exit 1

gus=$UE_DIR/Veloverse/Saved/Config/LinuxEditor/GameUserSettings.ini
gus_keep=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	rm -rf -- "$demo_home"
	if [ -n "$gus_keep" ]; then
		cp -p "$gus_keep" "$gus"
		rm -f -- "$gus_keep"
	fi
	ue_home_release
}
trap cleanup EXIT

today=$(date +%Y-%m-%d)
python3 "$here/make_demo_rides.py" "$demo_home" --date "$today" || exit 1

# Keep only 2 rides: the newest (adjusted to this week at 1,924.5 km so it's the best week above
# 1,500 km) and one ride from 10 days ago. Add .fit/.gpx/.strava sidecars and similar-named
# neighbours to verify which files are removed and which remain.
meta_file="$demo_home/delete_meta.json"
python3 - "$demo_home/.config/Veloverse" "$meta_file" <<'PYEOF' || exit 1
import datetime as dt
import json
import pathlib
import sys

root = pathlib.Path(sys.argv[1])
meta_out = pathlib.Path(sys.argv[2])
rides_dir = root / "Rides"
files = sorted(rides_dir.glob("*.json"))
assert len(files) >= 12, f"expected >= 12 demo rides, got {len(files)}"
newest_src = files[-1]
older_src = files[-8]
keep_data = []
for src in (older_src, newest_src):
	keep_data.append((src.name, json.loads(src.read_text())))
for f in files:
	f.unlink()

now = dt.datetime.now()
monday = now.date() - dt.timedelta(days=now.weekday())
# Newest ride: today (or earlier today so it's strictly in the past & inside this week).
t_new = now - dt.timedelta(minutes=15)
if t_new.date() < monday:
	t_new = dt.datetime.combine(monday, dt.time(0, 5))
# Older ride: 10 days ago (previous week or two weeks back).
t_old = dt.datetime.combine(now.date() - dt.timedelta(days=10), dt.time(8, 30))

old_name, old_ride = keep_data[0]
old_ride["started"] = t_old.strftime("%Y-%m-%dT%H:%M:%S")
old_json = rides_dir / (t_old.strftime("%Y%m%d-%H%M%S") + ".json")
old_json.write_text(json.dumps(old_ride, separators=(",", ":")))

new_name, new_ride = keep_data[1]
new_ride["started"] = t_new.strftime("%Y-%m-%dT%H:%M:%S")
new_ride["summary"]["metres"] = 1924500.0
new_ride["summary"]["seconds"] = 54 * 3600 + 12 * 60
new_ride["summary"]["climbed_m"] = 14250.0
new_ride["summary"]["kj"] = 38420.0
new_ride["summary"]["tss"] = 1840.0
new_stem = t_new.strftime("%Y%m%d-%H%M%S")
new_json = rides_dir / (new_stem + ".json")
new_json.write_text(json.dumps(new_ride, separators=(",", ":")))

gone = [new_json.name, old_json.name]
for ext in (".fit", ".gpx", ".strava"):
	p = rides_dir / (new_stem + ext)
	p.write_text("demo-sidecar")
	gone.append(p.name)

stay = []
for suffix in ("-2.fit", ".json.bak", "_copy.gpx", ".csv"):
	p = rides_dir / (new_stem + suffix)
	p.write_text("keep-neighbour")
	stay.append(p.name)

meta_out.write_text(json.dumps({"gone": gone, "stay": stay}) + "\n")
PYEOF

ue_library || exit 1
ue_private_home "$here" --profile "$demo_home/.config/Veloverse/profile.json" \
	--rides-dir "$demo_home/.config/Veloverse/Rides" || exit 1
cp -p "$demo_home/.config/Veloverse/segments.json" "$ue_home/.config/Veloverse/segments.json" || exit 1
if [ -f "$gus" ]; then
	gus_keep=$(mktemp)
	cp -p "$gus" "$gus_keep"
fi

timeout "${OC_TIMEOUT:-600}" env HOME="$ue_home" XDG_CONFIG_HOME="$ue_home/.config" \
	SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy \
	"$UE/UnrealEditor" "$PROJECT" "$MAP" -game -RenderOffscreen -Unattended -NoLoadingScreen \
	-windowed -ForceRes -resx=1920 -resy=1080 -nosplash -log -stdout -FullStdOutLogOutput \
	-RideTrainer=sim -RideTour="$OUT" -RideTourDelete -RideTourSettle=30 \
	>"$OUT/delete_stills.log" 2>&1 </dev/null
status=$?
echo "exit $status"
grep -a -E "RIDE (shot|delete|deleted|couldn't delete)|Error:|Fatal" "$OUT/delete_stills.log" | cut -c30- | tail -90

python3 - "$ue_home/.config/Veloverse" "$meta_file" <<'PYEOF' || status=1
import json
import pathlib
import sys

root = pathlib.Path(sys.argv[1])
meta = json.loads(pathlib.Path(sys.argv[2]).read_text())
rides_dir = root / "Rides"
bad = []
for name in meta["gone"]:
	if (rides_dir / name).exists():
		bad.append(f"expected deleted: {name}")
for name in meta["stay"]:
	if not (rides_dir / name).exists():
		bad.append(f"expected kept neighbour: {name}")
for name in ("profile.json", "segments.json"):
	if not (root / name).exists():
		bad.append(f"expected kept profile file: {name}")
if bad:
	for line in bad:
		print(f"delete_stills: {line}", file=sys.stderr)
	sys.exit(1)
print("delete_stills: file assertions ok")
PYEOF

ls "$OUT"
for shot in start_thousands stats_best button confirm after empty empty_start; do
	if [ ! -s "$OUT/delete_$shot.png" ]; then
		echo "delete_stills: no delete_$shot.png" >&2
		[ "$status" -ne 0 ] || status=1
	fi
done
exit "$status"
