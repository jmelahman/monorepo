package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// How an attempt ended. An empty ending means it isn't known.
const (
	AttemptFinished  = "finished"
	AttemptHandedOff = "handed_off"
	AttemptLimit     = "limit_reached"
	AttemptStopped   = "stopped"
	AttemptCrashed   = "crashed"
)

// Review verdicts and who gave them.
const (
	VerdictApproved = "approved"
	VerdictChanges  = "changes_needed"
	VerdictError    = "error"

	VerdictFromAutoReview = "auto-review"
	VerdictFromDirector   = "director"
)

// VerdictReasons are the reasons a changes-needed verdict may carry, in the
// order help text lists them.
var VerdictReasons = []string{"bug", "missed-requirement", "tests", "docs", "rebase", "look", "environment"}

// ParseVerdictReason returns the canonical form of a reason, or "" when s
// isn't one of VerdictReasons.
func ParseVerdictReason(s string) string {
	s = strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ' ' || r == '_' || r == '-' }), "-")
	if slices.Contains(VerdictReasons, s) {
		return s
	}
	return ""
}

// Estimate is one difficulty estimate of a ticket. Rows are never changed:
// the forecast is the last one with Reestimate false, made before the ticket's
// first dispatch.
type Estimate struct {
	Difficulty string
	SetBy      string    // "" when unknown
	SetAt      time.Time // zero when unknown
	Reestimate bool
	Backfilled bool
}

// Attempt is one worker run on a ticket. RunID is the marker of its agent
// process ($KANBAN_PTY_ID). ObservedModel is the last model seen answering, and
// is never filled from RequestedModel.
type Attempt struct {
	ID             int64
	SessionID      int64
	RunID          string
	Harness        string
	RequestedModel string
	ObservedModel  string
	ObservedModels []string
	StartedAt      time.Time
	EndedAt        time.Time // zero while it runs, or when a backfilled end isn't known
	Ending         string
	Backfilled     bool
}

// Verdict is the outcome of one review round. Its text stays in the ticket's
// note. ReviewerModel is the model the reviewer was started with.
type Verdict struct {
	RunID           string // the reviewed attempt; "" means the ticket's latest
	SessionID       int64
	Round           int // 0 numbers it after the source's earlier rounds
	Commit          string
	Source          string
	ReviewerHarness string
	ReviewerModel   string
	Verdict         string
	Reason          string // "" when unknown
	At              time.Time
	Backfilled      bool
}

// addWorkRecords creates the estimate, attempt and verdict tables. Like
// worker_turns they have no foreign keys: they are history that outlives its
// session, ticket and board. It backfills estimates from size labels and title
// suffixes; who set those, and when, isn't known.
func addWorkRecords(tx *sql.Tx) error {
	const identity = `
  id INTEGER PRIMARY KEY,
  board_id INTEGER NOT NULL,
  board_uid TEXT NOT NULL,
  ticket_id INTEGER NOT NULL,
  ticket_uid TEXT NOT NULL,
  ticket_slug TEXT NOT NULL,`
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS ticket_estimates (` + identity + `
  difficulty TEXT NOT NULL,
  set_by TEXT NOT NULL DEFAULT '',
  set_at INTEGER,
  reestimate INTEGER NOT NULL DEFAULT 0,
  backfilled INTEGER NOT NULL DEFAULT 0,
  UNIQUE(ticket_uid, set_at, set_by, difficulty)
);
CREATE TABLE IF NOT EXISTS work_attempts (` + identity + `
  session_id INTEGER NOT NULL,
  run_id TEXT NOT NULL UNIQUE,
  harness TEXT NOT NULL,
  requested_model TEXT NOT NULL DEFAULT '',
  observed_model TEXT NOT NULL DEFAULT '',
  observed_models TEXT NOT NULL DEFAULT '',
  started_at INTEGER NOT NULL,
  ended_at INTEGER,
  ending TEXT NOT NULL DEFAULT '',
  backfilled INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_work_attempts_ticket ON work_attempts(ticket_uid, started_at);
CREATE INDEX IF NOT EXISTS idx_work_attempts_session ON work_attempts(session_id, started_at);
CREATE TABLE IF NOT EXISTS review_verdicts (` + identity + `
  attempt_id INTEGER,
  session_id INTEGER,
  round INTEGER NOT NULL,
  commit_sha TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL,
  reviewer_harness TEXT NOT NULL DEFAULT '',
  reviewer_model TEXT NOT NULL DEFAULT '',
  verdict TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  backfilled INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_review_verdicts_ticket ON review_verdicts(ticket_uid, created_at);
CREATE TABLE IF NOT EXISTS work_backfills (name TEXT PRIMARY KEY, done_at INTEGER NOT NULL);`); err != nil {
		return fmt.Errorf("create work records: %w", err)
	}
	return backfillEstimates(tx)
}

// backfilledSize matches the size a title ends with: "(M)" or "(fix 9, M)". It
// is a copy of the board package's rule, so later changes there can't change
// what this migration does.
var backfilledSize = regexp.MustCompile(`(?:\(|, )([SML])\)\s*$`)

func backfillEstimates(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, title, COALESCE(labels,'') FROM tickets WHERE COALESCE(uid,'') <> ''`)
	if err != nil {
		return fmt.Errorf("backfill estimates: %w", err)
	}
	defer rows.Close()
	found := map[int64]string{}
	for rows.Next() {
		var id int64
		var title, encoded string
		if err := rows.Scan(&id, &title, &encoded); err != nil {
			return fmt.Errorf("backfill estimates: %w", err)
		}
		var labels []string
		_ = json.Unmarshal([]byte(encoded), &labels) // unreadable labels say nothing about size
		var sizes []string
		for _, l := range labels {
			if l = strings.ToUpper(l); l == "S" || l == "M" || l == "L" {
				sizes = append(sizes, l)
			}
		}
		if len(sizes) == 1 {
			found[id] = sizes[0]
		} else if m := backfilledSize.FindStringSubmatch(title); len(sizes) == 0 && m != nil {
			found[id] = m[1]
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("backfill estimates: %w", err)
	}
	for id, size := range found {
		if _, err := tx.Exec(`
INSERT INTO ticket_estimates (board_id, board_uid, ticket_id, ticket_uid, ticket_slug, difficulty, backfilled)
SELECT t.board_id, COALESCE(b.uid,''), t.id, t.uid, t.slug, ?, 1
FROM tickets t JOIN boards b ON b.id=t.board_id WHERE t.id=?`, size, id); err != nil {
			return fmt.Errorf("backfill estimate of ticket %d: %w", id, err)
		}
	}
	return nil
}

func unixOrNull(t time.Time) sql.NullInt64 {
	return sql.NullInt64{Int64: t.Unix(), Valid: !t.IsZero()}
}

func timeOrZero(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return time.Unix(n.Int64, 0).UTC()
}

// AddEstimates stores each ticket's estimates, by slug, skipping those already
// stored and tickets the board doesn't have. One of unknown date is only stored
// when the ticket has none. An estimate made once the ticket
// has an attempt is a re-estimate, whatever the caller says.
func (s *Store) AddEstimates(ctx context.Context, boardID int64, bySlug map[string][]Estimate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for slug, estimates := range bySlug {
		for _, e := range estimates {
			at := unixOrNull(e.SetAt)
			if _, err := tx.ExecContext(ctx, `
INSERT OR IGNORE INTO ticket_estimates
  (board_id, board_uid, ticket_id, ticket_uid, ticket_slug, difficulty, set_by, set_at, reestimate, backfilled)
SELECT t.board_id, COALESCE(b.uid,''), t.id, t.uid, t.slug, ?, ?, ?,
  ? OR EXISTS (SELECT 1 FROM work_attempts a WHERE a.ticket_uid=t.uid AND a.started_at <= COALESCE(?, a.started_at)), ?
FROM tickets t JOIN boards b ON b.id=t.board_id
WHERE t.board_id=? AND t.slug=? AND COALESCE(t.uid,'')<>''
  AND ? IS NOT (SELECT e.difficulty FROM ticket_estimates e WHERE e.ticket_uid=t.uid ORDER BY e.id DESC LIMIT 1)
  AND (? IS NOT NULL OR NOT EXISTS (SELECT 1 FROM ticket_estimates e WHERE e.ticket_uid=t.uid))`,
				e.Difficulty, e.SetBy, at, e.Reestimate, at, e.Backfilled, boardID, slug,
				e.Difficulty, at); err != nil {
				return fmt.Errorf("add estimate of %s: %w", slug, err)
			}
		}
	}
	return tx.Commit()
}

// TicketEstimates returns the estimates of the ticket with this uid, oldest
// first. The ticket itself may be gone.
func (s *Store) TicketEstimates(ctx context.Context, ticketUID string) ([]Estimate, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT difficulty, set_by, set_at, reestimate, backfilled FROM ticket_estimates
WHERE ticket_uid=? ORDER BY COALESCE(set_at,0), id`, ticketUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Estimate
	for rows.Next() {
		var e Estimate
		var at sql.NullInt64
		if err := rows.Scan(&e.Difficulty, &e.SetBy, &at, &e.Reestimate, &e.Backfilled); err != nil {
			return nil, err
		}
		e.SetAt = timeOrZero(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

// OpenAttempt records that a run started on a ticket. A run already recorded is
// left as it is. An attempt of the same session still open belongs to a process
// that went away unseen, so it is closed as crashed.
func (s *Store) OpenAttempt(ctx context.Context, ticketID int64, a Attempt) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// One rebuilt from history says nothing about what runs now.
	if !strings.HasPrefix(a.RunID, BackfillRunPrefix) {
		if _, err := tx.ExecContext(ctx, `UPDATE work_attempts SET ended_at=MAX(started_at,?), ending=?
WHERE session_id=? AND ended_at IS NULL AND run_id<>? AND run_id NOT LIKE 'backfill:%'`,
			a.StartedAt.Unix(), AttemptCrashed, a.SessionID, a.RunID); err != nil {
			return fmt.Errorf("close earlier attempts: %w", err)
		}
	}
	observed := a.ObservedModels
	if len(observed) == 0 && a.ObservedModel != "" {
		observed = []string{a.ObservedModel}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT OR IGNORE INTO work_attempts
  (board_id, board_uid, ticket_id, ticket_uid, ticket_slug, session_id, run_id, harness,
   requested_model, observed_model, observed_models, started_at, ended_at, ending, backfilled)
SELECT t.board_id, COALESCE(b.uid,''), t.id, COALESCE(t.uid,''), t.slug, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
FROM tickets t JOIN boards b ON b.id=t.board_id WHERE t.id=?`,
		a.SessionID, a.RunID, a.Harness, a.RequestedModel, a.ObservedModel, encodeLabels(observed),
		a.StartedAt.Unix(), unixOrNull(a.EndedAt), a.Ending, a.Backfilled, ticketID); err != nil {
		return fmt.Errorf("open attempt: %w", err)
	}
	return tx.Commit()
}

// CloseAttempt records how a run ended and reports whether it was still open.
// The first ending stands.
func (s *Store) CloseAttempt(ctx context.Context, runID, ending string, at time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE work_attempts SET ended_at=MAX(started_at,?), ending=? WHERE run_id=? AND ended_at IS NULL`,
		at.Unix(), ending, runID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// BackfillRunPrefix starts the run id of an attempt rebuilt from history, whose
// process has no known marker.
const BackfillRunPrefix = "backfill:"

const attemptCols = `id, session_id, run_id, harness, requested_model, observed_model, observed_models,
  started_at, ended_at, ending, backfilled`

func (s *Store) queryAttempts(ctx context.Context, where string, args ...any) ([]Attempt, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+attemptCols+" FROM work_attempts "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attempt
	for rows.Next() {
		var a Attempt
		var observed string
		var started, ended sql.NullInt64
		if err := rows.Scan(&a.ID, &a.SessionID, &a.RunID, &a.Harness, &a.RequestedModel, &a.ObservedModel, &observed,
			&started, &ended, &a.Ending, &a.Backfilled); err != nil {
			return nil, err
		}
		a.StartedAt, a.EndedAt = timeOrZero(started), timeOrZero(ended)
		if observed != "" {
			if a.ObservedModels, err = parseLabels(observed); err != nil {
				return nil, fmt.Errorf("attempt %d observed models: %w", a.ID, err)
			}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// TicketAttempts returns the attempts on the ticket with this uid, oldest
// first. The ticket and its session may be gone.
func (s *Store) TicketAttempts(ctx context.Context, ticketUID string) ([]Attempt, error) {
	return s.queryAttempts(ctx, "WHERE ticket_uid=? ORDER BY started_at, id", ticketUID)
}

// OpenAttempts returns the attempts recorded as still running.
func (s *Store) OpenAttempts(ctx context.Context) ([]Attempt, error) {
	return s.queryAttempts(ctx, "WHERE ended_at IS NULL AND run_id NOT LIKE 'backfill:%' ORDER BY id")
}

// AttemptByRun returns the attempt of one run, or ErrNotFound.
func (s *Store) AttemptByRun(ctx context.Context, runID string) (Attempt, error) {
	return firstAttempt(s.queryAttempts(ctx, "WHERE run_id=?", runID))
}

// SessionAttemptAt returns the session's attempt that was the latest to start
// at or before at, or ErrNotFound.
func (s *Store) SessionAttemptAt(ctx context.Context, sessionID int64, at time.Time) (Attempt, error) {
	return firstAttempt(s.queryAttempts(ctx,
		"WHERE session_id=? AND started_at<=? ORDER BY started_at DESC, id DESC LIMIT 1", sessionID, at.Unix()))
}

func firstAttempt(as []Attempt, err error) (Attempt, error) {
	if err != nil {
		return Attempt{}, err
	}
	if len(as) == 0 {
		return Attempt{}, ErrNotFound
	}
	return as[0], nil
}

// ObserveAttemptModels adds models seen answering in an attempt, in order. It
// writes only when that changes the record, as the same model is reported on
// every turn.
func (s *Store) ObserveAttemptModels(ctx context.Context, runID string, models ...string) error {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	a, err := s.AttemptByRun(ctx, runID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	last, all := a.ObservedModel, slices.Clone(a.ObservedModels)
	for _, m := range models {
		if m = strings.TrimSpace(m); m == "" {
			continue
		}
		last = m
		if !slices.Contains(all, m) {
			all = append(all, m)
		}
	}
	if last == a.ObservedModel && len(all) == len(a.ObservedModels) {
		return nil
	}
	_, err = s.db.ExecContext(ctx, `UPDATE work_attempts SET observed_model=?, observed_models=? WHERE id=?`,
		last, encodeLabels(all), a.ID)
	return err
}

// AddVerdict stores a review verdict on a ticket.
func (s *Store) AddVerdict(ctx context.Context, ticketID int64, v Verdict) error {
	_, err := s.db.ExecContext(ctx, `
INSERT INTO review_verdicts
  (board_id, board_uid, ticket_id, ticket_uid, ticket_slug, attempt_id, session_id, round, commit_sha,
   source, reviewer_harness, reviewer_model, verdict, reason, created_at, backfilled)
SELECT t.board_id, COALESCE(b.uid,''), t.id, COALESCE(t.uid,''), t.slug,
  (SELECT a.id FROM work_attempts a WHERE a.ticket_uid=t.uid AND a.started_at<=?2 AND (?1='' OR a.run_id=?1)
   ORDER BY a.started_at DESC, a.id DESC LIMIT 1),
  ?3,
  CASE WHEN ?4>0 THEN ?4 ELSE
    1+(SELECT COUNT(*) FROM review_verdicts v WHERE v.ticket_uid=t.uid AND v.source=?6) END,
  ?5, ?6, ?7, ?8, ?9, ?10, ?2, ?11
FROM tickets t JOIN boards b ON b.id=t.board_id WHERE t.id=?12`,
		v.RunID, v.At.Unix(), nullID(v.SessionID), v.Round, v.Commit, v.Source,
		v.ReviewerHarness, v.ReviewerModel, v.Verdict, v.Reason, v.Backfilled, ticketID)
	return err
}

// TicketVerdicts returns the verdicts on the ticket with this uid, oldest
// first, each with the run id of the attempt it reviewed.
func (s *Store) TicketVerdicts(ctx context.Context, ticketUID string) ([]Verdict, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT COALESCE((SELECT run_id FROM work_attempts a WHERE a.id=v.attempt_id),''), v.session_id, v.round,
  v.commit_sha, v.source, v.reviewer_harness, v.reviewer_model, v.verdict, v.reason, v.created_at, v.backfilled
FROM review_verdicts v WHERE v.ticket_uid=? ORDER BY v.created_at, v.id`, ticketUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Verdict
	for rows.Next() {
		var v Verdict
		var session, at sql.NullInt64
		if err := rows.Scan(&v.RunID, &session, &v.Round, &v.Commit, &v.Source, &v.ReviewerHarness,
			&v.ReviewerModel, &v.Verdict, &v.Reason, &at, &v.Backfilled); err != nil {
			return nil, err
		}
		v.SessionID, v.At = session.Int64, timeOrZero(at)
		out = append(out, v)
	}
	return out, rows.Err()
}

// WorkBackfillDone reports whether the named one-time backfill has run.
func (s *Store) WorkBackfillDone(ctx context.Context, name string) (bool, error) {
	var done bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM work_backfills WHERE name=?)`, name).Scan(&done)
	return done, err
}

// FinishWorkBackfill marks the named one-time backfill as run.
func (s *Store) FinishWorkBackfill(ctx context.Context, name string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO work_backfills (name, done_at) VALUES (?, unixepoch())`, name)
	return err
}
