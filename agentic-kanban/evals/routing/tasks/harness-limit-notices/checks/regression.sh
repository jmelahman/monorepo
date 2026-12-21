#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE"
go test -count=1 ./internal/db ./internal/director
