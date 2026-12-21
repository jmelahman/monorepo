#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE"
go test -count=1 ./internal/git
go test -count=1 -run 'Insights|HarnessQuality' ./internal/api
