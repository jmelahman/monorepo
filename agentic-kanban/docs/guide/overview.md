# Studio

The **Studio** tab is the main web view. It shows every project board at once above the director dock, with a **BOARD | TICKET** switch in the top bar (also **Ctrl+Shift+B**) and a **Filters** button that opens the project, label and reporter filters in one popover. The project filter is shared by all views; the button reads **Filters · N** when N filters are set.

- **Board** merges columns by name across the visible project boards, in the native order: Untriaged, Backlog, Ready, Doing/In Progress, Review, other, Done. Cards show the project, labels as chips, the ticket's reporter (`user`, `director`, a staff agent's name or `worker`), a waiting-on-you tag, and the worker's session state. Cards and the ticket header also show a compact progress chip in Doing and Review answering what the ticket is waiting on in one phrase derived from server state: `worker running N`, `worker idle`, `limited until HH:MM`, `auto-review round N running`, `worker fixing review findings`, `waiting for input`, `waiting for permission`, `landing blocked: <reason>`, `waiting for director review`, or `no session — stale` when no live worker session exists. Hover it for time in Doing and the latest auto-review round, worker state, the harness and model, the worker's absolute start time and last activity, and the local rate-limit reset time while capped. Elapsed times tick locally without extra API requests. Clicking a card opens that ticket. On the Board view the **Filters** popover adds label and reporter filters (All labels / All reporters, User, Agents); the native client has the same popover in its top bar.
- **Ticket** shows the project sidebar and the open ticket pane. The pane has **Agent**, **Terminal**, **Diff**, **Tasks** and **Info** tabs. Opening a ticket creates nothing: **Agent** waits for **Start Session** when no worker is running, and **Info** works from the ticket's file before any session exists. **Tasks** is a read-only list of the ticket's jobs, its session's task runs and, when the session has a pull request, its failing checks and a `PR checks` summary. **Info** shows the reporter and the ticket's labels; add a label from the suggested taxonomy or type one, and remove one with its × button.

The Studio talks to one director, picked as on native: the repo-root board's, else the first board that runs one. There's no board selector. The browser tab title stays **Agentic Kanban**; the waiting count shows in the dock.

The top bar's queue chip opens the stalled worker's ticket (or the first waiting question), and the sliders icon opens **Settings**, with the same tabs as the native client (minus its **Server** tab): **director** (per-board director settings), **terminal** (font and colours), **appearance** (theme and accent) and **shortcuts**.

## Boards, tickets, and archives

Press **B** for **New board** (name, repository path and optional project directory), as on native. Editing, env vars and deleting a board are CLI-only: `kanban board update`, `kanban env` and `kanban board delete`. See [Creating and archiving tickets](/guide/studio-tickets) for Studio shortcuts and the phone’s **New ticket** action.

## On a phone

Phones (`< 640px` wide) open on **PhoneStudio**: the director's latest message, any waiting question with options and stills, and the composer. **Tickets** opens the ticket list; tapping a ticket opens the same full-screen ticket pane as desktop. **Settings** carries the same app settings. A notification link opens its ticket directly.
