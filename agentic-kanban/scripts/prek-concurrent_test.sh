#!/usr/bin/env bash
# Verifies that concurrent git commits using prek hooks do not wait on each
# other's hooks, including across the devShell (0.6.x) and system (0.5.x) prek
# versions sharing one HOME, and that a first run with an empty HOME works.
#
#   scripts/prek-concurrent_test.sh    (inside the devShell, after flake.nix)
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
dev_prek=${PREK_DEV:-$(command -v prek)}
sys_prek=${PREK_SYS:-/run/current-system/sw/bin/prek}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/prek-concurrent.XXXXXX")
pids=()
finish() {
	local pid
	for pid in "${pids[@]}"; do kill -TERM "$pid" 2>/dev/null || true; done
	wait 2>/dev/null || true
	rm -rf "$tmp"
}
trap finish EXIT

fail() {
	echo "FAIL: $*" >&2
	tail -n 40 "$tmp"/*.log >&2 2>/dev/null || true
	exit 1
}

wait_for() {
	local file=$1 desc=$2
	for _ in $(seq 100); do
		[ -e "$file" ] && return 0
		sleep 0.1
	done
	fail "timed out waiting for $desc ($file)"
}

dev_ver=$("$dev_prek" --version | awk '{print $2}')
dev_mm=$(cut -d. -f1-2 <<<"$dev_ver")
empty_home=$tmp/home
mkdir -p "$empty_home"

# Isolated git repo + two worktrees with a local hook runner script.
repo=$tmp/repo
git init -q -b main "$repo"
git -C "$repo" config user.name test
git -C "$repo" config user.email test@example.invalid
git -C "$repo" config commit.gpgsign false
echo base >"$repo/file.txt"
cat >"$repo/.pre-commit-config.yaml" <<'EOF'
repos:
  - repo: local
    hooks:
      - id: pre-commit-only
        name: pre-commit only
        entry: "true"
        language: system
        stages: [pre-commit]
EOF
git -C "$repo" add file.txt .pre-commit-config.yaml
git -C "$repo" commit -q --no-verify -m init
git -C "$repo" worktree add -q -b wt-a "$tmp/wt-a" main
git -C "$repo" worktree add -q -b wt-b "$tmp/wt-b" main

setup_hook() {
	local wt=$1 script=$2
	cat >"$wt/.pre-commit-config.yaml" <<EOF
repos:
  - repo: local
    hooks:
      - id: test-hook
        name: test hook
        entry: $script
        language: script
        always_run: true
        pass_filenames: false
EOF
	git -C "$wt" add .pre-commit-config.yaml
}

commit_with_prek() {
	local wt=$1 bin=$2 log=$3
	shift 3
	(
		cd "$wt"
		echo change >>file.txt
		git add file.txt
		# Use the prek shim directly via hook-impl (mirrors core.hooksPath)
		# without changing git config.
		env -u PREK_HOME -u XDG_CACHE_HOME HOME="$empty_home" "$@" \
			"$bin" hook-impl --hook-type=pre-commit >/dev/null 2>"$log"
	)
}

# 1. Empty HOME first run with devShell prek creates ~/.cache/prek-<major.minor>
#    and leaves the default ~/.cache/prek untouched.
cat >"$tmp/noop.sh" <<'EOF'
#!/usr/bin/env bash
exit 0
EOF
chmod +x "$tmp/noop.sh"
setup_hook "$tmp/wt-a" "$tmp/noop.sh"
commit_with_prek "$tmp/wt-a" "$dev_prek" "$tmp/empty.log" || fail "empty HOME first run failed"
[ -d "$empty_home/.cache/prek-$dev_mm" ] || fail "expected $empty_home/.cache/prek-$dev_mm to be created"
[ ! -e "$empty_home/.cache/prek" ] || fail "devShell prek should not touch default $empty_home/.cache/prek"

# 2. Explicit PREK_HOME override is preserved.
custom_home=$tmp/custom-prek
(
	cd "$tmp/wt-a"
	env -u XDG_CACHE_HOME HOME="$empty_home" PREK_HOME="$custom_home" \
		"$dev_prek" run --all-files >/dev/null 2>"$tmp/custom.log"
) || fail "explicit PREK_HOME run failed"
[ -d "$custom_home" ] || fail "expected explicit PREK_HOME $custom_home to be created"

# 3. Two worktrees committing at once with the same devShell prek overlap
#    (neither waits for the other's hook).
cat >"$tmp/same-a.sh" <<EOF
#!/usr/bin/env bash
: >"$tmp/same-a.started"
for _ in \$(seq 100); do
	[ -e "$tmp/same-b.started" ] && exit 0
	sleep 0.1
done
echo "wt-b never started while wt-a hook was running" >&2
exit 1
EOF
cat >"$tmp/same-b.sh" <<EOF
#!/usr/bin/env bash
: >"$tmp/same-b.started"
exit 0
EOF
chmod +x "$tmp/same-a.sh" "$tmp/same-b.sh"
setup_hook "$tmp/wt-a" "$tmp/same-a.sh"
setup_hook "$tmp/wt-b" "$tmp/same-b.sh"

commit_with_prek "$tmp/wt-a" "$dev_prek" "$tmp/same-a.log" &
pid_a=$!
pids+=("$pid_a")
wait_for "$tmp/same-a.started" "wt-a same-version hook"
commit_with_prek "$tmp/wt-b" "$dev_prek" "$tmp/same-b.log" &
pid_b=$!
pids+=("$pid_b")
wait "$pid_a" || fail "same-version wt-a blocked waiting for wt-b"
wait "$pid_b" || fail "same-version wt-b failed"
pids=()

# 4. Cross-version: devShell prek (0.6.x) holding a hook open must not block
#    system prek (0.5.x) sharing the same HOME. Without version-scoped
#    PREK_HOME this deadlocks until same-a times out (0.6 holds LOCK_SH on
#    .lock for the whole run while 0.5 wants LOCK_EX).
if [ -x "$sys_prek" ]; then
	sys_ver=$("$sys_prek" --version | awk '{print $2}')
	sys_mm=$(cut -d. -f1-2 <<<"$sys_ver")
	if [ "$sys_mm" != "$dev_mm" ]; then
		cat >"$tmp/cross-a.sh" <<EOF
#!/usr/bin/env bash
: >"$tmp/cross-a.started"
for _ in \$(seq 100); do
	[ -e "$tmp/cross-b.done" ] && exit 0
	sleep 0.1
done
echo "system prek ($sys_ver) blocked behind devShell prek ($dev_ver)" >&2
exit 1
EOF
		cat >"$tmp/cross-b.sh" <<EOF
#!/usr/bin/env bash
: >"$tmp/cross-b.done"
exit 0
EOF
		chmod +x "$tmp/cross-a.sh" "$tmp/cross-b.sh"
		setup_hook "$tmp/wt-a" "$tmp/cross-a.sh"
		setup_hook "$tmp/wt-b" "$tmp/cross-b.sh"

		commit_with_prek "$tmp/wt-a" "$dev_prek" "$tmp/cross-a.log" &
		pid_a=$!
		pids+=("$pid_a")
		wait_for "$tmp/cross-a.started" "wt-a cross-version hook"
		commit_with_prek "$tmp/wt-b" "$sys_prek" "$tmp/cross-b.log" &
		pid_b=$!
		pids+=("$pid_b")
		wait "$pid_a" || fail "cross-version deadlock: $sys_ver blocked behind $dev_ver"
		wait "$pid_b" || fail "cross-version wt-b ($sys_ver) failed"
		pids=()
		[ -d "$empty_home/.cache/prek" ] || fail "expected system prek to use $empty_home/.cache/prek"

		# 5. Cross-version post-checkout: git worktree add running system prek
		#    (0.5.x) post-checkout must not block behind devShell prek (0.6.x)
		#    holding a hook open. Uses -c core.hooksPath on the throwaway
		#    command only (leaves git config untouched).
		mkdir -p "$tmp/pc-hooks"
		cat >"$tmp/pc-hooks/post-checkout" <<EOF
#!/usr/bin/env bash
env -u PREK_HOME -u XDG_CACHE_HOME HOME="$empty_home" \
	"$sys_prek" -vv --log-file "$tmp/cross-pc-b.trace" hook-impl --hook-type=post-checkout -- "\$@" >/dev/null 2>"$tmp/cross-pc-b.log"
rc=\$?
: >"$tmp/cross-pc-b.done"
exit \$rc
EOF
		cat >"$tmp/cross-pc-a.sh" <<EOF
#!/usr/bin/env bash
: >"$tmp/cross-pc-a.started"
for _ in \$(seq 100); do
	[ -e "$tmp/cross-pc-b.done" ] && exit 0
	sleep 0.1
done
echo "post-checkout ($sys_ver) blocked behind devShell prek ($dev_ver)" >&2
exit 1
EOF
		chmod +x "$tmp/pc-hooks/post-checkout" "$tmp/cross-pc-a.sh"
		setup_hook "$tmp/wt-a" "$tmp/cross-pc-a.sh"

		commit_with_prek "$tmp/wt-a" "$dev_prek" "$tmp/cross-pc-a.log" &
		pid_a=$!
		pids+=("$pid_a")
		wait_for "$tmp/cross-pc-a.started" "wt-a cross-version post-checkout holder"
		git -C "$repo" -c "core.hooksPath=$tmp/pc-hooks" worktree add -q -b wt-pc "$tmp/wt-pc" main &
		pid_b=$!
		pids+=("$pid_b")
		wait "$pid_a" || fail "cross-version post-checkout deadlock: $sys_ver blocked behind $dev_ver"
		wait "$pid_b" || fail "git worktree add post-checkout ($sys_ver) failed"
		pids=()
		grep -q 'Acquired lock resource="store"' "$tmp/cross-pc-b.trace" ||
			fail "post-checkout did not exercise prek store lock (trace: $(cat "$tmp/cross-pc-b.trace" 2>/dev/null))"
		echo "PASS (dev=$dev_ver sys=$sys_ver)"
	else
		echo "PASS (dev=$dev_ver; sys=$sys_ver matches major.minor, skipped cross-version)"
	fi
else
	echo "PASS (dev=$dev_ver; no $sys_prek, skipped cross-version)"
fi
