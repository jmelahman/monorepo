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

// HarnessLimitNotice is the last limit state a director was notified about
// for one harness. An absent row means the last notified state was unlimited.
type HarnessLimitNotice struct {
	Until  time.Time
	Source string
}

// SetHarnessLimitNotices replaces the persisted per-harness notice state.
func (s *Store) SetHarnessLimitNotices(ctx context.Context, notices map[string]HarnessLimitNotice) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM harness_limit_notices"); err != nil {
		return err
	}
	for id, n := range notices {
		if n.Until.IsZero() {
			continue
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO harness_limit_notices(harness,until_unix_nano,source) VALUES(?,?,?)", id, n.Until.UnixNano(), n.Source); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) HarnessLimitNotices(ctx context.Context) (map[string]HarnessLimitNotice, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT harness,until_unix_nano,source FROM harness_limit_notices")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]HarnessLimitNotice{}
	for rows.Next() {
		var id string
		var ns int64
		var source string
		if err := rows.Scan(&id, &ns, &source); err != nil {
			return nil, err
		}
		out[id] = HarnessLimitNotice{Until: time.Unix(0, ns).UTC(), Source: source}
	}
	return out, rows.Err()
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
