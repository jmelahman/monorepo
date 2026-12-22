package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// TicketKey names a ticket by its board and current slug.
type TicketKey struct {
	BoardID int64
	Slug    string
}

// workRecordTickets joins the boards in the JSON array ?1 and the current
// ticket to a work record r. A record follows its ticket through a rename. One
// whose ticket is gone keeps the slug it was stored with, unless another ticket
// has that slug now.
const workRecordTickets = `
JOIN boards b ON b.id=r.board_id AND (r.board_uid='' OR COALESCE(b.uid,'')=r.board_uid)
LEFT JOIN tickets t ON t.board_id=r.board_id AND t.uid=r.ticket_uid
WHERE r.board_id IN (SELECT value FROM json_each(?1)) AND (t.id IS NOT NULL OR NOT EXISTS (
  SELECT 1 FROM tickets o WHERE o.board_id=r.board_id AND o.slug=r.ticket_slug))`

// BoardAttempts returns the attempts on every ticket of the given boards, each
// ticket's oldest first.
func (s *Store) BoardAttempts(ctx context.Context, boardIDs []int64) (map[TicketKey][]Attempt, error) {
	return boardRecords(ctx, s, boardIDs, `
SELECT r.board_id, COALESCE(t.slug, r.ticket_slug), r.id, r.harness, r.requested_model, r.observed_model,
  r.observed_models, r.started_at, r.ended_at, r.ending, r.backfilled, r.session_id, r.run_id
FROM work_attempts r `+workRecordTickets+` ORDER BY r.started_at, r.id`,
		func(rows *sql.Rows, key *TicketKey) (Attempt, error) {
			var a Attempt
			var observed string
			var started, ended sql.NullInt64
			err := rows.Scan(&key.BoardID, &key.Slug, &a.ID, &a.Harness, &a.RequestedModel, &a.ObservedModel,
				&observed, &started, &ended, &a.Ending, &a.Backfilled, &a.SessionID, &a.RunID)
			if err == nil && observed != "" {
				a.ObservedModels, err = parseLabels(observed)
			}
			a.StartedAt, a.EndedAt = timeOrZero(started), timeOrZero(ended)
			return a, err
		})
}

// BoardVerdicts returns the review verdicts on every ticket of the given
// boards, each ticket's oldest first. RunID and the session are left out.
func (s *Store) BoardVerdicts(ctx context.Context, boardIDs []int64) (map[TicketKey][]Verdict, error) {
	return boardRecords(ctx, s, boardIDs, `
SELECT r.board_id, COALESCE(t.slug, r.ticket_slug), r.round, r.commit_sha, r.source, r.reviewer_harness,
  r.reviewer_model, r.verdict, r.reason, r.created_at, r.backfilled
FROM review_verdicts r `+workRecordTickets+` ORDER BY r.created_at, r.id`,
		func(rows *sql.Rows, key *TicketKey) (Verdict, error) {
			var v Verdict
			var at sql.NullInt64
			err := rows.Scan(&key.BoardID, &key.Slug, &v.Round, &v.Commit, &v.Source, &v.ReviewerHarness,
				&v.ReviewerModel, &v.Verdict, &v.Reason, &at, &v.Backfilled)
			v.At = timeOrZero(at)
			return v, err
		})
}

// BoardUsage returns what every ticket of the given boards used.
func (s *Store) BoardUsage(ctx context.Context, boardIDs []int64) (map[TicketKey][]TokenUsage, error) {
	return boardRecords(ctx, s, boardIDs, `
SELECT r.board_id, COALESCE(t.slug, r.ticket_slug), `+usageCols+`
FROM token_usage r `+workRecordTickets+` AND r.ticket_uid<>'' ORDER BY r.first_at, r.id`,
		func(rows *sql.Rows, key *TicketKey) (TokenUsage, error) {
			return scanUsage(rows, &key.BoardID, &key.Slug)
		})
}

func boardRecords[T any](ctx context.Context, s *Store, boardIDs []int64, query string, scan func(*sql.Rows, *TicketKey) (T, error)) (map[TicketKey][]T, error) {
	out := map[TicketKey][]T{}
	if len(boardIDs) == 0 {
		return out, nil
	}
	ids, err := json.Marshal(boardIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, query, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key TicketKey
		rec, err := scan(rows, &key)
		if err != nil {
			return nil, err
		}
		out[key] = append(out[key], rec)
	}
	return out, rows.Err()
}

// BoardSizes returns the latest estimate of every estimated ticket of the
// given boards.
func (s *Store) BoardSizes(ctx context.Context, boardIDs []int64) (map[TicketKey]string, error) {
	all, err := boardRecords(ctx, s, boardIDs, `
SELECT r.board_id, COALESCE(t.slug, r.ticket_slug), r.difficulty
FROM ticket_estimates r `+workRecordTickets+` ORDER BY r.id`,
		func(rows *sql.Rows, key *TicketKey) (string, error) {
			var size string
			err := rows.Scan(&key.BoardID, &key.Slug, &size)
			return size, err
		})
	if err != nil {
		return nil, err
	}
	out := make(map[TicketKey]string, len(all))
	for key, sizes := range all {
		out[key] = sizes[len(sizes)-1]
	}
	return out, nil
}

// BoardTicketIDs names every ticket of the given boards by its row ID, which
// is how a job refers to it.
func (s *Store) BoardTicketIDs(ctx context.Context, boardIDs []int64) (map[int64]TicketKey, error) {
	out := map[int64]TicketKey{}
	ids, err := json.Marshal(boardIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, board_id, slug FROM tickets WHERE board_id IN (SELECT value FROM json_each(?))`, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var key TicketKey
		if err := rows.Scan(&id, &key.BoardID, &key.Slug); err != nil {
			return nil, err
		}
		out[id] = key
	}
	return out, rows.Err()
}

// WorkRecordsSince returns when this server began to record work as it
// happens, or the zero time when it hasn't. Records from before that are
// backfilled, and director reviews were not kept.
func (s *Store) WorkRecordsSince(ctx context.Context) (time.Time, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(done_at) FROM work_backfills WHERE name NOT LIKE 'token-usage%'`).Scan(&at)
	return timeOrZero(at), err
}
