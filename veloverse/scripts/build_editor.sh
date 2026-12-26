#!/usr/bin/env bash
# Compiles the editor's C++ (VeloverseEditor) under a hard time limit, and prints the errors and
# the result. Run it inside vv. Usage: scripts/build_editor.sh [LIMIT_SECONDS] (default 900).
# To find compile errors without a job first, use syntax_check.sh (no link, so not instead of this).
# The log is /workspace/ue/build_editor.log. Exit 124 means it hit the limit and was stopped.
#
# -NoUBA: the build accelerator's local executor crashed clang (SIGSEGV in opendir), then spent
# 46 minutes symbolizing the crashes into a 270 MB log without failing (23 Nov). Without it, an
# overlay-only change compiles in about 10 s.
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
limit=${1:-900}
log=$UE_DIR/build_editor.log
# Waits for a closing editor, then names what holds the slot.
python3 "$here/editor_slot.py" || exit 1
# UnrealBuildTool writes under ~/.config/Epic; a worker's home can be read-only, so use the
# same private seeded home as ue_run.sh.
ue_private_home "$here" || exit 1
config_env=()
if [ -n "$ue_home" ]; then
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
	trap ue_home_release EXIT
fi
bash "$here/source_stamp.sh" "$UE_DIR"/Veloverse || exit 1
# Hashed before the build: an edit made while it runs then counts as not built.
source=$(python3 "$here/library_stamp.py" source "$UE_DIR"/Veloverse) || exit 1
rules=$(python3 -I "$here/syntax_check.py" --print-rules-hash "$UE_DIR"/Veloverse) || exit 1
start=$SECONDS
# setsid gives the build its own process group, so timeout's signal reaches dotnet and the
# compilers too.
(cd "$UE_ROOT" && timeout -k 30 "$limit" env "${config_env[@]}" setsid \
	Engine/Build/BatchFiles/Linux/Build.sh \
	VeloverseEditor Linux Development -project="$UE_DIR"/Veloverse/Veloverse.uproject -NoUBA) \
	>"$log" 2>&1
code=$?
if [ "$code" = 124 ] || [ "$code" = 137 ]; then
	pkill -u "$(id -u)" -x clang++
	echo "TIMEOUT after ${limit}s; the log's tail:"
	tail -c 1500 "$log"
	exit 124
fi
grep -a -E ' error|Result:' "$log" | head -20
if [ "$code" = 0 ]; then
	python3 "$here/library_stamp.py" record "$UE_DIR"/Veloverse "$source" || exit 1
	python3 -I "$here/syntax_check.py" --save-rules "$UE_DIR"/Veloverse "$rules" || exit 1
fi
echo "exit $code after $((SECONDS - start))s"
exit "$code"
