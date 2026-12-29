#!/usr/bin/env bash
# Builds a stable release binary of the native Linux client and installs it as
# `kanban-desktop` (plus a `.desktop` launcher) WITHOUT modifying
# `~/.local/bin/kanban` or `~/.local/bin/kanban-server`.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
desktop_template="$script_dir/kanban-desktop.desktop.in"

bin_dir="${KANBAN_BIN_DIR:-$HOME/.local/bin}"
data_home="${XDG_DATA_HOME:-$HOME/.local/share}"
app_name="kanban-desktop"
build_mode="cargo"
install_desktop="1"
mode="install"
gc_root="$data_home/agentic-kanban/native-desktop-result"

usage() {
	cat >&2 <<EOF
Usage: $0 [options]

Builds agentic-kanban-native in release mode and installs it alongside (never
replacing) the existing \`kanban\` CLI / \`kanban-server\` binary.

Options:
  --bin-dir <dir>   Target binary directory (default: \$KANBAN_BIN_DIR or ~/.local/bin)
  --name <name>     Installed binary and .desktop basename (default: kanban-desktop)
  --nix             Build via \`nix build ./native/linux\` with a GC root instead of cargo
  --no-desktop      Skip installing the .desktop launcher entry
  --uninstall       Remove the installed binary, GC root (if any), and .desktop entry
  -h, --help        Show this help message
EOF
	exit 2
}

orig_args=("$@")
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
	--name)
		[ "$#" -ge 2 ] || usage
		app_name="$2"
		shift 2
		;;
	--name=*)
		app_name="${1#--name=}"
		shift
		;;
	--nix)
		build_mode="nix"
		shift
		;;
	--no-desktop)
		install_desktop="0"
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

case "$app_name" in
"" | */* | "." | "..")
	echo "Invalid --name: $app_name" >&2
	exit 2
	;;
kanban | kanban-server)
	echo "Refusing to install as '$app_name' (reserved for the CLI / Go server)." >&2
	exit 2
	;;
esac

target_bin="$bin_dir/$app_name"
desktop_entry="$data_home/applications/$app_name.desktop"

# Escapes a path for a quoted argument in a .desktop Exec line: the quoting
# rule's backslash, then the string rule's, then field codes.
desktop_exec_arg() {
	printf '%s' "$1" | sed -e 's/[\\"`$]/\\&/g' -e 's/\\/\\\\/g' -e 's/%/%%/g'
}

refresh_launcher() {
	if command -v update-desktop-database >/dev/null 2>&1; then
		update-desktop-database "$(dirname "$desktop_entry")" || true
	fi
}

uninstall_app() {
	rm -f "$target_bin"
	if [ -L "$gc_root" ]; then
		rm -f "$gc_root"
	fi
	if [ "$install_desktop" = "1" ]; then
		rm -f "$desktop_entry"
		refresh_launcher
	fi
	echo "Uninstalled $app_name (left $bin_dir/kanban and $bin_dir/kanban-server untouched)."
}

install_app() {
	if [ "$build_mode" = "cargo" ] && ! command -v cargo >/dev/null 2>&1; then
		if [ "${KANBAN_INSTALL_IN_NIX_SHELL:-0}" != "1" ] && command -v nix >/dev/null 2>&1; then
			exec env KANBAN_INSTALL_IN_NIX_SHELL=1 \
				nix develop "$script_dir" --command "$script_dir/install.sh" "${orig_args[@]}"
		fi
		echo "install.sh requires cargo (or pass --nix)." >&2
		exit 1
	fi

	mkdir -p "$bin_dir"
	local built_bin
	if [ "$build_mode" = "nix" ]; then
		command -v nix >/dev/null 2>&1 || {
			echo "--nix requires Nix." >&2
			exit 1
		}
		mkdir -p "$(dirname "$gc_root")"
		nix build "$script_dir" --out-link "$gc_root"
		built_bin="$gc_root/bin/agentic-kanban-native"
		ln -sfn "$built_bin" "$target_bin.new"
		mv -f "$target_bin.new" "$target_bin"
	else
		(
			cd "$script_dir"
			cargo build --release --locked
		)
		built_bin="${CARGO_TARGET_DIR:-$script_dir/target}/release/agentic-kanban-native"
		if [ ! -x "$built_bin" ]; then
			echo "Expected release binary not found: $built_bin" >&2
			exit 1
		fi
		# Copy-then-rename keeps any already-running desktop window intact.
		install -m 755 "$built_bin" "$target_bin.new"
		mv -f "$target_bin.new" "$target_bin"
	fi

	if [ "$install_desktop" = "1" ]; then
		if [ ! -f "$desktop_template" ]; then
			echo "Desktop template not found: $desktop_template" >&2
			exit 1
		fi
		mkdir -p "$(dirname "$desktop_entry")"
		local escaped_exec line
		escaped_exec="\"$(desktop_exec_arg "$target_bin")\""
		shopt -u patsub_replacement 2>/dev/null || true
		while IFS= read -r line || [ -n "$line" ]; do
			line="${line//@EXEC@/$escaped_exec}"
			line="${line//@TRY_EXEC@/$target_bin}"
			printf '%s\n' "$line"
		done <"$desktop_template" >"$desktop_entry.new"
		mv -f "$desktop_entry.new" "$desktop_entry"
		refresh_launcher
	fi

	echo "Installed $target_bin (release build)."
	if [ "$install_desktop" = "1" ]; then
		echo "Installed desktop entry: $desktop_entry"
	fi
	echo "Left $bin_dir/kanban and $bin_dir/kanban-server untouched."

	case ":$PATH:" in
	*":$bin_dir:"*) ;;
	*) echo "Add $bin_dir to your PATH to run $app_name from a shell." ;;
	esac
}

case "$mode" in
install) install_app ;;
uninstall) uninstall_app ;;
esac
