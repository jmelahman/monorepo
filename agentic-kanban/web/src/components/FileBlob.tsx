// The "View file" blob view and the file-header chrome (MetaHeaderBar plus the
// ViewToggle/ViewedToggle controls) shared by the diff and blob views.
// Split out of DiffPanel.tsx.
import { type FileDiffMetadata } from "@pierre/diffs";
import { File } from "@pierre/diffs/react";
import { useQuery } from "@tanstack/react-query";
import { type ReactNode } from "react";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { type FileEntryProps } from "./DiffStack";
import { DIFF_OVERFLOW, DIFF_UNSAFE_CSS } from "./diffPanelShared";

function displayPath(f: FileDiffMetadata): string {
  return f.prevName ? `${f.prevName} → ${f.name}` : f.name;
}

// FileBlob fetches the file's current working-tree contents and renders them as
// a plain, syntax-highlighted file (no diff coloring), like GitHub's "View
// file". The fetch is cached per (session, path); it is a point-in-time
// snapshot and does not poll, so heavy in-progress edits won't thrash it.
export function FileBlob({
  file,
  sessionId,
  theme,
  themeType,
  viewed,
  onToggleView,
  onToggleViewed,
}: Omit<FileEntryProps, "viewFile"> & { viewed: boolean }) {
  const back = () => onToggleView(file.name);
  const markViewed = () => onToggleViewed(file.name);
  const q = useQuery({
    queryKey: queryKeys.sessionFile(sessionId, file.name),
    queryFn: () => api.getSessionFile(sessionId, file.name),
    staleTime: 10_000,
  });

  if (q.isPending) {
    return (
      <BlobBar file={file} viewed={viewed} onToggleView={back} onToggleViewed={markViewed}>
        <span className="text-fg-muted">Loading file…</span>
      </BlobBar>
    );
  }
  if (q.isError || !q.data) {
    return (
      <BlobBar file={file} viewed={viewed} onToggleView={back} onToggleViewed={markViewed}>
        <span className="text-danger">Couldn't load file.</span>
      </BlobBar>
    );
  }

  return (
    <File
      file={{ name: file.name, contents: q.data.contents }}
      className={viewed ? "diff-collapsed" : undefined}
      options={{
        overflow: DIFF_OVERFLOW,
        theme,
        themeType,
        stickyHeader: true,
        unsafeCSS: DIFF_UNSAFE_CSS,
      }}
      renderHeaderMetadata={() => (
        <div className="flex items-center gap-1">
          <ViewToggle viewing onClick={back} />
          <ViewedToggle viewed={viewed} onToggle={markViewed} />
        </div>
      )}
      disableWorkerPool
    />
  );
}

// MetaHeaderBar reproduces the @pierre/diffs file header for the two cases the
// library draws no header of its own — the no-hunks notice and the blob
// loading/error states. It matches the library's metrics (16px inline padding,
// a 44px min-height = 1lh@20px + 24px, a sans 13px title) plus our surface /
// border skin from DIFF_UNSAFE_CSS, so the "Viewed" toggle and the filename
// line up with every other file's header instead of sitting slightly inset.
export function MetaHeaderBar({ file, children }: { file: FileDiffMetadata; children: ReactNode }) {
  return (
    <div className="sticky top-0 z-(--z-raised) flex min-h-11 items-center gap-2 border-b border-border bg-surface px-4">
      <span
        className="min-w-0 flex-1 truncate font-sans text-[13px] leading-5 text-fg"
        title={displayPath(file)}
      >
        {displayPath(file)}
      </span>
      {children}
    </div>
  );
}

// BlobBar is a stand-in for the blob view's loading/error states, so the "View
// diff" / "Viewed" toggles stay reachable before the File component (which draws
// its own header) has any contents to render. It uses MetaHeaderBar so this
// placeholder header is identical to the real one that replaces it on load.
function BlobBar({
  file,
  viewed,
  onToggleView,
  onToggleViewed,
  children,
}: {
  file: FileDiffMetadata;
  viewed: boolean;
  onToggleView: () => void;
  onToggleViewed: () => void;
  children: ReactNode;
}) {
  return (
    <div>
      <MetaHeaderBar file={file}>
        <div className="flex items-center gap-1">
          <ViewToggle viewing onClick={onToggleView} />
          <ViewedToggle viewed={viewed} onToggle={onToggleViewed} />
        </div>
      </MetaHeaderBar>
      {!viewed && <div className="px-4 py-2 text-sm">{children}</div>}
    </div>
  );
}

// ViewToggle is the per-file "View file" / "View diff" switch. The library
// projects it (light DOM) into the file header's metadata slot, so it styles
// with the app's own tokens and its onClick behaves like any React handler.
export function ViewToggle({ viewing, onClick }: { viewing: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="rounded px-1.5 py-0.5 text-[11px] text-fg-muted hover:bg-surface-2 hover:text-fg"
    >
      {viewing ? "View diff" : "View file"}
    </button>
  );
}

// ViewedToggle is the GitHub-style "Viewed" checkbox. Like ViewToggle it's
// projected (light DOM) into a file header's metadata slot, so it styles with
// the app's tokens and its onChange behaves like any React handler. Checking it
// collapses the file; the checkbox uses the addition green to read as "done".
export function ViewedToggle({ viewed, onToggle }: { viewed: boolean; onToggle: () => void }) {
  return (
    <label
      className="flex shrink-0 cursor-pointer select-none items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-fg-muted hover:bg-surface-2 hover:text-fg"
      title={viewed ? "Marked viewed. Click to expand" : "Collapse and mark viewed"}
    >
      <input type="checkbox" checked={viewed} onChange={onToggle} className="h-3 w-3" />
      Viewed
    </label>
  );
}
