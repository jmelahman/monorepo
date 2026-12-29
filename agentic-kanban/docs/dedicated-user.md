# Dedicated Kanban account on Amber

This is a staged cutover, not a live deployment. Amber imports the NixOS
module through `modules/server.nix`, but `services.kanban-server.enable`
defaults to false. Neither the account nor the system unit is created by
default, including on auto-upgrade.

## Ownership and access

| Runs as `kanban` | Stays with `jamison` |
| --- | --- |
| System unit `kanban-server.service`, API, directors, worker PTYs and jobs | GUI, browser and interactive CLI; point them at `http://127.0.0.1:7474` |
| Dedicated repository clones, worktrees, board DB, attachments, harness logins and build caches under `/var/lib/kanban` | Personal clones, credentials, SSH agent, desktop, GPU/display/capture and VR devices |
| Headless repo work using its own scoped Git/GitHub credentials | Windows VM administration (libvirt and the Windows runner setup), Steam/Steam Guard and all `steamcmd` uploads/releases |

The service listens only on IPv4 loopback. The API does not authenticate
local callers: do not forward or proxy this port to other hosts. The unit
hides personal homes, user runtime directories and the libvirt paths; it
has private scratch space and devices. Its only persistent writable
filesystem exception is its 0700 state directory, also its home. It still
has outbound networking for Git, Nix and model APIs. Do not pass in
desktop or Steam credentials, sockets or devices.

- **Unreal:** the Veloverse scripts resolve `$HOME/.cache/opencycle` or
  `$HOME/.cache/veloverse`; use an independent Kanban-owned cache and
  private DerivedDataCache/Zen state if headless builds are needed. If
  duplication is too costly, stage a reviewed, read-only engine/content
  export outside either home and point the build at that, with writable
  outputs still in Kanban state. Do not bind Jamison's home or the existing
  writable cache. GPU/capture jobs stay outside this service.
- **Windows VM:** `vm_exec.py` uses the libvirt system connection and the
  QEMU guest agent; it is not a build-only permission. The existing
  virtiofs Content share is read-only and stays that way. Use the existing
  Windows workflow or hand off a specific build to the operator; if
  automation is needed later, expose a reviewed fixed-purpose build
  endpoint, not raw libvirt or guest command execution.
- **Steam:** hand off reviewed artifacts to the account holder for
  SteamPipe. Never stage Steam auth, use Jamison's Steam installation,
  or run `steamcmd` from the service.
- No `wheel`, `libvirtd`, Docker access, broad polkit rule, Jamison
  keyring, or Nix trusted-user grant. Additional service packages belong
  in `extraPackages`; that changes PATH, not privileges.

## Provision and rehearse

1. In an operator-controlled NixOS configuration, pin the server and
   harness packages. For example, with `inputs.agentic-kanban` pinned and
   passed to the module, use:

   ```nix
   services.kanban-server = {
     enable = true;
     package = inputs.agentic-kanban.packages.x86_64-linux.kanban;
     extraPackages = [ inputs.agentic-kanban.packages.x86_64-linux.agents ];
     startAtBoot = false;
   };
   ```

   The live user unit currently runs `~/.local/bin/kanban serve` and has
   machine-local drop-ins for binary paths, PATH and the SSH agent. Do not
   copy those drop-ins. The system unit uses the Nix package's
   `meta.mainProgram`; coordinate with **#1443** to substitute the
   `kanban-server` package when split, retain `kanban` for interactive
   clients, and put the matching client on worker PATH. Update the store
   package through NixOS, not Kanban self-deploy.
2. Activate only in a rehearsal VM or in an approved provisioning window.
   With `startAtBoot = false`, provision the home and unit without starting
   the new listener. Use an explicit shell or command under the locked
   account, not a login session or lingering user manager:

   ```sh
   sudo -u kanban -H mkdir -m 0700 -p /var/lib/kanban/src \
     /var/lib/kanban/.config/kanban /var/lib/kanban/.local/share/kanban
   sudo -u kanban -H git clone "$REPO_URL" /var/lib/kanban/src/monorepo
   ```

   Set `REPO_URL` to the approved origin. Clone every board repo and preserve unmerged/local-only commits and
   reviewed uncommitted changes (e.g. via bundles and patches). Recreate
   linked worktrees from their branches, not by copying their `.git`
   pointers. Give Kanban its own Git identity and repo-scoped credentials.
   Re-authenticate `claude`, `codex`, `agy`, and `opencode` as Kanban
   using the exact pinned CLIs; prefer device/headless login where
   supported. If a login must be migrated, copy only its documented
   portable credential files to the equivalent Kanban-owned locations
   with mode 0600. Do not copy Jamison's keyrings or whole home.
3. Rebuild `/var/lib/kanban/.config/kanban/config.toml` from reviewed settings.
   Audit that file and board-local settings for Jamison-specific paths,
   binds, allowed hosts, signing keys, hooks, local backends and container
   assumptions. Keep the config private. Check that bubblewrap works
   unprivileged with `NoNewPrivileges`; setuid helpers will not work.
   Test the real devShell and a one-shot request with each enabled
   harness inside an actual worker, not only a provisioning shell.

## Migrate and cut over (operator only)

1. Schedule downtime. Record existing user-unit enabled state and version.
   Pause Kanban, drain jobs (including queued ones), stop sessions, and
   save work in their branches. Stop Jamison's user service; verify that
   no old `kanban-pty-*` scopes, `kanban-job-*` user services, or other
   writers are left. Stopping the user service alone does not stop
   detached work. Keep the old listener stopped throughout the cutover.
2. With writers stopped, make a private backup. From Jamison's account,
   use `sqlite3` (from Nix's `sqlite` package) so committed WAL data is included:

   ```sh
   umask 077
   old="$HOME/.local/share/kanban"
   backup=$(mktemp -d "$HOME/kanban-cutover.XXXXXXXX")
   sqlite3 "$old/kanban.db" ".backup '$backup/kanban.db'"
   sqlite3 "$backup/kanban.db" 'PRAGMA integrity_check;'
   cp -a -- "$old/secrets.key" "$old/attachments" "$backup/"
   ```

   Check for `ok` before proceeding. Keep the original tree intact.
   Into a fresh, empty data directory, install a **copy** of the backup:

   ```sh
   new=/var/lib/kanban/.local/share/kanban
   sudo install -o kanban -g kanban -m 0600 "$backup/kanban.db" "$backup/secrets.key" "$new/"
   sudo rsync -rt --chown=kanban:kanban --chmod=D700,F600 "$backup/attachments" "$new/"
   ```

   `secrets.key` must accompany the DB for encrypted board env values.
   Do not carry over symlinks, SQLite sidecars, stale PTY state, job
   unit specs, previews, or binary overrides.
3. Rehearse path remapping on a scratch copy of the DB and repos before
   production. Keep board IDs and relative project dirs unchanged; map
   `repo_path`, any `mount_path` and custom `worktree_root` into Kanban
   state (`kanban board update` has these flags; do this against the
   paused rehearsal server if safe, otherwise use a reviewed offline data
   migration). Reconcile stale session path records with recreated
   worktrees or retire the sessions and reopen them fresh. Check both DB
   values and the repos' `.board/` mirrors for old attachment paths:
   rewrite stored absolute paths to the copied files, and explicitly
   recover attachments that still point at old worktrees or external
   locations. Validate the remap before allowing automatic work or sync
   against production repos; do not solve old paths by exposing
   `/home/jamison`.
4. After confirming port 7474 is free, start
   `sudo systemctl start kanban-server.service`. Leave the instance
   paused until the board/attachment checks pass. Once accepted, disable
   the old user service's autostart and set `startAtBoot = true` in the
   operator-managed system configuration. Keep that opt-in present across
   upgrades; it is not set in Amber's tracked configuration.

## Worker lifetime: follow-up code required for parity

The shipped PTY launcher and job runner use `systemd-run --user` and
`systemctl --user` for restart-surviving scopes/services. This unit has no
user bus and explicitly disables PTY scopes. The current code falls back
to direct children: a server restart kills them with its cgroup and does
not reattach. This is suitable for rehearsal; drain work before any
restart until restart survival is implemented. Test timeout, cancellation,
resource limits and status reconciliation rather than assuming the direct
runner behaves exactly like transient units.

Before requiring restart survival, change both `internal/ptyhold` and
`internal/jobs` to use a lifecycle backend independent of the user
manager. For example, use a narrow operator-owned launcher for system
transient units that fixes UID/GID, environment, hardening, state
visibility and unit ownership, or supervise direct cgroup-v2 scopes in a
separately managed delegated subtree. Child cgroups inside the server's
own unit still die on restart. Do not give Kanban arbitrary system
`StartTransientUnit` rights or relax `KillMode`. Test start, lookup,
cancel/stop, timeout, reattachment and cleanup; external units do not
inherit the server's private `/tmp` or its mount restrictions.

The server already honors `$HOME`, `KANBAN_CONFIG` and `KANBAN_DATA_DIR`;
no Go change is required just to relocate its home. Audit helpers and
persisted paths separately: the worker needs a usable client after
#1443, and old historical paths may need a dedicated relocation tool if
the rehearsal cannot remap them safely.

## Verify and roll back

- Use `systemctl show kanban-server.service` and
  `journalctl -u kanban-server.service` to confirm the UID, binary and
  startup. Check with `ss -ltnp` that port 7474 is listening only on
  `127.0.0.1`; verify the GUI and CLI connect there.
- Check board counts, history, encrypted board settings and sample
  attachments. Start a test worker: verify its clone and worktree
  ownership, read/write behavior, Git auth, a sandboxed job and cleanup.
  Confirm it cannot read Jamison's home or use the host desktop, Steam
  or libvirt. Test a drained service restart and the expected direct
  child behavior in rehearsal before restoring production dispatch.
- If rolling back, pause, drain and stop the system service; remove its
  boot opt-in. Preserve its state and any post-cutover commits,
  attachments or board edits for manual reconciliation. Do not feed its
  modified DB or worktree metadata to the old service. Check the port is
  free, then as Jamison run `systemctl --user start kanban.service`,
  restore its original boot policy, verify the old DB/GUI, and resume.
  Leave both data sets intact until reconciliation is complete.
