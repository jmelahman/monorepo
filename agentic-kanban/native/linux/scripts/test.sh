#!/usr/bin/env bash
# Run the native Linux client's test suite under Xvfb so real-window GTK tests
# always execute instead of silently skipping when no display is present.
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "$(readlink -f "${BASH_SOURCE[0]}")")" && pwd)"
linux_dir="$(cd -- "$script_dir/.." && pwd)"

if ! command -v xvfb-run >/dev/null 2>&1 || ! command -v cargo >/dev/null 2>&1; then
	if [ "${KANBAN_TEST_IN_NIX_SHELL:-0}" != "1" ] && command -v nix >/dev/null 2>&1; then
		exec env KANBAN_TEST_IN_NIX_SHELL=1 \
			nix develop "$linux_dir" --command "$script_dir/test.sh" "$@"
	fi
	echo "test.sh requires cargo and xvfb-run (run inside 'nix develop ./native/linux')." >&2
	exit 1
fi

cd "$linux_dir"
# Unset WAYLAND_DISPLAY and pin GDK_BACKEND=x11 so GTK always targets Xvfb
# instead of connecting to a developer's Wayland compositor.
# KANBAN_REQUIRE_DISPLAY=1 turns a missing display into a test failure.
exec xvfb-run -a -s "-screen 0 1280x800x24 -nolisten tcp" -- \
	env -u WAYLAND_DISPLAY GDK_BACKEND=x11 KANBAN_REQUIRE_DISPLAY=1 \
	cargo test "$@"
