import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { api, attachmentUrl } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { isVideoPath, videoFirstFrameUrl } from "@/media";
import { ignoreNotFound } from "./studioHelpers";
import { pickStills } from "./studio/ticketPane";

// StillsSection mirrors native `render_ticket_info`'s stills: the latest
// still or clip (B) with a toggle to the earlier one (A), or an empty state.
export function StillsSection({ boardId, slug }: { boardId: number; slug: string }) {
  const [flip, setFlip] = useState<"a" | "b">("b");

  const fileQ = useQuery({
    queryKey: queryKeys.fileTicket(boardId, slug),
    queryFn: () => ignoreNotFound(() => api.getFileTicket(boardId, slug), null),
    retry: false,
    refetchInterval: 5000,
  });

  const rawAttachments = fileQ.data?.attachments;
  const pair = useMemo(() => pickStills(rawAttachments), [rawAttachments]);

  // B is the latest still; A is the earlier still (previous group's latest, or
  // the second-newest in a single group).
  const stillA = pair.a;
  const stillB = pair.b;
  const shown = flip === "a" && stillA ? stillA : (stillB ?? stillA);
  const shownUrl = shown ? attachmentUrl(boardId, slug, shown.index) : null;

  if (!shown || !shownUrl) {
    return (
      <div className="flex h-[220px] w-full items-center justify-center border border-border bg-[#0a0a0a] text-sm text-fg-dim">
        No stills yet
      </div>
    );
  }

  const shownCaption = shown.label;
  const isVideo = isVideoPath(shown.attachment.path);
  const hasBothStills = Boolean(stillA && stillB && stillA.index !== stillB.index);
  const showingA = hasBothStills && shown.index === stillA!.index;

  return (
    <div className="flex flex-col gap-3">
      {isVideo ? (
        <div className="flex w-full max-w-[392px] flex-col overflow-hidden border border-border bg-[#0a0a0a]">
          <video
            key={shownUrl}
            src={videoFirstFrameUrl(shownUrl)}
            controls
            preload="metadata"
            playsInline
            aria-label={shownCaption}
            className="aspect-video w-full bg-black object-contain"
          >
            <track kind="captions" />
          </video>
          <span className="truncate border-t border-border px-3 py-2 text-sm text-fg-soft">
            {shownCaption}
          </span>
        </div>
      ) : (
        <div className="relative aspect-video w-full max-w-[392px] overflow-hidden border border-border bg-[#0a0a0a]">
          <img
            src={shownUrl}
            alt={shownCaption}
            draggable={false}
            className="h-full w-full object-cover"
          />
          <span className="pointer-events-none absolute inset-x-0 bottom-0 truncate bg-gradient-to-t from-black/80 via-black/35 to-transparent px-3 pb-2.5 pt-6 text-sm text-fg-soft">
            {shownCaption}
          </span>
        </div>
      )}

      {hasBothStills && stillA && stillB && (
        <div className="flex flex-wrap items-center gap-3">
          <button
            type="button"
            aria-pressed={showingA}
            onClick={() => setFlip("a")}
            className={`border-b-2 bg-transparent pb-0.5 font-mono text-[12px] transition-colors ${
              showingA
                ? "border-accent-500 text-fg"
                : "border-transparent text-fg-dim hover:text-fg"
            }`}
          >
            A · {stillA.label}
          </button>
          <button
            type="button"
            aria-pressed={!showingA}
            onClick={() => setFlip("b")}
            className={`border-b-2 bg-transparent pb-0.5 font-mono text-[12px] transition-colors ${
              !showingA
                ? "border-accent-500 text-fg"
                : "border-transparent text-fg-dim hover:text-fg"
            }`}
          >
            B · {stillB.label}
          </button>
          <span className="ml-auto font-mono text-[12px] text-fg-dim">
            A is the earlier still, B the latest
          </span>
        </div>
      )}
    </div>
  );
}
