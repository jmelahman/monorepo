#!/usr/bin/env bash
# Prepare the Veloverse GitHub Actions Linux runner on NixOS (nixos/modules/veloverse-runner.nix).
#
# Configures the Veloverse org runner group to serve only Veloverse/Veloverse and writes a fresh
# registration token to ~/.config/veloverse/runner-token (0600) for `services.github-runners.veloverse`.
# Needs `gh` with admin:org scope (`gh auth refresh -h github.com -s admin:org`).
#
# After running this, activate the runner with:
#   sudo nixos-rebuild switch --flake ./nixos#amber
set -euo pipefail

org=Veloverse
repo=Veloverse/Veloverse
token_file=${VELOVERSE_RUNNER_TOKEN_FILE:-"$HOME/.config/veloverse/runner-token"}

# 1. Ensure runner group "Default" serves only Veloverse/Veloverse.
gid=$(gh api "orgs/$org/actions/runner-groups" --jq '.runner_groups[] | select(.default) | .id')
rid=$(gh api "repos/$repo" --jq .id)
gh api -X PATCH "orgs/$org/actions/runner-groups/$gid" \
	-F allows_public_repositories=true -f visibility=selected >/dev/null
gh api -X PUT "orgs/$org/actions/runner-groups/$gid/repositories/$rid" >/dev/null

# 2. Write a fresh registration token to token_file without printing it.
mkdir -p "$(dirname "$token_file")"
umask 077
gh api -X POST "orgs/$org/actions/runners/registration-token" --jq .token >"$token_file"
chmod 600 "$token_file"
echo "Wrote registration token to $token_file (0600)."
echo "Now run: sudo nixos-rebuild switch --flake ./nixos#amber"
