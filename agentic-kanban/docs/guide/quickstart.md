# Quickstart

This walks through creating a board and a ticket, then handing the ticket to an agent.

## 1. Open the UI

Start the server with `kanban serve` and open <http://localhost:7474/>. You'll see an empty list of boards.

<img class="light-only" src="/quickstart-01-empty-light.png" alt="Empty boards list" />
<img class="dark-only" src="/quickstart-01-empty-dark.png" alt="Empty boards list" />

## 2. Create a board

Press **B** to open **New board**. Give it a name and the path to a git repository on your machine.

<img class="light-only" src="/quickstart-02-create-board-light.png" alt="Create board dialog" />
<img class="dark-only" src="/quickstart-02-create-board-dark.png" alt="Create board dialog" />

The board opens with five columns: `Backlog`, `Ready`, `Doing`, `Review`, and `Done`. A ticket moves to `Doing` when its worker starts and to `Review` when the worker finishes with commits; see [Automatic column moves](/guide/board-files#automatic-column-moves).

<img class="light-only" src="/quickstart-03-empty-board-light.png" alt="Empty board" />
<img class="dark-only" src="/quickstart-03-empty-board-dark.png" alt="Empty board" />

## 3. Create a ticket

Click **+** on the `Backlog` column. Give the ticket a title and describe the task in markdown. The description is what the agent works from.

<img class="light-only" src="/quickstart-04-create-ticket-light.png" alt="Create ticket" />
<img class="dark-only" src="/quickstart-04-create-ticket-dark.png" alt="Create ticket" />

## 4. Start a session

Open the ticket and click **Start session**. Kanban creates a worktree, starts its container, and launches the agent. The first start pulls or builds the container image, so it can take a few minutes.

The ticket has several tabs:

- **agent**: the agent's terminal.
- **terminal**: a plain shell in the same container.
- **tasks**: run tasks from the repo's `.vscode/tasks.json`.
- **diff**: everything the agent has changed.
- **info**: the branch, container, pull request, and ports.

## 5. Review the changes

The **diff** tab shows the branch's changes as a unified diff. Each changed file has a header with its path and its added and removed line counts, then the file's hunks with added lines in green and removed lines in red.

## 6. Review and land

The ticket moves to `Review` when its worker finishes with commits. Review the branch's commits, diffstat, and whether it rebases cleanly with:

```sh
kanban ticket review <slug>
```

Once you're happy with the changes, land the branch onto the base branch with linear history (no merge commits, pushing, or force-updating):

```sh
kanban ticket land <slug> --dry-run   # preview the rebased commits
kanban ticket land <slug> --done      # fast-forward the base branch and move the ticket to Done
```

`--done` also stops the session and safely cleans up the worktree and branch when there are no unmerged commits or uncommitted changes. Landing uses `git merge --ff-only` when the main checkout has the base branch checked out, and only the board director or the user may run it. See the [CLI reference](/reference/cli) for details on `ticket review` and `ticket land`.

## Next steps

- Set per-repo policy in [`.kanban.toml`](./configuration).
- Create and manage tickets from the [CLI](/reference/cli) or the [REST API](/reference/api).
- Let an agent create tickets with the [`kanban` CLI](/reference/cli).
