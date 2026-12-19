import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { Session } from "@/api/client";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useSessionDiff } from "@/hooks/useSessionDiff";
import { useShortcut } from "@/keys/useShortcut";
import { writeSessionTab } from "@/storage";
import { ignoreNotFound } from "../studioHelpers";
import { defaultTicketTab } from "../studio/ticketPane";
import { importDiffPanel } from "./diffPanel";
import { loadInitialTab, STUDIO_TAB_ORDER, TAB_ORDER, type TabId } from "./sessionTabs";

type UseSessionTabsArgs = {
  boardId: number;
  ticketSlug: string | undefined;
  sessionId: number | null;
  session: Session | null;
  studioMode: boolean;
  asking: boolean;
  requestedTab: { tab: "info" | "agent"; openLab: boolean; seq: number } | null;
  shortcutsEnabled: boolean;
};

export function useSessionTabs({
  boardId,
  ticketSlug,
  sessionId,
  session,
  studioMode,
  asking,
  requestedTab,
  shortcutsEnabled,
}: UseSessionTabsArgs) {
  const [tab, setTab] = useState<TabId>(
    () =>
      requestedTab?.tab ??
      (studioMode ? defaultTicketTab(asking, session) : loadInitialTab(sessionId)),
  );
  const tabsEnabled = shortcutsEnabled;

  useEffect(() => {
    if (requestedTab) {
      setTab(requestedTab.tab);
    }
  }, [requestedTab]);

  // Read the ticket's .board/ file so Studio can show the lane in the header
  // tag and Info works even before a session exists. React Query shares this
  // cache entry with InfoPanel and StillsSection.
  const fileTicketQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, ticketSlug ?? ""),
    queryFn: () => ignoreNotFound(() => api.getFileTicket(boardId, ticketSlug!), null),
    enabled: studioMode && Boolean(ticketSlug),
    retry: false,
    refetchInterval: 5000,
  });

  // The Plans tab only appears in non-Studio views when the session's plans
  // directory has at least one .md file. Studio has no Plans tab.
  const plansQ = useQuery({
    queryKey: queryKeys.sessionPlans(sessionId ?? 0),
    queryFn: () => api.listSessionPlans(sessionId as number),
    enabled: !studioMode && sessionId != null,
    refetchInterval: 5000,
  });
  const hasPlans = !studioMode && (plansQ.data?.length ?? 0) > 0;

  // The Diff tab needs a worktree to diff in legacy views; Studio always shows
  // it (with a "No diff yet" card when there is no worktree).
  const hasWorktree = !!session?.worktree_path;

  // Visible tabs follow `TAB_ORDER` minus any conditionally-hidden ones.
  // Shortcuts and the bounce-on-hidden effect both consult this so a
  // hidden tab is treated as if it never existed.
  const visibleTabs = useMemo<readonly TabId[]>(
    () =>
      studioMode
        ? STUDIO_TAB_ORDER
        : TAB_ORDER.filter((t) => (t !== "plans" || hasPlans) && (t !== "diff" || hasWorktree)),
    [studioMode, hasPlans, hasWorktree],
  );

  // Keep the diff warm in the background while the user is on another tab, so
  // opening the diff tab renders from cache instead of a cold fetch. Gated on
  // `shortcutsEnabled` (the focused view) so the multi-panel overview doesn't
  // fire a `git diff` subprocess per open panel — only the ticket in focus
  // warms. While the diff tab is open DiffPanel owns the (faster) poll, so this
  // backs off to avoid a duplicate request racing the same cache entry.
  useSessionDiff(sessionId ?? 0, {
    enabled: shortcutsEnabled && hasWorktree && sessionId != null && tab !== "diff",
    active: false,
  });

  // Prefetch the (heavy) DiffPanel chunk once a worktree exists on the focused
  // view, so the diff tab doesn't sit behind the Suspense fallback while the JS
  // downloads on first open. Fire-and-forget; lazy() dedupes the import.
  useEffect(() => {
    if (shortcutsEnabled && hasWorktree) void importDiffPanel();
  }, [shortcutsEnabled, hasWorktree]);

  useShortcut(
    "tab.next",
    () =>
      setTab((t) => {
        const i = visibleTabs.indexOf(t);
        return visibleTabs[(i + 1) % visibleTabs.length];
      }),
    { enabled: tabsEnabled },
  );
  useShortcut(
    "tab.prev",
    () =>
      setTab((t) => {
        const i = visibleTabs.indexOf(t);
        return visibleTabs[(i - 1 + visibleTabs.length) % visibleTabs.length];
      }),
    { enabled: tabsEnabled },
  );

  // If the persisted tab points at a hidden one (e.g. user was on plans
  // and then deleted every .md file), fall back to a sensible default.
  useEffect(() => {
    if (!visibleTabs.includes(tab)) setTab(visibleTabs[0] ?? "agent");
  }, [tab, visibleTabs]);

  // Reload the persisted tab when the sessionId changes in legacy views —
  // each session has its own tab memory under sessionPane.tab.{sessionId}.
  // Studio picks Agent vs Info on open and does not jump tabs mid-session.
  useEffect(() => {
    if (studioMode) return;
    setTab(loadInitialTab(sessionId));
  }, [sessionId, studioMode]);

  useEffect(() => {
    if (studioMode || sessionId == null) return;
    writeSessionTab(sessionId, tab);
  }, [tab, sessionId, studioMode]);

  return { tab, setTab, hasPlans, hasWorktree, fileTicketQ };
}
