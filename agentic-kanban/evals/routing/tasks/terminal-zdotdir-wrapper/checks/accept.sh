#!/usr/bin/env bash
set -euo pipefail
cp "$CHECKS/checks/hidden_director_test.go.txt" "$WORKTREE/internal/director/zz_routing_eval_test.go"
trap 'rm -f "$WORKTREE/internal/director/zz_routing_eval_test.go"' EXIT
cd "$WORKTREE"
go test ./internal/director -run '^TestRoutingEval' -count=1
