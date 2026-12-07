#!/usr/bin/env bash
# Packs the build that package.sh staged in out/package as a GitHub Releases bundle:
#   out/release/TAG/Veloverse-TAG-linux-x86_64.tar.xz.part-aa, .part-ab, ... (< 1.8 GB each)
#   out/release/TAG/SHA256SUMS
#   out/release/TAG/latest.json + latest.json.sig
#   out/release/TAG/Veloverse-TAG-linux-x86_64-symbols.tar.xz (not for players)
# Usage: scripts/release.sh TAG [REPO]
#   TAG: e.g. v0.9.0 or v1.0.0-rc.1
#   REPO: GitHub owner/repo (default: Veloverse/Veloverse)
# Set VELOVERSE_ALLOW_UNSIGNED=1 only for local test runs without a signing key.
set -euo pipefail
tag=${1:?usage: release.sh TAG [REPO]}
repo=${2:-Veloverse/Veloverse}
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || {
	echo "release.sh: invalid tag '$tag' (expected vMAJOR.MINOR.PATCH[-prerelease])" >&2
	exit 1
}
[[ $repo =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || {
	echo "release.sh: invalid repo '$repo'" >&2
	exit 1
}
ver=${tag#v}
build=/workspace/ue/out/package/Linux
out=/workspace/ue/out/release/$tag
here=$(cd "$(dirname "$0")/.." && pwd)
[ -x "$build/Veloverse.sh" ] || {
	echo "no build in $build; run scripts/package.sh first" >&2
	exit 1
}

sign_key=${VELOVERSE_SIGN_KEY:-"$HOME/.config/veloverse/release-signing.key"}
if [ ! -r "$sign_key" ] && [ "${VELOVERSE_ALLOW_UNSIGNED:-0}" != "1" ]; then
	echo "release.sh: missing signing key at $sign_key (run scripts/release_sign.sh keygen, or set VELOVERSE_ALLOW_UNSIGNED=1 for local testing)" >&2
	exit 1
fi

rm -rf "$out" && mkdir -p "$out"
name=Veloverse-$tag-linux-x86_64
cp "$here/.ai/release-notes.md" "$out/NOTES.md"
cp "$here/docs/install.sh" "$out/update.sh"
chmod +x "$out/update.sh"

# Measure unpacked size (excluding debug symbols & Vulkan dev layers) for installer disk preflight.
unpacked_bytes=$(du -sb \
	--exclude='Veloverse.debug' \
	--exclude='Veloverse.sym' \
	--exclude='*VkLayer_api_dump*' \
	--exclude='*VkLayer_gfxreconstruct*' \
	--exclude='*VkLayer_khronos_validation*' \
	"$build" | awk '{print $1}')

# The tarball unpacks to one folder holding the game, the updater helper, and the notes.
# Production builds carry no debug symbols or Vulkan validation layers.
dev=(--exclude='Veloverse.debug' --exclude='Veloverse.sym' --exclude='*VkLayer_api_dump*'
	--exclude='*VkLayer_gfxreconstruct*' --exclude='*VkLayer_khronos_validation*')
tar "${dev[@]}" \
	-C "$build/.." --transform "s#^Linux#$name#" -cf - Linux \
	--transform "s#^NOTES\.md#$name/README.md#" \
	--transform "s#^update\.sh#$name/update.sh#" \
	-C "$out" NOTES.md update.sh |
	xz -T0 -6 >"$out/$name.tar.xz"

tar -C "$build/Veloverse/Binaries/Linux" -cf - Veloverse.debug Veloverse.sym |
	xz -T0 -6 >"$out/$name-symbols.tar.xz"

# Hash and size the full archive, split into < 1.8 GB GitHub Release parts, then remove the
# duplicate full tarball so tight disks don't carry 2x the release.
total_bytes=$(stat -c%s "$out/$name.tar.xz")
archive_sha=$(sha256sum "$out/$name.tar.xz" | awk '{print $1}')
split -b 1800M -a 2 "$out/$name.tar.xz" "$out/$name.tar.xz.part-"
rm -f "$out/$name.tar.xz"

(
	cd "$out"
	sha256sum "$name".tar.xz.part-* >SHA256SUMS
)

# Write platform-keyed latest.json manifest (copy to docs/releases/latest.json when publishing).
base_url="https://github.com/$repo/releases/download/$tag"
notes_url="https://github.com/$repo/releases/tag/$tag"

{
	printf '{\n'
	printf '  "format": 1,\n'
	printf '  "version": "%s",\n' "$ver"
	printf '  "tag": "%s",\n' "$tag"
	printf '  "notes_url": "%s",\n' "$notes_url"
	printf '  "platforms": {\n'
	printf '    "linux-x86_64": {\n'
	printf '      "archive": "%s.tar.xz",\n' "$name"
	printf '      "archive_sha256": "%s",\n' "$archive_sha"
	printf '      "total_bytes": %s,\n' "$total_bytes"
	printf '      "unpacked_bytes": %s,\n' "$unpacked_bytes"
	if [ -n "${VELOVERSE_LAUNCHER_BIN:-}" ] && [ -r "$VELOVERSE_LAUNCHER_BIN" ]; then
		lsize=$(stat -c%s "$VELOVERSE_LAUNCHER_BIN")
		lsha=$(sha256sum "$VELOVERSE_LAUNCHER_BIN" | awk '{print $1}')
		printf '      "launcher": {"name": "veloverse-linux-x86_64", "url": "%s/veloverse-linux-x86_64", "sha256": "%s", "bytes": %s},\n' \
			"$base_url" "$lsha" "$lsize"
	fi
	printf '      "parts": [\n'
	first=1
	for part in "$out/$name.tar.xz.part-"*; do
		pbase=$(basename "$part")
		psize=$(stat -c%s "$part")
		psha=$(sha256sum "$part" | awk '{print $1}')
		if [ "$first" -eq 0 ]; then
			printf ',\n'
		fi
		first=0
		printf '        {"name": "%s", "url": "%s/%s", "sha256": "%s", "bytes": %s}' \
			"$pbase" "$base_url" "$pbase" "$psha" "$psize"
	done
	printf '\n      ]\n'
	printf '    }\n'
	printf '  }\n'
	printf '}\n'
} >"$out/latest.json"

rm -f "$out/update.sh"

if [ -r "$sign_key" ]; then
	"$here/scripts/release_sign.sh" sign "$out/latest.json" "$sign_key"
fi

ls -lh "$out"
