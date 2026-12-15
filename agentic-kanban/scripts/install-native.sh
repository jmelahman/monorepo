#!/usr/bin/env bash
# Builds and installs the native Linux client (agentic-kanban-native) together
# with the `kanban` dispatcher so:
#   - `kanban` / `kanban --server <url>` launches agentic-kanban-native
#   - `kanban <subcmd>` execs kanban-server
#
# An existing Go `kanban` binary in the target bin dir is migrated to
# `kanban-server` atomically (safe even while `kanban serve` is running).
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")/.." && pwd)"
dispatcher_src="$repo_root/native/linux/bin/kanban"

bin_dir="${KANBAN_BIN_DIR:-$HOME/.local/bin}"
data_dir="${XDG_DATA_HOME:-$HOME/.local/share}/agentic-kanban"
gc_root="$data_dir/native-result"
native_bin_override=""
mode="install"

usage() {
	cat >&2 <<EOF
Usage: $0 [options]

Options:
  --bin-dir <dir>       Install binaries into <dir> (default: \$KANBAN_BIN_DIR or ~/.local/bin)
  --native-bin <path>   Skip nix build and symlink agentic-kanban-native to <path>
  --uninstall           Remove the dispatcher/native symlink and restore kanban-server -> kanban
  -h, --help            Show this help message
EOF
	exit 2
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--bin-dir)
		[ "$#" -ge 2 ] || usage
		bin_dir="$2"
		shift 2
		;;
	--bin-dir=*)
		bin_dir="${1#--bin-dir=}"
		shift
		;;
	--native-bin)
		[ "$#" -ge 2 ] || usage
		native_bin_override="$2"
		shift 2
		;;
	--native-bin=*)
		native_bin_override="${1#--native-bin=}"
		shift
		;;
	--uninstall)
		mode="uninstall"
		shift
		;;
	-h | --help)
		usage
		;;
	*)
		usage
		;;
	esac
done

kanban_path="$bin_dir/kanban"
server_path="$bin_dir/kanban-server"
native_path="$bin_dir/agentic-kanban-native"

is_dispatcher() {
	local target="$1"
	[ -f "$target" ] && grep -q '^# kanban dispatcher:' "$target" 2>/dev/null
}

uninstall_native() {
	if [ -L "$native_path" ]; then
		rm -f "$native_path"
	fi
	if [ -L "$gc_root" ]; then
		rm -f "$gc_root"
	fi

	if is_dispatcher "$kanban_path"; then
		if [ -e "$server_path" ]; then
			mv -f "$server_path" "$kanban_path"
			echo "Restored $kanban_path from $server_path."
		else
			rm -f "$kanban_path"
			echo "Removed dispatcher $kanban_path."
		fi
	fi

	echo "Uninstalled native Linux kanban launcher."
}

install_native() {
	if [ ! -f "$dispatcher_src" ]; then
		echo "Dispatcher script not found: $dispatcher_src" >&2
		exit 1
	fi

	mkdir -p "$bin_dir"

	# 1. Resolve or build agentic-kanban-native.
	local built_native
	if [ -n "$native_bin_override" ]; then
		if [ ! -x "$native_bin_override" ]; then
			echo "Native binary is not executable: $native_bin_override" >&2
			exit 1
		fi
		built_native="$(readlink -f "$native_bin_override")"
	else
		command -v nix >/dev/null || {
			echo "This installer needs Nix (or pass --native-bin <path>)." >&2
			exit 1
		}
		mkdir -p "$data_dir"
		nix build "$repo_root/native/linux" --out-link "$gc_root"
		built_native="$gc_root/bin/agentic-kanban-native"
	fi

	# 2. Migrate an existing Go `kanban` binary to `kanban-server` atomically.
	# Copy-then-rename keeps any running `kanban serve` process intact.
	if [ -e "$kanban_path" ] && ! is_dispatcher "$kanban_path"; then
		if [ -e "$server_path" ]; then
			echo "Both $kanban_path (non-dispatcher) and $server_path exist; refusing to overwrite $server_path." >&2
			exit 1
		fi
		cp -p "$kanban_path" "$server_path.new"
		mv -f "$server_path.new" "$server_path"
		echo "Migrated existing kanban binary to $server_path."
	elif [ ! -e "$server_path" ] && ! command -v kanban-server >/dev/null 2>&1; then
		echo "Warning: $server_path does not exist yet; install the Go kanban binary as $server_path for CLI/server subcommands." >&2
	fi

	# 3. Link agentic-kanban-native and atomically install the dispatcher.
	ln -sfn "$built_native" "$native_path"

	install -m 755 "$dispatcher_src" "$kanban_path.new"
	mv -f "$kanban_path.new" "$kanban_path"

	echo "Installed:"
	echo "  $kanban_path -> dispatcher"
	echo "  $native_path -> $built_native"
	if [ -e "$server_path" ]; then
		echo "  $server_path (CLI/server)"
	fi

	case ":$PATH:" in
	*":$bin_dir:"*) ;;
	*) echo "Add $bin_dir to your PATH to run kanban from a shell." ;;
	esac
}

case "$mode" in
install) install_native ;;
uninstall) uninstall_native ;;
esac
