// The diff review-comment layer: the per-session comment store persisted in
// localStorage, the snippet/review-text builders, and the sidebar copy button.
// Split out of DiffPanel.tsx; see InlineCommentBox.tsx for the comment UI.
import { type DiffLineAnnotation } from "@pierre/diffs";
import { type Session, type Ticket } from "@/api/client";
import { useCopyFeedback } from "@/hooks/useCopyFeedback";
import { CheckIcon, CopyIcon } from "@/icons";
import { ScalarStore, useTicket } from "@/store";
import { lineRangeLabel, type ReviewComment } from "./InlineCommentBox";

// ---------------------------------------------------------------------------
// Review comments
//
// A lightweight, GitHub-style review layer: the user attaches freeform comments
// to diff lines, then copies them all (with the code they reference) as one
// plaintext block to paste into an agent. Comments persist per-session in
// localStorage, like the "Viewed" set above.
// ---------------------------------------------------------------------------

const COMMENTS_KEY_PREFIX = "diff.review.";
// Stable empties so per-file selectors / annotation arrays keep referential
// identity when a file has nothing — see the perf notes on `commentStore`.
export const EMPTY_COMMENTS: ReviewComment[] = [];
export const EMPTY_ANNOTATIONS: DiffLineAnnotation[] = [];

// sessionId -> (file path -> its comments). Grouping by path is deliberate: a
// per-path selector returns the *same array reference* for files that didn't
// change, so `useScalarSelector` (which bails via `Object.is`) re-renders only
// the one DiffFileEntry whose comments changed — never the others, and never
// the memoized DiffStack. This is what keeps adding a comment on file A from
// re-rendering (and re-highlighting) file B.
export type ReviewState = Record<number, Record<string, ReviewComment[]>>;
export const commentStore = new ScalarStore<ReviewState>({});

function loadReview(sessionId: number): Record<string, ReviewComment[]> {
  try {
    const raw = localStorage.getItem(COMMENTS_KEY_PREFIX + sessionId);
    const parsed = raw ? JSON.parse(raw) : null;
    return parsed && typeof parsed === "object" ? (parsed as Record<string, ReviewComment[]>) : {};
  } catch {
    return {};
  }
}

function saveReview(sessionId: number, byPath: Record<string, ReviewComment[]>): void {
  try {
    localStorage.setItem(COMMENTS_KEY_PREFIX + sessionId, JSON.stringify(byPath));
  } catch {
    // ignore (private mode / quota)
  }
}

// Load a session's persisted comments into the store. Idempotent — runs on
// mount and whenever the panel is reused for a new session id.
export function hydrateReview(sessionId: number): void {
  commentStore.set((prev) => ({ ...prev, [sessionId]: loadReview(sessionId) }));
}

export function addReviewComment(sessionId: number, comment: ReviewComment): void {
  commentStore.set((prev) => {
    const session = prev[sessionId] ?? {};
    const path = comment.anchor.path;
    const next = { ...session, [path]: [...(session[path] ?? EMPTY_COMMENTS), comment] };
    saveReview(sessionId, next);
    return { ...prev, [sessionId]: next };
  });
}

// Rebuild a session's path map, touching only the path that owns `id` so every
// other path's array keeps its identity (and its DiffFileEntry stays put).
function mutateReview(
  sessionId: number,
  id: string,
  fn: (list: ReviewComment[]) => ReviewComment[],
): void {
  commentStore.set((prev) => {
    const session = prev[sessionId];
    if (!session) return prev;
    let changed = false;
    const next: Record<string, ReviewComment[]> = {};
    for (const [path, list] of Object.entries(session)) {
      if (list.some((c) => c.id === id)) {
        const updated = fn(list);
        if (updated.length > 0) next[path] = updated;
        changed = true;
      } else {
        next[path] = list;
      }
    }
    if (!changed) return prev;
    saveReview(sessionId, next);
    return { ...prev, [sessionId]: next };
  });
}

export function updateReviewComment(sessionId: number, id: string, body: string): void {
  mutateReview(sessionId, id, (list) => list.map((c) => (c.id === id ? { ...c, body } : c)));
}

export function deleteReviewComment(sessionId: number, id: string): void {
  mutateReview(sessionId, id, (list) => list.filter((c) => c.id !== id));
}

// How many of a range's code lines to show before eliding the middle, so a
// comment on a 200-line range doesn't paste an unreadable wall of code.
const SNIPPET_HEAD = 12;
const SNIPPET_TAIL = 8;

// Render code lines [start, end] (1-based, inclusive) with line-number prefixes,
// matching the fenced block in the copied review. Long ranges are elided.
export function snippetForRange(lines: string[], start: number, end: number): string {
  const lo = Math.max(1, start);
  const hi = Math.min(lines.length, end);
  if (hi < lo) return "";
  const fmt = (i: number) => `${i}  ${lines[i - 1]}`;
  const total = hi - lo + 1;
  if (total <= SNIPPET_HEAD + SNIPPET_TAIL + 1) {
    const out: string[] = [];
    for (let i = lo; i <= hi; i++) out.push(fmt(i));
    return out.join("\n");
  }
  const head: string[] = [];
  for (let i = lo; i < lo + SNIPPET_HEAD; i++) head.push(fmt(i));
  const tail: string[] = [];
  for (let i = hi - SNIPPET_TAIL + 1; i <= hi; i++) tail.push(fmt(i));
  return [...head, `… (${total - SNIPPET_HEAD - SNIPPET_TAIL} more lines)`, ...tail].join("\n");
}

// buildReviewText turns the session's comments into the single plaintext block
// copied to the clipboard. One block per comment, sorted by path then line, with
// the referenced code fenced inline and a trailing instruction for the agent.
function buildReviewText(
  session: Session,
  ticket: Ticket | undefined,
  comments: ReviewComment[],
): string {
  const sorted = [...comments].sort((a, b) => {
    const byPath = a.anchor.path.localeCompare(b.anchor.path);
    return byPath !== 0 ? byPath : a.anchor.startLine - b.anchor.startLine;
  });
  const header = [
    `Code review: ${ticket?.title ?? "(untitled)"}`,
    `Branch: ${session.branch_name}`,
  ];
  const blocks = sorted.map((c) => {
    const parts = [`Path: ${c.anchor.path}`, `Line: ${lineRangeLabel(c.anchor)}`, ""];
    if (c.snippet) parts.push("```", c.snippet, "```", "");
    parts.push(c.body);
    return parts.join("\n");
  });
  const footer = "How can I resolve these? If you propose a fix, please make it concise.";
  return [header.join("\n"), ...blocks, footer].join("\n\n---\n\n");
}

// Stable callbacks for the review layer. Kept separate from FileEntryProps so
// FileBlob (which has no comment UI) doesn't inherit them.
export type ReviewCallbacks = {
  onAddComment: (comment: ReviewComment) => void;
  onUpdateComment: (id: string, body: string) => void;
  onDeleteComment: (id: string) => void;
};

// CopyReviewButton copies every review comment in the session — each with its
// path, line range, the referenced code, and a trailing instruction — as one
// plaintext block to paste into an agent. Lives in the sidebar header and only
// renders when the session has at least one comment.
export function CopyReviewButton({
  session,
  comments,
}: {
  session: Session;
  comments: ReviewComment[];
}) {
  const { copied, markCopied } = useCopyFeedback(1500);
  const ticket = useTicket(session.ticket_id);
  const onCopy = () => {
    navigator.clipboard.writeText(buildReviewText(session, ticket, comments));
    markCopied();
  };
  const plural = comments.length === 1 ? "" : "s";
  return (
    <button
      type="button"
      onClick={onCopy}
      title={copied ? "Copied!" : `Copy review (${comments.length} comment${plural})`}
      aria-label={`Copy review (${comments.length} comment${plural})`}
      className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-fg-muted hover:bg-surface-2 hover:text-fg"
    >
      {copied ? <CheckIcon size={12} /> : <CopyIcon size={12} />}
      <span>{comments.length}</span>
    </button>
  );
}
