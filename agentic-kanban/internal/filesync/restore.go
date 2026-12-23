package filesync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// Ensure restores any missing .board/ mirror for b from the database: a
// missing board.json is rebuilt from the board's columns, and a missing
// tickets directory is recreated with every database ticket written back.
// Existing files are left alone.
func Ensure(ctx context.Context, d *db.Store, b *db.Board) error {
	root := Root(b)
	if root == "" {
		return nil
	}
	store, rebuiltTickets, err := ensureMirror(ctx, d, b, root, nil)
	if err != nil {
		return err
	}
	if rebuiltTickets {
		return writeAllTickets(ctx, d, store, b.ID)
	}
	return nil
}

// ensureMirror writes the parts of the mirror that are missing under root.
// it returns the reopened store and whether tickets/ was absent and so every
// database ticket needs writing back. Existing board.json, tickets and ticket
// files are never removed or overwritten here.
func ensureMirror(ctx context.Context, d *db.Store, b *db.Board, root string, known *board.Board) (*board.Store, bool, error) {
	fi, err := os.Stat(root)
	if err != nil {
		return nil, false, err
	}
	if !fi.IsDir() {
		return nil, false, fmt.Errorf("%s is not a directory", root)
	}
	boardMissing, ticketsMissing, err := missingParts(root)
	if err != nil {
		return nil, false, err
	}
	if boardMissing {
		cols, err := d.ListColumns(ctx, b.ID)
		if err != nil {
			return nil, false, err
		}
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			names = append(names, c.Name)
		}
		bb := board.Board{Name: b.Name, Columns: names}
		if known != nil {
			bb.Lanes = slices.Clone(known.Lanes)
			bb.AutoColumns = known.AutoColumns
			bb.ColumnSort = make(map[string]string)
			for col, mode := range known.ColumnSort {
				if slices.Contains(names, col) {
					bb.ColumnSort[col] = mode
				}
			}
			if len(bb.ColumnSort) == 0 {
				bb.ColumnSort = nil
			}
			bb.Director = known.Director
			bb.ResourceMinMemoryGB = maps.Clone(known.ResourceMinMemoryGB)
			bb.Clearable = slices.Clone(known.Clearable)
		} else {
			bb.Lanes = lanesFromTickets(root)
		}
		_, err = board.Init(root, bb)
		if err != nil && bb.Director != nil {
			// A known director may name brief files that went with the deleted
			// directory; keep its budgets and conventions, dropping only staff.
			d := *bb.Director
			d.Staff = nil
			bb.Director = &d
			_, err = board.Init(root, bb)
		}
		if err != nil {
			bb.Director = nil
			_, err = board.Init(root, bb)
		}
		if err != nil {
			// Even recovered lanes may be stale; columns and name come from
			// the database and are enough to restore the mirror.
			bb.Lanes = nil
			if _, err := board.Init(root, bb); err != nil {
				return nil, false, fmt.Errorf("restore %s: %w", filepath.Join(root, board.Dir), err)
			}
		}
	} else if ticketsMissing {
		if err := os.MkdirAll(filepath.Join(root, board.Dir, "tickets"), 0o755); err != nil {
			return nil, false, err
		}
	}
	store, err := board.Open(root)
	if err != nil {
		return nil, false, err
	}
	return store, ticketsMissing, nil
}

func missingParts(root string) (boardMissing, ticketsMissing bool, err error) {
	for _, p := range []struct {
		path string
		dst  *bool
	}{
		{filepath.Join(root, board.Dir, "board.json"), &boardMissing},
		{filepath.Join(root, board.Dir, "tickets"), &ticketsMissing},
	} {
		if _, statErr := os.Stat(p.path); statErr != nil {
			if errors.Is(statErr, fs.ErrNotExist) {
				*p.dst = true
				continue
			}
			return false, false, statErr
		}
	}
	return boardMissing, ticketsMissing, nil
}

// lanesFromTickets recovers lane names from surviving ticket files when
// board.json is gone and there is no in-memory copy of the board.
func lanesFromTickets(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, board.Dir, "tickets"))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var lanes []string
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, board.Dir, "tickets", e.Name()))
		if err != nil {
			continue
		}
		var t struct {
			Lane string `json:"lane"`
		}
		if json.Unmarshal(data, &t) != nil || t.Lane == "" || seen[t.Lane] {
			continue
		}
		seen[t.Lane] = true
		lanes = append(lanes, t.Lane)
	}
	return lanes
}

// writeAllTickets writes every database ticket to the board's files, keeping
// notes and history already in an existing file.
func writeAllTickets(ctx context.Context, d *db.Store, fs *board.Store, boardID int64) error {
	cols, err := d.ListColumns(ctx, boardID)
	if err != nil {
		return err
	}
	colName := make(map[int64]string, len(cols))
	for _, c := range cols {
		colName[c.ID] = c.Name
	}
	write := func(t db.Ticket) error {
		actor := Actor
		if strings.TrimSpace(t.Reporter) != "" {
			actor = t.Reporter
		}
		estimates := estimateEvents(ctx, d, t.ID)
		_, err := fs.Put(t.Slug, actor, func(ft *board.Ticket, created bool) error {
			ft.Title, ft.Body = t.Title, t.Body
			ft.Column = colName[t.ColumnID]
			ft.Archived = t.ArchivedAt != nil
			ft.Labels = slices.Clone(t.Labels)
			ft.Reporter = t.Reporter
			if created {
				ft.Created = time.Unix(t.CreatedAt, 0).UTC()
				ft.Rank = float64(t.Position)
				ft.History = append(ft.History, estimates...)
				if ft.Archived && t.ArchivedAt != nil {
					ft.History = append(ft.History, board.Event{
						At: time.Unix(*t.ArchivedAt, 0).UTC(), Actor: Actor, Kind: board.EventArchived,
					})
				}
			}
			return nil
		})
		return err
	}
	active, err := d.ListTickets(ctx, boardID)
	if err != nil {
		return err
	}
	for _, t := range active {
		if err := write(t); err != nil {
			return err
		}
	}
	archived, err := d.ListArchivedTickets(ctx, boardID)
	if err != nil {
		return err
	}
	for _, t := range archived {
		if err := write(t); err != nil {
			return err
		}
	}
	return nil
}
