package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite"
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

// boardSessionScan reuses scan destinations across rows. Its projection
// omits task_category, which the hot /state, /sessions, /queue and /usage
// endpoints don't display. GetSession/GetSessionByTicket return the full row.
// See REGRESSIONS.md: "Hot session polls must not redo per-row work".
type boardSessionScan struct {
	session                                                                   Session
	prState, prURL, prTitle, claudeSessionID, harness, model, workspaceFolder sql.NullString
	// exitCode is a Scanner: scanning into *int would allocate per row.
	exitCode sql.NullInt64
}

func (s *boardSessionScan) destinations() []any {
	d := &s.session
	return []any{&d.ID, &d.TicketID, &d.WorktreePath, &d.BranchName, &d.ContainerID, &d.ContainerName, &d.Status, &d.StartedAt, &d.StoppedAt, &s.prState, &d.PRNumber, &s.prURL, &s.prTitle, &s.claudeSessionID, &s.harness, &s.model, &s.workspaceFolder, &d.WorktreeCleanedAt, &s.exitCode}
}

func (s *boardSessionScan) value() Session {
	d := s.session
	d.PRState = s.prState.String
	d.PRURL = s.prURL.String
	d.PRTitle = s.prTitle.String
	d.ClaudeSessionID = s.claudeSessionID.String
	d.Harness = s.harness.String
	d.Model = s.model.String
	d.WorkspaceFolder = s.workspaceFolder.String
	if s.exitCode.Valid {
		d.AgentExitCode = new(int(s.exitCode.Int64))
	}
	return d
}

func scanSessionWithCategory(sc scanner) (*Session, error) {
	var sess Session
	var prState, prURL, prTitle, claudeSessionID, harness, model, workspaceFolder sql.NullString
	if err := sc.Scan(&sess.ID, &sess.TicketID, &sess.WorktreePath, &sess.BranchName, &sess.ContainerID, &sess.ContainerName, &sess.Status, &sess.StartedAt, &sess.StoppedAt, &prState, &sess.PRNumber, &prURL, &prTitle, &claudeSessionID, &harness, &model, &sess.TaskCategory, &workspaceFolder, &sess.WorktreeCleanedAt, &sess.AgentExitCode); err != nil {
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

// nullIfEmpty returns sql.NullString{Valid:false} when s is empty, so optional
// columns are stored as SQL NULL (matching the schema's nullable definitions)
// rather than as empty strings.
func nullIfEmpty(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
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
