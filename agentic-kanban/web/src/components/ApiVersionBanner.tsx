import { useState, useSyncExternalStore } from "react";
import { apiVersionMismatch, type ApiVersionMismatch } from "@/api/apiVersion";
import { Button } from "@/components/Button";

export function apiVersionMessage(m: ApiVersionMismatch): string {
  return m.kind === "server-newer"
    ? `The server was updated (API v${m.server}); this page was built for v${m.client}. Reload to get the matching page.`
    : `The server is older than this page (API v${m.server}, page needs v${m.client}): deploy master. Until then some features will fail.`;
}

/**
 * Warns when the server speaks a different API version than this page was
 * built for, so a stale page or a stale deploy can't pass for random bugs.
 */
export function ApiVersionBanner() {
  const mismatch = useSyncExternalStore(apiVersionMismatch.subscribe, apiVersionMismatch.get);
  const [dismissed, setDismissed] = useState<ApiVersionMismatch | null>(null);
  if (!mismatch || mismatch === dismissed) return null;
  return (
    <div
      role="alert"
      data-api-version-banner={mismatch.kind}
      className="flex shrink-0 items-center gap-3 border-b border-warning-border bg-warning-bg px-4 py-1 text-xs text-warning-fg"
    >
      <span className="min-w-0 flex-1">{apiVersionMessage(mismatch)}</span>
      {mismatch.kind === "server-newer" && (
        <Button size="sm" variant="neutral" onClick={() => window.location.reload()}>
          Reload
        </Button>
      )}
      <Button size="sm" variant="ghost" onClick={() => setDismissed(mismatch)}>
        Dismiss
      </Button>
    </div>
  );
}
