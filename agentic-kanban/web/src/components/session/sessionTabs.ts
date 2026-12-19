import type { MergeConfig, SyncConfig } from "@/api/client";
import { readSessionTab } from "@/storage";

export const TAB_ORDER = ["agent", "shell", "diff", "tasks", "plans", "info"] as const;
export const STUDIO_TAB_ORDER = ["agent", "shell", "diff", "tasks", "info"] as const;
export type TabId = (typeof TAB_ORDER)[number];

export function loadInitialTab(sessionId: number | null): TabId {
  if (sessionId == null) return "agent";
  const raw = readSessionTab(sessionId);
  return (TAB_ORDER as readonly string[]).includes(raw ?? "") ? (raw as TabId) : "agent";
}

export type MergeStrategy = "merge-commit" | "squash" | "rebase";

export const MERGE_STRATEGY_LABELS: Record<MergeStrategy, string> = {
  "merge-commit": "create a merge commit",
  squash: "squash and merge",
  rebase: "rebase and merge",
};

export function enabledMergeStrategies(cfg: MergeConfig): MergeStrategy[] {
  const out: MergeStrategy[] = [];
  if (cfg.allow_merge_commit) out.push("merge-commit");
  if (cfg.allow_squash) out.push("squash");
  if (cfg.allow_rebase) out.push("rebase");
  // The board's default leads the menu: it's what the CLI and API pick when
  // no strategy is named, so the UI shouldn't disagree about what's usual.
  const def = cfg.default_strategy as MergeStrategy;
  if (out.includes(def)) return [def, ...out.filter((s) => s !== def)];
  return out;
}

export type SyncStrategy = "rebase" | "merge";

export const SYNC_STRATEGY_LABELS: Record<SyncStrategy, string> = {
  rebase: "rebase from",
  merge: "merge from",
};

export function enabledSyncStrategies(cfg: SyncConfig): SyncStrategy[] {
  const out: SyncStrategy[] = [];
  if (cfg.allow_rebase) out.push("rebase");
  if (cfg.allow_merge) out.push("merge");
  return out;
}
