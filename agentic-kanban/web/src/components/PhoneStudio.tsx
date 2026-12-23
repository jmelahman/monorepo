import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useRef, useState } from "react";
import { api, attachmentUrl, type Board, type FileAttachment } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useAutoGrow } from "@/hooks/useAutoGrow";
import { useTerminalPrefs } from "@/hooks/useTerminalPrefs";
import { isMediaPath, isVideoPath, videoFirstFrameUrl } from "@/media";
import { terminalColors } from "@/terminalStyle";
import { useToast } from "@/toast";
import { AnsweredCard } from "./studio/AnsweredCard";
import { questionKey, useAnswer } from "./studio/useAnswer";
import { useInbox } from "./studio/useInbox";
import { useProjectLabel } from "./studio/useProjectLabel";
import { ignoreNotFound } from "./studioHelpers";
import { PhoneDictation } from "./PhoneDictation";

type StillPick = {
  name: string;
  note: string;
  url: string;
  isVideo: boolean;
};

function latestPair(
  boardId: number,
  slug: string,
  attachments: FileAttachment[],
): { a: StillPick; b: StillPick } | null {
  const images = attachments
    .map((att, index) => ({ att, index }))
    .filter(({ att }) => isMediaPath(att.path));
  if (images.length === 0) return null;
  const byGroup = new Map<string, typeof images>();
  for (const img of images) {
    const g = img.att.group?.trim() || "still";
    const list = byGroup.get(g) ?? [];
    list.push(img);
    byGroup.set(g, list);
  }
  const groups = [...byGroup.entries()].sort(([, a], [, b]) => {
    const maxA = Math.max(...a.map((x) => Date.parse(x.att.added) || 0));
    const maxB = Math.max(...b.map((x) => Date.parse(x.att.added) || 0));
    return maxB - maxA;
  });
  const toPick = (item: (typeof images)[number], fallbackName: string): StillPick => ({
    name: item.att.group?.trim() || fallbackName,
    note: item.att.caption?.trim() || "",
    url: attachmentUrl(boardId, slug, item.index),
    isVideo: isVideoPath(item.att.path),
  });
  if (groups.length >= 2) {
    return {
      a: toPick(groups[1][1][0], "prev"),
      b: toPick(groups[0][1][0], "latest"),
    };
  }
  if (images.length >= 2) {
    return {
      a: toPick(images[images.length - 2], "a"),
      b: toPick(images[images.length - 1], "b"),
    };
  }
  const only = toPick(images[0], "latest");
  return { a: only, b: only };
}

export function PhoneStudio({
  director,
  onOpenSettings,
  onOpenTickets,
  onOpenInsights,
  onOpenTicket,
}: {
  director: Board | null;
  onOpenSettings: () => void;
  onOpenTickets: () => void;
  onOpenInsights: () => void;
  onOpenTicket: (boardId: number, ticketId: number) => void;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const boardId = director?.id ?? 0;
  const terminalPrefs = useTerminalPrefs();
  const directorTextColor = terminalColors(terminalPrefs, {
    background: "var(--color-bg)",
    foreground: "var(--color-fg)",
  }).foreground;

  const inboxQ = useInbox(true);
  const statusQ = useQuery({
    queryKey: queryKeys.director(boardId),
    queryFn: () => api.director(boardId),
    enabled: boardId > 0,
    refetchInterval: 4000,
  });
  const logQ = useQuery({
    queryKey: queryKeys.directorLog(boardId),
    queryFn: () => ignoreNotFound(() => api.directorLog(boardId, 15), []),
    enabled: boardId > 0,
    refetchInterval: 4000,
    retry: false,
  });

  const [deferred, setDeferred] = useState<string[]>([]);
  const [flip, setFlip] = useState<"a" | "b">("b");
  const [composer, setComposer] = useState("");
  // The director's latest reply when a question was put off; the note about it
  // goes away once there is a newer one.
  const [putOffAfter, setPutOffAfter] = useState<string | null>(null);
  // The question whose "Other" field is open.
  const [otherFor, setOtherFor] = useState("");
  const rootRef = useRef<HTMLDivElement>(null);
  const composerRef = useRef<HTMLTextAreaElement>(null);
  useAutoGrow(composerRef, rootRef, composer);

  const { answered, settled, sending, answer, dismiss, dismissQuestion } = useAnswer();
  const inbox = useMemo(
    () => (inboxQ.data ?? []).filter((q) => !settled.has(questionKey(q))),
    [inboxQ.data, settled],
  );
  const activeInbox = useMemo(
    () => inbox.filter((q) => !deferred.includes(questionKey(q))),
    [inbox, deferred],
  );
  const putOff = inbox.length - activeInbox.length;
  // The next question waits behind the confirmation of the last one.
  const current = answered ? null : (activeInbox[0] ?? null);
  const currentKey = current ? questionKey(current) : "";
  const totalCount = inbox.length;
  const currentIndex = current ? inbox.findIndex((q) => questionKey(q) === currentKey) : -1;

  // The ticket on screen: the one just answered, else the one being asked about.
  const shownQuestion = answered?.item ?? current;
  const shownBoardId = shownQuestion?.board_id ?? 0;
  const shownSlug = shownQuestion?.slug ?? "";
  const fallbackBoardName = useProjectLabel(shownBoardId);
  const shownBoardName = shownQuestion?.project_label || fallbackBoardName;
  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(shownBoardId, shownSlug),
    queryFn: () => ignoreNotFound(() => api.getFileTicket(shownBoardId, shownSlug), null),
    enabled: shownBoardId > 0 && !!shownSlug,
    retry: false,
  });

  const attachments = fileQ.data?.attachments;
  const pair =
    current && attachments ? latestPair(current.board_id, current.slug, attachments) : null;

  const sendMut = useMutation({
    mutationFn: (text: string) => api.sendDirector(boardId, text),
    onSuccess: () => {
      setComposer("");
      void qc.invalidateQueries({ queryKey: queryKeys.directorLog(boardId) });
    },
    onError: (e) => push("error", String(e)),
  });

  const replies = (logQ.data ?? []).filter((t) => t.role === "assistant" && t.text.trim());
  const latestReply = replies.at(-1)?.text.trim() ?? "";
  const lastAssistant =
    latestReply ||
    (totalCount > 0
      ? `I need you for ${totalCount} ${totalCount === 1 ? "thing" : "things"}.`
      : statusQ.data?.running
        ? "Watching the board. Nothing needs you right now."
        : "The director is stopped.");

  const shownStill = pair ? (flip === "a" ? pair.a : pair.b) : null;
  const waitingLabel = activeInbox.length > 0 ? `${activeInbox.length} waiting` : "Nothing waiting";

  const sendMessage = () => {
    const text = composer.trim();
    if (!text || !boardId || sendMut.isPending) return;
    setPutOffAfter(null);
    dismiss();
    sendMut.mutate(text);
  };
  const sendAnswer = (text: string) => {
    if (!current) return;
    setFlip("b");
    setPutOffAfter(null);
    answer(current, text, 0);
  };

  return (
    <div ref={rootRef} className="flex h-full flex-col bg-bg text-[15px] leading-relaxed text-fg">
      <header className="flex items-center border-b border-border px-[18px] py-[14px]">
        <span className="font-mono text-[12px] uppercase tracking-[0.08em]">Director</span>
        <span className="ml-auto flex items-center gap-4">
          <span className="font-mono text-[12px] text-fg">{waitingLabel}</span>
          <button
            type="button"
            onClick={onOpenTickets}
            className="font-mono text-[12px] text-accent-500 hover:text-fg"
          >
            Tickets
          </button>
          <button
            type="button"
            onClick={onOpenInsights}
            className="font-mono text-[12px] text-accent-500 hover:text-fg"
          >
            Insights
          </button>
          <button
            type="button"
            onClick={onOpenSettings}
            className="font-mono text-[12px] text-accent-500 hover:text-fg"
          >
            Settings
          </button>
        </span>
      </header>

      <main className="flex flex-1 flex-col gap-[14px] overflow-y-auto p-[18px]">
        <div
          className="whitespace-pre-wrap font-mono text-[13.5px] leading-[1.65]"
          style={{ color: directorTextColor }}
        >
          <span>●</span> {lastAssistant}
        </div>

        {putOffAfter === latestReply && (
          <p className="font-mono text-[12px] text-fg-muted">I will ask again later.</p>
        )}
        {putOff > 0 && (
          <div className="flex items-center justify-between gap-2 font-mono text-[12px] text-fg">
            <span>{putOff} put off</span>
            <button
              type="button"
              onClick={() => {
                setDeferred([]);
                setPutOffAfter(null);
              }}
              className="min-h-[44px] px-2 text-accent-500 hover:text-fg"
            >
              Show
            </button>
          </div>
        )}

        {answered && (
          <AnsweredCard
            answered={answered}
            hasNext={activeInbox.length > 0}
            onNext={dismiss}
            onOpenTicket={
              fileQ.data?.id ? () => onOpenTicket(shownBoardId, fileQ.data!.id!) : undefined
            }
          />
        )}

        {current ? (
          <>
            <div className="font-mono text-[12px] text-fg-dim">
              {currentIndex + 1} of {totalCount}
            </div>
            <div data-question-board className="truncate font-mono text-[12px] text-fg-muted">
              {shownBoardName}
            </div>
            {fileQ.data?.id ? (
              <button
                type="button"
                onClick={() => onOpenTicket(shownBoardId, fileQ.data!.id!)}
                className="text-left font-mono text-[13px] text-accent-500 underline"
              >
                {current.title}
              </button>
            ) : (
              <div className="font-mono text-[13px] text-fg-muted">{current.title}</div>
            )}
            <div className="text-[18px] leading-[1.35] text-fg">{current.question}</div>

            {shownStill && pair && (
              <>
                {shownStill.isVideo ? (
                  <div className="flex w-full flex-col overflow-hidden border border-border bg-bg">
                    <video
                      key={shownStill.url}
                      src={videoFirstFrameUrl(shownStill.url)}
                      controls
                      preload="metadata"
                      playsInline
                      aria-label={shownStill.note || shownStill.name}
                      className="aspect-video w-full bg-black object-contain"
                    >
                      <track kind="captions" />
                    </video>
                    <div className="border-t border-border px-3 py-2 text-sm text-fg-soft">
                      {shownStill.name}
                      {shownStill.note ? ` · ${shownStill.note}` : ""}
                    </div>
                  </div>
                ) : (
                  <div className="relative aspect-video w-full overflow-hidden border border-border bg-bg">
                    <img
                      src={shownStill.url}
                      alt={shownStill.note || shownStill.name}
                      className="h-full w-full object-cover"
                    />
                    <div className="absolute inset-x-0 bottom-0 bg-black/60 px-3 py-2 text-sm text-fg-soft">
                      {shownStill.name}
                      {shownStill.note ? ` · ${shownStill.note}` : ""}
                    </div>
                  </div>
                )}
                {pair.a.url !== pair.b.url && (
                  <div className="grid grid-cols-2 gap-2">
                    <button
                      type="button"
                      onClick={() => setFlip("a")}
                      className={`min-h-[44px] border px-3 py-1.5 text-sm ${
                        flip === "a"
                          ? "border-accent-500 bg-accent-500 font-medium text-bg"
                          : "border-accent-500 bg-surface-2 text-accent-500 hover:bg-accent-500/10"
                      }`}
                    >
                      {pair.a.name}
                    </button>
                    <button
                      type="button"
                      onClick={() => setFlip("b")}
                      className={`min-h-[44px] border px-3 py-1.5 text-sm ${
                        flip === "b"
                          ? "border-accent-500 bg-accent-500 font-medium text-bg"
                          : "border-accent-500 bg-surface-2 text-accent-500 hover:bg-accent-500/10"
                      }`}
                    >
                      {pair.b.name}
                    </button>
                  </div>
                )}
              </>
            )}

            <div className="mt-auto grid gap-2">
              {(current.options ?? []).map((opt) => {
                const isRecommended = current.recommended != null && current.recommended === opt;
                return (
                  <button
                    key={opt}
                    type="button"
                    disabled={sending}
                    onClick={(e) => {
                      if (e.detail <= 1) sendAnswer(opt);
                    }}
                    className={`flex min-h-[48px] items-center justify-between gap-2 border px-4 text-left text-sm transition-colors focus-visible:border-accent-500 disabled:opacity-50 ${
                      isRecommended
                        ? "border-accent-500 bg-accent-500 font-medium text-bg"
                        : "border-accent-500 bg-accent-500/5 text-fg hover:bg-accent-500/15"
                    }`}
                  >
                    <span>{opt}</span>
                    {isRecommended && (
                      <span className="shrink-0 font-mono text-[11px] font-medium">
                        Recommended
                      </span>
                    )}
                  </button>
                );
              })}
              {!current.options?.length || otherFor === currentKey ? (
                <AnswerField
                  key={currentKey}
                  label={`Answer: ${current.title}`}
                  busy={sending}
                  onSubmit={sendAnswer}
                />
              ) : (
                <button
                  type="button"
                  onClick={() => setOtherFor(currentKey)}
                  className="min-h-[48px] border border-accent-500 bg-accent-500/5 px-4 text-left text-sm text-fg hover:bg-accent-500/15"
                >
                  Other…
                </button>
              )}
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => {
                    setDeferred((prev) => [...prev, currentKey]);
                    setFlip("b");
                    setPutOffAfter(latestReply);
                  }}
                  className="min-h-[44px] text-center text-sm text-accent-500 hover:bg-accent-500/10 hover:text-fg"
                >
                  Later
                </button>
                <button
                  type="button"
                  disabled={sending}
                  onClick={(e) => {
                    if (e.detail > 1) return;
                    setFlip("b");
                    setPutOffAfter(null);
                    dismissQuestion(current);
                  }}
                  className="min-h-[44px] text-center text-sm text-fg-muted hover:bg-accent-500/10 hover:text-fg disabled:opacity-50"
                >
                  Dismiss
                </button>
              </div>
            </div>
          </>
        ) : null}
      </main>

      <div className="mx-[18px] mb-[18px] grid shrink-0 grid-cols-[auto_1fr_auto] items-start gap-x-2 gap-y-1 border border-border-strong px-3 py-2.5 focus-within:border-fg">
        <span className="row-start-1 pt-[2px] font-mono text-fg-dim">&gt;</span>
        <textarea
          ref={composerRef}
          rows={1}
          value={composer}
          onChange={(e) => setComposer(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              sendMessage();
            }
          }}
          aria-label="Talk to the director"
          placeholder="Talk to the director"
          className="col-start-2 row-start-1 w-full resize-none bg-transparent font-mono text-[13px] text-fg outline-none placeholder:text-fg-dim"
        />
        <PhoneDictation value={composer} onChange={setComposer} />
      </div>
    </div>
  );
}

// AnswerField holds a typed answer until its question leaves the screen, which
// a successful send does; a failed one keeps the text.
function AnswerField({
  label,
  busy,
  onSubmit,
}: {
  label: string;
  busy: boolean;
  onSubmit: (text: string) => void;
}) {
  const [text, setText] = useState("");
  return (
    <form
      className="flex gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        if (text.trim() && !busy) onSubmit(text.trim());
      }}
    >
      <input
        value={text}
        onChange={(e) => setText(e.target.value)}
        aria-label={label}
        placeholder="Type your answer…"
        className="min-h-[48px] min-w-0 flex-1 border border-border-strong bg-bg px-3 text-[16px] text-fg outline-none focus:border-accent-500"
      />
      <button
        type="submit"
        disabled={!text.trim() || busy}
        className="min-h-[48px] border border-accent-500 bg-accent-500 px-4 text-sm font-medium text-bg disabled:opacity-50"
      >
        Answer
      </button>
    </form>
  );
}
