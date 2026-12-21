# Accent phone tabs and buttons and match director text to terminal colors

On the phone Studio UI, tabs and buttons are muted grey and director text does
not follow the selected terminal theme. Make them use the accent and terminal
colours consistently:

- `web/src/components/Tab.tsx`: active tab uses accent text (`text-accent-500`),
  accent border, subtle accent background and medium weight; inactive tabs use
  accent text with accent hover border/background.
- `web/src/components/StudioOverview.tsx`: project filter tabs follow the same
  accent treatment for active and inactive states.
- `web/src/components/PhoneTickets.tsx`: the Back button and New ticket button
  use accent text/background/border classes instead of muted/neutral colours.
- `web/src/components/PhoneStudio.tsx`: read `useTerminalPrefs()` and use
  `terminalColors` from `@/terminalStyle` to colour the director text/terminal
  area to match the selected terminal theme.

Change only the web source and tests/screenshots as needed; no Model calls or
servers.
