// Package usagerecord counts the tokens of each ticket's work, by model, from
// the logs the harnesses keep. It reads only ids, times, models and token
// counts out of them, never what was said.
package usagerecord

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/pricing"
	"github.com/jmelahman/kanban/internal/session"
)

// startSlack is how far an attempt's recorded start may lag the worker's first
// call: one rebuilt from history starts when its dispatch was written down.
const startSlack = 2 * time.Minute

// StateHomes says where the harnesses of a sandboxed role keep their logs.
// *session.Manager is one.
type StateHomes interface {
	SessionSandboxState(ctx context.Context, sess *db.Session) session.SandboxState
	StandaloneSandboxState(ctx context.Context, b *db.Board, dir, key string) session.SandboxState
}

// place is one set of state folders to look in: the user's own, or those of a
// restricted sandbox.
type place struct {
	home string
	env  map[string]string
}

func (p place) opencodeDB() string { return harness.OpencodeDBPathFor(p.home, p.env) }

func (p place) codexHome() string {
	if p.home == "" {
		return harness.CodexHome(p.env)
	}
	return harness.CodexStateHome(p.home, p.env)
}

// ticketReader reads the logs of one ticket's work.
type ticketReader struct {
	ticketID int64
	uid      string
	sess     *db.Session
	attempts []db.Attempt
	turns    []db.WorkerTurn
	places   []place
	// dir is the ticket's own worktree. It is empty when the work ran in a
	// folder other work runs in too, where only known ids tell it apart.
	dir string
}

// readTicket gathers what is known about a ticket's work, or nil when no
// attempt on it is known.
func (r *Recorder) readTicket(ctx context.Context, ticketID int64) (*ticketReader, error) {
	t, err := r.store.GetTicket(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	b, err := r.store.GetBoard(ctx, t.BoardID)
	if err != nil {
		return nil, err
	}
	tr := &ticketReader{ticketID: ticketID}
	if tr.uid, err = r.store.GetTicketUID(ctx, ticketID); err != nil || tr.uid == "" {
		return nil, err
	}
	if tr.attempts, err = r.store.TicketAttempts(ctx, tr.uid); err != nil || len(tr.attempts) == 0 {
		return nil, err
	}
	if tr.turns, err = r.store.TicketTurns(ctx, tr.uid); err != nil {
		return nil, err
	}
	tr.sess, err = r.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		tr.sess, err = nil, nil
	}
	if err != nil || tr.sess == nil {
		return tr, err
	}
	worktree := tr.sess.WorktreePath
	if worktree != "" && b.RepoPath != "" && !holds(worktree, b.RepoPath) && !holds(worktree, b.MountPath) {
		tr.dir = worktree
	}
	worker := r.homes.SessionSandboxState(ctx, tr.sess)
	reviewer := r.homes.StandaloneSandboxState(ctx, b, worktree, fmt.Sprintf("auto-review-%d", tr.sess.ID))
	tr.places = []place{{worker.Home, worker.Env}}
	if reviewer.Home != worker.Home {
		tr.places = append(tr.places, place{reviewer.Home, reviewer.Env})
	}
	return tr, nil
}

// holds reports whether path is outer or inside it.
func holds(outer, path string) bool {
	if path == "" {
		return false
	}
	outer, path = filepath.Clean(outer), filepath.Clean(path)
	return outer == path || strings.HasPrefix(path, outer+"/")
}

func (tr *ticketReader) ran(harnessID string) bool {
	return slices.ContainsFunc(tr.attempts, func(a db.Attempt) bool { return a.Harness == harnessID })
}

// calls reads every model call of the ticket's work, by harness. A log that
// can't be read is reported and the others are still counted.
func (tr *ticketReader) calls(ctx context.Context) (map[string][]harness.UsageCall, error) {
	out := map[string][]harness.UsageCall{}
	var errs []error
	add := func(harnessID string, calls []harness.UsageCall, err error) {
		out[harnessID] = append(out[harnessID], calls...)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%s: %w", harnessID, err))
		}
	}
	for _, p := range tr.places {
		var transcripts []string
		if tr.dir != "" {
			transcripts = harness.ClaudeConversationsIn(p.home, p.env, tr.dir)
		} else if path := harness.ClaudeTranscriptFor(p.home, p.env, tr.sess.ClaudeSessionID); path != "" {
			transcripts = []string{path}
		}
		for _, path := range transcripts {
			calls, err := harness.ClaudeCalls(path)
			add("claude", calls, err)
		}
		if tr.dir == "" {
			continue
		}
		calls, err := harness.OpencodeCalls(ctx, p.opencodeDB(), harness.OpencodeUsageScope{Dir: tr.dir})
		add("opencode", calls, err)
		if tr.ran("agy") {
			ids, err := harness.AgyConversationsIn(p.home, tr.dir)
			add("agy", nil, err)
			for _, id := range ids {
				calls, err := harness.AgyCalls(p.home, id)
				add("agy", calls, err)
			}
		}
		if tr.ran("codex") {
			for _, path := range harness.CodexRolloutsIn(p.codexHome(), tr.dir) {
				calls, err := harness.CodexCalls(path)
				add("codex", calls, err)
			}
		}
	}
	// Codex turns were recorded as they ran, so they outlive their rollout. The
	// rollout is the fuller record of a turn that is in both.
	inRollout := map[string]bool{}
	for _, c := range out["codex"] {
		inRollout[c.ID] = true
	}
	for _, t := range tr.turns {
		usage := harness.CodexTokenUsage{
			Input: t.InputTokens, CachedInput: t.CachedInputTokens, CacheWriteInput: t.CacheWriteTokens,
			Output: t.OutputTokens, Reasoning: t.ReasoningTokens,
		}
		if t.StartedAt == nil || !usage.Known() || !tr.codexTurn(t) || inRollout[t.TurnID] {
			continue
		}
		c := harness.CodexCall(t.RolloutSessionID, t.TurnID, t.ObservedModel, usage)
		c.At = time.Unix(*t.StartedAt, 0)
		out["codex"] = append(out["codex"], c)
	}
	// Whatever ran in the folder before the first attempt was other work.
	since := tr.attempts[0].StartedAt.Add(-startSlack)
	for id, calls := range out {
		out[id] = harness.UniqueCalls(slices.DeleteFunc(calls, func(c harness.UsageCall) bool { return c.At.Before(since) }))
	}
	return out, errors.Join(errs...)
}

const opencodeTurnPrefix = "opencode:"

// codexTurn reports whether the Codex rollout watcher wrote a turn. The other
// writers name the run in place of the rollout, or OpenCode in the turn.
func (tr *ticketReader) codexTurn(t db.WorkerTurn) bool {
	return !strings.HasPrefix(t.TurnID, opencodeTurnPrefix) &&
		!slices.ContainsFunc(tr.attempts, func(a db.Attempt) bool { return a.RunID == t.RolloutSessionID })
}

// run finds the attempt a call belongs to: the latest one of its harness to
// have started by then. Seconds are compared, as attempts are stored in them.
func (tr *ticketReader) run(harnessID string, c harness.UsageCall) string {
	run := ""
	for _, a := range tr.attempts {
		if a.Harness != harnessID && !c.Review {
			continue
		}
		if run == "" || a.StartedAt.Unix() <= c.At.Unix() {
			run = a.RunID
		}
	}
	return run
}

// sum adds up calls into rows. since is when recording began.
func sum(harnessID, role string, calls []harness.UsageCall, run func(harness.UsageCall) string, since time.Time) []db.TokenUsage {
	type key struct {
		role, conversation, run, model, tier string
		day                                  int64
	}
	at := map[key]int{}
	var out []db.TokenUsage
	for _, c := range calls {
		k := key{role, c.Conversation, "", c.Model, "", db.UsageDay(c.At)}
		if c.Review && role == db.UsageWorker {
			k.role = db.UsageReview
		}
		if run != nil {
			k.run = run(c)
		}
		// Codex is counted by the turn, whose prompt adds up many calls'.
		prompt := c.Prompt()
		if harnessID == "codex" {
			prompt = 0
		}
		k.tier = pricing.Tier(c.Model, prompt, c.At)
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, db.TokenUsage{
				Role: k.role, Harness: harnessID, Conversation: k.conversation, RunID: k.run,
				Model: k.model, Tier: k.tier, Day: k.day, FirstAt: c.At, LastAt: c.At,
			})
		}
		u := &out[i]
		u.Calls++
		u.Input += c.Input
		u.CacheRead += c.CacheRead
		u.CacheWrite += c.CacheWrite
		u.CacheWriteLong += c.CacheWriteLong
		u.Output += c.Output
		u.Reasoning += c.Reasoning
		if c.At.Before(u.FirstAt) {
			u.FirstAt = c.At
		}
		if c.At.After(u.LastAt) {
			u.LastAt = c.At
		}
	}
	for i := range out {
		out[i].Backfilled = out[i].LastAt.Before(since)
	}
	return out
}

// Ticket reads the logs of a ticket's work again and stores what changed. It
// reports whether anything did.
func (r *Recorder) Ticket(ctx context.Context, ticketID int64) (bool, error) {
	tr, err := r.readTicket(ctx, ticketID)
	if err != nil || tr == nil {
		return false, err
	}
	calls, readErr := tr.calls(ctx)
	var usage []db.TokenUsage
	for harnessID, list := range calls {
		usage = append(usage, sum(harnessID, db.UsageWorker, list, func(c harness.UsageCall) string {
			return tr.run(harnessID, c)
		}, r.since)...)
	}
	changed, err := r.store.ReplaceTicketUsage(ctx, ticketID, usage)
	if err != nil {
		return false, errors.Join(readErr, err)
	}
	if err := r.observe(ctx, tr, calls); err != nil {
		return changed, errors.Join(readErr, err)
	}
	return changed, readErr
}

// observe writes the calls' models and tokens on the turns they were made in,
// and Antigravity's models on its attempts, which nothing else reads.
func (r *Recorder) observe(ctx context.Context, tr *ticketReader, calls map[string][]harness.UsageCall) error {
	byTurn := map[int64][]harness.UsageCall{}
	models := map[string][]string{} // by run, in the order they answered last
	for _, harnessID := range []string{"claude", "agy", "opencode"} {
		for _, c := range calls[harnessID] {
			if c.Review {
				continue
			}
			run := tr.run(harnessID, c)
			if harnessID == "agy" && c.Model != "" {
				models[run] = append(slices.DeleteFunc(models[run], func(m string) bool { return m == c.Model }), c.Model)
			}
			if t := tr.turnOf(harnessID, run, c); t != nil {
				byTurn[t.ID] = append(byTurn[t.ID], c)
			}
		}
	}
	for _, t := range tr.turns {
		if list := byTurn[t.ID]; len(list) > 0 {
			if n := withUsage(t, list); !sameTurnUsage(t, n) {
				if err := r.store.SetTurnUsage(ctx, n); err != nil {
					return err
				}
			}
		}
	}
	for run, list := range models {
		if err := r.store.ObserveAttemptModels(ctx, run, list...); err != nil {
			return err
		}
	}
	return nil
}

// turnOf finds the working turn a call was made in: the latest one of its run
// to have started by then.
func (tr *ticketReader) turnOf(harnessID, run string, c harness.UsageCall) *db.WorkerTurn {
	var found *db.WorkerTurn
	for i := range tr.turns {
		t := &tr.turns[i]
		if t.StartedAt == nil || *t.StartedAt > c.At.Unix() || t.Status == "waiting" {
			continue
		}
		mine := run != "" && t.RolloutSessionID == run
		if harnessID == "opencode" {
			mine = strings.HasPrefix(t.TurnID, opencodeTurnPrefix+c.Conversation+":")
		}
		if mine {
			found = t
		}
	}
	return found
}

// withUsage fills in a turn's models and tokens from its calls. As in Codex's
// own turns, the input includes what was cached, and the output the reasoning.
func withUsage(t db.WorkerTurn, calls []harness.UsageCall) db.WorkerTurn {
	var input, cached, written, output, reasoning int64
	t.ObservedModels = nil
	for _, c := range calls {
		input += c.Prompt()
		cached += c.CacheRead
		written += c.CacheWrite + c.CacheWriteLong
		output += c.Output
		reasoning += c.Reasoning
		if c.Model != "" {
			t.ObservedModel = c.Model
			if !slices.Contains(t.ObservedModels, c.Model) {
				t.ObservedModels = append(t.ObservedModels, c.Model)
			}
		}
	}
	total := input + output
	t.InputTokens, t.CachedInputTokens, t.CacheWriteTokens = &input, &cached, &written
	t.OutputTokens, t.ReasoningTokens, t.TotalTokens = &output, &reasoning, &total
	return t
}

func sameTurnUsage(a, b db.WorkerTurn) bool {
	same := func(x, y *int64) bool { return x != nil && y != nil && *x == *y }
	return a.ObservedModel == b.ObservedModel && slices.Equal(a.ObservedModels, b.ObservedModels) &&
		same(a.InputTokens, b.InputTokens) && same(a.CachedInputTokens, b.CachedInputTokens) &&
		same(a.CacheWriteTokens, b.CacheWriteTokens) && same(a.OutputTokens, b.OutputTokens) &&
		same(a.ReasoningTokens, b.ReasoningTokens)
}

// Agents reads the conversations of every board's director and staff that
// changed since the last time.
func (r *Recorder) Agents(ctx context.Context) (bool, error) {
	list, err := r.store.AgentConversations(ctx)
	if err != nil {
		return false, err
	}
	changed := false
	var errs []error
	for _, c := range list {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		n, err := r.agent(ctx, c)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("%s conversation %s: %w", c.Harness, c.Conversation, err))
		}
		changed = changed || n
	}
	return changed, errors.Join(errs...)
}

func (r *Recorder) agent(ctx context.Context, c db.AgentConversation) (bool, error) {
	b, err := r.store.GetBoard(ctx, c.BoardID)
	if err != nil {
		return false, err
	}
	key := fmt.Sprintf("director-%d", c.BoardID)
	if c.Role == db.UsageStaff {
		key = fmt.Sprintf("staff-%d-%s", c.BoardID, c.Name)
	}
	st := r.homes.StandaloneSandboxState(ctx, b, filesync.Root(b), key)
	p := place{st.Home, st.Env}

	var calls []harness.UsageCall
	path := ""
	switch c.Harness {
	case "claude":
		path = harness.ClaudeTranscriptFor(p.home, p.env, c.Conversation)
	case "agy":
		path = harness.AgyConversationFor(p.home, c.Conversation)
	case "codex":
		path = harness.CodexRolloutFor(p.codexHome(), c.Conversation)
	case "opencode":
		calls, err = harness.OpencodeCalls(ctx, p.opencodeDB(), harness.OpencodeUsageScope{SessionID: c.Conversation})
	}
	if c.Harness != "opencode" {
		stamp := fileStamp(path)
		if stamp == "" || r.stamps[path] == stamp {
			return false, nil
		}
		switch c.Harness {
		case "claude":
			calls, err = harness.ClaudeCalls(path)
		case "agy":
			calls, err = harness.AgyCalls(p.home, c.Conversation)
		case "codex":
			calls, err = harness.CodexCalls(path)
		}
		if err == nil {
			r.stamps[path] = stamp
		}
	}
	if err != nil {
		return false, err
	}
	usage := sum(c.Harness, c.Role, harness.UniqueCalls(calls), nil, r.since)
	for i := range usage {
		usage[i].Conversation = c.Conversation
	}
	return r.store.ReplaceAgentUsage(ctx, c.BoardID, usage)
}
