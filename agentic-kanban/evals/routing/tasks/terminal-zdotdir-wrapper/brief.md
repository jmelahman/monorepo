# Keep the board shell ZDOTDIR wrapper for nested and login zsh

The board terminal ZDOTDIR wrapper currently restores the user's `ZDOTDIR`
after `.zshenv`/`.zprofile`, lets the user's `.zshrc` change `ZDOTDIR`, and
never wraps `.zlogin`. A nested zsh or login shell then points `HISTFILE` at
the read-only host history and fails to lock or save it.

Acceptance criteria in `prepareBoardShellZdotdir(historyDir, userZdotdir string)`:
- `.zshenv` and `.zprofile` source the user's file without leaving `ZDOTDIR`
  pointed at the user directory; keep the wrapper `ZDOTDIR` set.
- `.zshrc` and `.zlogin` source the user's file with `ZDOTDIR` temporarily set
  to the user's directory, then re-pin `HISTFILE` to the wrapper history file
  and restore `ZDOTDIR` to the wrapper directory so nested zsh keeps the
  wrapper.
- `.zlogin` is written like the other wrapper files.

Relevant code: `internal/director/terminal.go` and its tests. Run
`go test ./internal/director -run 'BoardShell|Zdotdir'` (zsh-specific tests
skip when zsh is unavailable).
