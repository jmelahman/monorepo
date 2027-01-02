#!/usr/bin/env bash
# The QA build as one kanban job: package a frozen snapshot (package_snapshot.sh), prove what the
# package holds, then smoke-test the packaged game. Run it on the host, not inside vv:
#   kanban job submit --resource unreal ... -- bash -lc 'cd .../veloverse && bash scripts/package_job.sh'
# OC_JOB_PHASE=smoke skips the build and checks the package this ticket already built; rides runs
# only that check's rides.
# The package goes to out/$OC_PKG_NAME (package_<date>), and the job won't replace a folder that
# this ticket didn't make. Content is hard-linked into the snapshot (OC_SNAP_LINK= copies it), and
# the build stops if free space falls to OC_PKG_MIN_FREE_GB (20).
# A failed build keeps the snapshot and its logs; the next run reuses it if Veloverse/ is unchanged.
# OC_SNAP_FRESH=1 copies it again (after a fix in the shared Content, say).
# OC_PKG_INNER_SOUND=1 packages Inner Sound (v2.1) in chunk 11 with its preview flag and smoke ride.
set -u -o pipefail
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P) || exit 1
cd "$here/.." || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue=${VV_UE:-$(bash "$here/cache_dir.sh")}
ticket=$(git rev-parse --abbrev-ref HEAD) && ticket=${ticket##*/}
commit=$(git rev-parse HEAD) || exit 1
qa=$ue/scratch/$ticket/pkg_job/$(date +%m%d-%H%M%S)
mkdir -p "$qa/uat" || exit 1
qa_in=/workspace/ue${qa#"$ue"} # the same folder as vv sees it
record=$ue/scratch/$ticket/pkg_job
name=${OC_PKG_NAME:-$(cat "$record/name" 2>/dev/null || echo "package_$(date +%Y%m%d)")}
pkg=$ue/out/$name/Linux
pkg_in=/workspace/ue/out/$name/Linux
link=${OC_SNAP_LINK-1}
floor=${OC_PKG_MIN_FREE_GB:-20}
inner_sound=${OC_PKG_INNER_SOUND:-0}
case "$inner_sound" in
0 | 1) ;;
*)
	echo "OC_PKG_INNER_SOUND must be 0 or 1 (got '$inner_sound')" >&2
	exit 2
	;;
esac
free_gb() { df -BG --output=avail "$ue" | tail -1 | tr -dc '0-9'; }

vv() { nix run --offline . -- "$@"; }
say() { echo "[$(date +%H:%M:%S)] $*" | tee -a "$qa/result.txt"; }
die() {
	say "FAILED: $*"
	say "logs: $qa"
	exit 1
}

# Everything that could outlive this script (the build, the game) starts as its own process group,
# listed here. A canceled or timed-out job kills only the script's group, so a watcher in a session
# of its own waits for the script to go and then ends whatever is listed and still running.
groups=$qa/groups
: >"$groups"
# shellcheck disable=SC2016 # expands in the watcher
setsid bash -c '
	while kill -0 "$1" 2>/dev/null; do sleep 2; done
	while read -r g; do kill -TERM -- "-$g" 2>/dev/null; done <"$2"
	sleep 20
	while read -r g; do kill -KILL -- "-$g" 2>/dev/null; done <"$2"
' watcher $$ "$groups" </dev/null >/dev/null 2>&1 &
start_group() { # LOG COMMAND...: sets $group
	local log=$1
	shift
	setsid "$@" </dev/null >"$log" 2>&1 &
	group=$!
	echo "$group" >>"$groups"
}
end_group() {
	kill -TERM -- "-$1" 2>/dev/null
	local i=0
	while kill -0 -- "-$1" 2>/dev/null && [ "$i" -lt 20 ]; do
		sleep 1
		i=$((i + 1))
	done
	kill -KILL -- "-$1" 2>/dev/null
	sed -i "/^$1\$/d" "$groups"
}

say "commit $commit, phase ${OC_JOB_PHASE:-all}, inner_sound=$inner_sound, logs $qa"
[ -z "$(git status --porcelain --untracked-files=no -- .)" ] || die "$PWD has uncommitted changes"
vv python3 scripts/editor_slot.py --also Veloverse --wait 1200 || die "Unreal is still in use"

build() {
	ue_ddc
	ddc=$UE_LocalDataCachePath
	say "warm cache $ddc: $(du -sh "$ddc" | cut -f1)"
	local snap=$ue/snap/$name/Veloverse marker=$ue/snap/$name.owner reuse='' owner='' built=''
	[ ! -e "$ue/out/$name" ] || [ -e "$record/made_$name" ] ||
		die "$ue/out/$name exists and this ticket did not make it"
	read -r owner built 2>/dev/null <"$marker"
	[ ! -e "$snap" ] || [ "$owner" = "$ticket" ] ||
		die "$snap exists and this ticket did not make it"
	if [ -e "$snap/.snapshot_complete" ] && [ -z "${OC_SNAP_FRESH:-}" ] &&
		git diff --quiet "$built" "$commit" -- Veloverse; then
		reuse=1
		say "reusing the snapshot of the failed attempt"
	fi
	# The cook, stage, archive and tarball took under 30 GB; a copied Content is its own size.
	local free need=$((floor + 30))
	[ -n "$reuse" ] || [ -n "$link" ] ||
		need=$((need + $(du -s -BG "$ue/Veloverse/Content" | cut -f1 | tr -dc '0-9')))
	free=$(free_gb)
	[ "$free" -ge "$need" ] || die "only $free GB free, want $need"
	say "$free GB free, stopping at $floor"
	mkdir -p "$ue/snap" && echo "$ticket $commit" >"$marker"
	rm -f "$ue/$name.log" # the last attempt's, which the checks below must not read
	echo "$name" >"$record/name"
	touch "$record/made_$name"

	# UAT writes its logs under the engine by default, which a job's sandbox mounts read-only.
	UE_LocalDataCachePath=$ddc uebp_LogFolder=$qa_in/uat uebp_EngineSavedFolder=$qa_in/uat OC_SNAP_REUSE=$reuse \
		OC_SNAP_LINK=$link OC_PKG_NAME=$name OC_PKG_REPLACE=1 OC_PKG_INNER_SOUND=$inner_sound \
		start_group "$qa/snapshot.log" nix run --offline . -- bash scripts/package_snapshot.sh
	local run=$group size=0 seen=0 checked='' cook='' line='' now low=$free
	while kill -0 "$run" 2>/dev/null; do
		sleep 15
		now=$(free_gb)
		if [ "$now" -lt "$low" ]; then
			low=$now
			say "$low GB free"
		fi
		if [ "$now" -le "$floor" ]; then
			end_group "$run"
			die "only $now GB free; stopped the build"
		fi
		# Progress only when the log grows, so the job's stall flag still means a quiet build.
		now=$(stat -c %s "$ue/$name.log" 2>/dev/null || echo 0)
		if [ "$now" != "$size" ]; then
			size=$now
			echo "[$(date +%H:%M:%S)] $(tail -n 1 "$ue/$name.log" | cut -c1-200)"
		fi
		[ -z "$checked" ] || continue
		cook=$(find "$qa/uat" -name 'Cook-*.txt' -print -quit)
		line=$(grep -a -h -m1 "Local: Using data cache path" ${cook:+"$cook"} "$ue/$name.log" 2>/dev/null)
		if [ -n "$line" ]; then
			case $line in
			*"Local: Using data cache path $ddc: Writable"*)
				checked=1
				say "cook is on the warm cache: ${line##*LogDerivedDataCache: }"
				;;
			*)
				end_group "$run"
				die "the cook uses the wrong cache: $line"
				;;
			esac
		elif [ -n "$cook" ] || grep -a -q "COOK COMMAND STARTED" "$ue/$name.log" 2>/dev/null; then
			[ "$seen" -gt 0 ] || seen=$SECONDS
			if [ $((SECONDS - seen)) -gt 300 ] ||
				grep -a -q "Cooked packages [1-9][0-9][0-9]" "$ue/$name.log"; then
				end_group "$run"
				die "the cook log never said which data cache it uses"
			fi
		fi
	done
	wait "$run"
	local status=$?
	cp "$ue/$name.log" "$qa/package.log" 2>/dev/null
	cat "$qa/snapshot.log"
	[ "$status" -eq 0 ] || die "packaging exited $status; snapshot kept at $snap"
	[ -n "$checked" ] || die "packaged without ever confirming the warm cache"
	rm -f "$marker"
	tarball=$(sed -n 's|^artifact /workspace/ue/\([^ ]*\) .*|\1|p' "$qa/snapshot.log")
	[ -n "$tarball" ] && [ -f "$ue/$tarball" ] || die "no tarball"
	tarball=$ue/$tarball
	echo "$tarball $commit" >"$ue/scratch/$ticket/pkg_job/tarball"
	say "tarball $tarball ($(du -h "$tarball" | cut -f1))"
}

# Every sound and music file loose in the tarball, and every body, bike and take of the picker in
# the package's containers.
contents() {
	local audio=$pkg/Veloverse/Content/Audio f
	[ -f "$tarball" ] || die "no tarball to check"
	tar -tzf "$tarball" >"$qa/tarball.txt" || die "the tarball doesn't read"
	for f in bike_pedal_loop bike_coast_loop bike_ticking_loop bike_spindown ui_countdown_tick \
		ui_lap_start menu_alt ride_complete workout_complete pr_chime bed_bridge; do
		cmp -s "$audio/$f.wav" "$ue/Veloverse/Content/Audio/$f.wav" || die "$f.wav missing or different"
		grep -q "Content/Audio/$f.wav\$" "$qa/tarball.txt" || die "$f.wav not in the tarball"
	done
	bash "$here/chart_content.sh" check Veloverse/Content/Charts "$pkg/Veloverse/Content/Charts" "$qa/tarball.txt" "$name/Linux" || die "charts not staged"
	grep -Fxq "$name/README.md" "$qa/tarball.txt" || die "no README in the tarball"
	say "contents: 11 sound and music files match the shared Content, byte for byte"

	local home=$qa_in/pak_home
	# shellcheck disable=SC2016 # expands inside vv
	vv bash -c 'HOME=$1 XDG_CONFIG_HOME=$1/.config "$UE_ROOT"/Engine/Binaries/Linux/UnrealPak \
		-ListContainer="$2/Veloverse/Content/Paks/*.utoc" -csv="$3"' \
		list "$home" "$pkg_in" "$qa_in/containers.csv" >"$qa/unrealpak.log" 2>&1 ||
		die "UnrealPak couldn't list the containers"
	rm -rf "$qa/pak_home"
	local header=Veloverse/Source/Veloverse/Public/RiderShapes.h folder parts takes n=0
	[ -f "$header" ] || die "no $header: is the picker (#1115) on this branch?"
	# A body's mesh, a bike's folder or a takes folder.
	for folder in $(grep -o '"/Game/Rider[^"]*"' "$header" | tr -d '"' | sort -u); do
		f=Content${folder#/Game}
		if [ "${folder##*/}" = SK_Rider ]; then
			grep -a -q "$f\.uasset" "$qa/containers.csv" || die "no body mesh $folder"
			n=$((n + 1))
			continue
		fi
		# Nine parts in a bike's folder, four takes in a takes folder.
		parts=$(grep -a -o "$f/SM_Bike_[A-Za-z_]*\.uasset" "$qa/containers.csv" | sort -u | wc -l)
		takes=$(grep -a -o "$f/A_Rider_[A-Za-z_]*\.uasset" "$qa/containers.csv" | sort -u | wc -l)
		[ "$parts" = 9 ] || [ "$takes" = 4 ] || die "$folder holds $parts bike parts and $takes takes"
		say "contents: $folder: $parts bike parts, $takes takes"
		n=$((n + 1))
	done
	for f in Arrow.png Arrow@2x.png; do
		grep -q "Content/Menu/Cursors/$f\$" "$qa/tarball.txt" || die "cursor image $f is not in the tarball"
	done
	for f in "$here"/../Veloverse/Kit/*.jpg; do
		grep -q "Content/Menu/Kit/${f##*/}\$" "$qa/tarball.txt" || die "Kit page picture ${f##*/} is not in the tarball"
	done
	grep -a -o "Content/Rider[A-Za-z0-9_/]*\.uasset" "$qa/containers.csv" | sort -u >"$qa/rider_assets.txt"
	say "contents: $n picker bodies and folders present, $(wc -l <"$qa/rider_assets.txt") rider assets listed"
	if [ "$inner_sound" = 1 ]; then
		for f in inner_sound.json inner_sound.jpg; do
			cmp -s "$pkg/Veloverse/Content/Menu/$f" "$ue/Veloverse/Content/Menu/$f" ||
				die "Content/Menu/$f missing or different"
			grep -q "Content/Menu/$f\$" "$qa/tarball.txt" || die "$f not in the tarball"
		done
		local inner_audio inner_rel inner_count=0
		inner_audio=$(bash "$here/inner_sound_audio.sh" files) ||
			die "couldn't list Inner Sound audio files"
		for inner_rel in $inner_audio; do
			cmp -s "$pkg/Veloverse/Content/$inner_rel" "$ue/Veloverse/Content/$inner_rel" ||
				die "Content/$inner_rel missing or different"
			grep -q "Content/${inner_rel//./\\.}\$" "$qa/tarball.txt" || die "Content/$inner_rel not in the tarball"
			inner_count=$((inner_count + 1))
		done
		for f in pakchunk11-Linux.pak pakchunk11-Linux.ucas pakchunk11-Linux.utoc; do
			[ -s "$pkg/Veloverse/Content/Paks/$f" ] || die "$f missing from package"
			grep -q "Content/Paks/$f\$" "$qa/tarball.txt" || die "$f not in the tarball"
		done
		for f in Content/World_v2/L_World_v2.umap Content/World_v2/Ride/DA_RideTrack.uasset; do
			awk -F, -v pat="$f" 'index($0, pat) && index($0, "pakchunk11") { found = 1 } END { exit !found }' \
				"$qa/containers.csv" || die "$f missing from pakchunk11"
		done
		say "contents: Inner Sound menu files, $inner_count loose audio files, and pakchunk11 assets present"
	fi
}

# What must not appear in the packaged game's log.
bad='Fatal error|Ensure condition failed|Assertion failed|: Error:|Failed to load|Failed to find object|'
bad+='CreateExport: Failed|LogStreaming: (Warning|Error)|RIDE look: (no |.*didn.t load)|RIDE audio.*not found'

# NAME ARGS...: one run of the packaged game by the release notes' NixOS command, on a fresh HOME
# so the player's profile is left alone, with a silent audio device.
game() {
	local name=$1 home=$qa/home_$1 log=$qa/$1.log
	shift
	mkdir -p "$home/.config"
	start_group "$log" nix run --offline . -- --here env HOME="$home" XDG_CONFIG_HOME="$home/.config" \
		SDL_AUDIODRIVER=dummy SDL_AUDIO_DRIVER=dummy "$pkg/Veloverse.sh" -RenderOffscreen \
		-Unattended -windowed -ForceRes -resx=1920 -resy=1080 -nosplash -RideTrainer=sim -log -stdout \
		-FullStdOutLogOutput "$@"
	local run=$group waited=0
	while kill -0 "$run" 2>/dev/null && [ "$waited" -lt 900 ]; do
		sleep 5
		waited=$((waited + 5))
		[ $((waited % 60)) -ne 0 ] || echo "[$(date +%H:%M:%S)] $name running, $(wc -l <"$log") log lines"
	done
	if kill -0 "$run" 2>/dev/null; then
		end_group "$run"
		die "$name still running after 15 minutes"
	fi
	wait "$run"
	local status=$?
	sed -i "/^$run\$/d" "$groups"
	rm -rf "$home"
	[ "$status" -eq 0 ] || die "$name exited $status"
	# -RenderOffscreen gives the engine its null platform application, whose cursor can't be made
	# from a PNG: it logs this one error without reading the file. contents() checks the files.
	local skip="LogInit: Error: Failed to load cursor '[^']*Menu/Cursors/Arrow'"
	if grep -a -E "$bad" "$log" | grep -v -E "$skip" >"$qa/$name.errors.txt"; then
		head -20 "$qa/$name.errors.txt" | cut -c1-250
		die "$name: $(wc -l <"$qa/$name.errors.txt") bad log lines ($qa/$name.errors.txt)"
	fi
	rm -f "$qa/$name.errors.txt"
}

tour() {
	[ -x "$pkg/Veloverse.sh" ] || die "no package at $pkg"
	# The menus, then a minute's ride, its pause and summary, every settings tab, back to the start.
	mkdir -p "$qa/tour"
	game tour -RideTour="$qa/tour" -RideTourRide=60 -RideTourSettle=30
	local f
	for f in start ride pause summary kit; do
		compgen -G "$qa/tour/menu_*_$f.png" >/dev/null || die "the tour took no $f still"
	done
	for f in bike_pedal_loop bike_coast_loop bike_ticking_loop bike_spindown ui_countdown_tick ui_lap_start; do
		grep -a -q "RIDE audio sound $f.wav: loaded" "$qa/tour.log" || die "the game didn't load $f.wav"
	done
	grep -a -q "menu_music=yes, cues=3/3" "$qa/tour.log" || die "the game didn't load the music and cues"
	grep -a -q "RIDE saved" "$qa/tour.log" || die "the tour's ride never ended"
	say "smoke: tour passed, $(find "$qa/tour" -name '*.png' | wc -l) stills; sounds, music and cues loaded"
}

# Four rides seen from the side (Chase view, looking left) so their stills show the rider, then the
# harbour, the coast's guardrails and Vael from behind at midday.
rides() {
	[ -x "$pkg/Veloverse.sh" ] || die "no package at $pkg"
	# Both riders and all four bike fits, ridden briefly.
	local f body bike
	for f in male:road_midnight female:tt_ion male:endurance_jade female:gravel_sage; do
		body=${f%:*} bike=${f#*:}
		mkdir -p "$qa/shots_$bike"
		game "ride_$bike" -RideNoMenu -RideRoute="Harbor & Viaduct Loop" -RideWatts=220 -RideBody="$body" \
			-RideBike="$bike" -RideView=2 -RideLookYaw=-90 -RideShots=12 -RideShotDir="$qa/shots_$bike"
		grep -a -i -q "RIDE look: $body body, ${bike//_/ } bike" "$qa/ride_$bike.log" ||
			die "the game didn't ride the $body body on $bike"
		compgen -G "$qa/shots_$bike/*.png" >/dev/null || die "no still from $bike"
		say "smoke: $(grep -a -o "RIDE look: .*" "$qa/ride_$bike.log" | tail -1)"
	done
	local place route metres
	for place in "harbour_a|Harbor & Viaduct Loop|300" "harbour_b|Harbor & Viaduct Loop|4200" \
		"coast_a|The Grand Tour|2700" "coast_b|The Grand Tour|3600" \
		"vael_a|Vael Alpine Loop|1500" "vael_b|Vael Alpine Loop|9000"; do
		IFS='|' read -r place route metres <<<"$place"
		mkdir -p "$qa/shots_$place"
		game "ride_$place" -RideNoMenu -RideRoute="$route" -RideStart="$metres" -RideWatts=220 \
			-RideView=2 -RideTimeOfDay=2 -RideShots=12,25 -RideShotDir="$qa/shots_$place"
		compgen -G "$qa/shots_$place/*.png" >/dev/null || die "no still from $place"
		say "smoke: stills at $place"
	done
	if [ "$inner_sound" = 1 ]; then
		mkdir -p "$qa/shots_inner_sound"
		game ride_inner_sound /Game/World_v2/L_World_v2 -RideNoMenu -RideRoute="All coast" \
			-RideStart=1100 -RideWatts=220 -RideView=2 -RideTimeOfDay=2 -RideWeather=1 \
			-RideShots=12,25 -RideShotDir="$qa/shots_inner_sound"
		compgen -G "$qa/shots_inner_sound/*.png" >/dev/null || die "no still from inner_sound"
		grep -a -q "RIDE route All coast of 21:" "$qa/ride_inner_sound.log" ||
			die "the game didn't load Inner Sound's routes"
		local inner_recs inner_count
		inner_recs=$(bash "$here/inner_sound_audio.sh" recordings) ||
			die "couldn't list Inner Sound recordings"
		inner_count=$(printf '%s\n' "$inner_recs" | grep -c .)
		[ "$inner_count" -gt 0 ] || die "couldn't list Inner Sound recordings"
		grep -a -q "RIDE audio: .*sound_field=yes" "$qa/ride_inner_sound.log" ||
			die "the game didn't load Inner Sound's sound field"
		grep -a -q "RIDE inner: loaded ${inner_count}/${inner_count} recordings" "$qa/ride_inner_sound.log" ||
			die "the game didn't load all $inner_count Inner Sound recordings"
		say "smoke: stills at inner_sound ($inner_count/$inner_count recordings, sound field loaded)"
	fi
}

tarball=''
if [ "${OC_JOB_PHASE:-all}" != all ]; then
	read -r tarball built <"$ue/scratch/$ticket/pkg_job/tarball" || die "no earlier build on record"
	say "checking $tarball, built at $built"
else
	build
fi
if [ "${OC_JOB_PHASE:-all}" != rides ]; then
	contents
	tour
fi
rides
say "PASSED: $tarball"
