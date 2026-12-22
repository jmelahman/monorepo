package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Worker turns

// UpsertWorkerTurns inserts or updates Codex turn evidence. The conflict key
// is (session_id, turn_id), so re-reading a rollout or replaying duplicate
// events updates the same row in place instead of duplicating time or tokens.
// Attribution snapshots (board, ticket, requested model, task category) are
// written on first insert and preserved on update so a resumed/re-read turn
// cannot be relabeled after the fact. Models and tokens already known stay when
// the new evidence has none: they may have come from the harness's log.
func (s *Store) UpsertWorkerTurns(ctx context.Context, turns []WorkerTurn) error {
	if len(turns) == 0 {
		return nil
	}
	s.workerTurnMu.Lock()
	defer s.workerTurnMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO worker_turns (
  session_id, board_id, board_uid, ticket_id, ticket_uid, ticket_slug, rollout_session_id, turn_id,
  requested_model, observed_model, observed_models, task_category, status,
  started_at, ended_at, input_tokens, cached_input_tokens, cache_write_input_tokens,
  output_tokens, reasoning_output_tokens, total_tokens
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(session_id, turn_id) DO UPDATE SET
  rollout_session_id=excluded.rollout_session_id,
  observed_model=COALESCE(excluded.observed_model, observed_model),
  observed_models=COALESCE(excluded.observed_models, observed_models),
  status=excluded.status,
  started_at=excluded.started_at,
  ended_at=excluded.ended_at,
  input_tokens=COALESCE(excluded.input_tokens, input_tokens),
  cached_input_tokens=COALESCE(excluded.cached_input_tokens, cached_input_tokens),
  cache_write_input_tokens=COALESCE(excluded.cache_write_input_tokens, cache_write_input_tokens),
  output_tokens=COALESCE(excluded.output_tokens, output_tokens),
  reasoning_output_tokens=COALESCE(excluded.reasoning_output_tokens, reasoning_output_tokens),
  total_tokens=COALESCE(excluded.total_tokens, total_tokens),
  updated_at=unixepoch()`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	boardUIDs := map[int64]string{}
	ticketByID := map[int64]string{}
	type slugKey struct {
		boardID int64
		slug    string
	}
	ticketsBySlug := map[slugKey]string{}
	for _, t := range turns {
		if t.BoardUID == "" {
			uid, ok := boardUIDs[t.BoardID]
			if !ok {
				var err error
				uid, err = queryIdentity(ctx, tx, `SELECT COALESCE(uid,'') FROM boards WHERE id=?`, t.BoardID)
				if err != nil {
					return fmt.Errorf("resolve board %d identity: %w", t.BoardID, err)
				}
				boardUIDs[t.BoardID] = uid
			}
			t.BoardUID = uid
		}
		if t.TicketUID == "" {
			if t.TicketID != nil {
				uid, ok := ticketByID[*t.TicketID]
				if !ok {
					var err error
					uid, err = queryIdentity(ctx, tx, `SELECT COALESCE(uid,'') FROM tickets WHERE id=?`, *t.TicketID)
					if err != nil {
						return fmt.Errorf("resolve ticket %d identity: %w", *t.TicketID, err)
					}
					ticketByID[*t.TicketID] = uid
				}
				t.TicketUID = uid
			} else if t.TicketSlug != "" {
				key := slugKey{boardID: t.BoardID, slug: t.TicketSlug}
				uid, ok := ticketsBySlug[key]
				if !ok {
					var err error
					uid, err = queryIdentity(ctx, tx, `SELECT COALESCE(uid,'') FROM tickets WHERE board_id=? AND slug=?`, t.BoardID, t.TicketSlug)
					if err != nil {
						return fmt.Errorf("resolve ticket %q identity: %w", t.TicketSlug, err)
					}
					ticketsBySlug[key] = uid
				}
				t.TicketUID = uid
			}
		}
		models := encodeLabels(t.ObservedModels)
		if _, err := stmt.ExecContext(ctx,
			t.SessionID, t.BoardID, nullIfEmpty(t.BoardUID), t.TicketID, nullIfEmpty(t.TicketUID), nullIfEmpty(t.TicketSlug), nullIfEmpty(t.RolloutSessionID), t.TurnID,
			nullIfEmpty(t.RequestedModel), nullIfEmpty(t.ObservedModel), nullIfEmpty(models), nullIfEmpty(t.TaskCategory), t.Status,
			t.StartedAt, t.EndedAt, t.InputTokens, t.CachedInputTokens, t.CacheWriteTokens,
			t.OutputTokens, t.ReasoningTokens, t.TotalTokens,
		); err != nil {
			return fmt.Errorf("upsert worker turn session %d turn %q: %w", t.SessionID, t.TurnID, err)
		}
	}
	return tx.Commit()
}

// TurnRecordingSince returns from when each harness's worker turns have been
// recorded, as unix seconds.
func (s *Store) TurnRecordingSince(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT harness, since FROM turn_recording`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var harness string
		var since int64
		if err := rows.Scan(&harness, &since); err != nil {
			return nil, err
		}
		out[harness] = since
	}
	return out, rows.Err()
}

// CompleteWorkerTurn marks an existing worker_turns row completed with its end
// time and observed token counts without clearing its recorded model or start time.
func (s *Store) CompleteWorkerTurn(ctx context.Context, sessionID int64, turnID, status string, endedAt int64, input, cachedInput, cacheWrite, output, reasoning, total *int64) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE worker_turns
SET status=?, ended_at=?,
    input_tokens=COALESCE(?, input_tokens),
    cached_input_tokens=COALESCE(?, cached_input_tokens),
    cache_write_input_tokens=COALESCE(?, cache_write_input_tokens),
    output_tokens=COALESCE(?, output_tokens),
    reasoning_output_tokens=COALESCE(?, reasoning_output_tokens),
    total_tokens=COALESCE(?, total_tokens),
    updated_at=unixepoch()
WHERE session_id=? AND turn_id=?`,
		status, endedAt, input, cachedInput, cacheWrite, output, reasoning, total, sessionID, turnID)
	return err
}

const workerTurnsSelect = `SELECT id, session_id, board_id, COALESCE(board_uid,''), ticket_id, COALESCE(ticket_uid,''), COALESCE(ticket_slug,''), COALESCE(rollout_session_id,''),
		turn_id, COALESCE(requested_model,''), COALESCE(observed_model,''), COALESCE(observed_models,''), COALESCE(task_category,''),
		status, started_at, ended_at, input_tokens, cached_input_tokens, cache_write_input_tokens,
		output_tokens, reasoning_output_tokens, total_tokens, first_seen_at, updated_at
		FROM worker_turns`

const workerTurnsOrder = ` ORDER BY COALESCE(started_at, first_seen_at), id`

// WorkerTurnTicket identifies a landed ticket whose complete turn history is
// needed even when some turns fall outside the requested window.
type WorkerTurnTicket struct {
	BoardID    int64
	TicketSlug string
}

// ListWorkerTurns returns persisted turn evidence for the given boards
// (all boards when boardIDs is empty), oldest turn first. Empty boardIDs means
// no board filter; callers scoping to boards pass the selected IDs.
func (s *Store) ListWorkerTurns(ctx context.Context, boardIDs []int64) ([]WorkerTurn, error) {
	query := workerTurnsSelect
	var args []any
	if len(boardIDs) > 0 {
		query += ` WHERE board_id IN (` + placeholders(len(boardIDs)) + `)`
		for _, id := range boardIDs {
			args = append(args, id)
		}
	}
	query += workerTurnsOrder
	return s.queryWorkerTurns(ctx, query, args...)
}

// ListWorkerTurnsInWindow returns only turn evidence that overlaps
// [since, until] (by turn interval) or belongs to one of the landed tickets,
// whose retry-inclusive totals need its older turns too. Filtering happens in
// SQL so insights does not load unbounded history for every board. An empty
// boardIDs selects no boards and returns no turns: unlike ListWorkerTurns,
// empty must not mean "every board", or retained evidence from deleted boards
// would leak into an empty server report.
func (s *Store) ListWorkerTurnsInWindow(ctx context.Context, boardIDs []int64, since, until int64, landed []WorkerTurnTicket) ([]WorkerTurn, error) {
	if len(boardIDs) == 0 {
		return []WorkerTurn{}, nil
	}
	query, args := workerTurnsInWindowQuery(boardIDs, since, until, landed)
	turns, err := s.queryWorkerTurns(ctx, query, args...)
	if err != nil || len(turns) == 0 {
		return turns, err
	}
	return s.filterWorkerTurnsByIdentity(ctx, boardIDs, turns)
}

type ticketIdentity struct {
	id    int64
	uid   string
	slug  string
	board int64
}

type ticketSlugKey struct {
	boardID int64
	slug    string
}

// filterWorkerTurnsByIdentity drops retained turn evidence that belongs to a
// deleted board or ticket whose rowid (and possibly slug) has since been
// reused. Boards and tickets created without uids (synthetic fixtures or
// pre-identity rows) keep the old id/slug matching behavior.
func (s *Store) filterWorkerTurnsByIdentity(ctx context.Context, boardIDs []int64, turns []WorkerTurn) ([]WorkerTurn, error) {
	ph := placeholders(len(boardIDs))
	boardArgs := make([]any, len(boardIDs))
	for i, id := range boardIDs {
		boardArgs[i] = id
	}
	boardUIDs := map[int64]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(uid,'') FROM boards WHERE id IN (`+ph+`)`, boardArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var uid string
		if err := rows.Scan(&id, &uid); err != nil {
			rows.Close()
			return nil, err
		}
		boardUIDs[id] = uid
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	ticketsByID := map[int64]ticketIdentity{}
	ticketsBySlug := map[ticketSlugKey]ticketIdentity{}
	rows, err = s.db.QueryContext(ctx, `SELECT id, board_id, slug, COALESCE(uid,'') FROM tickets WHERE board_id IN (`+ph+`)`, boardArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t ticketIdentity
		if err := rows.Scan(&t.id, &t.board, &t.slug, &t.uid); err != nil {
			rows.Close()
			return nil, err
		}
		ticketsByID[t.id] = t
		ticketsBySlug[ticketSlugKey{boardID: t.board, slug: t.slug}] = t
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	out := make([]WorkerTurn, 0, len(turns))
	for _, t := range turns {
		curBoardUID, boardExists := boardUIDs[t.BoardID]
		if boardExists && curBoardUID != "" && t.BoardUID != curBoardUID {
			continue
		}
		if t.TicketID != nil {
			if cur, ok := ticketsByID[*t.TicketID]; ok {
				if cur.uid != "" && t.TicketUID != cur.uid {
					continue
				}
			} else if boardExists && curBoardUID != "" {
				// The ticket was deleted; retained evidence from it must not
				// resurface as unfinished work on a live board.
				continue
			}
		} else if t.TicketSlug != "" {
			if cur, ok := ticketsBySlug[ticketSlugKey{boardID: t.BoardID, slug: t.TicketSlug}]; ok {
				if cur.uid != "" && t.TicketUID != cur.uid {
					continue
				}
			}
		}
		out = append(out, t)
	}
	return out, nil
}

func workerTurnsInWindowQuery(boardIDs []int64, since, until int64, landed []WorkerTurnTicket) (string, []any) {
	if len(boardIDs) == 0 {
		return workerTurnsSelect + ` WHERE 0` + workerTurnsOrder, nil
	}
	ended := `(ended_at IS NULL OR ended_at >= ?)`
	ph := placeholders(len(boardIDs))
	// Keep started_at predicates direct (and the NULL-started usage-only
	// fallback separate) so SQLite uses idx_worker_turns_board_started
	// instead of scanning the board's ticket index.
	branches := []string{
		`(board_id IN (` + ph + `) AND started_at <= ? AND ` + ended + `)`,
		`(board_id IN (` + ph + `) AND started_at IS NULL AND first_seen_at <= ? AND ` + ended + `)`,
	}
	var args []any
	for range 2 {
		for _, id := range boardIDs {
			args = append(args, id)
		}
		args = append(args, until, since)
	}
	if len(landed) > 0 {
		allowed := make(map[int64]bool, len(boardIDs))
		for _, id := range boardIDs {
			allowed[id] = true
		}
		seen := make(map[WorkerTurnTicket]bool, len(landed))
		keys := make([]WorkerTurnTicket, 0, len(landed))
		for _, l := range landed {
			if !allowed[l.BoardID] {
				continue
			}
			if seen[l] {
				continue
			}
			seen[l] = true
			keys = append(keys, l)
		}
		if len(keys) > 0 {
			// Bind the landed-ticket keys as one JSON parameter so a long
			// window with thousands of landed tickets cannot exceed SQLite's
			// variable limit or bloat the SQL text.
			pairs := make([][2]any, len(keys))
			for i, k := range keys {
				pairs[i] = [2]any{k.BoardID, k.TicketSlug}
			}
			encoded, _ := json.Marshal(pairs)
			branches = append(branches, `(board_id, ticket_slug) IN (SELECT json_extract(value,'$[0]'), json_extract(value,'$[1]') FROM json_each(?))`)
			args = append(args, string(encoded))
		}
	}
	return workerTurnsSelect + ` WHERE ` + strings.Join(branches, " OR ") + workerTurnsOrder, args
}

func (s *Store) queryWorkerTurns(ctx context.Context, query string, args ...any) ([]WorkerTurn, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkerTurn{}
	for rows.Next() {
		var t WorkerTurn
		var boardUID, ticketUID, slug, rolloutSessionID, requestedModel, observedModel, observedModels, taskCategory string
		if err := rows.Scan(
			&t.ID, &t.SessionID, &t.BoardID, &boardUID, &t.TicketID, &ticketUID, &slug, &rolloutSessionID,
			&t.TurnID, &requestedModel, &observedModel, &observedModels, &taskCategory,
			&t.Status, &t.StartedAt, &t.EndedAt, &t.InputTokens, &t.CachedInputTokens, &t.CacheWriteTokens,
			&t.OutputTokens, &t.ReasoningTokens, &t.TotalTokens, &t.FirstSeenAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		t.BoardUID = boardUID
		t.TicketUID = ticketUID
		t.TicketSlug = slug
		t.RolloutSessionID = rolloutSessionID
		t.RequestedModel = requestedModel
		t.ObservedModel = observedModel
		t.TaskCategory = taskCategory
		if observedModels != "" && observedModels != "[]" {
			parsed, err := parseLabels(observedModels)
			if err != nil {
				return nil, fmt.Errorf("worker turn %d observed_models: %w", t.ID, err)
			}
			t.ObservedModels = parsed
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetBoardUID returns a board's stable non-reusable identity. Calls are kept
// off hot list paths (which do not need identities) so those reads allocate
// the same as before worker-turn persistence existed.
func (s *Store) GetBoardUID(ctx context.Context, id int64) (string, error) {
	var uid string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(uid,'') FROM boards WHERE id=?`, id).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return uid, err
}

// GetTicketUID returns a ticket's stable non-reusable identity.
func (s *Store) GetTicketUID(ctx context.Context, id int64) (string, error) {
	var uid string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(uid,'') FROM tickets WHERE id=?`, id).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return uid, err
}

// SessionModelEvidence projects only distinct observed model evidence for the
// session's current board/ticket identity. Session row IDs can be recycled.
func (s *Store) SessionModelEvidence(ctx context.Context, sessionID int64) ([]WorkerTurn, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT COALESCE(w.observed_model,''), COALESCE(w.observed_models,'')
FROM worker_turns w
JOIN sessions sess ON sess.id = w.session_id
JOIN tickets t ON t.id = sess.ticket_id AND t.uid = w.ticket_uid
JOIN boards b ON b.id = t.board_id AND b.uid = w.board_uid
WHERE w.session_id = ? AND (w.observed_model IS NOT NULL OR w.observed_models IS NOT NULL)`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkerTurn
	for rows.Next() {
		var row WorkerTurn
		var models string
		if err := rows.Scan(&row.ObservedModel, &models); err != nil {
			return nil, err
		}
		if row.ObservedModels, err = parseLabels(models); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// LatestSessionObservedModel returns the most recently observed model for a
// session from worker_turns, or "" when none has been recorded. It joins
// board and ticket UIDs so reused IDs never leak models across deleted boards.
func (s *Store) LatestSessionObservedModel(ctx context.Context, sessionID int64) (string, error) {
	var observed, models string
	err := s.db.QueryRowContext(ctx, `
SELECT COALESCE(w.observed_model,''), COALESCE(w.observed_models,'')
FROM worker_turns w
JOIN sessions sess ON sess.id = w.session_id
JOIN tickets t ON t.id = sess.ticket_id AND t.uid = w.ticket_uid
JOIN boards b ON b.id = t.board_id AND b.uid = w.board_uid
WHERE w.session_id = ? AND (w.observed_model IS NOT NULL OR w.observed_models IS NOT NULL)
ORDER BY COALESCE(w.started_at, w.updated_at, w.first_seen_at) DESC, w.id DESC
LIMIT 1`, sessionID).Scan(&observed, &models)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if m := strings.TrimSpace(observed); m != "" {
		return m, nil
	}
	parsed, err := parseLabels(models)
	if err != nil {
		return "", err
	}
	for _, entry := range slices.Backward(parsed) {
		if m := strings.TrimSpace(entry); m != "" {
			return m, nil
		}
	}
	return "", nil
}
