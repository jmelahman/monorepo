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
  { "name": "packaged builds", "path": "~/.cache/opencycle/out/package_*", "keep_newest": 3, "rebuild_cost": 5, "tool_made": true }
]
```

| Field | Meaning |
|-------|---------|
| `name` | What made these; shown in the report. Required. |
| `path` | A glob; each match is one item. Relative to the project folder, or starting `~/`. No `..` and no `**`. It must be at least three folders deep. Required. |
| `keep_newest` | Never clear the newest N matches. |
| `rebuild_cost` | `--until` clears the lowest first, biggest first among equals. High costs (`8` and above) are left alone by `--until` and only cleared when named directly. |
| `busy` | Program names that use the place without holding its files open. While one of your processes has such a name, the items are kept. |
| `tool_made` | A tool writes what is inside each match, so `.keep` and backup names deeper than its first level don't protect it. See below. |

A declaration does nothing until you approve it, from your own shell:

```sh
kanban disk allow                 # every board's declared places
kanban disk allow ~/code/project  # one project's
```

The director declares places in `board.json`; only you approve them. With no folder, `allow` asks the running server which boards there are and reads each one's `board.json`. With a folder it needs no server. When nothing is declared, it says so, names the files it read and fails. `disk report` says on its first lines when no board declares anything, or when declared places await your approval.

### Tool-made contents

A `.keep` file or a name containing `backup` (or ending `.bak`) anywhere inside an item keeps it. Package caches and played game builds have such files that nobody made to protect anything: a Go module's `backup.go`, a package's `lib/.keep`, a game's `Saved/Logs/…-backup-<date>.log`. Set `tool_made` on a place like that. The item itself, its first level and every folder above it still count, and git data, `.board/`, other filesystems and unreadable files keep it at any depth.

### Approve

`allow` shows what it approved, project by project; read it, as anyone who can edit a `board.json` chose those paths. It replaces each project's earlier approvals, which are kept in `clearable.json` beside your user config (`~/.config/kanban/`). Session sandboxes can't write there, and there is no API for it. An entry that changes in `board.json` is not cleared until you run `allow` again.

### Processes that can't be inspected

Some programs don't let other processes, the server included, see which files they use, such as key agents and some desktop or sandbox helpers. Nothing is cleared while one you haven't excused runs, and `disk report` names them all on its first line. `allow` lists those running now and records their names in `clearable.json`, so clearing goes on while they run, without knowing what they use. `(sd-pam)`, `ssh-agent`, `gpg-agent` and `fusermount` are always excused. These never are, even if you edit the file:

- a program a place lists in `busy`;
- an Unreal program;
- anything belonging to the kanban server, a job or a session.

Names add up over runs; `kanban disk allow --forget-processes` drops them first. A program that starts later needs another `allow`.

### Suggested places

For agentic-kanban:

```json
{ "name": "Go build cache", "path": "~/.cache/go-build", "rebuild_cost": 1, "busy": ["go", "compile", "link", "gopls"] },
{ "name": "Go module cache", "path": "~/go/pkg/mod", "rebuild_cost": 3, "busy": ["go", "compile", "link", "gopls"], "tool_made": true },
{ "name": "Bun install cache", "path": "~/.bun/install/cache", "rebuild_cost": 3, "busy": ["bun"], "tool_made": true }
```

For Rust builds in worker sessions, whose output is under `~/.cache/kanban/cargo-target/<hash>`:

```json
{ "name": "Rust debug builds", "path": "~/.cache/kanban/cargo-target/*/debug", "rebuild_cost": 4, "busy": ["cargo", "rustc"], "tool_made": true },
{ "name": "Rust release builds", "path": "~/.cache/kanban/cargo-target/*/release", "rebuild_cost": 5, "busy": ["cargo", "rustc"], "tool_made": true }
```

Don't declare the whole `<hash>` folder. Tests may leave git repositories in its `tmp` (Cargo's `CARGO_TARGET_TMPDIR`), and a folder holding one is always kept. These two paths leave `tmp` out.

For veloverse:

```json
{ "name": "packaged builds", "path": "~/.cache/opencycle/out/package_*", "keep_newest": 3, "rebuild_cost": 5, "tool_made": true },
{ "name": "Unreal derived data", "path": "~/.cache/veloverse/unreal/ddc", "rebuild_cost": 8, "busy": ["UnrealEditor", "UnrealEditor-Cm", "ShaderCompileWo"] }
```

The veloverse builds are the unpacked `package_*` folders (any folder of that form matches, such as `package_snap`). The `veloverse-linux-*.tar.gz` files beside them are meant to be kept, so don't declare them. When that folder moves to `~/.cache/veloverse/out` and `~/.cache/opencycle` becomes a link, change the path and run `kanban disk allow` again: the folder now resolves somewhere else, so the old approval no longer applies.

Linux shortens process names to 15 characters, so `busy` names must be written that way. Check that a path holds only what can be rebuilt before you approve it.

## What is never cleared

Paths are resolved (`..` and symlinks) before anything is checked, and everything is checked again after the item is set aside, just before it is deleted. The server keeps an item when:

- it is not a match of an approved entry, or the entry's folder now resolves somewhere else;
- it is a symlink;
- it is, or is inside or above, the server's data, `~/.local/bin`, your settings, keys or agent history;
- it is, or holds, your home folder, a board's repository or project folder, or a worktree folder;
- a `.keep` file is in it or in any folder above it (but see [tool-made contents](#tool-made-contents) and [home-manager's `.keep`](#home-manager-s-keep)), or it cannot be checked;
- it is or holds a git repository, worktree or `.board/`, or git tracks or would commit anything in it;
- something in it is named like a backup (`backup` anywhere in the name, or `.bak`);
- a running worker or job uses it, a process of yours has it open, works in it or names it on its command line (the command line of `kanban disk clear` itself, or of the shell running it, doesn't count), or something is mounted in it;
- anything it needs to check can't be read, including one of your processes (but see [excused processes](#processes-that-can-t-be-inspected)).

### home-manager's `.keep`

home-manager makes folders such as `~/.cache` exist by linking a `.keep` into them. Nobody put it there to protect anything, so it is ignored when all of this holds:

- it is in a folder above the item, not in the item or anywhere inside it;
- it is a symlink whose own target is `/nix/store/<hash>-home-manager-files/…`;
- following it all the way ends inside `/nix/store`.

Every other `.keep` still protects, including a link you made to somewhere else.

A symlink inside an item is removed as a link; its target is not touched. Every removal is logged in `<data-dir>/disk-clear.log` with the time, path, size and who asked.

Worktrees are listed in the report but cleared by [`kanban worktree prune`](/reference/cli#worktree-prune-board-id-dry-run-idle-days-n-json), which keeps unlanded work: for a finished ticket it can remove the folder and keep the branch.

## Limits

- The protections apply to `kanban disk clear`. The director's sandbox does not stop a plain `rm` in the folders it can write: the caches in your home (`~/.cache`, `~/go`, `~/.npm`, `~/.bun`, Cargo's), agent config folders, and `.board/`. Everything else is read-only to it.
- The director is told apart from you only by what its requests say about themselves, so this stops mistakes, not an agent that sets out to pose as you. It can't approve a new place either way.
- Only local files are deleted directly. Tool commands such as `go clean -cache` are not run.
