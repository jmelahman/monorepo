// The HTTP API version this bundle was built for, and the check that warns
// when the server it talks to speaks another one.
//
// Dependency-free so api/client.ts can import it (see runtimeSignals.ts).

/**
 * The API version this page was built for. Bump it with `APIVersion` in
 * internal/api/apiversion.go; a Go test fails until they agree. See
 * docs/guide/api-versions.md.
 */
export const WEB_API_VERSION = 10;

/** The response header the server reports its API version in. */
export const API_VERSION_HEADER = "X-Kanban-Api-Version";

export type ApiVersionMismatch = {
  /** "server-newer": this page is stale; "server-older": the server is. */
  kind: "server-newer" | "server-older";
  server: number;
  client: number;
};

/**
 * Compares the server's version with this page's. `header` is the raw
 * header value; a server too old to send one (null) counts as version 0.
 * Returns null when they match or the value is unreadable.
 */
export function compareApiVersion(
  header: string | null,
  client: number = WEB_API_VERSION,
): ApiVersionMismatch | null {
  const server = header == null ? 0 : Number(header.trim());
  if (!Number.isInteger(server) || server < 0) return null;
  if (server === client) return null;
  return { kind: server > client ? "server-newer" : "server-older", server, client };
}

type Listener = () => void;
let mismatch: ApiVersionMismatch | null = null;
const listeners = new Set<Listener>();

/** The latest mismatch seen, or null while the versions agree. */
export const apiVersionMismatch = {
  get: (): ApiVersionMismatch | null => mismatch,
  subscribe: (cb: Listener): (() => void) => {
    listeners.add(cb);
    return () => {
      listeners.delete(cb);
    };
  },
};

function setMismatch(next: ApiVersionMismatch | null): void {
  if (
    next?.kind === mismatch?.kind &&
    next?.server === mismatch?.server &&
    next?.client === mismatch?.client
  ) {
    return;
  }
  mismatch = next;
  for (const l of listeners) l();
}

/**
 * Records the API version a successful response reports. Only successful
 * responses count: an error page from a proxy in front of the server says
 * nothing about the server's version.
 */
export function observeApiVersion(res: Response): void {
  if (!res.ok) return;
  setMismatch(compareApiVersion(res.headers.get(API_VERSION_HEADER)));
}

/** Clears the recorded mismatch; for tests. */
export function resetApiVersionMismatch(): void {
  setMismatch(null);
}
