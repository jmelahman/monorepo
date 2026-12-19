import { readSessionTab } from "@/storage";

export const TAB_ORDER = ["agent", "shell", "diff", "tasks", "plans", "info"] as const;
export const STUDIO_TAB_ORDER = ["agent", "shell", "diff", "tasks", "info"] as const;
export type TabId = (typeof TAB_ORDER)[number];

export function loadInitialTab(sessionId: number | null): TabId {
  if (sessionId == null) return "agent";
  const raw = readSessionTab(sessionId);
  return (TAB_ORDER as readonly string[]).includes(raw ?? "") ? (raw as TabId) : "agent";
}
