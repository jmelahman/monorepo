package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

var ErrNotFound = errors.New("not found")

// IsUniqueViolation reports whether err is SQLite rejecting a write because
// it would duplicate a UNIQUE column or column set. It checks the driver's
// result code, not the message, so it survives schema renames and driver
// upgrades. A PRIMARY KEY conflict has its own result code and is not
// reported here.
func IsUniqueViolation(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

// Boards

func (s *Store) CreateBoard(ctx context.Context, b *Board) error {
	if err := s.CreateBoardRaw(ctx, b); err != nil {
		return err
	}
	return s.createDefaultColumns(ctx, b.ID)
}

// CreateBoardRaw inserts a board row without seeding the default
// Backlog/Ready/Doing/Review/Done columns. Callers are responsible for
// installing whatever column layout they need afterwards. Used by
// errreport to bootstrap an Errors board with its own three-column flow.
func (s *Store) CreateBoardRaw(ctx context.Context, b *Board) error {
	var maxPos sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(position) FROM boards`).Scan(&maxPos); err != nil {
		return err
	}
	b.Position = int(maxPos.Int64) + 1
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO boards (name, slug, repo_path, mount_path, project_dir, kind, worktree_root, base_branch, branch_prefix, git_author_name, git_author_email, position, uid) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.Name, b.Slug, nullIfEmpty(b.RepoPath), nullIfEmpty(b.MountPath), nullIfEmpty(b.ProjectDir), nullIfEmpty(b.Kind), nullIfEmpty(b.WorktreeRoot), b.BaseBranch, nullIfEmpty(b.BranchPrefix), nullIfEmpty(b.GitAuthorName), nullIfEmpty(b.GitAuthorEmail), b.Position, newIdentity(),
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	b.ID = id
	return nil
}

// CreateColumn inserts a single column at the given position. Used by
// errreport to install its custom New/Investigating/Resolved layout.
func (s *Store) CreateColumn(ctx context.Context, c *Column) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO columns (board_id, name, position) VALUES (?, ?, ?)`,
		c.BoardID, c.Name, c.Position,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	c.ID = id
	return nil
}

// ReorderColumns puts the board's columns in the order of names, whose entries
// must match the board's columns. It swaps in temporary positions first so the
// unique (board_id, position) constraint holds throughout.
func (s *Store) ReorderColumns(ctx context.Context, boardID int64, names []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE columns SET position=-id WHERE board_id=?`, boardID); err != nil {
		return err
	}
	for i, name := range names {
		res, err := tx.ExecContext(ctx,
			`UPDATE columns SET position=? WHERE board_id=? AND name=?`,
			i, boardID, name,
		)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n == 0 {
			return fmt.Errorf("column %q: %w", name, ErrNotFound)
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM columns WHERE board_id=?`, boardID).Scan(&count); err != nil {
		return err
	}
	if count != len(names) {
		return fmt.Errorf("reorder columns: %d names for %d columns", len(names), count)
	}
	return tx.Commit()
}

// DeleteColumn removes a column after moving every ticket in it, archived
// ones too, to the column moveTo on the same board: the active ones go to
// the bottom of moveTo in their order. Deleting a column would otherwise
// cascade to its tickets. Both moves and the delete are one transaction.
func (s *Store) DeleteColumn(ctx context.Context, id, moveTo int64) error {
	if id == moveTo {
		return errors.New("delete column: tickets can't move to the column being deleted")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var from, to int64
	if err := tx.QueryRowContext(ctx, `SELECT board_id FROM columns WHERE id=?`, id).Scan(&from); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT board_id FROM columns WHERE id=?`, moveTo).Scan(&to); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if from != to {
		return errors.New("delete column: tickets can only move to a column on the same board")
	}
	var maxPos sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT MAX(position) FROM tickets WHERE column_id=? AND archived_at IS NULL`, moveTo,
	).Scan(&maxPos); err != nil {
		return err
	}
	// Positions in a column are 1..n, so shifting the moved ones past
	// moveTo's last keeps every position distinct and the moved order.
	if _, err := tx.ExecContext(ctx,
		`UPDATE tickets SET column_id=?, position=position+? WHERE column_id=? AND archived_at IS NULL`,
		moveTo, maxPos.Int64, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tickets SET column_id=? WHERE column_id=?`, moveTo, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM columns WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) createDefaultColumns(ctx context.Context, boardID int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO columns (board_id, name, position) VALUES (?,?,?),(?,?,?),(?,?,?),(?,?,?),(?,?,?)`,
		boardID, "Backlog", 0,
		boardID, "Ready", 1,
		boardID, "Doing", 2,
		boardID, "Review", 3,
		boardID, "Done", 4,
	)
	return err
}

func (s *Store) ListBoards(ctx context.Context) ([]Board, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, slug, repo_path, mount_path, project_dir, kind, worktree_root, base_branch, branch_prefix, git_author_name, git_author_email, created_at, position FROM boards ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	boards := []Board{}
	for rows.Next() {
		b, err := scanBoard(rows)
		if err != nil {
			return nil, err
		}
		boards = append(boards, *b)
	}
	return boards, rows.Err()
}

func (s *Store) UpdateBoard(ctx context.Context, b *Board) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE boards SET name=?, repo_path=?, mount_path=?, project_dir=?, worktree_root=?, base_branch=?, branch_prefix=?, git_author_name=?, git_author_email=? WHERE id=?`,
		b.Name, nullIfEmpty(b.RepoPath), nullIfEmpty(b.MountPath), nullIfEmpty(b.ProjectDir), nullIfEmpty(b.WorktreeRoot), b.BaseBranch, nullIfEmpty(b.BranchPrefix), nullIfEmpty(b.GitAuthorName), nullIfEmpty(b.GitAuthorEmail), b.ID,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// SetBoardKind stamps a board's kind. Kept apart from UpdateBoard so a user
// edit can never change it; only the board's owner (errreport)
// calls this.
func (s *Store) SetBoardKind(ctx context.Context, id int64, kind string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE boards SET kind=? WHERE id=?`, nullIfEmpty(kind), id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// MoveBoard reorders boards so the given board lands at index `position`
// in the position-sorted list. All boards are renumbered to a contiguous
// 0..N-1 range in one transaction. Board counts stay small, so a full
// renumber is simpler than the per-row shifts used for tickets.
func (s *Store) MoveBoard(ctx context.Context, id int64, position int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `SELECT id FROM boards ORDER BY position, id`)
	if err != nil {
		return err
	}
	ids := []int64{}
	for rows.Next() {
		var bid int64
		if err := rows.Scan(&bid); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, bid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	idx := -1
	for i, bid := range ids {
		if bid == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrNotFound
	}
	ids = append(ids[:idx], ids[idx+1:]...)

	if position < 0 {
		position = 0
	}
	if position > len(ids) {
		position = len(ids)
	}
	newIDs := make([]int64, 0, len(ids)+1)
	newIDs = append(newIDs, ids[:position]...)
	newIDs = append(newIDs, id)
	newIDs = append(newIDs, ids[position:]...)

	for i, bid := range newIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE boards SET position=? WHERE id=?`, i, bid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteBoard(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM boards WHERE id=?`, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (s *Store) GetBoard(ctx context.Context, id int64) (*Board, error) {
	b, err := scanBoard(s.db.QueryRowContext(ctx,
		`SELECT id, name, slug, repo_path, mount_path, project_dir, kind, worktree_root, base_branch, branch_prefix, git_author_name, git_author_email, created_at, position FROM boards WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func (s *Store) GetBoardBySlug(ctx context.Context, slug string) (*Board, error) {
	b, err := scanBoard(s.db.QueryRowContext(ctx,
		`SELECT id, name, slug, repo_path, mount_path, project_dir, kind, worktree_root, base_branch, branch_prefix, git_author_name, git_author_email, created_at, position FROM boards WHERE slug=?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

// Columns

func (s *Store) ListColumns(ctx context.Context, boardID int64) ([]Column, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, board_id, name, position FROM columns WHERE board_id=? ORDER BY position`, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := []Column{}
	for rows.Next() {
		var c Column
		if err := rows.Scan(&c.ID, &c.BoardID, &c.Name, &c.Position); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

func (s *Store) GetColumn(ctx context.Context, id int64) (*Column, error) {
	var c Column
	err := s.db.QueryRowContext(ctx,
		`SELECT id, board_id, name, position FROM columns WHERE id=?`, id,
	).Scan(&c.ID, &c.BoardID, &c.Name, &c.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *Store) FindColumnByName(ctx context.Context, boardID int64, name string) (*Column, error) {
	var c Column
	err := s.db.QueryRowContext(ctx,
		`SELECT id, board_id, name, position FROM columns WHERE board_id=? AND name=? LIMIT 1`,
		boardID, name,
	).Scan(&c.ID, &c.BoardID, &c.Name, &c.Position)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Tickets

func (s *Store) CreateTicket(ctx context.Context, t *Ticket) error {
	maxPos, err := s.MaxTicketPosition(ctx, t.ColumnID)
	if err != nil {
		return err
	}
	t.Position = maxPos + 1

	uid := newIdentity()
	baseSlug := t.Slug
	for attempt := 1; attempt <= 100; attempt++ {
		if attempt > 1 {
			t.Slug = fmt.Sprintf("%s-%d", baseSlug, attempt)
		}
		labels := encodeLabels(t.Labels)
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO tickets (board_id, column_id, title, slug, body, position, fingerprint, labels, reporter, uid) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.BoardID, t.ColumnID, t.Title, t.Slug, t.Body, t.Position, nullIfEmpty(t.Fingerprint), nullIfEmpty(labels), nullIfEmpty(t.Reporter), uid,
		)
		if err != nil {
			// tickets' only UNIQUE constraint is (board_id, slug): the slug is taken.
			if IsUniqueViolation(err) {
				continue
			}
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		t.ID = id
		return nil
	}
	return fmt.Errorf("could not allocate unique slug for %q after 100 attempts", baseSlug)
}

func (s *Store) ListTickets(ctx context.Context, boardID int64) ([]Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+` FROM tickets WHERE board_id=? AND archived_at IS NULL ORDER BY column_id, position`,
		boardID)
}

func (s *Store) GetTicket(ctx context.Context, id int64) (*Ticket, error) {
	t := &Ticket{}
	err := scanTicket(s.db.QueryRowContext(ctx,
		`SELECT `+ticketCols+` FROM tickets WHERE id=?`, id), t)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// FindOpenTicketByFingerprint returns the open (non-archived) ticket on
// boardID whose fingerprint matches, or ErrNotFound if none exists. Used by
// errreport for dedup: a recurring error updates the existing ticket rather
// than filing a new one.
func (s *Store) FindOpenTicketByFingerprint(ctx context.Context, boardID int64, fingerprint string) (*Ticket, error) {
	if fingerprint == "" {
		return nil, ErrNotFound
	}
	var id int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM tickets WHERE board_id=? AND fingerprint=? AND archived_at IS NULL LIMIT 1`,
		boardID, fingerprint,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t, err := s.GetTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	t.Fingerprint = fingerprint
	return t, nil
}

func (s *Store) UpdateTicket(ctx context.Context, t *Ticket) error {
	labels := encodeLabels(t.Labels)
	res, err := s.db.ExecContext(ctx,
		`UPDATE tickets SET title=?, body=?, labels=?, reporter=COALESCE(NULLIF(?,''), reporter) WHERE id=?`,
		t.Title, t.Body, nullIfEmpty(labels), t.Reporter, t.ID,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (s *Store) MoveTicket(ctx context.Context, ticketID, columnID int64, position int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var oldCol int64
	var oldPos int
	if err := tx.QueryRowContext(ctx,
		`SELECT column_id, position FROM tickets WHERE id=?`, ticketID,
	).Scan(&oldCol, &oldPos); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}

	if oldCol == columnID {
		if oldPos == position {
			return tx.Commit()
		}
		if oldPos < position {
			if _, err := tx.ExecContext(ctx,
				`UPDATE tickets SET position = position - 1
				 WHERE column_id=? AND id != ? AND position > ? AND position <= ?`,
				columnID, ticketID, oldPos, position); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`UPDATE tickets SET position = position + 1
				 WHERE column_id=? AND id != ? AND position >= ? AND position < ?`,
				columnID, ticketID, position, oldPos); err != nil {
				return err
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`UPDATE tickets SET position = position - 1 WHERE column_id=? AND position > ?`,
			oldCol, oldPos); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tickets SET position = position + 1 WHERE column_id=? AND position >= ?`,
			columnID, position); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE tickets SET column_id=?, position=? WHERE id=?`,
		columnID, position, ticketID); err != nil {
		return err
	}
	return tx.Commit()
}

// MaxTicketPosition returns the largest position among non-archived tickets in
// columnID, or 0 if the column is empty.
func (s *Store) MaxTicketPosition(ctx context.Context, columnID int64) (int, error) {
	var maxPos sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT MAX(position) FROM tickets WHERE column_id=? AND archived_at IS NULL`, columnID,
	).Scan(&maxPos)
	if err != nil {
		return 0, err
	}
	return int(maxPos.Int64), nil
}

func (s *Store) ArchiveTicket(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tickets SET archived_at=unixepoch() WHERE id=?`, id)
	return err
}

// ListTicketsInColumn returns non-archived tickets in a column ordered by position.
func (s *Store) ListTicketsInColumn(ctx context.Context, columnID int64) ([]Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+` FROM tickets WHERE column_id=? AND archived_at IS NULL ORDER BY position`,
		columnID)
}

// ArchiveTicketsInColumn archives every non-archived ticket in the column in
// one statement. Returns the number of tickets affected.
func (s *Store) ArchiveTicketsInColumn(ctx context.Context, columnID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE tickets SET archived_at=unixepoch() WHERE column_id=? AND archived_at IS NULL`, columnID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) UnarchiveTicket(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var columnID int64
	if err := tx.QueryRowContext(ctx, `SELECT column_id FROM tickets WHERE id=?`, id).Scan(&columnID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var maxPos sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT MAX(position) FROM tickets WHERE column_id=? AND archived_at IS NULL`, columnID,
	).Scan(&maxPos); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE tickets SET archived_at=NULL, position=? WHERE id=?`, int(maxPos.Int64)+1, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListArchivedTickets(ctx context.Context, boardID int64) ([]Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+` FROM tickets WHERE board_id=? AND archived_at IS NOT NULL ORDER BY archived_at DESC`,
		boardID)
}

func (s *Store) DeleteTicket(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tickets WHERE id=?`, id)
	return err
}

// DeleteAllArchivedTickets deletes every archived ticket on the board in one
// statement. Returns the number of tickets affected.
func (s *Store) DeleteAllArchivedTickets(ctx context.Context, boardID int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM tickets WHERE board_id=? AND archived_at IS NOT NULL`, boardID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Sessions

// UpsertSession writes every column, so only a path that owns the whole row
// may use it. See REGRESSIONS.md: "sessions row has multiple writers".
func (s *Store) UpsertSession(ctx context.Context, sess *Session) error {
	if sess.ID == 0 {
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO sessions (ticket_id, worktree_path, branch_name, container_id, container_name, status, started_at, stopped_at, pr_state, pr_number, pr_url, pr_title, claude_session_id)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sess.TicketID, sess.WorktreePath, sess.BranchName, sess.ContainerID, sess.ContainerName, sess.Status, sess.StartedAt, sess.StoppedAt, nullIfEmpty(sess.PRState), sess.PRNumber, nullIfEmpty(sess.PRURL), nullIfEmpty(sess.PRTitle), nullIfEmpty(sess.ClaudeSessionID),
		)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		sess.ID = id
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET worktree_path=?, branch_name=?, container_id=?, container_name=?, status=?, started_at=?, stopped_at=?, pr_state=?, pr_number=?, pr_url=?, pr_title=?, claude_session_id=? WHERE id=?`,
		sess.WorktreePath, sess.BranchName, sess.ContainerID, sess.ContainerName, sess.Status, sess.StartedAt, sess.StoppedAt, nullIfEmpty(sess.PRState), sess.PRNumber, nullIfEmpty(sess.PRURL), nullIfEmpty(sess.PRTitle), nullIfEmpty(sess.ClaudeSessionID), sess.ID,
	)
	return err
}

// ErrSessionInactive is returned by UpdateSessionStatus when the row exists
// but is already stopped or errored, so a late hook can't resurrect it.
var ErrSessionInactive = errors.New("session is stopped or errored")

// UpdateSessionStatus reports hook-driven activity (working, idle,
// awaiting_perm) for a session. It refuses to change a stopped or errored
// row: a late hook or activity report landing after Stop must not make a
// session with no sandbox look active again.
// See REGRESSIONS.md: "Late hook status must not resurrect a stopped session".
func (s *Store) UpdateSessionStatus(ctx context.Context, id int64, status string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET status=? WHERE id=? AND status NOT IN (?, ?)`,
		status, id, SessionStatusStopped, SessionStatusError,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var one int
	err = s.db.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id=?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return ErrSessionInactive
}

// MarkSessionError records a manager-owned start failure, including from a
// stopped row (sessions are created stopped before Start brings them up).
func (s *Store) MarkSessionError(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET status=? WHERE id=?`, SessionStatusError, id)
	return err
}

// UpdateSessionLifecycle writes only the session-manager-owned columns
// (status, container_id, started_at, stopped_at). Manager.Start/Stop use this
// instead of UpsertSession so concurrent writes to other columns — most
// importantly the github poller's pr_* fields — aren't clobbered by a stale
// in-memory snapshot loaded at the start of the lifecycle action.
//
// workspaceFolder records the container path the agent's working directory
// was created at. A nil value leaves the stored one alone, so Stop doesn't
// erase what Start wrote.
//
// See REGRESSIONS.md: "sessions row has multiple writers".
func (s *Store) UpdateSessionLifecycle(ctx context.Context, id int64, status string, containerID *string, startedAt, stoppedAt *int64, workspaceFolder *string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET status=?, container_id=?, started_at=?, stopped_at=?, workspace_folder=COALESCE(?, workspace_folder) WHERE id=?`,
		status, containerID, startedAt, stoppedAt, workspaceFolder, id,
	)
	return err
}

// UpdateClaudeSessionID records the Claude Code session UUID for the given
// Kanban session. Called by the SessionStart hook running inside the session
// container so subsequent `claude` launches can `--resume <uuid>`. Passing an
// empty uuid clears the stored value (treated as SQL NULL).
func (s *Store) UpdateClaudeSessionID(ctx context.Context, id int64, uuid string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET claude_session_id=? WHERE id=?`,
		nullIfEmpty(uuid), id,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// UpdateSessionHarness records the agent harness chosen for this session
// (`kanban ticket create/attach`). An empty id clears it (SQL NULL) so the
// session falls back to the user/project default. Column-scoped, and left
// out of UpsertSession, so no other writer's snapshot can clobber it.
func (s *Store) UpdateSessionHarness(ctx context.Context, id int64, harnessID string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET harness=? WHERE id=?`,
		nullIfEmpty(harnessID), id,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// UpdateSessionModel records the requested per-session model override. An
// empty model clears it (SQL NULL) so the session falls back to the
// configured worker model. Column-scoped, and left out of UpsertSession, so
// no other writer's snapshot can clobber it.
func (s *Store) UpdateSessionModel(ctx context.Context, id int64, model string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET model=? WHERE id=?`,
		nullIfEmpty(model), id,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// UpdateSessionTaskCategory snapshots the ticket's category label at dispatch.
// Column-scoped so it never clobbers lifecycle or requested-model writes.
func (s *Store) UpdateSessionTaskCategory(ctx context.Context, id int64, category string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET task_category=? WHERE id=?`,
		nullIfEmpty(category), id,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

// ResetSessionActivity drops a hook-reported working/awaiting_perm status
// back to idle, for when the agent that reported it has been stopped and so
// will never report the matching idle. Lifecycle statuses (stopped, starting,
// error) are left to the session manager. Reports whether the row changed.
func (s *Store) ResetSessionActivity(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET status=? WHERE id=? AND status IN (?, ?)`,
		SessionStatusIdle, id, SessionStatusWorking, SessionStatusAwaitingPerm,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// UpdateSessionWorktreeCleaned records that a session's worktree and branch
// were removed after landing. Column-scoped so it doesn't clobber lifecycle or
// PR fields written by other paths.
func (s *Store) UpdateSessionWorktreeCleaned(ctx context.Context, id int64, at int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET worktree_cleaned_at=? WHERE id=?`, at, id)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (s *Store) UpdateSessionPR(ctx context.Context, id int64, prState string, prNumber *int64, prURL, prTitle string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET pr_state=?, pr_number=?, pr_url=?, pr_title=? WHERE id=?`,
		nullIfEmpty(prState), prNumber, nullIfEmpty(prURL), nullIfEmpty(prTitle), id,
	)
	return err
}

// RepointSessionBranch re-points a session at a different git branch, used when
// a session pivots onto a new branch and the user wants the ticket to track it.
// It clears the cached pr_* fields in the same UPDATE so the now-irrelevant
// old-branch PR disappears from the UI immediately; the GitHub poller matches
// sessions to PRs by branch name and repopulates pr_* for the new branch on its
// next tick. Column-scoped (branch_name + pr_*) so it doesn't clobber the
// session-manager-owned lifecycle columns — see the "sessions row has multiple
// writers" note in REGRESSIONS.md. Returns ErrNotFound when no row matches.
func (s *Store) RepointSessionBranch(ctx context.Context, id int64, branch string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET branch_name=?, pr_state=NULL, pr_number=NULL, pr_url=NULL, pr_title=NULL WHERE id=?`,
		branch, id,
	)
	if err != nil {
		return err
	}
	return affectedOrNotFound(res)
}

func (s *Store) GetSession(ctx context.Context, id int64) (*Session, error) {
	sess, err := scanSessionWithCategory(s.db.QueryRowContext(ctx,
		`SELECT id, ticket_id, worktree_path, branch_name, container_id, container_name, status, started_at, stopped_at, pr_state, pr_number, pr_url, pr_title, claude_session_id, harness, model, COALESCE(task_category,''), workspace_folder, worktree_cleaned_at FROM sessions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sess, err
}

func (s *Store) GetSessionByTicket(ctx context.Context, ticketID int64) (*Session, error) {
	sess, err := scanSessionWithCategory(s.db.QueryRowContext(ctx,
		`SELECT id, ticket_id, worktree_path, branch_name, container_id, container_name, status, started_at, stopped_at, pr_state, pr_number, pr_url, pr_title, claude_session_id, harness, model, COALESCE(task_category,''), workspace_folder, worktree_cleaned_at FROM sessions WHERE ticket_id=?`, ticketID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sess, err
}

const sessionsByBoardSQL = `SELECT s.id, s.ticket_id, s.worktree_path, s.branch_name, s.container_id, s.container_name, s.status, s.started_at, s.stopped_at, s.pr_state, s.pr_number, s.pr_url, s.pr_title, s.claude_session_id, s.harness, s.model, s.workspace_folder, s.worktree_cleaned_at
         FROM sessions s JOIN tickets t ON t.id=s.ticket_id WHERE t.board_id=?`

func (s *Store) ListSessionsByBoard(ctx context.Context, boardID int64) ([]Session, error) {
	return s.listSessionsByBoard(ctx, sessionsByBoardSQL, boardID)
}

// ListSessionsByBoardSince skips historical terminal runs. A run can overlap
// the window even if it started before it, and current capacity still needs
// active/reviewing sessions and open rows with no recorded stop.
func (s *Store) ListSessionsByBoardSince(ctx context.Context, boardID, since int64) ([]Session, error) {
	return s.listSessionsByBoard(ctx, sessionsByBoardSQL+`
           AND (s.started_at >= ? OR s.stopped_at >= ? OR COALESCE(s.stopped_at, 0) <= 0
                OR s.status NOT IN ('stopped', 'error'))`, boardID, since, since)
}

func (s *Store) listSessionsByBoard(ctx context.Context, query string, args ...any) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, *sess)
	}
	return sessions, rows.Err()
}

func (s *Store) DeleteSession(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id=?`, id)
	return err
}

// CountSessionsByStatus returns an instance-wide count of sessions grouped by
// their status string (e.g. "idle", "working"). Statuses with no sessions are
// omitted from the map. Used by the running-session summary endpoint.
func (s *Store) CountSessionsByStatus(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT status, COUNT(*) FROM sessions GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		counts[status] = n
	}
	return counts, rows.Err()
}

// Port allocations

func (s *Store) CreatePort(ctx context.Context, p *PortAllocation) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO port_allocations (session_id, label, container_port, host_port, proxy_active) VALUES (?, ?, ?, ?, ?)`,
		p.SessionID, p.Label, p.ContainerPort, p.HostPort, boolToInt(p.ProxyActive),
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	p.ID = id
	return nil
}

func (s *Store) ListPorts(ctx context.Context, sessionID int64) ([]PortAllocation, error) {
	return s.queryPorts(ctx,
		`SELECT id, session_id, label, container_port, host_port, proxy_active FROM port_allocations WHERE session_id=?`,
		sessionID)
}

func (s *Store) ListAllActivePorts(ctx context.Context) ([]PortAllocation, error) {
	return s.queryPorts(ctx,
		`SELECT id, session_id, label, container_port, host_port, proxy_active FROM port_allocations WHERE proxy_active=1`)
}

func (s *Store) queryTickets(ctx context.Context, query string, args ...any) ([]Ticket, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tickets := make([]Ticket, 0, 64)
	for rows.Next() {
		tickets = append(tickets, Ticket{})
		if err := scanTicket(rows, &tickets[len(tickets)-1]); err != nil {
			return nil, err
		}
	}
	return tickets, rows.Err()
}

func (s *Store) queryPorts(ctx context.Context, query string, args ...any) ([]PortAllocation, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ports := []PortAllocation{}
	for rows.Next() {
		p, err := scanPort(rows)
		if err != nil {
			return nil, err
		}
		ports = append(ports, *p)
	}
	return ports, rows.Err()
}

func (s *Store) GetPort(ctx context.Context, id int64) (*PortAllocation, error) {
	p, err := scanPort(s.db.QueryRowContext(ctx,
		`SELECT id, session_id, label, container_port, host_port, proxy_active FROM port_allocations WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

func (s *Store) SetPortActive(ctx context.Context, id int64, active bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE port_allocations SET proxy_active=? WHERE id=?`, boolToInt(active), id)
	return err
}

func (s *Store) DeletePort(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM port_allocations WHERE id=?`, id)
	return err
}

// Task runs

func (s *Store) CreateTaskRun(ctx context.Context, tr *TaskRun) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO task_runs (session_id, task_label, command, exec_id, status) VALUES (?, ?, ?, ?, ?)`,
		tr.SessionID, tr.TaskLabel, tr.Command, tr.ExecID, tr.Status,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	tr.ID = id
	return nil
}

// SetTaskRunExecID records the process a run is ("pid:N"). The process only
// exists after the row does, so Start stores it in a second step.
func (s *Store) SetTaskRunExecID(ctx context.Context, id int64, execID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE task_runs SET exec_id=? WHERE id=?`, execID, id)
	return err
}

// FinishTaskRun moves a run out of running, reporting whether it was still
// running. A run that already finished is left alone, so the first writer's
// status and exit code stand: the exec goroutine, Stop, and reconciliation
// can all race to close the same run.
func (s *Store) FinishTaskRun(ctx context.Context, id int64, status string, exitCode *int) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE task_runs SET status=?, exit_code=?, stopped_at=unixepoch() WHERE id=? AND status=?`,
		status, exitCode, id, TaskRunStatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// StopRunningTaskRuns marks every still-running run of a session stopped.
// Called once the session's container is gone, since nothing can still be
// running in it.
func (s *Store) StopRunningTaskRuns(ctx context.Context, sessionID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE task_runs SET status=?, stopped_at=unixepoch() WHERE session_id=? AND status=?`,
		TaskRunStatusStopped, sessionID, TaskRunStatusRunning)
	return err
}

func (s *Store) GetTaskRun(ctx context.Context, id int64) (*TaskRun, error) {
	tr, err := scanTaskRun(s.db.QueryRowContext(ctx,
		`SELECT id, session_id, task_label, command, exec_id, status, exit_code, started_at, stopped_at FROM task_runs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return tr, err
}

func (s *Store) ListTaskRuns(ctx context.Context, sessionID int64) ([]TaskRun, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, task_label, command, exec_id, status, exit_code, started_at, stopped_at FROM task_runs WHERE session_id=? ORDER BY id DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []TaskRun{}
	for rows.Next() {
		tr, err := scanTaskRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, *tr)
	}
	return runs, rows.Err()
}

// Hook configs

func (s *Store) ListHooks(ctx context.Context, boardID *int64, event string) ([]HookConfig, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, board_id, event, command, enabled FROM hook_configs
         WHERE enabled=1 AND event=? AND (board_id IS NULL OR board_id=?)`,
		event, boardID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hooks := []HookConfig{}
	for rows.Next() {
		var h HookConfig
		var enabled int
		if err := rows.Scan(&h.ID, &h.BoardID, &h.Event, &h.Command, &enabled); err != nil {
			return nil, err
		}
		h.Enabled = enabled != 0
		hooks = append(hooks, h)
	}
	return hooks, rows.Err()
}

// UpsertPushSubscription stores a subscription, replacing the keys and event
// set of an existing row for the same endpoint.
func (s *Store) UpsertPushSubscription(ctx context.Context, sub PushSubscription) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO push_subscriptions (endpoint, p256dh, auth, events, user_agent, created_at)
         VALUES (?, ?, ?, ?, ?, ?)
         ON CONFLICT(endpoint) DO UPDATE SET
           p256dh=excluded.p256dh, auth=excluded.auth,
           events=excluded.events, user_agent=excluded.user_agent`,
		sub.Endpoint, sub.P256dh, sub.Auth, strings.Join(sub.Events, ","), sub.UserAgent, time.Now().Unix(),
	)
	return err
}

func (s *Store) GetPushSubscription(ctx context.Context, endpoint string) (*PushSubscription, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT endpoint, p256dh, auth, events, user_agent, created_at
         FROM push_subscriptions WHERE endpoint=?`, endpoint)
	sub, err := scanPushSubscription(row)
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

func (s *Store) ListPushSubscriptions(ctx context.Context) ([]PushSubscription, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT endpoint, p256dh, auth, events, user_agent, created_at
         FROM push_subscriptions ORDER BY created_at, endpoint`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	subs := []PushSubscription{}
	for rows.Next() {
		sub, err := scanPushSubscription(rows)
		if err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	return subs, rows.Err()
}

// DeletePushSubscription removes a subscription. Deleting an endpoint that
// isn't stored is not an error: unsubscribing is idempotent.
func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subscriptions WHERE endpoint=?`, endpoint)
	return err
}

func scanPushSubscription(sc scanner) (PushSubscription, error) {
	var sub PushSubscription
	var events string
	if err := sc.Scan(&sub.Endpoint, &sub.P256dh, &sub.Auth, &events, &sub.UserAgent, &sub.CreatedAt); err != nil {
		return sub, err
	}
	sub.Events = []string{}
	if events != "" {
		sub.Events = strings.Split(events, ",")
	}
	return sub, nil
}

// VAPIDKeys returns the server's stored VAPID keypair, or sql.ErrNoRows when
// none has been generated yet.
func (s *Store) VAPIDKeys(ctx context.Context) (privateKey, publicKey string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT private_key, public_key FROM push_vapid WHERE id=1`).
		Scan(&privateKey, &publicKey)
	return privateKey, publicKey, err
}

// SetVAPIDKeysIfUnset stores the keypair unless one already exists, so two
// racing first uses can't each hand out a different public key.
func (s *Store) SetVAPIDKeysIfUnset(ctx context.Context, privateKey, publicKey string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO push_vapid (id, private_key, public_key) VALUES (1, ?, ?)
         ON CONFLICT(id) DO NOTHING`, privateKey, publicKey)
	return err
}

// scanner is the common surface of *sql.Row and *sql.Rows, letting the
// scanXxx helpers below serve both single-row and rows-loop callers.
type scanner interface {
	Scan(dest ...any) error
}

func affectedOrNotFound(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanBoard(sc scanner) (*Board, error) {
	var b Board
	var repo, mount, projectDir, kind, worktreeRoot, branchPrefix, gitAuthorName, gitAuthorEmail sql.NullString
	if err := sc.Scan(&b.ID, &b.Name, &b.Slug, &repo, &mount, &projectDir, &kind, &worktreeRoot, &b.BaseBranch, &branchPrefix, &gitAuthorName, &gitAuthorEmail, &b.CreatedAt, &b.Position); err != nil {
		return nil, err
	}
	b.RepoPath = repo.String
	b.MountPath = mount.String
	b.ProjectDir = projectDir.String
	b.Kind = kind.String
	b.WorktreeRoot = worktreeRoot.String
	b.BranchPrefix = branchPrefix.String
	b.GitAuthorName = gitAuthorName.String
	b.GitAuthorEmail = gitAuthorEmail.String
	return &b, nil
}

// scanSession scans the board-list session projection, which omits
// task_category so hot board/session/queue/usage reads do not pay to decode a
// field they never display. Use GetSession/GetSessionByTicket for the full row.
func scanSession(sc scanner) (*Session, error) {
	var sess Session
	var prState, prURL, prTitle, claudeSessionID, harness, model, workspaceFolder sql.NullString
	if err := sc.Scan(&sess.ID, &sess.TicketID, &sess.WorktreePath, &sess.BranchName, &sess.ContainerID, &sess.ContainerName, &sess.Status, &sess.StartedAt, &sess.StoppedAt, &prState, &sess.PRNumber, &prURL, &prTitle, &claudeSessionID, &harness, &model, &workspaceFolder, &sess.WorktreeCleanedAt); err != nil {
		return nil, err
	}
	sess.PRState = prState.String
	sess.PRURL = prURL.String
	sess.PRTitle = prTitle.String
	sess.ClaudeSessionID = claudeSessionID.String
	sess.Harness = harness.String
	sess.Model = model.String
	sess.WorkspaceFolder = workspaceFolder.String
	return &sess, nil
}

func scanSessionWithCategory(sc scanner) (*Session, error) {
	var sess Session
	var prState, prURL, prTitle, claudeSessionID, harness, model, workspaceFolder sql.NullString
	if err := sc.Scan(&sess.ID, &sess.TicketID, &sess.WorktreePath, &sess.BranchName, &sess.ContainerID, &sess.ContainerName, &sess.Status, &sess.StartedAt, &sess.StoppedAt, &prState, &sess.PRNumber, &prURL, &prTitle, &claudeSessionID, &harness, &model, &sess.TaskCategory, &workspaceFolder, &sess.WorktreeCleanedAt); err != nil {
		return nil, err
	}
	sess.PRState = prState.String
	sess.PRURL = prURL.String
	sess.PRTitle = prTitle.String
	sess.ClaudeSessionID = claudeSessionID.String
	sess.Harness = harness.String
	sess.Model = model.String
	sess.WorkspaceFolder = workspaceFolder.String
	return &sess, nil
}

// ticketCols is the projection scanned by scanTicket. Keep them in sync.
const ticketCols = "id, board_id, column_id, title, slug, body, position, created_at, archived_at, COALESCE(labels,''), COALESCE(reporter,'')"

func scanTicket(sc scanner, t *Ticket) error {
	var labels, reporter string
	if err := sc.Scan(&t.ID, &t.BoardID, &t.ColumnID, &t.Title, &t.Slug, &t.Body, &t.Position, &t.CreatedAt, &t.ArchivedAt, &labels, &reporter); err != nil {
		return err
	}
	t.Reporter = reporter
	if labels != "" && labels != "[]" {
		parsed, err := parseLabels(labels)
		if err != nil {
			return fmt.Errorf("ticket %d labels: %w", t.ID, err)
		}
		t.Labels = parsed
	}
	return nil
}

// encodeLabels stores labels as a compact JSON string array without
// reflection overhead on the ticket allocation hot path.
func encodeLabels(labels []string) string {
	if len(labels) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(labels) * 8)
	b.WriteByte('[')
	for i, label := range labels {
		if i > 0 {
			b.WriteByte(',')
		}
		appendJSONString(&b, label)
	}
	b.WriteByte(']')
	return b.String()
}

func appendJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				const hex = "0123456789abcdef"
				b.WriteString(`\u00`)
				b.WriteByte(hex[r>>4])
				b.WriteByte(hex[r&0xf])
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

func skipJSONSpace(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func parseLabelString(s string, i int) (string, int, error) {
	var b strings.Builder
	for {
		if i >= len(s) {
			return "", i, errors.New("unterminated label string")
		}
		c := s[i]
		if c == '"' {
			return b.String(), i + 1, nil
		}
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		i++
		if i >= len(s) {
			return "", i, errors.New("unterminated label escape")
		}
		if next, ok, err := parseLabelEscape(s, i); err != nil {
			return "", i, err
		} else if ok {
			b.WriteByte(next)
			i++
			continue
		}
		if s[i] == 'u' {
			if i+4 >= len(s) {
				return "", i, errors.New("short unicode escape")
			}
			v, err := strconv.ParseUint(s[i+1:i+5], 16, 16)
			if err != nil {
				return "", i, fmt.Errorf("invalid unicode escape: %w", err)
			}
			b.WriteRune(rune(v))
			i += 5
			continue
		}
		return "", i, fmt.Errorf("invalid label escape \\%c", s[i])
	}
}

func parseLabelEscape(s string, i int) (byte, bool, error) {
	if i >= len(s) {
		return 0, false, errors.New("unterminated label escape")
	}
	switch s[i] {
	case '"', '\\', '/':
		return s[i], true, nil
	case 'b':
		return '\b', true, nil
	case 'f':
		return '\f', true, nil
	case 'n':
		return '\n', true, nil
	case 'r':
		return '\r', true, nil
	case 't':
		return '\t', true, nil
	}
	return 0, false, nil
}

func parseLabels(s string) ([]string, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "[]" {
		return nil, nil
	}
	if len(s) < 2 || s[0] != '[' {
		return nil, errors.New("labels must be a JSON array")
	}
	i := skipJSONSpace(s, 1)
	var out []string
	for {
		if i >= len(s) {
			return nil, errors.New("unterminated labels array")
		}
		if s[i] == ']' {
			i++
			break
		}
		if s[i] != '"' {
			return nil, errors.New("label is not a string")
		}
		label, next, err := parseLabelString(s, i+1)
		if err != nil {
			return nil, err
		}
		out = append(out, label)
		i = skipJSONSpace(s, next)
		if i >= len(s) {
			return nil, errors.New("unterminated labels array")
		}
		if s[i] == ',' {
			i = skipJSONSpace(s, i+1)
			continue
		}
		if s[i] == ']' {
			i++
			break
		}
		return nil, errors.New("expected comma or ] in labels")
	}
	if skipJSONSpace(s, i) != len(s) {
		return nil, errors.New("trailing data after labels array")
	}
	return out, nil
}

func scanTaskRun(sc scanner) (*TaskRun, error) {
	var tr TaskRun
	if err := sc.Scan(&tr.ID, &tr.SessionID, &tr.TaskLabel, &tr.Command, &tr.ExecID, &tr.Status, &tr.ExitCode, &tr.StartedAt, &tr.StoppedAt); err != nil {
		return nil, err
	}
	return &tr, nil
}

func scanPort(sc scanner) (*PortAllocation, error) {
	var p PortAllocation
	var active int
	if err := sc.Scan(&p.ID, &p.SessionID, &p.Label, &p.ContainerPort, &p.HostPort, &active); err != nil {
		return nil, err
	}
	p.ProxyActive = active != 0
	return &p, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullIfEmpty returns sql.NullString{Valid:false} when s is empty, so optional
// columns are stored as SQL NULL (matching the schema's nullable definitions)
// rather than as empty strings.
func nullIfEmpty(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

// Worker turns

// UpsertWorkerTurns inserts or updates Codex turn evidence. The conflict key
// is (session_id, turn_id), so re-reading a rollout or replaying duplicate
// events updates the same row in place instead of duplicating time or tokens.
// Attribution snapshots (board, ticket, requested model, task category) are
// written on first insert and preserved on update so a resumed/re-read turn
// cannot be relabeled after the fact.
func (s *Store) UpsertWorkerTurns(ctx context.Context, turns []WorkerTurn) error {
	if len(turns) == 0 {
		return nil
	}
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
  observed_model=excluded.observed_model,
  observed_models=excluded.observed_models,
  status=excluded.status,
  started_at=excluded.started_at,
  ended_at=excluded.ended_at,
  input_tokens=excluded.input_tokens,
  cached_input_tokens=excluded.cached_input_tokens,
  cache_write_input_tokens=excluded.cache_write_input_tokens,
  output_tokens=excluded.output_tokens,
  reasoning_output_tokens=excluded.reasoning_output_tokens,
  total_tokens=excluded.total_tokens,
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
// See REGRESSIONS.md: "Codex turn persistence must not rewrite or invalidate on every poll".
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
			// variable limit or bloat the SQL text. See REGRESSIONS.md:
			// "Codex turn persistence must not rewrite or invalidate on every poll".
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

func newIdentity() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}

func queryIdentity(ctx context.Context, tx *sql.Tx, query string, args ...any) (string, error) {
	var uid string
	if err := tx.QueryRowContext(ctx, query, args...).Scan(&uid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return uid, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
	}
	return b.String()
}
