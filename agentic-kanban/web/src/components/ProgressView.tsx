import { useMemo, useState } from "react";
import { attachmentUrl, type ProgressStill } from "@/api/client";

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
  boardId: number | null;
  stills: ProgressStill[];
  currentSlug?: string;
}) {
  const groups = useMemo(() => groupByCaption(stills), [stills]);
  const [chosenKey, setChosenKey] = useState<string | null>(null);
  const [selectedVersionIdx, setSelectedVersionIdx] = useState<number | null>(null);

  const defaultKey = useMemo(() => {
    if (currentSlug) {
      const match = groups.find((g) => g.items.some((i) => i.slug === currentSlug));
      if (match) return match.key;
    }
    return groups[0]?.key ?? "";
  }, [groups, currentSlug]);

  const activeKey = chosenKey && groups.some((g) => g.key === chosenKey) ? chosenKey : defaultKey;
  const activeGroup = groups.find((g) => g.key === activeKey) ?? null;

  if (boardId == null || !activeGroup || activeGroup.items.length === 0) {
    return (
      <div className="flex h-full items-center justify-center bg-bg px-7 py-6">
        <div className="w-full max-w-xl space-y-3 font-mono text-[13px] leading-relaxed text-fg-dim">
          <p>
            No progress yet. When a ticket attaches stills of the same view (for example the coast
            descent) across versions, they line up here as a timeline.
          </p>
          <p>
            Attach images to a ticket with the same <code className="text-fg-muted">caption</code>{" "}
            (and a <code className="text-fg-muted">group</code> per version, e.g.{" "}
            <code className="text-fg-muted">
              kanban files attach SLUG PATH --caption &quot;coast descent&quot; --group v12
            </code>
            ).
          </p>
        </div>
      </div>
    );
  }

  const items = activeGroup.items;
  const versionIdx =
    selectedVersionIdx != null && selectedVersionIdx >= 0 && selectedVersionIdx < items.length
      ? selectedVersionIdx
      : items.length - 1;
  const chosen = items[versionIdx];
  const chosenName = chosen.group || `v${versionIdx + 1}`;

  return (
    <div className="flex h-full flex-col gap-4 overflow-y-auto bg-bg px-7 py-6">
      <div className="flex flex-wrap items-baseline gap-3.5">
        <h1 className="m-0 text-[20px] font-medium text-fg">{activeGroup.label}</h1>
        <span className="text-[13px] text-fg-muted">the same camera, every version</span>
        {groups.length > 1 && (
          <select
            aria-label="Choose shot"
            value={activeGroup.key}
            onChange={(e) => {
              setChosenKey(e.target.value);
              setSelectedVersionIdx(null);
            }}
            className="ml-auto h-7 cursor-pointer border border-border-strong bg-surface px-2 font-mono text-[12px] text-fg"
          >
            {groups.map((g) => (
              <option key={g.key} value={g.key}>
                {g.label} ({g.items.length})
              </option>
            ))}
          </select>
        )}
      </div>

      <div className="flex items-start gap-5">
        <div className="relative aspect-video w-[72%] shrink-0 overflow-hidden border border-border bg-bg">
          <img
            src={attachmentUrl(boardId, chosen.slug, chosen.index)}
            alt={`${chosen.caption} (${chosenName})`}
            className="h-full w-full object-cover"
          />
          <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 text-sm text-fg-soft">
            {chosenName}
          </div>
        </div>

        <div className="min-w-0 flex-1 pt-1">
          <div className="font-mono text-[13px] text-fg-muted">{chosenName}</div>
          <div className="mt-1 text-[18px] text-fg">{chosen.title}</div>
          {chosen.added && (
            <div className="mt-2 font-mono text-[12px] text-fg-dim">
              {formatShortDate(chosen.added)}
            </div>
          )}
        </div>
      </div>

      <div className="grid w-[72%] grid-cols-5 gap-2.5">
        {items.map((item, idx) => {
          const isCur = idx === versionIdx;
          const vName = item.group || `v${idx + 1}`;
          return (
            <button
              key={`${item.slug}-${item.index}-${item.added}`}
              type="button"
              onClick={() => setSelectedVersionIdx(idx)}
              aria-current={isCur ? "true" : undefined}
              className={`border bg-transparent p-0 text-left ${
                isCur
                  ? "border-fg text-fg"
                  : "border-border text-fg-muted hover:border-border-strong hover:text-fg"
              }`}
            >
              <div className="aspect-video w-full overflow-hidden bg-[#0a0a0a]">
                <img
                  src={attachmentUrl(boardId, item.slug, item.index)}
                  alt={`${item.caption} (${vName})`}
                  loading="lazy"
                  className="h-full w-full object-cover"
                />
              </div>
              <div className="truncate px-2 py-1.5 font-mono text-[12px]">{vName}</div>
            </button>
          );
        })}
      </div>
    </div>
  );
}
