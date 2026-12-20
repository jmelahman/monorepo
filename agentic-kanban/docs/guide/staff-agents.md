# Staff agents

A board can run long-lived specialist **staff** agents beside its [director](/guide/director), each with its own terminal conversation and a markdown brief. Staff are for roles the director delegates to repeatedly, such as a **scout** that pre-scopes queued tickets into precise worker briefs.

Staff are configured in `.board/board.json` and started, stopped and restored with the director. Their conversations are remembered across server restarts in the board's director state file, separately for each staff name. Like the director, staff get the board's `director.autocompact_tokens` context cap for their harness.

Reordering the list keeps each running terminal and its messages with the same name. Removing a name makes it unavailable immediately. Start the director again to stop removed agents and launch replacements. Stopping the director, or pausing everything, ends all its staff processes, including any removed from the file.

## Configuration

Add a `staff` list under `director` in `.board/board.json`:

```json
{
  "director": {
    "staff": [
      {
        "name": "scout",
        "harness": "opencode",
        "brief_file": ".board/scout.md"
      }
    ]
  }
}
```

| Key | Description |
| --- | --- |
| `name` | Unique name for the staff agent, used by the API and CLI: lowercase letters, digits and dashes, starting with a letter or digit (`^[a-z0-9][a-z0-9-]*$`), such as `scout`. |
| `harness` | The agent CLI it runs: `"claude"`, `"agy"` or `"opencode"`. |
| `brief_file` | Path to its markdown brief, relative to the board root and inside it. The file must exist when `board.json` is read. |

Each staff agent runs in a standalone sandbox at the board's checkout like the director: it can read the project, write `.board/`, run `kanban`, and gets the board's `KANBAN_BOARD_ID`, `KANBAN_API_URL` and `KANBAN_ACTOR` (its staff name). It does not count against the board's worker `max_sessions`.

## Messaging

Type a message into a running staff agent from the CLI:

```sh
kanban staff send scout --board 3 --prompt "scope fix-guardrail"
kanban staff send scout --board 3 --prompt-stdin --json <<'EOF'
scope fix-guardrail
EOF
```

`--board` defaults to `$KANBAN_BOARD_ID`. The message is sent as one bracketed paste plus Enter, so newlines from `--prompt-stdin` don't submit early; if the agent is still starting, the server waits for it to be ready. `--json` prints `{ "board_id", "name", "sent": true }`.

Over HTTP the same operation is `POST /api/boards/{id}/staff/{name}/send` with `{ "text": "..." }`; see the [API reference](/reference/api#post-api-boards-id-staff-name-send).

The director's notice queue can also deliver a `WorkerNotice` to a staff agent by setting its `Staff` field to the staff name instead of the director's terminal.

## Scout example

The repository's `.board/scout.md` is a worked example: send it `scope <slug>` and it researches that ticket against the repo and replies with a compact brief (exact files, line references, approach and verification steps) that the director can paste into the ticket with `kanban files note`.

```markdown
# Scout

You are the board's scout: a long-running researcher. Workers are expensive;
your job is to make their briefs precise before they start.

When you receive a message `scope <slug>`:

1. Read the ticket with `kanban files show <slug> --json`. Read its body, notes,
   labels and current session.
2. Inspect the repo at the board's checkout: find the exact files, functions and
   line references the work touches. Check the tests and commands already used for
   this area, and any conventions the ticket must follow. Read only — don't edit code.
3. Reply with a compact brief the director can paste into the ticket (for example
   with `kanban files note <slug> "<brief>"`), containing:
   - Goal: one or two sentences restating the outcome.
   - Files: exact paths and line references, with what changes in each.
   - Approach: the smallest coherent implementation, pitfalls and related tickets.
   - Verification: exact commands/steps that prove it works, including expected
     failures before and passes after.
   - Open questions: only decisions that need the user, or "none".
4. If the ticket is too large for one worker, say how to split it into independent
   tickets with their own file sets.
5. Keep waiting for the next message. Don't start worker sessions, submit jobs, or
   edit files other than through `kanban files note` when the director asks you.

If a message is unclear, ask a short clarifying question instead of guessing.
```

Add that brief as `.board/scout.md` and the `staff` entry above to `.board/board.json`, then start or restart the board's director (`kanban director start --board 3`). The scout starts alongside it and resumes its conversation after a server restart.

## Researcher reports

The repository's `.board/researcher.md` is a worked **researcher** staff agent:
send it `research <topic>` and it inspects the project checkout for context,
researches the open web (citing source URLs), compares the realistic options,
and writes a self-contained report to `.board/research/<topic-slug>.md` with
the sections Question, Context, Options compared, Recommendation and Sources.
`.board/research/` is its only write area.

Configure it on a repo board with:

```json
{
  "director": {
    "staff": [
      { "name": "researcher", "harness": "opencode", "brief_file": ".board/researcher.md" }
    ]
  }
}
```

The reports are read by the native client's **RESEARCH** tab through
`GET /api/boards/{id}/research` and `GET /api/boards/{id}/research/{slug}`
(see the [API reference](/reference/api#get-api-boards-id-research)).
The RESEARCH tab can also send a question to the selected project's staff agent
(`POST /api/boards/{id}/staff/{name}/send`), showing whether that agent is
available, keeping the question until delivery is acknowledged (with **Retry**
after a failure), and refreshing the report list afterwards.
The first line of each report is its title; the file name (without `.md`) is
the slug and must match `^[a-z0-9][a-z0-9-]*$`.

## SRE error alerts

A worked **SRE** staff agent watches the server's **Errors** board (columns
`New`, `Investigating`, `Resolved`). Its brief is `.board/sre.md` (the repo's
example): on each alert it reads the error ticket, reproduces the problem
statically without touching the live server, closes noise with a reason, files
a scoped bug ticket on the owning project board linking back to the error
ticket, moves the error ticket to `Investigating`, and escalates security,
data-loss or live-server issues to the director with a waiting note.

Configure the staff entry on an ordinary repo board's `board.json`:

```json
{
  "director": {
    "staff": [
      { "name": "sre", "harness": "opencode", "brief_file": ".board/sre.md" }
    ]
  }
}
```

Then opt the error reporter into alerting it from `[errors]` config:

```toml
[errors]
enabled = true
board_name = "Errors"
notify_staff = "sre"
notify_board = "agentic-kanban"   # board whose board.json defines staff "sre"
```

- `notify_staff` names the staff agent to alert. Empty (the default) disables
  alerts.
- `notify_board` names the board that runs that staff agent, as a board id,
  slug or name. Leave it empty to target the errors board itself; because the
  errors board is database-only (no `.board/` files), the SRE entry normally
  lives on an ordinary repo board such as `agentic-kanban`.
- Alerts are delivered asynchronously through the staff agent's running
  session (`SendStaff`), so a slow or absent agent terminal never blocks or
  fails error filing. If the agent isn't running the alert is logged and the
  error ticket still records the error.
- A new error ticket is delivered as a one-line alert naming the ticket id,
  slug, title and the errors board id. Alerts are rate-limited per agent: at
  most one message per **5 minutes**, and updates arriving inside that window
  are coalesced into the next message with per-ticket occurrence counts (a
  storm of distinct new tickets becomes one counted summary, not N prompts).
- Repeats for a ticket already in `Investigating` are dropped, and a
  recurrence no longer moves an `Investigating` ticket back to `New`; that
  triage state persists across server restarts.
