import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { api, type DirectorStatus, type InboxItem, type Turn } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { Drawer } from "./Modal";
import { MARKDOWN_COMPONENTS } from "./markdownComponents";

// How often the open drawer refreshes. The director answers in seconds to
// minutes, so a few seconds is live enough without a stream of its own.
const POLL_MS = 4000;
const LOG_TURNS = 30;

// useInbox is the board's unanswered questions. The header polls it slowly
// for its badge; the open drawer polls it faster.
export function useInbox(boardId: number, fast = false) {
  return useQuery({
    queryKey: queryKeys.inbox(boardId),
    queryFn: () => api.inbox(boardId),
    refetchInterval: fast ? POLL_MS : 15_000,
    retry: false,
  });
}

// DirectorDrawer is where the user works with a board's director: its
// questions first, then the conversation, with no terminal in the way.
export function DirectorDrawer({ boardId, onClose }: { boardId: number; onClose: () => void }) {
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

  return (
    <Drawer open onClose={onClose} title="Director">
      <DirectorControls boardId={boardId} status={statusQ.data} />
      {inbox.length > 0 && (
        // Pinned above the conversation, which scrolls to its newest
        // message: the questions are why the user opened the drawer.
        <section
          className="max-h-[45%] shrink-0 overflow-y-auto border-b border-border p-3"
          aria-label="Needs you"
        >
          <h3 className="mb-2 text-xs font-semibold uppercase tracking-wide text-fg-muted">
            Needs you · {inbox.length}
          </h3>
          <ul className="flex flex-col gap-3">
            {inbox.map((q) => (
              <Question key={q.slug} boardId={boardId} item={q} />
            ))}
          </ul>
        </section>
      )}
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">
        <Conversation turns={logQ.data} error={logQ.isError} running={!!statusQ.data?.running} />
      </div>
      <Composer boardId={boardId} running={!!statusQ.data?.running} />
    </Drawer>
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
  const state = !status
    ? "…"
    : status.running
      ? "running"
      : status.paused
        ? "paused"
        : status.enabled
          ? "starting"
          : "off";
  const dot =
    state === "running" ? "bg-success" : state === "paused" ? "bg-warning" : "bg-fg-muted";
  return (
    <div className="flex items-center gap-2 border-b border-border px-3 py-2 text-sm">
      <span aria-hidden className={`h-2 w-2 rounded-full ${dot}`} />
      <span className="text-fg-muted">{state}</span>
      {status?.limits && (
        <span className="text-xs text-fg-muted">
          · {status.limits.max_sessions ?? "?"} workers, {status.limits.max_jobs_per_hour ?? "?"}{" "}
          jobs/h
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
            idleLabel={status?.paused ? "resume" : "start"}
            pendingLabel="starting…"
          />
        )}
      </div>
    </div>
  );
}

function Question({ boardId, item }: { boardId: number; item: InboxItem }) {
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
          {item.options.map((o) => (
            <Button key={o} size="sm" onClick={() => mut.mutate(o)} disabled={mut.isPending}>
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
// turns wrapped in tags.
function visible(turns: Turn[]): Turn[] {
  return turns.filter(
    (t) => t.text.trim() && !(t.role === "user" && t.text.trimStart().startsWith("<")),
  );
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
