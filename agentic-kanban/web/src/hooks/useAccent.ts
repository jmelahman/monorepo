import { makePreferenceHook } from "./makePreferenceHook";
import { APPEARANCE_EVENT } from "./useThemeMode";

export const ACCENTS = [
  "red",
  "orange",
  "amber",
  "green",
  "teal",
  "blue",
  "indigo",
  "purple",
  "pink",
] as const;

export type Accent = (typeof ACCENTS)[number];

export const DEFAULT_ACCENT: Accent = "blue";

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
