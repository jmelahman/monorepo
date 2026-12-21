import { useQueries, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { ApiError, formatApiError } from "@/api/client";
import { request } from "@/api/http";
import { MARKDOWN_COMPONENTS } from "./markdownComponents";
import type { ProjectOption } from "./studio/TopBar";

type Report = { slug: string; title: string; updated_at: string };
const reportPath = (id: string) => `/api/boards/${id}/research`;

// Newest report first by updated_at, with slug as a stable tie-breaker
// matching the server's listing order.
export function sortReportsNewestFirst<T extends { slug: string; updated_at: string }>(
  reports: readonly T[],
): T[] {
  const timestamp = (report: T): number => {
    const ms = Date.parse(report.updated_at);
    return Number.isNaN(ms) ? 0 : ms;
  };
  return [...reports].sort(
    (a, b) => timestamp(b) - timestamp(a) || (a.slug < b.slug ? -1 : a.slug > b.slug ? 1 : 0),
  );
}

export function ResearchView({ boards, project }: { boards: ProjectOption[]; project: string }) {
  const visible = boards.filter(({ id }) => project === "all" || project === id);
  const [selected, select] = useState<{ board: string; slug: string } | null>(null);
  const active = visible.some(({ id }) => id === selected?.board) ? selected : null;
  const lists = useQueries({
    queries: visible.map(({ id }) => ({
      queryKey: ["research", id],
      queryFn: async () => {
        try {
          return await request<Report[]>(reportPath(id));
        } catch (error) {
          if (error instanceof ApiError && error.status === 404) return [];
          throw error;
        }
      },
    })),
  });
  const report = useQuery({
    queryKey: ["research", active?.board, active?.slug],
    enabled: active !== null,
    queryFn: () =>
      request<Report & { markdown: string }>(
        `${reportPath(active!.board)}/${encodeURIComponent(active!.slug)}`,
      ),
  });

  return (
    <section aria-label="Research" className="flex h-full min-h-0">
      <nav aria-label="Reports" className="w-80 shrink-0 overflow-auto border-r border-border p-3">
        <h1 className="mb-3 font-mono text-sm text-fg-muted">Research reports</h1>
        {lists.map((list, i) => {
          const board = visible[i];
          return (
            <div key={board.id}>
              {list.isError && <p role="alert">{formatApiError(list.error)}</p>}
              {list.data &&
                sortReportsNewestFirst(list.data).map(({ slug, title }) => (
                  <button
                    key={slug}
                    type="button"
                    aria-current={active?.board === board.id && active.slug === slug}
                    className="block w-full px-2 py-1 text-left hover:bg-surface-2 aria-current:bg-surface-2"
                    onClick={() => select({ board: board.id, slug })}
                  >
                    {title} <span className="text-xs text-fg-muted">{board.label}</span>
                  </button>
                ))}
            </div>
          );
        })}
        {lists.every((list) => list.isSuccess && !list.data.length) && (
          <p className="text-sm text-fg-muted">No research reports</p>
        )}
      </nav>
      <article className="min-w-0 flex-1 overflow-auto p-6">
        {!active ? (
          <p className="text-fg-muted">Select a research report</p>
        ) : report.isError ? (
          <p role="alert">{formatApiError(report.error)}</p>
        ) : report.data ? (
          <ReactMarkdown remarkPlugins={[remarkGfm]} components={MARKDOWN_COMPONENTS}>
            {report.data.markdown}
          </ReactMarkdown>
        ) : (
          <p className="text-fg-muted">Loading report…</p>
        )}
      </article>
    </section>
  );
}
