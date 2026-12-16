import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { api, type InboxItem } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { Button } from "../Button";
import { NEEDS_YOU_WIDTH } from "./shell";

const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

export type FocusTicket = (
  slug: string,
  opts?: { tab?: "info" | "agent"; openLab?: boolean },
) => void;

// WaitingOnYou is the right-hand inbox column beside the director terminal:
// each open question renders as a card with options, Later, optional lab
// link, or a free-text answer form.
export function WaitingOnYou({
  boardId,
  items,
  hasLabs,
  busy,
  onAnswer,
  onDefer,
  onFocusTicket,
}: {
  boardId: number;
  items: InboxItem[];
  hasLabs: boolean;
  busy: boolean;
  onAnswer: (slug: string, answer: string) => void;
  onDefer: (slug: string) => void;
  onFocusTicket?: FocusTicket;
}) {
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
      <div className="mt-2 flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto">
        {items.map((item) => (
          <NeedsYouRow
            key={item.slug}
            boardId={boardId}
            item={item}
            hasLabs={hasLabs}
            busy={busy}
            onAnswer={(answer) => onAnswer(item.slug, answer)}
            onDefer={() => onDefer(item.slug)}
            onFocusTicket={onFocusTicket}
          />
        ))}
      </div>
    </section>
  );
}

export function NeedsYouRow({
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
  onFocusTicket?: FocusTicket;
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
    <div className="flex flex-col gap-2 border border-border bg-surface px-3 py-2.5 font-mono text-[12px]">
      <div className="flex items-baseline justify-between gap-2">
        <button
          type="button"
          onClick={() => onFocusTicket?.(item.slug, { tab: "info", openLab: false })}
          className="truncate text-left font-mono text-[12px] text-accent-500 hover:underline"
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
                onClick={() => onAnswer(opt)}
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
          {hasStills && hasLabs && (
            <Button
              size="sm"
              variant="neutral"
              className="w-full justify-center"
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
            placeholder="Type your answer…"
            aria-label={`Answer: ${item.title}`}
            className="min-w-0 flex-1 border border-border-strong bg-bg px-2.5 py-1.5 font-mono text-[12px] text-fg outline-none focus:border-accent-500"
          />
          <Button size="sm" variant="primary" type="submit" disabled={!customAnswer.trim() || busy}>
            Answer
          </Button>
        </form>
      )}
    </div>
  );
}
