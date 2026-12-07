#!/bin/sh
# Veloverse Linux bootstrap installer (pure POSIX sh — works on dash, bash, ash, NixOS).
# Downloads the static, zero-dependency Go `veloverse` launcher/updater binary to
# ~/.local/bin/veloverse and runs `veloverse --install`.
#
# Usage:
#   curl -fsSL https://veloverse.app/install.sh | sh
set -eu

main() {
	os=$(uname -s)
	arch=$(uname -m)
	[ "$os" = "Linux" ] || {
		echo "veloverse: this installer is for Linux (detected: $os)" >&2
		exit 1
	}
	[ "$arch" = "x86_64" ] || {
		echo "veloverse: currently supports x86_64 Linux (detected: $arch)" >&2
		exit 1
	}

	bin_dir="${VELOVERSE_BIN_DIR:-$HOME/.local/bin}"
	url="${VELOVERSE_LAUNCHER_URL:-https://github.com/Veloverse/Veloverse/releases/latest/download/veloverse-linux-x86_64}"
	mkdir -p "$bin_dir"
	tmp="$bin_dir/.veloverse.tmp.$$"
	trap 'rm -f "$tmp"' EXIT

	echo "Downloading Veloverse launcher..."
	if command -v curl >/dev/null 2>&1; then
		curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL --retry 3 "$url" -o "$tmp"
	elif command -v wget >/dev/null 2>&1; then
		wget --https-only -qO "$tmp" "$url"
	else
		echo "veloverse: please install curl or wget, or download $url directly" >&2
		exit 1
	fi

	chmod +x "$tmp"
	mv -f "$tmp" "$bin_dir/veloverse"
	trap - EXIT

	exec "$bin_dir/veloverse" --install "$@"
}

main "$@"
