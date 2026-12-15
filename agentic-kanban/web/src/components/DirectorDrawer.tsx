import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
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
import { MARKDOWN_COMPONENTS } from "./markdownComponents";
import { PtyTerminal } from "./PtyTerminal";

// How often the open drawer refreshes. The director answers in seconds to
// minutes, so a few seconds is live enough without a stream of its own.
const POLL_MS = 4000;
const LOG_TURNS = 30;
// The director counts as working while its conversation changed this
// recently; otherwise it's waiting for the board to change.
const WORKING_MS = 20_000;

// useInbox is the board's unanswered questions. The header polls it slowly
// for its badge; the open drawer polls it faster.
export function useInbox(boardId: number, fast = false) {
  return useQuery({
    queryKey: queryKeys.inbox(boardId),
    queryFn: () => api.inbox(boardId),
    enabled: boardId > 0,
    refetchInterval: fast ? POLL_MS : 15_000,
    retry: false,
  });
}

// DirectorDrawer shows a board's director in a drawer, for the board view.
export function DirectorDrawer({ boardId, onClose }: { boardId: number; onClose: () => void }) {
  return (
    <Drawer open onClose={onClose} title="Director">
      <DirectorPanel boardId={boardId} />
    </Drawer>
  );
}

// DirectorPanel is where the user works with a board's director: its
// questions first, then the conversation, with no terminal in the way. The
// studio shows it as a pane; the board view in a drawer.
export function DirectorPanel({ boardId }: { boardId: number }) {
  const inboxQ = useInbox(boardId, true);
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    refetchInterval: POLL_MS,
  });
  const logQ = useQuery({
    queryKey: queryKeys.directorLog(boardId),
    queryFn: () => api.directorLog(boardId, LOG_TURNS),
    refetchInterval: POLL_MS,
    retry: false,
  });
  const inbox = inboxQ.data ?? [];
  const status = statusQ.data;

  return (
    <>
      <DirectorControls boardId={boardId} status={status} />
      <Running status={status} />
      {status && !status.brief && (
        <p className="border-b border-border bg-warning-bg px-3 py-2 text-xs">
          This project has no brief yet (<code>.board/director.md</code>). The director drafts one
          and asks you to check it.
        </p>
      )}
      {inbox.length > 0 && (
        // Pinned above the conversation, which scrolls to its newest
        // message: the questions are why the user opened the director.
        <section
          className="max-h-[45%] shrink-0 overflow-y-auto border-b border-border p-3"
          aria-label="Needs you"
        >
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-fg-muted">
            Needs you · {inbox.length}
          </h3>
          <ul className="flex flex-col gap-3">
            {inbox.map((q, i) => (
              <Question key={q.slug} boardId={boardId} item={q} keys={i === 0} />
            ))}
          </ul>
        </section>
      )}
      {status?.agent === "agy" ? (
        // Antigravity's conversation isn't a file we read, so show its
        // terminal.
        <DirectorTerminal boardId={boardId} running={!!status.running} />
      ) : (
        <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
          <Conversation turns={logQ.data} error={logQ.isError} running={!!statusQ.data?.running} />
        </div>
      )}
      <Composer boardId={boardId} running={!!statusQ.data?.running} />
    </>
  );
}

const AGENTS: { id: DirectorAgent; label: string }[] = [
  { id: "claude", label: "Claude Code" },
  { id: "agy", label: "Antigravity" },
];

// DirectorAgentSwitch picks the agent the director runs on. Switching
// restarts a running director on the other agent, which picks up from the
// board's files.
export function DirectorAgentSwitch({ boardId }: { boardId: number }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    refetchInterval: POLL_MS,
  });
  const mut = useMutation({
    mutationFn: (agent: DirectorAgent) => api.setDirectorAgent(boardId, agent),
    onSuccess: (s) => qc.setQueryData(queryKeys.director(boardId), s),
    onError: (e) => push("error", String(e)),
  });
  const agent = mut.isPending ? mut.variables : (statusQ.data?.agent ?? "claude");
  return (
    <select
      aria-label="Director runs on"
      className="h-7 min-w-0 cursor-pointer rounded bg-surface px-2 text-xs disabled:opacity-60"
      value={agent}
      disabled={!statusQ.data || mut.isPending}
      onChange={(e) => mut.mutate(e.target.value as DirectorAgent)}
    >
      {AGENTS.map((a) => (
        <option key={a.id} value={a.id}>
          {a.label}
        </option>
      ))}
    </select>
  );
}

function DirectorTerminal({ boardId, running }: { boardId: number; running: boolean }) {
  const [host, setHost] = useState<HTMLDivElement | null>(null);
  if (!running) {
    return (
      <p className="flex-1 p-3 text-sm text-fg-muted">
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

function DirectorControls({ boardId, status }: { boardId: number; status?: DirectorStatus }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const mut = useMutation({
    mutationFn: (action: "start" | "pause" | "stop") =>
      action === "start"
        ? api.startDirector(boardId)
        : api.stopDirector(boardId, action === "pause"),
    onSuccess: (s) => qc.setQueryData(queryKeys.director(boardId), s),
    onError: (e) => push("error", String(e)),
  });
  const now = useNow();
  const idleMs = status?.last_active ? now - Date.parse(status.last_active) : Infinity;
  // Start sets enabled only once the agent is up, so an enabled director
  // that isn't running (and isn't paused) has exited on its own.
  const crashed = !!status && status.enabled && !status.running && !status.paused;
  const state = !status
    ? "…"
    : status.running
      ? idleMs < WORKING_MS
        ? "working"
        : "waiting for the board"
      : status.paused
        ? "paused"
        : crashed
          ? "stopped unexpectedly"
          : "off";
  const dot = status?.running
    ? idleMs < WORKING_MS
      ? "bg-success animate-pulse"
      : "bg-success"
    : status?.paused
      ? "bg-warning"
      : crashed
        ? "bg-danger"
        : "bg-fg-muted";
  const workers = status?.workers?.length ?? 0;
  return (
    <div className="flex items-center gap-2 border-b border-border px-3 py-2 text-sm">
      <span aria-hidden className={`h-2 w-2 rounded-full ${dot}`} />
      <span className={crashed ? "text-danger" : "text-fg-muted"}>{state}</span>
      {status?.running && idleMs >= WORKING_MS && Number.isFinite(idleMs) && (
        <span className="text-xs text-fg-muted">· active {ago(idleMs)} ago</span>
      )}
      {status?.limits && (
        <span
          className="text-xs text-fg-muted"
          title="Workers running, of the board's limit (director.max_sessions in board.json)"
        >
          · {workers}/{status.limits.max_sessions ?? "?"} workers
        </span>
      )}
      <div className="ml-auto flex gap-1">
        {status?.running ? (
          <>
            <Button size="sm" onClick={() => mut.mutate("pause")} disabled={mut.isPending}>
              pause
            </Button>
            <Button
              size="sm"
              variant="danger"
              onClick={() => mut.mutate("stop")}
              disabled={mut.isPending}
              title="Stop and turn the director off for this board"
            >
              stop
            </Button>
          </>
        ) : (
          <Button
            size="sm"
            variant="primary"
            onClick={() => mut.mutate("start")}
            pending={mut.isPending}
            idleLabel={status?.paused ? "resume" : crashed ? "restart" : "start"}
            pendingLabel="starting…"
          />
        )}
      </div>
    </div>
  );
}

// Running lists what the director has going: its workers and the board's
// unfinished jobs.
function Running({ status }: { status?: DirectorStatus }) {
  const now = useNow();
  const workers = status?.workers ?? [];
  const jobs = status?.jobs ?? [];
  if (workers.length === 0 && jobs.length === 0) return null;
  return (
    <ul
      className="flex flex-col gap-0.5 border-b border-border px-3 py-2 text-xs"
      aria-label="Running"
    >
      {workers.map((w) => (
        <li key={`s${w.session_id}`} className="flex items-baseline gap-2">
          <span className="shrink-0 text-fg-muted">worker {w.session_id}</span>
          <span className="min-w-0 flex-1 truncate" title={w.slug}>
            {w.title || w.slug}
          </span>
          <span
            className={
              w.status === "awaiting_perm" || w.status === "error"
                ? "shrink-0 font-medium text-danger"
                : "shrink-0 text-fg-muted"
            }
          >
            {WORKER_STATUS[w.status] ?? w.status}
          </span>
        </li>
      ))}
      {jobs.map((j) => (
        <li key={`j${j.id}`} className="flex items-baseline gap-2">
          <span className="shrink-0 text-fg-muted">job {j.id}</span>
          <span className="min-w-0 flex-1 truncate font-mono" title={j.command}>
            {j.name || j.command}
          </span>
          <span
            className={j.stalled ? "shrink-0 font-medium text-danger" : "shrink-0 text-fg-muted"}
          >
            {j.state === "running"
              ? `${j.stalled ? "stalled" : "running"}${j.started_at ? ` ${ago(now - Date.parse(j.started_at))}` : ""}`
              : `queued${j.position ? ` #${j.position + 1}` : ""}${j.resource ? ` on ${j.resource}` : ""}`}
          </span>
        </li>
      ))}
    </ul>
  );
}

const WORKER_STATUS: Record<string, string> = {
  working: "working",
  idle: "finished its turn",
  awaiting_perm: "waiting for permission",
  starting: "starting",
  error: "failed",
};

// useNow is the time, refreshed every few seconds, for "ago" labels.
function useNow(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), POLL_MS);
    return () => clearInterval(t);
  }, []);
  return now;
}

// ago is a short duration: 40s, 5m, 2h, 3d.
function ago(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.round(s / 60)}m`;
  if (s < 86400) return `${Math.round(s / 3600)}h`;
  return `${Math.round(s / 86400)}d`;
}

function Question({ boardId, item, keys }: { boardId: number; item: InboxItem; keys: boolean }) {
  const qc = useQueryClient();
  const { push } = useToast();
  const [text, setText] = useState("");
  const mut = useMutation({
    mutationFn: (answer: string) => api.answerQuestion(boardId, item.slug, answer),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.inbox(boardId) });
      push("success", "Answered. The director picks it up next.");
    },
    onError: (e) => push("error", String(e)),
  });
  // Number keys pick the first question's options, outside text fields.
  useEffect(() => {
    if (!keys || !item.options?.length) return;
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (e.metaKey || e.ctrlKey || e.altKey || el?.closest("input, textarea, [contenteditable]"))
        return;
      const i = Number(e.key) - 1;
      const opt = item.options?.[i];
      if (opt !== undefined && !mut.isPending) {
        e.preventDefault();
        mut.mutate(opt);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [keys, item.options, mut]);
  return (
    <li className="rounded border border-accent-700/40 bg-surface p-2 text-sm">
      <div className="mb-1 flex items-baseline justify-between gap-2">
        <span className="truncate font-medium">{item.title}</span>
        <span className="shrink-0 text-xs text-fg-muted">{item.column}</span>
      </div>
      <div className="mb-2 text-fg">
        <ReactMarkdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
          {item.question}
        </ReactMarkdown>
      </div>
      {item.options && item.options.length > 0 && (
        <div className="mb-2 flex flex-wrap gap-1">
          {item.options.map((o, i) => (
            // The director puts its recommendation first.
            <Button
              key={o}
              size="sm"
              variant={i === 0 ? "primary" : undefined}
              onClick={() => mut.mutate(o)}
              disabled={mut.isPending}
              title={`${i === 0 ? "The director's recommendation. " : ""}${keys && i < 9 ? `Press ${i + 1}` : ""}`}
            >
              {keys && i < 9 && <span className="mr-1 opacity-60">{i + 1}</span>}
              {o}
            </Button>
          ))}
        </div>
      )}
      <form
        className="flex gap-1"
        onSubmit={(e) => {
          e.preventDefault();
          if (text.trim()) mut.mutate(text.trim());
        }}
      >
        <input
          className="min-w-0 flex-1 rounded border border-border bg-bg px-2 py-0.5 text-sm"
          placeholder={item.options?.length ? "or answer in your own words" : "your answer"}
          value={text}
          onChange={(e) => setText(e.target.value)}
          aria-label={`Answer: ${item.title}`}
        />
        <Button
          size="sm"
          variant="primary"
          type="submit"
          disabled={!text.trim() || mut.isPending}
          pending={mut.isPending}
          idleLabel="answer"
          pendingLabel="…"
        />
      </form>
    </li>
  );
}

// visible drops the turns that are plumbing rather than conversation: the
// harness's notices (background tasks finishing, reminders) arrive as user
// turns wrapped whole in a tag such as <task-notification>…</task-notification>.
const NOTICE = /^<([a-z][a-z0-9_-]*)>[\s\S]*<\/\1>$/;
function visible(turns: Turn[]): Turn[] {
  return turns.filter((t) => t.text.trim() && !(t.role === "user" && NOTICE.test(t.text.trim())));
}

function Conversation({
  turns,
  error,
  running,
}: {
  turns?: Turn[];
  error: boolean;
  running: boolean;
}) {
  const endRef = useRef<HTMLDivElement | null>(null);
  const shown = visible(turns ?? []);
  const last = shown.at(-1)?.text;
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: "end" });
  }, [last]);

  if (shown.length === 0) {
    return (
      <p className="p-3 text-sm text-fg-muted">
        {error || !running
          ? "No conversation yet. Start the director, or tell it what to work on below."
          : "The director is reading the board…"}
      </p>
    );
  }
  return (
    <ol className="flex flex-col gap-2 p-3" aria-label="Conversation">
      {shown.map((t, i) => (
        <li
          // The log is a window onto an append-only conversation.
          // oxlint-disable-next-line react/no-array-index-key
          key={i}
          className={
            t.role === "assistant"
              ? "mr-6 rounded bg-surface p-2 text-sm"
              : "ml-6 rounded bg-accent-700/15 p-2 text-sm"
          }
        >
          <ReactMarkdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
            {t.text}
          </ReactMarkdown>
        </li>
      ))}
      <div ref={endRef} />
    </ol>
  );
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
    if (text.trim()) mut.mutate(text.trim());
  };
  return (
    <form
      className="flex gap-2 border-t border-border p-3"
      onSubmit={(e) => {
        e.preventDefault();
        send();
      }}
    >
      <textarea
        className="min-h-[2.5rem] min-w-0 flex-1 resize-y rounded border border-border bg-bg px-2 py-1 text-sm"
        rows={2}
        placeholder={
          running
            ? "Direction for the director, e.g. make the coast moodier this week"
            : "Start the director to talk to it"
        }
        disabled={!running}
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.shiftKey) {
            e.preventDefault();
            send();
          }
        }}
        aria-label="Message the director"
      />
      <Button
        variant="primary"
        type="submit"
        disabled={!running || !text.trim() || mut.isPending}
        pending={mut.isPending}
        idleLabel="send"
        pendingLabel="sending…"
      />
    </form>
  );
}
