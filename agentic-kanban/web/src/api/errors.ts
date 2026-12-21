export class ApiError extends Error {
  status: number;
  body: string;
  constructor(status: number, message: string, body: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }
}

// isPreparing reports a 503 that says the server is still building the
// answer: ask again shortly instead of showing an error.
export function isPreparing(err: unknown): boolean {
  if (!(err instanceof ApiError) || err.status !== 503) return false;
  try {
    return JSON.parse(err.body)?.status === "preparing";
  } catch {
    return false;
  }
}

// Error-handling convention: mutations should not call toast.push("error", ...)
// for the default case. The QueryClient in main.tsx is configured with a global
// onError handler that toasts every mutation/query failure via this helper.
// Per-mutation onError is reserved for behaviors beyond toasting (closing a
// menu, rolling back optimistic state, resetting a ref, etc.).
export function formatApiError(err: unknown): string {
  if (err instanceof ApiError) return `${err.status}: ${err.message}`;
  if (err instanceof Error) return err.message;
  return String(err);
}

// postError reports a frontend exception to the backend, which may file a
// kanban ticket if error reporting is enabled in `.kanban.toml`. Always
// best-effort: failures are silently swallowed.
//
// Uses raw fetch (not request<T>) so an HTTP error here can't throw into the
// React Query global onError and re-trigger this function.
//
// Concurrency: capped at POST_ERROR_MAX_IN_FLIGHT concurrent requests so a
// burst (PerformanceObserver flushing many buffered longtasks at once) can't
// be silenced by a single in-flight call. Each request gets a hard timeout
// via AbortController — without this, a wedged backend would permanently
// stick the in-flight count at the cap and mute all future reports.
const POST_ERROR_MAX_IN_FLIGHT = 4;
const POST_ERROR_TIMEOUT_MS = 3000;
let postErrorInFlight = 0;
export async function postError(p: {
  message: string;
  stack?: string;
  source: string;
  url?: string;
  user_agent?: string;
  meta?: Record<string, string>;
}): Promise<void> {
  if (postErrorInFlight >= POST_ERROR_MAX_IN_FLIGHT) return;
  postErrorInFlight++;
  const controller = new AbortController();
  const timeoutID = setTimeout(() => controller.abort(), POST_ERROR_TIMEOUT_MS);
  try {
    await fetch("/api/errors", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        message: p.message,
        stack: p.stack ?? "",
        source: p.source,
        url: p.url ?? (typeof window !== "undefined" ? window.location.href : ""),
        user_agent: p.user_agent ?? (typeof navigator !== "undefined" ? navigator.userAgent : ""),
        meta: p.meta,
      }),
      signal: controller.signal,
    });
  } catch {
    // never toast, never recurse
  } finally {
    clearTimeout(timeoutID);
    postErrorInFlight--;
  }
}
