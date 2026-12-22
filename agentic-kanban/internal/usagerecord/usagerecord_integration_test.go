package usagerecord

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/pricing"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usagetest"
)

// start is noon, so that a ticket's calls fall on one day.
var start = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }

type bench struct {
	*testing.T
	store *db.Store
	rec   *Recorder
	logs  usagetest.Logs
	board *db.Board
	col   int64
}

func newBench(t *testing.T) *bench {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, name := range []string{"XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "OPENCODE_DB"} {
		t.Setenv(name, "")
	}
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b := &bench{T: t, store: store, logs: usagetest.Logs{T: t, Home: home}}
	b.board = &db.Board{Name: "Demo", Slug: "demo", RepoPath: t.TempDir(), BaseBranch: "main"}
	b.check(store.CreateBoard(t.Context(), b.board))
	cols, err := store.ListColumns(t.Context(), b.board.ID)
	b.check(err)
	b.col = cols[0].ID
	b.rec = New(store, session.NewManager(store, nil))
	return b
}

func (b *bench) check(err error) {
	b.Helper()
	if err != nil {
		b.Fatal(err)
	}
}

// ticket adds a ticket worked on in a worktree of its own, by one attempt per
// harness named, an hour apart, with run ids run-0, run-1 and so on.
func (b *bench) ticket(slug string, harnesses ...string) (ticketID, sessionID int64, uid, worktree string) {
	b.Helper()
	tk := &db.Ticket{BoardID: b.board.ID, ColumnID: b.col, Title: slug, Slug: slug}
	b.check(b.store.CreateTicket(b.Context(), tk))
	worktree = filepath.Join("/wt", slug)
	sess := &db.Session{TicketID: tk.ID, WorktreePath: worktree, Status: db.SessionStatusStopped}
	b.check(b.store.UpsertSession(b.Context(), sess))
	for i, h := range harnesses {
		run := slug + "-run-" + string(rune('0'+i))
		b.check(b.store.OpenAttempt(b.Context(), tk.ID, db.Attempt{SessionID: sess.ID, RunID: run, Harness: h, StartedAt: at(60 * i)}))
		_, err := b.store.CloseAttempt(b.Context(), run, db.AttemptFinished, at(60*i+50))
		b.check(err)
	}
	uid, err := b.store.GetTicketUID(b.Context(), tk.ID)
	b.check(err)
	return tk.ID, sess.ID, uid, worktree
}

// read counts a ticket and returns what is stored for it, by role, run and model.
func (b *bench) read(ticketID int64, uid string, wantChanged bool) map[string]db.TokenUsage {
	b.Helper()
	changed, err := b.rec.Ticket(b.Context(), ticketID)
	b.check(err)
	if changed != wantChanged {
		b.Errorf("changed = %v, want %v", changed, wantChanged)
	}
	rows, err := b.store.TicketUsage(b.Context(), uid)
	b.check(err)
	out := map[string]db.TokenUsage{}
	for _, u := range rows {
		key := u.Role + " " + u.RunID + " " + u.Model
		if _, twice := out[key]; twice {
			b.Errorf("two rows for %s", key)
		}
		out[key] = u
	}
	return out
}

func (b *bench) want(rows map[string]db.TokenUsage, key string, calls, input, read, write, writeLong, output int64) {
	b.Helper()
	u, ok := rows[key]
	if !ok {
		b.Errorf("no row %q in %v", key, rows)
		return
	}
	got := [6]int64{u.Calls, u.Input, u.CacheRead, u.CacheWrite, u.CacheWriteLong, u.Output}
	if want := [6]int64{calls, input, read, write, writeLong, output}; got != want {
		b.Errorf("%s = %v, want %v", key, got, want)
	}
}

func TestClaudeTicket(t *testing.T) {
	b := newBench(t)
	id, sid, uid, dir := b.ticket("one", "claude", "claude")
	turn := func(turnID, run, status string, minute int) {
		started, ticketID := at(minute).Unix(), id
		b.check(b.store.UpsertWorkerTurns(t.Context(), []db.WorkerTurn{{
			SessionID: sid, BoardID: b.board.ID, TicketID: &ticketID, TicketUID: uid, TicketSlug: "one",
			RolloutSessionID: run, TurnID: turnID, Status: status, StartedAt: &started,
		}}))
	}
	turn("t1", "one-run-0", "ended", 0)
	turn("w1", "one-run-0", "waiting", 4)
	turn("t2", "one-run-1", "ended", 60)

	// Another ticket's folder, whose name is the same to Claude Code.
	b.logs.Claude("/wt/on/e", "other", "", false, usagetest.Call{ID: "x", At: at(1), Model: "claude-opus-5-6", Input: 999})
	// An earlier ticket used the same folder.
	b.logs.Claude(dir, "before", "", false, usagetest.Call{ID: "old", At: at(-90), Model: "claude-opus-5-6", Input: 999})

	b.logs.Claude(dir, "s1", "", false,
		usagetest.Call{ID: "m1", At: at(1), Model: "claude-opus-5-6", Input: 10, CacheWrite: 5, CacheWriteLong: 100, Output: 20},
		usagetest.Call{ID: "m2", At: at(5), Model: "claude-opus-5-6", Input: 1, CacheRead: 105, Output: 30},
		usagetest.Call{ID: "m0", At: at(6), Model: "<synthetic>", Input: 7})
	b.logs.Claude(dir, "s1", "helper", false, usagetest.Call{ID: "h1", At: at(2), Model: "claude-haiku-5-5", Input: 50, Output: 5})
	b.logs.Claude(dir, "review", "", true, usagetest.Call{ID: "r1", At: at(40), Model: "claude-sonnet-5-6", Input: 70, Output: 7})

	rows := b.read(id, uid, true)
	if len(rows) != 3 {
		t.Errorf("rows = %v, want 3", rows)
	}
	b.want(rows, "worker one-run-0 claude-opus-5-6", 2, 11, 105, 5, 100, 50)
	b.want(rows, "worker one-run-0 claude-haiku-5-5", 1, 50, 0, 0, 0, 5)
	b.want(rows, "review one-run-0 claude-sonnet-5-6", 1, 70, 0, 0, 0, 7)
	b.read(id, uid, false)

	// The second attempt resumes the conversation, on another model.
	path := b.logs.Claude(dir, "s1", "", false,
		usagetest.Call{ID: "m3", At: at(61), Model: "claude-sonnet-5-6", Input: 3, CacheRead: 200, Output: 4})
	rows = b.read(id, uid, true)
	b.want(rows, "worker one-run-0 claude-opus-5-6", 2, 11, 105, 5, 100, 50)
	b.want(rows, "worker one-run-1 claude-sonnet-5-6", 1, 3, 200, 0, 0, 4)

	turns, err := b.store.TicketTurns(t.Context(), uid)
	b.check(err)
	for _, turn := range turns {
		input, model := int64(0), ""
		switch turn.TurnID {
		case "t1": // Codex's way: what was cached is part of the input
			input, model = 11+105+105+50, "claude-opus-5-6"
		case "t2":
			input, model = 203, "claude-sonnet-5-6"
		}
		if model == "" {
			if turn.InputTokens != nil {
				t.Errorf("a waiting turn has tokens: %+v", turn)
			}
			continue
		}
		if turn.InputTokens == nil || *turn.InputTokens != input || turn.ObservedModel != model {
			t.Errorf("turn %s = %v tokens in, model %q; want %d, %q", turn.TurnID, turn.InputTokens, turn.ObservedModel, input, model)
		}
	}
	// The report that closes a turn knows no tokens, and must not clear them.
	turn("t2", "one-run-1", "ended", 60)
	turns, err = b.store.TicketTurns(t.Context(), uid)
	b.check(err)
	if last := turns[len(turns)-1]; last.TurnID != "t2" || last.InputTokens == nil {
		t.Errorf("a later report cleared the turn's tokens: %+v", last)
	}

	// Claude Code deletes old transcripts. What was counted stays.
	b.check(os.Remove(path))
	if got := b.read(id, uid, false); len(got) != len(rows) {
		t.Errorf("after the transcript went: %v", got)
	}
}

func TestTicketOnThreeHarnesses(t *testing.T) {
	b := newBench(t)
	id, sid, uid, dir := b.ticket("many", "agy", "opencode", "codex")
	b.logs.Agy(dir, "c1",
		usagetest.Call{At: at(1), Model: "gemini-4-helium", Input: 100, CacheRead: 1000, Output: 30, Reasoning: 20},
		usagetest.Call{At: at(2), Model: "gemini-4-helium", Input: 10, CacheRead: 1100, Output: 3, Reasoning: 2})
	b.logs.Agy("/wt/other", "c2", usagetest.Call{At: at(1), Model: "gemini-4-helium", Input: 999})
	b.logs.Opencode(dir, "ses_1", "", "build",
		usagetest.Call{ID: "o1", At: at(61), Model: "opencode/made-up-model", Input: 7, CacheRead: 8, CacheWrite: 9, Output: 6, Reasoning: 5})
	b.logs.Opencode(dir+"/web", "ses_2", "ses_1", "explore", usagetest.Call{ID: "o2", At: at(62), Model: "opencode/made-up-model", Input: 1, Output: 1})
	b.logs.Opencode(dir, "ses_3", "", "auto-review", usagetest.Call{ID: "o3", At: at(110), Model: "opencode/made-up-model", Input: 2, Output: 2})
	b.logs.Codex(dir, "11111111-1111-4111-8111-111111111111",
		usagetest.Call{ID: "turn-a", At: at(121), Model: "gpt-6.3-astra", Input: 40, CacheRead: 60, Output: 12, Reasoning: 4})
	// Recorded as it ran: once more, half done, and one whose rollout is gone.
	started, n, out := at(121).Unix(), int64(50), int64(1)
	for _, turnID := range []string{"turn-a", "turn-b"} {
		b.check(b.store.UpsertWorkerTurns(t.Context(), []db.WorkerTurn{{
			SessionID: sid, BoardID: b.board.ID, TicketID: &id, TicketUID: uid, TicketSlug: "many",
			RolloutSessionID: "rollout-of-" + turnID, TurnID: turnID, Status: "completed", ObservedModel: "gpt-6.3-astra",
			StartedAt: &started, InputTokens: &n, OutputTokens: &out,
		}}))
	}

	rows, err := b.store.TicketUsage(t.Context(), uid)
	b.check(err)
	if len(rows) != 0 {
		t.Fatalf("rows before reading: %v", rows)
	}
	changed, err := b.rec.Ticket(t.Context(), id)
	b.check(err)
	rows, err = b.store.TicketUsage(t.Context(), uid)
	b.check(err)
	got := map[string][5]int64{}
	for _, u := range rows {
		got[u.Conversation+" "+u.Role+" "+u.RunID] = [5]int64{u.Input, u.CacheRead, u.CacheWrite, u.Output, u.Reasoning}
	}
	want := map[string][5]int64{
		"c1 worker many-run-0":                                   {110, 2100, 0, 33, 22},
		"ses_1 worker many-run-1":                                {8, 8, 9, 7, 5},
		"ses_3 review many-run-1":                                {2, 0, 0, 2, 0}, // of the second attempt's work
		"11111111-1111-4111-8111-111111111111 worker many-run-2": {40, 60, 0, 12, 4},
		"rollout-of-turn-b worker many-run-2":                    {50, 0, 0, 1, 0},
	}
	if !changed || len(got) != len(want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	for key, n := range want {
		if got[key] != n {
			t.Errorf("%s = %v, want %v", key, got[key], n)
		}
	}
	for _, u := range rows {
		_, priced := pricing.Cost(u.Model, u.Tier, pricing.Tokens{Input: u.Input, Output: u.Output})
		if want := u.Harness != "opencode"; priced != want {
			t.Errorf("%s priced = %v, want %v", u.Model, priced, want)
		}
	}
	// Nothing else says which model Antigravity answered with.
	attempts, err := b.store.TicketAttempts(t.Context(), uid)
	b.check(err)
	if attempts[0].ObservedModel != "gemini-4-helium" {
		t.Errorf("agy attempt's model = %q", attempts[0].ObservedModel)
	}
}

func TestTicketWithoutLogs(t *testing.T) {
	b := newBench(t)
	id, _, uid, _ := b.ticket("gone", "claude", "agy", "codex")
	if rows := b.read(id, uid, false); len(rows) != 0 {
		t.Errorf("rows = %v", rows)
	}
	// Work in the board's own checkout can't be told from other work there.
	id, sid, uid, _ := b.ticket("shared", "agy")
	sess, err := b.store.GetSession(t.Context(), sid)
	b.check(err)
	sess.WorktreePath = b.board.RepoPath
	b.check(b.store.UpsertSession(t.Context(), sess))
	b.logs.Agy(b.board.RepoPath, "c", usagetest.Call{At: at(1), Model: "gemini-4-helium", Input: 5})
	if rows := b.read(id, uid, false); len(rows) != 0 {
		t.Errorf("rows for shared folder = %v", rows)
	}
}

func TestBackfillRunsOnceAndMarksWhatItFound(t *testing.T) {
	b := newBench(t)
	_, _, uid, dir := b.ticket("past", "claude")
	b.logs.Claude(dir, "s", "", false, usagetest.Call{ID: "m", At: at(1), Model: "claude-opus-5-6", Input: 5})
	told := 0
	b.rec.SetChangedNotifier(func(int64) { told++ })
	b.check(b.rec.Backfill(t.Context()))
	rows, err := b.store.TicketUsage(t.Context(), uid)
	b.check(err)
	if len(rows) != 1 || !rows[0].Backfilled || told != 1 {
		t.Fatalf("rows = %+v, told %d times", rows, told)
	}
	b.logs.Claude(dir, "s", "", false, usagetest.Call{ID: "m2", At: at(2), Model: "claude-opus-5-6", Input: 5})
	b.check(b.rec.Backfill(t.Context()))
	if told != 1 {
		t.Error("the backfill ran twice")
	}
	// It must not pass for when work records began.
	if since, err := b.store.WorkRecordsSince(t.Context()); err != nil || !since.IsZero() {
		t.Errorf("work records since %v, %v; want never", since, err)
	}
}

func TestDirectorConversations(t *testing.T) {
	b := newBench(t)
	add := func(c db.AgentConversation) {
		c.BoardID = b.board.ID
		b.check(b.store.AddAgentConversation(t.Context(), c))
	}
	add(db.AgentConversation{Role: db.UsageDirector, Harness: "claude", Conversation: "d1"})
	add(db.AgentConversation{Role: db.UsageDirector, Harness: "claude", Conversation: "deleted"})
	add(db.AgentConversation{Role: db.UsageStaff, Name: "sre", Harness: "opencode", Conversation: "ses_s"})
	b.logs.Claude(b.board.RepoPath, "d1", "", false, usagetest.Call{ID: "m", At: at(1), Model: "claude-opus-5-6", Input: 5, Output: 1})
	b.logs.Opencode(b.board.RepoPath, "ses_s", "", "build", usagetest.Call{ID: "o", At: at(1), Model: "opencode/x", Input: 6})

	for i, want := range []bool{true, false} {
		changed, err := b.rec.Agents(t.Context())
		b.check(err)
		if changed != want {
			t.Errorf("read %d: changed = %v", i, changed)
		}
	}
	rows, err := b.store.AgentUsage(t.Context(), []int64{b.board.ID}, start, start)
	b.check(err)
	if len(rows) != 2 || rows[0].Role != db.UsageDirector || rows[0].Input != 5 || rows[1].Role != db.UsageStaff || rows[1].Input != 6 {
		t.Errorf("rows = %+v", rows)
	}
	if rows, err = b.store.AgentUsage(t.Context(), []int64{b.board.ID}, at(2*24*60), at(3*24*60)); err != nil || len(rows) != 0 {
		t.Errorf("a later window has %+v, %v", rows, err)
	}
}
