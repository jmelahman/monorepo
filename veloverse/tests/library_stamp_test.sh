#!/usr/bin/env bash
# Every script that starts the editor or game against a library another branch built: it rebuilds
# first, and starts nothing when it can't (ue_env.sh's ue_library). No Unreal. Run by tests/run.sh.
set -eu
here=$(cd "$(dirname "$0")" && pwd -P)
scripts=$here/../scripts
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for name in $(env | sed -n 's/^\(OC_[A-Za-z0-9_]*\)=.*/\1/p') UE_LocalDataCachePath XDG_CACHE_HOME XDG_CONFIG_HOME; do
	unset "$name"
done

fail() {
	echo "FAIL: $*" >&2
	sed 's/^/  | /' "$tmp/output" >&2
	exit 1
}
run() {
	local want=$1 got=0
	shift
	"$@" >"$tmp/output" 2>&1 || got=$?
	[ "$got" = "$want" ] || fail "exit $got, wanted $want: $*"
}
says() { grep -q -F -- "$1" "$tmp/output" || fail "did not say: $1"; }

proj=$tmp/ue/Veloverse
lib=$proj/Binaries/Linux/libUnrealEditor-Veloverse.so
mkdir -p "$tmp/engine/Engine/Binaries/Linux" "$tmp/engine/Engine/Build/BatchFiles/Linux" \
	"$proj/Source" "${lib%/*}" "$tmp/home/.config/Epic" "$tmp/ddc"
: >"$proj/Veloverse.uproject"
ln -s "$(cd "$scripts" && pwd -P)" "$tmp/ue/scripts" # coast_ride.sh runs one from there
echo "RIDE saved" >"$tmp/ue/make_coast_ride.log"
export HOME=$tmp/home UE_ROOT=$tmp/engine OC_UE_DIR=$tmp/ue OC_DDC_MIN_MB=0 UE_LocalDataCachePath=$tmp/ddc
export OC_SCRATCH_ROOT=$tmp/scratch OC_SCRATCH_TICKET=lib OC_EDITOR_NAMES=no-such-editor STUB=$tmp
export XDG_RUNTIME_DIR=$tmp WAYLAND_DISPLAY=none VV_WORKSPACE=$tmp/mine

# The editor records what library it was started on; Build.sh makes one from the source.
cat >"$UE_ROOT/Engine/Binaries/Linux/UnrealEditor" <<'STUB'
#!/usr/bin/env bash
cat "$OC_UE_DIR/Veloverse/Binaries/Linux/libUnrealEditor-Veloverse.so" >>"$STUB/started"
STUB
cp "$UE_ROOT/Engine/Binaries/Linux/UnrealEditor" "$UE_ROOT/Engine/Binaries/Linux/UnrealEditor-Cmd"
cat >"$UE_ROOT/Engine/Build/BatchFiles/Linux/Build.sh" <<'STUB'
#!/usr/bin/env bash
[ -z "${STUB_BUILD_FAILS:-}" ] || { echo "error: broken"; exit 6; }
cat "$OC_UE_DIR/Veloverse/Source/Ride.cpp" >"$OC_UE_DIR/Veloverse/Binaries/Linux/libUnrealEditor-Veloverse.so"
echo "Result: Succeeded"
STUB
chmod +x "$UE_ROOT"/Engine/Binaries/Linux/* "$UE_ROOT/Engine/Build/BatchFiles/Linux/Build.sh"

# The library and its record as another branch's build leaves them.
other_built() {
	echo theirs >"$proj/Source/Ride.cpp"
	VV_WORKSPACE=$tmp/theirs bash "$scripts/build_editor.sh" >/dev/null
	echo mine >"$proj/Source/Ride.cpp"
	rm -f "$tmp/started"
}
# play.sh and editor.sh detach, so wait for the stub.
started() {
	for _ in $(seq 100); do
		[ ! -s "$tmp/started" ] || break
		sleep 0.1
	done
	[ "$(head -n 1 "$tmp/started" 2>/dev/null)" = "$1" ] || fail "$2 started on '$(cat "$tmp/started" 2>/dev/null)', not $1"
}

printf 'pass\n' >"$tmp/probe.py"
launch() {
	case $1 in
	ride_test) bash "$scripts/ride_test.sh" 220 10 ;;
	play | editor | coast_ride) bash "$scripts/$1.sh" ;;
	ue_run) bash "$scripts/ue_run.sh" "$tmp/probe.py" "$tmp/ue_run.log" ;;
	kit_stills) bash "$scripts/kit_stills.sh" 640x360 ;;
	workout_delete_stills) bash "$scripts/workout_delete_stills.sh" ;;
	unlock_stills) bash "$scripts/unlock_stills.sh" ;;
	goal_stills) bash "$scripts/goal_stills.sh" ;;
	delete_stills | chart_stills)
		python3 - "$tmp/home/.cache/veloverse/world_gen/hub/roads.json" <<'PYEOF'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
p.parent.mkdir(parents=True, exist_ok=True)
titles = [
    "The Grand Tour", "Mainland Classic", "Vael & Frostholm Pass", "Greenwood Forest Loop",
    "Moor & Sea Cliffs", "Vael Alpine Loop", "Frostholm Snow Loop", "Harbor & Viaduct Loop",
]
p.write_text(json.dumps({"routes": [{"title": t, "xyz": [[0, 0, 10], [1000, 0, 20]]} for t in titles]}))
PYEOF
		bash "$scripts/$1.sh"
		;;
	ue_env) bash "$scripts/ue_env.sh" --isolate -- "$UE_ROOT/Engine/Binaries/Linux/UnrealEditor" ;;
	oc) python3 -c 'import sys; sys.path.insert(0, sys.argv[1]); import oc; oc.DIR = oc.DEFAULT_DIR; oc.require_library(); sys.exit(0)' "$scripts" &&
		"$UE_ROOT/Engine/Binaries/Linux/UnrealEditor" ;;
	esac
}
launchers=(ride_test play editor coast_ride ue_run kit_stills unlock_stills goal_stills delete_stills workout_delete_stills chart_stills ue_env oc)

# A script added later that starts Unreal has to be in the list, or go through one that is.
# shellcheck disable=SC2016 # $UE is matched as written in the scripts
while read -r script; do
	name=$(basename "${script%.*}")
	case " ${launchers[*]} " in
	*" $name "*) ;;
	*) [[ $name == build_trailer || $name == test_* ]] || { : >"$tmp/output" && fail "$name starts Unreal and is not tested here"; } ;;
	esac
done < <(grep -l -E 'Linux/UnrealEditor|\$UE/UnrealEditor' "$scripts"/*.sh "$scripts"/*.py)
grep -q 'ue_env.sh' "$scripts/build_trailer.py" || { : >"$tmp/output" && fail "build_trailer no longer starts Unreal through ue_env.sh"; }

for name in "${launchers[@]}"; do
	# Matching: straight in.
	echo mine >"$proj/Source/Ride.cpp"
	bash "$scripts/build_editor.sh" >/dev/null
	rm -f "$tmp/started"
	launch "$name" >"$tmp/output" 2>&1 || true # the stub takes no stills
	! grep -q 'ue_library' "$tmp/output" || fail "$name rebuilt a matching library"
	started mine "$name"

	# Another branch's: rebuilt, then started.
	other_built
	launch "$name" >"$tmp/output" 2>&1 || true
	says "was built by branch"
	says "($tmp/theirs)"
	says "($tmp/mine)"
	started mine "$name"

	# And can't be rebuilt: nothing starts.
	other_built
	if STUB_BUILD_FAILS=1 launch "$name" >"$tmp/output" 2>&1; then fail "$name succeeded"; fi
	says "not starting Unreal"
	says "($tmp/theirs)"
	sleep 0.3
	[ ! -e "$tmp/started" ] || fail "$name started on the other branch's library"
done

# A build that records nothing (an older branch's scripts) still doesn't match.
echo mine >"$proj/Source/Ride.cpp"
bash "$scripts/build_editor.sh" >/dev/null
echo newer-library >"$lib"
printf '%s\nabc\n' "$tmp/old" >"$proj/Intermediate/source_stamp"
run 1 python3 "$scripts/library_stamp.py" check "$proj"
says "($tmp/old)"
# A dry run only says it would.
rm -f "$tmp/started"
run 0 env OC_DRY_RUN=1 bash "$scripts/ride_test.sh" 220 10
says "would first rebuild"
[ "$(cat "$lib")" = newer-library ] && [ ! -e "$tmp/started" ] || fail "a dry run built or started something"
echo "library_stamp: ok"
