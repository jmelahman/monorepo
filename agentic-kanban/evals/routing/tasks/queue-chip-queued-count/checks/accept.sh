#!/usr/bin/env bash
set -euo pipefail
cd "$WORKTREE"
bash "$CHECKS/checks/source_checks.txt"
