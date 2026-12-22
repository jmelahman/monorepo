package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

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

// GetTicketBySlug returns the ticket with slug on boardID, archived or not.
func (s *Store) GetTicketBySlug(ctx context.Context, boardID int64, slug string) (*Ticket, error) {
	t := &Ticket{}
	err := scanTicket(s.db.QueryRowContext(ctx,
		`SELECT `+ticketCols+` FROM tickets WHERE board_id=? AND slug=?`, boardID, slug), t)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListTicketsBySlug returns every ticket with slug across all boards, archived
// or not, ordered by board_id.
func (s *Store) ListTicketsBySlug(ctx context.Context, slug string) ([]Ticket, error) {
	return s.queryTickets(ctx,
		`SELECT `+ticketCols+` FROM tickets WHERE slug=? ORDER BY board_id, id`, slug)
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

// BackfillTicketReporter records reporter on a ticket that has none yet,
// without touching its other fields. It is used when the mirror file carries
// a reporter the database row predates; a concurrent edit to the ticket must
// not be overwritten by the sync's older snapshot.
func (s *Store) BackfillTicketReporter(ctx context.Context, id int64, reporter string) error {
	if strings.TrimSpace(reporter) == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE tickets SET reporter=? WHERE id=? AND COALESCE(reporter,'')=''`,
		reporter, id,
	)
	return err
}

// See REGRESSIONS.md: "SQLite write transactions must reserve the lock before reading".
func (s *Store) MoveTicket(ctx context.Context, ticketID, columnID int64, position int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Reserve SQLite's write lock before the read below. A deferred
	// transaction that reads first cannot wait for a concurrent writer and
	// fails immediately as SQLITE_BUSY (busy_timeout does not apply).
	if _, err := tx.ExecContext(ctx, `UPDATE tickets SET position=position WHERE id=?`, ticketID); err != nil {
		return err
	}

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

// See REGRESSIONS.md: "SQLite write transactions must reserve the lock before reading".
func (s *Store) UnarchiveTicket(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Reserve the write lock before reading; see MoveTicket.
	if _, err := tx.ExecContext(ctx, `UPDATE tickets SET archived_at=archived_at WHERE id=?`, id); err != nil {
		return err
	}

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
