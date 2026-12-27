#!/bin/sh
# Runs vinder from source with a writable GOPATH for Go's sumdb verification.
#
# Because vinder hooks use `language: bun`, prek runs `go` from PATH with
# GOTOOLCHAIN=auto. When system Go is older than go.work, Go switches to the
# matching toolchain and writes $GOPATH/pkg/sumdb/sum.golang.org/latest even
# when GOMODCACHE is writable and already cached. Sandboxed workers leave
# ~/.go read-only, so a shell profile that exports GOPATH=~/.go breaks commits
# and rebases. Keep checksum verification on; only redirect GOPATH to a
# writable directory ($HOME/go, else a temp dir) when its sumdb path is not
# writable.
set -eu

is_sumdb_writable() {
	target="$1/pkg/sumdb/sum.golang.org"
	latest="$target/latest"
	if [ -e "$latest" ]; then
		[ -w "$latest" ] && [ -w "$target" ]
		return
	fi
	d="$target"
	while [ ! -e "$d" ]; do
		case "$d" in
		*/*) parent="${d%/*}" ;;
		*) return 1 ;;
		esac
		[ -z "$parent" ] && parent="/"
		[ "$parent" = "$d" ] && return 1
		d="$parent"
	done
	[ -d "$d" ] && [ -w "$d" ]
}

gopath="${GOPATH:-}"
if [ -z "$gopath" ]; then
	gopath=$(GOTOOLCHAIN=local go env GOPATH 2>/dev/null || printf '%s/go' "${HOME:-}")
fi

tmpdir=""
cleanup() {
	if [ -n "$tmpdir" ]; then
		rm -rf "$tmpdir"
	fi
}
trap cleanup EXIT INT TERM

if [ -z "$gopath" ] || ! is_sumdb_writable "$gopath"; then
	if [ -n "${HOME:-}" ] && is_sumdb_writable "$HOME/go"; then
		GOPATH="$HOME/go"
		export GOPATH
	else
		# Preserve GOMODCACHE when switching to a temp GOPATH so an
		# already-cached toolchain/module tree is reused offline.
		if [ -z "${GOMODCACHE:-}" ]; then
			orig_modcache=$(GOTOOLCHAIN=local go env GOMODCACHE 2>/dev/null || true)
			if [ -n "$orig_modcache" ]; then
				GOMODCACHE="$orig_modcache"
				export GOMODCACHE
			fi
		fi
		tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/vinder-gopath.XXXXXX")
		GOPATH="$tmpdir"
		export GOPATH
	fi
fi

go run ./vinder "$@"
