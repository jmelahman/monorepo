# Board files

A board whose repo is set keeps its tickets in the repo as well as in the server's database, as plain JSON under `.board/`. You, the server, the [director](/guide/director) and its workers can all read and edit them with ordinary tools, and git records every change.

```text
<project root>/.board/
├── board.json            the board: name, columns, lanes, director budgets, staff
├── director.md           the director's brief (optional, see Director)
├── scout.md              a staff agent's brief (optional, see Staff agents)
├── sre.md                the SRE staff agent's brief (optional, see Staff agents)
├── researcher.md         the researcher staff agent's brief (optional, see Staff agents)
├── tickets/<slug>.json   one file per ticket, named by its slug
├── research/<slug>.md    research reports (optional, see Staff agents)
└── labs/<name>.json      lab definitions (optional)
```

The project root is the repo, or the board's [project directory](/guide/monorepos) in a monorepo. `kanban files init` creates `.board/`, and the server writes it for a repo board that has none when it starts.

The database is the durable copy and `.board/` is a mirror: safe for directors and agents to read and edit, but never the only place a ticket lives. If `board.json`, `tickets/` or the whole `.board/` directory goes missing, such as after a `git clean` of the gitignored folder, the server re-exports the missing pieces from the database instead of treating them as deletions; no ticket, column or lane is removed. `kanban files list` and `kanban files show` recover or read from the database through the server when the local mirror is missing, and `kanban files init` refuses to replace an existing database board with an empty one.

## Editing the files

[`kanban files`](/reference/cli#files) edits them without a server: it takes a lock on `.board/.lock` so the server and the CLI never interleave half-written changes, validates each edit and records it in the ticket's history. You can also edit the files by hand. Each file is written whole, so an editor's save is fine.

A ticket file that doesn't parse or validate doesn't break the board. `kanban files list` reports it as `BROKEN`, with the reason, and leaves the other tickets alone.

The server keeps the files and its database in step both ways: a change in the web UI is written to the files, and a change to the files shows up on the board. When both sides changed the same ticket since the last sync, the files win. About 30 seconds after the files stop changing, the server commits `.board/` to git. Set `KANBAN_BOARD_COMMIT=0` before `kanban serve` to leave committing to you.

Boards with no repo, such as the error reports board, have no files.

## Untriaged, reporter and labels

A board can put a column named `Untriaged` before `Backlog` in `board.json`:

```json
"columns": ["Untriaged", "Backlog", "Doing", "Review", "Done"]
```

Tickets an agent files with `kanban files new` and no `--column` land in `Untriaged`; the user's own tickets keep the default non-Untriaged column (Backlog when `Untriaged` is first). Agent actors are `director`, `staff`, `worker`, `auto-review` and the board's configured `director.staff` names (plus `kanban` for server writes). Agents may not start a worker on an `Untriaged` ticket; the user does the triage first, and only the user may move an `Untriaged` ticket out, although a director may move it after the user has answered the ticket's question. The user may start a worker on an `Untriaged` ticket, which leaves it in `Untriaged` until moved. The column sorts before Backlog in both the web and native Board views.

Every ticket exposes `reporter`, the actor of its creation history entry (`user`, `director`, a staff name, `worker` or `auto-review`), and its `labels` array. Labels are free-form tags normalized to remove blanks and duplicates; the suggested taxonomy is **feature**, **bug**, **productivity** (agent/tooling efficiency and velocity), **performance** (app performance), and **chore**. Cards and the Info tab show labels as chips and show the reporter; the Info tab is where the user adds or removes them.

## `board.json`

```json
{
  "version": 1,
  "name": "Coast",
  "columns": ["Backlog", "Doing", "Review", "Done"],
  "column_sort": { "Done": "newest-first" },
  "lanes": ["Environment", "Life"],
  "director": {
    "max_sessions": 2,
    "max_jobs_per_hour": 6,
    "allowed_tools": ["Bash(scripts/gemini_review.sh:*)"],
    "staff": [
      { "name": "scout", "harness": "opencode", "brief_file": ".board/scout.md" }
    ]
  }
}
```

| Key | Description |
| --- | --- |
| `version` | File format. Always `1`. |
| `name` | Board name. Required. |
| `columns` | The workflow stages, left to right. At least one, with unique names. A ticket's `column` must name one of them. A new ticket goes to `Untriaged` when the board has that column and an agent creates it; user tickets and boards without `Untriaged` use the first non-Untriaged column (or the first column). The director's queue is the top of `Backlog` that isn't waiting on a question, or the `Ready` column on a board that still has one; see [The queue](/guide/director#the-queue). |
| `auto_columns` | Optional. `false` stops the server moving tickets between columns as their workers start and finish. Default on. See [Automatic column moves](#automatic-column-moves). |
| `column_sort` | Optional per-column presentation order, keyed by column name. The only mode is `"newest-first"`, such as `{"Done": "newest-first"}`, which makes the API list that column by each ticket's last move into it, newest first; tickets with no move event (for example, created directly there) follow in rank order. `Done` is newest-first by default, even when `column_sort` is absent or omits `Done`; an explicit entry wins. Other columns stay in rank order, and the API response's `position` values in that column follow the sorted order for clients; stored positions and ticket files' `rank` values are unchanged, so `kanban files move` still positions tickets by `rank`. |
| `lanes` | Optional themes that group tickets on the roadmap. A ticket's `lane` is empty or one of them. |
| `resource_min_memory_gb` | Optional minimum `MemAvailable` (from `/proc/meminfo`, in GiB) required before a job on a resource starts, keyed by resource name (e.g. `{"unreal": 12}`). Unset or `0` disables the check. A job held back stays at the head of its resource queue with `wait_reason` set (e.g. `"waiting for memory: 9 of 12 GB free"`), starts once there is room, and sends the board's director one notice after 10 minutes. The user or the director can set it with `kanban board update <id> --job-min-memory RESOURCE=GB` (`0` removes an entry); a change applies without a restart. |
| `director.autostart` | Let the server resume the director when it launches, if it was on before a restart or redeploy. A director that wasn't running is never started. Default `true`; `false` leaves the director to a manual `kanban director start`. See [Autostart on server launch](/guide/director#autostart-on-server-launch). |
| `director.max_sessions` | How many worker agents can run on the board at once. Default `2`. `kanban session run` past it fails with 429. Starting a session another way isn't counted against it. Only the user may change it; a worker or director request is refused and the user runs the command in their own terminal. A changed limit queues a one-line notice for the board's director. |
| `director.harness_limits` | Optional per-harness worker caps, keyed by harness ID (e.g. `{"claude": 0, "agy": 2, "opencode": 4}`). Values must be `>= 0`; `0` allows none; unlisted harnesses are bounded only by `max_sessions`. Only the user may change them; a changed limit queues a one-line notice for the board's director. |
| `director.max_jobs_per_hour` | How many board jobs can start in any hour: jobs submitted without a session (the director's own) and lab runs. Default `6`. Past it the job is refused with 429. |
| `director.lean_context` | Trim the Claude director's fixed context: no MCP servers or claude.ai connectors, no bundled skills, no plugins enabled in the user/project Claude settings, and only the `Bash`, `Read`, `Grep`, `Glob` and `REPL` built-in tools. User/project settings stay loaded, so the model, env and permissions still apply. Default `true`; set `false` to restore Claude Code's normal configuration. Ignored by Antigravity and OpenCode. See [Budgets](/guide/director#budgets). |
| `director.allowed_tools` | Claude Code permission rules the director may use without asking, on top of `kanban`, read-only `git` and reading files. |
| `director.auto_review` | Optional first-pass peer review before notifying the director: `{ "enabled", "for": ["opencode", "agy"], "reviewer": "opencode", "model": "provider/model#variant", "fallback_reviewer": "opencode", "fallback_model": "provider/model", "max_rounds": 2, "timeout": "10m" }`. `enabled` defaults to `false`, `reviewer` to `"opencode"`, `max_rounds` to `2`, and `timeout` to `"10m"`; `reviewer` and `fallback_reviewer` accept `"opencode"` or `"claude"`. When the primary reviewer shares the worker's model or family, kanban switches to the configured fallback (or between `opencode-go/gpt-6-luna#xhigh` and `opencode-go/deepseek-v4.1-flash` for `opencode` without an explicit fallback), or warns if it still matches. Reviewers run read-only without a shell, and `timeout` is a Go duration string such as `"10m"` or `"2m30s"`; zero takes the default, and negative values or values over `60m` are rejected. See [Budgets](/guide/director#budgets). |
| `director.meta_review` | Optional decision-model review of flagged worker friction traces: `{ "enabled", "harness": "opencode", "model": "provider/model", "max_per_day": 5 }`. Off by default (`enabled: false`). `harness` is `"opencode"` or `"claude"`, `model` is unset unless given, and `max_per_day` must be `>= 0` (zero takes the default `5`). See [Agent friction](/design/agent-friction). |
| `director.autocompact_tokens` | Director context cap in tokens. Default `200000`, minimum `100000`. Claude Code gets native `--autocompact`; when a resumed Antigravity or OpenCode conversation's estimated size reaches the cap, the director starts a fresh conversation seeded with a short handover from the recent transcript and saves its new id. Checked on start/resume. See [Budgets](/guide/director#budgets). |
| `director.staff` | Optional long-running staff agents beside the director: `[{ "name": "scout", "harness": "opencode", "brief_file": ".board/scout.md" }]`. Names are unique lowercase letters, digits and dashes; `harness` is `claude`, `agy` or `opencode`; `brief_file` is an existing file relative to the board root. They start, stop and resume with the director and are messaged with `kanban staff send`. See [Staff agents](/guide/staff-agents). |

A missing or zero budget takes its default. `kanban director status` prints the budgets in force.

### Removing a column

Take a column out of `columns` and the server deletes it from the board too. Its tickets, archived ones included, move to the bottom of the first non-Untriaged column (or the first column when Untriaged is absent), and each ticket's history records the move by `kanban`. Renaming a column in `board.json` counts as removing the old name and adding the new one, so its tickets also land in the first non-Untriaged column unless you change their `column` in the same edit.

### Automatic column moves

Unless `auto_columns` is `false`, the server moves a ticket as its worker runs. It finds the columns by name, ignoring case:

- **Doing** is `Doing`, or else `In Progress`.
- **Review** is `Review`, or else `In Review`.
- **Done** is `Done`, or else the last column.

It moves a ticket in these cases:

| When | From | To |
| --- | --- | --- |
| A session starts (`POST /api/sessions/{id}/start`), or its worker starts a turn | A column left of Doing | Doing |
| `kanban session run` sends the ticket to a worker | Any column left of Done | Doing |
| The worker finishes a turn or is stopped, and its branch has commits ahead of the base branch | Doing | Review |

A ticket already past the target stays put, so a session starting on a Review ticket leaves it in Review. Tickets in `Untriaged` are never moved automatically. Done and archived tickets never move. A board without the target column is left alone. Each move lands at the bottom of the column, is written to the ticket's file, and is recorded in its history by `kanban`. Opening a ticket or creating its session doesn't move it.

## Ticket files

`.board/tickets/<slug>.json`. The slug is the file name, made from the title when the ticket is created, and isn't stored in the file.

| Key | Description |
| --- | --- |
| `title` | Required. |
| `column` | One of the board's columns. |
| `rank` | Order within the column, lowest first. `files move --before` picks a rank between two tickets. |
| `lane`, `labels` | Optional grouping. Labels are free-form tags; the suggested taxonomy is `feature`, `bug`, `productivity`, `performance`, `chore`. |
| `parent` | Slug of the ticket this one was split from. |
| `reporter` | The actor of the creation history entry, filled automatically (`user`, `director`, a staff agent name, `worker` or `auto-review`). |
| `body` | Markdown: what and why. |
| `needs_user` | An open question for you: `{ "question", "options", "asked", "answer" }`. Until `answer` is set the ticket is in the **Needs you** inbox. The first option shows as the recommended answer. |
| `notes` | `[{ "at", "author", "text", "on", "x", "y" }]`. `on` names an attachment's `path`, and `x`, `y` (each from 0 to 1, from the top left) pin the note to a point on that picture. |
| `attachments` | Files kept outside git, such as build stills or logs: `[{ "path", "kind", "caption", "group", "added", "source" }]`. `path` is absolute. Images are copied into the server's data dir when attached, so they outlive the worktree they were rendered in; `source` is the original path. |
| `history` | `[{ "at", "actor", "kind", "from", "to" }]`, where `kind` is `created`, `moved`, `archived`, `asked`, `answered`, `detached` (`from` is the removed attachment path) or `repointed` (an attachment moved from `from` to its kept copy `to`). |
| `created`, `updated` | Timestamps. |
| `archived` | `true` once archived. The file stays. |

## Stills

A ticket's **info** tab, in the **Studio** view or anywhere else you open the ticket, shows its image attachments (`.png`, `.jpg`, `.jpeg`, `.webp` or `.gif`) above its details. The tab needs the ticket to have a session. The server only serves those extensions, and only regular files, so other attachments are listed in the file but not shown.

```sh
kanban files attach coast-descent out/stills/coast.png --kind still \
  --caption "coast descent" --group v12
```

- Stills are grouped by `group`, one group per version. The newest group's first still shows. If there's an earlier group, two buttons named after the groups flip between the two versions, for a before/after. Without groups, they flip between the last two stills.
- The caption, or the file name without one, is written along the bottom of the still.
- Clicking the still does nothing, on web as on native. A note can still be tied to a point on a still from the CLI, `kanban files note coast-descent "Too dark here" --on /abs/path/coast.png --at 0.4,0.7`, where `--on` must match the attachment's `path` exactly, as `kanban files show --json` prints it. The note shows in the ticket's notes, not on the still.

The **Progress** view lines up every captioned image attachment on the board, including archived tickets', by caption: each caption is a shot, and its stills, oldest first, form a timeline you can step through. Web and native open Progress on an overview of every shot’s first and latest still, each card sized to its image’s aspect ratio (one preview if there’s only one version); click a shot, or pick it in the camera sidebar on the left, to step through its timeline. **← All cameras**, Escape or Backspace goes back to the overview; the sidebar keeps its scroll, and reopening that shot shows the still you were on. On the **All cameras** overview, use **Preview scale**, Ctrl+scroll, or **+** and **−** to set the preview grid in five steps down to one column: 5, 4, 3, 2 or 1 column. Each card is (row width − gaps) / columns wide, so the cards fill the row, with a 120px minimum card width (a very narrow window may show fewer columns than the step asks for). In a camera's detail view the image is fitted to its aspect ratio within the free width and height, with the ticket panel below it and no scale slider or scrolling. The camera sidebar and filmstrip thumbnails stay the same size. On native, Ctrl+0 resets the size. The size is remembered: in the browser's local storage on web, and in `native.toml` on native. Give the same shot the same caption every time you attach it.

A shot's timeline, on web and native, can also compare two stills. **Single** shows one still. **Stacked** shows A above B, one image per row. **Wipe** lays B over A with a split you drag. **Difference** shows the per-pixel difference between them: either the raw delta, which **Amplify** brightens, or **Tint over B**, which marks the changed pixels in pink over a dimmed B. A defaults to the first still and B to the latest. Pick either one from its dropdown, or swap them with ⇄. In the filmstrip, click a frame to make it B and Shift+click to make it A. Left and Right step B, and with Shift they step A. Outside compare mode they step the timeline, and clicking either side of the still does the same. In the overlay modes B is scaled to A's size. The difference is worked out off the UI thread once per pair, at most about one megapixel, and kept, so moving the sliders doesn't recompute it.

To remove screenshots, turn on **Select** in the Progress header, pick the images you want to remove, then choose **Delete N** and confirm. While selecting, a click anywhere on a still preview toggles it — the overview cards, the large preview, the stacked compare sides, the filmstrip frames — and selected previews get an outline. On the wipe and difference stages, which lay two stills over one image, the left half toggles A and the right half B. Each preview's checkbox remains the keyboard path and the visible marker, and clicking it toggles once, not once for the checkbox and once for the card. In select mode a click never does the preview's normal action (opening a camera, picking A or B, dragging the wipe). The header then shows only **Cancel** and **Delete N**; **Cancel** or Escape leaves selection mode, bringing **Select** back, without deleting. You can select from the overview, the large preview, or the filmstrip; selecting the same screenshot in more than one place counts it once. Confirming removes the attachments from their tickets (recorded in ticket history) and deletes the server’s stored copies, never the originals in your repo or worktree.

## Labs

A lab is a command with knobs that you run from the web UI to try a variation, such as a lighting change, and compare the result with the board's stills. Each lab is `.board/labs/<name>.json`, where `<name>` uses lowercase letters, digits, `-` and `_`:

```json
{
  "title": "Sun lighting",
  "params": [
    { "name": "colour_warmth", "label": "Colour warmth", "type": "number",
      "min": -1, "max": 1, "step": 0.1, "default": 0 },
    { "name": "time", "type": "enum", "options": ["dawn", "noon", "dusk"] },
    { "name": "fog", "type": "bool", "default": false }
  ],
  "command": "scripts/look.sh --warmth {colour_warmth} --time {time} --fog={fog}",
  "resource": "gpu",
  "shots": ["out/*.png"]
}
```

| Key | Description |
| --- | --- |
| `title` | Shown in the UI. Defaults to the name. |
| `params` | The knobs. Each has a `name`, an optional `label` (default: the name in words), a `type` and a `default`. `number` takes `min`, `max` and `step` and shows as a slider. `enum` needs `options` and shows as a menu. `bool` shows as a checkbox. |
| `command` | Shell command to run. `{name}` is replaced by that param's value. Required. |
| `resource` | The job's [resource](/reference/cli#job), so runs that share it go one at a time. |
| `shots` | Globs of the images the command makes, relative to where it runs. |

Running a lab queues a [job](/reference/cli#job) named `lab:<name>`. The server checks each value against its param, rejecting an unknown name, a number outside `min`/`max` or an option that isn't listed, and shell-quotes `enum` values, so a value can't inject commands. A command that uses a `{name}` with no param is refused. A run started with a session id (`POST /api/boards/{id}/labs/{name}/run` with `session_id`) goes in that ticket's session sandbox while the session runs. Otherwise, and from the **Labs** view, it runs at the board's checkout in the director's sandbox, or in a sandbox like it when the director isn't running. Lab runs count toward `director.max_jobs_per_hour`.

A lab file that fails to parse or validate is left out of the list.

In the web UI:

- The **Labs** view lists the board's labs. Pick one, set its knobs and press **Render**. The newest run's first image shows next to a baseline: the latest progress still whose caption matches the image's file name, else one whose ticket or caption contains the lab's name, else the newest still.
