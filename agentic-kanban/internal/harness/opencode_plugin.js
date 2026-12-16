// kanban-activity: an OpenCode plugin that tells the kanban server when a
// worker starts a turn, finishes one, or stops at a permission prompt, the
// way Claude Code's and Antigravity's hooks do. kanban writes it next to the
// session and loads it through OPENCODE_CONFIG_CONTENT; outside a kanban
// session (no KANBAN_API_URL / KANBAN_SESSION_ID) it does nothing.
//
// A turn can run subagents, each its own session with its own execution
// events, so "finished" waits until no execution is running.
export default {
  id: "kanban-activity",
  async setup(ctx) {
    const api = process.env.KANBAN_API_URL;
    const id = process.env.KANBAN_SESSION_ID;
    if (!api || !id) return;
    const post = (state) =>
      fetch(`${api}/api/sessions/${id}/activity`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ state }),
        signal: AbortSignal.timeout(2000),
      }).catch(() => {});
    const running = new Set();
    let asking = 0;
    const settle = () => post(asking ? "waiting" : running.size ? "working" : "finished");
    (async () => {
      for await (const ev of ctx.event.subscribe()) {
        const sid = ev?.data?.sessionID ?? "";
        switch (ev.type) {
          case "session.execution.started":
            running.add(sid);
            if (!asking) post("working");
            break;
          case "session.execution.succeeded":
          case "session.execution.failed":
          case "session.execution.interrupted":
            running.delete(sid);
            if (!running.size && !asking) post("finished");
            break;
          // A permission prompt, or a question the agent puts to the user.
          case "permission.asked":
          case "form.created":
            asking++;
            post("waiting");
            break;
          case "permission.replied":
          case "permission.rejected":
          case "form.replied":
          case "form.cancelled":
            asking = Math.max(0, asking - 1);
            settle();
            break;
        }
      }
    })().catch(() => {});
  },
};
