package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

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
