package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jmelahman/kanban/internal/client"
)

// boardLabel returns "Name (slug)" for the board the ticket form header
// names, so the user can tell an inferred board was the right one before
// typing anything.
func boardLabel(ctx context.Context, url, ident string) (string, error) {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return "", err
	}
	raw, err := c.GetBoard(ctx, id)
	if err != nil {
		return "", err
	}
	var b struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return "", fmt.Errorf("decode board: %w", err)
	}
	return formatBoardLabel(b.Name, b.Slug), nil
}

// ticketArg resolves the optional ticket id every `kanban ticket`
// subcommand accepts: the explicit argument when given, otherwise the
// ticket the user picks out of the board's list.
func ticketArg(ctx context.Context, url string, args []string, boardIdent string, action pickerAction) (int64, error) {
	if len(args) > 0 {
		return parseInt64(args[0], "ticket id")
	}
	return pickTicket(ctx, url, boardIdent, action, false)
}

// ticketArgs is ticketArg for subcommands that act on several tickets: every
// positional id, otherwise the tickets marked (or the one highlighted) in a
// multi-select picker over the board's tickets (its archived ones when
// archived is set).
func ticketArgs(ctx context.Context, url string, args []string, boardIdent string, action pickerAction, archived bool) ([]int64, error) {
	if len(args) == 0 {
		items, err := pickTicketItems(ctx, url, boardIdent, action, archived, pickerPlain, true)
		if err != nil {
			return nil, err
		}
		ids := make([]int64, len(items))
		for i, it := range items {
			ids[i] = it.ID
		}
		return ids, nil
	}
	ids := make([]int64, len(args))
	for i, a := range args {
		id, err := parseInt64(a, "ticket id")
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

// pickTicket resolves the board (an explicit ident, else the cwd repo),
// lists its tickets, and returns the one the user picks. archived selects
// the board's archived tickets, for the subcommands that only act on those.
// The terminal check comes first so nothing is fetched or drawn for a
// picker that can't be shown.
func pickTicket(ctx context.Context, url, boardIdent string, action pickerAction, archived bool) (int64, error) {
	item, err := pickTicketItem(ctx, url, boardIdent, action, archived, pickerPlain)
	return item.ID, err
}

// pickTicketItem is pickTicket returning the whole picked row. withHarness
// adds the picker's harness row; the item's Harness is then the harness to
// switch the ticket's session to, or "" to leave it as is.
func pickTicketItem(ctx context.Context, url, boardIdent string, action pickerAction, archived bool, extra pickerExtra) (pickerItem, error) {
	items, err := pickTicketItems(ctx, url, boardIdent, action, archived, extra, false)
	if err != nil {
		return pickerItem{}, err
	}
	return items[0], nil
}

// pickerExtra selects the ←/→ row a picker shows under its list, if any.
type pickerExtra int

const (
	pickerPlain        pickerExtra = iota
	pickerWithHarness              // `ticket attach`: the session's harness
	pickerWithStrategy             // `ticket merge`: the merge strategy
)

// pickTicketItems is pickTicketItem returning every picked row; multi lets
// the user mark several with Tab. It always returns at least one item or an
// error. With pickerWithStrategy each item's Strategy is the merge strategy
// picked, or "" when the board leaves nothing to choose between.
func pickTicketItems(ctx context.Context, url, boardIdent string, action pickerAction, archived bool, extra pickerExtra, multi bool) ([]pickerItem, error) {
	if !stdinIsTerminal() {
		return nil, errors.New("a ticket id is required when not running in an interactive terminal")
	}
	ident, err := resolveBoardIdent(ctx, url, boardArgs(boardIdent))
	if err != nil {
		return nil, err
	}
	label, items, strategies, err := loadBoardPicker(ctx, url, ident, archived)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		kind := "open"
		if archived {
			kind = "archived"
		}
		return nil, fmt.Errorf("board %s has no %s tickets", label, kind)
	}
	var opts *harnessOptions
	if extra == pickerWithHarness {
		if opts, err = loadHarnessOptions(ctx, url, ident); err != nil {
			return nil, err
		}
	}
	if extra != pickerWithStrategy {
		strategies = nil
	}
	picked, ok, err := promptTicketPicker(action, label, items, opts, strategies, multi)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("cancelled; no ticket selected")
	}
	return picked, nil
}

// runTicketCreate creates the ticket, prints its summary, and returns the
// new ticket's id so callers can act on it (attach a terminal, etc).
func runTicketCreate(ctx context.Context, url string, out io.Writer, args client.CreateTicketArgs, asJSON bool) (int64, error) {
	raw, err := client.New(url, nil).CreateTicket(ctx, args)
	if err != nil {
		return 0, err
	}
	var tk struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &tk); err != nil {
		return 0, fmt.Errorf("decode ticket: %w", err)
	}
	return tk.ID, printTicketSummary(out, raw, asJSON)
}

func runTicketUpdate(ctx context.Context, url string, out io.Writer, id int64, args client.UpdateTicketArgs, asJSON bool) error {
	raw, err := client.New(url, nil).UpdateTicket(ctx, id, args)
	if err != nil {
		return err
	}
	return printTicketSummary(out, raw, asJSON)
}

func runTicketMove(ctx context.Context, url string, out io.Writer, id int64, args client.MoveTicketArgs) error {
	if err := client.New(url, nil).MoveTicket(ctx, id, args); err != nil {
		return err
	}
	fmt.Fprintf(out, "moved ticket %d to column %d position %d\n", id, args.ColumnID, args.Position)
	return nil
}

// runTicketArchive archives each ticket and, with del, deletes it right
// after. It keeps going past a failed ticket so one bad id doesn't strand
// the rest, and returns every failure joined.
func runTicketArchive(ctx context.Context, url string, out io.Writer, ids []int64, del bool) error {
	c := client.New(url, nil)
	var errs []error
	for _, id := range ids {
		if err := c.ArchiveTicket(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("archive ticket %d: %w", id, err))
			continue
		}
		fmt.Fprintf(out, "archive ticket %d\n", id)
		if !del {
			continue
		}
		if err := c.DeleteTicket(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("delete ticket %d: %w", id, err))
			continue
		}
		fmt.Fprintf(out, "delete ticket %d\n", id)
	}
	return errors.Join(errs...)
}

func runTicketSync(ctx context.Context, url string, out io.Writer, id int64, strategy string) error {
	if err := client.New(url, nil).SyncTicket(ctx, id, strategy); err != nil {
		return err
	}
	fmt.Fprintf(out, "synced ticket %d (%s)\n", id, strategy)
	return nil
}

// runTicketRestart restarts the session working on the ticket, which ends
// its sandbox and starts a new one. A ticket with no session has nothing to
// restart, so that's an error rather than a silent create.
func runTicketRestart(ctx context.Context, url string, out io.Writer, id int64, asJSON bool) error {
	info, err := loadTicketInfo(ctx, url, id)
	if err != nil {
		return err
	}
	if info.Session == nil {
		return fmt.Errorf("ticket %d has no session to restart; start one with `kanban ticket attach %d`", id, id)
	}
	if !asJSON {
		fmt.Fprintf(out, "restarting session #%d...\n", info.Session.ID)
	}
	raw, err := client.New(url, nil).RestartSession(ctx, info.Session.ID)
	if err != nil {
		return err
	}
	return printSessionSummary(out, raw, asJSON)
}

func runTicketMerge(ctx context.Context, url string, out io.Writer, id int64, strategy string) error {
	if err := client.New(url, nil).MergeTicket(ctx, id, strategy); err != nil {
		return err
	}
	// An omitted strategy is resolved server-side from the board config, and
	// the 204 doesn't say which one won — don't invent a name for it.
	if strategy == "" {
		fmt.Fprintf(out, "merged ticket %d\n", id)
		return nil
	}
	fmt.Fprintf(out, "merged ticket %d (%s)\n", id, strategy)
	return nil
}

func runTicketLand(ctx context.Context, c *client.Client, out io.Writer, boardID int64, slug string, args client.LandArgs, asJSON bool) error {
	res, err := c.LandTicket(ctx, boardID, slug, args)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSONOut(out, res)
	}
	shortNew := res.MasterSHA
	if len(shortNew) > 8 {
		shortNew = shortNew[:8]
	}
	shortPrev := res.PreviousSHA
	if len(shortPrev) > 8 {
		shortPrev = shortPrev[:8]
	}
	if res.DryRun {
		fmt.Fprintf(out, "dry-run: would fast-forward %s (%s -> %s) with %d commit(s) from %s:\n",
			res.BaseBranch, shortPrev, shortNew, len(res.Commits), res.Branch)
	} else {
		fmt.Fprintf(out, "landed %s onto %s (%s, %d commit(s)):\n",
			res.Branch, res.BaseBranch, shortNew, len(res.Commits))
	}
	for _, commit := range res.Commits {
		fmt.Fprintf(out, "  %s %s\n", commit.Short, commit.Subject)
	}
	if res.MovedToDone {
		fmt.Fprintf(out, "moved %s to Done\n", slug)
	}
	if res.RemovedWorktree != "" {
		fmt.Fprintf(out, "removed worktree %s\n", res.RemovedWorktree)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(out, "warning: %s\n", w)
	}
	return nil
}
