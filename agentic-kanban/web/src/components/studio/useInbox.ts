import { useQuery } from "@tanstack/react-query";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { ignoreNotFound } from "../studioHelpers";

const POLL_MS = 4000;

// useInbox is the board's unanswered questions. The director dock and phone
// poll it quickly; other surfaces can use the slower default.
export function useInbox(boardId: number, fast = false) {
  return useQuery({
    queryKey: queryKeys.inbox(boardId),
    queryFn: () => ignoreNotFound(() => api.inbox(boardId), []),
    enabled: boardId > 0,
    refetchInterval: fast ? POLL_MS : 15_000,
    retry: false,
  });
}
