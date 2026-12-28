package db

import (
	"database/sql"
	"fmt"
	"log"
)

// baselineVersion is the schema version produced by schema.sql plus
// legacyMigrate: everything the database looked like before migrations were
// numbered. Both are frozen; a schema change is a new entry in migrations.
const baselineVersion = 1

// migration is one schema change, applied exactly once per database.
type migration struct {
	// name is logged and used in error messages.
	name string
	// apply runs inside a transaction that also bumps user_version, so a
	// failure leaves the database at the previous version.
	apply func(tx *sql.Tx) error
}

// migrations[i] takes the schema from version baselineVersion+i to
// baselineVersion+i+1. Append only: never reorder, edit, or delete an entry
// that has shipped, because databases record how many entries they have run,
// not which ones.
// See REGRESSIONS.md: "Schema changes go in the numbered migration list".
var migrations = []migration{
	{name: "drop sessions path overrides", apply: dropSessionPathOverrides},
	{name: "add release reminders and runs", apply: addReleases},
	{name: "add release state", apply: addReleaseState},
	{name: "forget release splits", apply: forgetReleaseSplits},
	{name: "add queued release runs", apply: addQueuedReleaseRuns},
	{name: "drop releases", apply: dropReleases},
	{name: "add session worktree cleaned", apply: addSessionWorktreeCleaned},
	{name: "add session model", apply: addSessionModel},
	{name: "add ticket labels reporter", apply: addTicketLabelsReporter},
	{name: "add worker turns", apply: addWorkerTurns},
	{name: "add board and ticket identities", apply: addBoardTicketIdentities},
	{name: "add decision calls", apply: addDecisionCalls},
	{name: "add friction reports", apply: addFrictionReports},
	{name: "add session friction", apply: addSessionFriction},
	{name: "add harness limits", apply: func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE IF NOT EXISTS harness_limits (harness TEXT PRIMARY KEY, until_unix INTEGER NOT NULL)")
		return err
	}},
	{name: "add harness limit notices", apply: func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE IF NOT EXISTS harness_limit_notices (harness TEXT PRIMARY KEY, until_unix_nano INTEGER NOT NULL, source TEXT NOT NULL)")
		return err
	}},
	{name: "add meta reviews", apply: addMetaReviews},
	{name: "add meta review attempts", apply: addMetaReviewAttempts},
	{name: "add meta review announced", apply: addMetaReviewAnnounced},
	{name: "add session agent exit code", apply: addSessionAgentExitCode},
	{name: "add work records", apply: addWorkRecords},
	{name: "add turn recording dates", apply: addTurnRecording},
	{name: "add friction report fix link", apply: addFrictionReportFixLink},
	{name: "add worker caps", apply: func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE IF NOT EXISTS worker_caps (harness TEXT PRIMARY KEY, max_workers INTEGER NOT NULL)")
		return err
	}},
	{name: "add token usage", apply: addTokenUsage},
	{name: "add kpi targets", apply: func(tx *sql.Tx) error {
		_, err := tx.Exec("CREATE TABLE IF NOT EXISTS kpi_targets (kpi TEXT PRIMARY KEY, target REAL NOT NULL)")
		return err
	}},
	{name: "add decision call state and reviews", apply: addDecisionCallStateAndReviews},
}

// addFrictionReportFixLink lets a friction report link to the ticket meant to
// fix its cause. Both columns stay nullable/empty when unlinked.
func addFrictionReportFixLink(tx *sql.Tx) error {
	columns := []struct {
		column, ddl string
	}{
		{"fix_board_id", "ALTER TABLE friction_reports ADD COLUMN fix_board_id INTEGER"},
		{"fix_ticket_slug", "ALTER TABLE friction_reports ADD COLUMN fix_ticket_slug TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range columns {
		exists, err := hasColumn(tx, "friction_reports", c.column)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.Exec(c.ddl); err != nil {
			return fmt.Errorf("add friction_reports.%s: %w", c.column, err)
		}
	}
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_friction_reports_fix
  ON friction_reports(fix_board_id, fix_ticket_slug)
  WHERE fix_ticket_slug != ''`); err != nil {
		return fmt.Errorf("create idx_friction_reports_fix: %w", err)
	}
	return nil
}

// addTurnRecording notes from when each harness's worker turns have been
// recorded. Claude and agy start now; Codex and OpenCode from their first turn.
func addTurnRecording(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS turn_recording (harness TEXT PRIMARY KEY, since INTEGER NOT NULL);
INSERT OR IGNORE INTO turn_recording (harness, since) VALUES ('claude', unixepoch()), ('agy', unixepoch());
INSERT OR IGNORE INTO turn_recording (harness, since)
  SELECT 'codex', COALESCE(MIN(started_at), unixepoch()) FROM worker_turns WHERE turn_id NOT LIKE 'opencode:%';
INSERT OR IGNORE INTO turn_recording (harness, since)
  SELECT 'opencode', COALESCE(MIN(started_at), unixepoch()) FROM worker_turns WHERE turn_id LIKE 'opencode:%';`)
	if err != nil {
		return fmt.Errorf("create turn_recording: %w", err)
	}
	return nil
}

// addBoardTicketIdentities gives boards and tickets non-reusable identities
// and stores them on worker_turns. Board and ticket rowids can be reused after
// deleting the highest row, so matching retained turn evidence by
// (board_id, ticket_slug) alone would let a recreated board or ticket inherit
// the deleted one's turns.
func addBoardTicketIdentities(tx *sql.Tx) error {
	columns := []struct {
		table, column, ddl string
	}{
		{"boards", "uid", "ALTER TABLE boards ADD COLUMN uid TEXT NOT NULL DEFAULT ''"},
		{"tickets", "uid", "ALTER TABLE tickets ADD COLUMN uid TEXT NOT NULL DEFAULT ''"},
		{"worker_turns", "board_uid", "ALTER TABLE worker_turns ADD COLUMN board_uid TEXT"},
		{"worker_turns", "ticket_uid", "ALTER TABLE worker_turns ADD COLUMN ticket_uid TEXT"},
	}
	for _, c := range columns {
		exists, err := hasColumn(tx, c.table, c.column)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		if _, err := tx.Exec(c.ddl); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
		}
	}
	if _, err := tx.Exec(`UPDATE boards SET uid = lower(hex(randomblob(16))) WHERE COALESCE(uid,'') = ''`); err != nil {
		return fmt.Errorf("backfill boards.uid: %w", err)
	}
	if _, err := tx.Exec(`UPDATE tickets SET uid = lower(hex(randomblob(16))) WHERE COALESCE(uid,'') = ''`); err != nil {
		return fmt.Errorf("backfill tickets.uid: %w", err)
	}
	if _, err := tx.Exec(`
UPDATE worker_turns
SET board_uid = (SELECT b.uid FROM boards b WHERE b.id = worker_turns.board_id)
WHERE COALESCE(board_uid,'') = ''
  AND EXISTS (SELECT 1 FROM boards b WHERE b.id = worker_turns.board_id)`); err != nil {
		return fmt.Errorf("backfill worker_turns.board_uid: %w", err)
	}
	if _, err := tx.Exec(`
UPDATE worker_turns
SET ticket_uid = COALESCE(
  (SELECT t.uid FROM tickets t WHERE t.id = worker_turns.ticket_id AND t.board_id = worker_turns.board_id),
  (SELECT t.uid FROM tickets t WHERE t.board_id = worker_turns.board_id AND t.slug = worker_turns.ticket_slug)
)
WHERE COALESCE(ticket_uid,'') = ''
  AND COALESCE(ticket_id, 0) >= 0
  AND COALESCE(ticket_slug,'') <> ''`); err != nil {
		return fmt.Errorf("backfill worker_turns.ticket_uid: %w", err)
	}
	return nil
}

func hasColumn(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", table, err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, fmt.Errorf("inspect %s: %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// addSessionWorktreeCleaned marks sessions whose worktree was removed after
// landing, so the UI shows them as cleaned up instead of broken and Start can
// explain why there is nothing to run in.
func addSessionWorktreeCleaned(tx *sql.Tx) error {
	rows, err := tx.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return fmt.Errorf("inspect sessions: %w", err)
	}
	exists := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("inspect sessions: %w", err)
		}
		if name == "worktree_cleaned_at" {
			exists = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("inspect sessions: %w", err)
	}
	rows.Close()
	if exists {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN worktree_cleaned_at INTEGER`); err != nil {
		return fmt.Errorf("add sessions.worktree_cleaned_at: %w", err)
	}
	return nil
}

// addTicketLabelsReporter stores a ticket's labels and reporter (the actor
// of its creation history entry) so API clients can show and filter them.
func addTicketLabelsReporter(tx *sql.Tx) error {
	for _, col := range []string{"labels", "reporter"} {
		rows, err := tx.Query(`PRAGMA table_info(tickets)`)
		if err != nil {
			return fmt.Errorf("inspect tickets: %w", err)
		}
		exists := false
		for rows.Next() {
			var cid, notnull, pk int
			var name, ctype string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				rows.Close()
				return fmt.Errorf("inspect tickets: %w", err)
			}
			if name == col {
				exists = true
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("inspect tickets: %w", err)
		}
		rows.Close()
		if exists {
			continue
		}
		// SQLite allows one column per ALTER; labels is JSON array text.
		if _, err := tx.Exec(`ALTER TABLE tickets ADD COLUMN ` + col + ` TEXT`); err != nil {
			return fmt.Errorf("add tickets.%s: %w", col, err)
		}
	}
	return nil
}

// addSessionModel stores an explicit per-session model override.
// NULL means the session uses the configured harness default.
func addSessionModel(tx *sql.Tx) error {
	rows, err := tx.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return fmt.Errorf("inspect sessions: %w", err)
	}
	exists := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("inspect sessions: %w", err)
		}
		if name == "model" {
			exists = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("inspect sessions: %w", err)
	}
	rows.Close()
	if exists {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN model TEXT`); err != nil {
		return fmt.Errorf("add sessions.model: %w", err)
	}
	return nil
}

// dropReleases removes the Releases tab's tables, which kanban no longer has.
func dropReleases(tx *sql.Tx) error {
	if _, err := tx.Exec(`
DROP TABLE IF EXISTS release_runs;
DROP TABLE IF EXISTS release_reminders;
DROP TABLE IF EXISTS release_splits;
DROP TABLE IF EXISTS release_projects;`); err != nil {
		return fmt.Errorf("drop release tables: %w", err)
	}
	return nil
}

// addQueuedReleaseRuns lets a run wait its turn. SQLite can't change a CHECK, so
// the table is rebuilt; nothing references it.
func addQueuedReleaseRuns(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE release_runs_new (
  id INTEGER PRIMARY KEY,
  reminder_id INTEGER REFERENCES release_reminders(id) ON DELETE SET NULL,
  repo_path TEXT NOT NULL,
  prefix TEXT NOT NULL,
  rev TEXT NOT NULL,
  version TEXT NOT NULL,
  bump TEXT NOT NULL DEFAULT 'patch',
  suffix TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'queued'
    CHECK (status IN ('queued','running','released','failed','interrupted')),
  error TEXT NOT NULL DEFAULT '',
  started_at INTEGER NOT NULL DEFAULT (unixepoch()),
  finished_at INTEGER
);
INSERT INTO release_runs_new (id, reminder_id, repo_path, prefix, rev, version, bump, suffix, status, error, started_at, finished_at)
  SELECT id, reminder_id, repo_path, prefix, rev, version, bump, suffix, status, error, started_at, finished_at FROM release_runs;
DROP TABLE release_runs;
ALTER TABLE release_runs_new RENAME TO release_runs;
CREATE INDEX release_runs_started ON release_runs (started_at DESC, id DESC);`)
	if err != nil {
		return fmt.Errorf("rebuild release runs: %w", err)
	}
	return nil
}

// forgetReleaseSplits drops splits made by the git the image used to have.
func forgetReleaseSplits(tx *sql.Tx) error {
	if _, err := tx.Exec(`DELETE FROM release_splits`); err != nil {
		return fmt.Errorf("delete release splits: %w", err)
	}
	return nil
}

// addReleaseState keeps what the Releases tab computes across restarts: each
// repo's last state, which is slow to recompute, and each subtree's last split.
func addReleaseState(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS release_projects (
  repo_path TEXT PRIMARY KEY,
  state TEXT NOT NULL,
  updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE TABLE IF NOT EXISTS release_splits (
  repo_path TEXT NOT NULL,
  prefix TEXT NOT NULL,
  change TEXT NOT NULL,
  split TEXT NOT NULL,
  PRIMARY KEY (repo_path, prefix)
);`)
	if err != nil {
		return fmt.Errorf("create release state tables: %w", err)
	}
	return nil
}

// addReleases creates the release reminders, at most one open per subtree, and
// the runs that carry them out. A run needs no reminder.
func addReleases(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS release_reminders (
  id INTEGER PRIMARY KEY,
  repo_path TEXT NOT NULL,
  prefix TEXT NOT NULL,
  bump TEXT NOT NULL DEFAULT 'patch'
    CHECK (bump IN ('patch','minor','major')),
  suffix TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'open'
    CHECK (status IN ('open','released','dismissed')),
  created_at INTEGER NOT NULL DEFAULT (unixepoch()),
  updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE UNIQUE INDEX IF NOT EXISTS release_reminders_one_open
  ON release_reminders (repo_path, prefix) WHERE status = 'open';
CREATE TABLE IF NOT EXISTS release_runs (
  id INTEGER PRIMARY KEY,
  reminder_id INTEGER REFERENCES release_reminders(id) ON DELETE SET NULL,
  repo_path TEXT NOT NULL,
  prefix TEXT NOT NULL,
  rev TEXT NOT NULL,
  version TEXT NOT NULL,
  bump TEXT NOT NULL DEFAULT 'patch',
  suffix TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'running'
    CHECK (status IN ('running','released','failed','interrupted')),
  error TEXT NOT NULL DEFAULT '',
  started_at INTEGER NOT NULL DEFAULT (unixepoch()),
  finished_at INTEGER
);
CREATE INDEX IF NOT EXISTS release_runs_started ON release_runs (started_at DESC, id DESC);`)
	if err != nil {
		return fmt.Errorf("create release tables: %w", err)
	}
	return nil
}

// dropSessionPathOverrides removes sessions.mount_path and sessions.repo_path,
// per-session overrides of the board's paths that nothing ever assigned.
func dropSessionPathOverrides(tx *sql.Tx) error {
	for _, col := range []string{"mount_path", "repo_path"} {
		if _, err := tx.Exec(`ALTER TABLE sessions DROP COLUMN ` + col); err != nil {
			return fmt.Errorf("drop sessions.%s: %w", col, err)
		}
	}
	return nil
}

// schemaVersion is the version a fully migrated database reports.
func schemaVersion() int { return baselineVersion + len(migrations) }

// migrate brings the database to schemaVersion, using PRAGMA user_version to
// record how far it has got.
func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	// Checked before any write: an older binary must not run its idea of the
	// schema over a database a newer one has already changed.
	if v > schemaVersion() {
		return fmt.Errorf("database schema version %d is newer than this binary supports (%d); upgrade kanban", v, schemaVersion())
	}
	if v == 0 {
		// Version 0 is either a brand-new file or a database from before
		// migrations were numbered; the same two steps bring both to the
		// baseline. They are idempotent, so they are not wrapped in a
		// transaction: a crash between them leaves the version at 0 and the
		// next start repeats them safely. The one step that does not repeat
		// is backfillProjectDir, which legacyMigrate runs only when it has
		// just added the column, so a crash during that backfill leaves it
		// unfinished, as it did before migrations were numbered.
		if _, err := db.Exec(schemaSQL); err != nil {
			return fmt.Errorf("apply schema: %w", err)
		}
		if err := legacyMigrate(db); err != nil {
			return err
		}
		var err error
		if v, err = stampBaseline(db); err != nil {
			return fmt.Errorf("stamp baseline: %w", err)
		}
	}
	for i := v - baselineVersion; i < len(migrations); i++ {
		m := migrations[i]
		version := baselineVersion + i + 1
		applied, err := applyMigration(db, m, version)
		if err != nil {
			return fmt.Errorf("migration %d (%s): %w", version, m.name, err)
		}
		if applied {
			log.Printf("migrate: applied %d (%s)", version, m.name)
		}
	}
	return nil
}

// beginLocked starts a transaction that already holds SQLite's write lock
// and returns the version read under it. The version migrate read at startup
// is stale if a second kanban process started against the same file, so every
// version write re-reads it this way first.
//
// The driver only offers BEGIN IMMEDIATE pool-wide (the _txlock DSN option),
// so the lock comes from making the transaction's first statement a write: an
// UPDATE reserves the database even when it matches no rows. It has to come
// before the read, because a transaction that has already read cannot wait
// for a writer and fails as busy.
func beginLocked(db *sql.DB) (*sql.Tx, int, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, 0, fmt.Errorf("begin: %w", err)
	}
	if _, err := tx.Exec(`UPDATE boards SET id = id WHERE 0`); err != nil {
		_ = tx.Rollback()
		return nil, 0, fmt.Errorf("lock database: %w", err)
	}
	var current int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		_ = tx.Rollback()
		return nil, 0, fmt.Errorf("read schema version: %w", err)
	}
	return tx, current, nil
}

// stampBaseline records that the baseline schema is in place and returns the
// version the database is now at. That is not always baselineVersion: another
// process may have stamped it and gone on to apply migrations, and writing
// the baseline over that would make them run a second time.
func stampBaseline(db *sql.DB) (int, error) {
	tx, current, err := beginLocked(db)
	if err != nil {
		return 0, err
	}
	if current != 0 {
		_ = tx.Rollback()
		return current, nil
	}
	if err := setUserVersion(tx, baselineVersion); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit: %w", err)
	}
	return baselineVersion, nil
}

// applyMigration runs m and records version in one transaction, so a failed
// migration leaves neither a half-applied schema nor a bumped version. It
// reports false when another process sharing the file applied m first.
func applyMigration(db *sql.DB, m migration, version int) (bool, error) {
	tx, current, err := beginLocked(db)
	if err != nil {
		return false, err
	}
	if current >= version {
		_ = tx.Rollback()
		return false, nil
	}
	if err := m.apply(tx); err != nil {
		_ = tx.Rollback()
		return false, err
	}
	if err := setUserVersion(tx, version); err != nil {
		_ = tx.Rollback()
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

// setUserVersion writes PRAGMA user_version. The pragma does not accept a
// bound parameter, so the statement is built from the int.
func setUserVersion(tx *sql.Tx, version int) error {
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return fmt.Errorf("set schema version %d: %w", version, err)
	}
	return nil
}

// addWorkerTurns creates the durable per-turn Codex evidence table and adds
// sessions.task_category (the ticket's category label snapshotted at dispatch).
// worker_turns deliberately has no foreign key to sessions/tickets/boards:
// turn evidence is history that must survive session deletion, worktree
// cleanup and ticket/board deletion, carrying its own attribution snapshots.
func addWorkerTurns(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS worker_turns (
  id INTEGER PRIMARY KEY,
  session_id INTEGER NOT NULL,
  board_id INTEGER NOT NULL,
  ticket_id INTEGER,
  ticket_slug TEXT,
  rollout_session_id TEXT,
  turn_id TEXT NOT NULL,
  requested_model TEXT,
  observed_model TEXT,
  observed_models TEXT,
  task_category TEXT,
  status TEXT NOT NULL,
  started_at INTEGER,
  ended_at INTEGER,
  input_tokens INTEGER,
  cached_input_tokens INTEGER,
  cache_write_input_tokens INTEGER,
  output_tokens INTEGER,
  reasoning_output_tokens INTEGER,
  total_tokens INTEGER,
  first_seen_at INTEGER NOT NULL DEFAULT (unixepoch()),
  updated_at INTEGER NOT NULL DEFAULT (unixepoch()),
  UNIQUE(session_id, turn_id)
);
CREATE INDEX IF NOT EXISTS idx_worker_turns_board_started
  ON worker_turns(board_id, started_at);
CREATE INDEX IF NOT EXISTS idx_worker_turns_board_ticket
  ON worker_turns(board_id, ticket_slug);
CREATE INDEX IF NOT EXISTS idx_worker_turns_model
  ON worker_turns(observed_model);`); err != nil {
		return fmt.Errorf("create worker_turns: %w", err)
	}
	rows, err := tx.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return fmt.Errorf("inspect sessions: %w", err)
	}
	exists := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("inspect sessions: %w", err)
		}
		if name == "task_category" {
			exists = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("inspect sessions: %w", err)
	}
	rows.Close()
	if exists {
		return nil
	}
	if _, err := tx.Exec(`ALTER TABLE sessions ADD COLUMN task_category TEXT`); err != nil {
		return fmt.Errorf("add sessions.task_category: %w", err)
	}
	return nil
}

// addSessionAgentExitCode keeps how a session's agent ended, so a crash is
// still told apart from a normal exit after a restart.
func addSessionAgentExitCode(tx *sql.Tx) error {
	exists, err := hasColumn(tx, "sessions", "agent_exit_code")
	if err != nil || exists {
		return err
	}
	_, err = tx.Exec(`ALTER TABLE sessions ADD COLUMN agent_exit_code INTEGER`)
	return err
}
