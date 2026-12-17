#!/usr/bin/env bash
# Proof of concept for docs/guide/eval-suite.md: one deterministic prompt
# scenario end-to-end against a throwaway `kanban serve --in-memory`.
#
# Scenario: auto-review prompt + verdict. A scripted `opencode` shim records
# the worker argv, commits a change on the ticket branch, and reports the turn
# finished. The server then runs the fresh-context reviewer (the same shim in
# `opencode run` mode), which records its stdin prompt and answers LGTM. We
# assert the recorded prompts/argv and the server's ticket note.
#
# Isolation: every path is under a fresh temp dir (HOME, XDG dirs, data dir,
# worktrees, config); the server listens on a random loopback port and never on
# 7474; no live kanban state or binary is touched.
set -euo pipefail

repo_root=$(cd "$(dirname "$0")/.." && pwd)
poc_dir=$(mktemp -d "${TMPDIR:-/tmp}/kanban-eval-poc.XXXXXX")
port=$((20000 + ($$ % 20000)))
server_pid=""

cleanup() {
	if [ -n "$server_pid" ]; then
		kill "$server_pid" 2>/dev/null || true
		wait "$server_pid" 2>/dev/null || true
	fi
	rm -rf "$poc_dir"
}
trap cleanup EXIT

if [ "$port" -eq 7474 ]; then
	port=17474
fi

fail() {
	echo "eval-poc: FAIL: $*" >&2
	if [ -f "$poc_dir/server.log" ]; then
		echo "--- server log ---" >&2
		tail -n 40 "$poc_dir/server.log" >&2
	fi
	exit 1
}

expect_file() {
	local file=$1 needle=$2 what=$3
	grep -qF -- "$needle" "$file" || fail "$what missing $needle in $file"
}

# Build the server under the caller's normal environment first, so Go's build
# cache stays where it is; everything after this runs with an isolated HOME.
(cd "$repo_root" && go build -o "$poc_dir/kanban" .)

mkdir -p "$poc_dir/home" "$poc_dir/bin" "$poc_dir/data" \
	"$poc_dir/xdg-config" "$poc_dir/xdg-data" "$poc_dir/xdg-state" "$poc_dir/xdg-cache"
export HOME="$poc_dir/home"
export XDG_CONFIG_HOME="$poc_dir/xdg-config"
export XDG_DATA_HOME="$poc_dir/xdg-data"
export XDG_STATE_HOME="$poc_dir/xdg-state"
export XDG_CACHE_HOME="$poc_dir/xdg-cache"
export KANBAN_CONFIG="$poc_dir/kanban.toml"
export KANBAN_BOARD_COMMIT=0
export KANBAN_AGENTS_BIN="$poc_dir/bin"
: >"$KANBAN_CONFIG"
cat >"$HOME/.gitconfig" <<'EOF'
[user]
	name = Eval PoC
	email = eval-poc@example.invalid
[init]
	defaultBranch = main
EOF

repository="$poc_dir/repo"
mkdir -p "$repository/.board/tickets"
git -C "$repository" init -q -b main
cat >"$repository/.board/board.json" <<'EOF'
{
  "version": 1,
  "name": "EvalBench",
  "columns": ["Backlog", "Ready", "Doing", "Review", "Done"],
  "director": {
    "auto_review": {
      "enabled": true,
      "for": ["opencode"],
      "reviewer": "opencode",
      "max_rounds": 2,
      "timeout": "2m"
    }
  }
}
EOF
cat >"$repository/.board/tickets/feature.json" <<'EOF'
{
  "title": "Feature",
  "column": "Ready",
  "rank": 1,
  "body": "TICKET-BODY-MARKER: add answer.txt.",
  "notes": [
    {"at": "2026-01-01T00:00:00Z", "author": "user", "text": "TICKET-NOTE-MARKER: keep it small."}
  ],
  "history": [],
  "created": "2026-01-01T00:00:00Z",
  "updated": "2026-01-01T00:00:00Z"
}
EOF
printf '[sandbox]\nenabled = false\n' >"$repository/.kanban.toml"
printf 'hello\n' >"$repository/README.md"
git -C "$repository" add .
git -C "$repository" commit -q -m "init"

worker_argv="$poc_dir/worker.argv"
reviewer_argv="$poc_dir/reviewer.argv"
reviewer_prompt="$poc_dir/reviewer.prompt"
cat >"$poc_dir/bin/opencode" <<EOF
#!/usr/bin/env bash
set -euo pipefail
if [ "\${1:-}" = "run" ]; then
  printf '%s\n' "\$*" >"$reviewer_argv"
  cat >"$reviewer_prompt"
  printf 'LGTM looks good\n'
  exit 0
fi
printf '%s\n' "\$*" >"$worker_argv"
printf 'answer\n' >answer.txt
git add answer.txt
git commit -q -m "feat: add answer"
curl -fsS -X POST "\$KANBAN_API_URL/api/sessions/\$KANBAN_SESSION_ID/activity" \
  -H 'Content-Type: application/json' \
  -d '{"state":"working"}' >/dev/null
curl -fsS -X POST "\$KANBAN_API_URL/api/sessions/\$KANBAN_SESSION_ID/activity" \
  -H 'Content-Type: application/json' \
  -d '{"state":"finished","summary":"added answer"}' >/dev/null
sleep 30
EOF
chmod +x "$poc_dir/bin/opencode"

base="http://127.0.0.1:$port"
"$poc_dir/kanban" serve --in-memory --addr "127.0.0.1:$port" \
	--data-dir "$poc_dir/data" --worktrees-dir "$poc_dir/data/worktrees" \
	>"$poc_dir/server.log" 2>&1 &
server_pid=$!

for _ in $(seq 1 100); do
	if curl -fsS -m 1 "$base/api/boards" >/dev/null 2>&1; then
		break
	fi
	if ! kill -0 "$server_pid" 2>/dev/null; then
		fail "server exited before answering on $base"
	fi
	sleep 0.1
done
curl -fsS -m 1 "$base/api/boards" >/dev/null || fail "server did not answer on $base"

board_json=$(curl -fsS -X POST "$base/api/boards" \
	-H 'Content-Type: application/json' \
	-d "{\"name\":\"EvalBench\",\"repo_path\":\"$repository\",\"worktree_root\":\"$poc_dir/data/worktrees/evalbench\",\"base_branch\":\"main\"}")
board_id=$(printf '%s' "$board_json" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
[ -n "$board_id" ] || fail "could not parse board id from $board_json"

ticket_json=$(curl -fsS -X POST "$base/api/boards/$board_id/tickets" \
	-H 'Content-Type: application/json' \
	-d '{"title":"Feature","column":"Ready","body":"TICKET-BODY-MARKER: add answer.txt."}')
ticket_id=$(printf '%s' "$ticket_json" | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p')
[ -n "$ticket_id" ] || fail "could not parse ticket id from $ticket_json"

run_json=$(curl -fsS -X POST "$base/api/boards/$board_id/run" \
	-H 'Content-Type: application/json' \
	-d '{"ticket":"feature","harness":"opencode","prompt":"WORKER-BRIEF-MARKER: add answer.txt and commit it."}')
session_id=$(printf '%s' "$run_json" | sed -n 's/.*"session":{"id":\([0-9][0-9]*\).*/\1/p')
[ -n "$session_id" ] || fail "could not parse session id from $run_json"

for _ in $(seq 1 150); do
	if grep -qF 'Auto-review (round 1): LGTM' "$repository/.board/tickets/feature.json" 2>/dev/null; then
		break
	fi
	sleep 0.1
done

expect_file "$worker_argv" "--standalone" "worker argv"
expect_file "$worker_argv" "--prompt WORKER-BRIEF-MARKER" "worker argv"
expect_file "$reviewer_argv" "run --archived --standalone" "reviewer argv"
expect_file "$reviewer_prompt" "fresh-context peer reviewer" "auto-review prompt"
expect_file "$reviewer_prompt" "TICKET-BODY-MARKER" "auto-review prompt body"
expect_file "$reviewer_prompt" "TICKET-NOTE-MARKER" "auto-review prompt notes"
expect_file "$reviewer_prompt" "structured verdict on the first line" "auto-review prompt verdict instruction"
expect_file "$repository/.board/tickets/feature.json" 'Auto-review (round 1): LGTM' "ticket note"
expect_file "$repository/.board/tickets/feature.json" '"column": "Review"' "ticket column move"

echo "eval-poc: PASS (auto-review prompt + verdict, session $session_id, board $board_id)"
