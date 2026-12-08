#!/usr/bin/env bash
# Builds the Windows icons from docs/favicon.svg, the one source of the logo:
#   Veloverse/Build/Windows/Application.ico  the game's exe and window (Unreal reads it from there),
#                                            and the NSIS installer and uninstaller
#   cmd/veloverse/rsrc_windows_amd64.syso    the launcher's exe, so its desktop and Start Menu
#                                            shortcuts show it (go build links any .syso)
# Rerun it after changing the SVG and commit all three files.
set -euo pipefail
cd "$(dirname "$0")/.."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pngs=()
for s in 16 20 24 32 40 48 64 96 128 256; do
	nix shell nixpkgs#librsvg -c rsvg-convert -w "$s" -h "$s" docs/favicon.svg -o "$tmp/$s.png"
	pngs+=("$tmp/$s.png")
done
nix shell nixpkgs#imagemagick -c magick "${pngs[@]}" Veloverse/Build/Windows/Application.ico
GOWORK=off go run github.com/akavel/rsrc@v0.10.2 -arch amd64 \
	-ico Veloverse/Build/Windows/Application.ico -o cmd/veloverse/rsrc_windows_amd64.syso
echo "wrote Veloverse/Build/Windows/Application.ico and cmd/veloverse/rsrc_windows_amd64.syso"
