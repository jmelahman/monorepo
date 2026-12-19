# Command palette

Press **Ctrl+K** in the web or native Linux app to open the command palette.
Type a command or ticket query, use **↑** and **↓** to choose a result, and press
**Enter** to open it. **Esc** or a click outside dismisses the palette.

- Type `prog` to go to Progress, `research` to browse research reports, or
  `preferences` to open Settings. Commands support abbreviations and show
  their keybindings when they have one.
- Switch to a project board, change between Board and Ticket view, open the
  director or terminal panel, start or stop the director, create a ticket, or
  refresh the app. Commands that require a ticket or terminal are unavailable
  outside that context.
- Find an active ticket by title, body text, slug, or full ID (for example
  `#1014` or `1014`). ID queries put tickets first and rank an exact ID ahead
  of mentions. The palette searches across your boards without changing the Board view's filters.

The app leaves **Ctrl+F** to the browser and does not intercept the palette
shortcut while a terminal, text field, or another dialog has focus. To change
the shortcut, find **Command palette** under **Settings → Shortcuts** in
either client. In the native app, type an
unused shortcut such as `Ctrl+J` and press **Enter** to save; clear the field
and press **Enter** to restore **Ctrl+K**.
