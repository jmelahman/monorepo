import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { Session } from "@/api/client";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useSessionDiff } from "@/hooks/useSessionDiff";
import { useShortcut } from "@/keys/useShortcut";
import { ignoreNotFound } from "../studioHelpers";
import { defaultTicketTab } from "../studio/ticketPane";
import { TICKET_TABS, type TabId } from "./sessionTabs";

type UseSessionTabsArgs = {
  boardId: number;
  ticketSlug: string | undefined;
  sessionId: number | null;
  session: Session | null;
  asking: boolean;
  requestedTab: { tab: "info" | "agent"; seq: number } | null;
};

export function useSessionTabs({
  boardId,
  ticketSlug,
  sessionId,
  session,
  asking,
  requestedTab,
}: UseSessionTabsArgs) {
  const [tab, setTab] = useState<TabId>(
    () => requestedTab?.tab ?? defaultTicketTab(asking, session),
  );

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
    enabled: Boolean(ticketSlug),
    retry: false,
    refetchInterval: 5000,
  });

  const hasWorktree = Boolean(session?.worktree_path);

  // Warm the diff while another tab is open. DiffPanel polls when visible.
  useSessionDiff(sessionId ?? 0, {
    enabled: hasWorktree && sessionId != null && tab !== "diff",
    active: false,
  });

  const cycleTab = (step: number) => {
    setTab((current) => {
      const i = TICKET_TABS.findIndex(({ id }) => id === current);
      return TICKET_TABS[(i + step + TICKET_TABS.length) % TICKET_TABS.length].id;
    });
  };
  useShortcut("tab.next", () => cycleTab(1));
  useShortcut("tab.prev", () => cycleTab(-1));

  return { tab, setTab, hasWorktree, fileTicketQ };
}
