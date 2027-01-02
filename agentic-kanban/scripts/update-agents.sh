#!/usr/bin/env bash
# Builds the flake-pinned agent CLIs (.#agents: claude, agy, opencode, codex,
# and the xdg-dbus-proxy agy needs to reach its login from a sandbox)
# with a Nix GC root under $KANBAN_DATA_DIR/agents and writes a systemd user
# drop-in setting Environment=KANBAN_AGENTS_BIN=$KANBAN_DATA_DIR/agents/bin.
#
# Run after `nix flake update` (or whenever flake.lock changes) so a server
# deployed via `kanban server deploy` picks up the updated agent pins.
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")/.." && pwd)"

data_dir="${KANBAN_DATA_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/kanban}"
systemd_dir="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
write_dropin=1
restart=1
dry_run=0

usage() {
	cat >&2 <<EOF
Usage: $0 [options]

Options:
  --data-dir <dir>     Kanban data dir (default: \$KANBAN_DATA_DIR or ~/.local/share/kanban)
  --systemd-dir <dir>  systemd user unit dir (default: ~/.config/systemd/user)
  --no-dropin          Skip writing the systemd drop-in
  --no-restart         Skip systemctl --user daemon-reload / restart
  --dry-run            Print actions without modifying anything
  -h, --help           Show this help message
EOF
	exit 2
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--data-dir)
		[ "$#" -ge 2 ] || usage
		data_dir="$2"
		shift 2
		;;
	--data-dir=*)
		data_dir="${1#--data-dir=}"
		shift
		;;
	--systemd-dir)
		[ "$#" -ge 2 ] || usage
		systemd_dir="$2"
		shift 2
		;;
	--systemd-dir=*)
		systemd_dir="${1#--systemd-dir=}"
		shift
		;;
	--no-dropin)
		write_dropin=0
		shift
		;;
	--no-restart)
		restart=0
		shift
		;;
	--dry-run)
		dry_run=1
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

gc_root="$data_dir/agents"
agents_bin="$gc_root/bin"
dropin_dir="$systemd_dir/kanban.service.d"
dropin_file="$dropin_dir/agents-bin.conf"

# 1. Build .#agents and update the GC root symlink.
if [ "$dry_run" -eq 1 ]; then
	echo "[dry-run] mkdir -p $data_dir"
	echo "[dry-run] nix build $repo_root#agents --out-link $gc_root"
else
	command -v nix >/dev/null || {
		echo "Error: nix is required to build .#agents" >&2
		exit 1
	}
	mkdir -p "$data_dir"
	nix build "$repo_root#agents" --out-link "$gc_root"
	echo "Updated agent CLIs GC root: $gc_root -> $(readlink -f "$gc_root")"
	for bin in claude agy opencode codex; do
		if [ -x "$agents_bin/$bin" ]; then
			ver="$("$agents_bin/$bin" --version 2>&1 | head -n 1 || true)"
			echo "  $bin: $ver"
		else
			echo "  $bin: MISSING in $agents_bin" >&2
		fi
	done
fi

# 2. Write the systemd drop-in pointing kanban.service at $agents_bin.
if [ "$write_dropin" -eq 1 ]; then
	dropin_content="# Managed by scripts/update-agents.sh
# Points kanban.service at the flake-pinned agent CLIs (claude, agy, opencode,
# codex).
[Service]
Environment=KANBAN_AGENTS_BIN=$agents_bin"

	if [ -f "$dropin_file" ] && [ "$(cat "$dropin_file")" = "$dropin_content" ]; then
		echo "Systemd drop-in already up to date: $dropin_file"
	elif [ "$dry_run" -eq 1 ]; then
		echo "[dry-run] write $dropin_file:"
		printf '%s\n' "$dropin_content"
	else
		mkdir -p "$dropin_dir"
		printf '%s\n' "$dropin_content" >"$dropin_file.tmp"
		mv -f "$dropin_file.tmp" "$dropin_file"
		echo "Wrote systemd drop-in: $dropin_file"
	fi
fi

# 3. Reload and restart kanban.service.
if [ "$restart" -eq 0 ]; then
	echo "Skipping systemctl --user reload/restart (--no-restart)."
elif [ "$dry_run" -eq 1 ]; then
	echo "[dry-run] systemctl --user daemon-reload"
	echo "[dry-run] systemctl --user restart kanban"
else
	systemctl --user daemon-reload
	systemctl --user restart kanban
	systemctl --user --no-pager status kanban | head -5 || true
fi
