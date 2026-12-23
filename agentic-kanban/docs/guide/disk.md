# Disk space

`kanban disk` shows what takes space and clears what may safely go. The server decides what may go, so a mistake by whoever runs the command (the director or you) doesn't lose work.

```sh
kanban disk report                 # biggest first, with whether each may go or why not
kanban disk clear --until 40 --dry-run
kanban disk clear --until 40       # cheapest to rebuild first
kanban disk clear ~/.cache/go-build
```

## Declare clearable places

A board lists them in its `board.json` under `clearable`:

```json
"clearable": [
  { "name": "Go build cache", "path": "~/.cache/go-build", "rebuild_cost": 1, "busy": ["go", "compile", "link", "gopls"] },
  { "name": "packaged builds", "path": "out/package_*", "keep_newest": 3, "rebuild_cost": 5 }
]
```

| Field | Meaning |
|-------|---------|
| `name` | What made these; shown in the report. Required. |
| `path` | A glob; each match is one item. Relative to the project folder, or starting `~/`. No `..` and no `**`. It must be at least three folders deep. Required. |
| `keep_newest` | Never clear the newest N matches. |
| `rebuild_cost` | `--until` clears the lowest first, biggest first among equals. |
| `busy` | Program names that use the place without holding its files open. While one of your processes has such a name, the items are kept. |

A declaration does nothing until you approve it, from your own shell, in the project folder:

```sh
kanban disk allow
```

`allow` shows what it approved. It replaces the folder's earlier approvals, which are kept in `clearable.json` beside your user config (`~/.config/kanban/`). Session sandboxes can't write there, and there is no API for it. An entry that changes in `board.json` is not cleared until you run `allow` again.

### Suggested places

For agentic-kanban:

```json
{ "name": "Go build cache", "path": "~/.cache/go-build", "rebuild_cost": 1, "busy": ["go", "compile", "link", "gopls"] },
{ "name": "Go module cache", "path": "~/go/pkg/mod", "rebuild_cost": 3, "busy": ["go", "compile", "link", "gopls"] },
{ "name": "Bun install cache", "path": "~/.bun/install/cache", "rebuild_cost": 3, "busy": ["bun"] }
```

For veloverse:

```json
{ "name": "packaged builds", "path": "out/package_*", "keep_newest": 3, "rebuild_cost": 5 },
{ "name": "Unreal derived data", "path": "~/.cache/veloverse/unreal/ddc", "rebuild_cost": 8, "busy": ["UnrealEditor", "UnrealEditor-Cm", "ShaderCompileWo"] }
```

Linux shortens process names to 15 characters, so `busy` names must be written that way. Check that a path holds only what can be rebuilt before you approve it.

## What is never cleared

Paths are resolved (`..` and symlinks) before anything is checked, and everything is checked again after the item is set aside, just before it is deleted. The server keeps an item when:

- it is not a match of an approved entry, or the entry's folder now resolves somewhere else;
- it is a symlink;
- it is, or is inside or above, the server's data, `~/.local/bin`, your settings, keys or agent history;
- it is, or holds, your home folder, a board's repository or project folder, or a worktree folder;
- a `.keep` file is in it or in any folder above it;
- it is or holds a git repository, worktree or `.board/`, or git tracks or would commit anything in it;
- something in it is named like a backup (`backup` anywhere in the name, or `.bak`);
- a running worker or job uses it, a process of yours has it open, works in it or names it on its command line, or something is mounted in it;
- anything it needs to check can't be read, including one of your processes.

A symlink inside an item is removed as a link; its target is not touched. Every removal is logged in `<data-dir>/disk-clear.log` with the time, path, size and who asked.

Worktrees are listed in the report but cleared by [`kanban worktree prune`](/reference/cli#worktree-prune-board-id-dry-run-idle-days-n-json), which keeps unlanded work.

## Limits

- The protections apply to `kanban disk clear`. The director's sandbox does not stop a plain `rm` in the folders it can write: the caches in your home (`~/.cache`, `~/go`, `~/.npm`, `~/.bun`, Cargo's), agent config folders, and `.board/`. Everything else is read-only to it.
- The director is told apart from you only by what its requests say about themselves, so this stops mistakes, not an agent that sets out to pose as you. It can't approve a new place either way.
- Only local files are deleted directly. Tool commands such as `go clean -cache` are not run.
