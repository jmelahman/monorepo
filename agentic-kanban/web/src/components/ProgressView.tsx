import { useMemo, useState } from "react";
import { attachmentUrl, type ProgressStill } from "@/api/client";
import { Modal } from "./Modal";

function formatShortDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleDateString(undefined, { month: "short", day: "numeric", year: "numeric" });
}

type CaptionGroup = {
  key: string;
  label: string;
  items: ProgressStill[];
};

function groupByCaption(stills: ProgressStill[]): CaptionGroup[] {
  const map = new Map<string, CaptionGroup>();
  for (const s of stills) {
    const key = s.caption.trim().toLowerCase();
    if (!key) continue;
    const existing = map.get(key);
    if (existing) {
      existing.items.push(s);
    } else {
      map.set(key, { key, label: s.caption.trim(), items: [s] });
    }
  }
  return [...map.values()];
}

export function ProgressView({
  boardId,
  stills,
  currentSlug,
}: {
  boardId: number;
  stills: ProgressStill[];
  currentSlug?: string;
}) {
  const groups = useMemo(() => groupByCaption(stills), [stills]);
  const [chosenKey, setChosenKey] = useState<string | null>(null);
  const [preview, setPreview] = useState<ProgressStill | null>(null);

  const defaultKey = useMemo(() => {
    if (currentSlug) {
      const match = groups.find((g) => g.items.some((i) => i.slug === currentSlug));
      if (match) return match.key;
    }
    return groups[0]?.key ?? "";
  }, [groups, currentSlug]);

  const activeKey = chosenKey && groups.some((g) => g.key === chosenKey) ? chosenKey : defaultKey;
  const activeGroup = groups.find((g) => g.key === activeKey) ?? null;

  if (!activeGroup) {
    return <p className="text-xs text-fg-muted">No captioned stills on this board yet.</p>;
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-2">
        <label className="flex min-w-0 items-center gap-2 text-xs text-fg-muted">
          <span className="shrink-0">Shot</span>
          <select
            aria-label="Choose shot caption"
            value={activeGroup.key}
            onChange={(e) => setChosenKey(e.target.value)}
            className="h-7 min-w-0 max-w-[240px] cursor-pointer rounded border border-border bg-surface px-2 text-xs text-fg"
          >
            {groups.map((g) => (
              <option key={g.key} value={g.key}>
                {g.label} ({g.items.length})
              </option>
            ))}
          </select>
        </label>
        <span className="shrink-0 text-xs text-fg-muted">
          {activeGroup.items.length} {activeGroup.items.length === 1 ? "version" : "versions"}
        </span>
      </div>

      <div className="flex gap-3 overflow-x-auto pb-2">
        {activeGroup.items.map((item) => {
          const url = attachmentUrl(boardId, item.slug, item.index);
          return (
            <button
              key={`${item.slug}-${item.index}-${item.added}`}
              type="button"
              onClick={() => setPreview(item)}
              className="group flex w-56 shrink-0 flex-col overflow-hidden rounded border border-border bg-surface text-left hover:border-accent-500"
            >
              <div className="aspect-video w-full overflow-hidden bg-bg">
                <img
                  src={url}
                  alt={`${item.caption} (${item.group || "ungrouped"})`}
                  loading="lazy"
                  className="h-full w-full object-cover"
                />
              </div>
              <div className="flex flex-col gap-0.5 px-2 py-1.5">
                <div className="flex items-center justify-between gap-2 text-xs">
                  <span className="truncate font-mono font-medium text-fg">
                    {item.group || "ungrouped"}
                  </span>
                  <span className="shrink-0 text-[11px] text-fg-muted">
                    {formatShortDate(item.added)}
                  </span>
                </div>
                <div className="truncate text-[11px] text-fg-muted" title={item.title}>
                  {item.title}
                </div>
              </div>
            </button>
          );
        })}
      </div>

      {preview && (
        <Modal
          open
          onClose={() => setPreview(null)}
          title={`${preview.caption} (${preview.group || "ungrouped"})`}
          wide
        >
          <div className="flex flex-col gap-2 p-3">
            <div className="flex justify-center rounded border border-border bg-surface p-2">
              <img
                src={attachmentUrl(boardId, preview.slug, preview.index)}
                alt={preview.caption}
                className="block max-h-[70vh] max-w-full"
              />
            </div>
            <div className="flex items-center justify-between text-xs text-fg-muted">
              <span>{preview.title}</span>
              <span>{formatShortDate(preview.added)}</span>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}
