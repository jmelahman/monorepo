#!/usr/bin/env bash
# Idempotently migrate the live kanban-server binary out of ~/.local/bin into
# $KANBAN_DATA_DIR/bin/kanban-server and configure a systemd user drop-in
# setting Environment=KANBAN_SERVER_BIN=... so `kanban server deploy` can swap
# the binary while ~/.local/bin stays read-only.
set -euo pipefail

data_dir="${KANBAN_DATA_DIR:-$HOME/.local/share/kanban}"
bin_dir="${KANBAN_BIN_DIR:-$HOME/.local/bin}"
systemd_dir="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
dry_run=0
restart=1

usage() {
	cat >&2 <<EOF
Usage: $0 [options]

Options:
  --data-dir <dir>     Kanban data dir (default: \$KANBAN_DATA_DIR or ~/.local/share/kanban)
  --bin-dir <dir>      Existing bin dir containing kanban-server (default: \$KANBAN_BIN_DIR or ~/.local/bin)
  --systemd-dir <dir>  systemd user unit dir (default: ~/.config/systemd/user)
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
	--bin-dir)
		[ "$#" -ge 2 ] || usage
		bin_dir="$2"
		shift 2
		;;
	--bin-dir=*)
		bin_dir="${1#--bin-dir=}"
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

target_dir="$data_dir/bin"
target_bin="$target_dir/kanban-server"
dropin_dir="$systemd_dir/kanban.service.d"
dropin_file="$dropin_dir/server-bin.conf"

is_dispatcher() {
	[ -f "$1" ] && grep -q '^# kanban dispatcher:' "$1" 2>/dev/null
}

# 1. Seed $KANBAN_DATA_DIR/bin/kanban-server if not already present.
if [ -x "$target_bin" ] && [ ! -d "$target_bin" ]; then
	echo "Server binary already present: $target_bin"
else
	src_bin=""
	if [ -x "$bin_dir/kanban-server" ] && [ ! -d "$bin_dir/kanban-server" ]; then
		src_bin="$bin_dir/kanban-server"
	elif [ -x "$bin_dir/kanban" ] && [ ! -d "$bin_dir/kanban" ] && ! is_dispatcher "$bin_dir/kanban"; then
		src_bin="$bin_dir/kanban"
	else
		echo "Error: could not find existing kanban-server binary in $bin_dir" >&2
		exit 1
	fi

	if [ "$dry_run" -eq 1 ]; then
		echo "[dry-run] mkdir -p $target_dir"
		echo "[dry-run] copy $src_bin -> $target_bin"
	else
		mkdir -p "$target_dir"
		cp -p "$src_bin" "$target_bin.new"
		chmod 755 "$target_bin.new"
		mv -f "$target_bin.new" "$target_bin"
		echo "Copied $src_bin -> $target_bin"
	fi
fi

# 2. Write the systemd drop-in pointing kanban.service at $target_bin.
dropin_content="# Managed by scripts/migrate-server-bin.sh
# Points kanban.service (and the ~/.local/bin/kanban dispatcher) at the
# server-owned binary so 'kanban server deploy' can swap it atomically
# without write access to ~/.local/bin.
[Service]
Environment=KANBAN_SERVER_BIN=$target_bin"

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
