#!/bin/sh
# Regression tests for tools/scripts/run-vinder.sh.
set -eu

repo_root=$(CDPATH='' cd -- "$(dirname "$0")/../.." && pwd)
script="$repo_root/tools/scripts/run-vinder.sh"

tmp=$(mktemp -d)
cleanup() {
	rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

# Stub go records GOPATH, GOMODCACHE and args without touching the network.
mkdir -p "$tmp/bin"
cat >"$tmp/bin/go" <<'EOF'
#!/bin/sh
if [ "${1:-}" = "env" ] && [ "${2:-}" = "GOPATH" ]; then
	printf '%s\n' "${FAKE_GOENV_GOPATH:-$HOME/go}"
	exit 0
fi
if [ "${1:-}" = "env" ] && [ "${2:-}" = "GOMODCACHE" ]; then
	printf '%s\n' "${FAKE_GOENV_GOMODCACHE:-$HOME/go/pkg/mod}"
	exit 0
fi
printf 'GOPATH=%s\nGOMODCACHE=%s\nARGS=%s\n' "${GOPATH:-}" "${GOMODCACHE:-}" "$*"
EOF
chmod +x "$tmp/bin/go"

fail() {
	printf 'FAIL: %s\n' "$1" >&2
	exit 1
}

assert_contains() {
	haystack="$1"
	needle="$2"
	msg="$3"
	case "$haystack" in
	*"$needle"*) ;;
	*) fail "$msg (got: $haystack)" ;;
	esac
}

sys_path="$tmp/bin:$PATH"

# 1. Writable GOPATH is left untouched.
home1="$tmp/case1/home"
mkdir -p "$home1/custom/pkg/sumdb/sum.golang.org"
out=$(env -i HOME="$home1" GOPATH="$home1/custom" PATH="$sys_path" sh "$script" check --all)
assert_contains "$out" "GOPATH=$home1/custom" "writable GOPATH should be preserved"
assert_contains "$out" "ARGS=run ./vinder check --all" "args should pass through"

# 2. Read-only GOPATH with writable $HOME/go redirects to $HOME/go.
if command -v bwrap >/dev/null 2>&1; then
	home2="$tmp/case2/home"
	mkdir -p "$home2/.go/pkg/sumdb/sum.golang.org" "$home2/go/pkg/sumdb"
	: >"$home2/.go/pkg/sumdb/sum.golang.org/latest"
	out=$(bwrap --ro-bind / / --dev-bind /dev /dev --proc /proc --tmpfs /tmp \
		--ro-bind "$tmp" "$tmp" \
		--bind "$home2/go" "$home2/go" \
		-- env -i HOME="$home2" GOPATH="$home2/.go" GOMODCACHE="$home2/go/pkg/mod" PATH="$sys_path" sh "$script" check --all)
	assert_contains "$out" "GOPATH=$home2/go" "read-only ~/.go should redirect to writable ~/go"
	assert_contains "$out" "GOMODCACHE=$home2/go/pkg/mod" "explicit GOMODCACHE should be preserved"

	# 3. Read-only GOPATH and read-only $HOME/go redirects to a temp GOPATH and preserves GOMODCACHE.
	home3="$tmp/case3/home"
	mkdir -p "$home3/.go/pkg/sumdb/sum.golang.org" "$home3/go/pkg/sumdb/sum.golang.org"
	: >"$home3/.go/pkg/sumdb/sum.golang.org/latest"
	: >"$home3/go/pkg/sumdb/sum.golang.org/latest"
	out=$(bwrap --ro-bind / / --dev-bind /dev /dev --proc /proc --tmpfs /tmp \
		--ro-bind "$tmp" "$tmp" \
		-- env -i HOME="$home3" GOPATH="$home3/.go" FAKE_GOENV_GOMODCACHE="$home3/go/pkg/mod" PATH="$sys_path" sh "$script" audit --all)
	case "$out" in
	*"GOPATH=/tmp/vinder-gopath."*) ;;
	*) fail "both ~/.go and ~/go read-only should use temp GOPATH (got: $out)" ;;
	esac
	assert_contains "$out" "GOMODCACHE=$home3/go/pkg/mod" "temp GOPATH should preserve original GOMODCACHE"
	assert_contains "$out" "ARGS=run ./vinder audit --all" "audit args should pass through"

	# 4. Unset GOPATH resolves via go env and still redirects when read-only.
	out=$(bwrap --ro-bind / / --dev-bind /dev /dev --proc /proc --tmpfs /tmp \
		--ro-bind "$tmp" "$tmp" \
		--bind "$home2/go" "$home2/go" \
		-- env -i HOME="$home2" FAKE_GOENV_GOPATH="$home2/.go" PATH="$sys_path" sh "$script" check --all)
	assert_contains "$out" "GOPATH=$home2/go" "unset GOPATH resolving to read-only ~/.go should redirect to writable ~/go"
else
	printf 'SKIP: bwrap not available for read-only bind cases\n' >&2
fi

printf 'PASS: run-vinder.sh\n'
