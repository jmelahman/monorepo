import {
  parseDiffFromFile,
  type DiffLineAnnotation,
  type FileDiffMetadata,
  type SelectedLineRange,
} from "@pierre/diffs";
import { FileDiff } from "@pierre/diffs/react";
import { useQuery } from "@tanstack/react-query";
import { memo, useCallback, useMemo, useState } from "react";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { ScalarStore, useScalarSelector } from "@/store";
import { FileBlob, MetaHeaderBar, ViewToggle, ViewedToggle } from "./FileBlob";
import { InlineCommentBox, type ReviewAnchor, type ReviewSide } from "./InlineCommentBox";
import {
  commentStore,
  EMPTY_ANNOTATIONS,
  EMPTY_COMMENTS,
  type ReviewCallbacks,
  type ReviewState,
  snippetForRange,
} from "./DiffReview";
import {
  DIFF_OVERFLOW,
  DIFF_UNSAFE_CSS,
  EXPAND_CONTEXT_LINES,
  fileSignature,
} from "./diffPanelShared";

// DiffStack renders every changed file stacked vertically. It is memoized on
// its props so the active-file highlight — which changes on every scroll frame
// (held in DiffPanel, not here) — never re-renders the (expensive) file list.
// `viewFilePaths` / `viewedPaths` only change on a "View file" / "Viewed"
// toggle, so a toggle re-renders the stack but React reconciles by `key`,
// leaving the other files' FileDiff instances (and their Shiki highlight)
// untouched. Both `onToggle*` callbacks are stable across polls, so a fresh
// diff poll on its own never re-renders the stack.
export const DiffStack = memo(function DiffStack({
  files,
  sessionId,
  theme,
  themeType,
  viewFilePaths,
  viewedPaths,
  onToggleView,
  onToggleViewed,
  onAddComment,
  onUpdateComment,
  onDeleteComment,
  registerRef,
  revealStore,
}: {
  files: FileDiffMetadata[];
  sessionId: number;
  theme: string;
  themeType: "light" | "dark";
  viewFilePaths: ReadonlySet<string>;
  viewedPaths: ReadonlySet<string>;
  onToggleView: (path: string) => void;
  onToggleViewed: (path: string) => void;
  registerRef: (el: HTMLElement | null) => void;
  revealStore: ScalarStore<ReadonlySet<string>>;
} & ReviewCallbacks) {
  return (
    <>
      {files.map((f) => (
        <div
          key={f.name}
          data-path={f.name}
          ref={registerRef}
          className="border-b border-border last:border-b-0"
        >
          <DiffFileEntry
            file={f}
            sessionId={sessionId}
            theme={theme}
            themeType={themeType}
            viewFile={viewFilePaths.has(f.name)}
            viewed={viewedPaths.has(f.name)}
            onToggleView={onToggleView}
            onToggleViewed={onToggleViewed}
            onAddComment={onAddComment}
            onUpdateComment={onUpdateComment}
            onDeleteComment={onDeleteComment}
            revealStore={revealStore}
          />
        </div>
      ))}
    </>
  );
});

export type FileEntryProps = {
  file: FileDiffMetadata;
  sessionId: number;
  theme: string;
  themeType: "light" | "dark";
  viewFile: boolean;
  onToggleView: (path: string) => void;
  onToggleViewed: (path: string) => void;
};

// DiffFileEntry renders one file as either its diff or — when toggled — its
// whole contents (the "View file" blob view). A blob view is only offered for
// text files that still exist on the new side: binary/metadata-only changes
// (no hunks) and deletions have nothing to show as a file. When the file is
// marked "Viewed" the library's header stays exactly as-is and only the body is
// hidden (via the `diff-collapsed` host class), so the header's font and height
// never shift between states.
function DiffFileEntry({
  file,
  sessionId,
  theme,
  themeType,
  viewFile,
  viewed,
  onToggleView,
  onToggleViewed,
  onAddComment,
  onUpdateComment,
  onDeleteComment,
  revealStore,
}: FileEntryProps & {
  viewed: boolean;
  revealStore: ScalarStore<ReadonlySet<string>>;
} & ReviewCallbacks) {
  const canView = file.type !== "deleted" && file.hunks.length > 0;
  const viewedToggle = <ViewedToggle viewed={viewed} onToggle={() => onToggleViewed(file.name)} />;

  // Has this file scrolled near the viewport yet? Gates the full-contents fetch
  // below so a large diff doesn't fetch (and re-highlight) every file on open.
  // The selector returns a boolean, so this re-renders only on the open→revealed
  // flip — once — and never for reveals of other files.
  const revealed = useScalarSelector(
    revealStore,
    useCallback((v: ReadonlySet<string>) => v.has(file.name), [file.name]),
  );

  // A modified (or renamed-and-modified) text file has content on both sides, so
  // we can rebuild its diff from the full base+head contents and hand the library
  // every line — that's what backs its GitHub-style expand-up/down separators.
  // New/deleted files are entirely one-sided (nothing to expand into) and
  // binary/no-hunks files have no diff, so both keep the cheap patch-derived
  // metadata. The fetch is keyed by the file's signature (see fileSignature), so
  // it only re-runs when the file actually changes — not on every 4s diff poll —
  // and is gated to the live diff view (and to files scrolled near the viewport,
  // via `revealed`) so a blob/collapsed/far-offscreen file never pays the fetch
  // + whole-file highlight cost. Until it lands (or if it fails) we render the
  // patch metadata, so the diff still shows immediately, just without expansion.
  const expandable = file.hunks.length > 0 && file.type !== "new" && file.type !== "deleted";
  const oldName = file.prevName ?? file.name;
  const pairQ = useQuery({
    queryKey: queryKeys.sessionFileDiff(sessionId, file.name, fileSignature(file)),
    queryFn: () => api.getSessionFileDiff(sessionId, file.name, file.prevName ?? undefined),
    enabled: expandable && !viewFile && !viewed && revealed,
    staleTime: Number.POSITIVE_INFINITY,
  });
  const enriched = useMemo(() => {
    if (!pairQ.data) return null;
    try {
      const meta = parseDiffFromFile(
        { name: oldName, contents: pairQ.data.old_contents },
        { name: file.name, contents: pairQ.data.new_contents },
      );
      // A no-hunk result means the contents matched (e.g. a stale/odd read) —
      // fall back to the patch metadata rather than render an empty file.
      return meta.hunks.length > 0 ? meta : null;
    } catch {
      return null;
    }
  }, [pairQ.data, oldName, file.name]);

  // --- Review comments (live diff view only) ---
  // This file's comments, read from the shared store with a per-path selector.
  // The selector returns a stable array reference for files that didn't change,
  // so a comment edit on another file never re-renders (or re-highlights) this
  // one. EMPTY_COMMENTS keeps the no-comment case referentially stable too.
  const fileComments = useScalarSelector(
    commentStore,
    useCallback(
      (v: ReviewState) => v[sessionId]?.[file.name] ?? EMPTY_COMMENTS,
      [sessionId, file.name],
    ),
  );
  // The pending new-comment anchor (gutter click/drag). Local + ephemeral, so it
  // never touches the store or re-renders sibling files.
  const [draft, setDraft] = useState<ReviewAnchor | null>(null);

  // Controlled line-selection highlight. We drive it ourselves (rather than
  // letting the library own it) so the highlight can be cleared the moment the
  // drag ends — otherwise the blue selection would linger and never "blur" when
  // you click elsewhere. The library only renders the highlight from this
  // controlled value, so we feed `onLineSelectionChange` back into it for live
  // feedback during the drag, then clear it on release (see commitDraft).
  const [selection, setSelection] = useState<SelectedLineRange | null>(null);

  // One annotation per (side, line) carrying a comment or the draft. Memoized so
  // the array identity is stable across unrelated re-renders (e.g. the 4s poll);
  // a fresh array would make @pierre/diffs treat annotations as "changed" and
  // needlessly re-lay-out the file.
  const annotations = useMemo<DiffLineAnnotation[]>(() => {
    const seen = new Set<string>();
    const out: DiffLineAnnotation[] = [];
    const add = (side: ReviewSide, lineNumber: number) => {
      const key = `${side}:${lineNumber}`;
      if (seen.has(key)) return;
      seen.add(key);
      out.push({ side, lineNumber });
    };
    // Anchor at the range's end line so the box renders after the last selected
    // line (GitHub-style), instead of splitting the selection in the middle.
    for (const c of fileComments) add(c.anchor.side, c.anchor.endLine);
    if (draft) add(draft.side, draft.endLine);
    return out.length > 0 ? out : EMPTY_ANNOTATIONS;
  }, [fileComments, draft]);

  // Capture the code under a range at save time so the copied review carries the
  // exact lines reviewed. Prefer the full base/head contents already fetched for
  // expansion (pairQ) or derived (enriched); fall back to the one-sided patch
  // arrays for new/deleted files.
  const captureSnippet = useCallback(
    (anchor: ReviewAnchor): string => {
      const lines =
        anchor.side === "additions"
          ? pairQ.data
            ? pairQ.data.new_contents.split("\n")
            : (enriched?.additionLines ?? (file.type === "new" ? file.additionLines : null))
          : pairQ.data
            ? pairQ.data.old_contents.split("\n")
            : (enriched?.deletionLines ?? (file.type === "deleted" ? file.deletionLines : null));
      return lines ? snippetForRange(lines, anchor.startLine, anchor.endLine) : "";
    },
    [pairQ.data, enriched, file.type, file.additionLines, file.deletionLines],
  );

  // Open a draft comment over a selected range. Shared by both entry points:
  // the gutter "+" (click a line, or drag the gutter) and dragging across the
  // line-number column (which the library highlights live, since
  // `enableLineSelection` is on). Stable across polls (depends only on
  // file.name) so the FileDiff `options` object stays shallow-equal and never
  // forces a re-highlight.
  const openDraftFromRange = useCallback(
    (range: SelectedLineRange | null) => {
      if (!range) return;
      const side: ReviewSide = range.side ?? range.endSide ?? "additions";
      setDraft({
        path: file.name,
        side,
        startLine: Math.min(range.start, range.end),
        endLine: Math.max(range.start, range.end),
      });
    },
    [file.name],
  );

  // End of a selection gesture (line-number drag or gutter "+"): open the draft
  // and keep the range highlighted while the comment box is open, so you can see
  // exactly which lines you're commenting on. The highlight is cleared when the
  // draft closes (see the save/cancel handlers in renderAnnotation).
  const commitDraft = useCallback(
    (range: SelectedLineRange | null) => {
      setSelection(range);
      openDraftFromRange(range);
    },
    [openDraftFromRange],
  );

  // Close the draft and drop its highlight together.
  const closeDraft = useCallback(() => {
    setDraft(null);
    setSelection(null);
  }, []);

  // Renders the inline comment box(es) for one annotated line: any saved comments
  // there, plus the draft editor if the draft sits on this line.
  const renderAnnotation = useCallback(
    (a: DiffLineAnnotation) => {
      const here = fileComments.filter(
        (c) => c.anchor.side === a.side && c.anchor.endLine === a.lineNumber,
      );
      const draftHere =
        draft && draft.side === a.side && draft.endLine === a.lineNumber ? draft : null;
      return (
        <>
          {here.map((c) => (
            <InlineCommentBox
              key={c.id}
              comment={c}
              anchor={c.anchor}
              onSave={(body) => onUpdateComment(c.id, body)}
              onDelete={() => onDeleteComment(c.id)}
            />
          ))}
          {draftHere && (
            <InlineCommentBox
              key="draft"
              comment={null}
              anchor={draftHere}
              onSave={(body) => {
                onAddComment({
                  id: crypto.randomUUID(),
                  anchor: draftHere,
                  body,
                  snippet: captureSnippet(draftHere),
                  createdAt: Date.now(),
                });
                closeDraft();
              }}
              onCancel={closeDraft}
            />
          )}
        </>
      );
    },
    [
      fileComments,
      draft,
      onAddComment,
      onUpdateComment,
      onDeleteComment,
      captureSnippet,
      closeDraft,
    ],
  );

  if (file.hunks.length === 0) {
    return (
      <div>
        <MetaHeaderBar file={file}>{viewedToggle}</MetaHeaderBar>
        {!viewed && (
          <div className="px-4 py-2 text-sm text-fg-muted">
            No textual diff to display (binary file or metadata-only change).
          </div>
        )}
      </div>
    );
  }

  if (viewFile && canView) {
    return (
      <FileBlob
        file={file}
        sessionId={sessionId}
        theme={theme}
        themeType={themeType}
        viewed={viewed}
        onToggleView={onToggleView}
        onToggleViewed={onToggleViewed}
      />
    );
  }

  return (
    <FileDiff
      fileDiff={enriched ?? file}
      className={viewed ? "diff-collapsed" : undefined}
      lineAnnotations={annotations}
      renderAnnotation={renderAnnotation}
      selectedLines={selection}
      options={{
        diffStyle: "split",
        overflow: DIFF_OVERFLOW,
        theme,
        themeType,
        stickyHeader: true,
        expansionLineCount: EXPAND_CONTEXT_LINES,
        unsafeCSS: DIFF_UNSAFE_CSS,
        // Two ways to start a comment: the gutter "+" (click a line, or drag the
        // gutter), and dragging across the line-number column. enableLineSelection
        // gives the drag a live highlight; it only starts on the number column, so
        // selecting code text to copy still works. We control the selection
        // (selectedLines above) so it can be cleared on release: onLineSelectionChange
        // feeds the live highlight, commitDraft opens the box and clears it.
        enableGutterUtility: true,
        onGutterUtilityClick: commitDraft,
        enableLineSelection: true,
        onLineSelectionChange: setSelection,
        onLineSelectionEnd: commitDraft,
      }}
      renderHeaderMetadata={() => (
        <div className="flex items-center gap-1">
          {canView && <ViewToggle viewing={false} onClick={() => onToggleView(file.name)} />}
          {viewedToggle}
        </div>
      )}
      disableWorkerPool
    />
  );
}
