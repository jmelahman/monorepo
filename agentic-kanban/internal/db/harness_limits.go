package db

import (
	"context"
	"time"
)

// SetHarnessLimit stores one global deadline per harness. Zero clears it.
func (s *Store) SetHarnessLimit(ctx context.Context, id string, until time.Time) error {
	if until.IsZero() {
		_, err := s.db.ExecContext(ctx, "DELETE FROM harness_limits WHERE harness=?", id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT OR REPLACE INTO harness_limits(harness,until_unix) VALUES(?,?)", id, until.Unix())
	return err
}

func (s *Store) HarnessLimits(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT harness,until_unix FROM harness_limits WHERE until_unix > ?", now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var until int64
		if err := rows.Scan(&id, &until); err != nil {
			return nil, err
		}
		out[id] = time.Unix(until, 0).UTC()
	}
	return out, rows.Err()
}
