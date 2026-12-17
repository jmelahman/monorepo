import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type DirectorAgent } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "../Button";

const POLL_MS = 4000;

// DirectorAgentSwitch swaps the agent driving the director between Claude Code
// and Antigravity. Used by the per-board settings editor.
export function DirectorAgentSwitch({
  boardId,
  onSwapped,
}: {
  boardId: number;
  onSwapped?: (next: DirectorAgent) => void;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    enabled: boardId > 0,
    refetchInterval: POLL_MS,
  });
  const mut = useMutation({
    mutationFn: (agent: DirectorAgent) => api.setDirectorAgent(boardId, agent),
    onSuccess: (s, next) => {
      qc.setQueryData(queryKeys.director(boardId), s);
      onSwapped?.(next);
    },
    onError: (e) => push("error", String(e)),
  });
  const agent: DirectorAgent = mut.isPending ? mut.variables : (statusQ.data?.agent ?? "agy");

  return (
    <div className="flex gap-2">
      <Button
        type="button"
        variant={agent === "claude" ? "primary" : "neutral"}
        disabled={!statusQ.data || mut.isPending}
        onClick={() => agent !== "claude" && mut.mutate("claude")}
      >
        Claude Code
      </Button>
      <Button
        type="button"
        variant={agent === "agy" ? "primary" : "neutral"}
        disabled={!statusQ.data || mut.isPending}
        onClick={() => agent !== "agy" && mut.mutate("agy")}
      >
        Antigravity
      </Button>
    </div>
  );
}
