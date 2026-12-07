#!/usr/bin/env bash
# Keygen, sign, and verify Veloverse release manifests (latest.json) using Ed25519.
# Keep the private key outside git (default: ~/.config/veloverse/release-signing.key).
#
# Usage:
#   scripts/release_sign.sh keygen [KEY_PATH]
#   scripts/release_sign.sh pubkey [KEY_PATH]
#   scripts/release_sign.sh sign   FILE [KEY_PATH]   # writes FILE.sig (JSON with signatures.ed25519)
#   scripts/release_sign.sh verify FILE PUBKEY_B64   # verifies FILE against FILE.sig
set -euo pipefail

cmd=${1:-}
default_key=${VELOVERSE_SIGN_KEY:-"$HOME/.config/veloverse/release-signing.key"}

die() {
	echo "release_sign.sh: $*" >&2
	exit 1
}

pubkey_b64() {
	local key=$1
	openssl pkey -in "$key" -pubout -outform DER 2>/dev/null | tail -c 32 | base64 -w0
}

case "$cmd" in
keygen)
	key=${2:-$default_key}
	[ ! -e "$key" ] || die "key already exists at $key (remove it first to regenerate)"
	mkdir -p "$(dirname "$key")"
	umask 077
	openssl genpkey -algorithm ED25519 -out "$key"
	chmod 600 "$key"
	pub=$(pubkey_b64 "$key")
	echo "Private key written to: $key (keep this out of git and backed up safely)"
	echo "Ed25519 public key (base64, 32 bytes):"
	echo "$pub"
	;;
pubkey)
	key=${2:-$default_key}
	[ -r "$key" ] || die "cannot read key: $key"
	pubkey_b64 "$key"
	echo
	;;
sign)
	file=${2:?usage: release_sign.sh sign FILE [KEY_PATH]}
	key=${3:-$default_key}
	[ -r "$file" ] || die "cannot read file: $file"
	[ -r "$key" ] || die "cannot read key: $key"
	sig_b64=$(openssl pkeyutl -sign -inkey "$key" -rawin -in "$file" | base64 -w0)
	pub=$(pubkey_b64 "$key")
	cat >"$file.sig" <<EOF
{
  "format": 1,
  "signatures": {
    "ed25519": "$sig_b64"
  },
  "public_keys": {
    "ed25519": "$pub"
  }
}
EOF
	echo "Signed $file -> $file.sig"
	;;
verify)
	file=${2:?usage: release_sign.sh verify FILE PUBKEY_B64}
	pub_b64=${3:?usage: release_sign.sh verify FILE PUBKEY_B64}
	[ -r "$file" ] || die "cannot read file: $file"
	[ -r "$file.sig" ] || die "missing signature file: $file.sig"
	sig_b64=$(python3 -I -c '
import json, sys
d = json.load(open(sys.argv[1]))
print(d.get("signatures", {}).get("ed25519", ""))
' "$file.sig")
	[ -n "$sig_b64" ] || die "no ed25519 signature in $file.sig"
	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT
	# Wrap 32-byte raw Ed25519 public key in SubjectPublicKeyInfo DER prefix (302a300506032b6570032100).
	{
		printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'
		printf '%s' "$pub_b64" | base64 -d
	} >"$tmp/pub.der"
	printf '%s' "$sig_b64" | base64 -d >"$tmp/sig.bin"
	openssl pkeyutl -verify -pubin -keyform DER -inkey "$tmp/pub.der" -rawin -in "$file" -sigfile "$tmp/sig.bin"
	;;
*)
	die "usage: release_sign.sh {keygen|pubkey|sign|verify} ..."
	;;
esac
