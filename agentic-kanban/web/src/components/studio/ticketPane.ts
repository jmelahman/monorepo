import type {
  FileAttachment,
  FileNote,
  Job,
  PRDetail,
  Session,
  TaskRun,
  TicketProgress,
} from "@/api/client";
import { isImagePath, isVideoPath } from "@/media";
import { type AgentStateSession, type AgentTone, agentState } from "./agentState";

const LIVE_SESSION_STATUSES: ReadonlySet<string> = new Set([
  "working",
  "reviewing",
  "idle",
  "awaiting_perm",
]);

// sessionIsLive reports whether a session's sandbox is up, so its agent and
// shell sockets can be attached to.
export function sessionIsLive(status?: string | null): boolean {
  return Boolean(status && LIVE_SESSION_STATUSES.has(status));
}

// agentAttachable reports whether the Agent tab should attach to a session's
// agent PTY: its sandbox is up and its agent hasn't exited. `userStarted`
// (the user clicked Start Session) lets the socket relaunch an exited agent.
export function agentAttachable(
  status?: string | null,
  activity?: string | null,
  userStarted = false,
): boolean {
  return sessionIsLive(status) && (userStarted || activity !== "exited");
}

// canStartSession reports whether the ticket pane should offer Start Session:
// no running agent to attach to, not currently starting, and not cleaned up.
export function canStartSession(
  session: Pick<Session, "status" | "activity" | "worktree_cleaned_at"> | null | undefined,
  userStarted = false,
  isStarting = false,
): boolean {
  if (isStarting) return false;
  if (!session) return true;
  if (session.worktree_cleaned_at != null || session.status === "starting") return false;
  return !agentAttachable(session.status, session.activity, userStarted);
}

// defaultTicketTab picks the initial tab when opening a ticket in Studio:
// Agent when a live worker is running (and not waiting on you), else Info.
export function defaultTicketTab(
  isWaiting: boolean,
  session: Pick<Session, "status" | "activity"> | null | undefined,
): "agent" | "info" {
  if (isWaiting || !agentAttachable(session?.status, session?.activity, false)) {
    return "info";
  }
  return "agent";
}

// headerTag builds the mono header tag `project · lane · column`, omitting any
// empty part.
export function headerTag(
  project?: string | null,
  lane?: string | null,
  column?: string | null,
): string {
  return [project, lane, column]
    .map((s) => (s ?? "").trim())
    .filter(Boolean)
    .join(" · ");
}

// agentLine formats the bar above the Agent terminal: `driver · worktree`.
export function agentLine(driver?: string | null, worktree?: string | null): string {
  const d = (driver ?? "").trim() || "agent";
  const w = (worktree ?? "").trim().replace(/^\/home\/[^/]+/, "~");
  return w ? `${d} · ${w}` : d;
}

export type SidebarFlag = {
  label: string;
  tone: AgentTone;
  tooltip?: string;
  harness?: string;
};

// ticketStatusTag is the status flag at the right edge of a Studio sidebar
// row. An idle agent carries its harness icon.
export function ticketStatusTag(
  columnName: string,
  isWaiting: boolean,
  session: (AgentStateSession & { harness?: string }) | null | undefined,
  wait?: TicketProgress["wait"] | null,
): SidebarFlag | null {
  const shown = agentState({ column: columnName, session, wait, needsAnswer: isWaiting });
  if (!shown) return null;
  const harness = isWaiting ? "" : (session?.harness ?? "").trim();
  return {
    label: shown.label,
    tone: shown.tone,
    tooltip: harness ? `${shown.reason} Harness: ${harness}` : shown.reason,
    ...(harness && shown.label === "idle" ? { harness } : {}),
  };
}

// statusText formats the Info tab's STATUS line: an open question first, then
// the agent state, then the column.
export function statusText({
  question,
  column,
  session,
  wait,
  cleanedUp = false,
}: {
  question?: string | null;
  column?: string | null;
  session?: AgentStateSession | null;
  wait?: TicketProgress["wait"] | null;
  cleanedUp?: boolean;
}): string {
  const q = (question ?? "").trim();
  if (q) return `Waiting on you: ${q}`;

  const shown = cleanedUp ? null : agentState({ column, session, wait });
  const label = cleanedUp
    ? "cleaned up"
    : (shown?.label ?? (session ? "no agent running" : "no session"));
  const agent = label.charAt(0).toUpperCase() + label.slice(1);
  const col = (column ?? "").trim();
  if (!col) return agent;
  return col.toLowerCase() === label ? col : `${agent} · ${col}`;
}

export type AnsweredQuestion = { question: string; answer: string };

// answeredQuestion returns a ticket's saved question and answer once it has
// been answered, so the ticket can keep showing what was decided.
export function answeredQuestion(
  needsUser: { question?: string | null; answer?: string | null } | null | undefined,
): AnsweredQuestion | null {
  const answer = (needsUser?.answer ?? "").trim();
  if (!answer) return null;
  return { question: (needsUser?.question ?? "").trim(), answer };
}

// latestNotes returns up to `limit` non-empty notes, newest first.
export function latestNotes(notes: readonly FileNote[] | undefined, limit = 3): FileNote[] {
  if (!notes || notes.length === 0) return [];
  const out: FileNote[] = [];
  for (let i = notes.length - 1; i >= 0 && out.length < limit; i--) {
    const n = notes[i];
    if (n.text.trim()) out.push(n);
  }
  return out;
}

// shortTime shortens an RFC 3339 timestamp to `YYYY-MM-DD HH:MM`.
export function shortTime(at: string): string {
  const s = at.trim();
  if (s.length >= 16 && s[10] === "T") {
    return `${s.slice(0, 10)} ${s.slice(11, 16)}`;
  }
  return s;
}

type PickedStill = {
  index: number;
  attachment: FileAttachment;
  label: string;
  groupName: string;
};

export type StillPair = {
  a: PickedStill | null;
  b: PickedStill | null;
};

function isStillAttachment(att: FileAttachment): boolean {
  const kind = (att.kind ?? "").trim().toLowerCase();
  if (isVideoPath(att.path)) {
    return kind === "" || kind === "still" || kind === "clip" || kind === "video";
  }
  if (kind !== "" && kind !== "still") return false;
  return isImagePath(att.path);
}

function baseName(path: string): string {
  const parts = path.split(/[/\\]/);
  return parts[parts.length - 1] || path;
}

function formatStillLabel(att: FileAttachment): string {
  const caption = (att.caption ?? "").trim();
  const name = caption || baseName(att.path);
  const group = (att.group ?? "").trim();
  if (!group || group === name) return name;
  return `${group} · ${name}`;
}

// pickStills pairs B (the newest still in the latest group) with A (the newest
// still in the previous group, or the second-newest in the same group),
// matching native/linux/src/ticket_view.rs::pick_stills.
export function pickStills(attachments: readonly FileAttachment[] | undefined): StillPair {
  if (!attachments || attachments.length === 0) return { a: null, b: null };

  const groups: { name: string; indices: number[] }[] = [];
  attachments.forEach((att, idx) => {
    if (!isStillAttachment(att)) return;
    const g = (att.group ?? "").trim();
    const existing = groups.find((entry) => entry.name === g);
    if (existing) {
      existing.indices.unshift(idx);
    } else {
      groups.push({ name: g, indices: [idx] });
    }
  });
  groups.sort((x, y) => y.indices[0] - x.indices[0]);

  const mk = (index: number): PickedStill => {
    const attachment = attachments[index];
    return {
      index,
      attachment,
      label: formatStillLabel(attachment),
      groupName: (attachment.group ?? "").trim() || "still",
    };
  };

  const bIdx = groups[0]?.indices[0];
  const aIdx = groups[1]?.indices[0] ?? groups[0]?.indices[1];
  return {
    a: aIdx !== undefined ? mk(aIdx) : null,
    b: bIdx !== undefined ? mk(bIdx) : null,
  };
}

export type TaskTone = "running" | "passed" | "failed" | "queued" | "neutral";

export type FormattedJobRow = {
  id: number;
  title: string;
  meta: string;
  tone: TaskTone;
  sortBucket: number;
  sortTs: number;
};

export function formatDurationSecs(secs: number): string {
  const s = Math.max(0, Math.floor(secs));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min`;
  const hours = Math.floor(s / 3600);
  const mins = Math.floor((s % 3600) / 60);
  return mins === 0 ? `${hours} h` : `${hours} h ${mins} m`;
}

// formatClockTime formats a Unix-seconds timestamp as local 24-hour HH:MM.
export function formatClockTime(unixSecs: number): string {
  const d = new Date(unixSecs * 1000);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// formatClockDateTime formats a Unix-seconds timestamp as local
// YYYY-MM-DD HH:MM for tooltips where the date matters.
export function formatClockDateTime(unixSecs: number): string {
  const d = new Date(unixSecs * 1000);
  const date = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
  return `${date} ${formatClockTime(unixSecs)}`;
}

function jobTitle(job: Job): string {
  const base = (job.name ?? "").trim() || job.command.trim();
  const resource = (job.resource ?? "").trim();
  if (!resource || base.toLowerCase().startsWith(resource.toLowerCase())) {
    return base || `Job #${job.id}`;
  }
  return base ? `${resource}: ${base}` : resource;
}

function parseIsoSecs(iso?: string): number | null {
  if (!iso) return null;
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? null : Math.floor(ms / 1000);
}

export function formatJobRows(jobs: readonly Job[], nowSecs: number): FormattedJobRow[] {
  const rows = jobs.map((job): FormattedJobRow => {
    let stateLabel: string;
    let tone: TaskTone;
    let sortBucket: number;
    switch (job.state) {
      case "running":
        if (job.frozen_at) {
          stateLabel = job.wait_reason || "frozen";
          tone = "queued";
        } else if (job.stalled) {
          stateLabel = "stalled";
          tone = "failed";
        } else {
          stateLabel = "running";
          tone = "running";
        }
        sortBucket = 0;
        break;
      case "queued":
        stateLabel = "queued";
        tone = "queued";
        sortBucket = 1;
        break;
      case "succeeded":
        stateLabel = "done";
        tone = "passed";
        sortBucket = 2;
        break;
      case "failed":
        stateLabel = "failed";
        tone = "failed";
        sortBucket = 2;
        break;
      case "timed_out":
        stateLabel = "timed out";
        tone = "failed";
        sortBucket = 2;
        break;
      case "canceled":
        stateLabel = "canceled";
        tone = "neutral";
        sortBucket = 2;
        break;
      default:
        stateLabel = job.state || "unknown";
        tone = "neutral";
        sortBucket = 2;
        break;
    }

    const started = parseIsoSecs(job.started_at);
    const finished = parseIsoSecs(job.finished_at);
    const created = parseIsoSecs(job.created_at) ?? 0;

    let meta: string;
    if (started != null) {
      // Time spent frozen is not run time.
      const end = parseIsoSecs(job.frozen_at) ?? finished ?? nowSecs;
      const ran = end - started - Math.floor((job.frozen_ms ?? 0) / 1000);
      meta = `${stateLabel} · ${formatDurationSecs(ran)}`;
    } else if (job.state === "queued") {
      const label = job.wait_reason || stateLabel;
      meta = job.position != null && job.position > 0 ? `${label} · #${job.position}` : label;
    } else {
      meta = stateLabel;
    }

    return {
      id: job.id,
      title: jobTitle(job),
      meta,
      tone,
      sortBucket,
      sortTs: finished ?? started ?? created,
    };
  });

  rows.sort(
    (a, b) => a.sortBucket - b.sortBucket || b.sortTs - a.sortTs || a.title.localeCompare(b.title),
  );
  return rows;
}

export function formatRunMeta(run: TaskRun, nowSecs: number): { meta: string; tone: TaskTone } {
  let stateLabel: string;
  let tone: TaskTone;
  if (run.status === "running") {
    stateLabel = "running";
    tone = "running";
  } else if (run.status === "exited" && run.exit_code === 0) {
    stateLabel = "passed";
    tone = "passed";
  } else if (run.status === "exited") {
    stateLabel = "failed";
    tone = "failed";
  } else if (run.status === "stopped") {
    stateLabel = "stopped";
    tone = "neutral";
  } else {
    stateLabel = run.status || "unknown";
    tone = "neutral";
  }

  if (run.started_at > 0) {
    const startedSecs = run.started_at > 1e12 ? Math.floor(run.started_at / 1000) : run.started_at;
    const stoppedSecs =
      run.stopped_at != null
        ? run.stopped_at > 1e12
          ? Math.floor(run.stopped_at / 1000)
          : run.stopped_at
        : nowSecs;
    return {
      meta: `${stateLabel} · ${formatDurationSecs(stoppedSecs - startedSecs)}`,
      tone,
    };
  }
  return { meta: stateLabel, tone };
}

export type TaskRow = {
  key: string;
  title: string;
  meta: string;
  tone: TaskTone;
  sortBucket: number;
  sortTs: number;
};

function toSecs(ts: number): number {
  return ts > 1e12 ? Math.floor(ts / 1000) : ts;
}

/**
 * Combines a ticket's jobs, session task runs, and PR checks into one flat
 * list, active items first, then newest finished. Mirrors native
 * `build_task_rows` (native/linux/src/ticket_view.rs).
 */
export function buildTaskRows(
  jobs: readonly Job[],
  runs: readonly TaskRun[],
  prDetail: PRDetail | null | undefined,
  nowSecs: number,
): TaskRow[] {
  const rows: TaskRow[] = formatJobRows(jobs, nowSecs).map((r) => ({
    key: `job-${r.id}`,
    title: r.title,
    meta: r.meta,
    tone: r.tone,
    sortBucket: r.sortBucket,
    sortTs: r.sortTs,
  }));

  for (const run of runs) {
    const { meta, tone } = formatRunMeta(run, nowSecs);
    const title = run.task_label.trim() || run.command.trim() || `Task #${run.id}`;
    const stopped = run.stopped_at != null ? toSecs(run.stopped_at) : null;
    rows.push({
      key: `run-${run.id}`,
      title,
      meta,
      tone,
      sortBucket: run.status === "running" ? 0 : 2,
      sortTs: stopped ?? toSecs(run.started_at),
    });
  }

  const c = prDetail?.checks;
  if (c && c.total > 0) {
    for (const [i, failing] of (c.failing ?? []).entries()) {
      rows.push({
        key: `check-${i}-${failing.name}`,
        title: failing.name,
        meta: "failed",
        tone: "failed",
        sortBucket: 2,
        sortTs: 0,
      });
    }
    if (c.failure === 0 && c.pending === 0) {
      rows.push({
        key: "pr-checks",
        title: "PR checks",
        meta: `passed · ${c.success}/${c.total}`,
        tone: "passed",
        sortBucket: 2,
        sortTs: 0,
      });
    } else if (c.pending > 0) {
      rows.push({
        key: "pr-checks",
        title: "PR checks",
        meta: `running · ${c.success}/${c.total} passed`,
        tone: "running",
        sortBucket: 0,
        sortTs: nowSecs,
      });
    }
  }

  // Native compares titles bytewise (Rust `str::cmp`), not by locale.
  rows.sort(
    (a, b) =>
      a.sortBucket - b.sortBucket ||
      b.sortTs - a.sortTs ||
      (a.title < b.title ? -1 : a.title > b.title ? 1 : 0),
  );
  return rows;
}
