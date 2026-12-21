package director_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/resumed"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/usage"
)

func TestResumedSummaryContentAndLength(t *testing.T) {
	e := kanbantest.NewWithOptions(t, kanbantest.Options{
		ServerVersion: func() director.ServerVersion {
			return director.ServerVersion{
				Version: "v2", Commit: "abcdef0123456789", Short: "abcdef01",
				PreviousCommit: "1234567890abcdef", PreviousShort: "12345678", HasPrev: true,
			}
		},
	})
	ctx := context.Background()
	until := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	e.Directors.SetUsageReader(func(context.Context) (map[string]usage.Limit, error) {
		return map[string]usage.Limit{"agy": {Until: until, Window: "weekly"}}, nil
	})

	type testBoard struct {
		board   *db.Board
		queueID int64
		doingID int64
	}
	boards := make([]testBoard, 0, 3)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		root := filepath.Join(e.RepoPath, name)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		dir := board.Director{MaxSessions: 4, HarnessLimits: map[string]int{"claude": 2, "opencode": 3}}
		if _, err := board.Init(root, board.Board{
			Name: name, Columns: []string{"Backlog", "Doing", "Done"}, Director: &dir,
		}); err != nil {
			t.Fatal(err)
		}
		b := &db.Board{Name: name, Slug: name, RepoPath: e.RepoPath, ProjectDir: name, BaseBranch: "main"}
		if err := e.Store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		cols, err := e.Store.ListColumns(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		tb := testBoard{board: b, queueID: director.QueueColumn(cols).ColumnID}
		for _, c := range cols {
			if strings.EqualFold(c.Name, "Doing") {
				tb.doingID = c.ID
			}
		}
		boards = append(boards, tb)
	}

	newTicket := func(b testBoard, columnID int64, title, slug string) *db.Ticket {
		t.Helper()
		tk := &db.Ticket{BoardID: b.board.ID, ColumnID: columnID, Title: title, Slug: slug}
		if err := e.Store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		return tk
	}
	newTicket(boards[0], boards[0].queueID, "Top queued ticket", "top-queued-ticket")
	newTicket(boards[0], boards[0].queueID, "Second queued ticket", "second-queued-ticket")
	newTicket(boards[1], boards[1].queueID, "Beta next", "beta-next")
	running := newTicket(boards[0], boards[0].doingID, "Running task", "running-task")

	sess := &db.Session{
		TicketID: running.ID, WorktreePath: filepath.Join(e.Dir, "wt-running"),
		BranchName: "kanban/alpha/running-task", Status: db.SessionStatusWorking, Harness: "opencode",
	}
	if err := e.Store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("resumed-%d", sess.ID), Spec: sandbox.Spec{Dir: e.Dir, Direct: true}}
	started, err := e.Sessions.StartStandalone(sess.ID, sb, "opencode", []string{"bash", "-c", "sleep 30"}, e.Dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { e.Sessions.StopAgent(context.Background(), sess.ID) })

	summary, err := e.Directors.ResumedSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	text := summary.Text()
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > 25 {
		t.Errorf("summary has %d lines for 3 boards, want <= 25:\n%s", len(lines), text)
	}
	for _, want := range []string{
		"resumed server: commit abcdef01 (prev 12345678)",
		"harness limits: agy limited until 2030-01-02 03:04:05Z (weekly)",
		fmt.Sprintf("board %d alpha", boards[0].board.ID),
		fmt.Sprintf("#%d running-task opencode working", sess.ID),
		"slots: 1/4 used, 3 free",
		"agy 0/0 free 0 limited until 2030-01-02 03:04:05Z (weekly)",
		"claude 0/2 free 2",
		"opencode 1/3 free 2",
		"top queued: top-queued-ticket — Top queued ticket (2 queued)",
		fmt.Sprintf("board %d beta", boards[1].board.ID),
		"top queued: beta-next — Beta next (1 queued)",
		fmt.Sprintf("board %d gamma", boards[2].board.ID),
		"top queued: none (0 queued)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("summary missing %q:\n%s", want, text)
		}
	}

	// The HTTP endpoint serves the same summary.
	resp, err := http.Get(e.Server.URL + "/api/director/resumed")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/director/resumed = %d", resp.StatusCode)
	}
	var got resumed.Summary
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Version != summary.Version || len(got.Boards) != len(summary.Boards) || len(got.HarnessLimits) != len(summary.HarnessLimits) {
		t.Errorf("HTTP summary = %+v, want %+v", got, summary)
	}
	if got.Boards[0].TopQueued == nil || got.Boards[0].TopQueued.Slug != "top-queued-ticket" {
		t.Errorf("HTTP summary top queued = %+v", got.Boards[0].TopQueued)
	}
}
