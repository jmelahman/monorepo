import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type DirectorAgent } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { Drawer } from "./Modal";
import { DirectorBody } from "./studio/DirectorBody";
import { ignoreNotFound } from "./studioHelpers";

const POLL_MS = 4000;

// useInbox is the board's unanswered questions. The header polls it slowly
// for its badge; the open pane polls it faster.
export function useInbox(boardId: number, fast = false) {
  return useQuery({
    queryKey: queryKeys.inbox(boardId),
    queryFn: () => ignoreNotFound(() => api.inbox(boardId), []),
    enabled: boardId > 0,
    refetchInterval: fast ? POLL_MS : 15_000,
    retry: false,
  });
}

// DirectorDrawer shows a board's director in a drawer, for the legacy board view.
export function DirectorDrawer({ boardId, onClose }: { boardId: number; onClose: () => void }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    enabled: boardId > 0,
    refetchInterval: POLL_MS,
  });
  const startMut = useMutation({
    mutationFn: () => api.startDirector(boardId),
    onSuccess: (s) => qc.setQueryData(queryKeys.director(boardId), s),
    onError: (e) => push("error", String(e)),
  });

  return (
    <Drawer open onClose={onClose} title="Director">
      <DirectorBody
        boardId={boardId}
        status={statusQ.data}
        busy={startMut.isPending}
        onStart={() => startMut.mutate()}
      />
    </Drawer>
  );
}

// DirectorAgentSwitch swaps the agent driving the director between Claude Code
// and Antigravity.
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
