package session

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/ptyhold"
)

// An attempt is one run of a worker's agent process on a ticket. It opens when
// the process starts and closes on whichever ending is seen first. Everything
// here logs its failures and carries on: a missing record must never stop a
// worker from starting or ending.
// See REGRESSIONS.md: "An attempt is a process, not a connection to it".

// attemptWriteTimeout bounds the writes made while a worker starts or stops.
const attemptWriteTimeout = 5 * time.Second

// SetLimitReader registers fn to tell whether a harness is at its usage limit.
// It is called while a run is being closed, so it must answer from memory.
func (m *Manager) SetLimitReader(fn func(harnessID, model string) bool) { m.atLimit = fn }

// attemptStarted opens the attempt of a new agent process.
func (m *Manager) attemptStarted(sessionID int64, harnessID, marker string) {
	m.openAttempt(sessionID, db.Attempt{RunID: marker, Harness: harnessID, StartedAt: time.Now()})
}

func (m *Manager) openAttempt(sessionID int64, a db.Attempt) {
	if sessionID <= 0 || m.store == nil || a.RunID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), attemptWriteTimeout)
	defer cancel()
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		log.Printf("session %d: record attempt: %v", sessionID, err)
		return
	}
	a.SessionID, a.RequestedModel = sessionID, strings.TrimSpace(sess.Model)
	if a.RequestedModel == "" {
		if b, _ := m.boardForSession(ctx, sess); b != nil && b.RepoPath != "" {
			project := filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir))
			a.RequestedModel = strings.TrimSpace(harness.ModelForFrom(b.RepoPath, project, a.Harness))
		}
	}
	if err := m.store.OpenAttempt(ctx, sess.TicketID, a); err != nil {
		log.Printf("session %d: record attempt: %v", sessionID, err)
	}
}

// attemptExited closes the attempt of an agent that ended on its own. code is
// nil when the process went away without one.
func (m *Manager) attemptExited(sessionID int64, marker string, code *int) {
	ending := db.AttemptCrashed
	if code != nil && *code == 0 {
		ending = db.AttemptFinished
	}
	m.closeAttempt(sessionID, marker, ending, time.Now())
}

// closeAttempt records how a run ended. A run that didn't finish on a harness
// at its usage limit ended because of the limit, and a worker stopped once its
// ticket was up for review or done had finished.
func (m *Manager) closeAttempt(sessionID int64, marker, ending string, at time.Time) {
	if m.store == nil || marker == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), attemptWriteTimeout)
	defer cancel()
	a, err := m.store.AttemptByRun(ctx, marker)
	if err != nil || !a.EndedAt.IsZero() {
		return // a shell, or already closed
	}
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		sess = nil
	}
	if ending == db.AttemptStopped && sess != nil && m.workHandedIn(ctx, sess.TicketID) {
		ending = db.AttemptFinished
	}
	if ending != db.AttemptFinished && m.atLimit != nil && m.atLimit(a.Harness, a.RequestedModel) {
		ending = db.AttemptLimit
	}
	if _, err := m.store.CloseAttempt(ctx, marker, ending, at); err != nil {
		log.Printf("session %d: close attempt: %v", sessionID, err)
		return
	}
	if sess == nil {
		return
	}
	if m.onUsage != nil {
		m.onUsage(sessionID)
	}
	// Found now, as the worktree and session may be gone in a moment; read
	// later, as a long transcript mustn't hold up the stop.
	if read := m.modelSource(ctx, sess, a.Harness); read != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			models, err := read(ctx, a.StartedAt, at.Add(time.Second))
			if err == nil {
				err = m.store.ObserveAttemptModels(ctx, marker, models...)
			}
			if err != nil {
				log.Printf("session %d: read the models that answered: %v", sessionID, err)
			}
		}()
	}
}

// workHandedIn reports whether a ticket is archived or in a column that says
// its work is up for review or done.
func (m *Manager) workHandedIn(ctx context.Context, ticketID int64) bool {
	t, err := m.store.GetTicket(ctx, ticketID)
	if err != nil {
		return false
	}
	if t.ArchivedAt != nil {
		return true
	}
	col, err := m.store.GetColumn(ctx, t.ColumnID)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(col.Name)) {
	case "review", "in review", "done":
		return true
	}
	return false
}

type modelReader func(ctx context.Context, since, until time.Time) ([]string, error)

// modelSource returns a reader of the models that answered in a session's
// harness logs, or nil when there's nothing to read. Codex rollouts are
// watched as they grow, so their models are recorded by observeTurnModels.
func (m *Manager) modelSource(ctx context.Context, sess *db.Session, harnessID string) modelReader {
	switch harnessID {
	case "opencode":
		st := m.SessionSandboxState(ctx, sess)
		path, dir := harness.OpencodeDBPathFor(st.Home, st.Env), sess.WorktreePath
		if path == "" || dir == "" {
			return nil
		}
		return func(ctx context.Context, since, until time.Time) ([]string, error) {
			return harness.OpencodeModels(ctx, path, dir, since, until)
		}
	case "claude":
		st := m.SessionSandboxState(ctx, sess)
		path := harness.ClaudeTranscriptFor(st.Home, st.Env, sess.ClaudeSessionID)
		if path == "" {
			return nil
		}
		return func(_ context.Context, since, until time.Time) ([]string, error) {
			return harness.ClaudeModels(path, since, until)
		}
	}
	return nil
}

// AttemptModels returns the models a session's harness logs show answering
// between since and until, or nothing when it keeps no log this can read.
func (m *Manager) AttemptModels(ctx context.Context, sess *db.Session, harnessID string, since, until time.Time) ([]string, error) {
	if read := m.modelSource(ctx, sess, harnessID); read != nil {
		return read(ctx, since, until)
	}
	return nil, nil
}

// observeTurnModels records the models of Codex turns on the attempts they ran
// in. A watcher that starts over replays old turns, so each goes to the attempt
// that was running at the time.
func (m *Manager) observeTurnModels(ctx context.Context, rows []db.WorkerTurn, state *workerTurnRecorderState) {
	for _, row := range rows {
		if row.ObservedModel == "" || row.StartedAt == nil || state.observed[row.TurnID] == row.ObservedModel {
			continue
		}
		a, err := m.store.SessionAttemptAt(ctx, row.SessionID, time.Unix(*row.StartedAt, 0))
		if err == nil && a.Harness == "codex" {
			err = m.store.ObserveAttemptModels(ctx, a.RunID, append(row.ObservedModels, row.ObservedModel)...)
		}
		if err != nil {
			continue // a turn from before attempts were recorded
		}
		if state.observed == nil {
			state.observed = map[string]string{}
		}
		state.observed[row.TurnID] = row.ObservedModel
	}
}

// settleAttempts matches the attempts left open by the previous server with the
// agents that survived it. live are the agents just reattached, which keep
// their attempt; exits are the codes of those that ended while no server ran.
func (m *Manager) settleAttempts(ctx context.Context, live []ptyhold.Meta, exits map[string]int) {
	running := map[string]bool{}
	for _, meta := range live {
		running[meta.Marker] = true
		// Only a worker started by a server from before attempts has none.
		if _, err := m.store.AttemptByRun(ctx, meta.Marker); err != nil && meta.StartedAt > 0 {
			m.openAttempt(meta.SessionID, db.Attempt{
				RunID: meta.Marker, Harness: meta.Harness, StartedAt: time.Unix(meta.StartedAt, 0), Backfilled: true,
			})
		}
	}
	open, err := m.store.OpenAttempts(ctx)
	if err != nil {
		log.Printf("settle attempts: %v", err)
		return
	}
	for _, a := range open {
		if running[a.RunID] {
			continue
		}
		ending, at := db.AttemptCrashed, time.Now()
		sess, err := m.store.GetSession(ctx, a.SessionID)
		switch code, exited := exits[a.RunID]; {
		case exited && code == 0:
			ending = db.AttemptFinished
		case exited:
		case err != nil:
			ending = db.AttemptStopped
		case sess.Status == db.SessionStatusStopped:
			ending = db.AttemptStopped
			if sess.StoppedAt != nil {
				at = time.Unix(*sess.StoppedAt, 0)
			}
		}
		m.closeAttempt(a.SessionID, a.RunID, ending, at)
	}
}
