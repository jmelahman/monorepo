#!/bin/bash
# Packs the build that package.sh staged in out/package as a release tarball to copy by hand:
# out/release/TAG holds Veloverse-TAG-linux-x86_64.tar.xz (the game and the notes as README.md)
# and its SHA256SUMS, with the symbols (not for players) in ...-symbols.tar.xz. Nothing is uploaded.
# Usage: scripts/release.sh TAG. For a QA build, scripts/package_snapshot.sh is quicker.
set -euo pipefail
tag=${1:?usage: release.sh TAG}
build=/workspace/ue/out/package/Linux
out=/workspace/ue/out/release/$tag
here=$(cd "$(dirname "$0")/.." && pwd)
[ -x "$build/Veloverse.sh" ] || {
	echo "no build in $build; run scripts/package.sh first" >&2
	exit 1
}
rm -rf "$out" && mkdir -p "$out"
name=Veloverse-$tag-linux-x86_64
cp "$here/docs/release-notes.md" "$out/NOTES.md"
# The tarball unpacks to one folder holding the game and the notes. Production builds carry no
# debug symbols (the user, 5 Dec): the game's debug info for gdb (0.17 GB) and its .sym (0.13 GB)
# go in a symbols archive beside the release, kept to read crash reports and never shipped. The
# Vulkan API dump, GFXReconstruct and validation layers (0.25 GB) are developer tools and stay out.
dev=(--exclude='Veloverse.debug' --exclude='Veloverse.sym' --exclude='*VkLayer_api_dump*'
	--exclude='*VkLayer_gfxreconstruct*' --exclude='*VkLayer_khronos_validation*')
tar "${dev[@]}" \
	-C "$build/.." --transform "s#^Linux#$name#" -cf - Linux \
	--transform "s#^.*NOTES.md#$name/README.md#" -C "$out" NOTES.md |
	xz -T0 -6 >"$out/$name.tar.xz"
tar -C "$build/Veloverse/Binaries/Linux" -cf - Veloverse.debug Veloverse.sym |
	xz -T0 -6 >"$out/$name-symbols.tar.xz"
(cd "$out" && sha256sum "$name".tar.xz >SHA256SUMS)
ls -l "$out"
