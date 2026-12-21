# Accent phone tabs and buttons and match director text to terminal colors

On the phone Studio UI, tabs and buttons are muted grey and director text does
not follow the selected terminal theme. Make them use the accent and terminal
colours consistently:

- `web/src/components/Tab.tsx`: include `text-accent-500` and the exact active
  background class `bg-accent-500/10`, plus an accent border and medium weight;
  inactive tabs use accent text with accent hover border/background.
- `web/src/components/StudioOverview.tsx`: project filter tabs follow the same
  accent treatment for active and inactive states, including `text-accent-500`
  and `bg-accent-500/10`.
- `web/src/components/PhoneTickets.tsx`: the Back button and New ticket button
  use accent text/background/border classes instead of muted/neutral colours;
  the New ticket button must include the adjacent classes
  `border-accent-500 bg-accent-500/10`.
- `web/src/components/PhoneStudio.tsx`: read `useTerminalPrefs()` and use
  `terminalColors` from `@/terminalStyle` to colour the director text/terminal
  area to match the selected terminal theme; controls must include
  `text-accent-500`.

Change only the web source and tests/screenshots as needed; no Model calls or
servers.
