import { makePreferenceHook } from "./makePreferenceHook";

// Dispatched after any appearance change (the accent, today) so live
// renderers such as terminals can repaint with the new tokens.
export const APPEARANCE_EVENT = "kanban:appearance-changed";

// The native client's presets, in its order (native/linux/src/theme.rs).
export const ACCENTS = ["sky", "red", "orange", "amber", "green", "violet"] as const;

export type Accent = (typeof ACCENTS)[number];

export const DEFAULT_ACCENT: Accent = "sky";

export const ACCENT_LABELS: Record<Accent, string> = {
  sky: "Sky",
  red: "Red",
  orange: "Orange",
  amber: "Amber",
  green: "Green",
  violet: "Violet",
};

// A stored value from before the native presets (e.g. "blue", "teal") falls
// back to the default.
export function parseAccent(raw: string | null): Accent {
  return raw && (ACCENTS as readonly string[]).includes(raw) ? (raw as Accent) : DEFAULT_ACCENT;
}

const { use, set } = makePreferenceHook<Accent>({
  key: "kanban.accent",
  event: "kanban:accent",
  parse: parseAccent,
  apply: (value) => {
    document.documentElement.dataset.accent = value;
  },
  onAfterSet: () => window.dispatchEvent(new Event(APPEARANCE_EVENT)),
});

export const useAccent = use;
export const setAccent = set;
