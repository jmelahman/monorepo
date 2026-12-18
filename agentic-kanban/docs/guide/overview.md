# Studio

The **Studio** tab is the main web view. It shows every project board at once above the director dock, with a **BOARD | TICKET** switch in the top bar (also **Ctrl+Shift+B**) and a project filter shared by all views.

- **Board** merges columns by name across the visible project boards, in the native order: Untriaged, Backlog, Ready, Doing/In Progress, Review, other, Done. Cards show the project, labels as chips, the ticket's reporter (`user`, `director`, a staff agent's name or `worker`), a waiting-on-you tag, and the worker's session state. Clicking a card opens that ticket. The Board view has label and reporter filters (All labels / All reporters, User, Agents) beside the title; the native client has the same filters in its top bar.
- **Ticket** shows the project sidebar and the open ticket pane. The pane has **Agent**, **Terminal**, **Diff**, **Tasks** and **Info** tabs. Opening a ticket creates nothing: **Agent** waits for **Start Session** when no worker is running, and **Info** works from the ticket's file before any session exists. **Info** shows the reporter and the ticket's labels; add a label from the suggested taxonomy or type one, and remove one with its × button.
- **Ticket** shows the project sidebar and the open ticket pane. The pane has **Agent**, **Terminal**, **Diff**, **Tasks** and **Info** tabs. Opening a ticket creates nothing: **Agent** waits for **Start Session** when no worker is running, and **Info** works from the ticket's file before any session exists.

The top bar's queue chip opens the stalled worker's ticket (or the first waiting question), and **Settings** includes the terminal font and colours, theme and accent, keyboard shortcuts, notifications, and per-board director settings.

## Boards, tickets, and archives

**Settings → Boards** lists every board with **Settings** (repository, git, env, director and delete controls), **Archived** (restore, delete, or bulk-clear archived tickets), and **New board**. The Board view also has **New ticket** (or press **N** while on the Board view), and the phone ticket list has the same action.

## On a phone

Phones (`< 640px` wide) open on **PhoneStudio**: the director's latest message, any waiting question with options and stills, and the composer. **Tickets** opens the ticket list; tapping a ticket opens the same full-screen ticket pane as desktop. **Settings** carries the same board and app settings. A notification link opens its ticket directly.
