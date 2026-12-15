import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  api,
  type DirectorAgent,
  type DirectorStatus,
  type InboxItem,
  type Turn,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { Drawer } from "./Modal";
import { PtyTerminal } from "./PtyTerminal";
import { ignoreNotFound } from "./studioHelpers";

const POLL_MS = 4000;
const LOG_TURNS = 30;
const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

export type LocalDirectorEntry = {
  id: string;
  you: string;
  dir: string;
};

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

// DirectorPanel is the terminal-like director conversation with collapsible
// actions and one-at-a-time waiting questions.
export function DirectorPanel({
  boardId,
  localLog = [],
  onAppendLog,
  onFocusTicket,
  hasLabs = false,
}: {
  boardId: number;
  localLog?: LocalDirectorEntry[];
  onAppendLog?: (entry: Omit<LocalDirectorEntry, "id">) => void;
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
  const logQ = useQuery({
    queryKey: queryKeys.directorLog(boardId),
    queryFn: () => ignoreNotFound(() => api.directorLog(boardId, LOG_TURNS), []),
    enabled: boardId > 0,
    refetchInterval: POLL_MS,
    retry: false,
  });

  const [toolsOpen, setToolsOpen] = useState(false);
  const [showRawTerm, setShowRawTerm] = useState(false);
  const [deferred, setDeferred] = useState<string[]>([]);
  const [answeredCount, setAnsweredCount] = useState(0);
  const [internalLog, setInternalLog] = useState<LocalDirectorEntry[]>([]);
  const [customAnswer, setCustomAnswer] = useState("");
  const endRef = useRef<HTMLDivElement | null>(null);

  const combinedLog = useMemo(() => [...internalLog, ...localLog], [internalLog, localLog]);

  const appendLog = (entry: Omit<LocalDirectorEntry, "id">) => {
    if (onAppendLog) {
      onAppendLog(entry);
    } else {
      setInternalLog((prev) => [...prev, { ...entry, id: `${Date.now()}-${prev.length}` }]);
    }
  };

  const inbox = useMemo(() => inboxQ.data ?? [], [inboxQ.data]);
  const activeInbox = useMemo(
    () => inbox.filter((q) => !deferred.includes(q.slug)),
    [inbox, deferred],
  );
  const current: InboxItem | null = activeInbox[0] ?? null;
  const currentIndex = current ? inbox.findIndex((q) => q.slug === current.slug) : -1;

  const currentFileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, current?.slug ?? ""),
    queryFn: () => api.getFileTicket(boardId, current!.slug),
    enabled: boardId > 0 && !!current,
    retry: false,
  });

  const currentHasStills = useMemo(() => {
    const atts = currentFileQ.data?.attachments ?? [];
    return atts.some((a) => IMAGE_EXT_RE.test(a.path));
  }, [currentFileQ.data?.attachments]);

  const answerMut = useMutation({
    mutationFn: ({ slug, answer }: { slug: string; answer: string }) =>
      api.answerQuestion(boardId, slug, answer),
    onSuccess: (_data, vars) => {
      setAnsweredCount((n) => n + 1);
      setCustomAnswer("");
      appendLog({
        you: vars.answer,
        dir: "Got it. Updating the ticket and picking up the next step.",
      });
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
  const turns = useMemo(() => visible(logQ.data ?? []), [logQ.data]);
  const actions = useMemo(() => collectActions(status), [status]);

  // Build the numbered options for the current question.
  const questionOptions = useMemo(() => {
    if (!current) return [];
    const list: { label: string; primary?: boolean; run: () => void }[] = [];
    for (const [idx, opt] of (current.options ?? []).entries()) {
      list.push({
        label: opt,
        primary: idx === 0,
        run: () => answerMut.mutate({ slug: current.slug, answer: opt }),
      });
    }
    if (currentHasStills && hasLabs) {
      list.push({
        label: "Tune it in the lab",
        run: () => onFocusTicket?.(current.slug, { tab: "info", openLab: true }),
      });
    }
    list.push({
      label: "Later",
      run: () => {
        setDeferred((prev) => [...prev, current.slug]);
        setAnsweredCount((n) => n + 1);
        appendLog({ you: "Later", dir: "I will ask again tomorrow." });
        const next = activeInbox.find((q) => q.slug !== current.slug);
        if (next) onFocusTicket?.(next.slug, { tab: "info", openLab: false });
      },
    });
    return list;
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [current, currentHasStills, hasLabs, activeInbox]);

  // Number keys 1..9 pick the current question's options when not in a field.
  useEffect(() => {
    if (!current || questionOptions.length === 0) return;
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (
        e.metaKey ||
        e.ctrlKey ||
        e.altKey ||
        el?.closest("input, textarea, select, [contenteditable]")
      ) {
        return;
      }
      const idx = Number(e.key) - 1;
      const opt = questionOptions[idx];
      if (opt && !answerMut.isPending) {
        e.preventDefault();
        opt.run();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [current, questionOptions, answerMut.isPending]);

  const scrollKey = `${turns.length}:${combinedLog.length}:${current?.slug ?? ""}:${toolsOpen}`;
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [scrollKey]);

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-bg">
      {status && !status.running && (
        <div className="flex items-center gap-2 border-b border-border px-5 py-2 font-mono text-[12px] text-fg-muted">
          <span>{status.paused ? "Director paused" : "Director stopped"}</span>
          <Button
            size="sm"
            variant="primary"
            className="ml-auto"
            disabled={powerMut.isPending}
            onClick={() => powerMut.mutate("start")}
          >
            {status.paused ? "Resume" : "Start"}
          </Button>
        </div>
      )}

      {status && !status.brief && (
        <div className="border-b border-border px-5 py-2 font-mono text-[12px] text-fg-muted">
          No brief yet (<span className="text-fg">.board/director.md</span>). The director drafts
          one when started.
        </div>
      )}

      {status?.agent === "agy" && status.running && showRawTerm ? (
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="flex items-center justify-between border-b border-border px-5 py-1.5 font-mono text-[11px] text-fg-dim">
            <span>Antigravity terminal</span>
            <button
              type="button"
              onClick={() => setShowRawTerm(false)}
              className="text-fg-muted hover:text-fg"
            >
              Show log
            </button>
          </div>
          <DirectorTerminal boardId={boardId} running={status.running} />
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-5 py-4 font-mono text-[13px] leading-[1.65] whitespace-pre-wrap text-fg-soft">
          <div className="mt-auto flex flex-col gap-3">
            {turns.length === 0 && combinedLog.length === 0 && (
              <div>
                <span className="text-fg">●</span>{" "}
                {inbox.length > 0
                  ? `The board is updated. I need you for ${inbox.length} ${inbox.length === 1 ? "thing" : "things"}.`
                  : status?.running
                    ? "Watching the board. Tell me what to focus on below."
                    : "Ready when you are. Start the director or send a message below."}
              </div>
            )}

            {turns.map((t, i) => (
              <div
                // The log is a window onto an append-only conversation.
                // oxlint-disable-next-line react/no-array-index-key
                key={i}
              >
                {t.role === "user" ? (
                  <span className="text-fg">&gt; {t.text.trim()}</span>
                ) : (
                  <>
                    <span className="text-fg">●</span> {t.text.trim()}
                  </>
                )}
              </div>
            ))}

            {actions.length > 0 && (
              <div>
                <button
                  type="button"
                  onClick={() => setToolsOpen((v) => !v)}
                  className="bg-transparent pl-4 font-mono text-[13px] text-fg-dim hover:text-fg"
                >
                  {toolsOpen ? "▾" : "▸"} {actions.length}{" "}
                  {actions.length === 1 ? "action" : "actions"}
                </button>
                {toolsOpen && (
                  <div className="mt-1 flex flex-col">
                    {actions.map((a) => (
                      <div key={a.id}>
                        <span className="text-fg-dim">{"    "}</span>
                        <span className="text-info">{a.cmd}</span>
                        {a.arg && <span className="text-fg-dim"> {a.arg}</span>}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {status?.agent === "agy" && status.running && (
              <div>
                <button
                  type="button"
                  onClick={() => setShowRawTerm(true)}
                  className="bg-transparent pl-4 font-mono text-[12px] text-fg-dim hover:text-fg"
                >
                  ▸ Open Antigravity terminal
                </button>
              </div>
            )}

            {combinedLog.map((entry) => (
              <div key={entry.id} className="flex flex-col gap-1">
                <div className="text-fg">&gt; {entry.you}</div>
                <div>
                  <span className="text-fg">●</span> {entry.dir}
                </div>
              </div>
            ))}

            {current && (
              <div className="mt-1 flex flex-col gap-1" aria-label="Waiting question">
                <div className="text-fg-dim">
                  {"  "}
                  {currentIndex + 1} of {inbox.length}
                </div>
                <div className="text-fg">
                  {"  "}
                  {current.question}
                </div>
                <div className="mt-0.5 flex flex-col">
                  {questionOptions.map((opt, idx) => (
                    <button
                      key={opt.label}
                      type="button"
                      disabled={answerMut.isPending}
                      onClick={opt.run}
                      className={`block w-full bg-transparent text-left font-mono text-[13px] whitespace-pre disabled:opacity-50 ${
                        opt.primary ? "text-fg" : "text-fg-soft hover:text-fg"
                      }`}
                    >
                      {"  "}
                      {opt.primary ? "❯ " : "  "}
                      {idx + 1}. {opt.label}
                    </button>
                  ))}
                </div>
                {(!current.options || current.options.length === 0) && (
                  <form
                    className="mt-2 flex gap-2 pl-4"
                    onSubmit={(e) => {
                      e.preventDefault();
                      if (customAnswer.trim() && !answerMut.isPending) {
                        answerMut.mutate({ slug: current.slug, answer: customAnswer.trim() });
                      }
                    }}
                  >
                    <input
                      value={customAnswer}
                      onChange={(e) => setCustomAnswer(e.target.value)}
                      placeholder="Type your answer..."
                      aria-label={`Answer: ${current.title}`}
                      className="min-w-0 flex-1 border border-border-strong bg-bg px-2 py-1 font-mono text-[12px] text-fg outline-none focus:border-fg"
                    />
                    <Button
                      size="sm"
                      variant="primary"
                      type="submit"
                      disabled={!customAnswer.trim() || answerMut.isPending}
                    >
                      Answer
                    </Button>
                  </form>
                )}
              </div>
            )}

            {!current && answeredCount > 0 && (
              <div>
                <span className="text-fg">●</span> That's everything. I'll take it from here.
              </div>
            )}

            <div ref={endRef} />
          </div>
        </div>
      )}

      <Composer boardId={boardId} running={!!status?.running} />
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
  const nextAgent: DirectorAgent = agent === "claude" ? "agy" : "claude";
  const label = agent === "agy" ? "Antigravity" : "Claude Code";

  return (
    <button
      type="button"
      onClick={() => mut.mutate(nextAgent)}
      disabled={!statusQ.data || mut.isPending}
      aria-label="Change who drives the director"
      className="border border-border-strong bg-transparent px-2 py-[3px] font-mono text-[12px] text-fg hover:bg-surface-2 disabled:opacity-50"
    >
      {label} ▾
    </button>
  );
}

function DirectorTerminal({ boardId, running }: { boardId: number; running: boolean }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  if (!running) {
    return (
      <p className="flex-1 p-5 font-mono text-[13px] text-fg-muted">
        The director is off. Start it to see Antigravity's terminal.
      </p>
    );
  }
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

function collectActions(status?: DirectorStatus): { id: string; cmd: string; arg: string }[] {
  const out: { id: string; cmd: string; arg: string }[] = [];
  for (const w of status?.workers ?? []) {
    out.push({
      id: `w-${w.session_id}`,
      cmd: "kanban session",
      arg: `${w.slug} (${w.status})`,
    });
  }
  for (const j of status?.jobs ?? []) {
    out.push({
      id: `j-${j.id}`,
      cmd: "kanban job",
      arg: `${j.name || j.command} (${j.state})`,
    });
  }
  return out;
}

const NOTICE = /^<([a-z][a-z0-9_-]*)>[\s\S]*<\/\1>$/;
function visible(turns: Turn[]): Turn[] {
  return turns.filter((t) => t.text.trim() && !(t.role === "user" && NOTICE.test(t.text.trim())));
}

function Composer({ boardId, running }: { boardId: number; running: boolean }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const [text, setText] = useState("");
  const mut = useMutation({
    mutationFn: (t: string) => api.sendDirector(boardId, t),
    onSuccess: () => {
      setText("");
      qc.invalidateQueries({ queryKey: queryKeys.directorLog(boardId) });
    },
    onError: (e) => push("error", String(e)),
  });
  const send = () => {
    if (text.trim() && !mut.isPending) mut.mutate(text.trim());
  };
  return (
    <div className="mx-4 mb-4 flex gap-2 border border-border-strong px-3 py-2 focus-within:border-fg">
      <span className="font-mono text-fg-dim">&gt;</span>
      <textarea
        className="w-full resize-none bg-transparent font-mono text-[13px] text-fg outline-none placeholder:text-fg-dim disabled:opacity-50"
        rows={1}
        placeholder={running ? "Talk to the director" : "Start the director to talk to it"}
        disabled={!running}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            send();
          }
        }}
        aria-label="Talk to the director"
      />
    </div>
  );
}
