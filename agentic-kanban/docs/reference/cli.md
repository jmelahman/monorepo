# CLI

The `kanban` binary runs the server. It also has commands for working with a running server from your terminal.

```text
kanban
├── serve              Start the server
├── web                Serve the UI and forward its API calls to another server
├── man                Write man pages to a directory
├── skill
│   └── install        Install kanban's agent skills
├── board
│   ├── list           List boards
│   ├── create         Create a board
│   ├── get            Show a board
│   ├── update         Change a board's settings
│   ├── delete         Delete a board and stop its sessions
│   ├── state          Print a board's full state as JSON
│   ├── archived       List archived tickets
│   └── archived-clear Delete every archived ticket
├── ticket
│   ├── create         Create a ticket and attach to its agent
│   ├── info           Show a ticket's details
│   ├── attach         Attach your terminal to a ticket's agent
│   ├── tasks          List, run, and stop a ticket's tasks
│   ├── diff           Show a ticket's changes against its base branch
│   ├── review         Review a ticket's branch, commits, diffstat, rebase, session and note in one call
│   ├── update         Change a ticket's title or description
│   ├── move           Move a ticket to another column
│   ├── archive        Archive tickets
│   ├── unarchive      Restore archived tickets
│   ├── delete         Delete archived tickets
│   ├── done           Move tickets to the last column and stop their sessions
│   ├── sync           Update a ticket's branch from its base
│   ├── merge          Merge a ticket's branch into its base
│   ├── land           Rebase a ticket branch onto master and fast-forward linearly
│   └── restart        Restart a ticket's session
├── column
│   └── archive-all    Archive every ticket in a column
├── session
│   ├── ensure         Create a ticket's session if it has none
│   ├── start          Start a session
│   ├── stop           Stop a session
│   ├── restart        Restart a session
│   ├── list           List a board's sessions
│   ├── run            Give a ticket to a worker agent
│   ├── send           Type a message into a session's agent
│   ├── log            Print a session's last messages
│   └── screen         Print the bottom of a session's terminal
├── wait               Block until something happens on a board
├── pause              Stop all directors and block new workers and auto-review
├── resume             Resume everything after a global pause
├── director
│   ├── status         Show whether the director runs, and its budgets
│   ├── start          Start the director, resuming its conversation
│   ├── stop           Stop the director and turn it off
│   ├── attach         Attach your terminal to the director's agent
│   ├── send           Tell the director something
│   ├── log            Print the director's last messages
│   └── screen         Print the bottom of the director's terminal
├── files
│   ├── init           Create .board/
│   ├── list           List tickets
│   ├── show           Print one ticket
│   ├── new            Add a ticket
│   ├── edit           Correct a ticket in place
│   ├── move           Move a ticket to a column
│   ├── note           Add a note, optionally pinned to a still
│   ├── ask            Put a decision to the user
│   ├── answer         Answer a ticket's open question
│   ├── attach         Attach a file kept outside git
│   ├── detach         Remove one of a ticket's attachments
│   ├── archive        Archive a ticket
│   └── watch          Print each change to the files
├── job
│   ├── submit         Queue a command in a session's sandbox
│   ├── list           List jobs
│   ├── show           Print a job as JSON
│   ├── log            Print a job's log
│   ├── wait           Wait for a job and exit with its code
│   ├── cancel         Stop a job
│   ├── first          Run a queued job next
│   ├── hold           Keep a resource for yourself while a process runs
│   └── release        End every hold on a resource
├── staff
│   └── send           Type a message into a named staff agent
├── config
│   ├── list           List settings
│   ├── get            Print one setting
│   ├── set            Change a setting
│   └── unset          Remove a setting
└── env
    ├── list           List a board's environment variable names
    ├── set            Set environment variables
    └── unset          Remove environment variables
```

`kanban --version` prints the version.

## Common flags

Every command except `serve`, `web`, `files`, `man`, and `skill` connects to the server at `--server`, which defaults to `http://localhost:7474`. You can also set it with `$KANBAN_URL`. Inside a session, the server sets `$KANBAN_API_URL`, which commands use when neither is given. Commands that print a summary accept `--json` to print the full API response instead.

### Finding the board

With no explicit board argument, `board get`, `board state`, and `board archived` use the worker session's `$KANBAN_BOARD_ID` before consulting `board.default` or the current directory. An invalid or deleted session board ID returns an error instead of falling back. Pass a board ID or slug to override it.

When neither an explicit board nor a session default applies, commands that look up a default board use [`board.default`](/guide/configuration#default-board) when it's set. Otherwise they work out the board from your current directory, using the git repo you're in. If several boards use the same repo, kanban picks the one whose [project directory](/guide/monorepos) best matches where you are. Boards that kanban maintains itself (such as the [error reports](/guide/configuration) board) are never picked this way, so reach them with their ID or slug. If it can't decide, pass the ID or `--board`.

Commands that change or delete a board always need an explicit ID.

## `serve`

```sh
kanban serve [flags]
```

| Flag                 | Default                              | Description |
| -------------------- | ------------------------------------ | ----------- |
| `--addr`             | `127.0.0.1:7474`                     | Address to listen on. Loopback by default; a non-loopback address logs a warning because the API has no authentication. |
| `--data-dir`         | XDG data dir                         | Where the database and worktrees are stored. Env: `KANBAN_DATA_DIR`. |
| `--worktrees-dir`    | `<data-dir>/worktrees`               | Where worktrees are created. Env: `KANBAN_WORKTREES_DIR`. |
| `--config`           | `~/.config/kanban/config.toml`       | Your user config file. Env: `KANBAN_CONFIG`. |
| `--in-memory`        | `false`                              | Use a temporary database that's deleted on shutdown. For testing only. |

On start, the server writes `.board/` for every repo board that lacks one, from its database: the board's name and columns, and each ticket's slug, title, body, column, order, archived state and creation time. Each ticket's history starts with a `created` event at that time, plus an `archived` event at the time it was archived. After that, the database and the files are kept in sync both ways. The errors board stays in the database only.

## `web`

```sh
kanban web --backend URL [--addr ADDR]
```

Serves the web UI from this machine and forwards its API calls and terminal connections to a `kanban serve` running somewhere else. It keeps no data of its own and runs no sessions. See [UI on a different machine](/guide/mobile#ui-on-a-different-machine).

| Flag        | Default | Description |
| ----------- | ------- | ----------- |
| `--backend` | none    | Base URL of the kanban server to forward to, for example `http://devbox:7474`. Required. Env: `KANBAN_BACKEND_URL`. |
| `--addr`    | `127.0.0.1:7474` | Address to listen on. Loopback by default; a non-loopback address logs a warning. |

## `man`

```sh
kanban man -o <dir>
```

Writes a man page for every command to `<dir>` (`-o`, `--output-dir`, required), creating it if needed. Pages are named after the command, such as `kanban-ticket-attach.1`. Any `kanban.1` or `kanban-*.1` already in `<dir>` is deleted first, so pages for removed commands don't linger. Other files are left alone. See [Man pages](/guide/install#man-pages).

## `skill`

### `skill install`

```sh
kanban skill install [--dir <dir>] [--force] [--link-claude=false]
```

Writes each bundled skill to `<dir>/skills/<name>/SKILL.md`, creating directories as needed, and symlinks it into `~/.claude/skills`. See [Agent skills](/guide/install#agent-skills).

| Flag            | Default     | Description |
| --------------- | ----------- | ----------- |
| `--dir`         | `~/.agents` | Agent directory to install into. A path already ending in `skills` is used as is. |
| `--force`       | `false`     | Replace an installed skill that differs from this version's, or a link in `~/.claude/skills` that points elsewhere. Without it, the command fails and changes nothing. It never replaces a real directory or writes through a symlink. |
| `--link-claude` | `true`      | Symlink each skill into `~/.claude/skills`. Skipped if `~/.claude` doesn't exist. |

The command fails, even with `--force`, if the skill's directory or `SKILL.md` under `--dir` is a symlink.

## `board`

### `board list`

Prints every board as an `ID SLUG NAME KIND` table. `KIND` is blank for ordinary boards, and `errors` for the board kanban files its own errors on. `--json` prints the full board list as JSON.

### `board create`

```sh
kanban board create [flags]
```

Inside a git repo, `kanban board create` needs no flags. It uses the current repo and names the board after it. Run it from a subdirectory and it also sets the [project directory](/guide/monorepos) and names the board after that subdirectory. Flags you pass override what it guesses.

This assumes the CLI and server see the same filesystem. If they don't, pass `--repo-path` or `--mount-path` yourself.

| Flag              | Description |
| ----------------- | ----------- |
| `--name`          | Board name. Defaults to the directory name. |
| `--repo-path`     | Path to the git repo. Defaults to the current repo. |
| `--mount-path`    | Directory to mount into sessions, for boards without a repo. |
| `--project-dir`   | Subdirectory the agent works from. Requires `--repo-path`. |
| `--worktree-root` | Where to create worktrees. |
| `--base-branch`   | Branch that tickets start from. Detected from the repo by default. |
| `--branch-prefix` | Prefix for ticket branch names. |
| `--json`          | Print the created board as JSON. |

### `board get [id]`

Prints a board.

### `board update <id> [flags]`

Changes the board settings you pass. Takes the same flags as `board create`, plus the worker-limit and job memory flags:

| Flag | Description |
| ---- | ----------- |
| `--max-sessions N` | Cap how many worker agents run at once (`director.max_sessions` in `.board/board.json`). |
| `--harness-limit HARNESS=N` | Cap how many workers run one harness at once (`director.harness_limits` in `.board/board.json`). Repeatable; other harness caps are kept. |
| `--job-min-memory RESOURCE=GB` | Free memory, in GiB, a job on the resource waits for (`resource_min_memory_gb` in `.board/board.json`), such as `unreal=12`. `0` removes the resource's entry. Repeatable; other resources are kept. |

The limits go through the server, are validated (known harness names, `max_sessions >= 1`, harness caps `>= 0`), and write `.board/board.json` without disturbing its other keys. Only the user may change worker limits; a worker session or the director is refused with a message saying this is a worker session or the director's session, naming the exact command, and asking the user to run it in their own terminal, not with `!` in the agent's terminal. When limits change, the server queues one line through the director's notice queue (`[kanban] worker limits changed on <board>: max 5 -> 7, claude 2 -> 4`), coalescing quick successive changes; it respects `director.notify`.

`--job-min-memory` is a safety setting rather than a worker limit: the user and the director may change it, worker sessions and staff agents may not. Values must be numbers `>= 0` for a named resource. The change applies at once, without a server restart, including to jobs already held. It rewrites only `resource_min_memory_gb`; the other keys keep their values and order. A `board.json` the server can't load, such as one with a key it doesn't know, is refused and left as it is. A command that includes anything the caller may not change, such as the director passing `--max-sessions` with `--job-min-memory`, is refused whole and changes nothing.

### `board delete <id>`

Deletes a board and stops all its sessions.

### `board state [id]`

Prints the board with all its columns, tickets, and sessions as JSON. Useful with `jq`.

### `board archived [id]`

Lists archived tickets as an `ID SLUG TITLE` table.

### `board archived-clear <id>`

Permanently deletes every archived ticket on the board.

## `ticket`

Every `ticket` command takes an optional ticket ID. Without one, it opens a list of the board's tickets for you to pick from:

- Type to filter by ID, title, column, or status. For example, `#12`, `login`, or `progress idle`.
- `↑`/`↓` move, `Enter` runs the command on the selected ticket, and `Esc` cancels.
- For `archive`, `unarchive`, `delete`, and `done`, `Tab` marks several tickets and `Enter` runs the command on all of them.
- For `unarchive` and `delete`, the list shows archived tickets.

The list needs an interactive terminal. In scripts, pass the ID.

Use `--board` to pick from a board other than the one for your current directory.

### `ticket create`

```sh
kanban ticket create [flags]
```

Run inside a repo with no flags, this opens a form for the title and description. It then creates the ticket, starts its session, and attaches your terminal to the agent. The first session start pulls or builds the container image, which can take a few minutes.

In the form, `Tab` switches fields and `Ctrl+S` creates the ticket. If more than one agent is available, a **Harness** row lets you choose one with `←`/`→`.

Passing `--title` skips the form and doesn't attach unless you add `--attach`. In scripts, `--title` is required.

| Flag            | Default                          | Description |
| --------------- | -------------------------------- | ----------- |
| `--board`       | current repo's board             | Board ID or slug. |
| `--title`       |                                  | Ticket title. Skips the form. |
| `--body`        |                                  | Markdown description. Fills in the form if there's no `--title`. |
| `--column`      | leftmost column                  | Column name or ID. |
| `--attach`      | `true` with the form, else `false` | Start the session and attach to the agent. |
| `--harness`     | board default                    | Agent to use, such as `claude`, `agy`, `opencode` or `codex`. Needs `--attach`. |
| `--detach-keys` | `ctrl-p,ctrl-q`                  | Keys that detach from the agent. |
| `--json`        | `false`                          | Print the ticket as JSON. |

```sh
# Describe the task, then work with the agent.
kanban ticket create

# Create it but stay in your shell.
kanban ticket create --attach=false

# From a script.
kanban ticket create --board playground --title "Wire CI" --column Doing
```

### `ticket info [id]`

Shows a ticket's description, session, container, branch, pull request, and ports: the same details as the **info** tab in the web UI.

In a terminal it opens a viewer where `Enter` copies the selected value. `ID` copies the plain number, `PR` copies its title and URL, and a port copies its `http://localhost` URL. Piped, it prints plain text. `--json` prints `{ticket, board, column, session, ports}`.

Copying works over SSH and inside containers, in terminals that support OSC 52. With tmux, turn on `set-clipboard`.

```sh
kanban ticket info 42 --json | jq -r .session.worktree_path
```

### `ticket attach [id]`

```sh
kanban ticket attach [id] [--shell] [--harness <id>] [--detach-keys <keys>]
```

Connects your terminal to the ticket's agent. It's the same session the web UI shows, so you can switch between the two. If the session isn't running, it's started first.

Press `Ctrl+P` then `Ctrl+Q` to detach. The agent keeps running, and attaching again restores the scrollback. Change the keys with `--detach-keys`, which takes a comma-separated list such as `ctrl-x,q`.

To change the ticket's agent, pass `--harness`, or use `←`/`→` on the **Harness** row of the ticket list. If a different agent is running, it's stopped and the new one starts. The container and worktree stay as they are, and the choice applies from then on, including in the web UI.

| Flag            | Default                   | Description |
| --------------- | ------------------------- | ----------- |
| `--shell`       | `false`                   | Open a shell in the container instead of the agent. |
| `--harness`     | the session's current one | Switch to this agent before attaching. |
| `--detach-keys` | `ctrl-p,ctrl-q`           | Keys that detach. |
| `--board`       | current repo's board      | Board to pick a ticket from. |

### `ticket tasks [id]`

```sh
kanban ticket tasks [id]
kanban ticket tasks [id] --run <label> [--detach]
kanban ticket tasks [id] --stop <label>
```

Works with the tasks in the ticket's `.vscode/tasks.json` and `.vscode/launch.json`. Tasks run in the session container.

With no flags, it opens a view listing each task with its port, status, and URL, plus the selected task's output:

```
 #42 Fix the login bug · tasks
 session #7 idle

   TASK             PORT   STATUS            URL
 ▸ Kanban Frontend  5173   running (run #5)  http://localhost:13001
   Run Tests        -      exited 0          -

 ── output · Kanban Frontend (run #5) ─────────────────────────────
   VITE v6.0.0  ready in 312 ms
```

| Key            | Action |
| -------------- | ------ |
| `↑`/`↓`        | Select a task. |
| `Enter` / `r`  | Run the task, or stop it if it's running. |
| `s`            | Stop the task. |
| `c`            | Copy the task's URL. |
| `PgUp`/`PgDn`  | Scroll the output. |
| `q` / `Esc`    | Close. Running tasks keep running. |

`--run <label>` starts the session if needed and runs the task. If the task has a [port mapping](/guide/configuration#task-ports), it prints the URL, then streams the output until the task exits. `Ctrl+C` stops the task. With `--detach`, the command returns as soon as the task is running.

`--stop <label>` stops the task. Piped, the command prints a table. `--json` prints the tasks with their URLs and last runs.

If the kanban server restarts, it can't reattach to the output of tasks that were already running. Those tasks show `running` until their process ends or the session's container goes away, then they show `exited` or `stopped`. You can still stop them with `--stop`. The server can't stream their output anymore.

```sh
kanban ticket tasks 42 --run "Kanban Frontend"
kanban ticket tasks 42 --run "Kanban Backend" -d
kanban ticket tasks 42 --stop "Kanban Backend"
```

### `ticket diff [id]`

```sh
kanban ticket diff [id] [--plain] [--json]
```

Shows the same patch as the **Diff** tab: everything since the ticket's branch left the board's base branch, including uncommitted edits and new files. The server computes it, so it also works when the worktree isn't on your machine.

In a terminal, the patch opens in [hunk](https://github.com/modem-dev/hunk) if it's on your `PATH`, otherwise in `$PAGER`, falling back to `less`. When the output is piped, or with `--plain`, it prints the raw patch, ready for `git apply`.

In the pager, and when no pager is installed, control characters in the patch are shown as text, such as `^[` for escape, so file contents can't send commands to your terminal. The raw patch isn't changed, so `--plain` in a terminal doesn't get this protection.

The ticket needs a session with a worktree; if it has none, `ticket attach` creates one.

| Flag      | Default              | Description |
| --------- | -------------------- | ----------- |
| `--plain` | `false`              | Print the raw patch instead of opening a viewer. |
| `--json`  | `false`              | Print the base branch and patch as JSON. |
| `--board` | current repo's board | Board to pick a ticket from. |

### `ticket review <slug> [--board <id>] [--json]`

Prints a read-only review summary for one ticket in a single call: its title and column, its branch, the commits ahead of the board's base branch (`git log --oneline base..branch`), the diffstat, whether the branch rebases cleanly onto the base (using the same dry-run as `ticket land --dry-run`), the active session and its state, the last worker note, and what the ticket took: tokens and estimated cost by model over all its attempts, with automatic reviews apart (see [tokens and cost](/guide/model-insights#tokens-and-cost)). `--json` prints the same summary as an object (`ticket`, `branch`, `base_branch`, `commits`, `diffstat`, `rebase_clean`, `active_session`, `last_worker_note`, `usage`). `usage` is the body of [`GET /api/tickets/{id}/usage`](/reference/api#get-api-tickets-id-usage).

### `ticket check <slug> [--board <id>] [--with <slug>...] [--branch <name>] [--timeout <duration>] [--json]`

Rebases the ticket's branch onto the board's base branch in a temporary worktree on the host (reusing the same rebase path as `ticket land --dry-run`), runs the board's `director.check` command(s) from `.board/board.json` there through the job system, and removes the temporary worktree whatever happens (pass, fail, cancel, timeout, or server restart). It never touches the user's checkout, branches, or git config, and it neither records a verdict nor lands the branch.

- `--with <slug>` (repeatable) stacks other tickets' branches linearly on top before running checks, to test them together.
- `--branch <name>` overrides the branch to check (defaults to the ticket's session branch or `kanban/<project>/<slug>`).
- `--timeout <duration>` limits how long the check job may run (default `1h`, maximum `24h`).
- `--json` prints the structured summary as JSON (`status`, `exit_code`, `branch`, `with`, `with_branches`, `base_branch`, `base_sha`, `commit_sha`, `source_sha`, `job_id`, `log_path`, `error`, `commands`).

`director.check` accepts either a single command string or a list of command strings run in order; if unset, `ticket check` fails clearly naming `director.check` in `.board/board.json`. Each command runs even if an earlier one fails. Output prints one short summary: pass or fail per command, the base and rebased commit tested, the names of failed Go/pytest tests, and the full job log's path. Output is never trimmed silently (when a non-test command fails with more than 30 lines, the summary states how many more lines are in the full log).

If a `go test` command fails with named tests, those failing tests are rerun once alone with `-v -count=1`. Any test that passes alone is labeled `failed, then passed alone`; it is still reported and the command still exits non-zero. Exit code follows the result: `0` on pass, the failing command's code on failure, `124` on timeout, `130` on cancel.

Director calls respect `director.forbid` (`jobs`) and `director.max_jobs_per_hour`. Worker sessions are rejected with `403`.

```sh
kanban ticket check fix-login
kanban ticket check fix-login --board 3 --with other-fix --timeout 20m
```

### `ticket verdict <slug> approve|changes [text] [--reason <reason>] [--board <id>] [--json]`

Records the director's review of a ticket's work, and writes its `Review:` note. `approve` names the branch's current commit, which satisfies [`review_required_for`](/guide/director) for that commit. `changes` needs a text and a `--reason`: `bug`, `missed-requirement`, `tests`, `docs`, `rebase`, `look` or `environment`. A `changes` verdict never lets its commit land, and withdraws an earlier approval of it. The text isn't sent to the worker; use `session send` for that. Workers can't give verdicts.

```sh
kanban ticket verdict fix-login approve "diff reads correctly, tests pass"
kanban ticket verdict fix-login changes --reason bug "the retry never stops"
```

### `ticket update [id]`

Changes a ticket's `--title` and/or `--body`.

### `ticket move [id] --column-id <id> [--position <n>]`

Moves a ticket. Find column IDs with `kanban board state`.

### `ticket archive [id...]`

Archives tickets and stops their sessions. With `--delete`, deletes them too. If one ticket fails, the rest are still processed, and the command exits with an error.

```sh
kanban ticket archive 12 14 --delete
```

### `ticket unarchive [id...]`

Restores archived tickets.

### `ticket delete [id...]`

Permanently deletes archived tickets. To archive and delete in one step, use `ticket archive --delete`.

### `ticket done [id...]`

Moves tickets to the last column and stops their sessions.

Like `archive`, these three keep going if one ticket fails, then exit with an error.

### `ticket sync [id] [--strategy rebase|merge]`

Brings the base branch into the ticket's branch. Defaults to `rebase`.

### `ticket merge [id] [--strategy merge-commit|squash|rebase]`

Merges the ticket's branch into the base branch. For a merge commit, use `merge-commit`, not `merge`.

Without a ticket ID or `--strategy`, the ticket list has a **Strategy** row when the board allows more than one strategy: use `←`/`→` to choose among them. It starts on the board's [default strategy](/guide/configuration#default-merge-strategy). If none is set, you have to choose one before `Enter` merges. A board that allows a single strategy has no row and merges with that one.

With a ticket ID and no `--strategy`, it uses the board's default strategy, or the only allowed one. Otherwise `--strategy` is required.

The base branch must be checked out in the repo with no uncommitted changes to tracked files.

### `ticket land <slug> [--dry-run] [--done] [--branch <name>] [--json]`

Linearly replays a ticket branch's commits onto the board's base branch (`master`) in a temporary worktree on the host and fast-forwards the base branch without merge commits, pushing, or force-updating.

- `--dry-run` rebases in the temporary worktree and prints the commits that would land without updating the base branch.
- `--done` moves the ticket to `Done` and adds a note with the landed master SHA and commit list. On a successful non-dry-run land it also stops the ticket's session, removes the session worktree (`git worktree remove`, without `--force`), and deletes the ticket branch, reporting `removed worktree <path>`. The session row and its history stay, marked as cleaned up; `start`, `restart`, and `session start/restart` on it fail with a clear message instead of a missing-worktree error. If the branch and the worktree's `HEAD` both still point at the exact source commit that was rebased, the worktree is cleaned up even when the rebase changed that commit's patch id so `git cherry` no longer matches it. If the branch or worktree `HEAD` moved away from that commit after landing started, the session is busy (`starting`, `working`, `awaiting_perm`, or `reviewing`, named in the warning; an `idle` session at its prompt is stopped and removed even with its agent and sandbox alive), the worktree has uncommitted changes, untracked files or [ignored files that would be lost](#ignored-files), or the branch has commits not patch-equivalent in the base branch (checked with `git cherry`), or if removal fails, the land still succeeds and keeps the worktree with a warning.
- `--branch` overrides the branch to land (defaults to the ticket's session branch or `kanban/<project>/<slug>`).
- `--json` prints the result as JSON, including `removed_worktree` and `warnings` when present.

If the main checkout has the base branch checked out, fast-forwarding uses `git merge --ff-only`, refusing if uncommitted changes in touched files would be overwritten. The rebase ignores the repo's `.gitattributes` filters (so git-lfs files never make the temporary worktree look dirty), hooks, `rebase.autoStash` and `rebase.updateRefs`. Landing refuses while `core.worktree` is set in the repository's shared `.git/config`, since git in the main checkout would then update another directory; remove it and set per-worktree values with `git config --worktree`. Only the board's director or the user may run this command; worker sessions are rejected with `403`.

When commit signing is enabled, newly replayed commits follow Git's signing configuration. If signing fails, land reports Git's signing diagnostic rather than a merge conflict, and leaves the base unchanged. For SSH signing, run `ssh-add -l` against the server's SSH agent to check that it has your key.

### `ticket restart [id]`

Restarts the ticket's session. It ends the session's sandbox, and every process in it, and starts a new one, which also restarts the agent. The worktree, branch, and ports stay the same. The ticket needs a session; if it has none, `ticket attach` creates one. `--json` prints the session. A session whose worktree was cleaned up after landing fails clearly instead of recreating it. A session whose folder [prune](#worktree-prune-board-id-dry-run-idle-days-n-json) removed while keeping the branch gets it back.

This works like `session restart`, but it takes a ticket ID.

## `worktree report [--board <id>] [--idle-days N] [--json]`

Read-only lifecycle report of worktrees: runs the same selection and safety checks as `worktree prune` without removing anything. Lists `Done` and archived tickets' worktrees, plus worktrees idle for at least `N` days when `--idle-days` is set (0 to 3650), with each path's byte size and whether prune would keep it, remove it, or remove the folder and keep the branch (`would remove folder, keep branch`). The last line totals the bytes prune would free.

## `worktree prune [--board <id>] [--dry-run] [--idle-days N] [--json]`

Backfills cleanup for existing sessions and leftover directories:

- Removes the worktree and deletes the branch for each session whose ticket is in `Done` or archived, and with `--idle-days N` (0 to 3650) for stopped/error sessions whose worktree has been idle for at least `N` days (the newest of the session's recorded lifecycle timestamps and any file mtime under the worktree), when the branch is fully merged into the board's base branch (`git cherry` patch-equivalence).
- For a ticket in `Done` with no active session whose branch has commits not in the base branch, removes only the worktree folder and **keeps the branch**. Opening the ticket's session or starting it recreates the folder from that branch.
- Treats a worktree as merged when the branch checked out there (its HEAD) is merged into the base, removes that HEAD branch, and keeps the original ticket branch when it has commits not contained in the base or HEAD branch.
- Removes orphan paths under the boards' worktree roots that no session references: only registered worktrees of the board's repo are removed as worktrees, and plain directories only when empty. Unrelated repos, non-empty directories, and worktrees whose branch belongs to a non-`Done`, non-archived ticket are kept; paths modified in the last 10 minutes are skipped to avoid racing a starting session. Afterwards it runs `git worktree prune` for the repo.
- Never deletes unmerged commits or uncommitted/untracked work: a worktree with uncommitted changes, untracked files or an unreadable state is kept with a warning, as is one outside `Done` whose branch has commits not in the base branch. Worktrees are removed with `git worktree remove` without `--force`, after checking once more for changes; one you locked yourself is kept. Worktrees the server did not create are only considered when they are under a board's worktree root (see the orphan paths above). Tickets not in `Done` or archived are only considered with `--idle-days`.
- `--dry-run` removes nothing and lists every considered path with its byte size and the reason it would be kept or removed.
- `--board` limits the run to one board (id or slug); without it, every board is pruned.
- `--json` prints the result as JSON.

Only the board's director or the user may run it; worker sessions receive `403`.

Archiving a ticket also attempts this cleanup automatically, by the same rules, as landing does (landing keeps a worktree whose branch is not merged). Each removal adds a note to the ticket naming the branch and the commit it was at.

### Ignored files

`git worktree remove` deletes ignored files, so a `Done` ticket's worktree is kept, with the files listed, when it holds ignored files or non-empty ignored folders other than build output and dependencies: `node_modules`, `__pycache__`, `.venv`, `venv`, `dist`, `build`, `target`, `.pytest_cache`, `.ruff_cache`, `.mypy_cache`, `.direnv`, `test-results`, `playwright-report`, `*.pyc`, `*.pyo`, `*.tsbuildinfo`, a `result` symlink, Kanban's own hook files, and files attached to a ticket (they are copied out first). Move or delete the rest to let prune take the folder.

```sh
kanban worktree report --board 3 --idle-days 14
kanban worktree prune --board 3 --dry-run
kanban worktree prune --board 3 --idle-days 30
```

## `disk report [--json]`

Lists the biggest things boards declare as clearable, plus the server's worktrees and data, with size, age, what made it, and whether it may be cleared or why not. Its first lines say when no board declares anything or declared places await your approval, and what to run. See [Disk space](/guide/disk).

## `disk clear <item>... | --until <GB> [--dry-run] [--json]`

Clears the named items, or the cheapest to rebuild until `--until` GB are free on the data directory's filesystem. `--until` leaves items with high rebuild cost (`rebuild_cost >= 8`) alone; if the target cannot be reached without them, it clears the cheaper items, stops, and reports which costly items remain with their size and rebuild cost. Name a costly item directly to clear it. `--dry-run` removes nothing. The server refuses anything [protected](/guide/disk#what-is-never-cleared). Only the board's director or the user may run it; worker sessions receive `403`.

## `disk allow [project dir] [--forget-processes]`

Approves the places declared as clearable in `board.json`, replacing each project's earlier approvals, and prints each one with the file it was read from. Without a folder it covers every board the server lists (`--server`); with one, only that project, without contacting the server. A project declaring nothing is named, and its earlier approvals are withdrawn. When nothing at all is declared, or a board's places can't be read, the command fails; the other boards are still approved. It also lists the processes that can't be inspected now and records their names as [excused](/guide/disk#processes-that-can-t-be-inspected), apart from those never excused, which it names too; `--forget-processes` first drops the names recorded before. It writes a file beside your user config, and refuses to run in a session. Run it from your own shell.

## `column archive-all <id>`

Archives every ticket in the column. Find column IDs with `kanban board state`.

## `session`

| Command                           | Description |
| --------------------------------- | ----------- |
| `session ensure --ticket <id or slug>` | Creates the ticket's session if it has none. |
| `session start <id>`              | Starts a stopped session. |
| `session stop <id>`               | Stops a running session. |
| `session restart <id>`            | Restarts a session. |
| `session list`                    | Lists the board's sessions as an `ID TICKET ACTIVITY HARNESS MODEL AGENT` table. `MODEL` is the requested per-session model override or the harness's configured model default; `AGENT` is `running` while the session's agent runs. `--active` keeps only sessions whose agent hasn't exited (working, waiting, idle-running, reviewing), and `--ticket <slug|id>` keeps one ticket's sessions. `--json` prints the rows as JSON. |
| `session run --ticket <slug>`     | Gives a ticket to a worker agent: starts the ticket's session and its agent with the prompt (on the agent's command line), or types the prompt into the agent that's already running. Prints `started session N` or `sent to session N`. |
| `session send <id> <text>...`     | Types a message into the session's running agent and presses Enter. The words are joined with spaces. With `--stdin` the message is read from stdin instead, so it can span multiple lines; either form is sent as one bracketed paste plus Enter. Sent to an agent that is still starting, it waits (up to a minute) for the agent to be ready. Prints what became of the message: `delivered`, `queued` or `unknown` (see below). `--interrupt` ends the running turn first. It refuses while a permission prompt or dialog is showing, unless `--answer` says the text answers it. |
| `session log <id>`                | Prints the last messages of the session's conversation, as `## role` and text. Claude Code only. |
| `session screen <id>`             | Prints the bottom of the agent's terminal as plain text. |

`ensure` and `run` take a ticket; the others take a session ID, except `list`, which works on a board.

| Flag             | Commands                                    | Default             | Description |
| ---------------- | ------------------------------------------- | ------------------- | ----------- |
| `--ticket`       | `ensure`, `run`                             | none                | Required. A ticket slug or ID. A slug is looked up on `--board`. `ensure` treats a numeric value as a ticket ID unless `--board` is given. |
| `--board`        | `ensure`, `list`, `run`, `send`, `screen`   | `$KANBAN_BOARD_ID`  | Board ID. Session ids are global, so `send` and `screen` accept `--board` for consistency and ignore it; their `<id>` identifies the session on its own. |
| `--harness`      | `ensure`, `run`                             | the session's       | The agent to run, such as `claude`, `agy`, `opencode` or `codex`. It's saved on the session; a running agent on another harness is stopped and the new one starts. `ensure` sets it before the agent starts. |
| `--model`        | `run`                                       | the session's       | Model override for a Claude, Codex, Antigravity (`agy`) or OpenCode worker, saved on the session; switching to another harness clears it, and changing a running agent's model restarts it on the new model. Must be one word without whitespace, not starting with `-`; `default` clears the override so the session uses the configured worker model (for Claude, the model in your `settings.json`). Claude accepts aliases such as `opus` or `sonnet` and full model IDs; run `agy models` for Antigravity model IDs; OpenCode expects `provider/model` (optionally `#variant`). |
| `--prompt`       | `run`                                       | none                | Supply a nonblank prompt here or via `--prompt-stdin`. |
| `--prompt-stdin` | `run`                                       | `false`             | Read the prompt from stdin instead. |
| `-n`, `--n`      | `log`                                       | `10`                | How many messages. |
| `--lines`        | `screen`                                    | `40`                | How many lines. |
| `--active`       | `list`                                      | `false`             | Only sessions whose agent hasn't exited. |
| `--ticket`       | `list`                                      | all                 | Only this ticket's sessions (slug or id). |
| `--stdin`        | `send`                                      | `false`             | Read the message from stdin (multi-line, sent as one paste plus Enter). |
| `--interrupt`    | `send`                                      | `false`             | End the running turn first, then send (see below). |
| `--answer`       | `send`                                      | `false`             | The text answers the permission prompt or dialog on screen. |
| `--json`         | `ensure`, `start`, `restart`, `list`, `run` | `false`             | Print JSON. |

`session send` prints one line saying what became of the message:

- `delivered`: the agent was at its input prompt.
- `queued`: a turn is running, so the agent has **not** read the message yet.
- `unknown`: the server can't tell, or you answered a dialog with `--answer`. Check `session screen`.

While a permission prompt or other dialog is showing, `session send` fails and types nothing, because the Enter after a message could approve it. Read it with `session screen`, then answer it on purpose with `--answer`, which types the text and Enter into the dialog (`kanban session send 7 --answer 1`). `--answer` can't be combined with `--interrupt`. `session run`, `director send` and `staff send` refuse the same way. Messages the server sends itself (director notices, auto-review findings, job notices) wait until the dialog closes.

The server judges this from the agent's hook status and its terminal at the moment of sending; `delivered` doesn't mean the agent has acted on the message.

`--interrupt` ends the running turn the way the harness supports (Escape for Claude Code and Codex, Escape twice for OpenCode) and then sends the message. An agent already at its prompt is just sent it. It refuses with an error, sending nothing, when a permission prompt or other dialog is showing, when the server can't tell whether a turn is running, and for Antigravity (`agy`), which has no safe interrupt. If a dialog appears after the interrupt, the command fails and says the message was not sent.

`session run` is how the director starts workers, so the board's [`director.max_sessions`](/guide/board-files#board-json) caps it, and `harness_limits` caps each harness: when a cap is full, it fails with 429 naming it until one finishes or is stopped. The [limits across all boards](#worker-limits) apply on top. While everything is paused, `session run`, `session start` and `session restart` fail with 409. `start` and `restart` aren't capped otherwise; starting the agent itself obeys the limits across all boards, however it is started.

```sh
kanban session run --ticket fix-guardrail --prompt "Read the ticket and do it."
kanban session run --ticket fix-guardrail --harness agy --prompt "Read the ticket and do it."
kanban session run --ticket fix-guardrail --harness codex --model gpt-5.2-codex --prompt "Read the ticket and do it."
kanban ticket info fix-guardrail --json | jq -r .session.id
kanban session log 7 -n 3
kanban session send 7 "Also update the docs."
kanban session send 7 --stdin <<'EOF'
Line one
Line two
EOF
```

## `worker-limits`

```sh
kanban worker-limits
kanban worker-limits set --total 8 --harness claude=4 --harness agy=2
kanban worker-limits set --harness claude=none
```

Shows or sets how many workers may run at once across all boards. These limits add to each board's own (`kanban board update --max-sessions` and `--harness-limit`): a worker starts only when its board and these limits all have room. None is set at first, so only the boards' own limits apply.

| Flag | Description |
| ---- | ----------- |
| `--total N` | Most workers of any harness. |
| `--harness HARNESS=N` | Most workers of one harness. Repeatable; limits you don't name are kept. |
| `--json` | Print the limits and the workers they count now as JSON. |

`0` allows no workers and `none` removes the limit. Lowering a limit never stops a running worker. A start past one fails with 429, such as `claude is at its global limit (4/4 across all boards)`. Directors, staff agents and automatic reviews aren't workers and don't count. The limits are kept in the server's database, not in a board file. Anyone may read them, but only the user may change them: a worker session or the director is refused with the exact command for the user to run in their own terminal. `kanban harness limit` is something else: it blocks a harness until a time.

## `harness`

Set a temporary, server-wide dispatch limit for a quota kanban cannot read:

```sh
kanban harness limit agy --until 2026-12-21T22:08Z
kanban harness limit opencode --until 2026-12-21T00:00Z
kanban harness list
kanban harness clear agy
```

Use a future timestamp with a timezone (seconds optional). Setting a limit
replaces that harness's previous manual deadline on **every board**. Overrides
survive restarts. `list` shows active overrides only; `clear` removes one early.
Worker sessions cannot change them. Neither clearing nor expiry bypasses a
[detected quota](/guide/usage#workers-vs-caps) or raises a configured cap.
Restore the normal `director.harness_limits` ceilings first: a configured zero
will still be zero after reset.

`kanban queue` shows effective caps and reset times. While limited,
`session run` returns 429 with the harness, window and reset time.

## `wait`

```sh
kanban wait [flags]
```

Blocks until something happens on a board, then prints everything that happened since this consumer last waited, one line each. Agents run it as a background command to wake on the board's events without polling.

```sh
kanban wait --timeout 30m
kanban wait --event answered,job.done --json
```

| Flag           | Default                         | Description |
| -------------- | ------------------------------- | ----------- |
| `--board`      | `$KANBAN_BOARD_ID`              | Board ID. Without it, a director whose repo has project boards also waits on those. |
| `--event`      | all                             | Comma-separated kinds to wait for. |
| `--consumer`   | `session-$KANBAN_SESSION_ID` in a worker's session, else `$KANBAN_ACTOR@<board>` (or `cli@<board>`) | Names the waiter, so each consumer sees every event once. Each consumer keeps its own place on every board it waits on, so every board's director, `director@<board>`, has a cursor of its own. A consumer's first wait starts from now. |
| `--skip-actor` | `$KANBAN_ACTOR`                 | Ignore edits by this actor, so an agent isn't woken by its own changes. |
| `--timeout`    | `30m`                           | Give up after this long and exit 0 with no output. `0` waits forever. |
| `--json`       | `false`                         | Print the events as JSON. |

The kinds are `created`, `moved`, `archived`, `asked`, `answered`, `noted`, `job.done`, `session.idle`, `session.finished`, `session.waiting`, `session.error` and `session.stopped`. Each line has the time, the kind and whichever of the ticket slug, session, job, state, actor and text apply.

A director whose repo has project boards (`$KANBAN_PROJECT_BOARDS`) waits on them too, unless `--board` picks one. Such a wait returns as soon as any of the boards has something, and every event it prints counts as seen on its own board. A later wait never prints that event again, even when another wait by the same consumer was already running.

`wait` rides out a server restart and gives up once the server has been unreachable for 5 minutes, or when `--timeout` runs out.

## `pause`, `resume`

```sh
kanban pause [--json]
kanban resume [--json]
```

`kanban pause` turns on the server-wide **pause everything** switch: it stops every board's director (keeping the enabled ones ready to restart), refuses new worker starts, and blocks automatic peer review across all boards. `kanban resume` turns it off and starts the enabled directors again. The state persists across server restarts. Both commands print `paused` or `running`, or `{ "paused": true|false }` with `--json`.

## `director`

Runs a board's [director](/guide/director). Every command takes `--board`, which defaults to `$KANBAN_BOARD_ID`.

| Command                         | Description |
| ------------------------------- | ----------- |
| `director start`                | Starts the director, resuming its last conversation. |
| `director stop`                 | Stops it and turns it off. |
| `director status [--all-boards]` | Shows whether it's running, off, or on but not running (it exited on its own), its checkout, whether `.board/director.md` exists, its budgets, and a free-space warning when the data filesystem is below the `[disk]` limit. With `--all-boards`, prints the compact resumed-state summary (running commit and `.prev`, active harness limits, and each board's active workers, free slots per harness, and top queued ticket) without needing `--board`. |
| `director send <text>...`       | Types a message to it. The words are joined with spaces. |
| `director log [-n 10]`          | Prints its last messages. `-n`, `--n` sets how many. |
| `director screen [--lines 40]`  | Prints the bottom of its terminal as plain text. |
| `director attach`               | Connects your terminal to its PTY. See below. |

`start`, `stop` and `status` print the status, or the full status as JSON with `--json`. `director status --all-boards` ignores `--board` and prints the same compact resumed-state summary that operator directors receive after a restart, which is useful after an interactive director resumes or when checking state by hand; add `--json` for the structured form. The budgets come from [`board.json`](/guide/board-files#board-json). When a [limit across all boards](#worker-limits) is set, a `worker slots:` line shows both counts, such as `1/2 here, 6/8 overall (claude 1/2 here, 4/4 overall)`. When free space is below the [`[disk]`](/guide/configuration#director-check-ins) warning limit, the output adds a `disk:` line with free space, the limit, and the sizes of Done worktrees, job logs, and caches; `--json` includes the structured `disk` object.

### `director attach`

```sh
kanban director attach [--board <id>] [--detach-keys <keys>]
```

Connects your terminal to the director's PTY at full terminal size — the same terminal the web UI shows. If the director isn't running, it is started first.

Press `Ctrl+P` then `Ctrl+Q` to detach. The director keeps running in the background. Change the keys with `--detach-keys` (e.g. `ctrl-]`).

| Flag            | Default          | Description |
| --------------- | ---------------- | ----------- |
| `--board`       | `$KANBAN_BOARD_ID`, else `board.default` or the current repo's board | Board ID. |
| `--detach-keys` | `ctrl-p,ctrl-q`  | Keys that detach without stopping the director. |

## `staff`

Talks to the long-lived [staff agents](/guide/staff-agents) configured in `.board/board.json`'s `director.staff`. The board's director starts and restores them along with itself.

```sh
kanban staff send <name> --board <id> --prompt "scope <slug>"
kanban staff send <name> --board <id> --prompt-stdin --json <<'EOF'
scope <slug>
EOF
```

| Flag | Default | Description |
| --- | --- | --- |
| `--board` | `$KANBAN_BOARD_ID` | Board ID. |
| `--prompt` | none | What to tell the staff agent. One of `--prompt` or `--prompt-stdin` is required. |
| `--prompt-stdin` | `false` | Read the prompt from stdin instead, so it can span multiple lines. Sent as one bracketed paste plus Enter. |
| `--json` | `false` | Print `{ "board_id", "name", "sent": true }` as JSON. |

Without `--json`, a successful send prints `sent to staff <name> on board <id>`.

## `insights`

```sh
kanban insights [--hours N] [--board <id>] [--json]
```

Prints a compact, aligned business-insights report over the last `N` hours (default `24`): tickets moved to Done, landed commits, per-harness global machine-wide spend/usage (Claude Code and Codex are percent-only; OpenCode and Antigravity report tokens, and OpenCode cost), the review timeout rate per landed ticket (plus 7d-vs-previous-28d exceptions with ticket slugs), worker-hours and session starts/stops, current harness workers vs caps (zero capacity distinguished from uncapped), global server-wide Errors-board tickets filed vs closed as noise, global server-wide decision-model calls (share answered in time, timeouts, hit rate, p95 latency, and reviewed accuracy per call site for the configured model with earlier models kept separate, notice-queue depth at scoring time, and outcome joins).

It opens with a one-sentence **Summary** and the five [KPIs](/guide/insights-kpis), each with its value, the period before, its target, and better, worse, steady or too early to tell with the reason. `--json` has them under `.kpis`.

**Time from Doing to Done** follows: this window beside the one before, with the median, the median working time, the share spent working, queued for a job, running one, waiting for you or a harness limit, waiting for review and unknown, and the mix of models and sizes behind them. A table then compares the same board, model and size across the two windows, leaving out groups under 5 tickets and counting the unsized and unknown-model ones. The [API reference](/reference/api#get-apiinsights-hours-24-board-id) says what each part covers.

**Estimated cost of Done tickets** gives the median and total at public API list prices, not what a subscription costs, beside the window before: overall, by model and size, and by week. It also says how many tickets have full figures, what the others lack, and what the directors and staff agents used. Groups under 5 tickets with full figures are marked `(few)`. See [tokens and cost](/guide/model-insights#tokens-and-cost).

Two more tables follow. **Quality by model** has a row for each model that did the work, with its landed tickets, the share of reviewed tickets that passed first time, the number of send-backs, the follow-up fixes and who reviewed. A model without a verdict reads `not reviewed`, and follow-up fixes of tickets that landed less than 7 days ago read `so far`. The [API reference](/reference/api#get-apiinsights-hours-24-board-id) has the exact definitions. **Daily trend** has a row per UTC day, or per week for windows over 31 days.

Without `--board` the board-derived metrics are labeled server-wide across all boards. Everything is computed on request from local kanban data; nothing is collected in the background.

The first report for a scope and window can take a while on a busy board; the command waits for it.

```sh
kanban insights
kanban insights --hours 168 --board 7
kanban insights --json | jq .throughput
```

| Flag       | Default   | Description |
| ---------- | --------- | ----------- |
| `--hours`  | `24`      | Window in hours. |
| `--board`  | all       | Limit board-derived metrics to this board ID; omitted means server-wide across all boards. Spend is global (machine-wide) and reliability reads the server-wide Errors board. |
| `--json`   | `false`   | Print the full report as JSON. |

### `insights targets`

```sh
kanban insights targets [--json]
kanban insights targets set [--cost 2.40] [--speed 35m] [--first-pass 70%] [--follow-up 10%] [--friction 5] [--json]
```

Shows or sets the targets of the KPIs, for all boards. `--cost` is dollars per done ticket, `--speed` the typical time from Doing to Done, `--friction` minutes lost per hour worked. `none` removes a target, and those you don't name stay as they are. Only the user can change them: a director or worker is refused.

## `decision`

```sh
kanban decision list [--site <site>] [--model <model>] [--unreviewed] [--since 24h] [--limit 50] [--json]
kanban decision show <id> [--json]
kanban decision review <id> correct|wrong|unsure [--question <id>] [--expected <answer>] [--note <text>] [--json]
```

Inspects recorded decision-model calls and records whether each answer matched what really happened (see [decision calls](/guide/configuration#decision-calls)). Director and user only; worker sessions are refused (`403`).

- `list` shows recent calls with ID, time, site, model, subject, status (`ok`, `timeout`, `error`), latency, answer, and review status. `--since` accepts a Go duration (`24h`, `7d`) or RFC3339 timestamp.
- `show <id>` prints the full call, including the bounded redacted `state` sent to the model, full answer probabilities, and any recorded reviews.
- `review <id> correct|wrong|unsure` records a verdict for one question in the call (`--question` is required when a call has multiple questions, such as `finished_triage`'s `review_depth` and `attention_urgency`). Timeouts and errors cannot be reviewed (the server returns `409`). Reviewed answers feed the **Decision models** accuracy column in Insights once a use has at least 10 reviewed calls for the same model.

## `friction`

```sh
kanban friction report --category <category> [--minutes N] "<what happened; what would have helped>"
kanban friction list [--board <id|slug>] [--since 7d] [--json]
kanban friction link <report-id>... (--ticket <slug> | --unlink) [--board <id|slug>] [--json]
kanban friction analyze [--session N | --since 30d]
kanban friction sessions [--flagged] [--json]
kanban friction meta-review --session N [--dry-run] [--json]
```

The server scores stopped worker sessions from local agent logs independently of self-reports. `analyze` refreshes one session or backfills all boards by stop time (default 30 days, maximum 90 days); when a board opts into `director.meta_review`, flagged sessions also get a decision-model verdict there and on stop. Run it again after landing for tokens per landed line. `sessions` lists up to 500 results by descending score; `--flagged` keeps scores of 40/100 or more. Each row shows its verdict in `META-REVIEW`, and `--json` has signal counts, evidence references, the [score breakdown](/design/agent-friction), and the full verdict (`category`, `root_cause`, `evidence`, `cause`, `suggested_fix`, `confidence`, `duplicate_of`). Zero logs means trace evidence was unavailable, not that the run was clean.

`meta-review` runs the opt-in model review for one session: it builds a bounded, redacted condensed trace (signals plus selected event excerpts) and, unless `--dry-run`, sends it to the board's configured `director.meta_review` harness with the fixed rubric. `--dry-run` prints only the condensed trace and never calls a model or requires opt-in. A verdict is stored only for a flagged session within the board's per-day cap, which counts model attempts reserved before each call (including invalid output and repeated or concurrent reviews); it may cite only refs present in the trace, has terminal control sequences stripped, and is marked `duplicate_of` when it matches an open friction ticket, a friction report or an earlier verdict. The command prints the verdict; `--json` prints the full response.

Workers report friction (anything that cost them more than a few minutes or forced a workaround) while they work, and the director sees a summary in its [check-ins](/guide/director#check-ins). `report` records one report; inside a worker session the server fills in the session, board, ticket, harness and model from the session (`$KANBAN_SESSION_ID`), so it works from a sandbox the same way `kanban files note --as worker` does. The category is one of `tooling`, `environment`, `permissions`, `spec`, `tests`, `flaky`, `review` or `other`. `list` prints reports newest first: id, when, category, minutes, ticket, linked fix ticket, harness/model and text. `link` attaches one or more report IDs to the ticket meant to fix their cause (or relinks them with a new `--ticket`, or clears the link with `--unlink`) so Insights can compare reports before and after the fix landed.

```sh
kanban friction report --category environment --minutes 10 "nix develop sets GOFLAGS=-mod=vendor but there is no vendor/; GOFLAGS=-mod=mod works"
kanban friction list --board 7 --since 24h
```

| Flag | Default | Description |
| ---- | ------- | ----------- |
| `report --category` | (required) | One of the categories above. |
| `report --minutes` | none | Roughly how many minutes it cost. |
| `report --board`, `--ticket` | the session's | Board (id or slug) and ticket slug, for a report made outside a session. |
| `report --json` | `false` | Print the stored report as JSON. |
| `list --board` | all boards | Only this board's reports. |
| `list --since` | `7d` | How far back, as `Nd`, `Nh` or `Nm`. |
| `list --json` | `false` | Print JSON. |
| `sessions --flagged` | `false` | Only sessions scored 40/100 or more. |
| `sessions --json` | `false` | Print analyses with signals, evidence and any meta-review verdict as JSON. |
| `meta-review --session` | (required) | Session id to review. |
| `meta-review --dry-run` | `false` | Print the condensed trace without calling a model. |
| `meta-review --json` | `false` | Print the full response as JSON. |

## `files`

```sh
kanban files <command> [flags]
```

Works on a board's [`.board/` files](/guide/board-files) directly, with no server. This is the interface agents use for the board: the director runs it to plan, and workers to leave notes. You can also edit the files by hand. These commands take the board's lock, validate the edit and record it in the ticket's history.

Every `files` command takes these flags:

| Flag     | Default                                     | Description |
| -------- | ------------------------------------------- | ----------- |
| `--root` | the nearest directory up from here with `.board/board.json` | Project root that holds `.board/`. Inside a linked git worktree without `.board/board.json`, it resolves to the matching path in the main checkout (for both root boards and project boards); if neither has a board, it fails telling you what to run. (`files init` always uses `--root` directly.) |
| `--server` | `$KANBAN_URL`, else `$KANBAN_API_URL`     | Server to check for an existing board during `files init`, or to restore/read a missing `.board/` mirror through. |
| `--as`   | `$KANBAN_ACTOR`, else `worker` in a session, else `$USER` | Who's making the change, for the ticket's history, its reporter and a note's author. |
| `--json` | `false`                                     | Print JSON: the ticket for commands that change one, `{tickets, problems}` for `list`, the board for `init`. |

Without `--json`, commands that change a ticket print it: its slug, column and title, then its lane, body, open question, attachments and notes. Ticket JSON includes the ticket's `id` (the number session listings and `kanban ticket` commands use, when known from the server), `reporter` (the actor of its creation history entry), `labels`, its `notes` array (`at`, `author`, `text`), and `active_session_id` when one of its sessions' agents hasn't exited. `id` and `active_session_id` are response-only; they aren't written into the `.board/` ticket files.

### Inside a session

A worker's worktree holds its branch's copy of `.board/`, which the board never reads, may have no `.board/` mirror at all, and its sandbox may mount the board's checkout read-only. So when `$KANBAN_SESSION_ID` is set and you omit `--root` (or pass `--root` naming the session's board or its linked worktree), `files note`, `files attach`, `files detach`, `files answer`, `files dismiss` and `files ask --withdraw` save the edit through the server, using `$KANBAN_URL` (or `$KANBAN_API_URL`) and `$KANBAN_BOARD_ID`, which the server sets in every session. They print the saved ticket like the other `files` commands.

Outside a session, and for `files new`, `edit`, `difficulty`, `move`, `ask` and pinned notes too, they fall back to the server when they can't find, take the lock on, or write the board's files, such as when `.board/` is missing or a sandbox mounts it read-only, as long as `$KANBAN_BOARD_ID` and a server URL are set. The other `files` commands always write the local files. In a worker's worktree, that's the branch's copy of `.board/`, which reaches the board only if the branch is merged. With `--root`, an edit goes through the server only when the root (or its matching main-checkout path from a linked worktree) is the session's own board or one of `$KANBAN_PROJECT_BOARDS`, so it never reaches another board.

### `files init`

```sh
kanban files init --name <name> [--columns a,b,c] [--lanes a,b]
```

Creates `.board/board.json` in the current directory, or in `--root`. If the directory belongs to a board already stored on the server (found via `--server`, `$KANBAN_URL` or `$KANBAN_API_URL`, even without `$KANBAN_BOARD_ID`), `files init` refuses and restores the missing mirror from the database instead of creating an empty board; if a configured server is unreachable it fails instead of falling back to an empty local board.

| Flag        | Default                                  | Description |
| ----------- | ---------------------------------------- | ----------- |
| `--name`    | none                                     | Board name. Required. |
| `--columns` | `Backlog,Ready,Doing,Review,Done`        | Columns, left to right. |
| `--lanes`   | none                                     | Roadmap lanes. |

### `files list`

Lists tickets by column and rank as `COLUMN SLUG TITLE`, marking tickets with an open question `[needs you]`. Ticket files that don't parse or validate are listed as `BROKEN`, with the reason. If the local `.board/` mirror is missing and the server board is known from the session environment, the server restores it from the database and `list` reads that.

| Flag       | Default | Description |
| ---------- | ------- | ----------- |
| `--all`    | `false` | Include archived tickets. |
| `--column` | all     | Only this column (case-insensitive). |
| `--lane`   | all     | Only this lane. |
| `--label`  | all     | Only tickets carrying all these labels (comma-separated or repeated, case-insensitive). |
| `--reporter` | all   | Only tickets reported by `user`, `agent`, or an actor name such as `director`, `worker` or a staff agent. |
| `--inbox`  | `false` | Only tickets waiting on your answer. |
| `--summary` | `false` | With `--json`, omit each ticket's `body`, `notes` and `history` and print only its listing fields. The default `--json` keeps them. |

### `files show <slug>`

Prints one ticket. Like `files list`, it reads the server board and restores a missing `.board/` mirror from the database when needed.

### `files new <title>`

Adds a ticket at the bottom of its column. Its slug is made from the title, with `-2`, `-3` and so on added if it's taken.

| Flag       | Default          | Description |
| ---------- | ---------------- | ----------- |
| `--column` | `Untriaged` for agent actors when the board has it, else Backlog/first non-Untriaged (user) or first column | Column. |
| `--lane`   | none             | Roadmap lane. |
| `--body`   | none             | Markdown body. |
| `--label`  | none             | Labels, comma-separated or repeated. Suggested taxonomy: `feature`, `bug`, `productivity`, `performance`, `chore`. |
| `--parent` | none             | Slug of the ticket this was split from. |
| `--difficulty` | none         | Difficulty estimate: `S`, `M` or `L`. |

### `files edit <slug>`

Corrects an existing ticket's title, body, lane or difficulty in place, keeping its slug, notes and attachments and recording who edited in its history. Only the director and the user may edit a ticket; worker sessions and `--as worker` are refused (workers use `files note`). At least one field flag is required, and `--body` and `--body-stdin` cannot be combined.

| Flag | Default | Description |
| ---- | ------- | ----------- |
| `--title` | unchanged | New title. Must be non-empty. |
| `--body` | unchanged | New markdown body. Pass `""` to clear it. |
| `--body-stdin` | `false` | Read the new markdown body from stdin. |
| `--lane` | unchanged | New roadmap lane. Pass `""` to clear it. |
| `--difficulty` | unchanged | Difficulty estimate: `S`, `M` or `L`. Uses the same estimate recording path as `files difficulty`. |

### `files difficulty <slug> <S|M|L>`

Sets a ticket's difficulty estimate. The estimate at the first dispatch is kept as the forecast, and a later change is recorded as a re-estimate. `files show` prints the current one. `session run` warns when a ticket has none, and sends it all the same.

### `files move <slug> <column>`

Moves a ticket to the bottom of a column, or just above another ticket with `--before <slug>`. Use it to reorder within a column, too.

### `files note <slug> <text>`

Adds a note. With `--on` and `--at`, it's pinned to a point on an attachment. See [Stills](/guide/board-files#stills).

| Flag   | Description |
| ------ | ----------- |
| `--on` | The attachment the note is about: its `path`, exactly as `files show --json` prints it. The CLI doesn't check it, and a note whose `--on` matches no attachment isn't shown on any still. |
| `--at` | The point on it, as `X,Y`, each from 0 to 1, from the top left. Needs `--on` to show on the still. |

```sh
kanban files note coast-descent "Build is green, stills attached."
kanban files note coast-descent "Horizon is clipped" --on /work/out/stills/coast.png --at 0.5,0.2
```

To sign off work, prefer [`ticket verdict`](#ticket-verdict-slug-approve-changes-text-reason-reason-board-id-json), which also records the verdict. You can still use `kanban files note <slug> "Review: tests pass" --as director` after reviewing the current ticket commit. Local writes look for a single local branch ending in `/<slug>`. If no branch matches or several match, the note is saved without a commit and cannot satisfy required review. Server-backed writes use the ticket’s landing branch.

### `files ask <slug> <question>`

Puts a decision to the user. Until it's answered, the ticket is in the **Needs you** inbox, and `files list --inbox` lists it. Asking again replaces the question. `--option` offers an answer and can be repeated. The first option is shown as the recommended one.

```sh
kanban files ask coast-descent "Which fog?" --option "Keep v12" --option "Use v11"
```

`files ask <slug> --withdraw [reason]` takes the open question back, because it was settled some other way. The history records who withdrew it. In a worker session it goes through the server, which only allows the worker's own ticket.

### `files answer <slug> <answer>`

Answers the ticket's open question. It fails if there's none.

### `files dismiss <slug> [reason]`

Closes the ticket's open question without answering it. It leaves the inbox, the history records it as `dismissed`, and, when it goes through the server, the director is told that no answer is needed. Only you can dismiss: it's refused in agent sessions and wherever `$KANBAN_ACTOR` is set, which use `files ask <slug> --withdraw`.

### `files attach <slug> <path>`

Records a file kept outside git, such as a build's still, clip or log, on the ticket. The path must exist. Attaching the same path again replaces its entry. Image and video attachments show in the ticket's **info** tab and, when captioned, in the **Progress** view.

An image (`.png`, `.jpg`, `.jpeg`, `.webp` or `.gif`) or video clip (`.mp4` or `.webm`) of up to 25 MiB is copied into `<data dir>/attachments/<board>/<slug>/`, and the ticket records the copy as `path` and the original as `source`. A still or clip rendered in a session worktree therefore survives landing, which deletes the worktree. Video clips over 25 MiB are refused with a size-limit error; other files and larger images are recorded where they are. Worktree removal also copies any attachment still pointing inside the worktree before deleting it. Inside a session, or when the CLI can't write `.board/`, the server makes the copy, accepting regular files under the board's repo, its worktrees, or its attachment store, refusing escaping symlinks, secret locations, and any path outside those roots (including elsewhere in `<data dir>`) with a `403` naming the allowed folders. Because a worker's bubblewrap sandbox mounts a private `--tmpfs /tmp` that the host server cannot see, when a worker session passes a regular image or video clip (up to 25 MiB) in its own temp directory (`$TMPDIR`, `/tmp`), agent scratch folder (`~/.gemini/<app>/brain/<id>/scratch/`), or the ticket's own shared scratch folder (`~/.cache/<project>/scratch/<slug>/` or `~/.cache/<project>/scratch/<ticket-id>/`), the CLI resolves symlinks, checks it is not a secret location or under the kanban data dir, and uploads the bytes directly to `POST /api/boards/{id}/files/{slug}/attach/upload`. The numeric `<ticket-id>` is fetched from the server (never from an environment variable the worker can set), and the server refuses uploads from a worker session to any ticket it does not own. A successful attach prints the stored path and byte size (and `--json` includes a response-only `attached` receipt with `index`, `path` and `size`).

| Flag        | Description |
| ----------- | ----------- |
| `--kind`    | What it is, such as `still` or `log`. |
| `--caption` | A caption. Stills with the same caption are the same shot, lined up over time in **Progress**. |
| `--group`   | The version it belongs to, such as `v12`. The ticket's stills flip between the newest two groups, for a before/after. |

### `files detach <slug> <index>`

Removes the attachment at `index` (counting from 0, in the order `files show` lists them) and records a `detached` event in the ticket's history. The file itself is left alone. `files show` uses the server's `attachment_status` to display each attachment's size and marks a file `[file missing]` only when the server (or, outside a sandbox with no server status, the local filesystem) confirms it is gone; inside a session sandbox without server status, a file hidden from the sandbox is marked `[not visible from sandbox]`. The **Progress** view hides missing files.

With `--delete`, a copy in the attachment store (`<data dir>/attachments/<board>/`) is deleted too, once no other attachment on the board names it. Files anywhere else are never deleted. Through the server this is `DELETE /api/boards/{id}/files/{slug}/attachments/{n}`.

### `files archive <slug>`

Marks the ticket archived. Its file stays.

### `files watch`

Prints each change to the board's files as a JSON line, as it happens, whoever makes it: `{"kind": "board.updated"}`, `{"kind": "ticket.updated", "slug": "..."}` or `{"kind": "ticket.removed", "slug": "..."}`. `--once` exits after the first change, so an agent can run it in the background and be woken by the next edit. Without it, it runs until interrupted.

## `job`

Queues long-running commands, such as builds, renders and test suites, so agents don't have to babysit them in their terminal.

- A job runs `sh -c <command>` in a copy of its session's sandbox. It can do only what the session can, and it keeps running if the session stops.
- Without a session, `--board` runs it at the board's checkout in the director's sandbox. The director must be running, and the board's [`director.max_jobs_per_hour`](/guide/board-files#board-json) caps how many such jobs start in an hour.
- Jobs that name the same `--resource` run one at a time. Use it for anything only one job may use at once, such as a game editor or a GPU. Jobs without a resource start at once.
- Pass `--expect <duration>` (for example `--expect 5m`) to say how long a job expects to take. Among queued jobs for the same resource, a job may start ahead of earlier ones that expect at least 3 times as long (a 2-minute job passes queued 10-minute ones), and a job expected to take at most 10 minutes may also start ahead of any expected to take longer than that or stating nothing. A job that states no `--expect` passes none. To prevent starvation, a queued job is passed at most twice, and never once it has waited 60 minutes. Equal jobs keep their submission order, and nothing running is ever interrupted. If a job runs past twice its stated time, `job show` sets `overran_estimate: true` (`job list` notes `over estimate`). If it also ran longer than 10 minutes, later matching jobs from the same session or board/command on that resource count as long and pass none — decided by the most recent finished or running job with a stated expectation in that session or with that command, so one accurate run restores its priority. Order and pass counters survive a server restart.
- Every job has a time limit (`--timeout`, default 1h, at most 24h). When it runs out, the job's whole process group (or unit) gets SIGTERM, then SIGKILL 10 seconds later.
- `--stall 8m` marks the job as stalled when its log hasn't grown for 8 minutes. It keeps running, so whoever watches it can decide.
- Boards can set `resource_min_memory_gb` in `.board/board.json` (for example `{"unreal": 12}`) to require at least that much `MemAvailable` (from `/proc/meminfo`, in GiB) before a job on that resource starts. A held job stays at the head of its resource queue and shows `queued (waiting for memory: 9 of 12 GB free)` in `job list` and `wait_reason` / `memory_wait_since` in `job show`. It starts as soon as enough memory is free, and after 10 minutes the director gets one notice. Unset or `0` keeps the default behavior (no memory check). Set it with `kanban board update <id> --job-min-memory RESOURCE=GB`.
- If the kernel kills a detached job for memory (systemd `Result=oom-kill` or cgroup `oom_kill`), the job fails with `oom_killed: true` and `error: "killed by the kernel (out of memory)"`, and `job list` shows `failed (killed by kernel: out of memory)`.
- A job that states `--expect`, holds a `--resource` and has run 1.5 times that long while other jobs wait for the resource is reported once to its worker and the director, with how long it has run, what it expected and how many jobs wait. It is not stopped. The worker's notice is typed even while its agent is busy (the harness queues it); a director's own job has only the director to tell. The notice isn't repeated after a server restart, and the director's follows `director.notify`.
- Split long capture work into jobs of about 15 minutes that can be picked up where they stopped, so other jobs can run in between.
- `--artifact '<glob>'` lists the files the job made when it ends, relative to its directory.
- Jobs survive a server restart when systemd's user manager is running. Each runs as a transient user unit (`kanban-job-<id>-…`), and the new server reattaches to it: its log, time limit, `--stall` and `job cancel` keep working, and it keeps its resource. Queued jobs stay queued, in order.
- Without systemd, or with `serve --in-memory`, a running job ends with the server; without systemd the new server marks it failed.
- The server counts as without systemd when the user manager doesn't answer `systemctl --user` at startup, and logs why. Inside a session sandbox there is no user manager to ask. It asks three times and doesn't ask again until it restarts.
- `job wait`, `job log -f` and `job submit --wait` ride out a restart. They give up once the server has been unreachable for 5 minutes, or when `job wait --timeout` runs out.

```sh
# Queue an editor build, then wait for it.
kanban job submit --resource unreal --timeout 40m --stall 8m \
  --artifact 'out/stills/*.png' -- scripts/build.sh
kanban job wait 12 --log --timeout 1h

# Run, stream the log and exit with the job's exit code.
kanban job submit --wait -- go test ./...

kanban job list          # queued and running jobs
kanban job list --all    # with finished ones
kanban job log 12 -f
kanban job cancel 12
kanban job first 14      # director or user: run job 14 next on its resource
kanban job hold unreal --pid $$   # user: keep jobs off the GPU while this process runs
```

### `job submit -- <command>...`

Queues a job and prints its ID. In a worker session (`KANBAN_SESSION_ID` is set), plain asynchronous submission also prints a hint to run `kanban job wait <id>`. The hint is omitted with `--json` or `--wait`.

After `--`, a single argument runs as a shell script, so `kanban job submit -- 'make && make test'` runs both commands on success. With multiple arguments, each word is literal, including empty strings, spaces and shell operators. For example, `kanban job submit -- bash -c 'printf "%s\n" "$1"' _ 'a b'` passes `a b` as one argument to the nested shell.

For a job with a `--resource`, submit also prints to stderr how long your last 5 jobs on that resource really took beside what they expected, such as `Your recent unreal jobs, took/expected (newest first): 57m/30m, 22m/10m`. "Your" jobs are the same session's, or the director's on that board. Only jobs that stated `--expect` count, and of those that didn't succeed only the ones that ran past it. When at least two, and more than half, ran over by more than 10%, it also suggests a `--expect` scaled by their median overrun.

If your work depends on the job, wait in the same turn. Use a `--timeout` shorter than your shell tool's command limit so `job wait` exits `75` cleanly instead of being killed with `143` (`SIGTERM`); if it exits `75` while the job is still queued or running, wait again. As a backstop, the server sends a completion notice to the job's worker session if it is idle at its agent prompt. It skips busy or gone sessions.

| Flag         | Default              | Description |
| ------------ | -------------------- | ----------- |
| `--session`  | `$KANBAN_SESSION_ID` | Session whose sandbox the job runs in. |
| `--board`    | `$KANBAN_BOARD_ID`   | Without a session, run at this board's checkout in its director's sandbox. |
| `--dir`      | the workspace        | Directory to run in, relative to the workspace. |
| `--env`      | none                 | `KEY=VALUE` to set for the job. Repeatable. |
| `--name`     | none                 | Short name for the job. |
| `--resource` | none                 | Resource the job holds while it runs, such as `unreal`. |
| `--timeout`  | `1h`                 | Stop the job after this long. At most `24h`. |
| `--stall`    | none                 | Mark the job stalled when its log doesn't grow for this long. |
| `--expect`   | none                 | Expected runtime (e.g. `5m`). A job may start ahead of queued ones on the same resource that expect at least 3 times as long, and one expecting at most `10m` also ahead of longer or unstated ones (each queued job is passed at most twice, and never after waiting `60m`). |
| `--artifact` | none                 | Glob of files the job makes, relative to its directory. Repeatable. |
| `--wait`     | `false`              | Wait for the job like `job wait --log`, and exit with its exit code. |
| `--json`     | `false`              | Print the job as JSON. |

### `job list`

Lists running jobs first, queued jobs in their real start order (showing the `EXPECT` column), and finished jobs (with `--all`) newest first. A job moved with `job first` says so, and by whom, in `STATE`, such as `queued (moved to front by director, 1 ahead)`. For a running job that stated `--expect`, the `LEFT` column shows the expected time left (`12m left`) or how far past it the job is (`27m over`). The server keeps the 500 most recently finished jobs and their logs across all resources.

| Flag            | Default            | Description |
| --------------- | ------------------ | ----------- |
| `-a`, `--all`   | `false`            | Include finished jobs. |
| `--board`       | `$KANBAN_BOARD_ID` | Only this board's jobs. |
| `--ticket`      | all                | Only this ticket's jobs (ticket ID). |
| `--resource`    | all                | Only jobs on this resource. |
| `--limit`       | `50`               | At most this many jobs. |
| `--json`        | `false`            | Print JSON. |

### `job hold <resource>` and `job release <resource>`

Keeps a resource for you while one of your processes runs, for example the GPU
while you play a game. While a resource is held, no job starts on it, and a job
already running on it is frozen (`systemctl --user freeze`; a job that runs as a
child of the server is stopped with `SIGSTOP`). Such jobs show `waiting: you are
playing`. They carry on when the hold ends. Frozen time doesn't count toward
`--timeout`, `--stall` or `--expect`, and no overrun or memory notice is sent for
a held job. A frozen job keeps its memory and its resource. Canceling one thaws
it first, so it can clean up.

| Flag    | Default                        | Description |
| ------- | ------------------------------ | ----------- |
| `--pid` | the shell that runs `job hold` | Process the hold belongs to. |

The hold ends with that process, also after a crash or a server restart, or with
`kanban job release <resource>`, which ends every hold on the resource. Only the
user may hold or release: the director and sessions are refused, and so is a
process that a session or a job started. In a launch script, don't let a refusal
or a stopped server stop the launch:

```sh
kanban job hold unreal --pid $$ || true
```

[`play`](https://github.com/jmelahman/monorepo/tree/master/tools/sandbox) does
this for every game. systemd counts frozen time against a unit's
`RuntimeMaxSec`, so a unit whose job uses a resource gets 12 hours more than its
timeout: a job frozen for longer than that in total is killed.

### Other `job` commands

| Command                     | Description |
| --------------------------- | ----------- |
| `job show <id>`             | Prints the job as JSON. |
| `job log <id> [-f]`         | Prints the job's output. `-f`, `--follow` keeps printing until the job ends. |
| `job wait <id> [--log] [--timeout <duration>]` | Waits for the job to end. Exit codes: `0` succeeded, the job's own code if failed (`1` if none), `124` job timed out, `130` job canceled, `75` `--timeout` expired while still queued or running (prints state and queue position without canceling the job), and `1` wait/CLI error (such as an unknown job or server unreachable for 5 minutes). `--log` streams output, and `--json` prints the finished job. `--timeout` limits the wait without canceling the job; the default (`0`) waits indefinitely. Set it shorter than your shell tool's limit to avoid `143` (`SIGTERM`). |
| `job cancel <id>`           | Stops a queued or running job. |
| `job first <id>`            | Moves a queued job to the front of its resource's queue, so it starts when the running job ends. The running job is not stopped. No job passes a moved job, and of two moved jobs the later move goes first. The move survives a server restart. Only the board's director or the user may call it; a worker session is refused. A running or finished job is an error. |

The job's ID is in `$KANBAN_JOB_ID` while it runs. Its files are in the server's data directory under `jobs/`.

## `eval judge`

`kanban eval judge RUBRIC.json TRANSCRIPT.jsonl --endpoint http://127.0.0.1:8085/v1/systemone`
runs one typed kev question set over recorded fixture CLI calls. It writes a
JSON judge report and exits nonzero for a failed or inconclusive rubric. Use
`--model` to record the pinned kev model name. It reads no live server settings.
See [fixture judge input](/guide/eval-suite#running-the-fixture-judge).

## `progress qa`

Compare a locally saved Progress screenshot to a reference still:

```sh
kanban progress qa reference.png candidate.png --send-images --account-id "$CLOUDFLARE_ACCOUNT_ID"
```

This requires `KANBAN_CLEF_TOKEN` in the environment. Both PNG/JPEG files
(max 4 MiB and 16 megapixels each) and any `--intent` text **leave the machine
for Cloudflare**. Use only stills and intent text you are allowed to share.
Text redaction is best effort and does not scrub pixels or image metadata.
[Cloudflare documents](https://developers.cloudflare.com/workers-ai/models/clef/)
zero data retention for Clef and bills media as input tokens. The command
does not use the board's backend settings or alter any Progress attachments.

`--model clef-flash` selects the faster hosted model (default: `clef`).
`--threshold` sets the minimum match probability for `likely_match` (default:
`0.8`); a lower score yields `review`. The result is advisory, never acceptance
or rejection of the work. If Clef is unavailable, the report is
`inconclusive` and ordinary human QA is unchanged.

## `config`

Reads and changes [configuration](/guide/configuration), like `git config`. Keys use dots, such as `sync.allow_rebase`.

- `--global` uses your user config.
- `--local --board <id>` uses that board's project file (`.kanban.toml` or `.config/kanban/config.toml`).
- Without either, `list` and `get` show the merged settings. `set` and `unset` require one.

```sh
kanban config list
kanban config get merge.default_strategy
kanban config set sync.allow_rebase false --global
kanban config set branches.prefix feat --local --board playground
kanban config set sandbox.binds '["~/.cache/myproject"]' --global
kanban config set sandbox.env.FOO bar --global
kanban config unset plans.dir --global
```

Lists and tables take a JSON value. `set` and `unset` rewrite the file, so comments are lost.

## `env`

Manages a board's [environment variables](/guide/configuration#board-environment-variables). Values are secret and can't be printed.

```sh
kanban env list playground
kanban env set playground MY_API_KEY=sk-abc123 OTHER_TOKEN=xyz
kanban env unset playground MY_API_KEY
```

## `server`

Inspects, deploys, and rolls back the live kanban server binary (`$KANBAN_SERVER_BIN`, defaulting to `$KANBAN_DATA_DIR/bin/kanban-server`). Only the user or a board director may call `deploy` or `rollback`; worker sessions receive `403`.

```sh
kanban server version [--json]
kanban server deploy [--dry-run] [--ref <ref>] [--json]
kanban server rollback [--json]
```

- `server version` prints the running binary's version, commit, last deploy/rollback metadata, binary path, and whether a `.prev` backup is available.
- `server deploy` asks the server to archive `master` (or `--ref`) into a temp dir, build the web frontend and Go binary (`-tags=embed`), smoke-test it on a free loopback port against a temp data dir (`GET /` and `GET /api/boards`), save the previous binary as `.prev`, atomically rename the new binary into place, and restart via systemd (`Restart=on-failure`). `--dry-run` stops after the smoke test.
- `server rollback` atomically restores `.prev` over the server binary and restarts. If the server cannot start at all, restore `.prev` over the server binary by hand on the host and restart `kanban.service`.

## Environment variables

| Variable               | Equivalent flag         |
| ---------------------- | ----------------------- |
| `KANBAN_URL`           | `--server`              |
| `KANBAN_API_URL`       | `--server`, if `KANBAN_URL` is unset |
| `KANBAN_BACKEND_URL`   | `web --backend`         |
| `KANBAN_CONFIG`        | `serve --config`        |
| `KANBAN_DATA_DIR`      | `serve --data-dir`      |
| `KANBAN_WORKTREES_DIR` | `serve --worktrees-dir` |

A flag you pass explicitly wins over its environment variable.

These have no flag:

| Variable              | Description |
| --------------------- | ----------- |
| `KANBAN_BOARD_COMMIT` | Set to `0` before `kanban serve` to stop it committing [`.board/` changes](/guide/board-files#editing-the-files) to git. |
| `KANBAN_API_BASE`     | The URL sessions call the server's API at, set before `kanban serve`. Defaults to loopback on the `--addr` port. |
| `KANBAN_ALLOWED_HOSTS` | Comma-separated extra `Host` names accepted besides loopback, for `kanban serve` behind a reverse proxy (tailscale serve, nginx, `kanban web`). Overrides `[server].allowed_hosts`. |
| `KANBAN_ACTOR`        | Who's acting: the default for `files --as` and `wait --skip-actor`, and part of the default `wait --consumer`. The director's sandbox sets it to `director`. |
| `KANBAN_PROJECT_BOARDS` | The project boards a repo-root director runs. `wait` waits on them too, and `files` may write to them through the server. |
| `KANBAN_CLEF_TOKEN`   | Cloudflare Workers AI API token for the optional `[decision] backend = "clef"` decision model backend. Never logged and never written to config. |

Sessions also get `KANBAN_API_URL`, `KANBAN_SESSION_ID` and `KANBAN_BOARD_ID`, which the commands above use as defaults. With them set, `files note` and `files answer` write through the server instead of the worktree's copy of `.board/`. See [Inside a session](#inside-a-session).

With `KANBAN_BOARD_ID` and a server set, `files new`, `edit`, `difficulty`, `move`, `note`, `ask`, `answer`, `dismiss`, `attach` and `detach` also write through the server whenever they can't find, take the lock on, or write `.board/`, such as when the mirror is missing or a sandbox mounts it read-only. With `--root`, they do this only when the root (or its matching main-checkout path from a linked worktree) is that board's directory or the directory of a board in `KANBAN_PROJECT_BOARDS`, the project boards a repo-root director runs.
