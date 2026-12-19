package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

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

func scanTaskRun(sc scanner) (*TaskRun, error) {
	var tr TaskRun
	if err := sc.Scan(&tr.ID, &tr.SessionID, &tr.TaskLabel, &tr.Command, &tr.ExecID, &tr.Status, &tr.ExitCode, &tr.StartedAt, &tr.StoppedAt); err != nil {
		return nil, err
	}
	return &tr, nil
}
