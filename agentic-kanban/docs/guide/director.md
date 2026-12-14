# Director

A board's director is a Claude Code agent that runs the board for you. You give it the direction, and it does the rest:

- turns the direction into tickets, splits them to a size a worker can finish, and keeps each column in order;
- gives ready tickets to worker agents, each in its own session and worktree;
- queues builds and other long work as [jobs](/reference/cli#job);
- reviews what comes back and moves the tickets on;
- asks you only what's yours to decide, in the board's **Needs you** inbox, and carries on with other work until you answer.

The director only reads the project: it runs at the board's checkout, and the only thing it can write is `.board/`, through `kanban files`. Every change it makes is committed to git under its own name, `director`.

## The brief

Write the project's direction in `.board/director.md`: what the project is for, what good looks like, and what you want to decide yourself. Keep it short. The director reads it each time it starts.

How the director works comes from kanban's bundled `director` skill, so the brief only needs what's special about your project.

## Start and stop

```sh
kanban director start --board 3     # start it, or resume its conversation
kanban director status
kanban director send "Make the coast moodier this week."
kanban director log -n 5            # its last messages
kanban director pause               # stop it until you resume, even across restarts
kanban director resume
kanban director stop                # stop it and turn it off
```

Inside a session or the director itself, `--board` defaults to `$KANBAN_BOARD_ID`. The director needs Claude Code as the board's agent.

To talk to it directly, open its terminal: it's the board's director pane in the web UI, served at `/ws/boards/{id}/director`.

## Budgets

The director's limits live in `board.json`:

```json
{
  "director": {
    "max_sessions": 2,
    "max_jobs_per_hour": 6,
    "allowed_tools": ["Bash(scripts/gemini_review.sh:*)"]
  }
}
```

- `max_sessions` (default 2) caps how many worker agents run at once on the board. Starting one more fails with 429.
- `max_jobs_per_hour` (default 6) caps the jobs the director queues itself.
- `allowed_tools` adds tools the director may use without asking, on top of `kanban`, read-only `git`, and reading files.

## How it waits

The director doesn't poll. It runs [`kanban wait`](/reference/cli#wait) in the background, which returns when something happens on the board: a ticket moves, someone adds a note or answers a question, a job ends, or a worker goes idle, waits for permission or fails. Its own edits don't wake it.
