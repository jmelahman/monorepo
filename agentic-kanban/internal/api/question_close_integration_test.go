package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

// lastEvent reads the ticket's newest history entry from its board file.
func lastEvent(t *testing.T, e *testEnv, slug string) (board.Ticket, board.Event) {
	t.Helper()
	fs, err := board.Open(e.repoPath)
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Get(slug)
	if err != nil {
		t.Fatal(err)
	}
	return tk, tk.History[len(tk.History)-1]
}

func TestUserDismissesAQuestion(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator})
	base := fmt.Sprintf("/api/boards/%d/files/%s", b.ID, tk.Slug)

	// Agents can't dismiss, however they name themselves.
	for _, h := range []map[string]string{{api.ActorHeader: director.Actor}, {api.SessionIDHeader: "1"}} {
		assertStatus(t, e.sendAs("POST", base+"/dismiss", map[string]any{}, h), http.StatusForbidden)
	}
	assertStatus(t, e.post(base+"/dismiss", map[string]any{"as": "worker"}), http.StatusForbidden)

	resp := e.post(base+"/dismiss", map[string]any{})
	assertStatus(t, resp, http.StatusOK)

	got, ev := lastEvent(t, e, tk.Slug)
	if got.NeedsUser != nil {
		t.Fatalf("needs_user = %+v, want none", got.NeedsUser)
	}
	if ev.Kind != board.EventDismissed || ev.Actor != "user" || ev.From != "Red or blue?" || ev.To != "" {
		t.Fatalf("history = %+v, want the user's dismissal of the question", ev)
	}
	for _, h := range got.History {
		if h.Kind == board.EventAnswered {
			t.Fatalf("a dismissal was recorded as an answer: %+v", h)
		}
	}

	waitFor(t, 5*time.Second, "director dismiss notice", func() bool { return len(rec.Notices()) == 1 })
	want := fmt.Sprintf("[kanban] question dismissed on %s (question: Red or blue?)", tk.Slug)
	if n := rec.Notices()[0]; n != want {
		t.Fatalf("notice = %q, want %q", n, want)
	}

	// There is nothing left to dismiss or answer.
	if code := e.post(base+"/dismiss", map[string]any{}).StatusCode; code < 400 {
		t.Fatalf("second dismiss status = %d", code)
	}
}

func TestDismissReasonReachesHistoryAndNotice(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator})
	resp := e.post(fmt.Sprintf("/api/boards/%d/files/%s/dismiss", b.ID, tk.Slug),
		map[string]any{"reason": "told the worker"})
	assertStatus(t, resp, http.StatusOK)
	if _, ev := lastEvent(t, e, tk.Slug); ev.To != "told the worker" {
		t.Fatalf("history = %+v", ev)
	}
	waitFor(t, 5*time.Second, "director dismiss notice", func() bool { return len(rec.Notices()) == 1 })
	if n := rec.Notices()[0]; !strings.HasSuffix(n, "(question: Red or blue?) reason: told the worker") {
		t.Fatalf("notice = %q", n)
	}
}

func TestDirectorWithdrawsAQuestion(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	e, b, tk := answerNoticeBoard(t, rec, &board.Director{Mode: board.ModeOperator})
	resp := e.sendAs("POST", fmt.Sprintf("/api/boards/%d/files/%s/withdraw", b.ID, tk.Slug), map[string]any{},
		map[string]string{api.ActorHeader: director.Actor})
	assertStatus(t, resp, http.StatusOK)
	got, ev := lastEvent(t, e, tk.Slug)
	if got.NeedsUser != nil || ev.Kind != board.EventWithdrawn || ev.Actor != director.Actor || ev.From != "Red or blue?" {
		t.Fatalf("needs_user = %+v, history = %+v", got.NeedsUser, ev)
	}
	time.Sleep(150 * time.Millisecond)
	if n := rec.Notices(); len(n) != 0 {
		t.Fatalf("a withdrawal notified: %q", n)
	}
}

func TestWorkerWithdrawsOnlyItsOwnQuestion(t *testing.T) {
	e, b, tk := answerNoticeBoard(t, &kanbantest.NoticeRecorder{}, nil)
	ctx := context.Background()
	cols, err := e.store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	session := func(slug string) map[string]string {
		t.Helper()
		row := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: slug, Slug: slug}
		if err := e.store.CreateTicket(ctx, row); err != nil {
			t.Fatal(err)
		}
		s := &db.Session{TicketID: row.ID, WorktreePath: os.TempDir(), BranchName: "kanban/" + slug, Status: db.SessionStatusWorking}
		if err := e.store.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		return map[string]string{api.SessionIDHeader: strconv.FormatInt(s.ID, 10)}
	}
	path := fmt.Sprintf("/api/boards/%d/files/%s/withdraw", b.ID, tk.Slug)

	assertStatus(t, e.sendAs("POST", path, map[string]any{}, session("someone-else")), http.StatusForbidden)
	assertStatus(t, e.sendAs("POST", path, map[string]any{}, map[string]string{api.SessionIDHeader: "999"}), http.StatusForbidden)
	if got, _ := lastEvent(t, e, tk.Slug); !got.Waiting() {
		t.Fatal("another worker closed the question")
	}

	// Recorded as the worker whatever the request calls itself.
	assertStatus(t, e.sendAs("POST", path, map[string]any{"as": "user"}, session(tk.Slug)), http.StatusOK)
	got, ev := lastEvent(t, e, tk.Slug)
	if got.NeedsUser != nil || ev.Kind != board.EventWithdrawn || ev.Actor != "worker" {
		t.Fatalf("needs_user = %+v, history = %+v", got.NeedsUser, ev)
	}
}

// A closed question leaves the queue, the inbox and the ticket is work again.
func TestClosedQuestionReturnsTicketToTheQueue(t *testing.T) {
	for _, verb := range []string{"dismiss", "withdraw"} {
		t.Run(verb, func(t *testing.T) {
			env, b, fs, ids := queueTestEnv(t, []string{"Backlog", "Doing", "Review", "Done"})
			asked := addQueueTicket(t, env, b, fs, ids["Backlog"], "Backlog", "Needs a decision", 0)
			if _, err := fs.Ask(asked, "Which way?", nil, "director"); err != nil {
				t.Fatal(err)
			}
			if q := getQueueSummary(t, env, b.ID); q.QueuedCount != 0 {
				t.Fatalf("open question: %+v", q)
			}
			assertStatus(t, env.post(fmt.Sprintf("/api/boards/%d/files/%s/%s", b.ID, asked, verb), map[string]any{}), http.StatusOK)
			if q := getQueueSummary(t, env, b.ID); q.QueuedCount != 1 {
				t.Fatalf("closed question: %+v", q)
			}
			inbox := decodeJSON[[]map[string]any](t, env.get("/api/inbox"))
			if len(inbox) != 0 {
				t.Fatalf("inbox = %v, want empty", inbox)
			}
		})
	}
}
