import type { Binding } from "./types";

export function normalizeKey(key: string): string {
  if (key.length === 1) return key.toUpperCase();
  return key;
}

export function matchEvent(e: KeyboardEvent, b: Binding): boolean {
  return (
    e.ctrlKey === b.ctrl &&
    e.altKey === b.alt &&
    e.shiftKey === b.shift &&
    e.metaKey === b.meta &&
    normalizeKey(e.key) === b.key
  );
}

const KEY_LABELS: Record<string, string> = {
  ArrowUp: "↑",
  ArrowDown: "↓",
  ArrowLeft: "←",
  ArrowRight: "→",
  " ": "Space",
  Escape: "Esc",
};

export function formatBinding(b: Binding): string {
  const parts: string[] = [];
  if (b.ctrl) parts.push("Ctrl");
  if (b.alt) parts.push("Alt");
  if (b.shift) parts.push("Shift");
  if (b.meta) parts.push("Meta");
  parts.push(KEY_LABELS[b.key] ?? b.key);
  return parts.join("+");
}
