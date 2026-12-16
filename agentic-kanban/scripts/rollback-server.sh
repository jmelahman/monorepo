#!/usr/bin/env bash
# Emergency rollback script for the live kanban server when a newly deployed
# binary fails to start. Restores <kanban-server>.prev atomically and restarts
# kanban.service.
set -euo pipefail

bin_path="${KANBAN_SERVER_BIN:-${KANBAN_DATA_DIR:-$HOME/.local/share/kanban}/bin/kanban-server}"
restart=1

usage() {
	cat >&2 <<EOF
Usage: $0 [options]

Options:
  --bin <path>   Server binary path (default: \$KANBAN_SERVER_BIN or \$KANBAN_DATA_DIR/bin/kanban-server)
  --no-restart   Swap the binary back without running systemctl --user restart kanban
  -h, --help     Show this help message
EOF
	exit 2
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--bin)
		[ "$#" -ge 2 ] || usage
		bin_path="$2"
		shift 2
		;;
	--bin=*)
		bin_path="${1#--bin=}"
		shift
		;;
	--no-restart)
		restart=0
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

prev_path="${bin_path}.prev"
if [ ! -f "$prev_path" ]; then
	echo "Error: previous binary not found: $prev_path" >&2
	exit 1
fi

cp -p "$prev_path" "${bin_path}.new"
chmod 755 "${bin_path}.new"
mv -f "${bin_path}.new" "$bin_path"
echo "Restored $prev_path -> $bin_path"

if [ "$restart" -eq 1 ]; then
	systemctl --user restart kanban
	systemctl --user --no-pager status kanban | head -5 || true
fi
