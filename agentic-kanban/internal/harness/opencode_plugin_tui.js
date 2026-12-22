// kanban-usage: reports OpenCode's plan limits to the kanban server.
//
// OpenCode 2.5.0 removed the footer usage text the screen scraper looked for.
// Its TUI /usage dialog reads the meters from
// context.client.experimental.usage.limits(), backed by the CLI's
// /api/experimental/usage/limits endpoint, so read them through the same
// authenticated client and forward the response to kanban. Kanban never sees
// provider credentials or makes the network request itself.
// See REGRESSIONS.md: "OpenCode 2.5.0 removed the footer usage text".

const REFRESH_INTERVAL_MS = 5 * 60_000;
const USAGE_DEBOUNCE_MS = 15_000;

export default {
  id: "kanban-usage",
  async setup(context) {
    const api = process.env.KANBAN_API_URL;
    const id = process.env.KANBAN_SESSION_ID;
    const ptyId = process.env.KANBAN_PTY_ID;
    const usage = context.client?.experimental?.usage;
    const modelAPI = context.client?.model;
    if (!api || !id) return;

    // Report model readiness from the TUI itself (not just the server plugin)
    // so SendAgent waits until the TUI client store has hydrated the
    // configured model and won't drop Enter during the initial model fade-in.
    // See REGRESSIONS.md: "OpenCode --prompt races config loading".
    let expectedModel = "";
    try {
      const cfg = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT || "{}");
      if (typeof cfg.model === "string") {
        expectedModel = cfg.model.trim().split("#")[0];
      }
    } catch {
      // Ignore malformed inline config; fall back to first model update.
    }
    let reportedReady = false;
    const checkModelReady = async (fromUpdate) => {
      if (disposed || reportedReady || typeof modelAPI?.default !== "function") return;
      try {
        const res = await modelAPI.default();
        const m = res?.data;
        const got = m?.providerID && m?.id ? `${m.providerID}/${m.id}` : "";
        if (!got) return;
        if (expectedModel ? got === expectedModel : fromUpdate) {
          reportedReady = true;
          const body = ptyId ? { phase: "ready", model: got, pty_id: ptyId } : { phase: "ready", model: got };
          await fetch(`${api}/api/sessions/${id}/opencode-model`, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
            signal: AbortSignal.timeout(2000),
          }).catch(() => {});
        }
      } catch {
        // Retry on model.updated once the server finishes loading.
      }
    };

    let refreshing = false;
    let queued = false;
    let disposed = false;
    let debounce;

    const refresh = async () => {
      if (disposed || typeof usage?.limits !== "function") return;
      if (refreshing) {
        queued = true;
        return;
      }
      refreshing = true;
      try {
        const result = await usage.limits();
        const data = result?.data;
        if (!data?.go) return;
        await fetch(`${api}/api/sessions/${id}/opencode-limits`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(data),
          signal: AbortSignal.timeout(4000),
        }).catch(() => {});
      } catch {
        // Offline, signed out, or the local server is restarting; retry on
        // the next usage event or interval tick.
      } finally {
        refreshing = false;
        if (queued && !disposed) {
          queued = false;
          void refresh();
        }
      }
    };

    const schedule = () => {
      clearTimeout(debounce);
      debounce = setTimeout(() => void refresh(), USAGE_DEBOUNCE_MS);
    };

    const stopModel = context.data?.on?.("model.updated", () => void checkModelReady(true));
    const stopUsage = context.data?.on?.("session.usage.updated", schedule);
    const interval = setInterval(() => void refresh(), REFRESH_INTERVAL_MS);
    void checkModelReady(false);
    void refresh();

    return () => {
      disposed = true;
      clearInterval(interval);
      clearTimeout(debounce);
      stopModel?.();
      stopUsage?.();
    };
  },
};
