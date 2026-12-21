#!/usr/bin/env bash
set -euo pipefail
cp "$CHECKS/checks/hidden_cmd_server_test.go.txt" "$WORKTREE/cmd/server/zz_routing_eval_test.go"
cp "$CHECKS/checks/hidden_api_test.go.txt" "$WORKTREE/internal/api/zz_routing_eval_test.go"
cp "$CHECKS/checks/hidden_session_test.go.txt" "$WORKTREE/internal/session/zz_routing_eval_test.go"
trap 'rm -f "$WORKTREE/cmd/server/zz_routing_eval_test.go" "$WORKTREE/internal/api/zz_routing_eval_test.go" "$WORKTREE/internal/session/zz_routing_eval_test.go"' EXIT
cd "$WORKTREE"
go test ./cmd/server ./internal/api ./internal/session -run '^TestRoutingEval' -count=1
