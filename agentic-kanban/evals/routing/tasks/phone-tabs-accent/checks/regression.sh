#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE/web"
bun test ./tests/unit/studioShell.test.ts
