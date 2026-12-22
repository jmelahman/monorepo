package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/slug"
)

// Store reads and writes one project's board. It holds no state of its own
// beyond the root: every call reads the files, so edits made by anything else
// are always seen.
type Store struct {
	root string
	now  func() time.Time
}

// Problem is a ticket file that could not be read or is invalid.
type Problem struct {
	Slug string `json:"slug"`
	Err  string `json:"error"`
}

// Init creates a board under root. It fails if one exists.
func Init(root string, b Board) (*Store, error) {
	b.Version = Version
	if err := b.validate(root); err != nil {
		return nil, fmt.Errorf("board: %w", err)
	}
	s := &Store{root: root, now: time.Now}
	if err := os.MkdirAll(s.ticketDir(), 0o755); err != nil {
		return nil, err
	}
	err := s.locked(func() error {
		if _, err := os.Stat(s.boardPath()); err == nil {
			return fmt.Errorf("board: %s already exists", s.boardPath())
		}
		// The lock and half-written files are never part of the board.
		if err := os.WriteFile(filepath.Join(s.dir(), ".gitignore"), []byte(".lock\n"+tmpPrefix+"*\n"), 0o644); err != nil {
			return err
		}
		return writeJSON(s.boardPath(), &b)
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Open opens the board under root.
func Open(root string) (*Store, error) {
	s := &Store{root: root, now: time.Now}
	if _, err := s.Board(); err != nil {
		return nil, err
	}
	return s, nil
}

// Missing reports whether board.json or the tickets directory is absent under
// root. A caller with a database board can use it to re-export a deleted
// mirror instead of treating it as an empty board.
func Missing(root string) (bool, error) {
	for _, path := range []string{
		filepath.Join(root, Dir, "board.json"),
		filepath.Join(root, Dir, "tickets"),
	} {
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return true, nil
			}
			return false, err
		}
	}
	return false, nil
}

// Root is the project root the store was opened on.
func (s *Store) Root() string { return s.root }

func (s *Store) dir() string       { return filepath.Join(s.root, Dir) }
func (s *Store) boardPath() string { return filepath.Join(s.dir(), "board.json") }
func (s *Store) ticketDir() string { return filepath.Join(s.dir(), "tickets") }
func (s *Store) lockPath() string  { return filepath.Join(s.dir(), ".lock") }
func (s *Store) ticketPath(sl string) (string, error) {
	if !ValidSlug(sl) {
		return "", fmt.Errorf("%w: %q", ErrInvalidSlug, sl)
	}
	return filepath.Join(s.ticketDir(), sl+".json"), nil
}

// Board reads board.json.
func (s *Store) Board() (Board, error) {
	var b Board
	if err := readJSON(s.boardPath(), &b); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return b, ErrNoBoard
		}
		return b, fmt.Errorf("board.json: %w", err)
	}
	if err := b.validate(s.root); err != nil {
		return b, fmt.Errorf("board.json: %w", err)
	}
	return b, nil
}

// UpdateDirector atomically updates the director section of board.json.
func (s *Store) UpdateDirector(fn func(*Director)) (Board, error) {
	var out Board
	err := s.locked(func() error {
		b, err := s.Board()
		if err != nil {
			return err
		}
		if b.Director == nil {
			b.Director = &Director{}
		}
		fn(b.Director)
		if err := b.validate(s.root); err != nil {
			return fmt.Errorf("board.json: %w", err)
		}
		if err := writeJSON(s.boardPath(), &b); err != nil {
			return err
		}
		out = b
		return nil
	})
	return out, err
}

// List returns the board's valid tickets, ordered by column then rank, and
// the ticket files that are broken. Archived tickets are left out unless
// withArchived is set.
func (s *Store) List(withArchived bool) ([]Ticket, []Problem, error) {
	b, err := s.Board()
	if err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(s.ticketDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	var out []Ticket
	var problems []Problem
	for _, e := range entries {
		sl, ok := slugOf(e.Name())
		if !ok || e.IsDir() {
			continue
		}
		path, err := s.ticketPath(sl)
		if err != nil {
			problems = append(problems, Problem{Slug: sl, Err: err.Error()})
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				err = fmt.Errorf("%s: %w", sl, ErrNotFound)
			}
			problems = append(problems, Problem{Slug: sl, Err: err.Error()})
			continue
		}
		t, err := cachedTicket(path, sl, info)
		if err == nil {
			err = t.validate(&b)
		}
		if err != nil {
			problems = append(problems, Problem{Slug: sl, Err: err.Error()})
			continue
		}
		if t.Archived && !withArchived {
			continue
		}
		out = append(out, t)
	}
	sortTickets(&b, out)
	return out, problems, nil
}

// Get reads one ticket.
func (s *Store) Get(sl string) (Ticket, error) {
	b, err := s.Board()
	if err != nil {
		return Ticket{}, err
	}
	return s.read(&b, sl)
}

// Create adds a ticket. Its slug comes from the title, made unique; Column
// defaults to the board's DefaultColumn for actor (Untriaged for agents when
// the board has that column, otherwise the first user/default column); it
// goes to the bottom of its column.
func (s *Store) Create(t Ticket, actor string) (Ticket, error) {
	err := s.locked(func() error {
		b, err := s.Board()
		if err != nil {
			return err
		}
		if t.Column == "" {
			t.Column = b.DefaultColumn(actor)
		}
		sl, err := s.freeSlug(slug.Make(t.Title, "ticket"))
		if err != nil {
			return err
		}
		t.Slug = sl
		t.Labels = NormalizeLabels(t.Labels)
		now := s.stamp()
		t.Created, t.Updated = now, now
		t.Archived = false
		t.History = []Event{{At: now, Actor: actor, Kind: EventCreated, To: t.Column}}
		t.Reporter = actor
		if err := t.recordEstimate(nil, actor, now); err != nil {
			return err
		}
		if t.Rank == 0 {
			t.Rank = s.bottomRank(t.Column)
		}
		if err := t.validate(&b); err != nil {
			return err
		}
		path, err := s.ticketPath(t.Slug)
		if err != nil {
			return err
		}
		return writeTicket(path, t)
	})
	return t, err
}

// Update reads a ticket, applies edit and writes it back, under the lock. A
// column change is recorded in the history, as are a question being asked or
// answered. edit may not rename the ticket.
func (s *Store) Update(sl, actor string, edit func(*Ticket) error) (Ticket, error) {
	var t Ticket
	err := s.locked(func() error {
		b, err := s.Board()
		if err != nil {
			return err
		}
		t, err = s.read(&b, sl)
		if err != nil {
			return err
		}
		before := t
		if t.NeedsUser != nil {
			// edit may change the question in place; history compares against a copy.
			q := *t.NeedsUser
			before.NeedsUser = &q
		}
		if err := edit(&t); err != nil {
			return err
		}
		if IsUntriaged(before.Column) && !IsUntriaged(t.Column) && !mayLeaveUntriaged(&b, &before, actor) {
			return ErrUntriaged
		}
		t.Slug = sl
		t.Labels = NormalizeLabels(t.Labels)
		now := s.stamp()
		t.Updated = now
		t.History = append(t.History, changes(&before, &t, actor, now)...)
		t.deriveReporter()
		if err := t.recordEstimate(&before, actor, now); err != nil {
			return err
		}
		if err := t.validate(&b); err != nil {
			return err
		}
		path, err := s.ticketPath(sl)
		if err != nil {
			return err
		}
		return writeTicket(path, t)
	})
	return t, err
}

// Put is Update for a ticket that may not exist yet: a missing ticket starts
// empty, with slug sl, and its creation is recorded. It is for mirroring
// tickets kept elsewhere, whose slugs are already chosen. A new ticket's
// creation event is dated by its Created, which edit may set to when the
// ticket was really made, and leads any history edit adds.
func (s *Store) Put(sl, actor string, edit func(t *Ticket, created bool) error) (Ticket, error) {
	var t Ticket
	err := s.locked(func() error {
		b, err := s.Board()
		if err != nil {
			return err
		}
		t, err = s.read(&b, sl)
		created := errors.Is(err, ErrNotFound)
		if err != nil && !created {
			return err
		}
		now := s.stamp()
		before := t
		if created {
			t = Ticket{Created: now}
		} else if t.NeedsUser != nil {
			q := *t.NeedsUser
			before.NeedsUser = &q
		}
		if err := edit(&t, created); err != nil {
			return err
		}
		t.Slug = sl
		t.Labels = NormalizeLabels(t.Labels)
		t.Updated = now
		if created {
			t.History = append([]Event{{At: t.Created, Actor: actor, Kind: EventCreated, To: t.Column}}, t.History...)
		} else {
			t.History = append(t.History, changes(&before, &t, actor, now)...)
		}
		t.deriveReporter()
		// A new file's ticket may be older than the file.
		was, at := &before, now
		if created {
			was, at = nil, t.Created
		}
		if err := t.recordEstimate(was, actor, at); err != nil {
			return err
		}
		if err := t.validate(&b); err != nil {
			return err
		}
		path, err := s.ticketPath(sl)
		if err != nil {
			return err
		}
		return writeTicket(path, t)
	})
	return t, err
}

// Remove deletes a ticket's file. A missing ticket is not an error.
func (s *Store) Remove(sl string) error {
	path, err := s.ticketPath(sl)
	if err != nil {
		return err
	}
	return s.locked(func() error {
		err := os.Remove(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
}

// UpdateBoard reads board.json, applies edit and writes it back.
func (s *Store) UpdateBoard(edit func(*Board) error) (Board, error) {
	var b Board
	err := s.locked(func() error {
		var err error
		if b, err = s.Board(); err != nil {
			return err
		}
		if err := edit(&b); err != nil {
			return err
		}
		if err := b.validate(s.root); err != nil {
			return err
		}
		return writeJSON(s.boardPath(), &b)
	})
	return b, err
}

// SetResourceMinMemory merges changes into resource_min_memory_gb in
// board.json. An entry of 0 removes that resource, and the key goes with the
// last one. Every other key keeps its value and place, including ones that
// marshaling Board would drop, such as an explicit zero. A board.json that
// doesn't load is refused and left as it is.
func (s *Store) SetResourceMinMemory(changes map[string]float64) error {
	if err := ValidateResourceMinMemory(changes); err != nil {
		return err
	}
	return s.locked(func() error {
		b, err := s.Board()
		if err != nil {
			return err
		}
		limits := maps.Clone(b.ResourceMinMemoryGB)
		if limits == nil {
			limits = map[string]float64{}
		}
		for resource, gb := range changes {
			if gb == 0 {
				delete(limits, resource)
			} else {
				limits[resource] = gb
			}
		}
		data, err := os.ReadFile(s.boardPath())
		if err != nil {
			return err
		}
		var value any
		if len(limits) > 0 {
			value = limits
		}
		if data, err = replaceKey(data, "resource_min_memory_gb", value); err != nil {
			return fmt.Errorf("board.json: %w", err)
		}
		return writeFile(s.boardPath(), data)
	})
}

// replaceKey returns the JSON object data, indented, with key set to value,
// or without key when value is nil. It matches key ignoring case, as decoding
// into a struct does, and leaves the other members' values and order alone.
func replaceKey(data []byte, key string, value any) ([]byte, error) {
	var encoded []byte
	if value != nil {
		var err error
		if encoded, err = json.Marshal(value); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	out.WriteByte('{')
	add := func(name string, v []byte) error {
		k, err := json.Marshal(name)
		if err != nil {
			return err
		}
		if out.Len() > 1 {
			out.WriteByte(',')
		}
		out.Write(k)
		out.WriteByte(':')
		out.Write(v)
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("unexpected %v", tok)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if strings.EqualFold(name, key) {
			if encoded == nil {
				continue
			}
			name, v, encoded = key, encoded, nil
		}
		if err := add(name, v); err != nil {
			return nil, err
		}
	}
	if encoded != nil {
		if err := add(key, encoded); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	var indented bytes.Buffer
	if err := json.Indent(&indented, out.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	indented.WriteByte('\n')
	return indented.Bytes(), nil
}

// changes lists the history events between two versions of a ticket.
func changes(a, b *Ticket, actor string, at time.Time) []Event {
	var ev []Event
	if a.Column != b.Column {
		ev = append(ev, Event{At: at, Actor: actor, Kind: EventMoved, From: a.Column, To: b.Column})
	}
	if !a.Archived && b.Archived {
		ev = append(ev, Event{At: at, Actor: actor, Kind: EventArchived})
	}
	if !a.Waiting() && b.Waiting() {
		ev = append(ev, Event{At: at, Actor: actor, Kind: EventAsked})
	}
	if a.Waiting() && b.NeedsUser != nil && b.NeedsUser.Answer != "" {
		ev = append(ev, Event{At: at, Actor: actor, Kind: EventAnswered, To: b.NeedsUser.Answer})
	}
	return ev
}

// ErrUntriaged is returned when an actor other than the user (or the
// director acting on the user's answered question) tries to move a ticket
// out of Untriaged.
var ErrUntriaged = errors.New("only the user (or the director acting on the user's answer) may move a ticket out of Untriaged")

func mayLeaveUntriaged(b *Board, t *Ticket, actor string) bool {
	if !b.IsAgentActorOn(actor) {
		return true
	}
	// The server's own sync writes carry tickets between mirrors.
	if strings.EqualFold(strings.TrimSpace(actor), "kanban") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(actor), "director") && b.AnsweredByUser(t) {
		return true
	}
	return false
}

// Move puts a ticket in column, just above the ticket before, or at the
// bottom when before is "".
func (s *Store) Move(sl, column, before, actor string) (Ticket, error) {
	// The ranks are read outside Update's lock but used inside it; a rank
	// that lands between two tickets moved meanwhile only reorders, it never
	// loses a ticket.
	b, err := s.Board()
	if err != nil {
		return Ticket{}, err
	}
	rank, err := s.rankFor(&b, sl, column, before)
	if err != nil {
		return Ticket{}, err
	}
	return s.Update(sl, actor, func(t *Ticket) error {
		t.Column = column
		t.Rank = rank
		return nil
	})
}

// SetLabels replaces a ticket's labels (normalized by NormalizeLabels).
func (s *Store) SetLabels(sl string, labels []string, actor string) (Ticket, error) {
	return s.Update(sl, actor, func(t *Ticket) error {
		t.Labels = labels
		return nil
	})
}

// SetDifficulty records an estimate: S, M or L.
func (s *Store) SetDifficulty(sl, difficulty, actor string) (Ticket, error) {
	d, err := ParseDifficulty(difficulty)
	if err != nil {
		return Ticket{}, err
	}
	return s.Update(sl, actor, func(t *Ticket) error {
		t.Difficulty = d
		return nil
	})
}

// ErrEditForbidden is returned when a worker tries to edit a ticket's text or
// metadata in place instead of leaving a note.
var ErrEditForbidden = errors.New("only the director or the user may edit a ticket (workers use notes)")

// TicketEdit holds the fields Edit replaces when non-nil.
type TicketEdit struct {
	Title      *string
	Body       *string
	Lane       *string
	Difficulty *string
}

// Edit corrects selected fields of an existing ticket in place, keeping its
// slug, notes and attachments, and records who edited in its history.
func (s *Store) Edit(sl string, e TicketEdit, actor string) (Ticket, error) {
	if strings.EqualFold(strings.TrimSpace(actor), "worker") {
		return Ticket{}, ErrEditForbidden
	}
	return s.Update(sl, actor, func(t *Ticket) error {
		var changed []string
		if e.Title != nil {
			title := strings.TrimSpace(*e.Title)
			if title == "" {
				return errors.New("title is empty")
			}
			if title != t.Title {
				t.Title = title
				changed = append(changed, "title")
			}
		}
		if e.Body != nil {
			if *e.Body != t.Body {
				t.Body = *e.Body
				changed = append(changed, "body")
			}
		}
		if e.Lane != nil {
			if *e.Lane != t.Lane {
				t.Lane = *e.Lane
				changed = append(changed, "lane")
			}
		}
		if e.Difficulty != nil {
			d, err := ParseDifficulty(*e.Difficulty)
			if err != nil {
				return err
			}
			t.Difficulty = d
		}
		if len(changed) > 0 {
			// Record here rather than in changes() so Put/filesync writes do not
			// synthesize duplicate edited events.
			t.History = append(t.History, Event{
				At:    s.stamp(),
				Actor: actor,
				Kind:  EventEdited,
				To:    strings.Join(changed, ", "),
			})
		}
		return nil
	})
}

// Rehome moves every ticket file whose column is one of from, and no longer
// on the board, to the bottom of column to, recording the move in its
// history. It is for tickets left behind when a column is taken out of
// board.json: until then they fail to validate. It returns the slugs moved.
func (s *Store) Rehome(from []string, to, actor string) ([]string, error) {
	var moved []string
	err := s.locked(func() error {
		b, err := s.Board()
		if err != nil {
			return err
		}
		if !slices.Contains(b.Columns, to) {
			return fmt.Errorf("column %q is not one of %q", to, b.Columns)
		}
		entries, err := os.ReadDir(s.ticketDir())
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rank := s.bottomRank(to)
		now := s.stamp()
		for _, e := range entries {
			sl, ok := slugOf(e.Name())
			if !ok || e.IsDir() {
				continue
			}
			path, err := s.ticketPath(sl)
			if err != nil {
				continue
			}
			var t Ticket
			if err := readJSON(path, &t); err != nil {
				continue // broken for another reason; List reports it
			}
			if !slices.Contains(from, t.Column) || slices.Contains(b.Columns, t.Column) {
				continue
			}
			t.Slug = sl
			t.History = append(t.History, Event{At: now, Actor: actor, Kind: EventMoved, From: t.Column, To: to})
			t.Column, t.Updated = to, now
			if !t.Archived {
				t.Rank = rank
				rank++
			}
			if err := t.validate(&b); err != nil {
				continue // still broken for another reason
			}
			if err := writeJSON(path, &t); err != nil {
				return err
			}
			moved = append(moved, sl)
		}
		return nil
	})
	return moved, err
}

// AddNote appends a note to a ticket.
func (s *Store) AddNote(sl string, n Note) (Ticket, error) {
	return s.Update(sl, n.Author, func(t *Ticket) error {
		if strings.TrimSpace(n.Text) == "" {
			return errors.New("note is empty")
		}
		n.At = s.stamp()
		t.Notes = append(t.Notes, n)
		return nil
	})
}

// Attach records a file kept outside the board (a still, a log) on a ticket.
// Attaching a path again replaces its entry; so does attaching a new copy of
// the same source file. Notes pinned to a replaced entry follow it.
func (s *Store) Attach(sl string, a Attachment, actor string) (Ticket, error) {
	return s.Update(sl, actor, func(t *Ticket) error {
		if strings.TrimSpace(a.Path) == "" {
			return errors.New("attachment has no path")
		}
		if a.Source == a.Path {
			a.Source = ""
		}
		a.Added = s.stamp()
		for i := range t.Attachments {
			old := t.Attachments[i]
			if old.Path == a.Path || (a.Source != "" && (old.Source == a.Source || old.Path == a.Source)) {
				t.Attachments[i] = a
				repointNotes(t, old.Path, a.Path)
				return nil
			}
		}
		t.Attachments = append(t.Attachments, a)
		return nil
	})
}

// Repoint moves a ticket's attachment at path from to the file at path to,
// keeping its caption and group, and moves the notes pinned to it. The
// original path is kept as the attachment's source.
func (s *Store) Repoint(sl, from, to, actor string) (Ticket, error) {
	return s.Update(sl, actor, func(t *Ticket) error {
		if strings.TrimSpace(to) == "" {
			return errors.New("attachment has no path")
		}
		for i := range t.Attachments {
			a := &t.Attachments[i]
			if a.Path != from {
				continue
			}
			if a.Source == "" {
				a.Source = from
			}
			a.Path = to
			repointNotes(t, from, to)
			t.History = append(t.History, Event{At: s.stamp(), Actor: actor, Kind: EventRepointed, From: from, To: to})
			return nil
		}
		return fmt.Errorf("%s has no attachment %s", sl, from)
	})
}

// Detach removes a ticket's attachment n (counted from 0, as files show and
// the API serves them) and records it in the history. The file itself is
// left alone; notes pinned to it stay, as text.
func (s *Store) Detach(sl string, n int, actor string) (Ticket, error) {
	t, _, err := s.DetachAttachment(sl, n, actor)
	return t, err
}

// ErrNoAttachment is returned for an attachment index a ticket doesn't have.
var ErrNoAttachment = errors.New("no such attachment")

// DetachAttachment is Detach that also returns the attachment it removed, so
// a caller can clean up the file it named.
func (s *Store) DetachAttachment(sl string, n int, actor string) (Ticket, Attachment, error) {
	var removed Attachment
	t, err := s.Update(sl, actor, func(t *Ticket) error {
		if n < 0 || n >= len(t.Attachments) {
			return fmt.Errorf("%w: %s has no attachment %d (it has %d)", ErrNoAttachment, sl, n, len(t.Attachments))
		}
		removed = t.Attachments[n]
		t.Attachments = slices.Delete(t.Attachments, n, n+1)
		t.History = append(t.History, Event{At: s.stamp(), Actor: actor, Kind: EventDetached, From: removed.Path})
		return nil
	})
	if err != nil {
		return t, Attachment{}, err
	}
	return t, removed, nil
}

func repointNotes(t *Ticket, from, to string) {
	if from == to {
		return
	}
	for i := range t.Notes {
		if t.Notes[i].On == from {
			t.Notes[i].On = to
		}
	}
}

// Ask puts a question to the user on a ticket.
func (s *Store) Ask(sl, question string, options []string, actor string) (Ticket, error) {
	return s.Update(sl, actor, func(t *Ticket) error {
		t.NeedsUser = &Question{Question: question, Options: options, Asked: s.stamp()}
		return nil
	})
}

// Answer records the user's answer to a ticket's open question.
func (s *Store) Answer(sl, answer, actor string) (Ticket, error) {
	return s.Update(sl, actor, func(t *Ticket) error {
		if !t.Waiting() {
			return errors.New("no open question")
		}
		if strings.TrimSpace(answer) == "" {
			return errors.New("answer is empty")
		}
		t.NeedsUser.Answer = answer
		return nil
	})
}

// Dismiss closes a ticket's open question without an answer, for the user. It
// returns the question that was closed.
func (s *Store) Dismiss(sl, reason, actor string) (Ticket, Question, error) {
	return s.closeQuestion(sl, EventDismissed, reason, actor)
}

// Withdraw is Dismiss for whoever takes a question back because it was settled
// some other way.
func (s *Store) Withdraw(sl, reason, actor string) (Ticket, Question, error) {
	return s.closeQuestion(sl, EventWithdrawn, reason, actor)
}

// closeQuestion removes the question and keeps its text in the history. It adds
// no key to the file: older servers refuse a ticket with one they don't know.
func (s *Store) closeQuestion(sl, kind, reason, actor string) (Ticket, Question, error) {
	var closed Question
	t, err := s.Update(sl, actor, func(t *Ticket) error {
		if !t.Waiting() {
			return errors.New("no open question")
		}
		closed = *t.NeedsUser
		t.NeedsUser = nil
		t.History = append(t.History, Event{
			At: s.stamp(), Actor: actor, Kind: kind, From: closed.Question, To: strings.TrimSpace(reason),
		})
		return nil
	})
	return t, closed, err
}

func (s *Store) read(b *Board, sl string) (Ticket, error) {
	path, err := s.ticketPath(sl)
	if err != nil {
		return Ticket{}, err
	}
	t, err := parseTicket(path, sl)
	if err != nil {
		return t, err
	}
	if err := t.validate(b); err != nil {
		return t, err
	}
	return t, nil
}

func (s *Store) freeSlug(base string) (string, error) {
	if !ValidSlug(base) {
		base = "ticket"
	}
	sl := base
	for i := 2; ; i++ {
		path, err := s.ticketPath(sl)
		if err != nil {
			return "", err
		}
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return sl, nil
		}
		sl = base + "-" + strconv.Itoa(i)
	}
}

// columnRanks lists the ranks in a column, other than skip's, in order.
func (s *Store) columnRanks(column, skip string) ([]Ticket, error) {
	all, _, err := s.List(false)
	if err != nil {
		return nil, err
	}
	var col []Ticket
	for _, t := range all {
		if t.Column == column && t.Slug != skip {
			col = append(col, t)
		}
	}
	return col, nil
}

func (s *Store) bottomRank(column string) float64 {
	col, err := s.columnRanks(column, "")
	if err != nil || len(col) == 0 {
		return 1
	}
	return col[len(col)-1].Rank + 1
}

func (s *Store) rankFor(b *Board, sl, column, before string) (float64, error) {
	if !slices.Contains(b.Columns, column) {
		return 0, fmt.Errorf("column %q is not one of %q", column, b.Columns)
	}
	col, err := s.columnRanks(column, sl)
	if err != nil {
		return 0, err
	}
	if before == "" {
		if len(col) == 0 {
			return 1, nil
		}
		return col[len(col)-1].Rank + 1, nil
	}
	i := slices.IndexFunc(col, func(t Ticket) bool { return t.Slug == before })
	if i < 0 {
		return 0, fmt.Errorf("%s is not in %s", before, column)
	}
	if i == 0 {
		return col[0].Rank - 1, nil
	}
	return (col[i-1].Rank + col[i].Rank) / 2, nil
}

func sortTickets(b *Board, ts []Ticket) {
	col := map[string]int{}
	for i, c := range b.Columns {
		col[c] = i
	}
	slices.SortStableFunc(ts, func(x, y Ticket) int {
		if c := col[x.Column] - col[y.Column]; c != 0 {
			return c
		}
		switch {
		case x.Rank < y.Rank:
			return -1
		case x.Rank > y.Rank:
			return 1
		}
		return strings.Compare(x.Slug, y.Slug)
	})
}

// stamp is now to the second: finer times only make noisier diffs.
func (s *Store) stamp() time.Time { return s.now().UTC().Truncate(time.Second) }

// locked runs fn holding an exclusive flock on .board/.lock, which other
// processes (the CLI, another server) take too.
func (s *Store) locked(fn func() error) error {
	f, err := os.OpenFile(s.lockPath(), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockFile(f); err != nil {
		return err
	}
	defer unlockFile(f)
	return fn()
}

// Lockable takes and releases the board's lock, to learn before an edit
// whether this process can write the board at all: a sandbox that sees
// .board/ read-only fails here.
func (s *Store) Lockable() error {
	return s.locked(func() error { return nil })
}

// tmpPrefix marks a write in progress; readers and the watcher skip it.
const tmpPrefix = ".tmp-"

func slugOf(name string) (string, bool) {
	if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
		return "", false
	}
	sl := strings.TrimSuffix(name, ".json")
	if !ValidSlug(sl) {
		return "", false
	}
	return sl, true
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("parse: %w", err)
	}
	return nil
}

// writeJSON writes v indented, with a final newline, through a temporary file
// renamed into place so a reader never sees half a file.
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}

// writeFile writes data through a temporary file renamed into place.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), tmpPrefix+"*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
