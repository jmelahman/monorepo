#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE"
go test -count=1 ./internal/harness ./internal/session
go test -count=1 -run 'AutoReview|Reviewer' ./internal/api
