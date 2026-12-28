import type { Action, ActionId, Binding } from "./types";

// The web app's shortcuts, in native's display order
// (native/linux/src/shortcuts.rs). They are fixed, as on native: Settings →
// Shortcuts lists them read-only.

export const ACTIONS: Action[] = [
  {
    id: "tab.next",
    label: "Next tab",
    group: "Session",
    defaultBinding: { ctrl: true, alt: true, shift: false, meta: false, key: "PageDown" },
  },
  {
    id: "tab.prev",
    label: "Previous tab",
    group: "Session",
    defaultBinding: { ctrl: true, alt: true, shift: false, meta: false, key: "PageUp" },
  },
  {
    id: "director.fullscreen",
    label: "Toggle director fullscreen",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: true, meta: false, key: "F" },
  },
  {
    id: "director.hide",
    label: "Hide or show the director",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: true, meta: false, key: "D" },
  },
  {
    id: "studio.mainView",
    label: "Maximize or restore the open ticket",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: true, meta: false, key: "B" },
  },
  {
    // Browsers keep Ctrl+Shift+W (close window) for themselves outside an
    // installed app, so there it may never arrive.
    id: "studio.closeTicket",
    label: "Close the open ticket",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: true, meta: false, key: "W" },
  },
  {
    id: "app.refresh",
    label: "Refresh everything from the server",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: true, meta: false, key: "R" },
  },
  {
    id: "app.settings",
    label: "Open Settings",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: true, meta: false, key: "P" },
  },
  {
    id: "board.search",
    label: "Command palette",
    group: "Navigation",
    defaultBinding: { ctrl: true, alt: false, shift: false, meta: false, key: "K" },
  },
  {
    id: "board.create",
    label: "New board",
    group: "Navigation",
    defaultBinding: { ctrl: false, alt: false, shift: false, meta: false, key: "B" },
  },
  {
    id: "ticket.create",
    label: "New ticket",
    group: "Ticket",
    defaultBinding: { ctrl: false, alt: false, shift: false, meta: false, key: "N" },
  },
  {
    id: "ticket.archive",
    label: "Archive ticket",
    group: "Ticket",
    defaultBinding: { ctrl: false, alt: false, shift: false, meta: false, key: "A" },
  },
];

export const ACTIONS_BY_ID: Record<string, Action> = Object.fromEntries(
  ACTIONS.map((a) => [a.id, a]),
);

// getBinding is the action's key combination, or null for an unknown action.
export function getBinding(id: ActionId): Binding | null {
  return ACTIONS_BY_ID[id]?.defaultBinding ?? null;
}
