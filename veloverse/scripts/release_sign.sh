#!/usr/bin/env bash
# Pure-Go hybrid Ed25519 + NIST FIPS 204 ML-DSA-65 manifest signing wrapper (zero OpenSSL).
#
# Usage:
#   scripts/release_sign.sh keygen [--import-ed25519 PEM] [KEY_PATH]
#   scripts/release_sign.sh pubkey [KEY_PATH]
#   scripts/release_sign.sh sign   FILE [KEY_PATH]
#   scripts/release_sign.sh verify FILE ED25519_PUB_B64 [MLDSA65_PUB_B64]
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
exec go -C "$here" run ./cmd/veloverse-sign "$@"
