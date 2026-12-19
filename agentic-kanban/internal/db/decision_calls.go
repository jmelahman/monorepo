package db

import (
	"context"
	"database/sql"
	"fmt"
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

// DecisionCall is one recorded decision-model call.
type DecisionCall struct {
	ID         int64
	CallSite   string
	BoardID    int64 // 0 when unknown
	Subject    string
	Backend    string
	Model      string
	LatencyMS  int64
	Answer     string // systemone.AnswerJSON; empty on error
	Applied    bool
	Outcome    string // what the applied answer did; see systemone.Outcome*
	Error      string
	QueueDepth *int
	At         time.Time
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

var _ systemone.Sink = (*Store)(nil)

// RecordDecisionCall stores one call and prunes rows past retention. It
// implements systemone.Sink; a nil Store records nothing.
func (s *Store) RecordDecisionCall(ctx context.Context, c systemone.Call) (int64, error) {
	if s == nil {
		return 0, nil
	}
	at := c.At
	if at.IsZero() {
		at = time.Now()
	}
	var board, depth sql.NullInt64
	if c.BoardID != 0 {
		board = sql.NullInt64{Int64: c.BoardID, Valid: true}
	}
	if c.QueueDepth != nil {
		depth = sql.NullInt64{Int64: int64(*c.QueueDepth), Valid: true}
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO decision_calls
  (call_site, board_id, subject, backend, model, latency_ms, answer, error, queue_depth, created_at_ms)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.CallSite, board, c.Subject, c.Backend, c.Model, c.Latency.Milliseconds(),
		c.Answer, c.Error, depth, at.UnixMilli())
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
// newest maxRows (when maxRows > 0). It returns how many rows it deleted.
func (s *Store) PruneDecisionCalls(ctx context.Context, before time.Time, maxRows int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM decision_calls WHERE created_at_ms < ?`, before.UnixMilli())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if maxRows <= 0 {
		return n, nil
	}
	res, err = s.db.ExecContext(ctx, `DELETE FROM decision_calls WHERE id <= (
  SELECT id FROM decision_calls ORDER BY id DESC LIMIT 1 OFFSET ?)`, maxRows)
	if err != nil {
		return n, err
	}
	m, _ := res.RowsAffected()
	return n + m, nil
}

// ListDecisionCalls returns calls made in [since, until], oldest first.
func (s *Store) ListDecisionCalls(ctx context.Context, since, until time.Time) ([]DecisionCall, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, call_site, board_id, subject, backend, model,
  latency_ms, answer, applied, outcome, error, queue_depth, created_at_ms
  FROM decision_calls WHERE created_at_ms >= ? AND created_at_ms <= ? ORDER BY created_at_ms, id`,
		since.UnixMilli(), until.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DecisionCall
	for rows.Next() {
		var c DecisionCall
		var board, depth sql.NullInt64
		var at int64
		if err := rows.Scan(&c.ID, &c.CallSite, &board, &c.Subject, &c.Backend, &c.Model,
			&c.LatencyMS, &c.Answer, &c.Applied, &c.Outcome, &c.Error, &depth, &at); err != nil {
			return nil, err
		}
		c.BoardID = board.Int64
		if depth.Valid {
			d := int(depth.Int64)
			c.QueueDepth = &d
		}
		c.At = time.UnixMilli(at).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}
