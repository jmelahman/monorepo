// kanban-activity: an OpenCode plugin that tells the kanban server when a
// worker starts a turn, finishes one, or stops at a permission prompt, the
// way Claude Code's and Antigravity's hooks do. kanban writes it next to the
// session and loads it through OPENCODE_CONFIG_CONTENT. It also clamps model
// input windows when the board sets a compaction threshold.
//
// A turn can run subagents, each its own session with its own execution
// events, so "finished" waits until no execution is running.
export default {
  id: "kanban-activity",
  async setup(ctx) {
    const ceiling = ctx.options.inputWindow;
    const clampInputWindow = (models) => {
      for (const model of models.list()) {
        const { input, context } = model.limit;
        const window = Math.min(input || Infinity, context || Infinity);
        if (window > ceiling) {
          models.update(model.providerID, model.id, (entry) => {
            entry.limit.input = ceiling;
          });
        }
      }
    };
    let modelClamp;
    if (Number.isFinite(ceiling) && ceiling > 0) {
      modelClamp = await ctx.model.transform(clampInputWindow);
    }
    const api = process.env.KANBAN_API_URL;
    const id = process.env.KANBAN_SESSION_ID;
    const ptyId = process.env.KANBAN_PTY_ID;
    const reportsActivity = api && id;
    if (!reportsActivity && !modelClamp) return;
    const postJSON = (path, body) =>
      fetch(`${api}${path}`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(2000),
      }).catch(() => {});
    const withPTY = (payload) => (ptyId ? { ...payload, pty_id: ptyId } : payload);
    const post = (state) => postJSON(`/api/sessions/${id}/activity`, withPTY({ state }));
    const postModel = (payload) => postJSON(`/api/sessions/${id}/opencode-model`, withPTY(payload));
    const modelName = (m) => (m?.providerID && m?.id ? `${m.providerID}/${m.id}` : "");
    const modelVariant = (m) => (m?.variant && m.variant !== "default" ? m.variant : "");
    const running = new Set();
    let asking = 0;
    const settle = () => post(asking ? "waiting" : running.size ? "working" : "finished");
    (async () => {
      for await (const ev of ctx.event.subscribe()) {
        if (ev.type === "plugin.updated" && modelClamp) {
          // External plugins start before OpenCode applies its configured
          // model overrides. Reapply the clamp after the plugin set settles.
          const previous = modelClamp;
          modelClamp = await ctx.model.transform(clampInputWindow);
          await previous.dispose();
        }
        if (!reportsActivity) continue;
        const sid = ev?.data?.sessionID ?? "";
        switch (ev.type) {
          case "session.created": {
            const m = modelName(ev?.data?.model);
            if (m) {
              void postModel({
                phase: "session.created",
                opencode_session_id: sid,
                model: m,
                variant: modelVariant(ev.data.model),
              });
            }
            break;
          }
          case "session.step.started": {
            const m = modelName(ev?.data?.model);
            if (m) {
              void postModel({
                phase: "session.step.started",
                opencode_session_id: sid,
                turn_id: ev?.data?.assistantMessageID ?? "",
                model: m,
                variant: modelVariant(ev.data.model),
              });
            }
            break;
          }
          case "session.step.ended":
            if (ev?.data?.assistantMessageID) {
              void postModel({
                phase: "session.step.ended",
                opencode_session_id: sid,
                turn_id: ev.data.assistantMessageID,
                finish: ev?.data?.finish ?? "",
                tokens: ev?.data?.tokens ?? null,
              });
            }
            break;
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
