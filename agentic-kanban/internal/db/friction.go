package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"
)

// FrictionCategories are the categories a friction report may carry, in the
// order help text lists them.
var FrictionCategories = []string{"tooling", "environment", "permissions", "spec", "tests", "flaky", "review", "other"}

// IsFrictionCategory reports whether c is one of FrictionCategories.
func IsFrictionCategory(c string) bool { return slices.Contains(FrictionCategories, c) }

// FrictionReport is one thing that slowed a worker down, reported by the
// worker itself with `kanban friction report`.
type FrictionReport struct {
	ID         int64     `json:"id"`
	BoardID    int64     `json:"board_id,omitempty"`
	SessionID  int64     `json:"session_id,omitempty"`
	TicketSlug string    `json:"ticket,omitempty"`
	Harness    string    `json:"harness,omitempty"`
	Model      string    `json:"model,omitempty"`
	Category   string    `json:"category"`
	Minutes    int       `json:"minutes,omitempty"`
	Text       string    `json:"text"`
	CreatedAt  time.Time `json:"created_at"`
}

// addFrictionReports creates friction_reports. Like worker_turns it has no
// foreign keys: a report is history that outlives its session, ticket and
// board, so it carries its own snapshots of them.
func addFrictionReports(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS friction_reports (
  id INTEGER PRIMARY KEY,
  board_id INTEGER,
  session_id INTEGER,
  ticket_slug TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL,
  minutes INTEGER NOT NULL DEFAULT 0,
  text TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_friction_reports_board_created
  ON friction_reports(board_id, created_at);`); err != nil {
		return fmt.Errorf("create friction_reports: %w", err)
	}
	return nil
}

func nullID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: id != 0}
}

// AddFrictionReport stores r, stamping CreatedAt when it is zero, and returns
// it with its id.
func (s *Store) AddFrictionReport(ctx context.Context, r FrictionReport) (FrictionReport, error) {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	r.CreatedAt = r.CreatedAt.UTC().Truncate(time.Second)
	res, err := s.db.ExecContext(ctx, `INSERT INTO friction_reports
  (board_id, session_id, ticket_slug, harness, model, category, minutes, text, created_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullID(r.BoardID), nullID(r.SessionID), r.TicketSlug, r.Harness, r.Model,
		r.Category, r.Minutes, r.Text, r.CreatedAt.Unix())
	if err != nil {
		return r, err
	}
	r.ID, err = res.LastInsertId()
	return r, err
}

// ListFrictionReports returns reports made at or after since, newest first.
// boardID 0 means every board.
func (s *Store) ListFrictionReports(ctx context.Context, boardID int64, since time.Time) ([]FrictionReport, error) {
	q := `SELECT id, board_id, session_id, ticket_slug, harness, model, category, minutes, text, created_at
  FROM friction_reports WHERE created_at >= ?`
	args := []any{since.Unix()}
	if boardID != 0 {
		q += ` AND board_id = ?`
		args = append(args, boardID)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FrictionReport{}
	for rows.Next() {
		var r FrictionReport
		var board, sess sql.NullInt64
		var at int64
		if err := rows.Scan(&r.ID, &board, &sess, &r.TicketSlug, &r.Harness, &r.Model,
			&r.Category, &r.Minutes, &r.Text, &at); err != nil {
			return nil, err
		}
		r.BoardID, r.SessionID = board.Int64, sess.Int64
		r.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}
