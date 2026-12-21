#!/usr/bin/env bash
set -euo pipefail
cp "$CHECKS/checks/hidden_db_test.go.txt" "$WORKTREE/internal/db/zz_routing_eval_test.go"
cp "$CHECKS/checks/hidden_director_test.go.txt" "$WORKTREE/internal/director/zz_routing_eval_test.go"
trap 'rm -f "$WORKTREE/internal/db/zz_routing_eval_test.go" "$WORKTREE/internal/director/zz_routing_eval_test.go"' EXIT
cd "$WORKTREE"
go test ./internal/db ./internal/director -run '^TestRoutingEval' -count=1
