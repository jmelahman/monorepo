import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, type DirectorStatus } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "../Button";
import { useInbox } from "./useInbox";
import { PtyTerminal } from "../PtyTerminal";
import { directorAgentLabel } from "./shell";
import { type FocusTicket, WaitingOnYou } from "./WaitingOnYou";

export type DirectorTab = "director" | "terminal";

// DirectorBody splits the director dock into the active tab's terminal (the
// director agent, or a plain shell at the board checkout) on the left and the
// WAITING ON YOU column on the right. Only the active terminal is mounted:
// hiding the other with display:none would let its ResizeObserver send a 1x1
// size to the live PTY. Switching tabs unmounts the outgoing socket, and the
// server keeps the per-board shell alive for reattach.
export function DirectorBody({
  boardId,
  status,
  busy,
  onStart,
  onFocusTicket,
  hasLabs = false,
  tab = "director",
}: {
  boardId: number;
  status: DirectorStatus | undefined;
  busy: boolean;
  onStart: () => void;
  onFocusTicket?: FocusTicket;
  hasLabs?: boolean;
  tab?: DirectorTab;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const inboxQ = useInbox(boardId, true);
  const [deferred, setDeferred] = useState<string[]>([]);
  const activePaneRef = useRef<HTMLDivElement | null>(null);
  const running = Boolean(status?.running);

  useEffect(() => {
    const terminal = activePaneRef.current?.querySelector<HTMLElement>('[data-terminal="true"]');
    terminal?.focus({ preventScroll: true });
  }, [tab, boardId, running]);

  const inbox = useMemo(() => inboxQ.data ?? [], [inboxQ.data]);
  const activeInbox = useMemo(
    () => inbox.filter((q) => !deferred.includes(q.slug)),
    [inbox, deferred],
  );

  const answerMut = useMutation({
    mutationFn: ({ slug, answer }: { slug: string; answer: string }) =>
      api.answerQuestion(boardId, slug, answer),
    onSuccess: (_data, vars) => {
      void qc.invalidateQueries({ queryKey: queryKeys.inbox(boardId) });
      const next = activeInbox.find((q) => q.slug !== vars.slug);
      if (next) {
        onFocusTicket?.(next.slug, { tab: "info", openLab: false });
      }
    },
    onError: (e) => push("error", String(e)),
  });

  const agent = directorAgentLabel(status?.agent);

  return (
    <div className="flex min-h-0 flex-1 flex-row bg-bg">
      <div ref={activePaneRef} className="flex min-h-0 min-w-0 flex-1 flex-col">
        {tab === "terminal" ? (
          <DirectorShellTerminal key={`${boardId}:shell`} boardId={boardId} />
        ) : status?.running ? (
          <DirectorTerminal key={`${boardId}:${agent}`} boardId={boardId} />
        ) : (
          <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2.5 px-6 text-center font-mono">
            <p className="text-[14px] font-medium uppercase tracking-[0.08em] text-fg">
              {status?.paused ? "Director is paused" : "Director is stopped"}
            </p>
            <p className="max-w-[60ch] text-[13px] text-fg-muted">
              {status?.paused
                ? `Resume the director (${agent}) to reconnect to its terminal here.`
                : `Start the director (${agent}) to attach to its terminal here.`}
            </p>
            <Button
              size="sm"
              variant="primary"
              className="mt-1.5"
              disabled={!status || busy}
              onClick={onStart}
            >
              {status?.paused ? "Resume Director" : "Start Director"}
            </Button>
          </div>
        )}
      </div>

      {activeInbox.length > 0 && (
        <WaitingOnYou
          boardId={boardId}
          items={activeInbox}
          hasLabs={hasLabs}
          busy={answerMut.isPending}
          onAnswer={(slug, answer) => answerMut.mutate({ slug, answer })}
          onDefer={(slug) => setDeferred((prev) => [...prev, slug])}
          onFocusTicket={onFocusTicket}
        />
      )}
    </div>
  );
}

function DirectorTerminal({ boardId }: { boardId: number }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  return (
    <div className="flex min-h-0 min-w-0 flex-1 bg-bg py-2 pr-2 pl-5">
      <div ref={setHost} className="min-h-0 min-w-0 flex-1 overflow-hidden">
        <PtyTerminal
          sessionId={-boardId}
          kind="agent"
          mountTarget={host}
          wsPath={`/ws/boards/${boardId}/director`}
        />
      </div>
    </div>
  );
}

function DirectorShellTerminal({ boardId }: { boardId: number }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  return (
    <div className="flex min-h-0 min-w-0 flex-1 bg-bg py-2 pr-2 pl-5">
      <div ref={setHost} className="min-h-0 min-w-0 flex-1 overflow-hidden">
        <PtyTerminal
          sessionId={-boardId}
          kind="shell"
          mountTarget={host}
          wsPath={`/ws/boards/${boardId}/shell`}
        />
      </div>
    </div>
  );
}
