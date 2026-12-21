import { useQuery } from "@tanstack/react-query";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";

const POLL_MS = 4000;

// useInbox is every board's unanswered questions. The director dock and phone
// poll it quickly; other surfaces can use the slower default.
export function useInbox(fast = false) {
  return useQuery({
    queryKey: queryKeys.inbox,
    queryFn: api.inbox,
    refetchInterval: fast ? POLL_MS : 15_000,
    retry: false,
  });
}
