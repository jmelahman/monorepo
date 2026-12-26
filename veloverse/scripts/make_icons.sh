#!/usr/bin/env bash
# Builds Veloverse/Build/Windows/Application.ico, the Windows icon of the game's exe and window
# (Unreal reads it from there), from docs/favicon.svg, the one source of the logo.
# Rerun it after changing the SVG and commit both files.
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
echo "wrote Veloverse/Build/Windows/Application.ico"
