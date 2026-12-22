import { useState } from "react";
import type { InboxItem } from "@/api/client";
import { Button } from "../Button";
import { AnsweredCard } from "./AnsweredCard";
import { NEEDS_YOU_WIDTH } from "./shell";
import { type Answered, questionKey } from "./useAnswer";
import { useProjectLabel } from "./useProjectLabel";

export type FocusTicket = (
  boardId: number,
  slug: string,
  opts?: { tab?: "info" | "agent" },
) => void;

// WaitingOnYou is the right-hand inbox column beside the director terminal:
// each open question renders as a card with its options, or a free-text
// answer form, and stays until it is answered. The last answer is confirmed
// where its question was, until the user moves on.
export function WaitingOnYou({
  items,
  answered,
  busy,
  onAnswer,
  onDismiss,
  onNext,
  onFocusTicket,
}: {
  items: InboxItem[];
  answered: Answered | null;
  busy: boolean;
  onAnswer: (item: InboxItem, answer: string, index: number) => void;
  onDismiss: (item: InboxItem) => void;
  onNext: (next: InboxItem | undefined) => void;
  onFocusTicket?: FocusTicket;
}) {
  const at = answered ? Math.min(answered.index, items.length) : 0;
  const rows = items.map((item, index) => (
    <QuestionCard
      key={questionKey(item)}
      item={item}
      busy={busy}
      onAnswer={(answer) => onAnswer(item, answer, index)}
      onDismiss={() => onDismiss(item)}
      onOpenTicket={
        onFocusTicket && (() => onFocusTicket(item.board_id, item.slug, { tab: "info" }))
      }
    />
  ));
  if (answered) {
    rows.splice(
      at,
      0,
      <AnsweredCard
        key="answered"
        answered={answered}
        hasNext={items.length > 0}
        onNext={() => onNext(items[at] ?? items[0])}
        onOpenTicket={
          onFocusTicket &&
          (() => onFocusTicket(answered.item.board_id, answered.item.slug, { tab: "info" }))
        }
      />,
    );
  }
  return (
    <section
      aria-label="Waiting on you"
      style={{ width: NEEDS_YOU_WIDTH }}
      className="flex min-h-0 max-w-[45%] shrink-0 flex-col border-l border-border bg-bg px-4 py-2.5"
    >
      <div className="flex shrink-0 items-center gap-2 font-mono text-[13px]">
        <span className="font-medium uppercase tracking-[0.08em] text-fg">Waiting on you</span>
        <span className="text-accent-500">{items.length}</span>
      </div>
      <div className="mt-2 flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto">{rows}</div>
    </section>
  );
}

// QuestionCard is one open question. Without onOpenTicket it is already on
// its ticket, so it leaves the title out.
export function QuestionCard({
  item,
  busy,
  onAnswer,
  onDismiss,
  onOpenTicket,
}: {
  item: InboxItem;
  busy: boolean;
  onAnswer: (answer: string) => void;
  onDismiss: () => void;
  onOpenTicket?: () => void;
}) {
  const [customAnswer, setCustomAnswer] = useState("");
  const fallbackBoard = useProjectLabel(item.board_id);
  const board = item.project_label || fallbackBoard;

  const options = item.options ?? [];

  return (
    <div
      data-question-card
      className="flex flex-col gap-2 border border-border bg-surface px-3 py-2.5 font-mono text-[12px]"
    >
      <div data-question-board className="truncate text-[11px] text-fg-muted">
        {board}
      </div>
      {onOpenTicket && (
        <button
          type="button"
          onClick={onOpenTicket}
          className="truncate text-left font-mono text-[12px] text-accent-500 hover:underline"
        >
          {item.title}
        </button>
      )}
      <div className="text-[13px] text-fg">{item.question}</div>
      {options.length > 0 ? (
        <div className="flex flex-col gap-1.5 pt-0.5">
          {options.map((opt) => {
            const isRecommended = item.recommended != null && item.recommended === opt;
            return (
              <button
                key={opt}
                type="button"
                disabled={busy}
                onClick={(e) => {
                  if (e.detail <= 1) onAnswer(opt);
                }}
                className={`w-full border px-3 py-1.5 text-center font-mono text-[12px] transition-[color,background-color,border-color,transform] duration-150 ease-(--ease-out) enabled:active:scale-[0.98] motion-reduce:enabled:active:scale-100 disabled:cursor-not-allowed disabled:opacity-50 ${
                  isRecommended
                    ? "border-accent-500 bg-accent-600 font-medium text-primary-fg enabled:hover:border-accent-400 enabled:hover:bg-accent-500"
                    : "border-border-strong bg-surface-2/60 text-fg enabled:hover:border-accent-500 enabled:hover:bg-surface-2"
                }`}
              >
                {isRecommended ? `${opt} (Recommended)` : opt}
              </button>
            );
          })}
        </div>
      ) : (
        <form
          className="flex gap-1.5 pt-0.5"
          onSubmit={(e) => {
            e.preventDefault();
            if (customAnswer.trim() && !busy) {
              // Kept until the send succeeds, which removes this row.
              onAnswer(customAnswer.trim());
            }
          }}
        >
          <input
            value={customAnswer}
            onChange={(e) => setCustomAnswer(e.target.value)}
            placeholder="Type your answer…"
            aria-label={`Answer: ${item.title}`}
            className="min-w-0 flex-1 border border-border-strong bg-bg px-2.5 py-1.5 font-mono text-[12px] text-fg outline-none focus:border-accent-500"
          />
          <Button size="sm" variant="primary" type="submit" disabled={!customAnswer.trim() || busy}>
            Answer
          </Button>
        </form>
      )}
      <button
        type="button"
        disabled={busy}
        onClick={(e) => {
          if (e.detail <= 1) onDismiss();
        }}
        title="Close this question without answering it"
        className="self-end px-1.5 py-0.5 font-mono text-[11px] text-fg-muted underline enabled:hover:text-fg disabled:cursor-not-allowed disabled:opacity-50"
      >
        Dismiss
      </button>
    </div>
  );
}
