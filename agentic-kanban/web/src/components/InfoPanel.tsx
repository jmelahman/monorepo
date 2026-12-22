import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";
import { api, type InboxItem, type Session } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { ticketStore, useTicket } from "@/store";
import { Button } from "./Button";
import { StillsSection } from "./StillsSection";
import { ignoreNotFound } from "./studioHelpers";
import { DEFAULT_LABEL_TAXONOMY } from "./studio/boardFilter";
import { AnsweredCard } from "./studio/AnsweredCard";
import { answeredQuestion, latestNotes, shortTime, statusText } from "./studio/ticketPane";
import { USAGE_COLUMNS, usageNotes, usageRows } from "./studio/ticketUsage";
import { questionKey, useAnswer } from "./studio/useAnswer";
import { useInbox } from "./studio/useInbox";
import { QuestionCard } from "./studio/WaitingOnYou";

// InfoPanel mirrors native `native/linux/src/ui/ticket/render.rs`
// `render_ticket_info`: the open question, stills, STATUS / WHAT CHANGED, a read-only plain
// DESCRIPTION, TOKENS AND COST, REPORTED BY, and the labels editor. Nothing else.

export function InfoPanel({
  ticketId,
  boardId,
  session,
  columnName,
  canStart = false,
  onStart,
}: {
  ticketId: number;
  boardId: number;
  session: Session | null;
  columnName?: string;
  canStart?: boolean;
  onStart?: () => void;
}) {
  const ticket = useTicket(ticketId);
  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, ticket?.slug ?? ""),
    queryFn: () => ignoreNotFound(() => api.getFileTicket(boardId, ticket!.slug), null),
    enabled: Boolean(ticket?.slug),
    retry: false,
    refetchInterval: 5000,
  });

  const fileTicket = fileQ.data ?? null;
  const openQuestion =
    fileTicket?.needs_user && !fileTicket.needs_user.answer
      ? fileTicket.needs_user.question
      : undefined;
  const answered = answeredQuestion(fileTicket?.needs_user);
  const statusDisplay = statusText({
    question: openQuestion,
    column: columnName,
    session,
    wait: ticket?.progress?.wait,
    cleanedUp: session?.worktree_cleaned_at != null,
  });
  const answer = useAnswer();
  const inbox = useInbox().data ?? [];
  const inboxLabel =
    inbox.find((q) => q.board_id === boardId && q.slug === ticket?.slug)?.project_label ?? "";
  const question: InboxItem | null =
    ticket && fileTicket?.needs_user && !fileTicket.needs_user.answer
      ? {
          ...fileTicket.needs_user,
          board_id: boardId,
          project_label: inboxLabel,
          slug: ticket.slug,
          title: fileTicket.title,
          column: fileTicket.column,
        }
      : null;
  const pending = question && !answer.settled.has(questionKey(question)) ? question : null;
  const justAnswered =
    answer.answered?.item.board_id === boardId && answer.answered.item.slug === ticket?.slug
      ? answer.answered
      : null;
  const notes = latestNotes(fileTicket?.notes, 3);
  const body = (fileTicket?.body?.trim() ? fileTicket.body : (ticket?.body ?? "")).trim();
  const reporter = (fileTicket?.reporter ?? ticket?.reporter ?? "").trim();
  const labels = fileTicket?.labels ?? ticket?.labels ?? [];
  const headingTone = "text-accent-500";

  return (
    <div className="flex h-full flex-col gap-3.5 overflow-y-auto px-5 py-4 text-sm [scrollbar-gutter:stable]">
      {(pending || justAnswered) && (
        <div className="max-w-[920px] shrink-0" data-ticket-question>
          <Section title="Waiting on you" headingTone={headingTone}>
            {justAnswered ? (
              <AnsweredCard answered={justAnswered} hasNext={false} onNext={answer.dismiss} />
            ) : (
              pending && (
                <QuestionCard
                  key={questionKey(pending)}
                  item={pending}
                  busy={answer.sending}
                  onAnswer={(text) => answer.answer(pending, text, 0)}
                  onDismiss={() => answer.dismissQuestion(pending)}
                />
              )
            )}
          </Section>
        </div>
      )}

      {ticket && ticket.slug && <StillsSection boardId={boardId} slug={ticket.slug} />}

      <div className="mt-1.5 grid max-w-[920px] grid-cols-1 gap-5 sm:grid-cols-2">
        <div>
          <h2
            className={`mb-2 font-mono text-[12px] font-medium uppercase tracking-[0.08em] ${headingTone}`}
          >
            Status
          </h2>
          <div className="text-fg">{statusDisplay}</div>
          {canStart && onStart && (
            <div className="mt-2.5">
              <Button type="button" variant="primary" size="md" onClick={onStart}>
                Start Session
              </Button>
            </div>
          )}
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

      {answered && !justAnswered && (
        <div className="max-w-[920px]">
          <Section title="Answer" headingTone={headingTone}>
            {answered.question && <div className="text-fg-dim">{answered.question}</div>}
            <div
              data-ticket-answer
              className="whitespace-pre-wrap break-words leading-[1.55] text-fg-soft select-text"
            >
              {answered.answer}
            </div>
          </Section>
        </div>
      )}

      {body && (
        <div className="mt-1 max-w-[920px]">
          <Section title="Description" headingTone={headingTone}>
            <div
              data-ticket-description
              className="whitespace-pre-wrap break-words leading-[1.55] text-fg-soft select-text"
            >
              {body}
            </div>
          </Section>
        </div>
      )}

      <UsageSection ticketId={ticketId} headingTone={headingTone} />

      <div className="max-w-[920px]">
        <Section title="Reported by" headingTone={headingTone}>
          <div data-ticket-reporter className="text-fg-soft select-text">
            {reporter || "unknown"}
          </div>
        </Section>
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
    </div>
  );
}

function UsageSection({ ticketId, headingTone }: { ticketId: number; headingTone: string }) {
  // Counted when a turn ends, which sends ticket_updated.
  const { data } = useQuery({
    queryKey: queryKeys.ticketUsage(ticketId),
    queryFn: () => api.ticketUsage(ticketId),
    retry: false,
  });
  if (!data) return null;
  const rows = usageRows(data);
  return (
    <div className="max-w-[920px]" data-ticket-usage={data.known}>
      <Section title="Tokens and cost" headingTone={headingTone}>
        {rows.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse font-mono text-[12px]">
              <thead>
                <tr className="text-right text-[11px] text-fg-dim">
                  <th scope="col" className="text-left font-medium">
                    Model
                  </th>
                  {USAGE_COLUMNS.map((c) => (
                    <th key={c} scope="col" className="whitespace-nowrap py-1 pl-4 font-medium">
                      {c}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((r) => (
                  <tr
                    key={`${r.group}/${r.label}`}
                    className={`text-right ${r.total ? "border-t border-border text-fg" : "text-fg-muted"}`}
                  >
                    <th
                      scope="row"
                      className={`whitespace-nowrap py-1 text-left font-normal ${r.total ? "" : "pl-4"}`}
                    >
                      {r.label}
                    </th>
                    {[r.cost, ...r.tokens].map((cell, c) => (
                      <td
                        key={USAGE_COLUMNS[c]}
                        className="whitespace-nowrap py-1 pl-4 tabular-nums"
                      >
                        {cell}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {usageNotes(data).map((n) => (
          <div key={n} className="text-[12px] text-fg-dim">
            {n}
          </div>
        ))}
      </Section>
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
