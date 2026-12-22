import type { Answered } from "./useAnswer";
import { useProjectLabel } from "./useProjectLabel";

// AnsweredCard confirms an answer in the place its question was.
export function AnsweredCard({
  answered,
  hasNext,
  onNext,
  onOpenTicket,
}: {
  answered: Answered;
  hasNext: boolean;
  onNext: () => void;
  onOpenTicket?: () => void;
}) {
  const fallbackBoard = useProjectLabel(answered.item.board_id);
  const board = answered.item.project_label || fallbackBoard;
  return (
    <output
      data-answered-card
      className="flex flex-col gap-2 border border-success-border bg-surface px-3 py-2.5 font-mono text-[12px]"
    >
      <div data-question-board className="truncate text-[11px] text-fg-muted">
        {board}
      </div>
      {onOpenTicket ? (
        <button
          type="button"
          onClick={onOpenTicket}
          className="truncate text-left text-accent-500 hover:underline"
        >
          {answered.item.title}
        </button>
      ) : (
        <div className="truncate text-fg-muted">{answered.item.title}</div>
      )}
      <div className="text-fg-muted">{answered.item.question}</div>
      <div className="text-[13px] break-words text-fg">You answered: {answered.answer}</div>
      {!answered.delivered && (
        <div className="text-danger">
          Saved, but the director was not told: it is stopped or its notifications are off.
        </div>
      )}
      <button
        type="button"
        // The second click of a double-tap on an answer can land here.
        onClick={(e) => {
          if (e.detail <= 1) onNext();
        }}
        className="min-h-[36px] border border-accent-500 px-3 py-1.5 text-accent-500 hover:bg-accent-500/10"
      >
        {hasNext ? "Next question" : "Done"}
      </button>
    </output>
  );
}
