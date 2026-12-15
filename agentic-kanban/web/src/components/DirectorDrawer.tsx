import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { api, type DirectorAgent, type InboxItem } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { Drawer } from "./Modal";
import { PtyTerminal } from "./PtyTerminal";
import { ignoreNotFound } from "./studioHelpers";

const POLL_MS = 4000;
const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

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
  return (
    <Drawer open onClose={onClose} title="Director">
      <DirectorPanel boardId={boardId} />
    </Drawer>
  );
}

// DirectorPanel renders the compact "Needs you" inbox above the director's
// live PTY terminal filling the column.
export function DirectorPanel({
  boardId,
  onFocusTicket,
  hasLabs = false,
}: {
  boardId: number;
  onFocusTicket?: (slug: string, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => void;
  hasLabs?: boolean;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const inboxQ = useInbox(boardId, true);
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    enabled: boardId > 0,
    refetchInterval: POLL_MS,
  });

  const [inboxOpen, setInboxOpen] = useState(true);
  const [deferred, setDeferred] = useState<string[]>([]);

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

  const powerMut = useMutation({
    mutationFn: (action: "start" | "pause") =>
      action === "start" ? api.startDirector(boardId) : api.stopDirector(boardId, true),
    onSuccess: (s) => qc.setQueryData(queryKeys.director(boardId), s),
    onError: (e) => push("error", String(e)),
  });

  const status = statusQ.data;
  const attachCmd = `kanban director attach --board ${boardId}`;

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-bg">
      {status && !status.brief && (
        <div className="shrink-0 border-b border-border px-4 py-2 font-mono text-[12px] text-fg-muted">
          No brief yet (<span className="text-fg">.board/director.md</span>). The director drafts
          one when started.
        </div>
      )}

      {activeInbox.length > 0 && (
        <section
          aria-label="Needs you"
          className="flex max-h-[38%] shrink-0 flex-col border-b border-border bg-surface"
        >
          <button
            type="button"
            onClick={() => setInboxOpen((v) => !v)}
            className="flex h-8 shrink-0 items-center gap-2 px-4 text-left font-mono text-[11px] uppercase tracking-[0.08em] text-fg-muted hover:text-fg"
          >
            <span>{inboxOpen ? "▾" : "▸"} Needs you</span>
            <span className="border border-accent-500/40 bg-accent-500/15 px-1.5 py-0.5 text-[10px] leading-none text-accent-500">
              {activeInbox.length}
            </span>
          </button>
          {inboxOpen && (
            <div className="flex flex-col divide-y divide-border overflow-y-auto border-t border-border">
              {activeInbox.map((item) => (
                <NeedsYouRow
                  key={item.slug}
                  boardId={boardId}
                  item={item}
                  hasLabs={hasLabs}
                  busy={answerMut.isPending}
                  onAnswer={(answer) => answerMut.mutate({ slug: item.slug, answer })}
                  onDefer={() => setDeferred((prev) => [...prev, item.slug])}
                  onFocusTicket={onFocusTicket}
                />
              ))}
            </div>
          )}
        </section>
      )}

      {status?.running ? (
        <DirectorTerminal boardId={boardId} />
      ) : (
        <div className="flex min-h-0 flex-1 flex-col items-start justify-center gap-3 p-6 font-mono text-[13px] text-fg-muted">
          <p className="text-fg">
            {status?.paused ? "Director is paused." : "Director is stopped."}
          </p>
          <p className="text-[12px] text-fg-muted">
            Start the director to open its terminal here, or attach from your shell with{" "}
            <code className="text-fg">{attachCmd}</code>.
          </p>
          <Button
            size="sm"
            variant="primary"
            disabled={!status || powerMut.isPending}
            onClick={() => powerMut.mutate("start")}
          >
            {status?.paused ? "Resume director" : "Start director"}
          </Button>
        </div>
      )}
    </div>
  );
}

function NeedsYouRow({
  boardId,
  item,
  hasLabs,
  busy,
  onAnswer,
  onDefer,
  onFocusTicket,
}: {
  boardId: number;
  item: InboxItem;
  hasLabs: boolean;
  busy: boolean;
  onAnswer: (answer: string) => void;
  onDefer: () => void;
  onFocusTicket?: (slug: string, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => void;
}) {
  const [customAnswer, setCustomAnswer] = useState("");
  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, item.slug),
    queryFn: () => api.getFileTicket(boardId, item.slug),
    enabled: boardId > 0 && hasLabs,
    retry: false,
  });
  const hasStills = useMemo(() => {
    const atts = fileQ.data?.attachments ?? [];
    return atts.some((a) => IMAGE_EXT_RE.test(a.path));
  }, [fileQ.data?.attachments]);

  const options = item.options ?? [];

  return (
    <div className="flex flex-col gap-1.5 px-4 py-2.5 text-[12px]">
      <div className="flex items-baseline justify-between gap-2">
        <button
          type="button"
          onClick={() => onFocusTicket?.(item.slug, { tab: "info", openLab: false })}
          className="truncate text-left font-mono text-[11px] text-accent-500 hover:underline"
        >
          {item.title}
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={onDefer}
          className="shrink-0 font-mono text-[11px] text-fg-dim hover:text-fg disabled:opacity-50"
        >
          Later
        </button>
      </div>
      <div className="text-fg">{item.question}</div>
      {options.length > 0 ? (
        <div className="flex flex-wrap gap-1.5 pt-0.5">
          {options.map((opt) => {
            const isRecommended = item.recommended != null && item.recommended === opt;
            return (
              <button
                key={opt}
                type="button"
                disabled={busy}
                onClick={() => onAnswer(opt)}
                className="inline-flex items-center gap-1.5 border border-border-strong bg-transparent px-2.5 py-1 text-xs text-fg transition-[color,background-color,border-color,transform] duration-150 ease-(--ease-out) enabled:hover:border-accent-500 enabled:hover:bg-accent-500/10 focus-visible:border-accent-500 enabled:active:scale-[0.97] motion-reduce:enabled:active:scale-100 disabled:cursor-not-allowed disabled:opacity-50"
              >
                <span>{opt}</span>
                {isRecommended && (
                  <span className="font-mono text-[10px] text-accent-500">Recommended</span>
                )}
              </button>
            );
          })}
          {hasStills && hasLabs && (
            <Button
              size="sm"
              variant="neutral"
              disabled={busy}
              onClick={() => onFocusTicket?.(item.slug, { tab: "info", openLab: true })}
            >
              Tune in lab
            </Button>
          )}
        </div>
      ) : (
        <form
          className="flex gap-1.5 pt-0.5"
          onSubmit={(e) => {
            e.preventDefault();
            if (customAnswer.trim() && !busy) {
              onAnswer(customAnswer.trim());
              setCustomAnswer("");
            }
          }}
        >
          <input
            value={customAnswer}
            onChange={(e) => setCustomAnswer(e.target.value)}
            placeholder="Type your answer..."
            aria-label={`Answer: ${item.title}`}
            className="min-w-0 flex-1 border border-border-strong bg-bg px-2 py-1 font-mono text-[12px] text-fg outline-none focus:border-accent-500"
          />
          <Button size="sm" variant="primary" type="submit" disabled={!customAnswer.trim() || busy}>
            Answer
          </Button>
        </form>
      )}
    </div>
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
  const agent: DirectorAgent = mut.isPending ? mut.variables : (statusQ.data?.agent ?? "claude");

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

function DirectorTerminal({ boardId }: { boardId: number }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  return (
    <div ref={setHost} className="min-h-0 flex-1 overflow-hidden">
      <PtyTerminal
        sessionId={-boardId}
        kind="agent"
        mountTarget={host}
        wsPath={`/ws/boards/${boardId}/director`}
      />
    </div>
  );
}
