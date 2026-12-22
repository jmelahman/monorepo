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
	FixBoardID int64     `json:"fix_board_id,omitempty"`
	FixTicket  string    `json:"fix_ticket,omitempty"`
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
  (board_id, session_id, ticket_slug, harness, model, category, minutes, text, fix_board_id, fix_ticket_slug, created_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullID(r.BoardID), nullID(r.SessionID), r.TicketSlug, r.Harness, r.Model,
		r.Category, r.Minutes, r.Text, nullID(r.FixBoardID), r.FixTicket, r.CreatedAt.Unix())
	if err != nil {
		return r, err
	}
	r.ID, err = res.LastInsertId()
	return r, err
}

const frictionSelect = `SELECT id, board_id, session_id, ticket_slug, harness, model, category, minutes, text, fix_board_id, fix_ticket_slug, created_at FROM friction_reports`

func (s *Store) queryFrictionReports(ctx context.Context, q string, args ...any) ([]FrictionReport, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FrictionReport{}
	for rows.Next() {
		var r FrictionReport
		var board, sess, fixBoard sql.NullInt64
		var at int64
		if err := rows.Scan(&r.ID, &board, &sess, &r.TicketSlug, &r.Harness, &r.Model,
			&r.Category, &r.Minutes, &r.Text, &fixBoard, &r.FixTicket, &at); err != nil {
			return nil, err
		}
		r.BoardID, r.SessionID, r.FixBoardID = board.Int64, sess.Int64, fixBoard.Int64
		r.CreatedAt = time.Unix(at, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListFrictionReports returns reports made at or after since, newest first.
// boardID 0 means every board.
func (s *Store) ListFrictionReports(ctx context.Context, boardID int64, since time.Time) ([]FrictionReport, error) {
	q := frictionSelect + ` WHERE created_at >= ?`
	args := []any{since.Unix()}
	if boardID != 0 {
		q += ` AND board_id = ?`
		args = append(args, boardID)
	}
	q += ` ORDER BY created_at DESC, id DESC`
	return s.queryFrictionReports(ctx, q, args...)
}

// ListFrictionReportsInWindow returns reports made in [since, until], oldest
// first. When boardIDs is non-empty, only reports on those boards are returned.
func (s *Store) ListFrictionReportsInWindow(ctx context.Context, boardIDs []int64, since, until time.Time) ([]FrictionReport, error) {
	q := frictionSelect + ` WHERE created_at >= ? AND created_at <= ?`
	args := []any{since.Unix(), until.Unix()}
	if len(boardIDs) > 0 {
		q += ` AND board_id IN (` + placeholders(len(boardIDs)) + `)`
		for _, id := range boardIDs {
			args = append(args, id)
		}
	}
	q += ` ORDER BY created_at ASC, id ASC`
	return s.queryFrictionReports(ctx, q, args...)
}

// ListLinkedFrictionReports returns reports linked to a fix ticket. When
// boardIDs is non-empty, only reports linked to fixes on those boards are
// returned.
func (s *Store) ListLinkedFrictionReports(ctx context.Context, boardIDs []int64) ([]FrictionReport, error) {
	q := frictionSelect + ` WHERE fix_ticket_slug != ''`
	var args []any
	if len(boardIDs) > 0 {
		q += ` AND fix_board_id IN (` + placeholders(len(boardIDs)) + `)`
		for _, id := range boardIDs {
			args = append(args, id)
		}
	}
	q += ` ORDER BY created_at ASC, id ASC`
	return s.queryFrictionReports(ctx, q, args...)
}

// GetFrictionReportsByIDs returns friction reports matching ids in the order
// they exist in the table.
func (s *Store) GetFrictionReportsByIDs(ctx context.Context, ids []int64) ([]FrictionReport, error) {
	if len(ids) == 0 {
		return []FrictionReport{}, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return s.queryFrictionReports(ctx, frictionSelect+` WHERE id IN (`+placeholders(len(ids))+`) ORDER BY id ASC`, args...)
}

// LinkFrictionReports links every report in ids to (fixBoardID, fixTicket), or
// clears the link when fixTicket is empty. It fails with ErrNotFound if any id
// does not exist, without modifying any row.
func (s *Store) LinkFrictionReports(ctx context.Context, ids []int64, fixBoardID int64, fixTicket string) ([]FrictionReport, error) {
	if len(ids) == 0 {
		return []FrictionReport{}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ph := placeholders(len(ids))
	idArgs := make([]any, len(ids))
	for i, id := range ids {
		idArgs[i] = id
	}
	var found int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM friction_reports WHERE id IN (`+ph+`)`, idArgs...).Scan(&found); err != nil {
		return nil, err
	}
	if found != len(ids) {
		return nil, fmt.Errorf("friction report not found: %w", ErrNotFound)
	}
	args := make([]any, 0, len(ids)+2)
	args = append(args, nullID(fixBoardID), fixTicket)
	args = append(args, idArgs...)
	if _, err := tx.ExecContext(ctx,
		`UPDATE friction_reports SET fix_board_id = ?, fix_ticket_slug = ? WHERE id IN (`+ph+`)`, args...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetFrictionReportsByIDs(ctx, ids)
}
