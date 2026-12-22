package board

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
)

// parsedTickets caches each ticket file's parsed JSON keyed by its path and
// the stat stamp it was parsed from (size, mtime and identity such as inode).
// The store itself is opened per request, so this lives at package level to
// make unchanged files free on the next list. A cached ticket is still
// validated against the current board on every list, so board.json edits
// take effect at once.
// See REGRESSIONS.md: "Ticket listing must not reparse unchanged files".
var parsedTickets struct {
	sync.Mutex
	entries map[string]*parsedTicketFile
}

// maxParsedTickets bounds the cache; crossing it drops the lot rather than
// tracking recency for what is only a stat-checked speedup.
const maxParsedTickets = 20000

type parsedTicketFile struct {
	info   os.FileInfo
	ticket Ticket
	err    error
}

func sameTicketStamp(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

// parseTicket reads and validates only the JSON shape of one ticket file;
// validation against a board happens in the caller so it follows board.json.
func parseTicket(path, sl string) (Ticket, error) {
	var t Ticket
	if err := readJSON(path, &t); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return t, fmt.Errorf("%s: %w", sl, ErrNotFound)
		}
		return t, err
	}
	t.Slug = sl
	t.deriveReporter()
	t.deriveDifficulty()
	return t, nil
}

// cloneTicket copies a ticket's slices and pointers so a caller of List may
// not mutate a cached entry through shared backing arrays. Published cache
// entries are immutable.
func cloneTicket(t Ticket) Ticket {
	c := t
	c.Labels = slices.Clone(t.Labels)
	c.Attachments = slices.Clone(t.Attachments)
	c.History = slices.Clone(t.History)
	c.Notes = slices.Clone(t.Notes)
	for i := range c.Notes {
		if x := c.Notes[i].X; x != nil {
			v := *x
			c.Notes[i].X = &v
		}
		if y := c.Notes[i].Y; y != nil {
			v := *y
			c.Notes[i].Y = &v
		}
	}
	if t.NeedsUser != nil {
		q := *t.NeedsUser
		q.Options = slices.Clone(t.NeedsUser.Options)
		c.NeedsUser = &q
	}
	return c
}

// cachedTicket returns the parsed ticket at path unless its stat stamp
// changed since it was last read. The returned value owns its slices.
func cachedTicket(path, sl string, info os.FileInfo) (Ticket, error) {
	parsedTickets.Lock()
	if e := parsedTickets.entries[path]; e != nil && sameTicketStamp(e.info, info) {
		t, err := e.ticket, e.err
		parsedTickets.Unlock()
		return cloneTicket(t), err
	}
	parsedTickets.Unlock()

	t, err := parseTicket(path, sl)
	parsedTickets.Lock()
	if parsedTickets.entries == nil {
		parsedTickets.entries = map[string]*parsedTicketFile{}
	} else if len(parsedTickets.entries) >= maxParsedTickets {
		clear(parsedTickets.entries)
	}
	parsedTickets.entries[path] = &parsedTicketFile{info: info, ticket: t, err: err}
	parsedTickets.Unlock()
	return cloneTicket(t), err
}

// Summary returns the ticket without its long fields (body, notes and
// history) for callers that only need a listing row. The zero values omit
// them from JSON because those fields are omitempty.
func (t *Ticket) Summary() Ticket {
	c := *t
	c.Body = ""
	c.Notes = nil
	c.History = nil
	return c
}
