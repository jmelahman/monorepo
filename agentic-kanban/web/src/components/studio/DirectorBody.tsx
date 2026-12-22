import { useEffect, useMemo, useState } from "react";
import type { DirectorStatus } from "@/api/client";
import { Button } from "../Button";
import { questionKey, useAnswer } from "./useAnswer";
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
  tab = "director",
  focusPending = false,
  onFocusHandled,
  statusReady = true,
}: {
  boardId: number;
  status: DirectorStatus | undefined;
  busy: boolean;
  onStart: () => void;
  onFocusTicket?: FocusTicket;
  tab?: DirectorTab;
  // focusPending is a one-shot request from a direct action (opening the
  // pane, switching tabs, its shortcut). The mounted terminal consumes it
  // once it has focus; connecting or reconnecting on its own never does.
  focusPending?: boolean;
  onFocusHandled?: () => void;
  statusReady?: boolean;
}) {
  const inboxQ = useInbox(true);
  const running = Boolean(status?.running);
  const terminalShown = tab === "terminal" || running;

  useEffect(() => {
    if (focusPending && !terminalShown && statusReady) onFocusHandled?.();
  }, [focusPending, terminalShown, statusReady, onFocusHandled]);

  const { answered, settled, sending, answer, dismiss, dismissQuestion } = useAnswer();
  const inbox = useMemo(
    () => (inboxQ.data ?? []).filter((q) => !settled.has(questionKey(q))),
    [inboxQ.data, settled],
  );

  const agent = directorAgentLabel(status?.agent);

  return (
    <div className="flex min-h-0 flex-1 flex-row bg-bg">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {tab === "terminal" ? (
          <DirectorShellTerminal
            key={`${boardId}:shell`}
            boardId={boardId}
            focusPending={focusPending}
            onFocusHandled={onFocusHandled}
          />
        ) : status?.running ? (
          <DirectorTerminal
            key={`${boardId}:${agent}`}
            boardId={boardId}
            focusPending={focusPending}
            onFocusHandled={onFocusHandled}
          />
        ) : (
          <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2.5 px-6 text-center font-mono">
            <p className="text-[14px] font-medium uppercase tracking-[0.08em] text-fg">
              Director is stopped
            </p>
            <p className="max-w-[60ch] text-[13px] text-fg-muted">
              {`Start the director (${agent}) to attach to its terminal here.`}
            </p>
            <Button
              size="sm"
              variant="primary"
              className="mt-1.5"
              disabled={!status || busy}
              onClick={onStart}
            >
              Start Director
            </Button>
          </div>
        )}
      </div>

      {(inbox.length > 0 || answered) && (
        <WaitingOnYou
          items={inbox}
          answered={answered}
          busy={sending}
          onAnswer={answer}
          onDismiss={dismissQuestion}
          onNext={(next) => {
            dismiss();
            if (next) onFocusTicket?.(next.board_id, next.slug, { tab: "info" });
          }}
          onFocusTicket={onFocusTicket}
        />
      )}
    </div>
  );
}

function DirectorTerminal({
  boardId,
  focusPending,
  onFocusHandled,
}: {
  boardId: number;
  focusPending: boolean;
  onFocusHandled?: () => void;
}) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  return (
    <div className="flex min-h-0 min-w-0 flex-1 bg-bg py-2 pr-2 pl-5">
      <div ref={setHost} className="min-h-0 min-w-0 flex-1 overflow-hidden">
        <PtyTerminal
          sessionId={-boardId}
          kind="agent"
          mountTarget={host}
          wsPath={`/ws/boards/${boardId}/director`}
          focusRequested={focusPending}
          onFocusRequested={onFocusHandled}
        />
      </div>
    </div>
  );
}

function DirectorShellTerminal({
  boardId,
  focusPending,
  onFocusHandled,
}: {
  boardId: number;
  focusPending: boolean;
  onFocusHandled?: () => void;
}) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  return (
    <div className="flex min-h-0 min-w-0 flex-1 bg-bg py-2 pr-2 pl-5">
      <div ref={setHost} className="min-h-0 min-w-0 flex-1 overflow-hidden">
        <PtyTerminal
          sessionId={-boardId}
          kind="shell"
          mountTarget={host}
          wsPath={`/ws/boards/${boardId}/shell`}
          focusRequested={focusPending}
          onFocusRequested={onFocusHandled}
        />
      </div>
    </div>
  );
}
