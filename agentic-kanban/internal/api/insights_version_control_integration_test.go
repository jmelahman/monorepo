package api_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func TestInsightsVersionControlAttributesCommitsModelsReworkAndFollowUps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	day := 24 * time.Hour

	b := e.seedBoard("Version Control")
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "Version Control", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}

	commitAt := func(when time.Time, message string, files map[string]string) string {
		t.Helper()
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(e.repoPath, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			mustGit(t, e.repoPath, "add", name)
		}
		cmd := exec.Command("git", "commit", "-q", "-m", message)
		cmd.Dir = e.repoPath
		stamp := when.UTC().Format(time.RFC3339)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v: %s", err, out)
		}
		return strings.TrimSpace(gitOut(t, e.repoPath, "rev-parse", "HEAD"))
	}

	// Five landed tickets, plus three commits no ticket claims (fix commits
	// and one manual edit). Times are relative to now.
	shaA := commitAt(at(-13*day), "feat: app", map[string]string{
		"app.go":      "a1\na2\na3\na4\n",
		"app_test.go": "t1\nt2\n",
	})
	shaB := commitAt(at(-12*day), "feat: util", map[string]string{
		"util.go": "u1\nu2\nu3\n",
	})
	shaC := commitAt(at(-11*day), "feat: feature", map[string]string{
		"feature.go":      "f1\nf2\nf3\nf4\nf5\n",
		"feature_test.go": "ft1\nft2\nft3\n",
	})
	shaD := commitAt(at(-10*day), "docs: guide", map[string]string{
		"docs.md": "doc1\ndoc2\n",
	})
	shaE := commitAt(at(-9*day), "feat: large", map[string]string{
		"large.go": strings.Repeat("large\n", 20),
	})
	// Fix for D within 7 days of landing, also a Manual commit.
	fixD := commitAt(at(-8*day), "fix(docs): correct typo", map[string]string{
		"docs.md": "doc1\nfixed\n",
	})
	// Manual edit reworking one of A's lines within 14 days.
	shaManual := commitAt(at(-5*day), "chore: manual edit", map[string]string{
		"app.go": "a1\na3\na4\nmanual\n",
	})
	// Fix for B 9 days after landing: rework, but outside the 7-day follow-up.
	fixB := commitAt(at(-3*day), "fix(util): adjust", map[string]string{
		"util.go": "u1\nu2\nfix\n",
	})

	createTicket := func(title, slugCommit, harness string, landedAt time.Time, historyExtra []board.Event) string {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		history := make([]board.Event, 0, 5+len(historyExtra))
		history = append(history,
			board.Event{At: landedAt.Add(-3 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
			board.Event{At: landedAt.Add(-2 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
			board.Event{At: landedAt.Add(-90 * time.Minute), Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Review"},
			board.Event{At: landedAt.Add(time.Minute), Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
			board.Event{At: landedAt.Add(-2 * time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: harness},
		)
		history = append(history, historyExtra...)
		notes := []board.Note{
			{At: landedAt.Add(-30 * time.Minute), Author: "auto-review", Text: "Auto-review (round 1): LGTM"},
			{At: landedAt, Author: "director", Text: fmt.Sprintf("Landed branch onto main (%s):\n- %s change", slugCommit, slugCommit[:7])},
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = history
			t.Notes = notes
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return tk.Slug
	}

	slugA := createTicket("App", shaA, "codex", at(-13*day), nil)
	slugB := createTicket("Util", shaB, "codex", at(-12*day), nil)
	slugC := createTicket("Feature", shaC, "codex", at(-11*day), nil)
	createTicket("Docs", shaD, "claude", at(-10*day), nil)
	slugE := createTicket("Large", shaE, "codex", at(-9*day), []board.Event{
		{At: at(-7 * day), Actor: "director", Kind: board.EventMoved, From: "Done", To: "Doing"},
	})

	// An abandoned ticket and an in-flight ticket on the same harness must
	// not count as landed tickets in the version-control row.
	abandoned, err := fs.Create(board.Ticket{Title: "Codex abandoned", Column: "Backlog"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(abandoned.Slug, "test", func(t *board.Ticket) error {
		t.Archived = true
		t.History = []board.Event{
			{At: at(-4 * day), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
			{At: at(-3 * day), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Doing"},
			{At: at(-3 * day), Actor: "kanban", Kind: board.EventDispatched, Harness: "codex"},
			{At: at(-2 * day), Actor: "director", Kind: board.EventArchived},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	inFlight, err := fs.Create(board.Ticket{Title: "Codex in flight", Column: "Doing"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(inFlight.Slug, "test", func(t *board.Ticket) error {
		t.History = []board.Event{
			{At: at(-8 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
			{At: at(-6 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Doing"},
			{At: at(-6 * time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: "codex"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ptr := func(v int64) *int64 { return &v }
	turn := func(id int64, slug, model string, landedAt time.Time, tokens int64) db.WorkerTurn {
		return db.WorkerTurn{
			SessionID: id, BoardID: b.ID, TicketSlug: slug, TurnID: "t1", ObservedModel: model,
			Status:      "completed",
			StartedAt:   ptr(landedAt.Add(-2 * time.Hour).Unix()),
			EndedAt:     ptr(landedAt.Add(-time.Hour).Unix()),
			TotalTokens: ptr(tokens),
		}
	}
	if err := e.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{
		turn(301, slugA, "deepseek", at(-13*day), 100),
		turn(302, slugB, "deepseek", at(-12*day), 100),
		turn(303, slugC, "gpt-5.0", at(-11*day), 100),
		turn(304, slugE, "deepseek", at(-9*day), 100),
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=720&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	rows := map[string]api.InsightsVersionControlRow{}
	for _, row := range got.VersionControl.Harnesses {
		rows[row.Harness] = row
	}
	if len(got.VersionControl.Harnesses) != 3 {
		t.Fatalf("harnesses = %+v, want Manual, codex and claude", got.VersionControl.Harnesses)
	}

	codex := rows["codex"]
	if codex.LandedCommits != 4 || codex.FilesTouched != 6 ||
		codex.LinesAdded != 37 || codex.LinesRemoved != 0 ||
		codex.TestLinesAdded != 5 || codex.TestLinesRemoved != 0 ||
		codex.NonTestLinesAdded != 32 || codex.NonTestLinesRemoved != 0 {
		t.Fatalf("codex commit metrics = %+v", codex)
	}
	if codex.ReworkAddedLines != 37 || codex.ReworkedLines != 2 ||
		codex.ReworkRate == nil || math.Abs(*codex.ReworkRate-2.0/37.0) > 1e-9 {
		t.Fatalf("codex rework = %d/%d rate=%v", codex.ReworkedLines, codex.ReworkAddedLines, codex.ReworkRate)
	}
	if codex.FollowUpFixTickets != 1 || codex.FollowUpFixRate == nil || math.Abs(*codex.FollowUpFixRate-0.25) > 1e-9 {
		t.Fatalf("codex follow-up = %d rate=%v", codex.FollowUpFixTickets, codex.FollowUpFixRate)
	}
	if codex.ChangeSizeTickets != 4 || codex.MedianChangeLines == nil || *codex.MedianChangeLines != 7 ||
		codex.MedianChangeFiles == nil || *codex.MedianChangeFiles != 1.5 || !codex.SmallSample {
		t.Fatalf("codex change size = %+v", codex)
	}
	models := map[string]api.InsightsVersionControlRow{}
	for _, m := range codex.Models {
		models[m.ObservedModel] = m
	}
	if len(models) != 2 {
		t.Fatalf("codex models = %+v, want deepseek and gpt-5.0", codex.Models)
	}
	if m := models["deepseek"]; m.LandedCommits != 3 || m.LinesAdded != 29 || m.TestLinesAdded != 2 ||
		m.ReworkedLines != 2 || m.FollowUpFixTickets != 1 || m.FollowUpFixRate == nil ||
		math.Abs(*m.FollowUpFixRate-1.0/3.0) > 1e-9 || m.MedianChangeLines == nil || *m.MedianChangeLines != 6 {
		t.Fatalf("codex deepseek model = %+v", m)
	}
	if m := models["gpt-5.0"]; m.LandedCommits != 1 || m.LinesAdded != 8 || m.TestLinesAdded != 3 ||
		m.ReworkRate == nil || *m.ReworkRate != 0 || m.FollowUpFixTickets != 0 ||
		m.MedianChangeLines == nil || *m.MedianChangeLines != 8 || m.MedianChangeFiles == nil || *m.MedianChangeFiles != 2 {
		t.Fatalf("codex gpt-5.0 model = %+v", m)
	}

	claude := rows["claude"]
	if claude.LandedCommits != 1 || claude.FilesTouched != 1 ||
		claude.LinesAdded != 2 || claude.TestLinesAdded != 0 ||
		claude.ReworkedLines != 1 || claude.ReworkRate == nil || *claude.ReworkRate != 0.5 ||
		claude.FollowUpFixTickets != 1 || claude.FollowUpFixRate == nil || *claude.FollowUpFixRate != 1 ||
		claude.MedianChangeLines == nil || *claude.MedianChangeLines != 2 ||
		len(claude.Models) != 0 {
		t.Fatalf("claude row = %+v", claude)
	}

	manual := rows["Manual"]
	if manual.LandedCommits != 3 || manual.FilesTouched != 3 ||
		manual.LinesAdded != 3 || manual.LinesRemoved != 3 ||
		manual.TestLinesAdded != 0 || manual.TestLinesRemoved != 0 ||
		manual.ReworkAddedLines != 3 || manual.ReworkedLines != 0 ||
		manual.ReworkRate == nil || *manual.ReworkRate != 0 ||
		manual.FollowUpFixTickets != 0 || manual.FollowUpFixRate != nil ||
		manual.ChangeSizeTickets != 0 || manual.MedianChangeLines != nil {
		t.Fatalf("Manual row = %+v", manual)
	}

	// A second poll inside the cache window keeps the same numbers.
	again := e.get("/api/insights?hours=720&board_id=" + strconv.FormatInt(b.ID, 10))
	defer again.Body.Close()
	var gotAgain api.InsightsResponse
	if err := json.NewDecoder(again.Body).Decode(&gotAgain); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotAgain.VersionControl, got.VersionControl) {
		t.Fatalf("cached poll changed section: %+v", gotAgain.VersionControl)
	}
	// The unattributed commits above must be the only Manual commits.
	for _, sha := range []string{fixD, shaManual, fixB} {
		if _, err := exec.Command("git", "-C", e.repoPath, "cat-file", "-e", sha).CombinedOutput(); err != nil {
			t.Fatalf("commit %s missing: %v", sha, err)
		}
	}
}

func TestInsightsVersionControlSharedRepositoryBoardScope(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	day := 24 * time.Hour

	cols := []string{"Backlog", "Ready", "Doing", "Review", "Done"}
	makeBoard := func(name, projectDir string) (*db.Board, *board.Store) {
		t.Helper()
		b := &db.Board{
			Name: name, Slug: projectDir, RepoPath: e.repoPath, ProjectDir: projectDir,
			WorktreeRoot: filepath.Join(e.dir, "worktrees", projectDir), BaseBranch: "main",
		}
		if err := e.store.CreateBoard(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		fs, err := board.Init(filepath.Join(e.repoPath, projectDir), board.Board{Name: name, Columns: cols})
		if err != nil {
			t.Fatal(err)
		}
		return b, fs
	}
	boardA, fsA := makeBoard("Shared A", "shared-a")
	boardB, fsB := makeBoard("Shared B", "shared-b")

	commitAt := func(when time.Time, message, name, content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.repoPath, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, e.repoPath, "add", name)
		cmd := exec.Command("git", "commit", "-q", "-m", message)
		cmd.Dir = e.repoPath
		stamp := when.UTC().Format(time.RFC3339)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v: %s", err, out)
		}
		return strings.TrimSpace(gitOut(t, e.repoPath, "rev-parse", "HEAD"))
	}
	shaA := commitAt(at(-5*day), "feat: board a", "shared-a.go", "a1\na2\n")
	shaB := commitAt(at(-4*day), "feat: board b", "shared-b.go", "b1\nb2\nb3\n")
	commitAt(at(-3*day), "chore: manual", "shared-manual.go", "m1\n")

	landTicket := func(fs *board.Store, title, sha, harness string, landedAt time.Time) {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = []board.Event{
				{At: landedAt.Add(-2 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
				{At: landedAt.Add(-time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Review"},
				{At: landedAt.Add(time.Minute), Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
				{At: landedAt.Add(-time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: harness},
			}
			t.Notes = []board.Note{
				{At: landedAt, Author: "director", Text: fmt.Sprintf("Landed branch onto main (%s):\n- %s change", sha, sha[:7])},
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	landTicket(fsA, "Board A ticket", shaA, "codex", at(-5*day))
	landTicket(fsB, "Board B ticket", shaB, "claude", at(-4*day))

	query := func(boardID int64) map[string]api.InsightsVersionControlRow {
		t.Helper()
		resp := e.get("/api/insights?hours=720&board_id=" + strconv.FormatInt(boardID, 10))
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
		}
		defer resp.Body.Close()
		var got api.InsightsResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		rows := map[string]api.InsightsVersionControlRow{}
		for _, row := range got.VersionControl.Harnesses {
			rows[row.Harness] = row
		}
		return rows
	}

	rowsA := query(boardA.ID)
	if _, ok := rowsA["claude"]; ok {
		t.Fatalf("board A report included board B's harness: %+v", rowsA)
	}
	if rowsA["codex"].LandedCommits != 1 || rowsA["codex"].LandedTickets != 1 {
		t.Fatalf("board A codex row = %+v", rowsA["codex"])
	}
	if manual := rowsA["Manual"]; manual.LandedCommits != 1 || manual.FilesTouched != 1 ||
		manual.LinesAdded != 1 || manual.LinesRemoved != 0 {
		t.Fatalf("board A Manual row = %+v, want only the unclaimed commit", manual)
	}

	rowsB := query(boardB.ID)
	if _, ok := rowsB["codex"]; ok {
		t.Fatalf("board B report included board A's harness: %+v", rowsB)
	}
	if rowsB["claude"].LandedCommits != 1 || rowsB["claude"].LandedTickets != 1 {
		t.Fatalf("board B claude row = %+v", rowsB["claude"])
	}
	if manual := rowsB["Manual"]; manual.LandedCommits != 1 || manual.FilesTouched != 1 ||
		manual.LinesAdded != 1 || manual.LinesRemoved != 0 {
		t.Fatalf("board B Manual row = %+v, want only the unclaimed commit", manual)
	}
}

func TestInsightsVersionControlFollowsRenamesForRework(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	day := 24 * time.Hour

	b := e.seedBoard("Version Control Rename")
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "Version Control Rename", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	commitAt := func(when time.Time, message string, files map[string]string) string {
		t.Helper()
		for name, content := range files {
			if content == "" {
				continue
			}
			if err := os.WriteFile(filepath.Join(e.repoPath, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			mustGit(t, e.repoPath, "add", name)
		}
		cmd := exec.Command("git", "commit", "-q", "-m", message)
		cmd.Dir = e.repoPath
		stamp := when.UTC().Format(time.RFC3339)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v: %s", err, out)
		}
		return strings.TrimSpace(gitOut(t, e.repoPath, "rev-parse", "HEAD"))
	}
	sha := commitAt(at(-10*day), "feat: add file", map[string]string{
		"old_name.go": "one\ntwo\nthree\nfour\n",
	})
	mustGit(t, e.repoPath, "mv", "old_name.go", "new_name.go")
	commitQuote := func(when time.Time, message string) string {
		t.Helper()
		cmd := exec.Command("git", "commit", "-q", "-m", message)
		cmd.Dir = e.repoPath
		stamp := when.UTC().Format(time.RFC3339)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit %q: %v: %s", message, err, out)
		}
		return strings.TrimSpace(gitOut(t, e.repoPath, "rev-parse", "HEAD"))
	}
	commitQuote(at(-5*day), "chore: rename file")
	// A second, pure rename commit (no content change) must not be parsed as a
	// full-file delete plus add and report 100% rework.
	mustGit(t, e.repoPath, "mv", "new_name.go", "newest_name.go")
	shaPureRename := commitQuote(at(-4*day), "chore: rename file again")

	land := func(title, sha, harness string, landedAt time.Time) {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = []board.Event{
				{At: landedAt.Add(-2 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
				{At: landedAt.Add(-time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Review"},
				{At: landedAt.Add(time.Minute), Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
				{At: landedAt.Add(-time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: harness},
			}
			t.Notes = []board.Note{
				{At: landedAt, Author: "director", Text: fmt.Sprintf("Landed branch onto main (%s):\n- %s change", sha, sha[:7])},
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	land("Rename source", sha, "codex", at(-10*day))
	land("Pure rename", shaPureRename, "claude", at(-4*day))

	resp := e.get("/api/insights?hours=720&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	defer resp.Body.Close()
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	rows := map[string]api.InsightsVersionControlRow{}
	for _, row := range got.VersionControl.Harnesses {
		rows[row.Harness] = row
	}
	codex, ok := rows["codex"]
	if !ok {
		t.Fatalf("missing codex row: %+v", got.VersionControl.Harnesses)
	}
	if codex.LandedCommits != 1 || codex.FilesTouched != 1 || codex.LinesAdded != 4 ||
		codex.ReworkAddedLines != 4 || codex.ReworkedLines != 0 ||
		codex.ReworkRate == nil || *codex.ReworkRate != 0 {
		t.Fatalf("renamed file rework = %+v, want all 4 lines surviving", codex)
	}
	claude, ok := rows["claude"]
	if !ok {
		t.Fatalf("missing claude row: %+v", got.VersionControl.Harnesses)
	}
	if claude.LandedCommits != 1 || claude.LandedTickets != 1 || claude.FilesTouched != 1 ||
		claude.LinesAdded != 0 || claude.LinesRemoved != 0 || claude.ReworkAddedLines != 0 ||
		claude.ReworkedLines != 0 || claude.ReworkRate != nil {
		t.Fatalf("pure rename commit = %+v, want 1 file with no line churn or rework", claude)
	}
}

func TestInsightsVersionControlManualOnlyRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }

	b := e.seedBoard("Version Control Manual")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "Version Control Manual", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.repoPath, "maintenance.go"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, e.repoPath, "add", "maintenance.go")
	cmd := exec.Command("git", "commit", "-q", "-m", "chore: manual maintenance")
	cmd.Dir = e.repoPath
	stamp := at(-24 * time.Hour).UTC().Format(time.RFC3339)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}

	resp := e.get("/api/insights?hours=720&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	defer resp.Body.Close()
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.VersionControl.Harnesses) != 1 {
		t.Fatalf("harnesses = %+v, want only Manual", got.VersionControl.Harnesses)
	}
	manual := got.VersionControl.Harnesses[0]
	if manual.Harness != "Manual" || manual.LandedCommits != 1 || manual.LandedTickets != 0 ||
		manual.FilesTouched != 1 || manual.LinesAdded != 2 || manual.LinesRemoved != 0 {
		t.Fatalf("manual-only row = %+v", manual)
	}
}

func TestInsightsVersionControlQualifiesFilesByRepository(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	day := 24 * time.Hour
	cols := []string{"Backlog", "Ready", "Doing", "Review", "Done"}

	makeRepoBoard := func(name, dirName string) (*db.Board, *board.Store, string) {
		t.Helper()
		repoDir := filepath.Join(e.dir, dirName)
		if err := os.MkdirAll(repoDir, 0o755); err != nil {
			t.Fatal(err)
		}
		mustGit(t, e.dir, "init", "-q", "-b", "main", repoDir)
		mustGit(t, repoDir, "config", "user.name", "Test")
		mustGit(t, repoDir, "config", "user.email", "test@example.com")
		b := &db.Board{
			Name: name, Slug: dirName, RepoPath: repoDir,
			WorktreeRoot: filepath.Join(e.dir, "worktrees", dirName), BaseBranch: "main",
		}
		if err := e.store.CreateBoard(t.Context(), b); err != nil {
			t.Fatal(err)
		}
		fs, err := board.Init(repoDir, board.Board{Name: name, Columns: cols})
		if err != nil {
			t.Fatal(err)
		}
		return b, fs, repoDir
	}
	commitAt := func(repoDir string, when time.Time, message, name, content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repoDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, repoDir, "add", name)
		cmd := exec.Command("git", "commit", "-q", "-m", message)
		cmd.Dir = repoDir
		stamp := when.UTC().Format(time.RFC3339)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v: %s", err, out)
		}
		return strings.TrimSpace(gitOut(t, repoDir, "rev-parse", "HEAD"))
	}
	landTicket := func(fs *board.Store, title, sha string, landedAt time.Time) string {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = []board.Event{
				{At: landedAt.Add(-2 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
				{At: landedAt.Add(-time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Review"},
				{At: landedAt.Add(time.Minute), Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
				{At: landedAt.Add(-time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: "codex"},
			}
			t.Notes = []board.Note{
				{At: landedAt, Author: "director", Text: fmt.Sprintf("Landed branch onto main (%s):\n- %s change", sha, sha[:7])},
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return tk.Slug
	}

	turns := make([]db.WorkerTurn, 0, 2)
	for i, dirName := range []string{"repo-shared-a", "repo-shared-b"} {
		b, fs, repoDir := makeRepoBoard("Shared Filenames "+dirName, dirName)
		when := at(-4 * day)
		sha := commitAt(repoDir, when, "feat: module", "go.mod", "module "+dirName+"\n")
		commitAt(repoDir, at(-3*day), "chore: readme", "README.md", "# "+dirName+"\n")
		slug := landTicket(fs, "Module "+dirName, sha, when)
		start := when.Add(-2 * time.Hour).Unix()
		end := when.Add(-time.Hour).Unix()
		tokens := int64(100)
		turns = append(turns, db.WorkerTurn{
			SessionID: int64(400 + i), BoardID: b.ID, TicketSlug: slug, TurnID: "t1",
			ObservedModel: "deepseek", Status: "completed",
			StartedAt: &start, EndedAt: &end, TotalTokens: &tokens,
		})
	}
	if err := e.store.UpsertWorkerTurns(t.Context(), turns); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=720")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	defer resp.Body.Close()
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	rows := map[string]api.InsightsVersionControlRow{}
	for _, row := range got.VersionControl.Harnesses {
		rows[row.Harness] = row
	}
	codex, ok := rows["codex"]
	if !ok {
		t.Fatalf("missing codex row: %+v", got.VersionControl.Harnesses)
	}
	if codex.LandedCommits != 2 || codex.FilesTouched != 2 || codex.LinesAdded != 2 {
		t.Fatalf("codex shared-filename row = %+v, want 2 commits / 2 distinct repo files", codex)
	}
	if len(codex.Models) != 1 || codex.Models[0].ObservedModel != "deepseek" || codex.Models[0].FilesTouched != 2 {
		t.Fatalf("codex model rows = %+v, want 2 distinct repo files", codex.Models)
	}
	manual, ok := rows["Manual"]
	if !ok {
		t.Fatalf("missing Manual row: %+v", got.VersionControl.Harnesses)
	}
	if manual.LandedCommits != 2 || manual.FilesTouched != 2 || manual.LinesAdded != 2 {
		t.Fatalf("Manual shared-filename row = %+v, want 2 commits / 2 distinct repo files", manual)
	}
}

func TestInsightsVersionControlCountsLandedTicketWithPreWindowCommit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	day := 24 * time.Hour

	b := e.seedBoard("Version Control Short Window")
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "Version Control Short Window", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.repoPath, "early.go"), []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, e.repoPath, "add", "early.go")
	cmd := exec.Command("git", "commit", "-q", "-m", "feat: early branch commit")
	cmd.Dir = e.repoPath
	stamp := at(-2 * day).UTC().Format(time.RFC3339)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+stamp, "GIT_COMMITTER_DATE="+stamp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v: %s", err, out)
	}
	sha := strings.TrimSpace(gitOut(t, e.repoPath, "rev-parse", "HEAD"))
	landedAt := at(-time.Hour)
	tk, err := fs.Create(board.Ticket{Title: "Landed after long branch", Column: "Done"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
		t.History = []board.Event{
			{At: landedAt.Add(-2 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
			{At: landedAt.Add(-time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Review"},
			{At: landedAt.Add(time.Minute), Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
			{At: landedAt.Add(-time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: "codex"},
		}
		t.Notes = []board.Note{
			{At: landedAt, Author: "director", Text: fmt.Sprintf("Landed branch onto main (%s):\n- %s change", sha, sha[:7])},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=24&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	defer resp.Body.Close()
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	var codex *api.InsightsVersionControlRow
	for i := range got.VersionControl.Harnesses {
		if got.VersionControl.Harnesses[i].Harness == "codex" {
			codex = &got.VersionControl.Harnesses[i]
		}
	}
	if codex == nil {
		t.Fatalf("missing codex row for pre-window commit ticket: %+v", got.VersionControl.Harnesses)
	}
	if codex.LandedCommits != 0 || codex.LandedTickets != 1 || codex.ChangeSizeTickets != 1 ||
		codex.FollowUpFixTickets != 0 || codex.FollowUpFixRate == nil || *codex.FollowUpFixRate != 0 ||
		codex.MedianChangeLines == nil || *codex.MedianChangeLines != 3 ||
		codex.MedianChangeFiles == nil || *codex.MedianChangeFiles != 1 {
		t.Fatalf("pre-window commit ticket row = %+v, want 1 landed ticket and change size 3/1", *codex)
	}
}
