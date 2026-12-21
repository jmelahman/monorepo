package db

import (
	"context"
	"database/sql"
	"errors"
)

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

// ListActiveSessions returns every session whose lifecycle is not stopped or
// errored, with its hook-reported activity status. Startup activity
// reconciliation uses it to find workers whose finish or prompt was missed
// while the server or director was unavailable.
func (s *Store) ListActiveSessions(ctx context.Context) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, ticket_id, worktree_path, branch_name, container_id, container_name, status, started_at, stopped_at, pr_state, pr_number, pr_url, pr_title, claude_session_id, harness, model, COALESCE(task_category,''), workspace_folder, worktree_cleaned_at, agent_exit_code FROM sessions WHERE status NOT IN (?, ?) ORDER BY id`,
		SessionStatusStopped, SessionStatusError,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess, err := scanSessionWithCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sess)
	}
	return out, rows.Err()
}

func (s *Store) GetSession(ctx context.Context, id int64) (*Session, error) {
	sess, err := scanSessionWithCategory(s.db.QueryRowContext(ctx,
		`SELECT id, ticket_id, worktree_path, branch_name, container_id, container_name, status, started_at, stopped_at, pr_state, pr_number, pr_url, pr_title, claude_session_id, harness, model, COALESCE(task_category,''), workspace_folder, worktree_cleaned_at, agent_exit_code FROM sessions WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sess, err
}

func (s *Store) GetSessionByTicket(ctx context.Context, ticketID int64) (*Session, error) {
	sess, err := scanSessionWithCategory(s.db.QueryRowContext(ctx,
		`SELECT id, ticket_id, worktree_path, branch_name, container_id, container_name, status, started_at, stopped_at, pr_state, pr_number, pr_url, pr_title, claude_session_id, harness, model, COALESCE(task_category,''), workspace_folder, worktree_cleaned_at, agent_exit_code FROM sessions WHERE ticket_id=?`, ticketID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sess, err
}

const sessionsByBoardSQL = `SELECT s.id, s.ticket_id, s.worktree_path, s.branch_name, s.container_id, s.container_name, s.status, s.started_at, s.stopped_at, s.pr_state, s.pr_number, s.pr_url, s.pr_title, s.claude_session_id, s.harness, s.model, s.workspace_folder, s.worktree_cleaned_at, s.agent_exit_code
         FROM sessions s JOIN tickets t ON t.id=s.ticket_id WHERE t.board_id=?`

func (s *Store) ListSessionsByBoard(ctx context.Context, boardID int64) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, sessionsByBoardSQL, boardID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var scan boardSessionScan
	dest := scan.destinations()
	sessions := []Session{}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		sessions = append(sessions, scan.value())
	}
	return sessions, rows.Err()
}

// TicketSession is a session row with its ticket's slug, which matches the
// ticket's file in the board's .board/ directory.
type TicketSession struct {
	Session
	TicketSlug string
}

// ListSessionsByBoardSince skips historical terminal runs. A run can overlap
// the window even if it started before it, and current capacity still needs
// active/reviewing sessions and open rows with no recorded stop. Each row
// carries its ticket's slug so Insights can match it to ticket history.
func (s *Store) ListSessionsByBoardSince(ctx context.Context, boardID, since int64) ([]TicketSession, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.ticket_id, s.worktree_path, s.branch_name, s.container_id, s.container_name, s.status, s.started_at, s.stopped_at, s.pr_state, s.pr_number, s.pr_url, s.pr_title, s.claude_session_id, s.harness, s.model, s.workspace_folder, s.worktree_cleaned_at, s.agent_exit_code, COALESCE(t.slug, '')
         FROM sessions s JOIN tickets t ON t.id=s.ticket_id WHERE t.board_id=?
           AND (s.started_at >= ? OR s.stopped_at >= ? OR COALESCE(s.stopped_at, 0) <= 0
                OR s.status NOT IN ('stopped', 'error'))`, boardID, since, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var scan boardSessionScan
	var slug string
	dest := append(scan.destinations(), &slug)
	out := []TicketSession{}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, TicketSession{Session: scan.value(), TicketSlug: slug})
	}
	return out, rows.Err()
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

// UpdateSessionAgentExitCode records how the session's agent ended, or clears
// it (nil) when a new agent starts.
func (s *Store) UpdateSessionAgentExitCode(ctx context.Context, id int64, code *int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET agent_exit_code=? WHERE id=?`, code, id)
	return err
}
