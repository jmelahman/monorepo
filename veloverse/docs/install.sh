#!/usr/bin/env bash
# Veloverse Linux installer & atomic in-place updater.
#
# Fresh install:
#   curl -fsSL https://veloverse.app/install.sh | bash
#
# Upgrade / manage an existing install:
#   veloverse --check-update
#   veloverse --update
#   veloverse --rollback
#
# Internal handoff from the running game:
#   install.sh --upgrade --dir DIR --lock-file ~/.config/Veloverse/running.lock --relaunch --log FILE
set -euo pipefail

main() {
	local MANIFEST_URL="${VELOVERSE_MANIFEST_URL:-https://github.com/Veloverse/Veloverse/releases/latest/download/latest.json}"
	# Base64-encoded 32-byte Ed25519 public key for verifying latest.json.
	local PUBKEY_ED25519="${VELOVERSE_PUBKEY_ED25519:-YOw5bExT/1OXKZC83ECUrEIttZFNl4yee3+QZ9tbIn8=}"
	local INSTALL_ROOT="${VELOVERSE_HOME:-$HOME/.local/share/veloverse}"
	local BIN_DIR="${VELOVERSE_BIN_DIR:-$HOME/.local/bin}"
	local APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"

	local MODE="install"
	local LOCK_FILE=""
	local LOG_FILE=""
	local RELAUNCH=0
	local FORCE=0
	local LOCK_HELD=0

	while [ $# -gt 0 ]; do
		case "$1" in
		--upgrade | --update) MODE="upgrade" ;;
		--check | --check-update) MODE="check" ;;
		--rollback) MODE="rollback" ;;
		--relaunch) RELAUNCH=1 ;;
		--force) FORCE=1 ;;
		--lock-file)
			shift
			LOCK_FILE=${1:?--lock-file requires a path}
			;;
		--log)
			shift
			LOG_FILE=${1:?--log requires a path}
			;;
		--dir)
			shift
			INSTALL_ROOT=${1:?--dir requires a path}
			;;
		-h | --help)
			cat <<'USAGE'
Usage: install.sh [--upgrade|--check|--rollback] [--dir DIR] [--lock-file FILE] [--log FILE] [--relaunch] [--force]
USAGE
			exit 0
			;;
		*)
			echo "veloverse install.sh: unknown option: $1" >&2
			exit 1
			;;
		esac
		shift
	done

	if [ -n "$LOG_FILE" ]; then
		mkdir -p "$(dirname "$LOG_FILE")"
		exec >>"$LOG_FILE" 2>&1
	fi

	die() {
		echo "veloverse: $*" >&2
		exit 1
	}

	need_cmd() {
		command -v "$1" >/dev/null 2>&1 || die "missing required tool: $1"
	}

	INSTALL_ROOT=$(realpath -m "$INSTALL_ROOT")
	BIN_DIR=$(realpath -m "$BIN_DIR")
	APP_DIR=$(realpath -m "$APP_DIR")

	current_version() {
		if [ -L "$INSTALL_ROOT/current" ]; then
			basename "$(readlink "$INSTALL_ROOT/current")"
		fi
	}

	previous_version() {
		if [ -L "$INSTALL_ROOT/previous" ]; then
			basename "$(readlink "$INSTALL_ROOT/previous")"
		fi
	}

	acquire_lock_if_requested() {
		if [ -n "$LOCK_FILE" ]; then
			need_cmd flock
			echo "Waiting for Veloverse to exit..."
			mkdir -p "$(dirname "$LOCK_FILE")"
			exec 9>"$LOCK_FILE"
			if ! flock -w 60 9; then
				die "timed out waiting for Veloverse to exit (lock: $LOCK_FILE)"
			fi
			LOCK_HELD=1
		fi
	}

	release_lock() {
		if [ "$LOCK_HELD" -eq 1 ]; then
			flock -u 9 || true
			exec 9>&-
			LOCK_HELD=0
		fi
	}

	flip_symlink() {
		local link_name=$1
		local target_ver=$2
		[ -x "$INSTALL_ROOT/versions/$target_ver/Veloverse.sh" ] ||
			die "target version $target_ver is missing Veloverse.sh"
		ln -s "versions/$target_ver" "$INSTALL_ROOT/${link_name}.new.$$"
		mv -Tf "$INSTALL_ROOT/${link_name}.new.$$" "$INSTALL_ROOT/$link_name"
	}

	write_launchers() {
		mkdir -p "$BIN_DIR" "$APP_DIR"
		{
			printf '#!/usr/bin/env bash\nset -euo pipefail\n'
			printf 'ROOT=%q\n' "$INSTALL_ROOT"
			cat <<'WRAP'
case "${1:-}" in
  --update|--upgrade)
    exec "$ROOT/current/update.sh" --upgrade --dir "$ROOT" "${@:2}"
    ;;
  --check-update|--check)
    exec "$ROOT/current/update.sh" --check --dir "$ROOT" "${@:2}"
    ;;
  --rollback)
    exec "$ROOT/current/update.sh" --rollback --dir "$ROOT" "${@:2}"
    ;;
esac
exec "$ROOT/current/Veloverse.sh" "$@"
WRAP
		} >"$BIN_DIR/veloverse"
		chmod +x "$BIN_DIR/veloverse"

		local exec_escaped=${BIN_DIR//\\/\\\\}
		exec_escaped=${exec_escaped//\"/\\\"}
		cat >"$APP_DIR/veloverse.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Veloverse
Comment=Open-world indoor cycling simulator
Exec="${exec_escaped}/veloverse"
Terminal=false
Categories=Game;SportsGame;
EOF
	}

	verify_manifest_sig() {
		local manifest=$1
		local sig_file=$2
		if [ -z "$PUBKEY_ED25519" ]; then
			return 0
		fi
		need_cmd openssl
		local ssl_major
		ssl_major=$(openssl version | awk '{print $2}' | cut -d. -f1)
		if [ "${ssl_major:-0}" -lt 3 ]; then
			die "Ed25519 verification requires OpenSSL 3+ (found: $(openssl version))"
		fi
		local sig_b64
		sig_b64=$(python3 -I -c '
import json, sys
d = json.load(open(sys.argv[1]))
print(d.get("signatures", {}).get("ed25519", ""))
' "$sig_file")
		[ -n "$sig_b64" ] || die "missing ed25519 signature in $sig_file"
		local tmp
		tmp=$(mktemp -d)
		{
			printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'
			printf '%s' "$PUBKEY_ED25519" | base64 -d
		} >"$tmp/pub.der"
		printf '%s' "$sig_b64" | base64 -d >"$tmp/sig.bin"
		if ! openssl pkeyutl -verify -pubin -keyform DER -inkey "$tmp/pub.der" -rawin -in "$manifest" -sigfile "$tmp/sig.bin" >/dev/null 2>&1; then
			rm -rf "$tmp"
			die "manifest Ed25519 signature verification FAILED — aborting"
		fi
		rm -rf "$tmp"
	}

	if [ "$MODE" = "rollback" ]; then
		acquire_lock_if_requested
		local cur prev
		cur=$(current_version || true)
		prev=$(previous_version || true)
		[ -n "$prev" ] || die "no previous version recorded in $INSTALL_ROOT/previous"
		[ "$prev" != "$cur" ] || die "previous version equals current ($cur)"
		flip_symlink current "$prev"
		if [ -n "$cur" ] && [ -x "$INSTALL_ROOT/versions/$cur/Veloverse.sh" ]; then
			flip_symlink previous "$cur"
		fi
		release_lock
		echo "Rolled back Veloverse: ${cur:-none} -> $prev"
		exit 0
	fi

	local arch os
	arch=$(uname -m)
	os=$(uname -s)
	[ "$os" = "Linux" ] || die "this installer is for Linux (detected: $os)"
	[ "$arch" = "x86_64" ] || die "Veloverse currently supports x86_64 Linux (detected: $arch)"

	need_cmd curl
	need_cmd python3
	need_cmd sha256sum
	need_cmd tar
	need_cmd xz

	acquire_lock_if_requested

	local tmp_meta
	tmp_meta=$(mktemp -d)
	# shellcheck disable=SC2064
	trap "rm -rf '$tmp_meta'" EXIT

	echo "Checking $MANIFEST_URL..."
	curl -fsSL --retry 3 "$MANIFEST_URL" -o "$tmp_meta/latest.json"
	if [ -n "$PUBKEY_ED25519" ]; then
		curl -fsSL --retry 3 "${MANIFEST_URL}.sig" -o "$tmp_meta/latest.json.sig"
		verify_manifest_sig "$tmp_meta/latest.json" "$tmp_meta/latest.json.sig"
	fi

	local cur LATEST_VER NOTES_URL ARCHIVE_SHA TOTAL_BYTES UNPACKED_BYTES PART_COUNT IS_NEWER
	cur=$(current_version || true)

	# Validate manifest fields strictly and compare semver safely in python3 -I.
	eval "$(
		python3 -I - "$tmp_meta/latest.json" "$cur" "${VELOVERSE_ALLOW_LOCAL_HTTP:-0}" <<'PY'
import json, re, shlex, sys

m = json.load(open(sys.argv[1]))
cur = sys.argv[2]
allow_local = sys.argv[3] == "1"

ver = str(m.get("version", ""))
if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?", ver):
    sys.exit(f"invalid manifest version: {ver!r}")

p = m.get("platforms", {}).get("linux-x86_64")
if not p or not p.get("parts"):
    sys.exit("manifest has no linux-x86_64 parts")

for part in p["parts"]:
    name = str(part.get("name", ""))
    url = str(part.get("url", ""))
    sha = str(part.get("sha256", ""))
    if not re.fullmatch(r"[A-Za-z0-9._-]+", name):
        sys.exit(f"invalid part name: {name!r}")
    if not (url.startswith("https://") or (allow_local and url.startswith("http://127.0.0.1:"))):
        sys.exit(f"unsafe part URL: {url!r}")
    if not re.fullmatch(r"[0-9a-f]{64}", sha):
        sys.exit(f"invalid part sha256 for {name!r}")

archive_sha = str(p.get("archive_sha256", ""))
if archive_sha and not re.fullmatch(r"[0-9a-f]{64}", archive_sha):
    sys.exit(f"invalid archive_sha256: {archive_sha!r}")

def parse_sv(s):
    s = s.strip().lstrip("vV").split("+", 1)[0]
    pre = ""
    if "-" in s:
        s, pre = s.split("-", 1)
    nums = [int(x) for x in s.split(".")]
    while len(nums) < 3:
        nums.append(0)
    pre_parts = []
    if pre:
        for tok in pre.split("."):
            pre_parts.append((0, int(tok)) if tok.isdigit() else (1, tok))
    return (tuple(nums[:3]), 1 if not pre else 0, pre_parts)

is_newer = 1
if cur:
    try:
        is_newer = 1 if parse_sv(ver) > parse_sv(cur) else 0
    except Exception:
        is_newer = 1

print(f"LATEST_VER={shlex.quote(ver)}")
print(f"NOTES_URL={shlex.quote(str(m.get('notes_url', '')))}")
print(f"ARCHIVE_SHA={shlex.quote(archive_sha)}")
print(f"TOTAL_BYTES={int(p.get('total_bytes', 0))}")
print(f"UNPACKED_BYTES={int(p.get('unpacked_bytes', 0))}")
print(f"PART_COUNT={len(p['parts'])}")
print(f"IS_NEWER={is_newer}")
PY
	)"

	if [ "$MODE" = "check" ]; then
		echo "Installed: ${cur:-none}"
		echo "Latest:    $LATEST_VER"
		[ -n "$NOTES_URL" ] && echo "Notes:     $NOTES_URL"
		release_lock
		exit 0
	fi

	if [ "$FORCE" -eq 0 ] && [ -n "$cur" ] && [ "$cur" = "$LATEST_VER" ]; then
		echo "Veloverse $LATEST_VER is already installed at $INSTALL_ROOT/current."
		release_lock
		if [ "$RELAUNCH" -eq 1 ]; then
			nohup "$INSTALL_ROOT/current/Veloverse.sh" >/dev/null 2>&1 &
		fi
		exit 0
	fi

	# Downgrade guard: never install an older version in --upgrade mode unless --force is passed.
	if [ "$MODE" = "upgrade" ] && [ "$FORCE" -eq 0 ] && [ -n "$cur" ] && [ "$IS_NEWER" -eq 0 ]; then
		release_lock
		die "refusing to downgrade from $cur to $LATEST_VER (pass --force to override)"
	fi

	mkdir -p "$INSTALL_ROOT/versions" "$INSTALL_ROOT/.download/$LATEST_VER"

	local need_bytes avail_bytes
	need_bytes=$((TOTAL_BYTES + UNPACKED_BYTES + 536870912))
	avail_bytes=$(df -PB1 "$INSTALL_ROOT" | awk 'NR==2 {print $4}')
	if [ -n "$avail_bytes" ] && [ "$avail_bytes" -lt "$need_bytes" ]; then
		local need_gb avail_gb
		need_gb=$(((need_bytes + 1073741823) / 1073741824))
		avail_gb=$((avail_bytes / 1073741824))
		die "not enough free disk space in $INSTALL_ROOT (need ~${need_gb} GB, have ${avail_gb} GB)"
	fi

	local dl_dir="$INSTALL_ROOT/.download/$LATEST_VER"
	echo "Downloading Veloverse $LATEST_VER ($PART_COUNT part(s))..."

	local -a part_files=()
	while IFS=$'\t' read -r pname purl psha pbytes; do
		local dest="$dl_dir/$pname"
		part_files+=("$dest")
		if [ -f "$dest" ]; then
			if [ "$(sha256sum "$dest" | awk '{print $1}')" = "$psha" ]; then
				echo "  verified cached $pname"
				continue
			fi
			# If cached file is already >= expected size (or corrupt), discard before curl so
			# --continue-at - cannot hit HTTP 416 or append onto a bad prefix.
			local cur_sz
			cur_sz=$(stat -c%s "$dest" 2>/dev/null || echo 0)
			if [ "$pbytes" -gt 0 ] && [ "$cur_sz" -ge "$pbytes" ]; then
				rm -f "$dest"
			fi
		fi
		echo "  fetching $pname..."
		curl -fL --retry 3 --continue-at - "$purl" -o "$dest"
		local got
		got=$(sha256sum "$dest" | awk '{print $1}')
		if [ "$got" != "$psha" ]; then
			rm -f "$dest"
			die "SHA-256 mismatch for $pname (expected $psha, got $got)"
		fi
	done < <(
		python3 -I - "$tmp_meta/latest.json" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
for part in m["platforms"]["linux-x86_64"]["parts"]:
    print(f"{part['name']}\t{part['url']}\t{part['sha256']}\t{int(part.get('bytes', 0))}")
PY
	)

	local staging="$INSTALL_ROOT/versions/.staging-$LATEST_VER-$$"
	rm -rf "$staging"
	mkdir -p "$staging"

	echo "Extracting Veloverse $LATEST_VER..."
	# Stream-extract parts in exact manifest order, verifying full archive SHA-256 on the fly.
	local hash_fifo="$tmp_meta/archive.sha256"
	cat "${part_files[@]}" | tee >(sha256sum | awk '{print $1}' >"$hash_fifo") | xz -d | tar -x --strip-components=1 -C "$staging"
	if [ -n "$ARCHIVE_SHA" ]; then
		local got_archive_sha
		got_archive_sha=$(cat "$hash_fifo")
		if [ "$got_archive_sha" != "$ARCHIVE_SHA" ]; then
			rm -rf "$staging"
			die "assembled archive SHA-256 mismatch (expected $ARCHIVE_SHA, got $got_archive_sha)"
		fi
	fi

	# Ensure the bundled update.sh is present even if an older archive omitted it.
	if [ ! -x "$staging/update.sh" ] && [ -r "$0" ] && [ -f "$0" ]; then
		cp "$0" "$staging/update.sh" 2>/dev/null || true
		chmod +x "$staging/update.sh" 2>/dev/null || true
	fi

	local final_dir="$INSTALL_ROOT/versions/$LATEST_VER"
	rm -rf "$final_dir"
	mv "$staging" "$final_dir"

	if [ -n "$cur" ] && [ "$cur" != "$LATEST_VER" ] && [ -x "$INSTALL_ROOT/versions/$cur/Veloverse.sh" ]; then
		flip_symlink previous "$cur"
	fi
	flip_symlink current "$LATEST_VER"
	write_launchers

	# Clean up downloaded parts and prune versions other than current and previous.
	rm -rf "$dl_dir"
	rmdir "$INSTALL_ROOT/.download" 2>/dev/null || true

	local keep_prev
	keep_prev=$(previous_version || true)
	for d in "$INSTALL_ROOT/versions"/*; do
		[ -d "$d" ] || continue
		local v
		v=$(basename "$d")
		if [ "$v" != "$LATEST_VER" ] && [ "$v" != "$keep_prev" ]; then
			rm -rf "$d"
		fi
	done

	release_lock

	echo "Installed Veloverse $LATEST_VER -> $INSTALL_ROOT/current"
	if [[ ":$PATH:" != *":$BIN_DIR:"* ]]; then
		echo "Note: $BIN_DIR is not in your PATH. Add it or run: $BIN_DIR/veloverse"
	else
		echo "Run 'veloverse' to ride."
	fi

	if [ "$RELAUNCH" -eq 1 ]; then
		echo "Relaunching Veloverse $LATEST_VER..."
		nohup "$INSTALL_ROOT/current/Veloverse.sh" >/dev/null 2>&1 &
	fi
}

main "$@"
