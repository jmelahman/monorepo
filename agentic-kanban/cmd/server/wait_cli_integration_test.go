//go:build unix

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

// waitEnv is the environment the server gives a board's director.
type waitEnv struct {
	board    int64
	projects []int64
}

// runWait runs `kanban wait --json` as the director of e.board would, with
// its defaults, and returns what it printed.
func runWait(t *testing.T, srv string, e waitEnv, timeout string) []client.Activity {
	t.Helper()
	ps := make([]string, len(e.projects))
	for i, p := range e.projects {
		ps[i] = strconv.FormatInt(p, 10)
	}
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(e.board, 10))
	t.Setenv("KANBAN_PROJECT_BOARDS", strings.Join(ps, ","))
	t.Setenv("KANBAN_ACTOR", "director")
	t.Setenv("KANBAN_SESSION_ID", "")
	cmd := waitCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--server", srv, "--json", "--timeout", timeout})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("wait as board %d's director: %v\n%s", e.board, err, out.String())
	}
	var got []client.Activity
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("wait output: %v\n%s", err, out.String())
	}
	return got
}

// TestWaitDirectorsKeepTheirOwnCursors runs a root board's director, which
// also waits on its project board, beside the project board's own director.
// Both act as "director", yet each must see every event exactly once: neither
// takes the other's, and no wait replays one it already printed.
func TestWaitDirectorsKeepTheirOwnCursors(t *testing.T) {
	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", "")
	env := kanbantest.New(t)
	ctx := context.Background()
	srv := env.Server.URL

	seed := func(name, projectDir string) (*db.Board, *db.Session) {
		b := &db.Board{Name: name, Slug: strings.ToLower(name), RepoPath: env.RepoPath, ProjectDir: projectDir,
			WorktreeRoot: filepath.Join(env.Dir, "wt", name), BaseBranch: "main"}
		if err := env.Store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		cols, _ := env.Store.ListColumns(ctx, b.ID)
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Work " + name, Slug: "work-" + b.Slug}
		if err := env.Store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		s := &db.Session{TicketID: tk.ID, WorktreePath: filepath.Join(env.Dir, "wt", name, "work"),
			BranchName: "kanban/test/" + b.Slug, Status: db.SessionStatusStopped}
		if err := env.Store.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		return b, s
	}
	root, rootSess := seed("Root", "")
	proj, projSess := seed("Proj", "proj")

	// idle makes a worker work and then go idle: one session.idle event on
	// its board.
	idle := func(s *db.Session) {
		t.Helper()
		for _, st := range []string{"working", "idle"} {
			body := strings.NewReader(fmt.Sprintf(`{"status":%q}`, st))
			req, _ := http.NewRequest(http.MethodPatch, fmt.Sprintf("%s/api/sessions/%d/status", srv, s.ID), body)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode >= 300 {
				t.Fatalf("set session %d %s: %s", s.ID, st, resp.Status)
			}
		}
	}

	rootDir := waitEnv{board: root.ID, projects: []int64{proj.ID}}
	projDir := waitEnv{board: proj.ID}
	seen := map[int64]map[int64]int{root.ID: {}, proj.ID: {}} // director → seq → times printed

	// wait runs one wait for a director and checks it printed exactly want,
	// as (board, session) pairs, none of them printed to it before.
	wait := func(d waitEnv, timeout string, want ...[2]int64) {
		t.Helper()
		got := runWait(t, srv, d, timeout)
		if len(got) != len(want) {
			t.Fatalf("board %d's director got %+v, want %d events %v", d.board, got, len(want), want)
		}
		for i, e := range got {
			b := e.BoardID
			if b == 0 {
				b = d.board
			}
			if b != want[i][0] || e.SessionID != want[i][1] || e.Kind != "session.idle" {
				t.Fatalf("board %d's director event %d = %+v, want board %d session %d", d.board, i, e, want[i][0], want[i][1])
			}
			if seen[d.board][e.Seq]++; seen[d.board][e.Seq] > 1 {
				t.Fatalf("board %d's director was shown event %d again: %+v", d.board, e.Seq, e)
			}
		}
	}

	// First waits place both cursors.
	wait(rootDir, "100ms")
	wait(projDir, "100ms")

	// A project board event reaches both directors, once each.
	idle(projSess)
	wait(rootDir, "5s", [2]int64{proj.ID, projSess.ID})
	wait(projDir, "5s", [2]int64{proj.ID, projSess.ID})
	wait(rootDir, "100ms")
	wait(projDir, "100ms")

	// A root board event wakes the root director alone, and its wait doesn't
	// bring back the project board's event it already printed.
	idle(rootSess)
	wait(rootDir, "5s", [2]int64{root.ID, rootSess.ID})
	wait(projDir, "100ms")

	// Events on both boards come together, in order, and only once.
	idle(projSess)
	idle(rootSess)
	wait(projDir, "5s", [2]int64{proj.ID, projSess.ID})
	wait(rootDir, "5s", [2]int64{proj.ID, projSess.ID}, [2]int64{root.ID, rootSess.ID})
	wait(rootDir, "100ms")
	wait(projDir, "100ms")

	// Two waits by one director running at once (it started another in the
	// background) split an event between them rather than both printing it.
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total []client.Activity
	)
	for range 2 {
		wg.Go(func() {
			cl := client.New(srv, nil)
			wctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			defer cancel()
			got, err := cl.Wait(wctx, client.WaitArgs{BoardID: root.ID, Also: []int64{proj.ID},
				Consumer: fmt.Sprintf("director@%d", root.ID), SkipActor: "director"})
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			total = append(total, got...)
			mu.Unlock()
		})
	}
	time.Sleep(200 * time.Millisecond)
	idle(projSess)
	wg.Wait()
	if len(total) != 1 || total[0].SessionID != projSess.ID {
		t.Fatalf("two concurrent waits returned %+v, want the one event once", total)
	}
	wait(rootDir, "100ms")
	wait(projDir, "5s", [2]int64{proj.ID, projSess.ID})
}
