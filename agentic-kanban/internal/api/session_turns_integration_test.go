package api_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
)

type turnWorker struct {
	*testEnv
	harness string
	sess    *db.Session
	marker  string
}

func startTurnWorker(t *testing.T, e *testEnv, tk *db.Ticket, harnessID string) *turnWorker {
	t.Helper()
	sess := e.seedSession(tk)
	sess.Status = db.SessionStatusIdle
	if err := e.store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	w := &turnWorker{testEnv: e, harness: harnessID, sess: sess}
	w.startAgent()
	return w
}

func newTurnWorker(t *testing.T, harnessID string) *turnWorker {
	t.Helper()
	e := newEnv(t)
	return startTurnWorker(t, e, e.seedTicket(e.seedBoard("Turns"), "work"), harnessID)
}

// startAgent starts a run that shows the harness's ready prompt and idles.
func (w *turnWorker) startAgent() {
	w.t.Helper()
	marker := harness.Get(w.harness).ReadyMarker
	w.marker = startScriptedAgent(w.t, w.testEnv, w.sess.ID, w.harness,
		fmt.Sprintf("printf '%%s\\n' '%s'; exec sleep 60", strings.ReplaceAll(marker, "'", "")))
}

func (w *turnWorker) report(state string, extra ...map[string]any) {
	w.t.Helper()
	body := map[string]any{"state": state, "pty_id": w.marker}
	for _, m := range extra {
		maps.Copy(body, m)
	}
	resp := w.post(fmt.Sprintf("/api/sessions/%d/activity", w.sess.ID), body)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		w.t.Fatalf("report %v: %s", body, resp.Status)
	}
}

// asks reports a question the way the harness's hooks do.
func (w *turnWorker) asks() {
	w.t.Helper()
	if w.harness == "claude" {
		w.report("waiting", map[string]any{"question": true})
		return
	}
	w.report("waiting")
}

func (w *turnWorker) rows() []db.WorkerTurn {
	w.t.Helper()
	rows, err := w.store.ListWorkerTurns(context.Background(), nil)
	if err != nil {
		w.t.Fatal(err)
	}
	return rows
}

// tick passes a second, the resolution turns are stored at.
func tick() { time.Sleep(1100 * time.Millisecond) }

func length(t db.WorkerTurn) int64 {
	if t.EndedAt == nil {
		return -1
	}
	return *t.EndedAt - *t.StartedAt
}

func forEachHookHarness(t *testing.T, test func(t *testing.T, w *turnWorker)) {
	for _, h := range []string{"claude", "agy"} {
		t.Run(h, func(t *testing.T) { test(t, newTurnWorker(t, h)) })
	}
}

func TestWorkerTurnRepeatedWorkingIsOneTurn(t *testing.T) {
	forEachHookHarness(t, func(t *testing.T, w *turnWorker) {
		w.report("working")
		if rows := w.rows(); len(rows) != 1 || rows[0].EndedAt != nil {
			t.Fatalf("rows = %+v, want one with no known end", rows)
		}
		tick()
		w.report("working")
		tick()
		w.report("finished")
		rows := w.rows()
		if len(rows) != 1 || rows[0].Status != "ended" || length(rows[0]) < 2 || rows[0].TotalTokens != nil ||
			rows[0].ObservedModel != "" {
			t.Fatalf("rows = %+v, want one finished turn of 2s with no tokens", rows)
		}
		w.report("finished")
		w.report("waiting")
		if again := w.rows(); len(again) != 1 || *again[0].EndedAt != *rows[0].EndedAt {
			t.Fatalf("rows = %+v, want the finished turn left alone", again)
		}
	})
}

// A session stopped, or an agent gone, without a finish report leaves the turn
// at the last time it was known to be working.
func TestWorkerTurnWithoutFinishEndsAtLastReport(t *testing.T) {
	forEachHookHarness(t, func(t *testing.T, w *turnWorker) {
		w.report("working")
		tick()
		w.report("working")
		known := *w.rows()[0].EndedAt
		tick()

		w.sessions.StopAgent(t.Context(), w.sess.ID)
		w.report("finished")
		if rows := w.rows(); len(rows) != 1 || *rows[0].EndedAt != known {
			t.Fatalf("after stop: rows = %+v, want end %d", rows, known)
		}

		w.startAgent()
		w.report("finished")
		w.report("working")
		rows := w.rows()
		if len(rows) != 2 || *rows[0].EndedAt != known || rows[1].EndedAt != nil {
			t.Fatalf("new run: rows = %+v, want the lost turn untouched and a new open one", rows)
		}
	})
}

// Only the worker's own reports say when a turn ended: what the server reads
// off a screen afterwards carries no pty_id.
func TestWorkerTurnInferredFinishDoesNotEndIt(t *testing.T) {
	forEachHookHarness(t, func(t *testing.T, w *turnWorker) {
		w.report("working")
		tick()
		w.report("finished", map[string]any{"pty_id": ""})
		if rows := w.rows(); len(rows) != 1 || rows[0].EndedAt != nil {
			t.Fatalf("rows = %+v, want the end left unknown", rows)
		}
	})
}

func TestWorkerTurnEndsNothingAcrossServerRestart(t *testing.T) {
	forEachHookHarness(t, func(t *testing.T, w *turnWorker) {
		w.report("working")
		tick()
		w.report("working")
		known := *w.rows()[0].EndedAt
		tick()

		// A new server over the same database and agent.
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		srv := httptest.NewServer(api.NewMux(api.Deps{
			Context: ctx, Store: w.store, Sessions: w.sessions, Hooks: hooks.NewRunner(w.store),
			Config: w.cfg, Bus: api.NewEventBus(), Push: push.New(w.store),
		}))
		t.Cleanup(srv.Close)
		restarted := *w.testEnv
		restarted.srv = srv
		w.testEnv = &restarted

		w.report("finished")
		if rows := w.rows(); len(rows) != 1 || *rows[0].EndedAt != known {
			t.Fatalf("after restart: rows = %+v, want end %d", rows, known)
		}
		w.report("working")
		rows := w.rows()
		if len(rows) != 2 || *rows[0].EndedAt != known || *rows[1].StartedAt <= known {
			t.Fatalf("rows = %+v, want a new turn from the report, not across the restart", rows)
		}
	})
}

// An interrupted turn sends no finish report, so the next prompt's report must
// not stretch it over the time the worker sat idle.
func TestWorkerTurnDoesNotSpanNewInput(t *testing.T) {
	forEachHookHarness(t, func(t *testing.T, w *turnWorker) {
		w.report("working")
		tick()
		if err := w.sessions.SendAgent(w.sess.ID, "carry on"); err != nil {
			t.Fatal(err)
		}
		w.report("working")
		rows := w.rows()
		if len(rows) != 2 || rows[0].EndedAt != nil {
			t.Fatalf("rows = %+v, want the interrupted turn left open and a new one", rows)
		}
	})
}

func TestWorkerTurnQuestionIsWaiting(t *testing.T) {
	forEachHookHarness(t, func(t *testing.T, w *turnWorker) {
		w.report("working")
		tick()
		w.asks()
		tick()
		// Claude notifies about the dialog seconds after it asked.
		w.report("waiting")
		w.report("working")
		tick()
		w.report("finished")
		rows := w.rows()
		if len(rows) != 3 || rows[0].Status != "ended" || rows[1].Status != "waiting" || rows[2].Status != "ended" {
			t.Fatalf("rows = %+v, want work, waiting, work", rows)
		}
		for i, row := range rows {
			if length(row) < 1 {
				t.Errorf("row %d = %+v, want at least 1s", i, row)
			}
		}
	})
}

// Claude's Notification comes after the prompt has waited, or a minute after
// an idle turn: the turn ends where it was last known working.
func TestWorkerTurnClaudeNotificationDoesNotExtendIt(t *testing.T) {
	w := newTurnWorker(t, "claude")
	w.report("working")
	tick()
	w.report("working")
	known := *w.rows()[0].EndedAt
	tick()
	w.report("waiting")
	tick()
	w.report("working")
	rows := w.rows()
	if len(rows) != 2 || *rows[0].EndedAt != known || rows[1].Status != "working" {
		t.Fatalf("rows = %+v, want the first turn to end at %d and no waiting row", rows, known)
	}
}

// agy has no permission hook: the screen watcher's report, with no pty_id,
// starts the waiting at the prompt and leaves the turn's end where it was.
func TestWorkerTurnAgyScreenPromptIsWaiting(t *testing.T) {
	w := newTurnWorker(t, "agy")
	w.report("working")
	tick()
	w.report("waiting", map[string]any{"pty_id": ""})
	tick()
	w.report("working", map[string]any{"pty_id": ""})
	rows := w.rows()
	if len(rows) != 3 || rows[0].EndedAt != nil || rows[1].Status != "waiting" || length(rows[1]) < 1 {
		t.Fatalf("rows = %+v, want an unended turn, the wait and the resumed turn", rows)
	}
}

func TestWorkerTurnOtherHarnessesRecordTheirOwn(t *testing.T) {
	w := newTurnWorker(t, "codex")
	w.report("working")
	w.report("finished")
	if rows := w.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want none from activity reports", rows)
	}
}

func TestInsightsTimeShowsHookWorkersWorkingAndWaiting(t *testing.T) {
	for _, harnessID := range []string{"claude", "agy"} {
		t.Run(harnessID, func(t *testing.T) {
			b := newTimeBoard(t, nil)
			start := time.Now().UTC().Add(-50 * time.Minute).Truncate(time.Second)
			tk := b.done("live", "M", start)
			w := startTurnWorker(t, b.testEnv, tk, harnessID)
			w.report("working")
			tick()
			w.asks()
			tick()
			w.report("working")
			tick()
			w.report("finished")
			// The reports pulled the ticket back to Doing; it is Done once the
			// work is in.
			if _, err := b.files.Update(tk.Slug, "test", func(t *board.Ticket) error {
				t.Column = "Done"
				t.History = []board.Event{
					{At: start, Kind: board.EventMoved, From: "Backlog", To: "Doing"},
					{At: time.Now().UTC(), Kind: board.EventMoved, From: "Doing", To: "Done"},
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			got := getInsights(t, b.testEnv, "hours=168").Time
			all := got.All
			if all.WorkingTickets != 1 || all.Parts.WorkingSeconds < 2 || all.Parts.WorkingSeconds > 10 ||
				all.Parts.WaitingSeconds < 1 {
				t.Fatalf("time = %+v, want one timed ticket with its work and wait", all)
			}
			names := make([]string, 0, len(got.RecordedSince))
			for _, r := range got.RecordedSince {
				names = append(names, r.Harness)
			}
			if fmt.Sprint(names) != "[agy claude codex opencode]" {
				t.Errorf("recorded_since = %v", names)
			}
		})
	}
}

// A run from before recording began has turns only for its tail.
func TestInsightsTimeLeavesRunsBeforeRecordingUntimed(t *testing.T) {
	for _, harnessID := range []string{"claude", "agy"} {
		t.Run(harnessID, func(t *testing.T) {
			b := newTimeBoard(t, nil)
			start := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)
			tk := b.done("older", "M", start)
			b.attempt(tk, "old", harnessID, "model-a", start)
			b.turns(tk, start, [2]int{50, 60})

			all := getInsights(t, b.testEnv, "hours=168").Time.All
			if all.WorkingTickets != 0 || all.Parts.WorkingSeconds != 10*60 {
				t.Fatalf("time = %+v, want the recorded turn counted and the ticket untimed", all)
			}
		})
	}
}
