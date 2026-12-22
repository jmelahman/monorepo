package db

import (
	"context"

	"github.com/jmelahman/kanban/internal/board"
)

// totalWorkerCap is the worker_caps row for the total across all harnesses.
const totalWorkerCap = ""

// WorkerCaps returns the worker caps that count across all boards. They live
// here rather than in a board file so no checkout can change them.
func (s *Store) WorkerCaps(ctx context.Context) (board.WorkerCaps, error) {
	var caps board.WorkerCaps
	rows, err := s.db.QueryContext(ctx, "SELECT harness,max_workers FROM worker_caps")
	if err != nil {
		return caps, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return board.WorkerCaps{}, err
		}
		if id == totalWorkerCap {
			caps.Total = &n
			continue
		}
		if caps.Harnesses == nil {
			caps.Harnesses = map[string]int{}
		}
		caps.Harnesses[id] = n
	}
	return caps, rows.Err()
}

// SetWorkerCaps replaces the worker caps that count across all boards.
func (s *Store) SetWorkerCaps(ctx context.Context, caps board.WorkerCaps) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM worker_caps"); err != nil {
		return err
	}
	insert := func(id string, n int) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO worker_caps(harness,max_workers) VALUES(?,?)", id, n)
		return err
	}
	if caps.Total != nil {
		if err := insert(totalWorkerCap, *caps.Total); err != nil {
			return err
		}
	}
	for id, n := range caps.Harnesses {
		if err := insert(id, n); err != nil {
			return err
		}
	}
	return tx.Commit()
}
