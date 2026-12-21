package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// SessionFriction is the trace analyzer's verdict on one worker session:
// a 0–100 score and the signals behind it, read from the session's agent
// logs (see internal/friction and docs/design/agent-friction.md).
type SessionFriction struct {
	SessionID    int64  `json:"session_id"`
	BoardID      int64  `json:"board_id,omitempty"`
	TicketSlug   string `json:"ticket,omitempty"`
	Harness      string `json:"harness,omitempty"`
	TaskCategory string `json:"task_category,omitempty"`
	Score        int    `json:"score"`
	Flagged      bool   `json:"flagged"`
	// FlaggedAt is when the session was first flagged. It survives
	// re-analysis so a check-in reports a session once.
	FlaggedAt *time.Time `json:"flagged_at,omitempty"`
	// Signals is friction.Result as JSON: the signals, their evidence
	// pointers and the score's components.
	Signals json.RawMessage `json:"signals"`
	// Sources are the logs read, redacted.
	Sources     []string  `json:"sources"`
	Tokens      int64     `json:"tokens,omitempty"`
	DiffLines   int       `json:"diff_lines,omitempty"`
	WallSeconds int64     `json:"wall_seconds,omitempty"`
	AnalyzedAt  time.Time `json:"analyzed_at"`
	// MetaReview is the opt-in decision model's verdict on this session,
	// when one has been stored.
	MetaReview *MetaReview `json:"meta_review,omitempty"`
}

// Delete the score with its session: SQLite can reuse session IDs.
func addSessionFriction(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS session_friction (
  session_id INTEGER PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
  board_id INTEGER,
  ticket_slug TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL DEFAULT '',
  task_category TEXT NOT NULL DEFAULT '',
  score INTEGER NOT NULL,
  flagged INTEGER NOT NULL DEFAULT 0,
  flagged_at INTEGER,
  signals TEXT NOT NULL DEFAULT '{}',
  sources TEXT NOT NULL DEFAULT '[]',
  tokens INTEGER NOT NULL DEFAULT 0,
  diff_lines INTEGER NOT NULL DEFAULT 0,
  wall_seconds INTEGER NOT NULL DEFAULT 0,
  analyzed_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_session_friction_board_flagged
  ON session_friction(board_id, flagged_at);
CREATE INDEX IF NOT EXISTS idx_session_friction_analyzed
  ON session_friction(analyzed_at);`); err != nil {
		return fmt.Errorf("create session_friction: %w", err)
	}
	return nil
}

// UpsertSessionFriction stores f, replacing an earlier analysis of the same
// session. A session already flagged keeps its first FlaggedAt; one no
// longer flagged loses it. It returns f as stored.
func (s *Store) UpsertSessionFriction(ctx context.Context, f SessionFriction) (SessionFriction, error) {
	if f.AnalyzedAt.IsZero() {
		f.AnalyzedAt = time.Now()
	}
	f.AnalyzedAt = f.AnalyzedAt.UTC()
	if len(f.Signals) == 0 {
		f.Signals = json.RawMessage(`{}`)
	}
	if f.Sources == nil {
		f.Sources = []string{}
	}
	sources, err := json.Marshal(f.Sources)
	if err != nil {
		return f, err
	}
	var flaggedAt sql.NullInt64
	if f.Flagged {
		flaggedAt = sql.NullInt64{Int64: f.AnalyzedAt.UnixNano(), Valid: true}
	}
	err = s.db.QueryRowContext(ctx, `INSERT INTO session_friction
  (session_id, board_id, ticket_slug, harness, task_category, score, flagged, flagged_at,
   signals, sources, tokens, diff_lines, wall_seconds, analyzed_at)
  VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
  ON CONFLICT(session_id) DO UPDATE SET
   board_id = excluded.board_id, ticket_slug = excluded.ticket_slug,
   harness = excluded.harness, task_category = excluded.task_category,
   score = excluded.score, flagged = excluded.flagged,
   flagged_at = CASE WHEN excluded.flagged = 1
     THEN COALESCE(session_friction.flagged_at, excluded.flagged_at) ELSE NULL END,
   signals = excluded.signals, sources = excluded.sources, tokens = excluded.tokens,
   diff_lines = excluded.diff_lines, wall_seconds = excluded.wall_seconds,
   analyzed_at = excluded.analyzed_at RETURNING flagged_at`,
		f.SessionID, nullID(f.BoardID), f.TicketSlug, f.Harness, f.TaskCategory, f.Score,
		f.Flagged, flaggedAt, string(f.Signals), string(sources), f.Tokens, f.DiffLines,
		f.WallSeconds, f.AnalyzedAt.UnixNano()).Scan(&flaggedAt)
	f.FlaggedAt = nil
	if flaggedAt.Valid {
		at := time.Unix(0, flaggedAt.Int64).UTC()
		f.FlaggedAt = &at
	}
	return f, err
}

// SessionFrictionFilter narrows ListSessionFriction. Zero values match all.
type SessionFrictionFilter struct {
	BoardID int64
	// FlaggedOnly keeps flagged sessions.
	FlaggedOnly bool
	// Since keeps sessions analyzed at or after it; with FlaggedOnly, those
	// first flagged at or after it.
	Since time.Time
	Limit int
}

const sessionFrictionCols = `session_id, board_id, ticket_slug, harness, task_category, score,
  flagged, flagged_at, signals, sources, tokens, diff_lines, wall_seconds, analyzed_at`

// GetSessionFriction returns a session's analysis, or nil when it has none.
func (s *Store) GetSessionFriction(ctx context.Context, sessionID int64) (*SessionFriction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionFrictionCols+`
  FROM session_friction WHERE session_id = ?`, sessionID)
	if err != nil {
		return nil, err
	}
	out, err := scanSessionFriction(rows)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	if err := attachMetaReviews(ctx, s.db, out); err != nil {
		return nil, err
	}
	return &out[0], nil
}

// ListSessionFriction returns analyses matching f, highest score first.
func (s *Store) ListSessionFriction(ctx context.Context, f SessionFrictionFilter) ([]SessionFriction, error) {
	q := `SELECT ` + sessionFrictionCols + ` FROM session_friction WHERE 1=1`
	var args []any
	if f.BoardID != 0 {
		q += ` AND board_id = ?`
		args = append(args, f.BoardID)
	}
	if f.FlaggedOnly {
		q += ` AND flagged = 1`
		if !f.Since.IsZero() {
			q += ` AND flagged_at >= ?`
			args = append(args, f.Since.UnixNano())
		}
	} else if !f.Since.IsZero() {
		q += ` AND analyzed_at >= ?`
		args = append(args, f.Since.UnixNano())
	}
	q += ` ORDER BY score DESC, session_id DESC`
	if f.Limit > 0 {
		q += fmt.Sprintf(` LIMIT %d`, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out, err := scanSessionFriction(rows)
	if err != nil {
		return nil, err
	}
	if err := attachMetaReviews(ctx, s.db, out); err != nil {
		return nil, err
	}
	return out, nil
}

func scanSessionFriction(rows *sql.Rows) ([]SessionFriction, error) {
	defer rows.Close()
	out := []SessionFriction{}
	for rows.Next() {
		var f SessionFriction
		var board, flaggedAt sql.NullInt64
		var signals, sources string
		var analyzed int64
		if err := rows.Scan(&f.SessionID, &board, &f.TicketSlug, &f.Harness, &f.TaskCategory,
			&f.Score, &f.Flagged, &flaggedAt, &signals, &sources, &f.Tokens, &f.DiffLines,
			&f.WallSeconds, &analyzed); err != nil {
			return nil, err
		}
		f.BoardID = board.Int64
		if flaggedAt.Valid {
			t := time.Unix(0, flaggedAt.Int64).UTC()
			f.FlaggedAt = &t
		}
		f.Signals = json.RawMessage(signals)
		if json.Unmarshal([]byte(sources), &f.Sources) != nil || f.Sources == nil {
			f.Sources = []string{}
		}
		f.AnalyzedAt = time.Unix(0, analyzed).UTC()
		out = append(out, f)
	}
	return out, rows.Err()
}

// SessionDurations returns the run times, in seconds, of the board's
// sessions in task category cat that started at or after since and have
// stopped, leaving out session except.
func (s *Store) SessionDurations(ctx context.Context, boardID int64, cat string, since time.Time, except int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.stopped_at - s.started_at
  FROM sessions s JOIN tickets t ON t.id = s.ticket_id
  WHERE t.board_id = ? AND COALESCE(s.task_category, '') = ? AND s.id != ?
    AND s.started_at >= ? AND s.stopped_at > s.started_at AND s.stopped_at <= (SELECT started_at FROM sessions WHERE id=?)`,
		boardID, cat, except, since.Unix(), except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var d int64
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SessionTurnTokens recovers usage when the Codex rollout has rotated out.
// Match ticket identity because SQLite can reuse a deleted session's id.
func (s *Store) SessionTurnTokens(ctx context.Context, id int64) (int64, string, error) {
	var total int64
	var turn string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(w.total_tokens),0),COALESCE(MIN(w.turn_id),'')
 FROM worker_turns w JOIN sessions s ON s.id=w.session_id JOIN tickets t ON s.ticket_id=t.id JOIN boards b ON b.id=t.board_id AND b.uid=w.board_uid
 WHERE s.id=? AND t.uid=w.ticket_uid AND w.total_tokens IS NOT NULL`, id).Scan(&total, &turn)
	if turn != "" {
		turn = "turn:" + turn
	}
	return total, turn, err
}
