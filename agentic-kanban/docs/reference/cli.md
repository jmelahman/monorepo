# CLI

The `kanban` binary runs the server. It also has commands for working with a running server from your terminal.

```text
kanban
├── serve              Start the server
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
│   └── restart        Restart a session
├── job
│   ├── submit         Queue a command in a session's sandbox
│   ├── list           List jobs
│   ├── show           Print a job as JSON
│   ├── log            Print a job's log
│   ├── wait           Wait for a job and exit with its code
│   └── cancel         Stop a job
├── director
│   ├── status         Show whether the director runs, and its budgets
│   ├── start          Start the director, resuming its conversation
│   ├── pause          Pause the director until resumed
│   ├── resume         Resume a paused director
│   ├── stop           Stop the director and turn it off
│   ├── attach         Attach your terminal to the director's agent
│   ├── send           Tell the director something
│   ├── log            Print the director's last messages
│   └── screen         Print the bottom of the director's terminal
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

Every command except `serve`, `files`, `man`, and `skill` connects to the server at `--server`, which defaults to `http://localhost:7474`. You can also set it with `$KANBAN_URL`. Inside a session, the server sets `$KANBAN_API_URL`, which commands use when neither is given. Commands that print a summary accept `--json` to print the full API response instead.

### Finding the board

Commands that take an optional board or ticket ID use [`board.default`](/guide/configuration#default-board) when it's set. Otherwise they work out the board from your current directory, using the git repo you're in. If several boards use the same repo, kanban picks the one whose [project directory](/guide/monorepos) best matches where you are. Boards that kanban maintains itself (such as the [error reports](/guide/configuration) board) are never picked this way, so reach them with their ID or slug. If it can't decide, pass the ID or `--board`.

Commands that change or delete a board always need an explicit ID.

## `serve`

```sh
kanban serve [flags]
```

| Flag                 | Default                              | Description |
| -------------------- | ------------------------------------ | ----------- |
| `--addr`             | `:7474`                              | Address to listen on. |
| `--data-dir`         | XDG data dir                         | Where the database and worktrees are stored. Env: `KANBAN_DATA_DIR`. |
| `--worktrees-dir`    | `<data-dir>/worktrees`               | Where worktrees are created. Env: `KANBAN_WORKTREES_DIR`. |
| `--config`           | `~/.config/kanban/config.toml`       | Your user config file. Env: `KANBAN_CONFIG`. |
| `--in-memory`        | `false`                              | Use a temporary database that's deleted on shutdown. For testing only. |

## `web`

```sh
kanban web --backend URL [--addr ADDR]
```

Serves the web UI from this machine and forwards its API calls and terminal connections to a `kanban serve` running somewhere else. It keeps no data of its own and runs no sessions. See [UI on a different machine](/guide/mobile#ui-on-a-different-machine).

| Flag        | Default | Description |
| ----------- | ------- | ----------- |
| `--backend` | none    | Base URL of the kanban server to forward to, for example `http://devbox:7474`. Required. Env: `KANBAN_BACKEND_URL`. |
| `--addr`    | `:7474` | Address to listen on. |

## `man`

```sh
kanban man -o <dir>
```

Writes a man page for every command to `<dir>`, creating it if needed. Pages are named after the command, such as `kanban-ticket-attach.1`. Any `kanban.1` or `kanban-*.1` already in `<dir>` is deleted first, so pages for removed commands don't linger. Other files are left alone. See [Man pages](/guide/install#man-pages).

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

Prints every board as an `ID SLUG NAME KIND` table. `KIND` is blank for ordinary boards, and `errors` for the board kanban files its own errors on.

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

Changes the board settings you pass. Takes the same flags as `board create`.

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
| `--harness`     | board default                    | Agent to use, such as `claude` or `agy`. Needs `--attach`. |
| `--detach-keys` | `ctrl-p,ctrl-q`                  | Keys that detach from the agent. |
| `--json`        | `false`                          | Print the ticket as JSON. |

```sh
# Describe the task, then work with the agent.
kanban ticket create

# Create it but stay in your shell.
kanban ticket create --attach=false

# From a script.
kanban ticket create --board playground --title "Wire CI" --column "In Progress"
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
- `--done` moves the ticket to `Done` and adds a note with the landed master SHA and commit list.
- `--branch` overrides the branch to land (defaults to the ticket's session branch or `kanban/<project>/<slug>`).
- `--json` prints the result as JSON.

If the main checkout has the base branch checked out, fast-forwarding uses `git merge --ff-only`, refusing if uncommitted changes in touched files would be overwritten. The rebase ignores the repo's `.gitattributes` filters (so git-lfs files never make the temporary worktree look dirty), hooks, `rebase.autoStash` and `rebase.updateRefs`. Landing refuses while `core.worktree` is set in the repository's shared `.git/config`, since git in the main checkout would then update another directory; remove it and set per-worktree values with `git config --worktree`. Only the board's director or the user may run this command; worker sessions are rejected with `403`.

### `ticket restart [id]`

Restarts the ticket's session. It ends the session's sandbox, and every process in it, and starts a new one, which also restarts the agent. The worktree, branch, and ports stay the same. The ticket needs a session; if it has none, `ticket attach` creates one. `--json` prints the session.

This works like `session restart`, but it takes a ticket ID.

## `column archive-all <id>`

Archives every ticket in the column. Find column IDs with `kanban board state`.

## `session`

| Command                          | Description |
| -------------------------------- | ----------- |
| `session ensure --ticket <id or slug>` | Creates the ticket's session if it has none. A slug is looked up on `--board`. `--harness <id>` sets the session's harness before its agent starts. |
| `session start <id>`             | Starts a session. |
| `session stop <id>`              | Stops a session. |
| `session restart <id>`           | Restarts a session. |
| `session list`                   | Lists the board's sessions, the harness each one runs, and whether its agent is running. |
| `session run --ticket <slug> --prompt <text>` | Gives a ticket to a worker agent. It starts the ticket's session and its agent with the prompt (on the agent's command line), or types the prompt into the agent that's already running. `--prompt-stdin` reads the prompt from stdin. `--harness <id>` picks the agent, such as `claude` or `agy`, and keeps it for the session; without it the session keeps its current one. The board's `max_sessions` caps how many agents run at once and `harness_limits` how many run each harness: a full cap fails with 429 naming it. |
| `session send <id> <text>`       | Types a message into the session's running agent and presses Enter. Sent to an agent that is still starting, it waits (up to a minute) for the agent to be ready. |
| `session log <id> [-n 10]`       | Prints the last messages of the session's conversation (Claude Code only). |
| `session screen <id> [--lines 40]` | Prints the bottom of the agent's terminal as plain text. |

`ensure` and `run` take a ticket; the others take a session ID. `ensure`, `list` and `run` take `--board`, which defaults to `$KANBAN_BOARD_ID`. `ensure` treats a numeric `--ticket` as a ticket ID unless `--board` is given.

## `wait`

Blocks until something happens on a board, then prints everything that happened since this consumer last waited, one line each. Agents run it as a background command to wake on the board's events without polling.

```sh
kanban wait --timeout 30m
kanban wait --event answered,job.done --json
```

- Kinds: `created`, `moved`, `archived`, `asked`, `answered`, `noted`, `job.done`, `session.idle`, `session.waiting`, `session.error` and `session.stopped`. `--event` picks some; the default is all.
- `--consumer` names the waiter, so each consumer sees every event once. Each consumer keeps its own place on every board it waits on. The default is `session-$KANBAN_SESSION_ID` inside a worker's session. Otherwise it is `$KANBAN_ACTOR@<board>` (or `cli@<board>`), so every board's director, `director@<board>`, has a cursor of its own. A consumer's first wait starts from now.
- A director whose repo has project boards (`$KANBAN_PROJECT_BOARDS`) waits on them too, unless `--board` picks one. Such a wait returns as soon as any of the boards has something, and every event it prints counts as seen on its own board. A later wait never prints that event again, even when another wait by the same consumer was already running.
- Edits by `--skip-actor` (default `$KANBAN_ACTOR`) don't wake it, so an agent isn't woken by its own changes.
- After `--timeout` (default 30m; 0 waits forever) it prints nothing and exits 0.
- `--board` defaults to `$KANBAN_BOARD_ID`.

## `director`

Runs a board's [director](/guide/director). Each command takes `--board`, which defaults to `$KANBAN_BOARD_ID`.

| Command                | Description |
| ---------------------- | ----------- |
| `director start`       | Starts the director, resuming its last conversation. |
| `director pause`       | Stops it until `resume`, even across server restarts. |
| `director resume`      | Starts a paused director. |
| `director stop`        | Stops it and turns it off. |
| `director status`      | Shows whether it runs, its checkout and its budgets. |
| `director send <text>` | Types a message to it. |
| `director log [-n 10]` | Prints its last messages. |
| `director screen [--lines 40]` | Prints the bottom of its terminal as plain text. |

## `job`

Queues long-running commands, such as builds, renders and test suites, so agents don't have to babysit them in their terminal.

- A job runs `sh -c <command>` in a copy of its session's sandbox. It can do only what the session can, and it keeps running if the session stops.
- Jobs that name the same `--resource` run one at a time, oldest first. Use it for anything only one job may use at once, such as a game editor or a GPU. Jobs without a resource start at once.
- Every job has a time limit (`--timeout`, default 1h, at most 24h). When it runs out, the job's whole process group gets SIGTERM, then SIGKILL 10 seconds later.
- `--stall 8m` marks the job as stalled when its log hasn't grown for 8 minutes. It keeps running, so whoever watches it can decide.
- `--artifact '<glob>'` lists the files the job made when it ends, relative to its directory.
- Jobs don't survive a server restart. The new server marks them failed.

```sh
# Queue an editor build, then wait for it.
kanban job submit --resource unreal --timeout 40m --stall 8m \
  --artifact 'out/stills/*.png' -- scripts/build.sh
kanban job wait 12 --log

# Run, stream the log and exit with the job's exit code.
kanban job submit --wait -- go test ./...

kanban job list          # queued and running jobs
kanban job list --all    # with finished ones
kanban job log 12 -f
kanban job cancel 12
```

| Command                     | Description |
| --------------------------- | ----------- |
| `job submit -- <command>`   | Queues a job and prints its ID. `--session` defaults to `$KANBAN_SESSION_ID`. Without a session, `--board` (default `$KANBAN_BOARD_ID`) runs it at the board's checkout in the director's sandbox, within the board's `max_jobs_per_hour`. `--dir` is relative to the workspace. `--env KEY=VALUE` adds variables. `--wait` waits like `job wait --log`. |
| `job list`                  | Lists queued and running jobs, newest first. `--all` includes finished ones. Filter with `--board` (default `$KANBAN_BOARD_ID`), `--ticket` or `--resource`. |
| `job show <id>`             | Prints the job as JSON. |
| `job log <id>`              | Prints the job's output. `-f` follows it until the job ends. |
| `job wait <id>`             | Waits for the job to end. It exits 0 if the job succeeded, with the job's own code if it failed, 124 if it timed out and 130 if it was canceled. `--log` streams the output while waiting. |
| `job cancel <id>`           | Stops a queued or running job. |

The job's ID is in `$KANBAN_JOB_ID` while it runs. Its files are in the server's data directory under `jobs/`.

## `director`

Controls a board's director agent. Pass `--board <id>` (or rely on `$KANBAN_BOARD_ID`; `director attach` also falls back to `board.default` or the current repo).

### `director attach`

```sh
kanban director attach [--board <id>] [--detach-keys <keys>]
```

Connects your terminal to the director's PTY at full terminal size — the same terminal the web UI shows. If the director isn't running, it is started first.

Press `Ctrl+P` then `Ctrl+Q` to detach. The director keeps running in the background. Change the keys with `--detach-keys` (e.g. `ctrl-]`).

| Flag            | Default          | Description |
| --------------- | ---------------- | ----------- |
| `--board`       | `$KANBAN_BOARD_ID` or repo board | Board ID. |
| `--detach-keys` | `ctrl-p,ctrl-q`  | Keys that detach without stopping the director. |

Other subcommands: `status`, `start`, `pause`, `resume`, `stop`, `send <text>...`, `log [-n N]`, and `screen [--lines N]`.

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
kanban config unset github.draft_column --global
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
- `server rollback` atomically restores `.prev` over the server binary and restarts. If the server cannot start at all, run `scripts/rollback-server.sh` directly on the host.

## Environment variables

| Variable               | Equivalent flag         |
| ---------------------- | ----------------------- |
| `KANBAN_URL`           | `--server`              |
| `KANBAN_API_URL`       | `--server`, if `KANBAN_URL` is unset |
| `KANBAN_BACKEND_URL`   | `web --backend`         |
| `KANBAN_CONFIG`        | `serve --config`        |
| `KANBAN_DATA_DIR`      | `serve --data-dir`      |
| `KANBAN_WORKTREES_DIR` | `serve --worktrees-dir` |
| `KANBAN_CLAUDE_CONFIG` | `serve --claude-config` |

A flag you pass explicitly wins over its environment variable.

Sessions also get `KANBAN_SESSION_ID` and `KANBAN_BOARD_ID`. With them set, `files note` and `files answer` write through the server instead of the worktree's copy of `.board/`.

With `KANBAN_BOARD_ID` and a server set, `files new`, `move`, `note`, `ask` and `answer` also write through the server whenever they can't take the board's lock or write `.board/`, such as when a sandbox mounts it read-only. With `--root`, they do this only when the root is that board's directory or the directory of a board in `KANBAN_PROJECT_BOARDS`, the project boards a repo-root director runs.
