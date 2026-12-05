#!/usr/bin/env bash
# Register the Windows VM as the Veloverse organisation's runner (docs/windows-build.md, step 7).
#
# Run it on the VM's host, with the runner unpacked in C:\actions-runner. It needs gh's admin:org
# scope (`gh auth refresh -h github.com -s admin:org`). The registration token goes straight from
# gh into the guest, through the guest agent, and is never printed.
set -euo pipefail
here=$(dirname "$(realpath "$0")")
org=Veloverse
repo=Veloverse/Veloverse
name=${RUNNER_NAME:-veloverse-windows}

# 1. Runner group "Default": serve public repositories, but only this one.
gid=$(gh api "orgs/$org/actions/runner-groups" --jq '.runner_groups[] | select(.default) | .id')
rid=$(gh api "repos/$repo" --jq .id)
gh api -X PATCH "orgs/$org/actions/runner-groups/$gid" \
	-F allows_public_repositories=true -f visibility=selected >/dev/null
gh api -X PUT "orgs/$org/actions/runner-groups/$gid/repositories/$rid" >/dev/null
gh api "orgs/$org/actions/runner-groups/$gid" \
	--jq '"runner group \(.name): visibility=\(.visibility) public_repos=\(.allows_public_repositories)"'
gh api "orgs/$org/actions/runner-groups/$gid/repositories" \
	--jq '"  repos: \([.repositories[].full_name] | join(", "))"'

# 2. Register it and install the service, which runs as NETWORK SERVICE. The output is filtered
#    so the token can't echo back.
token=$(gh api -X POST "orgs/$org/actions/runners/registration-token" --jq .token)
python3 -I "$here/vm_exec.py" 300 <<EOF 2>&1 | sed "s/$token/<token>/g" | grep -v -e CLIXML -e '^<Objs'
\$ProgressPreference = 'SilentlyContinue'
Set-Location C:\\actions-runner
& .\\config.cmd --unattended --url https://github.com/$org --token $token \`
	--name $name --runasservice --work C:\\actions-runner\\_work --replace
"config exit=\$LASTEXITCODE"
Get-Service actions.runner.* | ForEach-Object { "service \$(\$_.Name): \$(\$_.Status), \$(\$_.StartType)" }
EOF
unset token

# 3. GitHub's view of it. A runner shows offline for a few seconds after its service starts.
gh api "orgs/$org/actions/runners" \
	--jq '.runners[] | "runner \(.name): \(.status), labels \([.labels[].name] | join(","))"'
