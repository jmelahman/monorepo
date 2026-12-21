import { describe, expect, test } from "bun:test";
import {
  sessionPtyWsPath,
  type FileAttachment,
  type FileNote,
  type Job,
  type PRDetail,
  type TaskRun,
} from "@/api/client";
import {
  agentAttachable,
  agentLine,
  answeredQuestion,
  buildTaskRows,
  canStartSession,
  defaultTicketTab,
  formatDurationSecs,
  formatJobRows,
  formatRunMeta,
  headerTag,
  latestNotes,
  pickStills,
  sessionIsLive,
  shortTime,
  statusText,
  ticketStatusTag,
} from "@/components/studio/ticketPane";

describe("session lifecycle helpers", () => {
  test("sessionIsLive matches native live statuses", () => {
    expect(sessionIsLive("working")).toBe(true);
    expect(sessionIsLive("idle")).toBe(true);
    expect(sessionIsLive("awaiting_perm")).toBe(true);
    expect(sessionIsLive("stopped")).toBe(false);
    expect(sessionIsLive("starting")).toBe(false);
    expect(sessionIsLive("error")).toBe(false);
    expect(sessionIsLive("")).toBe(false);
    expect(sessionIsLive(null)).toBe(false);
  });

  test("agentAttachable skips an exited agent unless explicitly started", () => {
    expect(agentAttachable("idle", "", false)).toBe(true);
    expect(agentAttachable("working", "working", false)).toBe(true);
    expect(agentAttachable("idle", "exited", false)).toBe(false);
    expect(agentAttachable("idle", "exited", true)).toBe(true);
    expect(agentAttachable("stopped", "", true)).toBe(false);
  });

  test("canStartSession offers Start only when no agent is running, starting, or cleaned up", () => {
    expect(canStartSession(null)).toBe(true);
    expect(canStartSession({ status: "stopped", activity: "" })).toBe(true);
    expect(canStartSession({ status: "error", activity: "" })).toBe(true);
    expect(canStartSession({ status: "idle", activity: "exited" })).toBe(true);
    expect(canStartSession({ status: "idle", activity: "exited" }, true)).toBe(false);
    expect(canStartSession({ status: "starting", activity: "" })).toBe(false);
    expect(canStartSession({ status: "working", activity: "working" })).toBe(false);
    expect(canStartSession({ status: "idle", activity: "" })).toBe(false);
    expect(canStartSession({ status: "stopped", activity: "", worktree_cleaned_at: 123 })).toBe(
      false,
    );
    expect(canStartSession({ status: "stopped", activity: "" }, false, true)).toBe(false);
  });

  test("defaultTicketTab opens Agent only for a running, non-waiting worker", () => {
    expect(defaultTicketTab(false, null)).toBe("info");
    expect(defaultTicketTab(false, { status: "stopped" })).toBe("info");
    expect(defaultTicketTab(false, { status: "idle", activity: "exited" })).toBe("info");
    expect(defaultTicketTab(false, { status: "working", activity: "working" })).toBe("agent");
    expect(defaultTicketTab(false, { status: "idle", activity: "" })).toBe("agent");
    expect(defaultTicketTab(true, { status: "working", activity: "working" })).toBe("info");
  });

  test("sessionPtyWsPath appends ?attach=existing when requested", () => {
    expect(sessionPtyWsPath(42, { attachExisting: true })).toBe(
      "/ws/sessions/42/pty?attach=existing",
    );
    expect(sessionPtyWsPath(42, { attachExisting: false })).toBe("/ws/sessions/42/pty");
    expect(sessionPtyWsPath(42)).toBe("/ws/sessions/42/pty");
  });
});

describe("headerTag and agentLine", () => {
  test("headerTag joins non-empty project, lane, and column", () => {
    expect(headerTag("veloverse", "Coast", "Doing")).toBe("veloverse · Coast · Doing");
    expect(headerTag("veloverse", "", "Review")).toBe("veloverse · Review");
    expect(headerTag("agentic-kanban", undefined, "Doing")).toBe("agentic-kanban · Doing");
  });

  test("agentLine formats driver and shortens home paths", () => {
    expect(agentLine("claude", "/home/alice/worktrees/x")).toBe("claude · ~/worktrees/x");
    expect(agentLine("agy", "/srv/wt/x")).toBe("agy · /srv/wt/x");
    expect(agentLine("", "")).toBe("agent");
  });
});

describe("ticketStatusTag", () => {
  test("prioritizes waiting on you, then session activity/status, then column", () => {
    const working = { status: "working", activity: "working", harness: "claude" };
    expect(ticketStatusTag("Review", true, working)).toEqual({
      label: "waiting on you",
      tone: "waiting",
      tooltip: "Needs your answer",
    });

    expect(ticketStatusTag("Doing", false, working)?.label).toBe("● working");
    expect(
      ticketStatusTag("Doing", false, {
        status: "working",
        activity: "prompt-blocked",
        harness: "agy",
      })?.label,
    ).toBe("● blocked");
    expect(
      ticketStatusTag("Doing", false, {
        status: "idle",
        activity: "waiting-for-input",
        harness: "agy",
      })?.label,
    ).toBe("● waiting");
    expect(
      ticketStatusTag("Doing", false, { status: "idle", activity: "exited", harness: "claude" }),
    ).toEqual({
      label: "● exited",
      tone: "stalled",
      tooltip: "Harness: claude",
    });
    expect(
      ticketStatusTag("Doing", false, { status: "idle", activity: "", harness: "claude" }),
    ).toEqual({
      label: "claude",
      tone: "session",
      tooltip: "Harness: claude",
      harness: "claude",
    });
    expect(ticketStatusTag("Doing", false, { status: "idle", activity: "" })?.label).toBe("● idle");

    expect(ticketStatusTag("Review", false, null)).toEqual({
      label: "review",
      tone: "review",
    });
    expect(ticketStatusTag("Blocked", false, null)?.label).toBe("blocked");
    expect(ticketStatusTag("Backlog", false, null)).toBeNull();
  });
});

describe("Info tab helpers", () => {
  test("statusText puts open question first, then session status and column", () => {
    expect(statusText("Pick A or B?", "working", "Doing")).toBe("Waiting on you: Pick A or B?");
    expect(statusText(null, "idle", "Doing")).toBe("Agent idle · Doing");
    expect(statusText(null, "working", "Doing")).toBe("Agent working · Doing");
    expect(statusText(null, "stopped", "Done")).toBe("No agent running · Done");
    expect(statusText(null, null, "Ready")).toBe("No session · Ready");
    expect(statusText(" ", null, "")).toBe("No session");
  });

  test("answeredQuestion returns a saved answer with its question", () => {
    expect(answeredQuestion({ question: "Red or blue?", answer: "Red" })).toEqual({
      question: "Red or blue?",
      answer: "Red",
    });
    expect(answeredQuestion({ question: "Red or blue?", answer: "  " })).toBeNull();
    expect(answeredQuestion({ question: "Red or blue?" })).toBeNull();
    expect(answeredQuestion(null)).toBeNull();
  });

  test("latestNotes returns newest first and skips blank notes", () => {
    const notes: FileNote[] = [
      { at: "2026-12-16T01:00:00Z", author: "worker", text: "first" },
      { at: "2026-12-16T02:00:00Z", author: "worker", text: "second" },
      { at: "2026-12-16T03:00:00Z", author: "worker", text: "   " },
    ];
    expect(latestNotes(notes, 2).map((n) => n.text)).toEqual(["second", "first"]);
  });

  test("shortTime trims RFC 3339 timestamps", () => {
    expect(shortTime("2026-12-16T05:28:44Z")).toBe("2026-12-16 05:28");
    expect(shortTime("yesterday")).toBe("yesterday");
  });

  test("pickStills pairs B (latest group) with A (previous group or earlier in same group)", () => {
    const atts: FileAttachment[] = [
      {
        path: "/s/a1.png",
        kind: "still",
        group: "before",
        caption: "Steel rail",
        added: "2026-12-16T01:00:00Z",
      },
      { path: "/s/log.txt", kind: "log", added: "2026-12-16T01:01:00Z" },
      {
        path: "/s/b1.png",
        kind: "still",
        group: "rust",
        caption: "Rust streaks",
        added: "2026-12-16T02:00:00Z",
      },
      { path: "/s/clip.png", kind: "video", added: "2026-12-16T02:01:00Z" },
    ];
    const pair = pickStills(atts);
    expect(pair.b?.index).toBe(2);
    expect(pair.b?.label).toBe("rust · Rust streaks");
    expect(pair.a?.index).toBe(0);
    expect(pair.a?.label).toBe("before · Steel rail");

    const singleGroup: FileAttachment[] = [
      { path: "/s/one.jpg", added: "2026-12-16T01:00:00Z" },
      { path: "/s/two.webp", added: "2026-12-16T02:00:00Z" },
    ];
    const singlePair = pickStills(singleGroup);
    expect(singlePair.b?.index).toBe(1);
    expect(singlePair.a?.index).toBe(0);
  });
});

describe("Tasks tab formatting", () => {
  test("formatDurationSecs matches native style", () => {
    expect(formatDurationSecs(-5)).toBe("0 s");
    expect(formatDurationSecs(38)).toBe("38 s");
    expect(formatDurationSecs(240)).toBe("4 min");
    expect(formatDurationSecs(3600)).toBe("1 h");
    expect(formatDurationSecs(4320)).toBe("1 h 12 m");
  });

  test("formatJobRows orders running, queued, then finished newest-first", () => {
    const now = Math.floor(Date.parse("2026-12-16T03:00:00Z") / 1000);
    const jobs: Job[] = [
      {
        id: 1,
        name: "go test",
        board_id: 1,
        ticket_id: 10,
        session_id: 2,
        command: "go test ./...",
        dir: "",
        state: "succeeded",
        created_at: "2026-12-16T02:50:00Z",
        started_at: "2026-12-16T02:50:00Z",
        finished_at: "2026-12-16T02:50:02Z",
      },
      {
        id: 2,
        name: "build-level",
        board_id: 1,
        ticket_id: 10,
        session_id: 2,
        resource: "Unreal",
        command: "ue build",
        dir: "",
        state: "running",
        created_at: "2026-12-16T02:57:00Z",
        started_at: "2026-12-16T02:57:00Z",
      },
      {
        id: 3,
        name: "render stills",
        board_id: 1,
        ticket_id: 10,
        session_id: 2,
        command: "render",
        dir: "",
        state: "queued",
        position: 2,
        created_at: "2026-12-16T02:58:00Z",
      },
    ];
    const rows = formatJobRows(jobs, now);
    expect(rows.map((r) => [r.title, r.meta, r.tone])).toEqual([
      ["Unreal: build-level", "running · 3 min", "running"],
      ["render stills", "queued · #2", "queued"],
      ["go test", "done · 2 s", "passed"],
    ]);
  });

  test("formatRunMeta formats task run state and duration", () => {
    const run: TaskRun = {
      id: 1,
      session_id: 2,
      task_label: "Unit tests",
      command: "bun test",
      status: "exited",
      exit_code: 0,
      started_at: 1000,
      stopped_at: 1001,
    };
    expect(formatRunMeta(run, 1050)).toEqual({ meta: "passed · 1 s", tone: "passed" });
  });

  describe("buildTaskRows", () => {
    const now = Date.parse("2026-12-16T03:00:00Z") / 1000;
    const job: Job = {
      id: 1,
      name: "render stills",
      board_id: 1,
      ticket_id: 10,
      session_id: 2,
      resource: "Unreal",
      command: "ue render",
      dir: "",
      state: "succeeded",
      created_at: "2026-12-16T02:50:00Z",
      started_at: "2026-12-16T02:50:00Z",
      finished_at: "2026-12-16T02:50:42Z",
    };
    const run: TaskRun = {
      id: 7,
      session_id: 2,
      task_label: "",
      command: "go test ./...",
      status: "running",
      started_at: now - 90,
    };
    const pr = (checks: Partial<PRDetail["checks"]>): PRDetail => ({
      additions: 0,
      deletions: 0,
      review_decision: "",
      checks: { total: 0, success: 0, failure: 0, pending: 0, failing: [], ...checks },
    });
    const flat = (rows: ReturnType<typeof buildTaskRows>) =>
      rows.map((r) => [r.title, r.meta, r.tone]);

    test("merges jobs and task runs into one list, active first", () => {
      expect(flat(buildTaskRows([job], [run], null, now))).toEqual([
        ["go test ./...", "running · 1 min", "running"],
        ["Unreal: render stills", "done · 42 s", "passed"],
      ]);
    });

    test("falls back to Task #id for a run with no label or command", () => {
      const bare = { ...run, command: "", status: "stopped", started_at: 0 };
      expect(flat(buildTaskRows([], [bare], null, now))).toEqual([
        ["Task #7", "stopped", "neutral"],
      ]);
    });

    test("lists each failing PR check and no summary row while failures remain", () => {
      const detail = pr({
        total: 3,
        success: 1,
        failure: 2,
        failing: [{ name: "lint" }, { name: "e2e" }],
      });
      expect(flat(buildTaskRows([], [], detail, now))).toEqual([
        ["e2e", "failed", "failed"],
        ["lint", "failed", "failed"],
      ]);
    });

    test("summarises passing PR checks", () => {
      expect(flat(buildTaskRows([], [], pr({ total: 4, success: 4 }), now))).toEqual([
        ["PR checks", "passed · 4/4", "passed"],
      ]);
    });

    test("shows a running PR checks row while checks are pending", () => {
      const detail = pr({
        total: 4,
        success: 2,
        failure: 1,
        pending: 1,
        failing: [{ name: "lint" }],
      });
      expect(flat(buildTaskRows([job], [], detail, now))).toEqual([
        ["PR checks", "running · 2/4 passed", "running"],
        ["Unreal: render stills", "done · 42 s", "passed"],
        ["lint", "failed", "failed"],
      ]);
    });

    test("adds no PR rows without checks or without PR detail", () => {
      expect(buildTaskRows([], [], pr({}), now)).toEqual([]);
      expect(buildTaskRows([], [], undefined, now)).toEqual([]);
    });
  });
});
