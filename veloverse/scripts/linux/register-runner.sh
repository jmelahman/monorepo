#!/usr/bin/env bash
# Install (if needed) and register this Linux host as a Veloverse GitHub Actions runner.
#
# Run on the Linux host (not inside a container). Needs `gh` with admin:org scope
# (`gh auth refresh -h github.com -s admin:org`). The registration token is never printed.
#
# Usage:
#   scripts/linux/register-runner.sh
# Env overrides:
#   RUNNER_DIR=/opt/actions-runner  RUNNER_NAME=veloverse-linux  RUNNER_USER=$USER
set -euo pipefail

org=Veloverse
repo=Veloverse/Veloverse
name=${RUNNER_NAME:-veloverse-linux}
runner_dir=${RUNNER_DIR:-"$HOME/actions-runner"}
runner_user=${RUNNER_USER:-"$USER"}

# 1. Ensure runner group "Default" serves only Veloverse/Veloverse.
gid=$(gh api "orgs/$org/actions/runner-groups" --jq '.runner_groups[] | select(.default) | .id')
rid=$(gh api "repos/$repo" --jq .id)
gh api -X PATCH "orgs/$org/actions/runner-groups/$gid" \
	-F allows_public_repositories=true -f visibility=selected >/dev/null
gh api -X PUT "orgs/$org/actions/runner-groups/$gid/repositories/$rid" >/dev/null

# 2. Download the latest Linux x64 runner tarball if config.sh isn't unpacked yet.
mkdir -p "$runner_dir"
if [ ! -x "$runner_dir/config.sh" ]; then
	ver=$(gh api repos/actions/runner/releases/latest --jq '.tag_name | ltrimstr("v")')
	tarball="actions-runner-linux-x64-${ver}.tar.gz"
	url="https://github.com/actions/runner/releases/download/v${ver}/${tarball}"
	echo "Downloading GitHub Actions runner v${ver}..."
	curl -fsSL "$url" -o "$runner_dir/$tarball"
	tar -xzf "$runner_dir/$tarball" -C "$runner_dir"
	rm -f "$runner_dir/$tarball"
fi

# 3. Register with label `veloverse-linux` (token redacted from output).
token=$(gh api -X POST "orgs/$org/actions/runners/registration-token" --jq .token)
(
	cd "$runner_dir"
	./config.sh --unattended \
		--url "https://github.com/$org" \
		--token "$token" \
		--name "$name" \
		--labels "veloverse-linux" \
		--work "$runner_dir/_work" \
		--replace
) 2>&1 | sed "s/$token/<token>/g"
unset token

# 4. Install and start as a systemd service.
(
	cd "$runner_dir"
	sudo ./svc.sh install "$runner_user"
	sudo ./svc.sh start
	sudo ./svc.sh status
)

# 5. Show GitHub's view of the runners.
gh api "orgs/$org/actions/runners" \
	--jq '.runners[] | "runner \(.name): \(.status), labels \([.labels[].name] | join(","))"'
