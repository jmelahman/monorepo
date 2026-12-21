#!/usr/bin/env bash
set -euo pipefail
cp "$CHECKS/checks/hidden_git_test.go.txt" "$WORKTREE/internal/git/zz_routing_eval_test.go"
cp "$CHECKS/checks/hidden_api_test.go.txt" "$WORKTREE/internal/api/zz_routing_eval_test.go"
trap 'rm -f "$WORKTREE/internal/git/zz_routing_eval_test.go" "$WORKTREE/internal/api/zz_routing_eval_test.go"' EXIT
cd "$WORKTREE"
go test ./internal/git ./internal/api -run '^TestRoutingEval' -count=1
