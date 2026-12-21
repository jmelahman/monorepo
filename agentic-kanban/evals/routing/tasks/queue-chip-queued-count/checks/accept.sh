#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE/web"
bun -e "$(cat "$CHECKS/checks/queue.js.txt")"
