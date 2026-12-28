package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/systemone"
)

// Decision-call retention. Rows older than DecisionCallRetention, or beyond
// the newest DecisionCallMaxRows, are pruned on every insert. The age bound
// matches the longest insights window (90 days).
const (
	DecisionCallRetention = 90 * 24 * time.Hour
	DecisionCallMaxRows   = 50000
)

// DecisionReviewVerdicts are the allowed verdicts for reviewing a decision
// model's answer.
const (
	DecisionVerdictCorrect = "correct"
	DecisionVerdictWrong   = "wrong"
	DecisionVerdictUnsure  = "unsure"
)

// ValidDecisionVerdict reports whether v is a valid review verdict.
func ValidDecisionVerdict(v string) bool {
	return v == DecisionVerdictCorrect || v == DecisionVerdictWrong || v == DecisionVerdictUnsure
}

// DecisionCall is one recorded decision-model call.
type DecisionCall struct {
	ID         int64
	CallSite   string
	BoardID    int64 // 0 when unknown
	Subject    string
	Backend    string
	Model      string
	LatencyMS  int64
	State      string // bounded, redacted state text sent to the model
	Answer     string // systemone.AnswerJSON; empty on error
	Status     string // systemone.StatusOK, StatusTimeout, StatusError; empty on legacy rows
	Applied    bool
	Outcome    string // what the applied answer did; see systemone.Outcome*
	Error      string
	QueueDepth *int
	At         time.Time
}

// EffectiveStatus returns the call's status, inferring from Error on rows
// written before the status column existed.
func (c DecisionCall) EffectiveStatus() string {
	switch c.Status {
	case systemone.StatusOK, systemone.StatusTimeout, systemone.StatusError:
		return c.Status
	}
	if c.Error == "" {
		return systemone.StatusOK
	}
	lower := strings.ToLower(c.Error)
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") {
		return systemone.StatusTimeout
	}
	return systemone.StatusError
}

// DecisionReview is a human or director judgement of one question answered by
// a DecisionCall.
type DecisionReview struct {
	ID         int64     `json:"id"`
	CallID     int64     `json:"call_id"`
	QuestionID string    `json:"question_id"`
	Verdict    string    `json:"verdict"`
	Expected   string    `json:"expected,omitempty"`
	Note       string    `json:"note,omitempty"`
	Reviewer   string    `json:"reviewer,omitempty"`
	ReviewedAt time.Time `json:"reviewed_at"`
}

// DecisionCallFilter selects rows for ListDecisionCallsFiltered.
type DecisionCallFilter struct {
	CallSite   string
	Model      string
	Unreviewed bool
	Since      time.Time
	Limit      int
}

// DecisionCallWithReviews pairs a call with its per-question reviews.
type DecisionCallWithReviews struct {
	Call    DecisionCall
	Reviews []DecisionReview
}

// addDecisionCalls creates decision_calls. Like worker_turns it has no
// foreign keys: the record outlives the ticket, session or board it scored.
func addDecisionCalls(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS decision_calls (
  id INTEGER PRIMARY KEY,
  call_site TEXT NOT NULL,
  board_id INTEGER,
  subject TEXT NOT NULL DEFAULT '',
  backend TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  latency_ms INTEGER NOT NULL,
  answer TEXT NOT NULL DEFAULT '',
  applied INTEGER NOT NULL DEFAULT 0,
  outcome TEXT NOT NULL DEFAULT '',
  error TEXT NOT NULL DEFAULT '',
  queue_depth INTEGER,
  created_at_ms INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_decision_calls_created
  ON decision_calls(created_at_ms);`); err != nil {
		return fmt.Errorf("create decision_calls: %w", err)
	}
	return nil
}

// addDecisionCallStateAndReviews adds the bounded redacted state and status
// columns to decision_calls and creates decision_reviews.
func addDecisionCallStateAndReviews(tx *sql.Tx) error {
	for _, col := range []struct{ name, ddl string }{
		{"state", `ALTER TABLE decision_calls ADD COLUMN state TEXT NOT NULL DEFAULT ''`},
		{"status", `ALTER TABLE decision_calls ADD COLUMN status TEXT NOT NULL DEFAULT ''`},
	} {
		exists, err := hasColumn(tx, "decision_calls", col.name)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.Exec(col.ddl); err != nil {
			return fmt.Errorf("add decision_calls.%s: %w", col.name, err)
		}
	}
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS decision_reviews (
  id INTEGER PRIMARY KEY,
  call_id INTEGER NOT NULL,
  question_id TEXT NOT NULL,
  verdict TEXT NOT NULL,
  expected TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  reviewer TEXT NOT NULL DEFAULT '',
  reviewed_at_ms INTEGER NOT NULL,
  UNIQUE(call_id, question_id)
)`,
		`CREATE INDEX IF NOT EXISTS idx_decision_reviews_call ON decision_reviews(call_id)`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate decision calls state/reviews: %w", err)
		}
	}
	return nil
}

var _ systemone.Sink = (*Store)(nil)

// RecordDecisionCall stores one call and prunes rows past retention. It
// implements systemone.Sink; a nil Store records nothing. State is always
// scrubbed and truncated via systemone.PrepareState so unredacted or unbounded
// prompts can never be persisted.
func (s *Store) RecordDecisionCall(ctx context.Context, c systemone.Call) (int64, error) {
	if s == nil {
		return 0, nil
	}
	at := c.At
	if at.IsZero() {
		at = time.Now()
	}
	state := systemone.PrepareState(c.State)
	status := c.Status
	if status == "" {
		if c.Error == "" {
			status = systemone.StatusOK
		} else {
			lower := strings.ToLower(c.Error)
			if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") {
				status = systemone.StatusTimeout
			} else {
				status = systemone.StatusError
			}
		}
	}
	var board, depth sql.NullInt64
	if c.BoardID != 0 {
		board = sql.NullInt64{Int64: c.BoardID, Valid: true}
	}
	if c.QueueDepth != nil {
		depth = sql.NullInt64{Int64: int64(*c.QueueDepth), Valid: true}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO decision_calls
  (call_site, board_id, subject, backend, model, latency_ms, state, answer, status, error, queue_depth, created_at_ms)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.CallSite, board, c.Subject, c.Backend, c.Model, c.Latency.Milliseconds(),
		state, c.Answer, status, c.Error, depth, at.UnixMilli())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := s.PruneDecisionCalls(ctx, time.Now().Add(-DecisionCallRetention), DecisionCallMaxRows); err != nil {
		return id, fmt.Errorf("prune decision calls: %w", err)
	}
	return id, nil
}

// MarkDecisionCallApplied records that the call's answer changed what its
// call site did, and what that was.
func (s *Store) MarkDecisionCallApplied(ctx context.Context, id int64, outcome string) error {
	if s == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE decision_calls SET applied = 1, outcome = ? WHERE id = ?`, outcome, id)
	return err
}

// PruneDecisionCalls deletes calls made before before, then all but the
// newest maxRows (when maxRows > 0), along with any orphaned reviews. It
// returns how many decision_calls rows it deleted.
func (s *Store) PruneDecisionCalls(ctx context.Context, before time.Time, maxRows int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM decision_calls WHERE created_at_ms < ?`, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if maxRows > 0 {
		res, err = s.db.ExecContext(ctx, `DELETE FROM decision_calls WHERE id <= (
  SELECT id FROM decision_calls ORDER BY id DESC LIMIT 1 OFFSET ?)`, maxRows)
		if err != nil {
			return n, err
		}
		m, _ := res.RowsAffected()
		n += m
	}
	if n > 0 {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM decision_reviews WHERE call_id NOT IN (SELECT id FROM decision_calls)`); err != nil {
			return n, err
		}
	}
	return n, nil
}

func scanDecisionCall(scan func(dest ...any) error) (DecisionCall, error) {
	var c DecisionCall
	var board, depth sql.NullInt64
	var at int64
	if err := scan(&c.ID, &c.CallSite, &board, &c.Subject, &c.Backend, &c.Model,
		&c.LatencyMS, &c.State, &c.Answer, &c.Status, &c.Applied, &c.Outcome, &c.Error, &depth, &at); err != nil {
		return DecisionCall{}, err
	}
	c.BoardID = board.Int64
	if depth.Valid {
		d := int(depth.Int64)
		c.QueueDepth = &d
	}
	c.At = time.UnixMilli(at).UTC()
	return c, nil
}

// ListDecisionCalls returns calls made in [since, until], oldest first.
func (s *Store) ListDecisionCalls(ctx context.Context, since, until time.Time) ([]DecisionCall, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, call_site, board_id, subject, backend, model,
  latency_ms, state, answer, status, applied, outcome, error, queue_depth, created_at_ms
  FROM decision_calls WHERE created_at_ms >= ? AND created_at_ms <= ? ORDER BY created_at_ms, id`,
		since.UnixMilli(), until.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DecisionCall
	for rows.Next() {
		c, err := scanDecisionCall(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetDecisionCall returns one recorded call and its reviews.
func (s *Store) GetDecisionCall(ctx context.Context, id int64) (*DecisionCall, []DecisionReview, error) {
	row := s.db.QueryRowContext(ctx, `SELECT id, call_site, board_id, subject, backend, model,
  latency_ms, state, answer, status, applied, outcome, error, queue_depth, created_at_ms
  FROM decision_calls WHERE id = ?`, id)
	c, err := scanDecisionCall(row.Scan)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	reviews, err := s.listDecisionReviewsForCall(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return &c, reviews, nil
}

func (s *Store) listDecisionReviewsForCall(ctx context.Context, callID int64) ([]DecisionReview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, call_id, question_id, verdict, expected, note, reviewer, reviewed_at_ms
  FROM decision_reviews WHERE call_id = ? ORDER BY question_id`, callID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DecisionReview
	for rows.Next() {
		var r DecisionReview
		var at int64
		if err := rows.Scan(&r.ID, &r.CallID, &r.QuestionID, &r.Verdict, &r.Expected, &r.Note, &r.Reviewer, &at); err != nil {
			return nil, err
		}
		r.ReviewedAt = time.UnixMilli(at).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListDecisionReviewsInWindow returns all reviews whose parent decision call
// falls in [since, until], keyed by call_id.
func (s *Store) ListDecisionReviewsInWindow(ctx context.Context, since, until time.Time) (map[int64][]DecisionReview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.call_id, r.question_id, r.verdict, r.expected, r.note, r.reviewer, r.reviewed_at_ms
  FROM decision_reviews r
  JOIN decision_calls c ON c.id = r.call_id
  WHERE c.created_at_ms >= ? AND c.created_at_ms <= ?
  ORDER BY r.call_id, r.question_id`, since.UnixMilli(), until.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]DecisionReview{}
	for rows.Next() {
		var r DecisionReview
		var at int64
		if err := rows.Scan(&r.ID, &r.CallID, &r.QuestionID, &r.Verdict, &r.Expected, &r.Note, &r.Reviewer, &at); err != nil {
			return nil, err
		}
		r.ReviewedAt = time.UnixMilli(at).UTC()
		out[r.CallID] = append(out[r.CallID], r)
	}
	return out, rows.Err()
}

// ListDecisionCallsFiltered lists calls newest first with optional filters and
// attaches each call's reviews. It omits the bounded state column (only
// GetDecisionCall loads state). When Unreviewed is true, filtering and LIMIT
// run directly in SQL so large tables are never scanned into Go memory.
func (s *Store) ListDecisionCallsFiltered(ctx context.Context, f DecisionCallFilter) ([]DecisionCallWithReviews, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	var where []string
	var args []any
	if f.CallSite != "" {
		where = append(where, "c.call_site = ?")
		args = append(args, f.CallSite)
	}
	if f.Model != "" {
		where = append(where, "c.model = ?")
		args = append(args, f.Model)
	}
	if !f.Since.IsZero() {
		where = append(where, "c.created_at_ms >= ?")
		args = append(args, f.Since.UnixMilli())
	}
	if f.Unreviewed {
		where = append(where,
			"c.error = ''",
			"(c.status = '' OR c.status = 'ok')",
			"c.answer != ''",
			"json_valid(c.answer)",
			`EXISTS (
				SELECT 1 FROM json_each(c.answer) AS q
				WHERE NOT EXISTS (
					SELECT 1 FROM decision_reviews r
					WHERE r.call_id = c.id AND r.question_id = q.key
				)
			)`,
		)
	}
	q := `SELECT c.id, c.call_site, c.board_id, c.subject, c.backend, c.model,
  c.latency_ms, '', c.answer, c.status, c.applied, c.outcome, c.error, c.queue_depth, c.created_at_ms
  FROM decision_calls c`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY c.created_at_ms DESC, c.id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	calls := make([]DecisionCall, 0, min(limit, 64))
	callIDs := make([]int64, 0, min(limit, 64))
	for rows.Next() {
		c, err := scanDecisionCall(rows.Scan)
		if err != nil {
			rows.Close()
			return nil, err
		}
		calls = append(calls, c)
		callIDs = append(callIDs, c.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(calls) == 0 {
		return nil, nil
	}
	byCall, err := s.listDecisionReviewsForCalls(ctx, callIDs)
	if err != nil {
		return nil, err
	}
	out := make([]DecisionCallWithReviews, 0, len(calls))
	for _, c := range calls {
		out = append(out, DecisionCallWithReviews{Call: c, Reviews: byCall[c.ID]})
	}
	return out, nil
}

func (s *Store) listDecisionReviewsForCalls(ctx context.Context, callIDs []int64) (map[int64][]DecisionReview, error) {
	if len(callIDs) == 0 {
		return map[int64][]DecisionReview{}, nil
	}
	placeholders := strings.Repeat("?,", len(callIDs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(callIDs))
	for i, id := range callIDs {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, call_id, question_id, verdict, expected, note, reviewer, reviewed_at_ms
  FROM decision_reviews
  WHERE call_id IN (`+placeholders+`)
  ORDER BY call_id, question_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]DecisionReview, len(callIDs))
	for rows.Next() {
		var r DecisionReview
		var at int64
		if err := rows.Scan(&r.ID, &r.CallID, &r.QuestionID, &r.Verdict, &r.Expected, &r.Note, &r.Reviewer, &at); err != nil {
			return nil, err
		}
		r.ReviewedAt = time.UnixMilli(at).UTC()
		out[r.CallID] = append(out[r.CallID], r)
	}
	return out, rows.Err()
}

// UpsertDecisionReview records or updates a review for (call_id, question_id).
func (s *Store) UpsertDecisionReview(ctx context.Context, r DecisionReview) (*DecisionReview, error) {
	if !ValidDecisionVerdict(r.Verdict) {
		return nil, fmt.Errorf("invalid verdict %q", r.Verdict)
	}
	if r.QuestionID == "" {
		return nil, errors.New("question_id is required")
	}
	at := r.ReviewedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO decision_reviews
  (call_id, question_id, verdict, expected, note, reviewer, reviewed_at_ms)
  VALUES (?, ?, ?, ?, ?, ?, ?)
  ON CONFLICT(call_id, question_id) DO UPDATE SET
    verdict = excluded.verdict,
    expected = excluded.expected,
    note = excluded.note,
    reviewer = excluded.reviewer,
    reviewed_at_ms = excluded.reviewed_at_ms`,
		r.CallID, r.QuestionID, r.Verdict, r.Expected, r.Note, r.Reviewer, at.UnixMilli())
	if err != nil {
		return nil, err
	}
	var out DecisionReview
	var ts int64
	if err := s.db.QueryRowContext(ctx, `SELECT id, call_id, question_id, verdict, expected, note, reviewer, reviewed_at_ms
  FROM decision_reviews WHERE call_id = ? AND question_id = ?`, r.CallID, r.QuestionID).
		Scan(&out.ID, &out.CallID, &out.QuestionID, &out.Verdict, &out.Expected, &out.Note, &out.Reviewer, &ts); err != nil {
		return nil, err
	}
	out.ReviewedAt = time.UnixMilli(ts).UTC()
	return &out, nil
}
