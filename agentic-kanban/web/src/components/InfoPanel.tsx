import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useEffect, useRef, useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  api,
  formatApiError,
  PR_STATE_COLOR,
  type PRDetail,
  type PRReviewDecision,
  type PRState,
  type Session,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useCopyFeedback } from "@/hooks/useCopyFeedback";
import { sessionStore, ticketStore, useTicket } from "@/store";
import { forwardedPortUrl } from "@/forwardedPort";
import { MARKDOWN_COMPONENTS } from "./markdownComponents";
import { StillsSection } from "./StillsSection";
import { ignoreNotFound } from "./studioHelpers";
import { DEFAULT_LABEL_TAXONOMY } from "./studio/boardFilter";
import { latestNotes, sessionIsLive, shortTime, statusText } from "./studio/ticketPane";
import { STATUS_LABEL } from "./Ticket";

export function InfoPanel({
  ticketId,
  boardId,
  session,
  columnName,
  asking = false,
  directorBoardId,
  initialLabOpen = false,
  studioMode = false,
}: {
  ticketId: number;
  boardId: number;
  session: Session | null;
  columnName?: string;
  asking?: boolean;
  directorBoardId?: number;
  initialLabOpen?: boolean;
  studioMode?: boolean;
}) {
  const ticket = useTicket(ticketId);
  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, ticket?.slug ?? ""),
    queryFn: () => ignoreNotFound(() => api.getFileTicket(boardId, ticket!.slug), null),
    enabled: Boolean(ticket?.slug),
    retry: false,
    refetchInterval: 5000,
  });
  const portsQ = useQuery({
    queryKey: queryKeys.ports(session?.id ?? 0),
    queryFn: () => api.listPorts(session!.id),
    enabled: session != null,
    refetchInterval: session && sessionIsLive(session.status) ? 2000 : false,
  });
  const labsQ = useQuery({
    queryKey: queryKeys.labs(boardId),
    queryFn: () => ignoreNotFound(() => api.listLabs(boardId), []),
    retry: false,
  });

  const fileTicket = fileQ.data ?? null;
  const ports = portsQ.data ?? [];
  const labs = labsQ.data ?? [];
  const openQuestion =
    fileTicket?.needs_user && !fileTicket.needs_user.answer
      ? fileTicket.needs_user.question
      : undefined;
  const statusDisplay = statusText(
    openQuestion,
    session?.status,
    columnName,
    session?.worktree_cleaned_at != null,
  );
  const notes = latestNotes(fileTicket?.notes, 3);
  const body = (fileTicket?.body?.trim() ? fileTicket.body : (ticket?.body ?? "")).trim();
  const reporter = (fileTicket?.reporter ?? ticket?.reporter ?? "").trim();
  const labels = fileTicket?.labels ?? ticket?.labels ?? [];
  const headingTone = studioMode ? "text-accent-500" : "text-fg-muted";

  return (
    <div className="flex h-full flex-col gap-3.5 overflow-y-auto px-5 py-4 text-sm [scrollbar-gutter:stable]">
      {ticket && ticket.slug && (
        <StillsSection
          boardId={boardId}
          slug={ticket.slug}
          asking={asking}
          directorBoardId={directorBoardId}
          labs={labs}
          sessionId={session && sessionIsLive(session.status) ? session.id : undefined}
          initialLabOpen={initialLabOpen}
        />
      )}

      <div className="mt-1.5 grid max-w-[920px] grid-cols-1 gap-5 sm:grid-cols-2">
        <div>
          <h2
            className={`mb-2 font-mono text-[12px] font-medium uppercase tracking-[0.08em] ${headingTone}`}
          >
            Status
          </h2>
          <div className="text-fg">{statusDisplay}</div>
          <div className="mt-2 font-mono text-[11px] font-medium uppercase tracking-[0.08em] text-fg-dim">
            Reporter
          </div>
          <div data-ticket-reporter className="text-fg-soft">
            {reporter || "unknown"}
          </div>
        </div>
        <div>
          <h2
            className={`mb-2 font-mono text-[12px] font-medium uppercase tracking-[0.08em] ${headingTone}`}
          >
            What changed
          </h2>
          {notes.length === 0 ? (
            <div className="text-fg-dim">
              {fileQ.isLoading && ticket?.slug ? "Loading…" : "No notes yet"}
            </div>
          ) : (
            <div className="flex flex-col gap-2.5">
              {notes.map((n) => (
                <div key={`${n.at}-${n.author}-${n.text}`} className="flex flex-col gap-0.5">
                  <div className="font-mono text-[11px] font-medium tracking-[0.04em] text-fg-dim">
                    {n.author} · {shortTime(n.at)}
                  </div>
                  <div className="whitespace-pre-wrap break-words leading-[1.55] text-fg-soft">
                    {n.text.trim()}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>

      <div className="mt-1 max-w-[920px]">
        <DescriptionSection ticketId={ticketId} body={body} headingTone={headingTone} />
      </div>

      {ticket?.slug && (
        <div className="max-w-[920px]">
          <LabelsSection
            boardId={boardId}
            ticketId={ticketId}
            slug={ticket.slug}
            labels={labels}
            editable={fileTicket !== null}
            headingTone={headingTone}
          />
        </div>
      )}

      {session && (
        <div className="mt-2 flex flex-col gap-4 border-t border-border pt-4">
          <Section title="Session" headingTone={headingTone}>
            <Row
              label="Status"
              value={
                <StatusValue
                  status={session.status}
                  cleanedUp={session.worktree_cleaned_at != null}
                />
              }
            />
            <Row label="Session ID" value={<Mono>{session.id}</Mono>} />
            {session.claude_session_id && (
              <Row label="Claude session" value={<Copyable text={session.claude_session_id} />} />
            )}
            <Row label="Started" value={formatTime(session.started_at)} />
            {session.stopped_at != null && (
              <Row label="Stopped" value={formatTime(session.stopped_at)} />
            )}
          </Section>

          <Section title="Workspace" headingTone={headingTone}>
            <BranchRow session={session} />
            <Row label="Worktree" value={<Copyable text={session.worktree_path} />} />
          </Section>

          {session.pr_number != null && session.pr_url && (
            <PRSection session={session} headingTone={headingTone} />
          )}

          {ports.length > 0 && (
            <Section title="Ports" headingTone={headingTone}>
              <ul className="flex flex-col gap-1">
                {ports.map((p) => (
                  <li
                    key={p.id}
                    className="flex items-center justify-between border border-border bg-surface px-2.5 py-1.5"
                  >
                    <div>
                      <div className="font-medium">{p.label}</div>
                      <div className="font-mono text-xs text-fg-muted">
                        container :{p.container_port} → host :{p.host_port}
                      </div>
                    </div>
                    {p.proxy_active ? (
                      <a
                        className="font-mono text-xs text-fg underline"
                        href={forwardedPortUrl(p.host_port)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        open ↗
                      </a>
                    ) : (
                      <span className="font-mono text-xs text-fg-muted">inactive</span>
                    )}
                  </li>
                ))}
              </ul>
            </Section>
          )}
        </div>
      )}
    </div>
  );
}

function LabelsSection({
  boardId,
  ticketId,
  slug,
  labels,
  editable,
  headingTone,
}: {
  boardId: number;
  ticketId: number;
  slug: string;
  labels: string[];
  editable: boolean;
  headingTone: string;
}) {
  const qc = useQueryClient();
  const [draft, setDraft] = useState("");
  const saveMut = useMutation({
    mutationFn: (next: string[]) => api.setFileLabels(boardId, slug, next),
    onSuccess: (updated) => {
      qc.setQueryData(queryKeys.fileTicket(boardId, slug), updated);
      const cur = ticketStore.get(ticketId);
      if (cur) {
        ticketStore.set(ticketId, {
          ...cur,
          labels: updated.labels ?? [],
          reporter: updated.reporter || cur.reporter,
        });
      }
    },
  });
  const add = (raw: string) => {
    const value = raw.trim();
    if (!value || labels.some((l) => l.toLowerCase() === value.toLowerCase())) return;
    saveMut.mutate([...labels, value]);
    setDraft("");
  };
  const remove = (label: string) => saveMut.mutate(labels.filter((l) => l !== label));
  const suggestions = DEFAULT_LABEL_TAXONOMY.filter(
    (l) => !labels.some((have) => have.toLowerCase() === l),
  );
  return (
    <Section title="Labels" headingTone={headingTone}>
      <div className="flex flex-wrap items-center gap-1.5" data-ticket-labels>
        {labels.length === 0 && <span className="text-fg-dim">No labels yet.</span>}
        {labels.map((label) => (
          <span
            key={label}
            data-ticket-label={label}
            className="inline-flex items-center gap-1 border border-border-strong px-1.5 py-0.5 font-mono text-[11px] uppercase tracking-[0.04em] text-fg-muted"
          >
            {label}
            {editable && (
              <button
                type="button"
                aria-label={`Remove label ${label}`}
                title={`Remove ${label}`}
                disabled={saveMut.isPending}
                onClick={() => remove(label)}
                className="text-fg-dim hover:text-danger disabled:opacity-50"
              >
                ×
              </button>
            )}
          </span>
        ))}
      </div>
      {editable && (
        <div className="mt-2 flex flex-wrap items-center gap-1.5">
          <input
            aria-label="Add label"
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                add(draft);
              }
            }}
            disabled={saveMut.isPending}
            placeholder="add label…"
            className="h-7 w-32 border border-border-strong bg-surface px-2 font-mono text-[12px] text-fg outline-none focus:border-accent-500"
          />
          <button
            type="button"
            disabled={saveMut.isPending || draft.trim() === ""}
            onClick={() => add(draft)}
            className="h-7 border border-border-strong px-2 font-mono text-[11px] uppercase text-fg-muted hover:border-accent-500 hover:text-fg disabled:opacity-50"
          >
            Add
          </button>
          {suggestions.map((label) => (
            <button
              key={label}
              type="button"
              disabled={saveMut.isPending}
              onClick={() => add(label)}
              className="h-7 border border-dashed border-border px-2 font-mono text-[11px] uppercase text-fg-dim hover:border-accent-500 hover:text-fg disabled:opacity-50"
            >
              + {label}
            </button>
          ))}
        </div>
      )}
    </Section>
  );
}

function DescriptionSection({
  ticketId,
  body,
  headingTone,
}: {
  ticketId: number;
  body: string;
  headingTone: string;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(body);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const saveMut = useMutation({
    mutationFn: (next: string) => api.updateTicket(ticketId, { body: next }),
    onSuccess: (updated) => {
      ticketStore.set(updated.id, updated);
      setEditing(false);
    },
  });

  useEffect(() => {
    if (!editing) return;
    requestAnimationFrame(() => {
      const el = textareaRef.current;
      if (!el) return;
      el.focus();
      el.setSelectionRange(el.value.length, el.value.length);
      autosize(el);
    });
  }, [editing]);

  const startEditing = () => {
    setDraft(body);
    setEditing(true);
  };

  const submit = () => {
    if (draft === body) {
      setEditing(false);
      return;
    }
    saveMut.mutate(draft);
  };

  return (
    <Section
      title="Description"
      headingTone={headingTone}
      action={
        <div className="flex items-center gap-2">
          {!editing && (
            <button
              type="button"
              onClick={startEditing}
              title="edit description"
              className="shrink-0 text-xs text-fg-muted hover:text-fg"
            >
              ✎
            </button>
          )}
          {body && <CopyButton text={body} label="copy description" />}
        </div>
      }
    >
      {editing ? (
        <div className="flex flex-col gap-1">
          <textarea
            ref={textareaRef}
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              autosize(e.currentTarget);
            }}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                setEditing(false);
              } else if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                submit();
              }
            }}
            onBlur={submit}
            disabled={saveMut.isPending}
            placeholder="Add a summary…"
            className="min-h-[6rem] w-full resize-none border border-border-strong bg-surface px-2 py-1 text-fg outline-none focus:border-fg"
          />
          <p className="text-xs text-fg-muted">⌘/Ctrl + Enter to save · Esc to cancel</p>
        </div>
      ) : body ? (
        <div className="break-words leading-[1.55] text-fg-soft">
          <ReactMarkdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
            {body}
          </ReactMarkdown>
        </div>
      ) : (
        <Muted>Not started yet.</Muted>
      )}
    </Section>
  );
}

function autosize(el: HTMLTextAreaElement) {
  el.style.height = "auto";
  el.style.height = `${el.scrollHeight}px`;
}

// BranchRow shows the session's tracked git branch and lets the user re-point
// it at a different branch. This is a metadata re-point (sessions.branch_name),
// not a git rename: when a session pivots onto a new branch, saving that branch
// here makes the GitHub poller re-associate the ticket with the new branch's PR
// (and its events) on its next tick. The backend clears the cached PR fields so
// the stale PR section disappears immediately. Mirrors DescriptionSection's
// inline-edit affordance.
function BranchRow({ session }: { session: Session }) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(session.branch_name);
  const inputRef = useRef<HTMLInputElement | null>(null);

  const saveMut = useMutation({
    mutationFn: (next: string) => api.repointSessionBranch(session.id, next),
    onSuccess: (updated) => {
      sessionStore.set(updated.id, updated);
      setEditing(false);
    },
  });

  useEffect(() => {
    if (!editing) return;
    requestAnimationFrame(() => {
      const el = inputRef.current;
      if (!el) return;
      el.focus();
      el.select();
    });
  }, [editing]);

  const startEditing = () => {
    setDraft(session.branch_name);
    setEditing(true);
  };

  const submit = () => {
    const next = draft.trim();
    if (next === "" || next === session.branch_name) {
      setEditing(false);
      return;
    }
    saveMut.mutate(next);
  };

  if (editing) {
    return (
      <div className="flex items-baseline gap-3">
        <span className="w-24 shrink-0 text-xs text-fg-muted">Branch</span>
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <input
            ref={inputRef}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                e.preventDefault();
                setEditing(false);
              } else if (e.key === "Enter") {
                e.preventDefault();
                submit();
              }
            }}
            onBlur={submit}
            disabled={saveMut.isPending}
            spellCheck={false}
            className="w-full rounded bg-surface px-2 py-1 font-mono text-xs outline-none ring-1 ring-border focus:ring-accent-500"
          />
          {saveMut.isError ? (
            <p className="text-xs text-danger">{formatApiError(saveMut.error)}</p>
          ) : (
            <p className="text-xs text-fg-muted">Enter to save · Esc to cancel</p>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex items-baseline gap-3">
      <span className="w-24 shrink-0 text-xs text-fg-muted">Branch</span>
      <span className="flex min-w-0 flex-1 items-baseline gap-2">
        {session.branch_name ? <Copyable text={session.branch_name} /> : <Muted>none</Muted>}
        {session.branch_name && (
          <button
            type="button"
            onClick={startEditing}
            title="re-point branch"
            className="shrink-0 text-xs text-fg-muted hover:text-accent-500"
          >
            ✎
          </button>
        )}
      </span>
    </div>
  );
}

function Section({
  title,
  children,
  action,
  headingTone = "text-fg-muted",
}: {
  title: string;
  children: ReactNode;
  action?: ReactNode;
  headingTone?: string;
}) {
  return (
    <section>
      <div className="mb-2 flex items-center justify-between gap-2">
        <h3
          className={`font-mono text-[12px] font-medium uppercase tracking-[0.08em] ${headingTone}`}
        >
          {title}
        </h3>
        {action}
      </div>
      <div className="flex flex-col gap-1">{children}</div>
    </section>
  );
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const { copied, markCopied } = useCopyFeedback(1200);
  const onCopy = () => {
    navigator.clipboard.writeText(text);
    markCopied();
  };
  return (
    <button
      type="button"
      onClick={onCopy}
      title={copied ? "copied" : label}
      className="shrink-0 text-xs text-fg-muted hover:text-accent-500"
    >
      {copied ? "✓" : "⧉"}
    </button>
  );
}

function Row({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex items-baseline gap-3">
      <span className="w-24 shrink-0 text-xs text-fg-muted">{label}</span>
      <span className="min-w-0 flex-1 break-all">{value}</span>
    </div>
  );
}

function Mono({ children }: { children: ReactNode }) {
  return <span className="font-mono text-xs">{children}</span>;
}

function Muted({ children }: { children: ReactNode }) {
  return <span className="text-fg-muted">{children}</span>;
}

function StatusValue({ status, cleanedUp = false }: { status: string; cleanedUp?: boolean }) {
  if (cleanedUp) return <span className="text-fg-muted">cleaned up</span>;
  const color =
    status === "running"
      ? "text-success"
      : status === "starting" || status === "stopping"
        ? "text-warning"
        : status === "error"
          ? "text-danger"
          : "text-fg-muted";
  return <span className={color}>{STATUS_LABEL[status] ?? status}</span>;
}

function Copyable({ text, display }: { text: string; display?: string }) {
  const { copied, markCopied } = useCopyFeedback(1200);
  const onCopy = () => {
    navigator.clipboard.writeText(text);
    markCopied();
  };
  return (
    <button
      type="button"
      onClick={onCopy}
      title={copied ? "copied" : "click to copy"}
      className="group inline-flex items-center gap-1 text-left font-mono text-xs hover:text-accent-500"
    >
      <span>{display ?? text}</span>
      <span className="text-fg-muted opacity-0 transition-opacity group-hover:opacity-100">
        {copied ? "✓" : "⧉"}
      </span>
    </button>
  );
}

function PRSection({
  session,
  headingTone = "text-fg-muted",
}: {
  session: Session;
  headingTone?: string;
}) {
  const detailQ = useQuery({
    queryKey: queryKeys.prDetail(session.id),
    queryFn: () => api.prDetail(session.id),
    enabled: session.pr_number != null,
    staleTime: 30_000,
    refetchInterval: session.status === "running" ? 60_000 : false,
    retry: false,
  });
  const detail = detailQ.data;

  return (
    <Section title="Pull request" headingTone={headingTone}>
      <Row
        label="PR"
        value={
          <div className="flex min-w-0 items-baseline gap-2">
            <a
              href={session.pr_url}
              target="_blank"
              rel="noreferrer"
              className={`min-w-0 truncate hover:underline ${
                session.pr_state
                  ? (PR_STATE_COLOR[session.pr_state as PRState] ?? "text-fg-muted")
                  : "text-fg-muted"
              }`}
              title={session.pr_title ?? ""}
            >
              #{session.pr_number}
              {session.pr_title ? ` ${session.pr_title}` : ""}
              {session.pr_state ? ` (${session.pr_state})` : ""}
            </a>
            <CopyPRLink session={session} detail={detail} />
          </div>
        }
      />
      <Row label="Review" value={<ReviewValue detail={detail} loading={detailQ.isLoading} />} />
      <Row label="Checks" value={<ChecksValue detail={detail} loading={detailQ.isLoading} />} />
    </Section>
  );
}

function ReviewValue({ detail, loading }: { detail: PRDetail | undefined; loading: boolean }) {
  if (loading && !detail) return <Muted>…</Muted>;
  if (!detail) return <Muted>-</Muted>;
  return reviewBadge(detail.review_decision);
}

function reviewBadge(decision: PRReviewDecision): ReactNode {
  switch (decision) {
    case "approved":
      return <span className="text-success">✓ Approved</span>;
    case "changes_requested":
      return <span className="text-danger">✗ Changes requested</span>;
    case "review_required":
      return <span className="text-fg-muted">· Review pending</span>;
    default:
      return <Muted>-</Muted>;
  }
}

function ChecksValue({ detail, loading }: { detail: PRDetail | undefined; loading: boolean }) {
  if (loading && !detail) return <Muted>…</Muted>;
  if (!detail) return <Muted>-</Muted>;
  const c = detail.checks;
  if (c.total === 0) return <Muted>none</Muted>;
  const parts: { key: string; node: ReactNode }[] = [];
  if (c.success > 0) {
    parts.push({
      key: "ok",
      node: <span className="text-success">✓ {c.success}</span>,
    });
  }
  if (c.failure > 0) {
    parts.push({
      key: "fail",
      node: (
        <span
          className="cursor-help text-danger"
          title={
            c.failing.length > 0
              ? `Failing:\n${c.failing.map((f) => `• ${f.name}`).join("\n")}`
              : `${c.failure} failing`
          }
        >
          ✗ {c.failure}
        </span>
      ),
    });
  }
  if (c.pending > 0) {
    parts.push({
      key: "pend",
      node: <span className="text-warning">· {c.pending}</span>,
    });
  }
  return (
    <span className="inline-flex items-center gap-2">
      {parts.flatMap((p, i) =>
        i === 0
          ? [<span key={p.key}>{p.node}</span>]
          : [
              <span key={`sep-${p.key}`} className="text-fg-muted">
                /
              </span>,
              <span key={p.key}>{p.node}</span>,
            ],
      )}
    </span>
  );
}

function CopyPRLink({ session, detail }: { session: Session; detail: PRDetail | undefined }) {
  const { copied, markCopied } = useCopyFeedback(1500);
  const [busy, setBusy] = useState(false);

  if (!session.pr_url) return null;

  const onCopy = async () => {
    if (busy) return;
    setBusy(true);
    try {
      const url = session.pr_url!;
      const title =
        session.pr_title && session.pr_title.trim().length > 0
          ? session.pr_title
          : `#${session.pr_number}`;
      let stats = detail;
      if (!stats) {
        try {
          stats = await api.prDetail(session.id);
        } catch {
          // diff is optional — fall back to a link without it
        }
      }
      const diff = stats ? ` (+${stats.additions} / -${stats.deletions})` : "";
      const html = `<a href="${escapeHtml(url)}">${escapeHtml(title)}</a>${escapeHtml(diff)}`;
      const text = `${title}${diff} ${url}`;
      const w = window as Window & typeof globalThis & { ClipboardItem?: typeof ClipboardItem };
      if (w.ClipboardItem && navigator.clipboard?.write) {
        await navigator.clipboard.write([
          new w.ClipboardItem({
            "text/html": new Blob([html], { type: "text/html" }),
            "text/plain": new Blob([text], { type: "text/plain" }),
          }),
        ]);
      } else {
        await navigator.clipboard.writeText(text);
      }
      markCopied();
    } finally {
      setBusy(false);
    }
  };

  return (
    <button
      type="button"
      onClick={onCopy}
      disabled={busy}
      title={copied ? "copied" : "copy link for Slack"}
      className="shrink-0 text-fg-muted hover:text-accent-500 disabled:opacity-50"
    >
      {copied ? "✓" : "⧉"}
    </button>
  );
}

function escapeHtml(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
}

function formatTime(ts?: number): ReactNode {
  if (ts == null) return <Muted>-</Muted>;
  const ms = ts < 1e12 ? ts * 1000 : ts;
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return <Muted>-</Muted>;
  return (
    <span className="text-xs" title={d.toISOString()}>
      {d.toLocaleString()}
    </span>
  );
}
