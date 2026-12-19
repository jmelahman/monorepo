import {
  type DiffsThemeNames,
  getFiletypeFromFileName,
  parsePatchFiles,
  preloadHighlighter,
  type FileDiffMetadata,
  type SupportedLanguages,
} from "@pierre/diffs";
import {
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { type Session } from "@/api/client";
import { useContrast } from "@/hooks/useContrast";
import { useSessionDiff } from "@/hooks/useSessionDiff";
import { useThemeMode } from "@/hooks/useThemeMode";
import { ScalarStore, useScalarSelector } from "@/store";
import { buildTree, flattenLeaves, TreeRows } from "./DiffFileTree";
import {
  addReviewComment,
  commentStore,
  CopyReviewButton,
  deleteReviewComment,
  EMPTY_COMMENTS,
  hydrateReview,
  type ReviewState,
  updateReviewComment,
} from "./DiffReview";
import { DiffStack } from "./DiffStack";
import { type ReviewComment } from "./InlineCommentBox";
import {
  EMPTY_FILES,
  EMPTY_REVEALED,
  fileSignature,
  loadSidebarCollapsed,
  loadViewed,
  REVEAL_MARGIN,
  saveViewed,
  SIDEBAR_COLLAPSED_KEY,
} from "./diffPanelShared";

export function DiffPanel({ session }: { session: Session }) {
  const { resolved } = useThemeMode();
  // Syntax colors come from the Shiki theme; the surrounding surface, gutters,
  // borders and accents are remapped to app tokens in DIFF_UNSAFE_CSS, which
  // already track `data-contrast` because the tokens themselves do. Pick the
  // high-contrast Shiki variant so the code text is HC-tuned to match.
  const highContrast = useContrast() === "high";
  const theme = `github-${resolved}${highContrast ? "-high-contrast" : ""}`;

  // Polls every 4s while mounted (the diff tab is open). SessionView keeps this
  // same cache entry warm in the background on other tabs, so opening the tab
  // usually renders from cache rather than waiting on a cold fetch.
  const diffQ = useSessionDiff(session.id);

  const files = useMemo<FileDiffMetadata[]>(() => {
    const patch = diffQ.data?.patch ?? "";
    if (!patch.trim()) return [];
    try {
      return parsePatchFiles(patch).flatMap((p) => p.files);
    } catch {
      return [];
    }
  }, [diffQ.data?.patch]);

  const tree = useMemo(() => buildTree(files), [files]);
  const orderedFiles = useMemo(() => flattenLeaves(tree), [tree]);

  // The distinct Shiki languages in this diff, as a stable comma-joined key.
  // `files` gets a fresh array identity on every 4s poll even when unchanged, so
  // keying the preload effect on this string (compared by value) keeps it from
  // re-firing each poll — it only runs when the set of languages actually shifts.
  const langKey = useMemo(() => {
    const set = new Set<SupportedLanguages>();
    for (const f of files) set.add(getFiletypeFromFileName(f.name));
    return Array.from(set).sort().join(",");
  }, [files]);

  // Warm the Shiki grammar + theme (and the Oniguruma WASM) for every language
  // in this diff as soon as the file list is known — in parallel, before the
  // deferred highlight pass below needs them. Otherwise each ~170 KB language
  // grammar chunk loads lazily mid-highlight, serially gating first paint of
  // highlighted code on the slowest grammar. The shared highlighter dedupes, so
  // this fetches each grammar once and the FileDiff renders reuse it.
  useEffect(() => {
    if (!langKey) return;
    const langs = langKey.split(",") as SupportedLanguages[];
    void preloadHighlighter({ themes: [theme as DiffsThemeNames], langs });
  }, [langKey, theme]);

  // Path → current metadata, for resolving a file by path when (un)marking it
  // viewed and when reconciling the persisted viewed set against a fresh poll.
  const byPath = useMemo(() => {
    const m = new Map<string, FileDiffMetadata>();
    for (const f of orderedFiles) m.set(f.name, f);
    return m;
  }, [orderedFiles]);
  // Keep the latest map reachable from `toggleViewed` without making that
  // callback depend on `byPath` — `byPath` gets a new identity every 4s poll,
  // and a changing `onToggleViewed` prop would defeat DiffStack's memo.
  // Synced in a layout effect (not during render), which still runs before any
  // user event can call `toggleViewed`.
  const byPathRef = useRef(byPath);
  useLayoutEffect(() => {
    byPathRef.current = byPath;
  }, [byPath]);

  // Highlighting every file (Shiki, on the main thread — `disableWorkerPool`) is
  // the expensive part of this panel. Defer it so the shell (sidebar + a
  // "Loading diff…" line) paints first and the diffs fill in via a non-blocking
  // transition. The `EMPTY_FILES` initial value forces the defer even on the
  // first mount when the patch is already warm in cache; otherwise the first
  // open would highlight every file synchronously and jank the tab switch. On
  // later polls `deferredFiles` holds the previous list, so a changed patch
  // re-renders in the background without flashing the placeholder.
  const deferredFiles = useDeferredValue(orderedFiles, EMPTY_FILES);

  // Paths the user has switched from the diff to a whole-file ("View file") view,
  // GitHub-style. Ephemeral (not persisted) and per-path, so toggling one file
  // leaves the rest as diffs. Each viewed file lazily fetches its full contents.
  const [viewFilePaths, setViewFilePaths] = useState<ReadonlySet<string>>(() => new Set());

  // The GitHub-style "Viewed" set: a `{ path: signature }` map persisted per
  // session. A viewed file hides its body but keeps its header. We keep the
  // signature so a later poll can tell whether the file changed since it was
  // marked, and auto-unmark it if so (the effect below).
  const [viewed, setViewed] = useState<Record<string, string>>(() => loadViewed(session.id));
  // Latest viewed map reachable from the stable `toggleViewed` callback, so it
  // can tell collapse from expand without taking `viewed` as a dependency.
  const viewedRef = useRef(viewed);
  useLayoutEffect(() => {
    viewedRef.current = viewed;
  }, [viewed]);

  // The panel is reused (not remounted) across sessions within a ticket — e.g.
  // a restart swaps in a new session id — so re-hydrate the viewed set from its
  // new key. Done during render (React's "adjust state when a prop changes"
  // pattern) rather than in an effect, so the reconcile effect below validates
  // the freshly-loaded set against the current diff in the same commit.
  const [viewedSessionId, setViewedSessionId] = useState(session.id);
  if (viewedSessionId !== session.id) {
    setViewedSessionId(session.id);
    setViewed(loadViewed(session.id));
  }

  // Auto-unmark: drop any viewed file that has since changed (signature differs)
  // or vanished from the diff. Re-derived when a poll changes `byPath` (or the
  // set itself changes), but only hashes the viewed files, so it stays cheap.
  // Applied during render rather than from an effect.
  const reconciledViewed = useMemo(() => {
    const entries = Object.entries(viewed);
    if (entries.length === 0) return viewed;
    let changed = false;
    const next: Record<string, string> = {};
    for (const [path, sig] of entries) {
      const f = byPath.get(path);
      if (f && fileSignature(f) === sig) next[path] = sig;
      else changed = true;
    }
    return changed ? next : viewed;
  }, [viewed, byPath]);
  if (reconciledViewed !== viewed) setViewed(reconciledViewed);

  // Persist the viewed set for its session whenever it changes (toggle or
  // auto-unmark). `viewedSessionId` moves in the same render as `viewed`, so
  // a session swap never writes one session's set under the other's key.
  useEffect(() => {
    saveViewed(viewedSessionId, viewed);
  }, [viewedSessionId, viewed]);

  const viewedPaths = useMemo<ReadonlySet<string>>(() => new Set(Object.keys(viewed)), [viewed]);

  const [collapsed, setCollapsed] = useState(loadSidebarCollapsed);
  // The file currently scrolled to the top of the viewport, highlighted in the
  // sidebar. Tracked separately from the heavy diff stack so scroll updates
  // only re-render the sidebar.
  const [activePath, setActivePath] = useState<string | null>(() => orderedFiles[0]?.name ?? null);
  // Default back to the first file whenever the diff changes; adjusted during
  // render rather than in an effect. The layout-dependent recompute still runs
  // in the effect below, once the new diffs have painted.
  const [activeFor, setActiveFor] = useState(orderedFiles);
  if (activeFor !== orderedFiles) {
    setActiveFor(orderedFiles);
    setActivePath(orderedFiles[0]?.name ?? null);
  }

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const fileRefs = useRef<Map<string, HTMLElement>>(new Map());
  const rafRef = useRef(0);

  // Paths that have scrolled near the viewport; gates each file's full-contents
  // fetch (see EMPTY_REVEALED / REVEAL_MARGIN). A ScalarStore (not state) so a
  // reveal re-renders only the one DiffFileEntry that just came into view — via
  // its useScalarSelector — and never the memoized DiffStack. Survives the
  // cross-session panel reuse; a stale path just means a same-named file in the
  // next session reveals eagerly (harmless — pairQ is keyed by session+signature).
  const [revealStore] = useState(() => new ScalarStore<ReadonlySet<string>>(EMPTY_REVEALED));
  const revealObserverRef = useRef<IntersectionObserver | null>(null);

  const toggleCollapsed = () => {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? "1" : "0");
      } catch {
        // ignore
      }
      return next;
    });
  };

  // A single stable ref callback keyed off `data-path`, so the memoized diff
  // stack never sees a changing prop. Stale entries for removed files are never
  // read (we only iterate the current `orderedFiles`). `revealStore` is stable
  // (useState), so depending on it keeps this callback's identity stable too.
  const registerRef = useCallback(
    (el: HTMLElement | null) => {
      const path = el?.dataset.path;
      if (!el || !path) return;
      fileRefs.current.set(path, el);
      // Watch newly-mounted wrappers for viewport entry. Already-revealed paths
      // are sticky (the observer unobserves on first hit), so skip re-observing.
      if (!revealStore.get().has(path)) revealObserverRef.current?.observe(el);
    },
    [revealStore],
  );

  // One IntersectionObserver per panel, rooted at the scroll container, that
  // flips a file's path into `revealStore` the first time it nears the
  // viewport. registerRef observes wrappers as they mount; this also sweeps any
  // already mounted when the effect runs, since the deferred file stack can
  // commit on either side of it. Sticky: unobserve on first intersection so a
  // file scrolled out and back never re-fetches.
  useEffect(() => {
    const root = scrollRef.current;
    if (!root) return;
    const obs = new IntersectionObserver(
      (entries) => {
        const cur = revealStore.get();
        let next: Set<string> | null = null;
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          const el = entry.target as HTMLElement;
          const path = el.dataset.path;
          if (!path) continue;
          obs.unobserve(el);
          if (cur.has(path)) continue;
          if (!next) next = new Set(cur);
          next.add(path);
        }
        if (next) revealStore.set(next);
      },
      { root, rootMargin: REVEAL_MARGIN },
    );
    revealObserverRef.current = obs;
    for (const el of fileRefs.current.values()) {
      if (!revealStore.get().has(el.dataset.path ?? "")) obs.observe(el);
    }
    return () => {
      obs.disconnect();
      revealObserverRef.current = null;
    };
  }, [revealStore]);

  // Mark the last file whose top has reached (or passed) the viewport top as
  // active — same behavior as GitHub's "Files changed" sidebar.
  const updateActive = useCallback(() => {
    const container = scrollRef.current;
    if (!container) return;
    const top = container.getBoundingClientRect().top;
    let current: string | null = null;
    for (const f of orderedFiles) {
      const el = fileRefs.current.get(f.name);
      if (!el) continue;
      if (el.getBoundingClientRect().top - top <= 8) current = f.name;
      else break;
    }
    setActivePath(current ?? orderedFiles[0]?.name ?? null);
  }, [orderedFiles]);

  const onScroll = () => {
    if (rafRef.current) return;
    rafRef.current = requestAnimationFrame(() => {
      rafRef.current = 0;
      updateActive();
    });
  };

  // Recompute the active file once the diffs have laid out (file heights aren't
  // known until the first paint after a diff changes).
  useEffect(() => {
    const id = requestAnimationFrame(() => updateActive());
    return () => cancelAnimationFrame(id);
  }, [orderedFiles, updateActive]);

  const scrollToFile = useCallback((path: string, behavior: ScrollBehavior = "smooth") => {
    const container = scrollRef.current;
    const el = fileRefs.current.get(path);
    if (!container || !el) return;
    const top =
      el.getBoundingClientRect().top - container.getBoundingClientRect().top + container.scrollTop;
    container.scrollTo({ top, behavior });
    setActivePath(path);
  }, []);

  // Toggle a file between its diff and whole-file ("View file") view. Swapping
  // the body changes the file's height — collapsing a long blob back to its
  // diff pulls everything below it up — so once the new layout commits (next
  // frame) re-anchor the toggled file's header to the top, rather than leaving
  // the user scrolled into whatever shifted into view. The jump is instant, not
  // smooth: the body teleports in place, so there's no motion to animate along.
  const toggleFileView = useCallback(
    (path: string) => {
      setViewFilePaths((prev) => {
        const next = new Set(prev);
        if (next.has(path)) next.delete(path);
        else next.add(path);
        return next;
      });
      requestAnimationFrame(() => scrollToFile(path, "instant"));
    },
    [scrollToFile],
  );

  // Mark/unmark a file "Viewed". Marking hides its body (and captures its
  // current signature so it auto-unmarks on later edits); unmarking reveals
  // whatever view — diff or blob — it had.
  //
  // Re-anchor the file's header to the top only when *collapsing*: the body
  // above the fold vanishes, so without this the content below would jump up
  // under the cursor. When *expanding* we deliberately don't scroll — the newly
  // revealed diff should grow in place below its header, leaving the rest of the
  // page where it was. (Scrolling there fought the user when un-viewing several
  // files: each reveal yanked the viewport away and shoved the others off-screen.)
  const toggleViewed = useCallback(
    (path: string) => {
      const collapsing = !(path in viewedRef.current);
      setViewed((prev) => {
        const next = { ...prev };
        if (path in next) {
          delete next[path];
        } else {
          const f = byPathRef.current.get(path);
          if (!f) return prev;
          next[path] = fileSignature(f);
        }
        return next;
      });
      if (collapsing) requestAnimationFrame(() => scrollToFile(path, "instant"));
    },
    [scrollToFile],
  );

  // Review comments for this session, grouped by path. Read here only to drive
  // the sidebar's "Copy review" button + count; the per-file comment boxes
  // subscribe independently inside DiffFileEntry, so a comment change never
  // re-renders the memoized DiffStack.
  const reviewByPath = useScalarSelector(
    commentStore,
    useCallback((v: ReviewState) => v[session.id], [session.id]),
  );
  const allComments = useMemo(
    () => (reviewByPath ? Object.values(reviewByPath).flat() : EMPTY_COMMENTS),
    [reviewByPath],
  );

  // Load persisted comments into the store on mount and whenever the panel is
  // reused for a new session (mirrors the "Viewed" re-hydrate above).
  useEffect(() => {
    hydrateReview(session.id);
  }, [session.id]);

  // Stable across polls (depend only on session.id, like toggleViewed) so
  // threading them through DiffStack never busts its memo.
  const onAddComment = useCallback(
    (c: ReviewComment) => addReviewComment(session.id, c),
    [session.id],
  );
  const onUpdateComment = useCallback(
    (id: string, body: string) => updateReviewComment(session.id, id, body),
    [session.id],
  );
  const onDeleteComment = useCallback(
    (id: string) => deleteReviewComment(session.id, id),
    [session.id],
  );

  if (diffQ.isLoading) {
    return <p className="p-4 text-sm text-fg-muted">Loading diff…</p>;
  }
  if (diffQ.error) {
    return <p className="p-4 text-sm text-danger">Couldn't load the diff.</p>;
  }
  if (orderedFiles.length === 0) {
    return <p className="p-4 text-sm text-fg-muted">No changes yet.</p>;
  }

  return (
    <div className="flex h-full min-h-0">
      {collapsed ? (
        <button
          type="button"
          onClick={toggleCollapsed}
          title="Show changed files"
          aria-label="Show changed files"
          aria-expanded={false}
          className="flex h-full w-6 shrink-0 items-center justify-center border-r border-border bg-bg text-fg-muted hover:bg-surface-2 hover:text-fg"
        >
          <span aria-hidden>▶</span>
        </button>
      ) : (
        <aside className="flex w-64 shrink-0 flex-col border-r border-border bg-bg text-sm">
          <div className="sticky top-0 z-(--z-raised) flex min-h-11 items-center border-b border-border bg-bg px-3">
            <h2 className="text-[13px] font-semibold uppercase tracking-wide text-fg-muted">
              Changed files
            </h2>
            <span className="ml-2 text-xs text-fg-muted">{orderedFiles.length}</span>
            <div className="ml-auto flex items-center gap-1">
              {allComments.length > 0 && (
                <CopyReviewButton session={session} comments={allComments} />
              )}
              <button
                type="button"
                onClick={toggleCollapsed}
                title="Hide changed files"
                aria-label="Hide changed files"
                aria-expanded={true}
                className="rounded px-1 text-fg-muted hover:bg-surface-2 hover:text-fg"
              >
                <span aria-hidden>◀</span>
              </button>
            </div>
          </div>
          <div className="flex-1 overflow-y-auto [scrollbar-gutter:stable]">
            <TreeRows
              nodes={tree}
              depth={0}
              selected={activePath}
              viewedPaths={viewedPaths}
              onSelect={scrollToFile}
            />
          </div>
        </aside>
      )}
      <div
        ref={scrollRef}
        onScroll={onScroll}
        className="min-w-0 flex-1 overflow-auto [scrollbar-gutter:stable]"
      >
        {deferredFiles.length === 0 ? (
          <p className="p-4 text-sm text-fg-muted">Loading diff…</p>
        ) : (
          <DiffStack
            files={deferredFiles}
            sessionId={session.id}
            theme={theme}
            themeType={resolved}
            viewFilePaths={viewFilePaths}
            viewedPaths={viewedPaths}
            onToggleView={toggleFileView}
            onToggleViewed={toggleViewed}
            onAddComment={onAddComment}
            onUpdateComment={onUpdateComment}
            onDeleteComment={onDeleteComment}
            registerRef={registerRef}
            revealStore={revealStore}
          />
        )}
      </div>
    </div>
  );
}
