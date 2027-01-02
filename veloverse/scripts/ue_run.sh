#!/usr/bin/env bash
# Runs one of our Python scripts in the editor commandlet, passing every OC_* variable. Run it
# inside vv (the repo's flake), which sets UE_ROOT.
# Usage: scripts/ue_run.sh SCRIPT.py LOG
set -u
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
# SCRIPT is relative to scripts/, or absolute (a read-only probe in out/qa).
script="$1"
[[ $script == /* ]] || script="$UE_DIR/scripts/$script"
# StaticMeshEditorSubsystem is None in the -run=pythonscript commandlet; refuse before DDC,
# library rebuild, or Unreal start when the script uses it without OC_EDITOR=1.
if [ -z "${OC_EDITOR:-}" ] && [ -r "$script" ]; then
	if python3 - "$script" <<'PY'
import ast
import sys

try:
    with open(sys.argv[1], encoding="utf-8", errors="replace") as f:
        tree = ast.parse(f.read(), sys.argv[1])
except SyntaxError:
    sys.exit(1)
doc_ids = set()
for node in ast.walk(tree):
    if (
        isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef))
        and node.body
        and isinstance(node.body[0], ast.Expr)
        and isinstance(node.body[0].value, ast.Constant)
        and isinstance(node.body[0].value.value, str)
    ):
        doc_ids.add(id(node.body[0].value))
for node in ast.walk(tree):
    if isinstance(node, ast.Attribute) and node.attr == "StaticMeshEditorSubsystem":
        sys.exit(0)
    if isinstance(node, ast.Name) and node.id == "StaticMeshEditorSubsystem":
        sys.exit(0)
    if (
        isinstance(node, ast.Constant)
        and node.value == "StaticMeshEditorSubsystem"
        and id(node) not in doc_ids
    ):
        sys.exit(0)
sys.exit(1)
PY
	then
		echo "ue_run: $script uses StaticMeshEditorSubsystem, which is None in the commandlet; rerun with OC_EDITOR=1" >&2
		exit 2
	fi
fi
ue_ddc
ue_library || exit 1
UE=$UE_ROOT/Engine/Binaries/Linux
PROJECT=$UE_DIR/Veloverse/Veloverse.uproject
vars=()
while IFS='=' read -r name _; do vars+=("$name=${!name}"); done < <(env | grep '^OC_')
# OC_EDITOR=1 runs the script in the whole editor, rendering offscreen, rather than the commandlet:
# a landscape's material permutations and grass maps are only made where there is a renderer. The
# script should end with unreal.SystemLibrary.quit_editor().
if [ -n "${OC_EDITOR:-}" ]; then
	run=("$UE/UnrealEditor" "$PROJECT" -RenderOffscreen -ExecutePythonScript="$script")
else
	run=("$UE/UnrealEditor-Cmd" "$PROJECT" -run=pythonscript -script="$script")
fi
# OC_UE_ARGS adds Unreal options, split on spaces, e.g. a cap on shader compilers where memory is
# short: -ini:Engine:[DevOptions.Shaders]:PercentageUnusedShaderCompilingThreads=83
read -r -a extra <<<"${OC_UE_ARGS:-}"
run+=("${extra[@]}")
# OC_START_MAP opens that level instead of the project's startup map (the coast town, which
# builds its meshes and textures for minutes on every start).
if [ -n "${OC_START_MAP:-}" ]; then
	run+=("-ini:Engine:[/Script/EngineSettings.GameMapsSettings]:EditorStartupMap=$OC_START_MAP")
fi
# UE on Linux reads $HOME/.config/Epic, even when XDG_CONFIG_HOME is set.
ue_private_home "$here" || exit 1
first_log=
# shellcheck disable=SC2329 # run by the EXIT trap
cleanup() {
	[ -z "$first_log" ] || rm -f -- "$first_log"
	[ -z "${ue_home:-}" ] || ue_home_release
}
trap cleanup EXIT
config_env=()
if [[ -n $ue_home ]]; then
	echo "ue_run: using a private writable Epic config at $ue_home/.config/Epic"
	config_env=("HOME=$ue_home" "XDG_CONFIG_HOME=$ue_home/.config")
fi
default_done_marker() {
	case "$(basename -- "$1")" in
	import_jade_falls.py | jade_test_level.py) echo "JADE done" ;;
	road_probe.py) echo "PROBE done:" ;;
	rebuild_rain_mats.py) echo "RAIN_MATS done" ;;
	rebuild_night_mats.py) echo "NIGHT_MATS done" ;;
	instance_flags.py) echo "OC instance flags: ok" ;;
	*) echo "" ;;
	esac
}
done_marker=${OC_DONE_MARKER-$(default_done_marker "$script")}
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
exit_grace_s=${OC_EXIT_GRACE:-15}
save_grace_s=${OC_SAVE_GRACE:-60}
kill_grace_s=${OC_KILL_GRACE:-10}
exit_grace_ms=$(duration_ms "$exit_grace_s") || exit_grace_ms=15000
save_grace_ms=$(duration_ms "$save_grace_s") || save_grace_ms=60000
kill_grace_ms=$(duration_ms "$kill_grace_s") || kill_grace_ms=10000
now_ms() {
	date +%s%3N
}
read_exit_state() {
	local log=$1 marker=$2 out pair
	st_exits=0 st_reports=0 st_marker=0 st_pyerr=0 st_saves=0 st_teardown=0 st_sdl_crash=0
	out=$(python3 "$here/vulkan_recovery.py" editor-exit-state "$log" --marker "$marker" 2>/dev/null) || return 1
	for pair in $out; do
		case $pair in
		exits=*) st_exits=${pair#*=} ;;
		reports=*) st_reports=${pair#*=} ;;
		marker=*) st_marker=${pair#*=} ;;
		pyerr=*) st_pyerr=${pair#*=} ;;
		saves=*) st_saves=${pair#*=} ;;
		teardown=*) st_teardown=${pair#*=} ;;
		sdl_crash=*) st_sdl_crash=${pair#*=} ;;
		esac
	done
}
stop_pid_graceful() {
	local pid=$1 term_msg=$2 kill_msg=$3 start
	kill -0 "$pid" 2>/dev/null || return 0
	[ -z "$term_msg" ] || echo "$term_msg" >&2
	kill -TERM "$pid" 2>/dev/null || return 0
	start=$(now_ms)
	while kill -0 "$pid" 2>/dev/null; do
		if [ $(($(now_ms) - start)) -ge "$kill_grace_ms" ]; then
			[ -z "$kill_msg" ] || echo "$kill_msg" >&2
			kill -KILL "$pid" 2>/dev/null || true
			break
		fi
		sleep 0.2 &
		wait $! || true
	done
}
stopped_after_done=0
run_once() {
	local log=$1
	stopped_after_done=0
	# shellcheck disable=SC2024 # the log redirect is meant to run as the calling user
	env "${config_env[@]}" "${vars[@]}" \
		"${run[@]}" -unattended -nosplash -stdout -FullStdOutLogOutput >"$log" 2>&1 </dev/null &
	editor=$!
	# The editor can crash tearing down ("double free or corruption") or hang after its script's
	# success marker, holding its memory. With a success marker (and no Python error), stop it
	# after a short grace period without cutting off active LogSavePackage writes. Without a
	# marker, keep the 65 s / 125 s teardown-hang limit. A TERM reaches only this run's editor pid.
	trap 'kill "$editor" 2>/dev/null' TERM INT
	local exited=0 last_size=-1 size=0 marker_seen_at=0 last_progress_ms=0 last_saves=0 real_exit_seen=0 wait_ms poll_s=5
	if [ -n "$done_marker" ] && [ "$exit_grace_ms" -lt 5000 ]; then
		poll_s=0.5
	elif [ -n "$done_marker" ]; then
		poll_s=1
	fi
	while kill -0 "$editor" 2>/dev/null; do
		size=$(stat -c %s "$log" 2>/dev/null || echo 0)
		if [ "$size" != "$last_size" ]; then
			last_size=$size
			read_exit_state "$log" "$done_marker" || true
		fi
		local now
		now=$(now_ms)
		if [ -n "$done_marker" ] && [ "$st_marker" -eq 1 ] && [ "$st_pyerr" -eq 0 ]; then
			if [ "$marker_seen_at" -eq 0 ]; then
				marker_seen_at=$now
				last_progress_ms=$now
				last_saves=$st_saves
			fi
			if [ "$st_saves" -gt "$last_saves" ]; then
				last_saves=$st_saves
				last_progress_ms=$now
			fi
			if [ "$st_exits" -gt "$st_reports" ] && [ "$real_exit_seen" -eq 0 ]; then
				real_exit_seen=1
				last_progress_ms=$now
			fi
			if [ "$st_exits" -le "$st_reports" ] && [ "$st_saves" -gt 0 ]; then
				wait_ms=$save_grace_ms
			else
				wait_ms=$exit_grace_ms
			fi
			if [ $((now - last_progress_ms)) -ge "$wait_ms" ]; then
				# Re-read unconditionally so a late Python error or save line is never missed.
				read_exit_state "$log" "$done_marker" || true
				if [ "$st_pyerr" -eq 1 ]; then
					:
				elif [ "$st_saves" -gt "$last_saves" ]; then
					last_saves=$st_saves
					last_progress_ms=$(now_ms)
				else
					stopped_after_done=1
					stop_pid_graceful "$editor" \
						"ue_run: editor hung after success marker '$done_marker'; stopping it" \
						"ue_run: editor ignored TERM; killing it"
					break
				fi
			fi
		elif [ "$st_exits" -gt "$st_reports" ] || [ "$st_teardown" -eq 1 ]; then
			exited=$((exited + 1))
			# Keep ~65 s / ~125 s when polling every 5 s, or scale when polling faster.
			local term_ticks=13 kill_ticks=25
			if [ "$poll_s" != 5 ]; then
				term_ticks=$(awk -v p="$poll_s" 'BEGIN { printf "%.0f\n", 65 / p }')
				kill_ticks=$(awk -v p="$poll_s" 'BEGIN { printf "%.0f\n", 125 / p }')
			fi
			[ "$exited" -eq "$term_ticks" ] && echo "ue_run: editor hung after exiting; stopping it" && kill "$editor"
			[ "$exited" -eq "$kill_ticks" ] && echo "ue_run: editor ignored TERM; killing it" && kill -KILL "$editor"
		fi
		sleep "$poll_s" &
		wait $! || true
	done
	wait "$editor"
}
attempt=1
retried=0
first_status=0
while true; do
	run_once "$2"
	status=$?
	read_exit_state "$2" "$done_marker" || true
	if [ "$st_pyerr" -eq 1 ]; then
		echo "ue_run: Python error logged in $2; failing run" >&2
		[ "$status" -ne 0 ] || status=1
	elif [ -n "$done_marker" ]; then
		if [ "$st_marker" -eq 1 ]; then
			if [ "$status" -ne 0 ]; then
				echo "ue_run: WARNING: editor exited $status after success marker '$done_marker' with no Python error; treating as success" >&2
				status=0
			elif [ "$stopped_after_done" -eq 1 ]; then
				echo "ue_run: WARNING: editor hung after success marker '$done_marker' and was stopped; treating as success" >&2
			fi
		elif [ "$status" -eq 0 ]; then
			echo "ue_run: editor exited 0 without success marker '$done_marker' in $2; failing run" >&2
			status=1
		fi
	elif [ "$status" -ne 0 ] && [ "$st_sdl_crash" -eq 1 ]; then
		echo "ue_run: Signal 11 during SDL teardown after clean exit (status $status); treating as success" >&2
		status=0
	fi
	if [ "$status" -ne 0 ] && [ "$st_pyerr" -eq 0 ] && python3 "$here/vulkan_recovery.py" is-device-lost "$2"; then
		if [ "${OC_RETRY_DEVICE_LOST:-0}" = 1 ] && [ "$attempt" -eq 1 ]; then
			retried=1
			first_status=$status
			first_log=$(mktemp)
			python3 "$here/vulkan_recovery.py" is-device-lost --print "$2" >"$first_log" || true
			echo "ue_run: Vulkan device lost (vkQueueSubmit VkResult=-4) in $2 (exit $status); retrying once" >&2
			attempt=2
			continue
		fi
		if [ "$retried" -eq 1 ]; then
			echo "ue_run: retry also died with Vulkan device lost (exit $status); not retrying again" >&2
		else
			echo "ue_run: Vulkan device lost (vkQueueSubmit VkResult=-4) in $2 (exit $status); not retrying (set OC_RETRY_DEVICE_LOST=1 only for scripts safe to repeat)" >&2
		fi
	fi
	break
done
if [ "$retried" -eq 1 ] && [ -n "$first_log" ] && [ -f "$first_log" ]; then
	merged=$(mktemp)
	{
		echo "ue_run: attempt 1 died with Vulkan device lost (exit $first_status); retried once"
		cat "$first_log"
		echo "ue_run: === attempt 2 ==="
		cat "$2"
	} >"$merged"
	mv -f -- "$merged" "$2"
	rm -f -- "$first_log"
	first_log=
fi
grep -E "LogPython|Error" "$2" | grep -v -E "Deprecation|LogPython: (Warning|Display)" | cut -c30- | tail -"${OC_TAIL:-40}"
exit "$status"
