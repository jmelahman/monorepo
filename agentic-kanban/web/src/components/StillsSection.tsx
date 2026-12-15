import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type PointerEvent, useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  attachmentUrl,
  formatApiError,
  type FileAttachment,
  type FileNote,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { Button } from "./Button";
import { Modal } from "./Modal";

const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

type IndexedStill = {
  index: number;
  attachment: FileAttachment;
  url: string;
  label: string;
};

type StillGroup = {
  name: string;
  label: string;
  latestMs: number;
  items: IndexedStill[];
};

type StillPair = {
  key: string;
  label: string;
  before: IndexedStill;
  after: IndexedStill;
};

function baseName(path: string): string {
  const parts = path.split(/[/\\]/);
  return parts[parts.length - 1] || path;
}

function formatDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
}

function formatDateTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function groupStills(boardId: number, slug: string, attachments: FileAttachment[]): StillGroup[] {
  const byGroup = new Map<string, StillGroup>();
  attachments.forEach((att, index) => {
    if (!IMAGE_EXT_RE.test(att.path)) return;
    const name = att.group?.trim() ?? "";
    const label = name || "ungrouped";
    const ms = Date.parse(att.added) || 0;
    const item: IndexedStill = {
      index,
      attachment: att,
      url: attachmentUrl(boardId, slug, index),
      label: att.caption?.trim() || baseName(att.path),
    };
    const existing = byGroup.get(name);
    if (existing) {
      existing.items.push(item);
      if (ms > existing.latestMs) existing.latestMs = ms;
    } else {
      byGroup.set(name, { name, label, latestMs: ms, items: [item] });
    }
  });
  return [...byGroup.values()].sort((a, b) => b.latestMs - a.latestMs);
}

// Pairs images between the newest group (after) and the previous group (before),
// matching by caption first, then pairing remaining items by order.
function pairGroups(afterGroup: StillGroup, beforeGroup: StillGroup): StillPair[] {
  const pairs: StillPair[] = [];
  const usedAfter = new Set<number>();
  const usedBefore = new Set<number>();

  afterGroup.items.forEach((a, ai) => {
    const cap = a.attachment.caption?.trim().toLowerCase();
    if (!cap) return;
    const bi = beforeGroup.items.findIndex(
      (b, idx) =>
        !usedBefore.has(idx) && (b.attachment.caption?.trim().toLowerCase() ?? "") === cap,
    );
    if (bi >= 0) {
      usedAfter.add(ai);
      usedBefore.add(bi);
      pairs.push({
        key: `${beforeGroup.items[bi].index}-${a.index}`,
        label: a.label,
        before: beforeGroup.items[bi],
        after: a,
      });
    }
  });

  const remAfter = afterGroup.items.filter((_, i) => !usedAfter.has(i));
  const remBefore = beforeGroup.items.filter((_, i) => !usedBefore.has(i));
  const count = Math.min(remAfter.length, remBefore.length);
  for (let i = 0; i < count; i++) {
    pairs.push({
      key: `${remBefore[i].index}-${remAfter[i].index}`,
      label: remAfter[i].label || remBefore[i].label || `#${pairs.length + 1}`,
      before: remBefore[i],
      after: remAfter[i],
    });
  }
  return pairs;
}

export function StillsSection({ boardId, slug }: { boardId: number; slug: string }) {
  const [selectedIndex, setSelectedIndex] = useState<number | null>(null);

  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, slug),
    queryFn: () => api.getFileTicket(boardId, slug),
    retry: false,
    refetchInterval: 5000,
  });

  const rawAttachments = fileQ.data?.attachments;
  const rawNotes = fileQ.data?.notes;

  const groups = useMemo(
    () => groupStills(boardId, slug, rawAttachments ?? []),
    [boardId, slug, rawAttachments],
  );

  const pairs = useMemo(() => {
    if (groups.length < 2) return [];
    return pairGroups(groups[0], groups[1]);
  }, [groups]);

  const notesByPath = useMemo(() => {
    const map = new Map<string, FileNote[]>();
    for (const n of rawNotes ?? []) {
      if (!n.on || n.x == null || n.y == null) continue;
      const list = map.get(n.on) ?? [];
      list.push(n);
      map.set(n.on, list);
    }
    return map;
  }, [rawNotes]);

  if (groups.length === 0) return null;

  const selectedStill =
    selectedIndex != null
      ? (groups.flatMap((g) => g.items).find((item) => item.index === selectedIndex) ?? null)
      : null;

  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-xs font-semibold uppercase tracking-wide text-fg-muted">Stills</h3>

      {pairs.length > 0 && (
        <BeforeAfterSlider
          pairs={pairs}
          beforeLabel={groups[1].label}
          afterLabel={groups[0].label}
        />
      )}

      <div className="flex flex-col gap-3">
        {groups.map((g) => (
          <div key={g.name || "__ungrouped__"} className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between text-xs text-fg-muted">
              <span className="font-mono font-medium text-fg">{g.label}</span>
              <span>
                {g.items.length} {g.items.length === 1 ? "still" : "stills"}
                {g.latestMs > 0 ? ` · ${formatDate(new Date(g.latestMs).toISOString())}` : ""}
              </span>
            </div>
            <div className="grid grid-cols-2 gap-2">
              {g.items.map((item) => {
                const pinnedCount = notesByPath.get(item.attachment.path)?.length ?? 0;
                return (
                  <button
                    key={item.index}
                    type="button"
                    onClick={() => setSelectedIndex(item.index)}
                    className="group flex flex-col overflow-hidden rounded border border-border bg-surface text-left hover:border-accent-500"
                  >
                    <div className="relative aspect-video w-full overflow-hidden bg-bg">
                      <img
                        src={item.url}
                        alt={item.label}
                        loading="lazy"
                        className="h-full w-full object-cover"
                      />
                      {pinnedCount > 0 && (
                        <span className="absolute right-1 top-1 rounded bg-bg/85 px-1.5 py-0.5 font-mono text-[10px] text-fg">
                          {pinnedCount} {pinnedCount === 1 ? "note" : "notes"}
                        </span>
                      )}
                    </div>
                    <div className="truncate px-1.5 py-1 text-xs text-fg-muted group-hover:text-fg">
                      {item.label}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        ))}
      </div>

      {selectedStill && (
        <StillLightbox
          boardId={boardId}
          slug={slug}
          still={selectedStill}
          pinnedNotes={notesByPath.get(selectedStill.attachment.path) ?? []}
          onClose={() => setSelectedIndex(null)}
        />
      )}
    </section>
  );
}

function BeforeAfterSlider({
  pairs,
  beforeLabel,
  afterLabel,
}: {
  pairs: StillPair[];
  beforeLabel: string;
  afterLabel: string;
}) {
  const [pairIdx, setPairIdx] = useState(0);
  const [split, setSplit] = useState(50);
  const frameRef = useRef<HTMLDivElement | null>(null);
  const draggingRef = useRef(false);

  const safeIdx = pairIdx < pairs.length ? pairIdx : 0;
  const pair = pairs[safeIdx];

  const updateFromClientX = (clientX: number) => {
    const el = frameRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    if (rect.width <= 0) return;
    const pct = Math.max(0, Math.min(100, ((clientX - rect.left) / rect.width) * 100));
    setSplit(Math.round(pct));
  };

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    draggingRef.current = true;
    e.currentTarget.setPointerCapture(e.pointerId);
    updateFromClientX(e.clientX);
  };

  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!draggingRef.current) return;
    updateFromClientX(e.clientX);
  };

  const onPointerUp = () => {
    draggingRef.current = false;
  };

  return (
    <div className="flex flex-col gap-1.5 rounded border border-border bg-surface p-2">
      <div className="flex items-center justify-between gap-2 text-xs text-fg-muted">
        <span>
          Compare <span className="font-mono text-fg">{beforeLabel}</span> to{" "}
          <span className="font-mono text-fg">{afterLabel}</span>
        </span>
        {pairs.length > 1 && (
          <div className="flex items-center gap-1 overflow-x-auto">
            {pairs.map((p, i) => (
              <button
                key={p.key}
                type="button"
                onClick={() => setPairIdx(i)}
                className={`rounded px-1.5 py-0.5 text-[11px] ${
                  i === safeIdx ? "bg-bg text-fg" : "text-fg-muted hover:text-fg"
                }`}
              >
                {p.label}
              </button>
            ))}
          </div>
        )}
      </div>

      <div
        ref={frameRef}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        className="relative cursor-ew-resize select-none overflow-hidden rounded border border-border bg-bg"
      >
        <img
          src={pair.after.url}
          alt={`After: ${pair.after.label}`}
          draggable={false}
          className="block w-full object-contain"
        />
        <img
          src={pair.before.url}
          alt={`Before: ${pair.before.label}`}
          draggable={false}
          className="pointer-events-none absolute inset-0 h-full w-full object-contain"
          style={{ clipPath: `inset(0 ${100 - split}% 0 0)` }}
        />
        <div
          className="pointer-events-none absolute bottom-0 top-0 w-px bg-fg"
          style={{ left: `${split}%` }}
        />
        <span className="pointer-events-none absolute left-1.5 top-1.5 rounded bg-bg/85 px-1.5 py-0.5 font-mono text-[10px] text-fg">
          {beforeLabel}
        </span>
        <span className="pointer-events-none absolute right-1.5 top-1.5 rounded bg-bg/85 px-1.5 py-0.5 font-mono text-[10px] text-fg">
          {afterLabel}
        </span>
      </div>

      <input
        type="range"
        aria-label="Before and after split"
        min={0}
        max={100}
        value={split}
        onChange={(e) => setSplit(Number(e.target.value))}
        className="h-1 w-full cursor-ew-resize accent-accent-500"
      />
    </div>
  );
}

function StillLightbox({
  boardId,
  slug,
  still,
  pinnedNotes,
  onClose,
}: {
  boardId: number;
  slug: string;
  still: IndexedStill;
  pinnedNotes: FileNote[];
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const [draftPin, setDraftPin] = useState<{ x: number; y: number } | null>(null);
  const [noteText, setNoteText] = useState("");
  const [activeNote, setActiveNote] = useState<number | null>(null);
  const noteInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (draftPin) {
      noteInputRef.current?.focus();
    }
  }, [draftPin]);

  const addNoteMut = useMutation({
    mutationFn: (input: { text: string; on: string; x: number; y: number }) =>
      api.addFileNote(boardId, slug, input),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.fileTicket(boardId, slug) });
      setDraftPin(null);
      setNoteText("");
    },
  });

  const handleImageClick = (e: React.MouseEvent<HTMLButtonElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const x = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    const y = Math.max(0, Math.min(1, (e.clientY - rect.top) / rect.height));
    setDraftPin({ x, y });
  };

  const submitPin = () => {
    const text = noteText.trim();
    if (!draftPin || !text || addNoteMut.isPending) return;
    addNoteMut.mutate({
      text,
      on: still.attachment.path,
      x: Number(draftPin.x.toFixed(4)),
      y: Number(draftPin.y.toFixed(4)),
    });
  };

  const title = still.attachment.group ? `${still.label} (${still.attachment.group})` : still.label;

  return (
    <Modal open onClose={onClose} title={title} wide>
      <div className="flex flex-col gap-3 p-3">
        <div className="flex justify-center rounded border border-border bg-surface p-2">
          <div className="relative inline-block select-none">
            <button
              type="button"
              onClick={handleImageClick}
              aria-label="Click to pin a note on this still"
              className="block cursor-crosshair border-0 bg-transparent p-0"
            >
              <img
                src={still.url}
                alt={still.label}
                draggable={false}
                className="block max-h-[65vh] max-w-full"
              />
            </button>
            {pinnedNotes.map((n, i) => (
              <button
                key={`${n.at}-${n.author}-${n.x}-${n.y}-${n.text}`}
                type="button"
                title={`${n.author}: ${n.text}`}
                onClick={() => setActiveNote(i)}
                style={{ left: `${(n.x ?? 0) * 100}%`, top: `${(n.y ?? 0) * 100}%` }}
                className={`absolute flex h-5 w-5 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border border-bg font-mono text-[10px] font-semibold shadow ${
                  activeNote === i ? "bg-accent-500 text-bg" : "bg-fg text-bg"
                }`}
              >
                {i + 1}
              </button>
            ))}
            {draftPin && (
              <span
                style={{ left: `${draftPin.x * 100}%`, top: `${draftPin.y * 100}%` }}
                className="pointer-events-none absolute flex h-5 w-5 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border border-bg bg-accent-500 font-mono text-[10px] font-semibold text-bg shadow"
              >
                +
              </span>
            )}
          </div>
        </div>

        {draftPin ? (
          <div className="flex flex-col gap-2 rounded border border-border bg-surface p-2.5">
            <div className="flex items-center justify-between text-xs text-fg-muted">
              <span>
                Pin note at ({Math.round(draftPin.x * 100)}%, {Math.round(draftPin.y * 100)}%)
              </span>
              <button
                type="button"
                onClick={() => {
                  setDraftPin(null);
                  setNoteText("");
                }}
                className="text-xs text-fg-muted hover:text-fg"
              >
                Cancel
              </button>
            </div>
            <div className="flex gap-2">
              <input
                ref={noteInputRef}
                type="text"
                value={noteText}
                onChange={(e) => setNoteText(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    submitPin();
                  } else if (e.key === "Escape") {
                    e.stopPropagation();
                    setDraftPin(null);
                  }
                }}
                placeholder="Write a note for this point..."
                className="min-w-0 flex-1 rounded border border-border bg-bg px-2 py-1 text-xs outline-none focus:border-accent-500"
              />
              <Button
                variant="primary"
                size="sm"
                onClick={submitPin}
                disabled={!noteText.trim() || addNoteMut.isPending}
              >
                {addNoteMut.isPending ? "Saving..." : "Pin note"}
              </Button>
            </div>
            {addNoteMut.isError && (
              <p className="text-xs text-danger">{formatApiError(addNoteMut.error)}</p>
            )}
          </div>
        ) : (
          <p className="text-xs text-fg-muted">Click any point on the image to pin a note.</p>
        )}

        {pinnedNotes.length > 0 && (
          <ol className="flex flex-col gap-1 border-t border-border pt-2">
            {pinnedNotes.map((n, i) => (
              <li key={`${n.at}-${n.author}-${n.x}-${n.y}-${n.text}`}>
                <button
                  type="button"
                  onMouseEnter={() => setActiveNote(i)}
                  onMouseLeave={() => setActiveNote(null)}
                  onFocus={() => setActiveNote(i)}
                  onBlur={() => setActiveNote(null)}
                  onClick={() => setActiveNote(i)}
                  className={`flex w-full items-start gap-2 rounded px-2 py-1 text-left text-xs ${
                    activeNote === i ? "bg-surface" : ""
                  }`}
                >
                  <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-surface font-mono text-[10px] font-semibold text-fg">
                    {i + 1}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="text-fg">{n.text}</div>
                    <div className="text-[11px] text-fg-muted">
                      {n.author} · {formatDateTime(n.at)}
                    </div>
                  </div>
                </button>
              </li>
            ))}
          </ol>
        )}
      </div>
    </Modal>
  );
}
