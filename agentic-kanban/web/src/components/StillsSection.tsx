import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  api,
  attachmentUrl,
  formatApiError,
  type FileAttachment,
  type FileNote,
  type Lab,
  type LabParam,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { ignoreNotFound, labParamLabel } from "./studioHelpers";

const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

type IndexedStill = {
  index: number;
  attachment: FileAttachment;
  url: string;
  label: string;
  groupName: string;
};

type StillGroup = {
  name: string;
  label: string;
  latestMs: number;
  items: IndexedStill[];
};

type ParamValue = number | string | boolean;

function baseName(path: string): string {
  const parts = path.split(/[/\\]/);
  return parts[parts.length - 1] || path;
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
    const label = name || "still";
    const ms = Date.parse(att.added) || 0;
    const item: IndexedStill = {
      index,
      attachment: att,
      url: attachmentUrl(boardId, slug, index),
      label: att.caption?.trim() || baseName(att.path),
      groupName: label,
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

function defaultLabValues(params: LabParam[]): Record<string, ParamValue> {
  const out: Record<string, ParamValue> = {};
  for (const p of params) {
    if (p.default !== undefined) out[p.name] = p.default;
    else if (p.type === "number") out[p.name] = p.min ?? 0;
    else if (p.type === "bool") out[p.name] = false;
    else if (p.type === "enum") out[p.name] = p.options?.[0] ?? "";
  }
  return out;
}

export function StillsSection({
  boardId,
  slug,
  asking = false,
  directorBoardId,
  labs = [],
  sessionId,
  initialLabOpen = false,
}: {
  boardId: number;
  slug: string;
  asking?: boolean;
  directorBoardId?: number;
  labs?: Lab[];
  sessionId?: number;
  initialLabOpen?: boolean;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const [flip, setFlip] = useState<"a" | "b">("b");
  const [labOpen, setLabOpen] = useState(initialLabOpen);
  const [draftPin, setDraftPin] = useState<{ x: number; y: number } | null>(null);
  const [noteText, setNoteText] = useState("");
  const [activeNote, setActiveNote] = useState<number | null>(null);
  const noteInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (initialLabOpen) setLabOpen(true);
  }, [initialLabOpen]);

  useEffect(() => {
    if (draftPin) noteInputRef.current?.focus();
  }, [draftPin]);

  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, slug),
    queryFn: () => ignoreNotFound(() => api.getFileTicket(boardId, slug), null),
    retry: false,
    refetchInterval: 5000,
  });

  const rawAttachments = fileQ.data?.attachments;
  const rawNotes = fileQ.data?.notes;

  const groups = useMemo(
    () => groupStills(boardId, slug, rawAttachments ?? []),
    [boardId, slug, rawAttachments],
  );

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

  const addNoteMut = useMutation({
    mutationFn: (input: { text: string; on: string; x: number; y: number }) =>
      api.addFileNote(boardId, slug, input),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.fileTicket(boardId, slug) });
      setDraftPin(null);
      setNoteText("");
    },
    onError: (e) => push("error", formatApiError(e)),
  });

  const answerBoardId = directorBoardId || boardId;
  const useStillMut = useMutation({
    mutationFn: (choice: string) => api.answerQuestion(answerBoardId, slug, choice),
    onSuccess: (_d, choice) => {
      push("success", `Answered: ${choice}`);
      void qc.invalidateQueries({ queryKey: queryKeys.inbox(answerBoardId) });
    },
    onError: (e) => push("error", formatApiError(e)),
  });

  // Pair latest group (B) with previous group (A), or last two stills in single group.
  const latestStill: IndexedStill | null = groups[0]?.items[0] ?? null;
  const prevStill: IndexedStill | null =
    groups[1]?.items[0] ?? (groups[0]?.items.length > 1 ? groups[0].items[1] : null);
  const shown: IndexedStill | null =
    flip === "a" && prevStill ? prevStill : (latestStill ?? prevStill);

  // Pick a matching lab for this ticket if available.
  const matchedLab = useMemo(() => {
    if (labs.length === 0) return null;
    const s = slug.toLowerCase();
    return labs.find((l) => s.includes(l.name.toLowerCase())) ?? labs[0];
  }, [labs, slug]);

  if (labOpen && matchedLab) {
    return (
      <InlineTuneLab
        boardId={boardId}
        lab={matchedLab}
        sessionId={sessionId}
        onClose={() => setLabOpen(false)}
      />
    );
  }

  if (!shown) {
    return (
      <div className="flex aspect-video w-full items-center justify-center border border-border bg-[#0a0a0a] text-sm text-fg-dim">
        No stills yet
      </div>
    );
  }

  const pinnedNotes = notesByPath.get(shown.attachment.path) ?? [];
  const shownCaption =
    shown.groupName && shown.label !== shown.groupName
      ? `${shown.groupName} · ${shown.label}`
      : shown.label;

  const handleStillClick = (e: React.MouseEvent<HTMLButtonElement>) => {
    if (asking) {
      if (!useStillMut.isPending) {
        useStillMut.mutate(`Use ${shown.groupName || shown.label}`);
      }
      return;
    }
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
      on: shown.attachment.path,
      x: Number(draftPin.x.toFixed(4)),
      y: Number(draftPin.y.toFixed(4)),
    });
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="relative aspect-video w-full overflow-hidden border border-border bg-bg">
        <button
          type="button"
          onClick={handleStillClick}
          aria-label={asking ? `Use ${shown.groupName}` : "Click the still to pin a note"}
          className="block h-full w-full cursor-pointer border-0 bg-transparent p-0 text-left"
        >
          <img
            src={shown.url}
            alt={shownCaption}
            draggable={false}
            className="h-full w-full object-cover"
          />
          <span className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 text-sm text-fg-soft">
            {shownCaption}
          </span>
        </button>

        {pinnedNotes.map((n, i) => (
          <button
            key={`${n.at}-${n.author}-${n.x}-${n.y}-${n.text}`}
            type="button"
            title={`${n.author}: ${n.text}`}
            onClick={(e) => {
              e.stopPropagation();
              setActiveNote(activeNote === i ? null : i);
            }}
            style={{ left: `${(n.x ?? 0) * 100}%`, top: `${(n.y ?? 0) * 100}%` }}
            className="absolute flex h-[22px] w-[22px] -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full bg-fg font-mono text-[12px] font-semibold text-bg"
          >
            {i + 1}
          </button>
        ))}

        {draftPin && (
          <span
            style={{ left: `${draftPin.x * 100}%`, top: `${draftPin.y * 100}%` }}
            className="pointer-events-none absolute flex h-[22px] w-[22px] -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border border-bg bg-fg font-mono text-[12px] font-semibold text-bg"
          >
            +
          </span>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        {prevStill && latestStill && prevStill.index !== latestStill.index && (
          <>
            <Button
              type="button"
              variant={flip === "a" ? "primary" : "neutral"}
              size="md"
              onClick={() => {
                setFlip("a");
                setDraftPin(null);
              }}
            >
              {prevStill.groupName}
            </Button>
            <Button
              type="button"
              variant={flip === "b" ? "primary" : "neutral"}
              size="md"
              onClick={() => {
                setFlip("b");
                setDraftPin(null);
              }}
            >
              {latestStill.groupName}
            </Button>
          </>
        )}
        {matchedLab && (
          <Button type="button" variant="neutral" size="md" onClick={() => setLabOpen(true)}>
            Tune it
          </Button>
        )}
        <span className="ml-auto font-mono text-[12px] text-fg-dim">
          {asking ? "Click the still to use it" : "Click the still to pin a note"}
        </span>
      </div>

      {draftPin && (
        <div className="flex flex-col gap-2 border border-border-strong bg-surface p-3">
          <div className="flex items-center justify-between font-mono text-[11px] text-fg-muted">
            <span>
              Pin note at ({Math.round(draftPin.x * 100)}%, {Math.round(draftPin.y * 100)}%)
            </span>
            <button
              type="button"
              onClick={() => {
                setDraftPin(null);
                setNoteText("");
              }}
              className="text-fg-muted hover:text-fg"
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
                  setDraftPin(null);
                }
              }}
              placeholder="Write a note for this point..."
              className="min-w-0 flex-1 border border-border-strong bg-bg px-2.5 py-1.5 text-xs text-fg outline-none focus:border-fg"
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
        </div>
      )}

      {pinnedNotes.length > 0 && (
        <ol className="flex flex-col gap-1 border-t border-border pt-2">
          {pinnedNotes.map((n, i) => (
            <li key={`${n.at}-${n.author}-${n.x}-${n.y}-${n.text}`}>
              <button
                type="button"
                onClick={() => setActiveNote(activeNote === i ? null : i)}
                className={`flex w-full items-start gap-2 px-2 py-1 text-left text-xs ${
                  activeNote === i ? "bg-surface-2" : "hover:bg-surface"
                }`}
              >
                <span className="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-fg font-mono text-[10px] font-semibold text-bg">
                  {i + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="text-fg">{n.text}</div>
                  <div className="font-mono text-[11px] text-fg-dim">
                    {n.author} · {formatDateTime(n.at)}
                  </div>
                </div>
              </button>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

function InlineTuneLab({
  boardId,
  lab,
  sessionId,
  onClose,
}: {
  boardId: number;
  lab: Lab;
  sessionId?: number;
  onClose: () => void;
}) {
  const qc = useQueryClient();
  const params = lab.params ?? [];
  const [values, setValues] = useState<Record<string, ParamValue>>(() => defaultLabValues(params));
  const [startedMsg, setStartedMsg] = useState<string | null>(null);

  const runMut = useMutation({
    mutationFn: () => api.runLab(boardId, lab.name, values, sessionId),
    onSuccess: (job) => {
      setStartedMsg(`Queued job #${job.id}`);
      void qc.invalidateQueries({ queryKey: queryKeys.boardJobs(boardId) });
    },
  });

  const setVal = (name: string, next: ParamValue) => {
    setValues((prev) => ({ ...prev, [name]: next }));
  };

  return (
    <div className="flex flex-col gap-3.5 border border-border bg-bg p-4">
      <div className="flex items-baseline">
        <span className="text-[16px] font-medium text-fg">Tune it</span>
        <button
          type="button"
          onClick={onClose}
          className="ml-auto text-sm text-fg-muted hover:text-fg"
        >
          Back to the stills
        </button>
      </div>

      {params.map((p) => {
        const val = values[p.name];
        const label = labParamLabel(p);
        if (p.type === "bool") {
          return (
            <label key={p.name} className="flex items-center gap-2 text-sm text-fg">
              <input
                type="checkbox"
                checked={Boolean(val)}
                onChange={(e) => setVal(p.name, e.target.checked)}
              />
              <span>{label}</span>
            </label>
          );
        }
        if (p.type === "enum") {
          return (
            <label key={p.name} className="grid gap-1.5 text-sm text-fg">
              <span>{label}</span>
              <select
                value={String(val ?? "")}
                onChange={(e) => setVal(p.name, e.target.value)}
                className="border border-border-strong bg-surface px-2.5 py-1.5 text-sm text-fg"
              >
                {(p.options ?? []).map((opt) => (
                  <option key={opt} value={opt}>
                    {opt}
                  </option>
                ))}
              </select>
            </label>
          );
        }
        const num = typeof val === "number" ? val : Number(val) || 0;
        return (
          <label key={p.name} className="grid gap-1.5 text-sm text-fg">
            <span className="flex items-baseline justify-between">
              <span>{label}</span>
              <span className="font-mono text-xs text-fg-dim">{num}</span>
            </span>
            <input
              type="range"
              min={p.min ?? 0}
              max={p.max ?? 100}
              step={p.step ?? 1}
              value={num}
              onChange={(e) => setVal(p.name, Number(e.target.value))}
              className="w-full"
            />
          </label>
        );
      })}

      <div className="flex items-center gap-3">
        <Button
          type="button"
          variant="primary"
          disabled={runMut.isPending}
          onClick={() => runMut.mutate()}
        >
          {runMut.isPending ? "Starting..." : "Render 2 variants"}
        </Button>
        <span className="font-mono text-[12px] text-fg-dim">{startedMsg ?? "about 2 minutes"}</span>
      </div>
      {runMut.isError && <p className="text-xs text-danger">{formatApiError(runMut.error)}</p>}
    </div>
  );
}
