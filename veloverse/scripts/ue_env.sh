#!/usr/bin/env bash
# What every script that starts Unreal shares: no core dumps, the check that it runs inside vv,
# and the one choice of the shared derived data cache. Source it, or run it to start a command on
# that cache: scripts/ue_env.sh [--isolate] [--profile FILE] [--rides-dir DIR] [--] COMMAND [ARGS...]
# Callers run under their own "set -e", "-u" and "pipefail": everything here has to work under each.
#
# OC_DDC_MIN_MB is the size a cache needs to count as warm (default 4000). 0 also takes a cold or
# missing one, to build it. OC_UE_DIR replaces /workspace/ue, for tests.

# A game stopped by a time limit can crash on the way out, and its core dump takes about 20 GB.
ulimit -c 0

UE_DIR=${OC_UE_DIR:-/workspace/ue}
UE_SCRIPTS=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

# Call before starting the editor or game: the C++ library in $UE_DIR is shared by every worktree,
# so another branch may have built it since. Rebuilds it from this checkout's source (39 s when
# measured, a few minutes at worst) rather than failing: the build is needed either way, and a job
# that only stopped would queue again and could lose the same race. Fails when it can't. Call it
# before ue_private_home.
ue_library() {
	local proj=$UE_DIR/Veloverse why
	if [ "${VV_SANDBOX:-}" = 1 ]; then
		bash "$UE_SCRIPTS/chart_content.sh" copy "$UE_SCRIPTS/../Veloverse/Content/Charts" "$proj/Content/Charts" || return 1
	fi
	why=$(python3 "$UE_SCRIPTS/library_stamp.py" check "$proj") && return 0
	echo "ue_library: $why. Rebuilding it first (usually under 5 minutes)." >&2
	if bash "$UE_SCRIPTS/build_editor.sh" >&2 &&
		python3 "$UE_SCRIPTS/library_stamp.py" check "$proj" >/dev/null; then
		return 0
	fi
	echo "ue_library: not starting Unreal: $why, and the rebuild did not fix that (see above)." >&2
	return 1
}

# ue_require_vv SCRIPT [ARGS...]: exits at once, with the right command, outside vv.
ue_require_vv() {
	[ -n "${UE_ROOT:-}" ] && [ -d "$UE_DIR" ] && return 0
	local script=${1##*/} run=bash args=''
	shift
	[[ $script == *.py ]] && run=python3
	[ $# -eq 0 ] || args=" ${*@Q}"
	echo "$script: no $UE_DIR and engine here: it runs inside vv. From veloverse/:" >&2
	echo "  nix run --offline .#vv -- $run scripts/$script$args" >&2
	exit 2
}

# Whether the folder holds at least this many MB; stops counting once it does.
# find is not in a pipeline: awk stopping kills it with SIGPIPE, which pipefail would report.
ue_ddc_holds() {
	awk -v want="$2" '{ sum += $1; if (sum >= want * 1048576) { found = 1; exit } }
		END { exit !(found || want <= 0) }' < <(find "$1/" -type f -printf '%s\n' 2>/dev/null)
}

# Exports UE_LocalDataCachePath as the first writable, warm cache: the one asked for, or else
# /workspace/ddc and then the workers' persistent one under the real home (call this before HOME
# is replaced). Exits when there is none.
ue_ddc() {
	local asked shared dir cache min=${OC_DDC_MIN_MB:-4000} why=''
	# The engine reads either spelling; BaseEngine.ini's has hyphens.
	asked=${UE_LocalDataCachePath:-$(printenv UE-LocalDataCachePath || true)}
	shared=$(dirname -- "$UE_DIR")/ddc
	cache=${XDG_CACHE_HOME:-}
	[[ $cache == /* ]] || cache=$HOME/.cache
	cache=$cache/veloverse/unreal/ddc
	local dirs=("$shared" "$cache")
	[ -z "$asked" ] || [ "$asked" = "$shared" ] || dirs=("$asked")
	for dir in "${dirs[@]}"; do
		# Building a new cache: make the asked one, or the persistent one.
		if [ "$min" -le 0 ] && { [ "$dir" = "$asked" ] || [ "$dir" = "$cache" ]; }; then
			mkdir -p -- "$dir" 2>/dev/null || true # reported below
		fi
		if [ ! -d "$dir" ]; then
			why+=" $dir is missing;"
		elif [ ! -w "$dir" ]; then
			why+=" $dir is not writable;"
		elif ! ue_ddc_holds "$dir" "$min"; then
			why+=" $dir is cold (under $min MB);"
		else
			export UE_LocalDataCachePath="$dir"
			return 0
		fi
	done
	echo "ue_env: no writable warm derived data cache:${why%;}. OC_DDC_MIN_MB=0 builds a new one." >&2
	exit 1
}

# Gives Unreal a private writable HOME when ~/.config/Epic is read-only, or always when --isolate,
# --profile FILE, or --rides-dir DIR is given (populating .config/Veloverse/profile.json with a
# clean capture profile or the caller's own, and optionally copying ride files). Sets ue_home (empty
# when no private home was needed) and ue_home_fd (an open flock on $ue_home/.veloverse-lock
# inherited by child processes so concurrent launches never prune a live home, even across vv
# sandboxes or after the shell is killed). Call before replacing HOME.
ue_private_home() {
	ue_home=
	ue_home_fd=
	local dir=$1 isolate=0 profile='' rides='' extra=() need cache prune_fd rc=0
	shift
	while [ $# -gt 0 ]; do
		case $1 in
		--isolate) isolate=1 ;;
		--profile)
			[ $# -ge 2 ] || {
				echo "ue_private_home: --profile needs a file" >&2
				return 2
			}
			profile=$2
			isolate=1
			shift
			;;
		--rides-dir)
			[ $# -ge 2 ] || {
				echo "ue_private_home: --rides-dir needs a folder" >&2
				return 2
			}
			rides=$2
			isolate=1
			shift
			;;
		*)
			echo "ue_private_home: unknown option: $1" >&2
			return 2
			;;
		esac
		shift
	done
	if [ "$isolate" -eq 0 ]; then
		need=$(python3 "$dir/ue_config.py" --check) || return 1
		[ "$need" = 1 ] || return 0
	else
		extra+=(--isolate)
		[ -z "$profile" ] || extra+=(--profile "$profile")
		[ -z "$rides" ] || extra+=(--rides-dir "$rides")
	fi
	cache=${XDG_CACHE_HOME:-}
	[[ $cache == /* ]] || cache=$HOME/.cache
	cache=$cache/veloverse/unreal
	mkdir -p -- "$cache" || return 1
	# Hold .prune.lock across creation/pruning and acquiring the new home's lock so no concurrent
	# launch can see the new home unlocked and delete it.
	exec {prune_fd}>>"$cache/.prune.lock" || return 1
	flock -x "$prune_fd" || {
		exec {prune_fd}>&-
		return 1
	}
	ue_home=$(python3 "$dir/ue_config.py" --prune-locked "${extra[@]}") || rc=$?
	if [ "$rc" -eq 0 ] && [ -n "$ue_home" ]; then
		if ! { exec {ue_home_fd}>>"$ue_home/.veloverse-lock" && flock -x -n "$ue_home_fd"; }; then
			rc=1
			if [ -n "$ue_home_fd" ]; then
				{ exec {ue_home_fd}>&-; } 2>/dev/null || true
				ue_home_fd=
			fi
			rm -rf -- "$ue_home"
			ue_home=
		fi
	fi
	exec {prune_fd}>&-
	return "$rc"
}

# Removes the private home created by ue_private_home and releases its lock. Safe to call when no
# private home was created, and under set -e / -u / pipefail.
ue_home_release() {
	if [ -n "${ue_home:-}" ]; then
		rm -rf -- "$ue_home" || true
		ue_home=
	fi
	if [ -n "${ue_home_fd:-}" ]; then
		{ exec {ue_home_fd}>&-; } 2>/dev/null || true
		ue_home_fd=
	fi
}

# Resolves a map id (e.g. harbour_isle) or /Game/... level path via OC_MAP (default L_World).
oc_map_level() {
	local val=${1:-${OC_MAP:-}}
	if [ -z "$val" ]; then
		echo /Game/World/L_World
		return 0
	fi
	if [[ $val == /Game/* ]]; then
		echo "${val%%.*}"
		return 0
	fi
	local here
	here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || return 1
	python3 "$here/oc_map.py" "$val"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
	isolate_args=()
	while [ $# -gt 0 ]; do
		case $1 in
		--isolate)
			isolate_args+=(--isolate)
			shift
			;;
		--profile)
			[ $# -ge 2 ] || {
				echo "ue_env: --profile needs a file" >&2
				exit 2
			}
			isolate_args+=(--profile "$2")
			shift 2
			;;
		--rides-dir)
			[ $# -ge 2 ] || {
				echo "ue_env: --rides-dir needs a folder" >&2
				exit 2
			}
			isolate_args+=(--rides-dir "$2")
			shift 2
			;;
		--)
			shift
			break
			;;
		*) break ;;
		esac
	done
	ue_ddc
	# A command that is itself Unreal (build_trailer.py's captures).
	if [[ ${1##*/} == UnrealEditor* ]]; then ue_library || exit 1; fi
	if [ ${#isolate_args[@]} -gt 0 ]; then
		ue_private_home "$UE_SCRIPTS" "${isolate_args[@]}" || exit 1
		child=
		# shellcheck disable=SC2329 # called by traps
		stop_isolated() {
			[ -z "$child" ] || kill -TERM "$child" 2>/dev/null || true
			[ -z "$child" ] || wait "$child" 2>/dev/null || true
			ue_home_release
		}
		trap stop_isolated EXIT
		trap 'exit 143' TERM
		trap 'exit 130' INT
		trap 'exit 129' HUP
		env HOME="$ue_home" XDG_CONFIG_HOME="$ue_home/.config" "$@" &
		child=$!
		wait "$child"
		rc=$?
		child=
		exit "$rc"
	fi
	exec "$@"
fi
