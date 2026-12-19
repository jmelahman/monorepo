// Constants, localStorage persistence and file signatures shared across the
// DiffPanel split files (DiffPanel, DiffStack, FileBlob, DiffFileTree,
// DiffReview). Split out of DiffPanel.tsx; no behavior change.
import { type FileDiffMetadata } from "@pierre/diffs";

export const SIDEBAR_COLLAPSED_KEY = "diff.sidebar.collapsed";
// Per-session prefix for the "Viewed" (GitHub-style) set. We persist a
// `{ path: signature }` map rather than a bare list so a viewed file can be
// auto-unmarked once its diff changes (see `fileSignature`).
const VIEWED_KEY_PREFIX = "diff.viewed.";

// Stable empty list so `useDeferredValue`'s initial value never changes identity
// and the first-mount defer below fires reliably.
export const EMPTY_FILES: FileDiffMetadata[] = [];

// A file's full-contents fetch (pairQ in DiffFileEntry) is gated on this set:
// only files that have scrolled within REVEAL_MARGIN of the viewport reveal and
// fetch. Opening a large diff therefore doesn't fire one whole-file fetch (and a
// second Shiki highlight pass) for every changed file at once — just the ones
// the user actually scrolls near. Sticky: a revealed path never drops, so
// scrolling a file out and back never re-fetches or re-highlights it.
export const EMPTY_REVEALED: ReadonlySet<string> = new Set();
// Reveal a file ~1.5 screens before it enters view, so its full-context fetch
// and re-highlight usually finish before the user reaches it.
export const REVEAL_MARGIN = "1200px 0px";

// Lines revealed per click on a collapsed-context "expand" separator. The
// library defaults to 100, which reveals most gaps in a single click and shoves
// the button far down the viewport; a small step keeps the control in view so
// you can fan it open a bit at a time (shift-click still expands the whole gap).
export const EXPAND_CONTEXT_LINES = 10;

// Soft-wrap long lines instead of the library's default per-pane horizontal
// scroll. In split view each side is only half the panel wide, and its
// scrollbar is a thin, hover-only bar at the bottom of the file — usually far
// off-screen — so long lines were effectively unreachable without a trackpad.
export const DIFF_OVERFLOW = "wrap";

// Re-skin @pierre/diffs to match the app. The library renders into shadow DOM
// and themes itself through `--diffs-*` custom properties; this CSS is injected
// into its top-priority `unsafe` layer. Custom properties inherit across the
// shadow boundary, so `var(--color-*)` resolves against the app's own tokens
// and automatically follows the active `data-theme`. Everything the library
// draws (line tints, gutters, separators) is color-mixed from `--diffs-bg`, so
// pinning that to `--color-bg` recolors the whole surface. Syntax token colors
// still come from the Shiki theme passed via `options.theme`.
export const DIFF_UNSAFE_CSS = `:host{
  --diffs-bg: var(--color-bg);
  --diffs-font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace;
  --diffs-header-font-family: ui-sans-serif, system-ui, sans-serif;
  --diffs-addition-color: #3fb950;
  --diffs-deletion-color: var(--color-danger);
  --diffs-modified-color: #58a6ff;
}
[data-diffs-header],
[data-diffs-header][data-sticky]{
  background-color: var(--color-surface);
  border-bottom: 1px solid var(--color-border);
}
/* "Viewed" collapse: hide the body (diff/blob rows and the rename banner) but
   keep the library's own header, so collapsing never changes the header's font
   or height. Toggled by a class on the shadow host (see DiffFileEntry), which
   leaves the options object untouched, so the file is not re-highlighted. */
:host(.diff-collapsed) [data-diff],
:host(.diff-collapsed) [data-file],
:host(.diff-collapsed) [data-file-info]{
  display: none;
}`;

export function loadSidebarCollapsed(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === "1";
  } catch {
    return false;
  }
}

// The persisted "Viewed" set for a session: a map of changed-file path to the
// signature the file had when it was marked viewed. Surviving across tab
// switches and reloads is the whole point — DiffPanel unmounts whenever the
// Diff tab loses focus, so in-component state alone wouldn't last.
export function loadViewed(sessionId: number): Record<string, string> {
  try {
    const raw = localStorage.getItem(VIEWED_KEY_PREFIX + sessionId);
    const parsed = raw ? JSON.parse(raw) : null;
    return parsed && typeof parsed === "object" ? (parsed as Record<string, string>) : {};
  } catch {
    return {};
  }
}

export function saveViewed(sessionId: number, viewed: Record<string, string>): void {
  try {
    localStorage.setItem(VIEWED_KEY_PREFIX + sessionId, JSON.stringify(viewed));
  } catch {
    // ignore (private mode / quota)
  }
}

// FNV-1a (32-bit). Cheap, dependency-free, and only ever run over a handful of
// files (the viewed set), so collision resistance is a non-issue here.
function hashString(s: string): number {
  let h = 0x811c9dc5;
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

// A signature that changes whenever the file's diff changes. `additionLines` /
// `deletionLines` hold the patch's actual content lines, so an in-place edit
// (even one that keeps the +/- counts identical) shifts the hash — which is how
// a "Viewed" mark gets cleared the moment the agent touches the file again.
export function fileSignature(f: FileDiffMetadata): string {
  const body = `${f.type}\u0000${f.prevName ?? ""}\u0000${f.additionLines.join("\n")}\u0000${f.deletionLines.join("\n")}`;
  return hashString(body).toString(36);
}
