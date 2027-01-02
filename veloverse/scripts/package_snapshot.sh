#!/usr/bin/env bash
# Packages a frozen copy of the project, so a release cooks while the editor keeps building and
# saving the live one: copies Veloverse (less Saved and the DDC) to /workspace/ue/snap, packages
# that with package.sh into out/package_snap, and tars it as out/veloverse-linux-<time>.tar.gz.
# Take the snapshot when no build is saving (the queue between steps, or during rides).
# OC_PKG_NAME (package_snap) names the snapshot folder, the package folder and the log, so a new
# build can leave an earlier one alone; an existing package is replaced only with OC_PKG_REPLACE=1.
# OC_SNAP_LINK=1 hard-links Content into the snapshot instead of copying it, for a tight disk.
# OC_PKG_INNER_SOUND=1 includes Inner Sound (v2.1) with chunk 11 and [Veloverse.Preview] in the
# snapshot's DefaultGame.ini only; the tracked repo config is never modified.
# OC_DRY_RUN=1 prints the cook command (and preview ini diff) without creating a snapshot.
# Unreal saves a package by renaming a new file over it, which leaves the link's bytes alone; a
# tool that writes a Content file in place would show through, so the build fails if one changed.
set -eu
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd) || exit 1
# shellcheck source=ue_env.sh
. "$here/ue_env.sh"
ue_require_vv "$0" "$@"
# Before the copy, so a cold cache doesn't fail after it. package.sh chooses the same one.
ue_ddc
inner_sound=${OC_PKG_INNER_SOUND:-0}
case "$inner_sound" in
0 | 1) ;;
*)
	echo "OC_PKG_INNER_SOUND must be 0 or 1 (got '$inner_sound')" >&2
	exit 2
	;;
esac
sound_src=${OC_SRC:-$UE_DIR/world_gen/ride_hub}
sound_field=${OC_SOUND_FIELD:-$UE_DIR/Veloverse/Content/Audio/sound_field.bin}
python3 "$here/make_sound_field.py" --check \
	--src "$sound_src" \
	--out "$sound_field" || exit 1
name=${OC_PKG_NAME:-package_snap}
out=$UE_DIR/out/$name
if [ "${OC_DRY_RUN:-0}" = 1 ]; then
	OC_PKG_PROJECT=$UE_DIR/Veloverse OC_PKG_OUT=$out OC_PKG_LOG=$UE_DIR/$name.log \
		OC_PKG_INNER_SOUND=$inner_sound OC_DRY_RUN=1 \
		bash "$here/package.sh"
	exit 0
fi
[ ! -e "$out" ] || [ -n "${OC_PKG_REPLACE:-}" ] || {
	echo "$out exists: pick another OC_PKG_NAME, or set OC_PKG_REPLACE=1 to replace it" >&2
	exit 1
}
snap=$UE_DIR/snap/$name/Veloverse
# OC_SNAP_REUSE retries on a failed package's snapshot, once its copy was complete.
if [ -n "${OC_SNAP_REUSE:-}" ] && [ -e "$snap/.snapshot_complete" ]; then
	echo "reusing the snapshot in $snap"
else
	rm -rf "$snap" && install -d "$snap"
	# -h: Source, Config and the .uproject are links into the repo, and a copied link would build
	# whatever the source is when the compile reaches it, edits in progress and all.
	skip=(--exclude ./Saved --exclude ./DerivedDataCache)
	[ -z "${OC_SNAP_LINK:-}" ] || skip+=(--exclude ./Content)
	tar -h -C "$UE_DIR"/Veloverse "${skip[@]}" -cf - . | tar -C "$snap" -xf -
	[ -z "${OC_SNAP_LINK:-}" ] || cp -al "$UE_DIR"/Veloverse/Content "$snap/Content"
	touch "$snap/.snapshot_complete"
fi
# Straight from the repo: config files the live project doesn't link (DefaultScalability.ini went
# unpackaged that way), the cursors, the Kit page's pictures and the icon font, read as loose files from Content/Menu.
repo=$(cd "$(dirname "$(readlink -f "$0")")/.." && pwd -P) # scripts/ is linked from /workspace/ue
for f in "$repo"/Veloverse/Config/*.ini; do
	[ -e "$snap/Config/${f##*/}" ] || install -m 644 "$f" "$snap/Config/"
done
install -d "$snap/Content/Menu/Cursors"
install -m 644 "$repo"/Veloverse/Cursors/*.png "$snap/Content/Menu/Cursors/"
install -d "$snap/Content/Menu/Kit"
install -m 644 "$repo"/Veloverse/Kit/*.jpg "$snap/Content/Menu/Kit/"
# The icon font (the menus' and HUD's icons are its glyphs), whatever make_menu_map last copied.
install -m 644 "$repo"/Veloverse/Fonts/Lucide.ttf "$repo"/Veloverse/Fonts/Lucide-LICENSE.txt "$snap/Content/Menu/"
# Ambient & rolling Freesound loops (staged as NonUFS via DefaultGame.ini).
if [ -d "$repo/Veloverse/Content/Audio" ]; then
	install -d "$snap/Content/Audio"
	install -m 644 "$repo"/Veloverse/Content/Audio/* "$snap/Content/Audio/"
fi
# Force the staging list and chart data to match the checkout even for a reused snapshot.
install -m 644 "$repo/Veloverse/Config/DefaultGame.ini" "$snap/Config/DefaultGame.ini"
if [ "$inner_sound" = 1 ]; then
	for req in \
		"$snap/Content/World_v2/L_World_v2.umap" \
		"$snap/Content/World_v2/Ride/DA_RideTrack.uasset" \
		"$snap/Content/Menu/inner_sound.json" \
		"$snap/Content/Menu/inner_sound.jpg"; do
		[ -f "$req" ] || {
			echo "OC_PKG_INNER_SOUND=1: missing required file $req" >&2
			exit 1
		}
	done
	bash "$here/inner_sound_audio.sh" check-project "$snap" || exit 1
	python3 "$here/preview_game_ini.py" --write "$snap/Config/DefaultGame.ini"
fi
bash "$here/chart_content.sh" copy "$repo/Veloverse/Content/Charts" "$snap/Content/Charts"
# The last start-screen song stays in the live project for older checkouts; nothing here loads it.
rm -f "$snap/Content/Audio/menu_main.wav"
manifest() { find "$snap/Content" -type f -printf '%P %s %T@\n' | sort; }
manifest >"$snap/../content.manifest"
echo "snapshot $(du -sh "$snap" | cut -f1) at $(date +%H:%M)"
# OC_SNAP_ONLY=1 stops here, for a caller that builds the snapshot itself (more than once, say).
[ -z "${OC_SNAP_ONLY:-}" ] || exit 0
OC_PKG_PROJECT=$snap OC_PKG_OUT=$out OC_PKG_LOG=$UE_DIR/$name.log OC_PKG_INNER_SOUND=$inner_sound \
	bash "$(dirname "$0")/package.sh"
manifest | diff "$snap/../content.manifest" - || {
	echo "the snapshot's Content changed during the build"
	exit 1
}
# The notes ride along: how to install and run it, and what's new.
cp "$(dirname "$0")/../.ai/release-notes.md" "$out"/README.md
# Free the snapshot (48 GB on 5 Dec) before tarring the package so tight disks never run out mid-gzip.
rm -rf "$snap" "$snap/../content.manifest"
tarball=$UE_DIR/out/veloverse-linux-$(date +%Y%m%d-%H%M).tar.gz
[ ! -e "$tarball" ] || {
	echo "$tarball exists"
	exit 1
}
tar -C "$UE_DIR"/out -czf "$tarball" "$name"
echo "artifact $tarball ($(du -sh "$tarball" | cut -f1))"
