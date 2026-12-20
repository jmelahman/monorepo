import { useMemo } from "react";
import { useSessionDiff } from "@/hooks/useSessionDiff";
import { type DiffFile, type DiffLineKind, parseUnifiedDiff } from "@/unifiedDiff";

// The Diff tab, matching native's `render_ticket_diff` / `build_diff_file_code`
// (native/linux/src/ui/ticket/): each changed file is a path + `+adds -dels`
// header over a read-only, colored unified diff. No tree, highlighting, blob
// view, viewed state or review comments — native has none of them.

// Line colors from native's `build_diff_file_code` text tags.
const LINE_CLASS: Record<DiffLineKind, string> = {
  hunk: "text-[#7dd3fc]",
  context: "text-[#d4d4d8]",
  add: "bg-[rgba(34,197,94,0.12)] text-[#dcfce7]",
  del: "bg-[rgba(239,68,68,0.12)] text-[#fee2e2]",
  meta: "text-fg-dim",
};

function EmptyCard({ title, sub }: { title: string; sub?: string }) {
  return (
    <div className="flex flex-col items-center gap-1.5 border border-border bg-surface/40 px-6 py-8 text-center">
      <div className="text-sm text-fg-dim">{title}</div>
      {sub?.trim() && <div className="font-mono text-[11px] text-fg-dim">{sub}</div>}
    </div>
  );
}

function DiffFileSection({ file, first }: { file: DiffFile; first: boolean }) {
  return (
    <section aria-label={file.path} data-diff-file={file.path}>
      <header
        className={`flex items-center gap-2.5 border-b border-border px-3 py-2 text-sm ${
          first ? "" : "border-t"
        }`}
      >
        <span className="min-w-0 flex-1 truncate font-mono text-fg" title={file.path}>
          {file.path}
        </span>
        <span className="font-mono text-[#86efac]">+{file.additions}</span>
        <span className="font-mono text-[#fca5a5]">-{file.deletions}</span>
      </header>
      {file.lines.length > 0 && (
        <div className="overflow-x-auto py-1">
          <pre className="m-0 min-w-max font-mono text-sm leading-6 text-[#d4d4d8]">
            {file.lines.map((line) => (
              <div
                key={line.n}
                className={`px-3 ${LINE_CLASS[line.kind]}`}
                data-diff-line={line.kind}
              >
                {line.text || " "}
              </div>
            ))}
          </pre>
        </div>
      )}
    </section>
  );
}

function LoadedDiff({ sessionId }: { sessionId: number }) {
  // Polls every 4s while mounted (the diff tab is open); useSessionTabs keeps
  // the same cache entry warm in the background on other tabs.
  const diffQ = useSessionDiff(sessionId);
  const patch = diffQ.data?.patch ?? "";
  const files = useMemo(() => parseUnifiedDiff(patch), [patch]);

  if (diffQ.isLoading) return <EmptyCard title="Loading diff…" />;
  if (diffQ.error) {
    return <EmptyCard title="Could not load diff" sub={(diffQ.error as Error).message} />;
  }
  if (files.length === 0) {
    const base = diffQ.data?.base.trim() ?? "";
    return (
      <EmptyCard
        title="No diff yet"
        sub={base ? `No changes against ${base}.` : "No changes on this ticket's branch."}
      />
    );
  }
  return (
    <div className="border border-border bg-black">
      {files.map((f, i) => (
        <DiffFileSection key={f.path} file={f} first={i === 0} />
      ))}
    </div>
  );
}

export function DiffPanel({ sessionId }: { sessionId: number | null }) {
  return (
    <div className="h-full overflow-auto px-5 py-4">
      {sessionId == null ? (
        <EmptyCard title="No diff yet" sub="This ticket does not have a branch or worktree yet." />
      ) : (
        <LoadedDiff sessionId={sessionId} />
      )}
    </div>
  );
}
