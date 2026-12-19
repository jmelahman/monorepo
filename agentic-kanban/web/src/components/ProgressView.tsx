import { useMemo, useState } from "react";
import { attachmentUrl, type ProgressStill } from "@/api/client";

export type BoardProgressStill = {
  boardId: number;
  still: ProgressStill;
};

export function formatShortDate(iso: string): string {
  const datePart = iso.split("T")[0]?.trim() ?? "";
  const [year, month, day] = datePart.split("-");
  const monthIdx = Number(month) - 1;
  const dayNum = Number(day);
  if (
    !year ||
    !month ||
    !day ||
    !Number.isInteger(monthIdx) ||
    monthIdx < 0 ||
    monthIdx > 11 ||
    !Number.isFinite(dayNum)
  ) {
    return "";
  }
  const months = [
    "Jan",
    "Feb",
    "Mar",
    "Apr",
    "May",
    "Jun",
    "Jul",
    "Aug",
    "Sep",
    "Oct",
    "Nov",
    "Dec",
  ];
  return `${months[monthIdx]} ${dayNum}, ${year}`;
}

export function versionLabel(still: ProgressStill, idx: number): string {
  const trimmed = still.group?.trim();
  return trimmed ? trimmed : `v${idx + 1}`;
}

export type CaptionGroup = {
  key: string;
  label: string;
  items: BoardProgressStill[];
};

export function groupByCaption(stills: BoardProgressStill[]): CaptionGroup[] {
  const map = new Map<string, CaptionGroup>();
  for (const item of stills) {
    const label = item.still.caption.trim();
    const key = label.toLowerCase();
    if (!key) continue;
    const existing = map.get(key);
    if (existing) {
      existing.items.push(item);
    } else {
      map.set(key, { key, label, items: [item] });
    }
  }
  return [...map.values()];
}

export function stillKey(item: BoardProgressStill): string {
  return `${item.boardId}-${item.still.slug}-${item.still.index}-${item.still.added}`;
}

// visibleStills drops stills whose image failed to load. The server already
// leaves out stills whose file is gone; this covers one removed after the list
// was fetched, so the timeline never shows a broken tile.
export function visibleStills(
  stills: BoardProgressStill[],
  broken: ReadonlySet<string>,
): BoardProgressStill[] {
  if (broken.size === 0) return stills;
  return stills.filter((item) => !broken.has(stillKey(item)));
}

export function ProgressView({
  stills,
  currentSlug,
}: {
  stills: BoardProgressStill[];
  currentSlug?: string;
}) {
  const [broken, setBroken] = useState<ReadonlySet<string>>(() => new Set());
  const markBroken = (item: BoardProgressStill) => {
    const key = stillKey(item);
    setBroken((prev) => (prev.has(key) ? prev : new Set(prev).add(key)));
  };
  const shown = useMemo(() => visibleStills(stills, broken), [stills, broken]);
  const groups = useMemo(() => groupByCaption(shown), [shown]);
  const [chosenKey, setChosenKey] = useState<string | null>(null);
  const [selectedVersionIdx, setSelectedVersionIdx] = useState<number | null>(null);

  const defaultKey = useMemo(() => {
    if (currentSlug) {
      const match = groups.find((g) => g.items.some((i) => i.still.slug === currentSlug));
      if (match) return match.key;
    }
    return groups[0]?.key ?? "";
  }, [groups, currentSlug]);

  const activeKey = chosenKey && groups.some((g) => g.key === chosenKey) ? chosenKey : defaultKey;
  const activeGroup = groups.find((g) => g.key === activeKey) ?? null;

  if (!activeGroup || activeGroup.items.length === 0) {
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
  const chosenName = versionLabel(chosen.still, versionIdx);
  const formattedDate = formatShortDate(chosen.still.added);

  const selectVersion = (idx: number) => {
    setSelectedVersionIdx(Math.max(0, Math.min(items.length - 1, idx)));
  };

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

      <div className="flex flex-wrap items-start gap-5">
        <div className="relative aspect-video min-w-0 max-w-[900px] flex-1 shrink-0 overflow-hidden border border-border bg-bg">
          <img
            src={attachmentUrl(chosen.boardId, chosen.still.slug, chosen.still.index)}
            alt={`${chosen.still.caption} (${chosenName})`}
            onError={() => markBroken(chosen)}
            className="h-full w-full object-cover"
          />
          <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 font-mono text-sm text-fg-soft">
            {chosenName}
          </div>
        </div>

        <div className="ml-auto w-[280px] shrink-0 pt-1">
          <div className="font-mono text-[13px] text-fg-muted">{chosenName}</div>
          <div className="mt-1 text-[18px] leading-snug text-fg">{chosen.still.title}</div>
          {formattedDate && (
            <div className="mt-2 font-mono text-[12px] text-fg-dim">{formattedDate}</div>
          )}
          {chosen.still.slug && (
            <div className="mt-1 break-all font-mono text-[12px] text-fg-dim">
              {chosen.still.slug}
            </div>
          )}
          {items.length > 1 && (
            <div className="mt-3 flex gap-2">
              <button
                type="button"
                onClick={() => selectVersion(versionIdx - 1)}
                disabled={versionIdx <= 0}
                className="h-7 border border-border-strong bg-surface px-3 font-mono text-[12px] text-fg hover:border-fg disabled:cursor-default disabled:opacity-50"
              >
                ← Prev
              </button>
              <button
                type="button"
                onClick={() => selectVersion(versionIdx + 1)}
                disabled={versionIdx + 1 >= items.length}
                className="h-7 border border-border-strong bg-surface px-3 font-mono text-[12px] text-fg hover:border-fg disabled:cursor-default disabled:opacity-50"
              >
                Next →
              </button>
            </div>
          )}
        </div>
      </div>

      {items.length > 1 && (
        <div className="flex items-center gap-3">
          <span className="shrink-0 pt-0.5 font-mono text-[11px] uppercase tracking-[0.08em] text-fg-muted">
            Timeline
          </span>
          <input
            type="range"
            aria-label="Timeline"
            min={0}
            max={items.length - 1}
            step={1}
            value={versionIdx}
            onChange={(e) => selectVersion(Number(e.target.value))}
            className="h-1 min-w-0 flex-1 cursor-pointer [accent-color:var(--color-fg)]"
          />
          <span className="shrink-0 font-mono text-[12px] text-fg-dim">
            {versionIdx + 1} / {items.length}
          </span>
        </div>
      )}

      <div className="grid w-full grid-cols-2 gap-2.5 md:grid-cols-3 lg:grid-cols-5">
        {items.map((item, idx) => {
          const isCur = idx === versionIdx;
          const vName = versionLabel(item.still, idx);
          return (
            <button
              key={stillKey(item)}
              type="button"
              onClick={() => selectVersion(idx)}
              title={`${vName} — ${item.still.title}`}
              aria-current={isCur ? "true" : undefined}
              className={`border bg-transparent p-0 text-left ${
                isCur
                  ? "border-fg text-fg"
                  : "border-border text-fg-muted hover:border-border-strong hover:text-fg"
              }`}
            >
              <div className="aspect-video w-full overflow-hidden bg-[#0a0a0a]">
                <img
                  src={attachmentUrl(item.boardId, item.still.slug, item.still.index)}
                  alt={`${item.still.caption} (${vName})`}
                  loading="lazy"
                  onError={() => markBroken(item)}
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
