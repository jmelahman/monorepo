#!/usr/bin/env bash
# Builds a stable release binary of the native Linux client and installs it as
# `kanban-desktop` (plus a `.desktop` launcher) WITHOUT modifying
# `~/.local/bin/kanban` or `~/.local/bin/kanban-server`.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd -P)"
desktop_template="$script_dir/kanban-desktop.desktop.in"

bin_dir="${KANBAN_BIN_DIR:-$HOME/.local/bin}"
data_home="${XDG_DATA_HOME:-$HOME/.local/share}"
app_name="kanban-desktop"
build_mode="cargo"
install_desktop="1"
mode="install"
owner_tag="agentic-kanban-native-install"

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
  --uninstall       Remove only a binary/launcher installed by this script
  -h, --help        Show this help message
EOF
	exit 2
}

has_control_chars() {
	local val="$1"
	LC_ALL=C grep -q '[[:cntrl:]]' <<<"$val"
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

if [ -z "$app_name" ] || has_control_chars "$app_name"; then
	echo "Invalid --name (empty or contains control characters)." >&2
	exit 2
fi
case "$app_name" in
*/* | "." | "..")
	echo "Invalid --name: $app_name" >&2
	exit 2
	;;
kanban | kanban-server)
	echo "Refusing to install as '$app_name' (reserved for the CLI / Go server)." >&2
	exit 2
	;;
esac

if [ -z "$bin_dir" ] || has_control_chars "$bin_dir"; then
	echo "Invalid --bin-dir (empty or contains control characters)." >&2
	exit 2
fi

normalize_abs_dir() {
	local dir="$1" create="$2"
	if [ "$create" = "1" ]; then
		mkdir -p "$dir"
	fi
	if [ -d "$dir" ]; then
		(cd -- "$dir" && pwd -P)
	elif command -v realpath >/dev/null 2>&1; then
		realpath -m -- "$dir"
	else
		case "$dir" in
		/*) printf '%s\n' "${dir%/}" ;;
		*) printf '%s/%s\n' "$(pwd -P)" "${dir%/}" ;;
		esac
	fi
}

# Escapes a path for a quoted argument in a .desktop Exec line: the quoting
# rule's backslash, then the string rule's, then field codes.
desktop_exec_arg() {
	printf '%s' "$1" | sed -e 's/[\\"`$]/\\&/g' -e 's/\\/\\\\/g' -e 's/%/%%/g'
}

# Escapes a path for a .desktop TryExec string value.
desktop_string_value() {
	printf '%s' "$1" | sed -e 's/\\/\\\\/g'
}

file_sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum -- "$1" | awk '{print $1}'
	else
		cksum -- "$1" | awk '{print $1 "-" $2}'
	fi
}

refresh_launcher() {
	if command -v update-desktop-database >/dev/null 2>&1; then
		update-desktop-database "$(dirname "$1")" || true
	fi
}

tmp_files=()
cleanup() {
	local f
	for f in "${tmp_files[@]:-}"; do
		if [ -n "$f" ]; then
			rm -f "$f"
		fi
	done
}
trap cleanup EXIT

read_meta() {
	local path="$1"
	meta_owner=""
	meta_name=""
	meta_bin_path=""
	meta_bin_mode=""
	meta_gc_root=""
	meta_nix_target=""
	meta_bin_sha256=""
	meta_desktop_entry=""
	[ -f "$path" ] && [ ! -L "$path" ] || return 1
	while IFS='=' read -r k v; do
		case "$k" in
		owner) meta_owner="$v" ;;
		name) meta_name="$v" ;;
		bin_path) meta_bin_path="$v" ;;
		bin_mode) meta_bin_mode="$v" ;;
		gc_root) meta_gc_root="$v" ;;
		nix_target) meta_nix_target="$v" ;;
		bin_sha256) meta_bin_sha256="$v" ;;
		desktop_entry) meta_desktop_entry="$v" ;;
		esac
	done <"$path"
	[ "$meta_owner" = "$owner_tag" ] && [ "$meta_name" = "$app_name" ]
}

meta_dir="$data_home/agentic-kanban/installs"
meta_file="$meta_dir/$app_name.meta"
gc_root="$data_home/agentic-kanban/native-desktop-$app_name-result"

uninstall_app() {
	local abs_bin_dir target_bin desktop_entry
	abs_bin_dir="$(normalize_abs_dir "$bin_dir" 0)"
	target_bin="$abs_bin_dir/$app_name"

	if ! read_meta "$meta_file"; then
		echo "Refusing to uninstall '$app_name': no matching install metadata at $meta_file." >&2
		exit 1
	fi
	if [ "$meta_bin_path" != "$target_bin" ]; then
		echo "Refusing to uninstall '$target_bin': metadata records '$meta_bin_path'." >&2
		exit 1
	fi

	if [ -e "$target_bin" ] || [ -L "$target_bin" ]; then
		if [ "$meta_bin_mode" = "nix" ]; then
			if [ ! -L "$target_bin" ] || [ "$(readlink "$target_bin")" != "$meta_nix_target" ]; then
				echo "Refusing to remove '$target_bin': symlink target does not match installed release." >&2
				exit 1
			fi
		else
			if [ -L "$target_bin" ] || [ ! -f "$target_bin" ]; then
				echo "Refusing to remove '$target_bin': file type does not match installed release." >&2
				exit 1
			fi
			local actual_hash
			actual_hash="$(file_sha256 "$target_bin")"
			if [ -z "$meta_bin_sha256" ] || [ "$actual_hash" != "$meta_bin_sha256" ]; then
				echo "Refusing to remove '$target_bin': checksum does not match installed release." >&2
				exit 1
			fi
		fi
		rm -f "$target_bin"
	fi

	if [ -n "$meta_gc_root" ] && [ -L "$meta_gc_root" ]; then
		rm -f "$meta_gc_root"
	fi

	desktop_entry="$meta_desktop_entry"
	if [ "$install_desktop" = "1" ] && [ -n "$desktop_entry" ] && [ -f "$desktop_entry" ] && [ ! -L "$desktop_entry" ]; then
		if ! grep -qx 'X-Kanban-Installer=agentic-kanban-native' "$desktop_entry"; then
			echo "Refusing to remove '$desktop_entry': missing installer ownership marker." >&2
			exit 1
		fi
		rm -f "$desktop_entry"
		refresh_launcher "$desktop_entry"
	fi

	rm -f "$meta_file"
	echo "Uninstalled $app_name (left $abs_bin_dir/kanban and $abs_bin_dir/kanban-server untouched)."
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

	local abs_bin_dir target_bin desktop_entry=""
	abs_bin_dir="$(normalize_abs_dir "$bin_dir" 1)"
	target_bin="$abs_bin_dir/$app_name"

	# Refuse to overwrite an unrelated binary or launcher without matching metadata.
	if [ -e "$target_bin" ] || [ -L "$target_bin" ]; then
		if ! read_meta "$meta_file" || [ "$meta_bin_path" != "$target_bin" ]; then
			echo "Refusing to overwrite existing '$target_bin' (not owned by $owner_tag)." >&2
			exit 1
		fi
	fi
	if [ "$install_desktop" = "1" ]; then
		desktop_entry="$data_home/applications/$app_name.desktop"
		if [ -e "$desktop_entry" ] || [ -L "$desktop_entry" ]; then
			if [ -L "$desktop_entry" ] || ! grep -qx 'X-Kanban-Installer=agentic-kanban-native' "$desktop_entry"; then
				echo "Refusing to overwrite existing '$desktop_entry' (not owned by $owner_tag)." >&2
				exit 1
			fi
		fi
	fi

	local built_bin tmp_bin nix_target="" bin_sha256=""
	if [ "$build_mode" = "nix" ]; then
		command -v nix >/dev/null 2>&1 || {
			echo "--nix requires Nix." >&2
			exit 1
		}
		mkdir -p "$(dirname "$gc_root")"
		nix build "$script_dir" --out-link "$gc_root"
		built_bin="$gc_root/bin/agentic-kanban-native"
		nix_target="$built_bin"
		tmp_bin="$(mktemp "$target_bin.XXXXXX")"
		tmp_files+=("$tmp_bin")
		ln -sfn "$built_bin" "$tmp_bin"
		mv -Tf "$tmp_bin" "$target_bin"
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
		# Copy to a unique same-dir temp file then rename so running windows stay intact.
		tmp_bin="$(mktemp "$target_bin.XXXXXX")"
		tmp_files+=("$tmp_bin")
		install -m 755 "$built_bin" "$tmp_bin"
		bin_sha256="$(file_sha256 "$tmp_bin")"
		mv -Tf "$tmp_bin" "$target_bin"
	fi

	if [ "$install_desktop" = "1" ]; then
		if [ ! -f "$desktop_template" ]; then
			echo "Desktop template not found: $desktop_template" >&2
			exit 1
		fi
		mkdir -p "$(dirname "$desktop_entry")"
		local escaped_exec escaped_try_exec tmp_desktop line
		escaped_exec="\"$(desktop_exec_arg "$target_bin")\""
		escaped_try_exec="$(desktop_string_value "$target_bin")"
		tmp_desktop="$(mktemp "$desktop_entry.XXXXXX")"
		tmp_files+=("$tmp_desktop")
		shopt -u patsub_replacement 2>/dev/null || true
		while IFS= read -r line || [ -n "$line" ]; do
			line="${line//@EXEC@/$escaped_exec}"
			line="${line//@TRY_EXEC@/$escaped_try_exec}"
			printf '%s\n' "$line"
		done <"$desktop_template" >"$tmp_desktop"
		mv -Tf "$tmp_desktop" "$desktop_entry"
		refresh_launcher "$desktop_entry"
	fi

	mkdir -p "$meta_dir"
	local tmp_meta
	tmp_meta="$(mktemp "$meta_file.XXXXXX")"
	tmp_files+=("$tmp_meta")
	{
		printf 'owner=%s\n' "$owner_tag"
		printf 'name=%s\n' "$app_name"
		printf 'bin_path=%s\n' "$target_bin"
		printf 'bin_mode=%s\n' "$build_mode"
		printf 'gc_root=%s\n' "$([ "$build_mode" = "nix" ] && printf '%s' "$gc_root" || printf '')"
		printf 'nix_target=%s\n' "$nix_target"
		printf 'bin_sha256=%s\n' "$bin_sha256"
		printf 'desktop_entry=%s\n' "$desktop_entry"
	} >"$tmp_meta"
	mv -Tf "$tmp_meta" "$meta_file"

	echo "Installed $target_bin (release build)."
	if [ "$install_desktop" = "1" ]; then
		echo "Installed desktop entry: $desktop_entry"
	fi
	echo "Left $abs_bin_dir/kanban and $abs_bin_dir/kanban-server untouched."

	case ":$PATH:" in
	*":$abs_bin_dir:"*) ;;
	*) echo "Add $abs_bin_dir to your PATH to run $app_name from a shell." ;;
	esac
}

case "$mode" in
install) install_app ;;
uninstall) uninstall_app ;;
esac
