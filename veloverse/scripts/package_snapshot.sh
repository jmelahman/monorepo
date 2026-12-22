#!/usr/bin/env bash
# Packages a frozen copy of the project, so a release cooks while the editor keeps building and
# saving the live one: copies Veloverse (less Saved and the DDC) to /workspace/ue/snap, packages
# that with package.sh into out/package_snap, and tars it as out/veloverse-linux-<time>.tar.gz.
# Take the snapshot when no build is saving (the queue between steps, or during rides).
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
# Before the copy, so a cold cache doesn't fail after it. package.sh chooses the same one.
ue_ddc
snap=$UE_DIR/snap/Veloverse
# OC_SNAP_REUSE retries on a failed package's snapshot, once its copy was complete.
if [ -n "${OC_SNAP_REUSE:-}" ] && [ -e "$snap/.snapshot_complete" ]; then
	echo "reusing the snapshot in $snap"
else
	rm -rf "$snap" && install -d "$snap"
	# -h: Source, Config and the .uproject are links into the repo, and a copied link would build
	# whatever the source is when the compile reaches it, edits in progress and all.
	tar -h -C "$UE_DIR"/Veloverse --exclude ./Saved --exclude ./DerivedDataCache -cf - . |
		tar -C "$snap" -xf -
	touch "$snap/.snapshot_complete"
fi
# Straight from the repo: config files the live project doesn't link (DefaultScalability.ini went
# unpackaged that way), the cursors and the icon font, read as loose files from Content/Menu.
repo=$(cd "$(dirname "$(readlink -f "$0")")/.." && pwd -P) # scripts/ is linked from /workspace/ue
for f in "$repo"/Veloverse/Config/*.ini; do
	[ -e "$snap/Config/${f##*/}" ] || install -m 644 "$f" "$snap/Config/"
done
install -d "$snap/Content/Menu/Cursors"
install -m 644 "$repo"/Veloverse/Cursors/*.png "$snap/Content/Menu/Cursors/"
# The icon font (the menus' and HUD's icons are its glyphs), whatever make_menu_map last copied.
install -m 644 "$repo"/Veloverse/Fonts/Lucide.ttf "$repo"/Veloverse/Fonts/Lucide-LICENSE.txt "$snap/Content/Menu/"
# Ambient & rolling Freesound loops (staged as NonUFS via DefaultGame.ini).
if [ -d "$repo/Veloverse/Content/Audio" ]; then
	install -d "$snap/Content/Audio"
	install -m 644 "$repo"/Veloverse/Content/Audio/* "$snap/Content/Audio/"
fi
echo "snapshot $(du -sh "$snap" | cut -f1) at $(date +%H:%M)"
OC_PKG_PROJECT=$snap OC_PKG_OUT=$UE_DIR/out/package_snap OC_PKG_LOG=$UE_DIR/package_snap.log \
	bash "$(dirname "$0")/package.sh"
# The notes ride along: how to install and run it, and what's new.
cp "$(dirname "$0")/../.ai/release-notes.md" "$UE_DIR"/out/package_snap/README.md
# Free the snapshot (48 GB on 5 Dec) before tarring package_snap so tight disks never run out mid-gzip.
rm -rf "$snap"
name=$UE_DIR/out/veloverse-linux-$(date +%Y%m%d-%H%M).tar.gz
tar -C "$UE_DIR"/out -czf "$name" package_snap
echo "artifact $name ($(du -sh "$name" | cut -f1))"
