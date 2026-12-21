package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// MetaReview is a decision model's structured verdict on one flagged worker
// session. It is stored separately from the deterministic trace score.
type MetaReview struct {
	SessionID    int64     `json:"session_id"`
	BoardID      int64     `json:"board_id,omitempty"`
	TicketSlug   string    `json:"ticket,omitempty"`
	Harness      string    `json:"harness,omitempty"`
	Model        string    `json:"model,omitempty"`
	Category     string    `json:"category"`
	RootCause    string    `json:"root_cause"`
	Evidence     []string  `json:"evidence"`
	Cause        string    `json:"cause"`
	SuggestedFix string    `json:"suggested_fix"`
	Confidence   float64   `json:"confidence"`
	DedupeKey    string    `json:"dedupe_key,omitempty"`
	DuplicateOf  string    `json:"duplicate_of,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// AddMetaReviewAttempts creates the session_meta_review_attempts ledger and
// seeds it from already-stored verdicts, so upgrading preserves today's cap.
func addMetaReviewAttempts(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS session_meta_review_attempts (
  id INTEGER PRIMARY KEY,
  board_id INTEGER NOT NULL,
  session_id INTEGER NOT NULL DEFAULT 0,
  attempted_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_session_meta_review_attempts_board_time
  ON session_meta_review_attempts(board_id, attempted_at);
INSERT INTO session_meta_review_attempts (board_id, session_id, attempted_at)
  SELECT board_id, session_id, created_at * 1000000000 FROM session_meta_reviews WHERE board_id IS NOT NULL;`); err != nil {
		return fmt.Errorf("create session_meta_review_attempts: %w", err)
	}
	return nil
}

// AddMetaReviews creates the session_meta_reviews table.
func addMetaReviews(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS session_meta_reviews (
  session_id INTEGER PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
  board_id INTEGER,
  ticket_slug TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL,
  root_cause TEXT NOT NULL,
  evidence TEXT NOT NULL DEFAULT '[]',
  cause TEXT NOT NULL,
  suggested_fix TEXT NOT NULL,
  confidence REAL NOT NULL,
  dedupe_key TEXT NOT NULL DEFAULT '',
  duplicate_of TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_session_meta_reviews_board_created
  ON session_meta_reviews(board_id, created_at);
CREATE INDEX IF NOT EXISTS idx_session_meta_reviews_dedupe
  ON session_meta_reviews(board_id, dedupe_key);`); err != nil {
		return fmt.Errorf("create session_meta_reviews: %w", err)
	}
	return nil
}

const metaReviewCols = `session_id, board_id, ticket_slug, harness, model, category,
  root_cause, evidence, cause, suggested_fix, confidence, dedupe_key, duplicate_of, created_at`

// UpsertMetaReview stores m, replacing an earlier verdict for the same
// session, and returns it with CreatedAt set.
func (s *Store) UpsertMetaReview(ctx context.Context, m MetaReview) (MetaReview, error) {
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	m.CreatedAt = m.CreatedAt.UTC().Truncate(time.Second)
	if m.Evidence == nil {
		m.Evidence = []string{}
	}
	evidence, err := json.Marshal(m.Evidence)
	if err != nil {
		return m, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO session_meta_reviews
  (session_id, board_id, ticket_slug, harness, model, category, root_cause, evidence,
   cause, suggested_fix, confidence, dedupe_key, duplicate_of, created_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
  ON CONFLICT(session_id) DO UPDATE SET
   board_id = excluded.board_id, ticket_slug = excluded.ticket_slug,
   harness = excluded.harness, model = excluded.model, category = excluded.category,
   root_cause = excluded.root_cause, evidence = excluded.evidence, cause = excluded.cause,
   suggested_fix = excluded.suggested_fix, confidence = excluded.confidence,
   dedupe_key = excluded.dedupe_key, duplicate_of = excluded.duplicate_of,
   created_at = excluded.created_at`,
		m.SessionID, nullID(m.BoardID), m.TicketSlug, m.Harness, m.Model, m.Category,
		m.RootCause, string(evidence), m.Cause, m.SuggestedFix, m.Confidence,
		m.DedupeKey, m.DuplicateOf, m.CreatedAt.Unix())
	return m, err
}

// GetMetaReview returns a session's verdict, or nil when it has none.
func (s *Store) GetMetaReview(ctx context.Context, sessionID int64) (*MetaReview, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+metaReviewCols+`
  FROM session_meta_reviews WHERE session_id = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	out, err := scanMetaReviews(rows)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return &out[0], nil
}

// MetaReviewFilter narrows ListMetaReviews. Zero values match all.
type MetaReviewFilter struct {
	BoardID int64
	Since   time.Time
	Limit   int
}

// ListMetaReviews returns stored verdicts, newest first.
func (s *Store) ListMetaReviews(ctx context.Context, f MetaReviewFilter) ([]MetaReview, error) {
	q := `SELECT ` + metaReviewCols + ` FROM session_meta_reviews WHERE 1=1`
	var args []any
	if f.BoardID != 0 {
		q += ` AND board_id = ?`
		args = append(args, f.BoardID)
	}
	if !f.Since.IsZero() {
		q += ` AND created_at >= ?`
		args = append(args, f.Since.Unix())
	}
	q += ` ORDER BY created_at DESC, session_id DESC`
	if f.Limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanMetaReviews(rows)
}

// ReserveMetaReviewAttempt atomically records one model-review attempt for
// boardID at at, if fewer than maxPerDay attempts have been recorded since
// dayStart. It returns false and the current count when the cap is reached.
// Attempts are counted, not verdicts, so invalid output, repeated reviews and
// concurrent requests all consume the budget before the model is called.
func (s *Store) ReserveMetaReviewAttempt(ctx context.Context, boardID, sessionID int64, dayStart, at time.Time, maxPerDay int) (bool, int, error) {
	if maxPerDay <= 0 {
		return false, 0, nil
	}
	res, err := s.db.ExecContext(ctx, `
INSERT INTO session_meta_review_attempts (board_id, session_id, attempted_at)
SELECT ?, ?, ?
WHERE (
  SELECT COUNT(*) FROM session_meta_review_attempts
  WHERE board_id = ? AND attempted_at >= ?
) < ?`,
		boardID, sessionID, at.UTC().UnixNano(), boardID, dayStart.UTC().UnixNano(), maxPerDay)
	if err != nil {
		return false, 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, 0, err
	}
	if n > 0 {
		return true, 0, nil
	}
	today, err := s.CountMetaReviewAttemptsSince(ctx, boardID, dayStart)
	if err != nil {
		return false, 0, err
	}
	return false, today, nil
}

// CountMetaReviewAttemptsSince counts model-review attempts recorded for
// boardID at or after since. boardID 0 counts every board.
func (s *Store) CountMetaReviewAttemptsSince(ctx context.Context, boardID int64, since time.Time) (int, error) {
	q := `SELECT COUNT(*) FROM session_meta_review_attempts WHERE attempted_at >= ?`
	args := []any{since.UTC().UnixNano()}
	if boardID != 0 {
		q += ` AND board_id = ?`
		args = append(args, boardID)
	}
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

// CountMetaReviewsSince counts verdicts stored for boardID at or after since.
// boardID 0 counts every board.
func (s *Store) CountMetaReviewsSince(ctx context.Context, boardID int64, since time.Time) (int, error) {
	q := `SELECT COUNT(*) FROM session_meta_reviews WHERE created_at >= ?`
	args := []any{since.Unix()}
	if boardID != 0 {
		q += ` AND board_id = ?`
		args = append(args, boardID)
	}
	var n int
	err := s.db.QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

func scanMetaReviews(rows *sql.Rows) ([]MetaReview, error) {
	defer rows.Close()
	out := []MetaReview{}
	for rows.Next() {
		var m MetaReview
		var board sql.NullInt64
		var evidence string
		var created int64
		if err := rows.Scan(&m.SessionID, &board, &m.TicketSlug, &m.Harness, &m.Model,
			&m.Category, &m.RootCause, &evidence, &m.Cause, &m.SuggestedFix, &m.Confidence,
			&m.DedupeKey, &m.DuplicateOf, &created); err != nil {
			return nil, err
		}
		m.BoardID = board.Int64
		if json.Unmarshal([]byte(evidence), &m.Evidence) != nil || m.Evidence == nil {
			m.Evidence = []string{}
		}
		m.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, m)
	}
	return out, rows.Err()
}

func attachMetaReviews(ctx context.Context, db *sql.DB, rows []SessionFriction) error {
	if len(rows) == 0 {
		return nil
	}
	placeholders := make([]string, len(rows))
	args := make([]any, len(rows))
	for i, r := range rows {
		placeholders[i] = "?"
		args[i] = r.SessionID
	}
	q := `SELECT ` + metaReviewCols + ` FROM session_meta_reviews WHERE session_id IN (` +
		strings.Join(placeholders, ",") + `)`
	rs, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	reviews, err := scanMetaReviews(rs)
	if err != nil {
		return err
	}
	bySession := make(map[int64]*MetaReview, len(reviews))
	for i := range reviews {
		bySession[reviews[i].SessionID] = &reviews[i]
	}
	for i := range rows {
		rows[i].MetaReview = bySession[rows[i].SessionID]
	}
	return nil
}
