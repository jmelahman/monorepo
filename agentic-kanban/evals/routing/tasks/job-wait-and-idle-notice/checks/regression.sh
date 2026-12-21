#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE"
go test -count=1 ./cmd/server ./internal/session ./internal/harness
go test -count=1 -run 'Job' ./internal/api
