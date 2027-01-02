#!/usr/bin/env bash
# Tests Inner Sound preview package checks (inner_sound_audio.sh, package.sh,
# package_snapshot.sh, and package_job.sh's contents() check). Run by tests/run.sh.
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
helper="$repo/scripts/inner_sound_audio.sh"
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT

fail() {
	echo "FAIL: $1" >&2
	exit 1
}

# 1. Single source of truth: reads field from MapDef.h and all 28 recordings from InnerSoundAudio.h.
field=$(bash "$helper" field)
[ "$field" = "Audio/inner_sound_field.bin" ] || fail "unexpected field: $field"

recs=()
mapfile -t recs < <(bash "$helper" recordings)
[ "${#recs[@]}" -eq 28 ] || fail "expected 28 recordings, got ${#recs[@]}"
[ "$(printf '%s\n' "${recs[@]}" | sort -u | wc -l)" -eq 28 ] || fail "duplicate recordings"

files=()
mapfile -t files < <(bash "$helper" files)
[ "${#files[@]}" -eq 29 ] || fail "expected 29 files (field + 28 recordings), got ${#files[@]}"
[ "${files[0]}" = "$field" ] || fail "first file should be $field, got ${files[0]}"

# Reject malformed/duplicate headers loudly.
bad_hdr="$tmp/bad_dup.h"
cat >"$bad_hdr" <<'EOF'
inline constexpr std::array<FLoopInfo, LoopCount> Loops{{
    {"alpha", 1.0f}, {"beta", 1.0f},
}};
inline constexpr std::array<const char*, CallCount * ClipsPerCall> CallNames{
    "alpha", "gamma"};
EOF
if bash "$helper" recordings "$bad_hdr" >/dev/null 2>&1; then
	fail "accepted duplicate recording name"
fi

bad_empty="$tmp/bad_empty.h"
cat >"$bad_empty" <<'EOF'
inline constexpr std::array<FLoopInfo, LoopCount> Loops{{
}};
inline constexpr std::array<const char*, CallCount * ClipsPerCall> CallNames{
    "gamma"};
EOF
if bash "$helper" recordings "$bad_empty" >/dev/null 2>&1; then
	fail "accepted empty Loops"
fi

bad_map="$tmp/bad_map.h"
printf '{"other", "Audio/other.bin"},\n' >"$bad_map"
if bash "$helper" field "$bad_map" >/dev/null 2>&1; then
	fail "accepted MapDef.h without inner_sound SoundField"
fi

# files mode must also exit non-zero on missing, empty or duplicate headers.
real_map="$repo/Veloverse/Source/Veloverse/Public/MapDef.h"
for bad in "$bad_hdr" "$bad_empty" "$tmp/missing_header.h"; do
	if bash "$helper" files "$real_map" "$bad" >/dev/null 2>&1; then
		fail "files mode accepted broken header $bad"
	fi
done

# 2. Check package.sh and package_snapshot.sh with tiny temp fixtures.
ue="$tmp/ue"
proj="$ue/Veloverse"
src="$ue/world_gen/ride_hub"
mkdir -p "$src" "$proj/Content/Audio" "$proj/Source" "$proj/Config"
printf '\0\0\0\0\0\0\0\0' >"$src/height.r16"
printf 'png' >"$src/canopy.png"
printf '{}' >"$src/info.json"
printf 'VSF1%016d' 0 >"$proj/Content/Audio/sound_field.bin"
python3 "$repo/scripts/make_sound_field.py" --record-stamp \
	--src "$src" --out "$proj/Content/Audio/sound_field.bin" >/dev/null

printf '{}' >"$proj/Veloverse.uproject"
ln -s "$repo/Veloverse/Config/DefaultGame.ini" "$proj/Config/DefaultGame.ini"
for rel in \
	Content/World_v2/L_World_v2.umap \
	Content/World_v2/Ride/DA_RideTrack.uasset \
	Content/Menu/inner_sound.json \
	Content/Menu/inner_sound.jpg; do
	mkdir -p "$proj/$(dirname "$rel")"
	printf 'data' >"$proj/$rel"
done
for rel in "${files[@]}"; do
	mkdir -p "$proj/Content/$(dirname "$rel")"
	printf 'audio-%s' "${rel##*/}" >"$proj/Content/$rel"
done

engine="$tmp/engine"
mkdir -p "$engine/Engine/Build/BatchFiles"
cat >"$engine/Engine/Build/BatchFiles/RunUAT.sh" <<'EOF'
#!/usr/bin/env bash
echo "BUILD SUCCESSFUL"
EOF
chmod +x "$engine/Engine/Build/BatchFiles/RunUAT.sh"

ddc="$tmp/ddc"
home="$tmp/home"
mkdir -p "$ddc" "$home/.config/Epic"

base_env=(
	"HOME=$home"
	"UE_ROOT=$engine"
	"OC_UE_DIR=$ue"
	"OC_SRC=$src"
	"UE_LocalDataCachePath=$ddc"
	"OC_DDC_MIN_MB=0"
)

# Complete preview dry-run succeeds.
env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_DRY_RUN=1 bash "$repo/scripts/package.sh" >/dev/null ||
	fail "package.sh dry-run failed with all Inner Sound audio present"

# check-project must exit non-zero when the project's own InnerSoundAudio.h is broken.
mkdir -p "$proj/Source/Veloverse/Public"
cp "$real_map" "$proj/Source/Veloverse/Public/MapDef.h"
cp "$bad_empty" "$proj/Source/Veloverse/Public/InnerSoundAudio.h"
if bash "$helper" check-project "$proj" >/dev/null 2>&1; then
	fail "check-project accepted project with broken InnerSoundAudio.h"
fi
rm -rf "$proj/Source/Veloverse"

# Missing field fails both package.sh and package_snapshot.sh when OC_PKG_INNER_SOUND=1.
mv "$proj/Content/$field" "$tmp/saved_field"
out=$(env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_DRY_RUN=1 bash "$repo/scripts/package.sh" 2>&1) &&
	fail "package.sh accepted missing inner_sound_field.bin"
grep -qF "inner_sound_field.bin" <<<"$out" || fail "package.sh error missing inner_sound_field.bin: $out"

out=$(env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_PKG_NAME=miss_field OC_SNAP_LINK=1 OC_SNAP_ONLY=1 \
	bash "$repo/scripts/package_snapshot.sh" 2>&1) &&
	fail "package_snapshot.sh accepted missing inner_sound_field.bin"
grep -qF "inner_sound_field.bin" <<<"$out" || fail "package_snapshot.sh error missing inner_sound_field.bin: $out"

# OC_PKG_INNER_SOUND=0 succeeds without the field or recordings.
mv "$proj/Content/Audio/waterfront_quiet.wav" "$tmp/saved_loop"
mv "$proj/Content/Audio/rope_creak_2.wav" "$tmp/saved_call"
env "${base_env[@]}" OC_PKG_INNER_SOUND=0 OC_DRY_RUN=1 bash "$repo/scripts/package.sh" >/dev/null ||
	fail "package.sh with OC_PKG_INNER_SOUND=0 changed when Inner Sound audio is missing"
env "${base_env[@]}" OC_PKG_INNER_SOUND=0 OC_PKG_NAME=norm_ok OC_SNAP_LINK=1 OC_SNAP_ONLY=1 \
	bash "$repo/scripts/package_snapshot.sh" >/dev/null ||
	fail "package_snapshot.sh with OC_PKG_INNER_SOUND=0 changed when Inner Sound audio is missing"

# Missing loop recording fails both scripts with OC_PKG_INNER_SOUND=1.
mv "$tmp/saved_field" "$proj/Content/$field"
mv "$tmp/saved_call" "$proj/Content/Audio/rope_creak_2.wav"
out=$(env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_DRY_RUN=1 bash "$repo/scripts/package.sh" 2>&1) &&
	fail "package.sh accepted missing loop recording"
grep -qF "waterfront_quiet.wav" <<<"$out" || fail "package.sh error missing waterfront_quiet.wav: $out"
out=$(env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_PKG_NAME=miss_loop OC_SNAP_LINK=1 OC_SNAP_ONLY=1 \
	bash "$repo/scripts/package_snapshot.sh" 2>&1) &&
	fail "package_snapshot.sh accepted missing loop recording"
grep -qF "waterfront_quiet.wav" <<<"$out" || fail "package_snapshot.sh error missing waterfront_quiet.wav: $out"

# Missing call recording fails both scripts with OC_PKG_INNER_SOUND=1.
mv "$tmp/saved_loop" "$proj/Content/Audio/waterfront_quiet.wav"
mv "$proj/Content/Audio/rope_creak_2.wav" "$tmp/saved_call"
out=$(env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_DRY_RUN=1 bash "$repo/scripts/package.sh" 2>&1) &&
	fail "package.sh accepted missing call recording"
grep -qF "rope_creak_2.wav" <<<"$out" || fail "package.sh error missing rope_creak_2.wav: $out"
out=$(env "${base_env[@]}" OC_PKG_INNER_SOUND=1 OC_PKG_NAME=miss_call OC_SNAP_LINK=1 OC_SNAP_ONLY=1 \
	bash "$repo/scripts/package_snapshot.sh" 2>&1) &&
	fail "package_snapshot.sh accepted missing call recording"
grep -qF "rope_creak_2.wav" <<<"$out" || fail "package_snapshot.sh error missing rope_creak_2.wav: $out"
mv "$tmp/saved_call" "$proj/Content/Audio/rope_creak_2.wav"

# 3. Exercise package_job.sh's real contents() function against a tiny fake package and tarball.
name="package_test"
pkg_root="$tmp/pkg_out/$name"
pkg="$pkg_root/Linux"
qa="$tmp/qa"
mkdir -p "$pkg/Veloverse/Content/Audio" "$pkg/Veloverse/Content/Menu/Cursors" \
	"$pkg/Veloverse/Content/Menu/Kit" "$pkg/Veloverse/Content/Paks" "$qa"
printf 'readme\n' >"$pkg_root/README.md"

for f in bike_pedal_loop bike_coast_loop bike_ticking_loop bike_spindown ui_countdown_tick \
	ui_lap_start menu_alt ride_complete workout_complete pr_chime bed_bridge; do
	printf 'std-%s' "$f" >"$ue/Veloverse/Content/Audio/$f.wav"
	cp "$ue/Veloverse/Content/Audio/$f.wav" "$pkg/Veloverse/Content/Audio/$f.wav"
done
bash "$repo/scripts/chart_content.sh" copy "$repo/Veloverse/Content/Charts" "$pkg/Veloverse/Content/Charts"
for f in Arrow.png Arrow@2x.png; do
	printf 'cur' >"$pkg/Veloverse/Content/Menu/Cursors/$f"
done
for f in "$repo"/Veloverse/Kit/*.jpg; do
	printf 'kit' >"$pkg/Veloverse/Content/Menu/Kit/${f##*/}"
done
for f in inner_sound.json inner_sound.jpg; do
	cp "$proj/Content/Menu/$f" "$pkg/Veloverse/Content/Menu/$f"
done
for rel in "${files[@]}"; do
	cp "$proj/Content/$rel" "$pkg/Veloverse/Content/$rel"
done
for f in pakchunk11-Linux.pak pakchunk11-Linux.ucas pakchunk11-Linux.utoc; do
	printf 'pak' >"$pkg/Veloverse/Content/Paks/$f"
done

tarball="$tmp/$name.tar.gz"
tar -C "$tmp/pkg_out" -czf "$tarball" "$name"

# Extract contents() verbatim from package_job.sh.
awk '/^contents\(\) \{$/, /^\}$/' "$repo/scripts/package_job.sh" >"$tmp/contents_fn.sh"
[ -s "$tmp/contents_fn.sh" ] || fail "failed to extract contents() from package_job.sh"

run_contents() {
	local is_inner=$1
	(
		set -eu -o pipefail
		# shellcheck disable=SC2034 # consumed by extracted contents() from package_job.sh
		here="$repo/scripts" pkg_in="$pkg" qa_in="$qa" inner_sound="$is_inner"
		# shellcheck disable=SC2329
		say() { echo "SAY: $*"; }
		# shellcheck disable=SC2329
		die() {
			echo "DIE: $*" >&2
			exit 1
		}
		# shellcheck disable=SC2329
		vv() {
			local csv="$qa/containers.csv"
			: >"$csv"
			local header="$repo/Veloverse/Source/Veloverse/Public/RiderShapes.h" folder
			for folder in $(grep -o '"/Game/Rider[^"]*"' "$header" | tr -d '"' | sort -u); do
				local c="Content${folder#/Game}"
				if [ "${folder##*/}" = SK_Rider ]; then
					echo "$c.uasset,pakchunk2" >>"$csv"
				elif [[ "$folder" == *Takes* ]]; then
					for k in a b c d; do echo "$c/A_Rider_$k.uasset,pakchunk2" >>"$csv"; done
				else
					for k in a b c d e f g h i; do echo "$c/SM_Bike_$k.uasset,pakchunk2" >>"$csv"; done
				fi
			done
			echo "Content/World_v2/L_World_v2.umap,pakchunk11" >>"$csv"
			echo "Content/World_v2/Ride/DA_RideTrack.uasset,pakchunk11" >>"$csv"
		}
		# shellcheck disable=SC1091
		. "$tmp/contents_fn.sh"
		cd "$repo"
		contents
	)
}

out=$(run_contents 1 2>&1) || fail "contents() happy path failed: $out"
grep -qF "29 loose audio files" <<<"$out" || fail "contents() did not report 29 loose audio files: $out"

# Missing field in package fails.
mv "$pkg/Veloverse/Content/$field" "$tmp/pkg_field"
out=$(run_contents 1 2>&1) && fail "contents() accepted missing inner_sound_field.bin"
grep -qF "$field" <<<"$out" || fail "contents() missing field error unclear: $out"
mv "$tmp/pkg_field" "$pkg/Veloverse/Content/$field"

# Missing recording in package fails.
mv "$pkg/Veloverse/Content/Audio/waterfall_near.wav" "$tmp/pkg_rec"
out=$(run_contents 1 2>&1) && fail "contents() accepted missing waterfall_near.wav"
grep -qF "waterfall_near.wav" <<<"$out" || fail "contents() missing recording error unclear: $out"

# Modified recording in package fails.
printf 'corrupt' >"$pkg/Veloverse/Content/Audio/waterfall_near.wav"
out=$(run_contents 1 2>&1) && fail "contents() accepted modified waterfall_near.wav"
grep -qF "waterfall_near.wav" <<<"$out" || fail "contents() modified recording error unclear: $out"
mv "$tmp/pkg_rec" "$pkg/Veloverse/Content/Audio/waterfall_near.wav"

# Recording omitted from tarball fails.
mv "$pkg/Veloverse/Content/Audio/night_owl_1.wav" "$tmp/pkg_owl"
tar -C "$tmp/pkg_out" -czf "$tarball" "$name"
mv "$tmp/pkg_owl" "$pkg/Veloverse/Content/Audio/night_owl_1.wav"
out=$(run_contents 1 2>&1) && fail "contents() accepted night_owl_1.wav missing from tarball"
grep -qF "night_owl_1.wav not in the tarball" <<<"$out" || fail "contents() tarball error unclear: $out"

# Field omitted from tarball fails.
mv "$pkg/Veloverse/Content/$field" "$tmp/pkg_field"
tar -C "$tmp/pkg_out" -czf "$tarball" "$name"
mv "$tmp/pkg_field" "$pkg/Veloverse/Content/$field"
out=$(run_contents 1 2>&1) && fail "contents() accepted inner_sound_field.bin missing from tarball"
grep -qF "$field not in the tarball" <<<"$out" || fail "contents() tarball field error unclear: $out"

# OC_PKG_INNER_SOUND=0 passes even when all Inner Sound files are absent.
for rel in "${files[@]}"; do rm -f "$pkg/Veloverse/Content/$rel"; done
rm -f "$pkg/Veloverse/Content/Menu/inner_sound.json" "$pkg/Veloverse/Content/Menu/inner_sound.jpg"
tar -C "$tmp/pkg_out" -czf "$tarball" "$name"
run_contents 0 >/dev/null || fail "contents() failed with OC_PKG_INNER_SOUND=0 and no Inner Sound files"

echo "inner_sound_package: ok (field + ${#recs[@]} recordings verified)"
