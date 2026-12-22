package db

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"
)

// Whose model calls a TokenUsage counts.
const (
	UsageWorker   = "worker"
	UsageReview   = "review"   // the automatic reviewer of a ticket's work
	UsageDirector = "director" // on a board, not on any ticket
	UsageStaff    = "staff"
)

// usageSinceName marks in work_backfills when token usage began to be recorded.
const usageSinceName = "token-usage-since"

// TokenUsage adds up the calls of one conversation to one model on one UTC day,
// in one attempt and at one price tier. The token counts don't overlap, except
// that Output includes Reasoning.
type TokenUsage struct {
	Role         string
	Harness      string
	Conversation string
	RunID        string // the attempt it belongs to, "" when none is known
	Model        string // as the harness writes it
	Tier         string // see package pricing
	Day          int64  // days since 1970

	Calls, Input, CacheRead, CacheWrite, CacheWriteLong, Output, Reasoning int64

	FirstAt, LastAt time.Time
	// Backfilled usage is from before the server recorded it.
	Backfilled bool
}

// addTokenUsage creates the token usage tables. Like the work records they have
// no foreign keys. A row on no ticket is a director's or a staff agent's.
// idx_tickets_uid is for finding a record's ticket (workRecordTickets), which
// Insights does for every record of a board.
func addTokenUsage(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS token_usage (
  id INTEGER PRIMARY KEY,
  board_id INTEGER NOT NULL,
  board_uid TEXT NOT NULL,
  ticket_id INTEGER,
  ticket_uid TEXT NOT NULL DEFAULT '',
  ticket_slug TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL,
  harness TEXT NOT NULL,
  conversation TEXT NOT NULL,
  run_id TEXT NOT NULL DEFAULT '',
  model TEXT NOT NULL,
  tier TEXT NOT NULL DEFAULT '',
  day INTEGER NOT NULL,
  calls INTEGER NOT NULL,
  input INTEGER NOT NULL,
  cache_read INTEGER NOT NULL,
  cache_write INTEGER NOT NULL,
  cache_write_long INTEGER NOT NULL,
  output INTEGER NOT NULL,
  reasoning INTEGER NOT NULL,
  first_at INTEGER NOT NULL,
  last_at INTEGER NOT NULL,
  backfilled INTEGER NOT NULL DEFAULT 0,
  UNIQUE(harness, conversation, role, run_id, model, tier, day)
);
CREATE INDEX IF NOT EXISTS idx_token_usage_ticket ON token_usage(ticket_uid);
CREATE INDEX IF NOT EXISTS idx_token_usage_board ON token_usage(board_id, role, day);
CREATE INDEX IF NOT EXISTS idx_tickets_uid ON tickets(uid);
CREATE TABLE IF NOT EXISTS agent_conversations (
  board_id INTEGER NOT NULL,
  board_uid TEXT NOT NULL,
  role TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  harness TEXT NOT NULL,
  conversation TEXT NOT NULL,
  first_seen_at INTEGER NOT NULL DEFAULT (unixepoch()),
  PRIMARY KEY (harness, conversation)
);
INSERT OR IGNORE INTO work_backfills (name, done_at) VALUES ('` + usageSinceName + `', unixepoch());`)
	if err != nil {
		return fmt.Errorf("create token usage: %w", err)
	}
	return nil
}

// UsageSince returns from when token usage is recorded as it happens.
func (s *Store) UsageSince(ctx context.Context) (time.Time, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MIN(done_at) FROM work_backfills WHERE name=?`, usageSinceName).Scan(&at)
	return timeOrZero(at), err
}

const usageCols = `role, harness, conversation, run_id, model, tier, day, calls, input, cache_read, cache_write,
  cache_write_long, output, reasoning, first_at, last_at, backfilled`

func scanUsage(rows *sql.Rows, before ...any) (TokenUsage, error) {
	var u TokenUsage
	var first, last int64
	err := rows.Scan(append(before, &u.Role, &u.Harness, &u.Conversation, &u.RunID, &u.Model, &u.Tier, &u.Day, &u.Calls,
		&u.Input, &u.CacheRead, &u.CacheWrite, &u.CacheWriteLong, &u.Output, &u.Reasoning, &first, &last, &u.Backfilled)...)
	u.FirstAt, u.LastAt = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
	return u, err
}

func collectUsage(rows *sql.Rows, err error) ([]TokenUsage, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TokenUsage
	for rows.Next() {
		u, err := scanUsage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func compareUsage(a, b TokenUsage) int {
	return cmp.Or(cmp.Compare(a.Role, b.Role), cmp.Compare(a.RunID, b.RunID), cmp.Compare(a.Model, b.Model),
		cmp.Compare(a.Tier, b.Tier), cmp.Compare(a.Day, b.Day))
}

// ReplaceTicketUsage stores what a ticket's conversations used, each as a whole
// in place of what was stored for it, and reports whether that changed
// anything. A conversation that is no longer there keeps its stored usage, and
// so does one with fewer calls than before, whose log was cut. A conversation
// already counted on another ticket stays there.
func (s *Store) ReplaceTicketUsage(ctx context.Context, ticketID int64, usage []TokenUsage) (bool, error) {
	var boardID int64
	var boardUID, uid, slug string
	err := s.db.QueryRowContext(ctx, `
SELECT t.board_id, COALESCE(b.uid,''), COALESCE(t.uid,''), t.slug
FROM tickets t JOIN boards b ON b.id=t.board_id WHERE t.id=?`, ticketID).Scan(&boardID, &boardUID, &uid, &slug)
	if err != nil {
		return false, fmt.Errorf("ticket %d: %w", ticketID, err)
	}
	return s.replaceUsage(ctx, usage, boardID, boardUID, ticketID, uid, slug)
}

// ReplaceAgentUsage is ReplaceTicketUsage for a board's director and staff.
func (s *Store) ReplaceAgentUsage(ctx context.Context, boardID int64, usage []TokenUsage) (bool, error) {
	boardUID, err := s.GetBoardUID(ctx, boardID)
	if err != nil {
		return false, err
	}
	return s.replaceUsage(ctx, usage, boardID, boardUID, nil, "", "")
}

func (s *Store) replaceUsage(ctx context.Context, usage []TokenUsage, boardID int64, boardUID string, ticketID any, ticketUID, slug string) (bool, error) {
	type conversation struct{ harness, id string }
	groups := map[conversation][]TokenUsage{}
	var order []conversation
	for _, u := range usage {
		key := conversation{u.Harness, u.Conversation}
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], u)
	}
	if len(order) == 0 {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	// See REGRESSIONS.md: "SQLite write transactions must reserve the lock before reading".
	if _, err := tx.ExecContext(ctx, `UPDATE token_usage SET id=id WHERE 0`); err != nil {
		return false, err
	}
	changed := false
	for _, key := range order {
		var elsewhere bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM token_usage
WHERE harness=? AND conversation=? AND (ticket_uid<>? OR board_id<>? OR board_uid<>?))`,
			key.harness, key.id, ticketUID, boardID, boardUID).Scan(&elsewhere); err != nil {
			return false, err
		}
		if elsewhere {
			continue
		}
		stored, err := collectUsage(tx.QueryContext(ctx,
			`SELECT `+usageCols+` FROM token_usage WHERE harness=? AND conversation=?`, key.harness, key.id))
		if err != nil {
			return false, err
		}
		read := groups[key]
		slices.SortFunc(read, compareUsage)
		slices.SortFunc(stored, compareUsage)
		if countCalls(stored) > countCalls(read) || slices.EqualFunc(stored, read, sameUsage) {
			continue
		}
		changed = true
		if _, err := tx.ExecContext(ctx, `DELETE FROM token_usage WHERE harness=? AND conversation=?`, key.harness, key.id); err != nil {
			return false, err
		}
		for _, u := range read {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO token_usage (board_id, board_uid, ticket_id, ticket_uid, ticket_slug, `+usageCols+`)
VALUES (?,?,?,?,?, ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				boardID, boardUID, ticketID, ticketUID, slug,
				u.Role, u.Harness, u.Conversation, u.RunID, u.Model, u.Tier, u.Day, u.Calls, u.Input, u.CacheRead,
				u.CacheWrite, u.CacheWriteLong, u.Output, u.Reasoning, u.FirstAt.Unix(), u.LastAt.Unix(), u.Backfilled); err != nil {
				return false, fmt.Errorf("store usage of %s conversation %s: %w", key.harness, key.id, err)
			}
		}
	}
	return changed, tx.Commit()
}

func countCalls(usage []TokenUsage) (n int64) {
	for _, u := range usage {
		n += u.Calls
	}
	return n
}

// sameUsage compares two rows at the precision they are stored in.
func sameUsage(a, b TokenUsage) bool {
	a.FirstAt, a.LastAt = time.Unix(a.FirstAt.Unix(), 0).UTC(), time.Unix(a.LastAt.Unix(), 0).UTC()
	b.FirstAt, b.LastAt = time.Unix(b.FirstAt.Unix(), 0).UTC(), time.Unix(b.LastAt.Unix(), 0).UTC()
	return a == b
}

// TicketUsage returns what the ticket with this uid used, oldest first.
func (s *Store) TicketUsage(ctx context.Context, ticketUID string) ([]TokenUsage, error) {
	if ticketUID == "" {
		return nil, nil
	}
	return collectUsage(s.db.QueryContext(ctx,
		`SELECT `+usageCols+` FROM token_usage WHERE ticket_uid=? ORDER BY first_at, id`, ticketUID))
}

// AgentUsage returns what the directors and staff of the given boards used on
// the UTC days from since to until, both included.
func (s *Store) AgentUsage(ctx context.Context, boardIDs []int64, since, until time.Time) ([]TokenUsage, error) {
	if len(boardIDs) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(boardIDs)+4)
	for _, id := range boardIDs {
		args = append(args, id)
	}
	args = append(args, UsageDirector, UsageStaff, UsageDay(since), UsageDay(until))
	return collectUsage(s.db.QueryContext(ctx, `SELECT `+usageCols+` FROM token_usage u
WHERE board_id IN (`+placeholders(len(boardIDs))+`) AND role IN (?,?) AND day BETWEEN ? AND ?
  AND board_uid=(SELECT COALESCE(b.uid,'') FROM boards b WHERE b.id=u.board_id)
ORDER BY first_at, id`, args...))
}

// UsageDay is the UTC day a call is counted on.
func UsageDay(at time.Time) int64 {
	const day = 24 * 60 * 60
	return at.Unix() / day
}

// AgentConversation is one conversation of a board's director or staff agent.
type AgentConversation struct {
	BoardID      int64
	Role         string // UsageDirector or UsageStaff
	Name         string // the staff agent's
	Harness      string
	Conversation string
}

// AddAgentConversation remembers a conversation, whose id the director's own
// state forgets once the next one starts.
func (s *Store) AddAgentConversation(ctx context.Context, c AgentConversation) error {
	_, err := s.db.ExecContext(ctx, `
INSERT OR IGNORE INTO agent_conversations (board_id, board_uid, role, name, harness, conversation)
SELECT id, COALESCE(uid,''), ?, ?, ?, ? FROM boards WHERE id=?`, c.Role, c.Name, c.Harness, c.Conversation, c.BoardID)
	return err
}

// AgentConversations returns the conversations of the directors and staff of
// the boards that still exist.
func (s *Store) AgentConversations(ctx context.Context) ([]AgentConversation, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT c.board_id, c.role, c.name, c.harness, c.conversation
FROM agent_conversations c JOIN boards b ON b.id=c.board_id AND COALESCE(b.uid,'')=c.board_uid
ORDER BY c.first_seen_at, c.conversation`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentConversation
	for rows.Next() {
		var c AgentConversation
		if err := rows.Scan(&c.BoardID, &c.Role, &c.Name, &c.Harness, &c.Conversation); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TicketTurns returns the worker turns on the ticket with this uid, oldest first.
func (s *Store) TicketTurns(ctx context.Context, ticketUID string) ([]WorkerTurn, error) {
	return s.queryWorkerTurns(ctx, workerTurnsSelect+` WHERE ticket_uid=?`+workerTurnsOrder, ticketUID)
}

// SetTurnUsage stores the models that answered in a turn and its tokens, read
// from the harness's own log after the fact.
func (s *Store) SetTurnUsage(ctx context.Context, t WorkerTurn) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE worker_turns SET observed_model=?, observed_models=?, input_tokens=?, cached_input_tokens=?,
  cache_write_input_tokens=?, output_tokens=?, reasoning_output_tokens=?, total_tokens=?, updated_at=unixepoch()
WHERE id=?`,
		nullIfEmpty(t.ObservedModel), nullIfEmpty(encodeLabels(t.ObservedModels)), t.InputTokens, t.CachedInputTokens,
		t.CacheWriteTokens, t.OutputTokens, t.ReasoningTokens, t.TotalTokens, t.ID)
	return err
}
