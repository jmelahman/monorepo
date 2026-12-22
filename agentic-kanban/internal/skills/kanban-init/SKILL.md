---
name: kanban-init
description: Create an agentic-kanban board for a project and set up its session sandbox, tasks, and port mappings. Use when adding a project to kanban or configuring the dev environment its ticket sessions run in.
disable-model-invocation: true
---

# Set up a project on agentic-kanban

Create a board for a project and configure the environment its ticket sessions
run in. Treat anything the user passed when invoking this skill, such as
`/kanban-init services/api`, as answers to step 2.

Use the `kanban` CLI.

## 1. Look at what's there

1. Run `kanban board list`. If it can't connect, ask the user to start
   `kanban serve`, or to give you the server's URL for `$KANBAN_URL`. Don't start
   a server yourself.
2. Work out the repo root and, in a monorepo, the project directory: the
   subdirectory the agent should work from. Run `kanban board get <id> --json` on
   any board that looks related. If one already has this repo and project
   directory, update it with `kanban board update` rather than creating another.
   If the project isn't in a git repo, stop and ask: the rest of this skill
   relies on committed config, which a `--mount-path` board doesn't have.
3. Read what the project already has:
   - `flake.nix` with a `devShells` output, in the project directory and the
     repo root
   - `.kanban.toml` or `.config/kanban/config.toml`, in both places
   - `.vscode/tasks.json` in the project directory
   - the project's README and build files, to find its dev server commands
4. Check which keys the user's config file sets, since they override the
   project's. List only the names, because values can include secrets:

   ```sh
   kanban config list --global --json | jq -r '.entries[].key'
   ```

   Tell the user about any key that will override a value you're about to set.

## 2. Settle the plan

Infer what you can. Ask the user only for what you can't, and in one go:

- whether sessions should run in the project's nix devShell, and which one
- paths outside the repo the agent must write to, such as a build cache
- which tasks to define, if the project has any, and the port each dev server
  listens on
- any secrets the agent's tools need, by name

Show the plan before changing anything if you had to guess at any of it.

## 3. Create the board

Run this from the project directory, which sets the repo, project directory, and
name:

```sh
kanban board create --json
```

Pass `--name`, `--base-branch`, or `--branch-prefix` if the user asked for them.
Note the slug and `base_branch` in the output.

## 4. Write the config

Edit the project file directly instead of using `kanban config set --local`,
which only writes to the repo root's file and drops its comments.

Kanban reads `.kanban.toml` and `.config/kanban/config.toml`. If the user named one
of them, use it. Otherwise use the existing file in the directory you're
configuring. If there's none, create `.config/kanban/config.toml` if that directory
has a `.config/`, and `.kanban.toml` otherwise.

Kanban reads each setting from a specific place:

| Setting                                        | Where it goes |
| ---------------------------------------------- | ------------- |
| `[sandbox]`                                    | The project directory, or the repo root to share it across subprojects. |
| `[[task]]`                                     | The same directory as the `.vscode/tasks.json` it pairs with. |
| `[sync]`, `[merge]`, `[branches]`              | The repo root. |

### Sandbox

Sessions run in a bubblewrap sandbox on the server's machine. It sees the whole
filesystem read-only and can write to the worktree, the repo's `.git`, the
agents' state in the home directory (`~/.claude`, `~/.gemini` and the like), and
`~/.cache`, `~/go`, `~/.npm`, `~/.bun`, `~/.cargo/registry` and `~/.cargo/git`
(Go and Bun caches and Cargo downloads are shared across worktrees; each worktree
builds Cargo output into its own `target/`, seeded with compiled dependencies).
`~/.cargo`'s config and credentials and the `~/.rustup` toolchains stay
read-only. It shares the host's network. Each session also gets `~/.local/bin` and `~/.cargo/bin` first on `PATH` unless inside a writable mount, inherited entries under session-writable mounts (`~/.bun/bin`, `~/go/bin`, the worktree) are dropped, uv writes tools and cache under `~/.cache/kanban/uv` (`UV_TOOL_DIR`, `UV_CACHE_DIR`) instead of read-only `~/.local/share/uv`, and an ignored `node_modules` is seeded by copying the board checkout's installed copy when the manifest and lockfile match; only a changed lockfile or an uninstalled package needs `bun install --frozen-lockfile` (cached).

Add to that only what the project needs:

```toml
[sandbox]
nix_develop = ".#default"          # if the project has a devShell
binds       = ["~/.cache/myproj"]  # paths the agent must write outside the repo
ro_binds    = []

[sandbox.env]
RUST_LOG = "info"
```

- Set `nix_develop` when the repo has a `flake.nix` with a devShell the user
  works in. Each session process then runs under `nix develop <ref> -c`.
- Add a bind only for a path the project's tools write to. Everything else is
  readable already.
- Leave `enabled` alone. `enabled = false` runs sessions unsandboxed, which is
  the user's call to make, not yours.

### Tasks

Tasks are optional. Skip this section if the project has no dev servers or other
commands worth running from kanban, as with a desktop game.

Kanban runs tasks from `.vscode/tasks.json` in the project directory. Add any
that are missing, and keep what's already in the file:

```json
{
  "version": "2.0.0",
  "tasks": [
    { "label": "Start Frontend", "type": "shell", "command": "bun run dev --host 0.0.0.0" }
  ]
}
```

To give a task a URL, map its label to the port it listens on. Sessions share
the host's network, so a server on `localhost` is reachable from the host. A label that doesn't match exactly leaves the task with no URL and no
error, so give every mapped task an explicit `label`. Generated names are hard to
guess: an `npm` task with a `path` is named `npm: dev - .`, not `npm: dev`.

```toml
[[task]]
label = "Start Frontend"
container_port = 3000
```

### Secrets

Keep secrets out of the config, which gets committed. Have the user run this
themselves, so the value stays out of this conversation too:

```sh
kanban env set <board> KEY=VALUE
```

## 5. Commit it

Sessions read the config and tasks from the ticket's worktree, which forks from
the base branch. Until these files are on that branch, new tickets won't see them.

Show the user the changed files and ask before committing, unless they've already
told you to. Commit only those files. If the base branch isn't checked out, tell
the user rather than switching branches.

## 6. Check it and report

Offer to test it with a throwaway ticket. Ask first, because this creates a
worktree and starts a session:

```sh
kanban ticket create --board <slug> --title "Check the dev environment" --json
kanban ticket tasks <id> --run "<label>" --detach
kanban ticket tasks <id> --json
kanban ticket info <id> --json
```

If the project has no tasks, start the session through the API instead of
`--run`, and skip `ticket tasks`. The first call only creates the session, whose
ID it returns:

```sh
curl -fsS -X POST "$KANBAN_URL/api/tickets/<id>/session"
curl -fsS -X POST "$KANBAN_URL/api/sessions/<session id>/start"
```

`$KANBAN_URL` defaults to `http://localhost:7474`. Check each of these:

- `tasks` lists every task you expect, and `warnings` is empty.
- Each mapped task has `has_port: true`, and `last_run.status` is `running`.
- `info` shows `proxy_active: true` for each running task's port. If not, the `--run`
  output says why.
- With `nix_develop` set, a task ran inside the devShell: its output shows no
  "command not found" for the project's tools.

Clean up with `kanban ticket archive <id> --delete`, which also removes the
ticket's session, worktree, and branch.

Finish by telling the user the board's slug, the sandbox settings, each task with
its port, what you committed, what the test showed or that you skipped it, and
anything still left for them to do.
