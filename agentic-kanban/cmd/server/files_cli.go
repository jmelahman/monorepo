package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/attachstore"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/config"
)

// filesOpts are the flags every files subcommand shares.
type filesOpts struct {
	root, actor string
	serverURL   string
	asJSON      bool
}

func (o *filesOpts) open() (*board.Store, error) {
	r, err := findBoardRoot(o.root)
	if err != nil {
		return nil, err
	}
	return board.Open(r)
}

// localBoard opens the local mirror. missing is true when board.json or
// tickets/ is absent, so a read can fall back to the server's database.
func (o *filesOpts) localBoard() (s *board.Store, missing bool, err error) {
	r, err := findBoardRoot(o.root)
	if errors.Is(err, board.ErrNoBoard) {
		return nil, true, err
	}
	if err != nil {
		return nil, false, err
	}
	absent, err := board.Missing(r)
	if err != nil {
		return nil, false, err
	}
	if absent {
		return nil, true, board.ErrNoBoard
	}
	s, err = board.Open(r)
	if errors.Is(err, board.ErrNoBoard) {
		return nil, true, err
	}
	return s, false, err
}

func (o *filesOpts) emit(out io.Writer, v any, text func()) error {
	if o.asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text()
	return nil
}

// editCmd makes a subcommand that changes one ticket and prints it.
func (o *filesOpts) editCmd(use, short string, nargs int, edit func(s *board.Store, args []string) (board.Ticket, error)) *cobra.Command {
	return o.editCmdVia(use, short, nargs, edit, nil, false)
}

// remoteEdit makes an edit through the server, for a sandbox that can't
// write the board's directory, and returns the ticket the server saved. It
// returns false when it can't do this edit.
type remoteEdit func(ctx context.Context, c *client.Client, boardID int64, args []string) (json.RawMessage, bool, error)

// editCmdVia is editCmd with a fallback through the server: when this
// process can't take the board's lock or write its files (a worker's
// sandbox mounts the checkout read-only, and a director's bind of .board/
// is lost when the directory is recreated on the host) and the environment
// names the server and board, remote makes the edit there instead.
// sessionFirst sends a session's edits to the server even when its
// worktree's copy is writable. See REGRESSIONS.md: "A bind of a directory
// git can recreate goes read-only".
func (o *filesOpts) editCmdVia(use, short string, nargs int, edit func(s *board.Store, args []string) (board.Ticket, error), remote remoteEdit, sessionFirst bool) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(nargs),
		RunE: func(cmd *cobra.Command, args []string) error {
			viaServer := func() (bool, error) {
				c, id, ok := o.serverBoard(cmd.Context())
				if !ok {
					return false, nil
				}
				raw, done, err := remote(cmd.Context(), c, id, args)
				if !done || err != nil {
					return done, err
				}
				var t ticketJSON
				if err := json.Unmarshal(raw, &t); err != nil {
					return true, fmt.Errorf("the server's reply: %w", err)
				}
				t.Ticket.Slug = t.Slug
				ts := []ticketJSON{t}
				if o.asJSON {
					o.annotateTickets(cmd.Context(), ts)
				}
				return true, emitTicketValue(cmd.OutOrStdout(), o.asJSON, ts[0])
			}
			// A worker's worktree holds its branch's copy of .board/, which
			// the board never reads: its edits go to the server.
			if remote != nil && sessionFirst && o.root == "" && os.Getenv("KANBAN_SESSION_ID") != "" {
				if done, err := viaServer(); done || err != nil {
					return err
				}
			}
			s, err := o.open()
			if err != nil {
				if remote != nil && errors.Is(err, board.ErrNoBoard) {
					if done, rerr := viaServer(); done || rerr != nil {
						return rerr
					}
				}
				return err
			}
			if remote != nil {
				if err := s.Lockable(); err != nil && readOnly(err) {
					if done, rerr := viaServer(); done || rerr != nil {
						return rerr
					}
				}
			}
			t, err := edit(s, args)
			if err != nil && remote != nil && readOnly(err) {
				if done, rerr := viaServer(); done || rerr != nil {
					return rerr
				}
			}
			if err != nil {
				return err
			}
			ts := []ticketJSON{{Slug: t.Slug, Ticket: t}}
			if o.asJSON {
				o.annotateTickets(cmd.Context(), ts)
			}
			return emitTicketValue(cmd.OutOrStdout(), o.asJSON, ts[0])
		},
	}
}

// readOnly reports whether err is the board directory refusing a write.
func readOnly(err error) bool {
	return errors.Is(err, syscall.EROFS) || errors.Is(err, os.ErrPermission)
}

// serverBoard is the server and the board on it that this command's edits
// may go to. Without --root it is the agent's own board. A --root must be
// the directory of the agent's own board or of one of the project boards a
// repo-root director runs ($KANBAN_PROJECT_BOARDS): the server never takes
// an edit meant for some other board --root picked.
func (o *filesOpts) serverBoard(ctx context.Context) (*client.Client, int64, bool) {
	c, own, ok := sessionServer()
	if !ok || o.root == "" {
		return c, own, ok
	}
	want, err := filepath.Abs(o.root)
	if err != nil {
		return nil, 0, false
	}
	ids := map[int64]bool{own: true}
	for p := range strings.SplitSeq(os.Getenv("KANBAN_PROJECT_BOARDS"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			ids[id] = true
		}
	}
	boards, err := c.ListBoards(ctx)
	if err != nil {
		return nil, 0, false
	}
	for _, b := range boards {
		if ids[b.ID] && b.Kind == "" && b.RepoPath != "" &&
			samePath(filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir)), want) {
			return c, b.ID, true
		}
	}
	return nil, 0, false
}

// configuredServerURL is the server to check for an existing board: --server
// when passed, else $KANBAN_URL or $KANBAN_API_URL. It is empty for a purely
// offline run. Unlike the other files commands, init's lookup does not require
// $KANBAN_BOARD_ID, so a standalone invocation still finds a database board by
// its project root.
func (o *filesOpts) configuredServerURL() string {
	if o.serverURL != "" {
		return o.serverURL
	}
	if v := os.Getenv("KANBAN_URL"); v != "" {
		return v
	}
	return os.Getenv("KANBAN_API_URL")
}

func (o *filesOpts) restrictedBoardIDs() map[int64]bool {
	ids := map[int64]bool{}
	if own, err := strconv.ParseInt(os.Getenv("KANBAN_BOARD_ID"), 10, 64); err == nil && own != 0 {
		ids[own] = true
	}
	for p := range strings.SplitSeq(os.Getenv("KANBAN_PROJECT_BOARDS"), ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil {
			ids[id] = true
		}
	}
	return ids
}

// serverBoardForRoot is the server board whose root is root, among the
// session's own board and project boards when those are configured, or any
// ordinary board for a standalone lookup. It returns an error when a server
// URL is configured but the lookup fails, so callers that must not create an
// empty mirror can fail closed.
func (o *filesOpts) serverBoardForRoot(ctx context.Context, root string) (c *client.Client, id int64, ok bool, err error) {
	base := o.configuredServerURL()
	if base == "" {
		return nil, 0, false, nil
	}
	want, err := filepath.Abs(root)
	if err != nil {
		return nil, 0, false, err
	}
	c = client.New(base, nil)
	ids := o.restrictedBoardIDs()
	var restrict map[int64]bool
	if len(ids) > 0 {
		restrict = ids
	}
	boards, err := c.ListBoards(ctx)
	if err != nil {
		return nil, 0, false, err
	}
	for _, b := range boards {
		if b.Kind != "" || b.RepoPath == "" || (restrict != nil && !restrict[b.ID]) {
			continue
		}
		if samePath(filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir)), want) {
			return c, b.ID, true, nil
		}
	}
	return nil, 0, false, nil
}

// readServerBoard is the server and board for a read fallback when the local
// mirror is missing. It accepts the session's own board, or finds the board by
// the local root when only a server URL is configured.
func (o *filesOpts) readServerBoard(ctx context.Context) (*client.Client, int64, bool, error) {
	if c, id, ok := o.serverBoard(ctx); ok {
		return c, id, true, nil
	}
	root := o.root
	if root == "" {
		if r, err := findBoardRoot(""); err == nil {
			root = r
		} else if dir, err := os.Getwd(); err == nil {
			root = dir
		}
	}
	if root == "" {
		return nil, 0, false, nil
	}
	c, id, ok, err := o.serverBoardForRoot(ctx, root)
	if err != nil {
		return nil, 0, true, err
	}
	return c, id, ok, nil
}

// serverList reads the board's ticket list from the server, which restores a
// missing mirror from the database first. ok is false without a server board.
func (o *filesOpts) serverList(ctx context.Context, all bool) (tickets []ticketJSON, problems []board.Problem, staff []string, ok bool, err error) {
	c, id, ok, err := o.readServerBoard(ctx)
	if !ok || err != nil {
		return nil, nil, nil, ok, err
	}
	raw, err := c.ListFileTickets(ctx, id, all)
	if err != nil {
		return nil, nil, nil, true, err
	}
	var resp struct {
		Tickets  []ticketJSON    `json:"tickets"`
		Problems []board.Problem `json:"problems"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, nil, nil, true, err
	}
	for i := range resp.Tickets {
		resp.Tickets[i].Ticket.Slug = resp.Tickets[i].Slug
	}
	if braw, berr := c.GetBoard(ctx, id); berr == nil {
		var b struct {
			Staff []string `json:"staff"`
		}
		if json.Unmarshal(braw, &b) == nil {
			staff = b.Staff
		}
	}
	return resp.Tickets, resp.Problems, staff, true, nil
}

// sessionServer is the server and board a session runs under, from the
// environment the server gives it.
func sessionServer() (*client.Client, int64, bool) {
	base := os.Getenv("KANBAN_URL")
	if base == "" {
		base = os.Getenv("KANBAN_API_URL")
	}
	id, err := strconv.ParseInt(os.Getenv("KANBAN_BOARD_ID"), 10, 64)
	if base == "" || err != nil || id == 0 {
		return nil, 0, false
	}
	return client.New(base, nil), id, true
}

// filesCmd works on a board kept as files (.board/ in a repo) directly, with
// no server. It is the API agents use: every command takes --json.
func filesCmd() *cobra.Command {
	o := &filesOpts{}
	parent := &cobra.Command{
		Use:   "files",
		Short: "Work on a board kept as JSON files in the repo (.board/), without a server",
		Long: `Work on a board kept as JSON files: .board/board.json and one
.board/tickets/<slug>.json per ticket. The board is found by walking up from the
current directory, or named with --root. Every command prints JSON with --json.
The files may also be edited directly; these commands only make the edits safe
and record them in the ticket's history.`,
	}
	parent.PersistentFlags().StringVar(&o.root, "root", "", "project root holding .board/ (default: search upward from the current directory)")
	parent.PersistentFlags().StringVar(&o.serverURL, "server", "", "server to check for an existing board or restore a missing mirror from (default: $KANBAN_URL or $KANBAN_API_URL)")
	parent.PersistentFlags().StringVar(&o.actor, "as", defaultActor(), "who is making the change, for the history; $KANBAN_ACTOR, else worker in a session, else $USER")
	parent.PersistentFlags().BoolVar(&o.asJSON, "json", false, "print JSON")

	parent.AddCommand(
		o.initCmd(), o.listCmd(), o.showCmd(), o.newCmd(), o.moveCmd(), o.noteCmd(),
		o.askCmd(), o.answerCmd(), o.attachCmd(), o.detachCmd(), o.archiveCmd(), o.watchCmd(),
	)
	// A missing ticket or a refused edit isn't a usage error.
	for _, c := range parent.Commands() {
		c.SilenceUsage = true
	}
	return parent
}

func (o *filesOpts) initCmd() *cobra.Command {
	var name string
	var columns, lanes []string
	c := &cobra.Command{
		Use:   "init",
		Short: "Create .board/ in the current directory (or --root)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r := o.root
			if r == "" {
				r = "."
			}
			// A board already in the server's database is the durable copy:
			// never create an empty mirror here that the next sync would read
			// as deleting every ticket. With a server configured, a failed
			// lookup fails closed instead of guessing there is no board.
			c, id, ok, err := o.serverBoardForRoot(cmd.Context(), r)
			if err != nil {
				return fmt.Errorf("files init: cannot check the server for an existing board: %w", err)
			}
			if ok {
				if _, restoreErr := c.ListFileTickets(cmd.Context(), id, false); restoreErr != nil {
					return fmt.Errorf("files init: restore %s from the existing board: %w", filepath.Join(r, board.Dir), restoreErr)
				}
				return fmt.Errorf("board: %s already exists in the database; its .board/ mirror is restored from it", filepath.Join(r, board.Dir))
			}
			s, err := board.Init(r, board.Board{Name: name, Columns: columns, Lanes: lanes})
			if err != nil {
				return err
			}
			b, err := s.Board()
			if err != nil {
				return err
			}
			return o.emit(cmd.OutOrStdout(), b, func() {
				fmt.Fprintf(cmd.OutOrStdout(), "made %s\n", filepath.Join(r, board.Dir))
			})
		},
	}
	c.Flags().StringVar(&name, "name", "", "board name (required)")
	c.Flags().StringSliceVar(&columns, "columns", []string{"Backlog", "Ready", "Doing", "Review", "Done"}, "columns, left to right")
	c.Flags().StringSliceVar(&lanes, "lanes", nil, "roadmap lanes")
	_ = c.MarkFlagRequired("name")
	return c
}

func (o *filesOpts) listCmd() *cobra.Command {
	var all, inbox bool
	var column, lane, reporter string
	var labels []string
	c := &cobra.Command{
		Use:   "list",
		Short: "List tickets by column and rank, and any broken ticket files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			var staff []string
			emit := func(tsj []ticketJSON, problems []board.Problem) error {
				kept := tsj[:0]
				for _, t := range tsj {
					if listTicketMatches(&t.Ticket, staff, column, lane, reporter, labels, inbox) {
						kept = append(kept, t)
					}
				}
				ts := make([]board.Ticket, len(kept))
				for i := range kept {
					ts[i] = kept[i].Ticket
				}
				return o.emit(out, struct {
					Tickets  []ticketJSON    `json:"tickets"`
					Problems []board.Problem `json:"problems"`
				}{kept, orEmpty(problems)}, func() { printList(out, ts, problems) })
			}
			s, missing, err := o.localBoard()
			if err != nil {
				if !missing {
					return err
				}
				tsj, problems, serverStaff, ok, serr := o.serverList(ctx, all)
				if !ok {
					return err
				}
				if serr != nil {
					return serr
				}
				staff = serverStaff
				return emit(tsj, problems)
			}
			if b, berr := s.Board(); berr == nil && b.Director != nil {
				for _, st := range b.Director.Staff {
					staff = append(staff, st.Name)
				}
			}
			ts, problems, err := s.List(all)
			if err != nil {
				return err
			}
			tsj := toJSON(ts)
			if o.asJSON {
				o.annotateTickets(ctx, tsj)
			}
			return emit(tsj, problems)
		},
	}
	c.Flags().BoolVar(&all, "all", false, "include archived tickets")
	c.Flags().BoolVar(&inbox, "inbox", false, "only tickets waiting on the user's answer")
	c.Flags().StringVar(&column, "column", "", "only this column")
	c.Flags().StringVar(&lane, "lane", "", "only this lane")
	c.Flags().StringSliceVar(&labels, "label", nil, "only tickets carrying all these labels")
	c.Flags().StringVar(&reporter, "reporter", "", "only tickets reported by user, agent, or an actor name")
	return c
}

// listTicketMatches applies files list's column, lane, label, reporter and
// inbox filters.
func listTicketMatches(t *board.Ticket, staff []string, column, lane, reporter string, labels []string, inbox bool) bool {
	if column != "" && !strings.EqualFold(strings.TrimSpace(t.Column), strings.TrimSpace(column)) {
		return false
	}
	if lane != "" && t.Lane != lane {
		return false
	}
	if inbox && !t.Waiting() {
		return false
	}
	if !board.ReporterMatches(t.Reporter, reporter, staff...) {
		return false
	}
	for _, want := range labels {
		want = strings.TrimSpace(want)
		if want == "" {
			continue
		}
		if !slices.ContainsFunc(t.Labels, func(have string) bool { return strings.EqualFold(have, want) }) {
			return false
		}
	}
	return true
}

func printList(out io.Writer, ts []board.Ticket, problems []board.Problem) {
	for _, t := range ts {
		flag := ""
		if t.Waiting() {
			flag = "  [needs you]"
		}
		fmt.Fprintf(out, "%-8s %-40s %s%s\n", t.Column, t.Slug, t.Title, flag)
	}
	for _, p := range problems {
		fmt.Fprintf(out, "BROKEN   %-40s %s\n", p.Slug, p.Err)
	}
}

func (o *filesOpts) showCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show SLUG",
		Short: "Print one ticket",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			s, missing, err := o.localBoard()
			if err == nil {
				t, err := s.Get(args[0])
				if err != nil {
					return err
				}
				ts := []ticketJSON{{Slug: t.Slug, Ticket: t}}
				if o.asJSON {
					o.annotateTickets(ctx, ts)
				}
				return emitTicketValue(cmd.OutOrStdout(), o.asJSON, ts[0])
			}
			if !missing {
				return err
			}
			c, id, ok, lookupErr := o.readServerBoard(ctx)
			if !ok {
				if lookupErr != nil {
					return lookupErr
				}
				return err
			}
			if lookupErr != nil {
				return lookupErr
			}
			raw, err := c.GetFileTicket(ctx, id, args[0])
			if err != nil {
				return err
			}
			var tj ticketJSON
			if err := json.Unmarshal(raw, &tj); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			tj.Ticket.Slug = tj.Slug
			return emitTicketValue(cmd.OutOrStdout(), o.asJSON, tj)
		},
	}
}

func (o *filesOpts) newCmd() *cobra.Command {
	var column, lane, body, parent string
	var labels []string
	c := o.editCmdVia("new TITLE", "Add a ticket; its slug is made from the title", 1, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Create(board.Ticket{
			Title: args[0], Column: column, Lane: lane, Body: body, Labels: labels, Parent: parent,
		}, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.CreateFileTicket(ctx, id, client.FileTicket{
			Title: args[0], Column: column, Lane: lane, Body: body, Labels: labels, Parent: parent, As: o.actor,
		})
		return raw, true, err
	}, false)
	c.Flags().StringVar(&column, "column", "", "column (default: Untriaged for agents when present, else the first non-Untriaged/first column)")
	c.Flags().StringVar(&lane, "lane", "", "roadmap lane")
	c.Flags().StringVar(&body, "body", "", "markdown body")
	c.Flags().StringVar(&parent, "parent", "", "slug of the ticket this was split from")
	c.Flags().StringSliceVar(&labels, "label", nil, "labels")
	return c
}

func (o *filesOpts) moveCmd() *cobra.Command {
	var before string
	c := o.editCmdVia("move SLUG COLUMN", "Move a ticket to a column, at the bottom or above --before", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Move(args[0], args[1], before, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.MoveFileTicket(ctx, id, args[0], args[1], before, o.actor)
		return raw, true, err
	}, false)
	c.Flags().StringVar(&before, "before", "", "put it above this ticket")
	return c
}

// Offline boards lack session metadata. Only infer a branch when the ticket
// slug identifies one local tip unambiguously.
func localReviewTip(root, slug string) string {
	if !board.ValidSlug(slug) {
		return ""
	}
	out, err := gitReviewOutput(root, "for-each-ref", "--format=%(objectname)", "refs/heads/**/"+slug)
	if tips := strings.Fields(out); err == nil && len(tips) == 1 {
		return tips[0]
	}
	return ""
}

func (o *filesOpts) noteCmd() *cobra.Command {
	var on, at string
	c := o.editCmdVia("note SLUG TEXT", "Add a note, optionally pinned to a point on an attachment (--on FILE --at X,Y)", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		n := board.Note{Author: o.actor, Text: args[1], On: on}
		if at != "" {
			x, y, err := parsePoint(at)
			if err != nil {
				return board.Ticket{}, err
			}
			n.X, n.Y = &x, &y
		}
		actor := os.Getenv("KANBAN_ACTOR")
		if board.IsDirectorReview(n) && os.Getenv("KANBAN_SESSION_ID") == "" && (actor == "" || actor == n.Author) {
			n.ReviewedSHA = localReviewTip(s.Root(), args[0])
		}
		return s.AddNote(args[0], n)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		n := client.FileNote{Text: args[1], As: o.actor, On: on}
		if at != "" {
			x, y, err := parsePoint(at)
			if err != nil {
				return nil, true, err
			}
			n.X, n.Y = &x, &y
		}
		raw, err := c.AddFileNote(ctx, id, args[0], n)
		return raw, true, err
	}, true)
	c.Flags().StringVar(&on, "on", "", "the attachment the note is about")
	c.Flags().StringVar(&at, "at", "", "point on it, as X,Y in 0..1")
	return c
}

func (o *filesOpts) askCmd() *cobra.Command {
	var options []string
	c := o.editCmdVia("ask SLUG QUESTION", "Put a decision to the user; the ticket shows in their inbox until answered", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Ask(args[0], args[1], options, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.AskFileQuestion(ctx, id, args[0], args[1], options, o.actor)
		return raw, true, err
	}, false)
	c.Flags().StringArrayVar(&options, "option", nil, "an answer to offer (repeatable)")
	return c
}

func (o *filesOpts) answerCmd() *cobra.Command {
	return o.editCmdVia("answer SLUG ANSWER", "Answer a ticket's open question", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Answer(args[0], args[1], o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.AnswerQuestion(ctx, id, args[0], args[1], o.actor)
		return raw, true, err
	}, true)
}

func (o *filesOpts) attachCmd() *cobra.Command {
	var kind, caption, group string
	c := o.editCmdVia("attach SLUG PATH", "Point a ticket at a file kept outside git, such as a build's still", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		path, err := filepath.Abs(args[1])
		if err != nil {
			return board.Ticket{}, err
		}
		if _, err := os.Stat(path); err != nil {
			return board.Ticket{}, err
		}
		// The board's files are writable here, so this is the host: keep the
		// copy in the data dir as the server would.
		// See REGRESSIONS.md: "Ticket attachments must not live in a worktree".
		if err := s.Lockable(); err != nil {
			return board.Ticket{}, err
		}
		kept, err := localAttachments().Keep(o.attachmentBoardKey(context.Background(), s), args[0], path)
		if err != nil {
			return board.Ticket{}, fmt.Errorf("keep %s: %w", path, err)
		}
		a := board.Attachment{Path: kept, Kind: kind, Caption: caption, Group: group}
		if kept != path {
			a.Source = path
		}
		return s.Attach(args[0], a, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		path, err := filepath.Abs(args[1])
		if err != nil {
			return nil, true, err
		}
		raw, err := c.AttachFile(ctx, id, args[0], client.FileAttachment{Path: path, Kind: kind, Caption: caption, Group: group, As: o.actor})
		if err != nil && missingRoute(err) {
			return nil, false, nil // an older server: attach locally
		}
		return raw, true, err
	}, true)
	c.Long = `Point a ticket at a file kept outside git, such as a build's still. An image
(png, jpg, webp, gif) of up to 25 MiB is copied into the kanban data dir's
attachment store (<data dir>/attachments/<board>/<slug>/) and the ticket records
the copy, so it outlives the worktree it was made in; "source" keeps the path it
came from. In a session the server makes the copy.`
	c.Flags().StringVar(&kind, "kind", "", "what it is, e.g. still or log")
	c.Flags().StringVar(&caption, "caption", "", "a caption")
	c.Flags().StringVar(&group, "group", "", "the version it belongs to, for before/after")
	return c
}

func (o *filesOpts) detachCmd() *cobra.Command {
	var del bool
	parse := func(s string) (int, error) {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("INDEX must be a number from 0, as files show lists attachments: %q", s)
		}
		return n, nil
	}
	c := o.editCmdVia("detach SLUG INDEX", "Remove a ticket's attachment by its index (from 0); the file is left alone unless --delete", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		n, err := parse(args[1])
		if err != nil {
			return board.Ticket{}, err
		}
		if !del {
			return s.Detach(args[0], n, o.actor)
		}
		if err := s.Lockable(); err != nil {
			return board.Ticket{}, err
		}
		t, att, err := s.DetachAttachment(args[0], n, o.actor)
		if err != nil {
			return t, err
		}
		if _, err := localAttachments().Delete(s, o.attachmentBoardKey(context.Background(), s), att.Path); err != nil {
			return t, fmt.Errorf("detached, but could not delete %s: %w", att.Path, err)
		}
		return t, nil
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		n, err := parse(args[1])
		if err != nil {
			return nil, true, err
		}
		var raw json.RawMessage
		if del {
			raw, err = c.DeleteFileAttachment(ctx, id, args[0], n, o.actor)
		} else {
			raw, err = c.DetachFile(ctx, id, args[0], n, o.actor)
		}
		if err != nil && missingRoute(err) {
			return nil, false, nil
		}
		return raw, true, err
	}, true)
	c.Long = `Remove a ticket's attachment by its index (from 0, as files show lists them).
The file is left where it is. With --delete, a copy in the kanban data dir's
attachment store (<data dir>/attachments/<board>/) is deleted too once no other
attachment on the board names it; a file anywhere else is never deleted.`
	c.Flags().BoolVar(&del, "delete", false, "also delete the attachment store's copy of the file")
	return c
}

// missingRoute reports whether a server answered that it has no such route,
// as one older than the command does.
func missingRoute(err error) bool {
	return strings.Contains(err.Error(), "404 page not found")
}

// localAttachments is the attachment store of the data dir this host's
// server uses ($KANBAN_DATA_DIR, else the default); none when it can't be
// made.
func localAttachments() attachstore.Store {
	cfg, err := config.Load("", "")
	if err != nil {
		return attachstore.Store{}
	}
	return attachstore.New(cfg.DataDir)
}

// attachmentBoardKey names the board's directory in the attachment store: its
// server id when the server knows the board, as the server names it, else its
// name.
func (o *filesOpts) attachmentBoardKey(ctx context.Context, s *board.Store) string {
	if _, id, ok := o.serverBoard(ctx); ok {
		return strconv.FormatInt(id, 10)
	}
	if b, err := s.Board(); err == nil && b.Name != "" {
		return "files-" + attachstore.Key(b.Name)
	}
	return "files"
}

func (o *filesOpts) archiveCmd() *cobra.Command {
	return o.editCmd("archive SLUG", "Archive a ticket (its file stays, marked archived)", 1, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Update(args[0], o.actor, func(t *board.Ticket) error { t.Archived = true; return nil })
	})
}

func (o *filesOpts) watchCmd() *cobra.Command {
	var once bool
	c := &cobra.Command{
		Use:   "watch",
		Short: "Print each change to the board's files as a JSON line, as it happens",
		Long: `Print each change to the board's files as a JSON line. With --once it exits
after the first change, so an agent can run it in the background and be woken by
the next edit, whoever makes it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := o.open()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			enc := json.NewEncoder(cmd.OutOrStdout())
			var encErr error
			err = s.Watch(ctx, func(c board.Change) {
				if encErr = enc.Encode(c); encErr != nil || once {
					cancel()
				}
			})
			return errors.Join(err, encErr)
		},
	}
	c.Flags().BoolVar(&once, "once", false, "exit after the first change")
	return c
}

func defaultActor() string {
	if v := os.Getenv("KANBAN_ACTOR"); v != "" {
		return v
	}
	// A worker session has no actor env of its own; it reports as worker so
	// agent-filed tickets are distinguishable from the user's.
	if os.Getenv("KANBAN_SESSION_ID") != "" {
		return "worker"
	}
	if v := os.Getenv("USER"); v != "" {
		return v
	}
	return "unknown"
}

// findBoardRoot returns root if given, else the nearest directory at or above
// the working directory that holds .board/board.json.
func findBoardRoot(root string) (string, error) {
	if root != "" {
		return root, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, board.Dir, "board.json")); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", board.ErrNoBoard
		}
		dir = up
	}
}

func parsePoint(s string) (float64, float64, error) {
	xs, ys, ok := strings.Cut(s, ",")
	if !ok {
		return 0, 0, fmt.Errorf("--at %q: want X,Y", s)
	}
	x, err := strconv.ParseFloat(strings.TrimSpace(xs), 64)
	if err != nil {
		return 0, 0, fmt.Errorf("--at %q: %w", s, err)
	}
	y, err := strconv.ParseFloat(strings.TrimSpace(ys), 64)
	if err != nil {
		return 0, 0, fmt.Errorf("--at %q: %w", s, err)
	}
	return x, y, nil
}

// ticketJSON is a ticket as the CLI prints it: the file's fields plus its
// slug, the server ticket id when known from the server, and the id of its
// active session, if any. ID and ActiveSessionID are response-only fields,
// never persisted in the ticket file.
type ticketJSON struct {
	Slug            string `json:"slug"`
	ID              int64  `json:"id,omitempty"`
	ActiveSessionID *int64 `json:"active_session_id,omitempty"`
	board.Ticket
}

// annotateTickets fills in the server-assigned ticket id and active session
// id when this CLI runs with a session's server environment. It is best
// effort: standalone boards keep working with no server.
func (o *filesOpts) annotateTickets(ctx context.Context, ts []ticketJSON) {
	if len(ts) == 0 {
		return
	}
	c, boardID, ok := o.serverBoard(ctx)
	if !ok {
		return
	}
	raw, err := c.BoardState(ctx, boardID)
	if err != nil {
		return
	}
	var state struct {
		Tickets []struct {
			ID              int64  `json:"id"`
			Slug            string `json:"slug"`
			ActiveSessionID *int64 `json:"active_session_id"`
		} `json:"tickets"`
		Sessions []struct {
			ID           int64  `json:"id"`
			TicketID     int64  `json:"ticket_id"`
			Status       string `json:"status"`
			Activity     string `json:"activity"`
			AgentRunning bool   `json:"agent_running"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return
	}
	ids := make(map[string]int64, len(state.Tickets))
	active := map[string]*int64{}
	for _, t := range state.Tickets {
		ids[t.Slug] = t.ID
		active[t.Slug] = t.ActiveSessionID
	}
	for _, s := range state.Sessions {
		if !sessionListActive(client.BoardSession{
			ID: s.ID, TicketID: s.TicketID, Status: s.Status,
			AgentRunning: s.AgentRunning,
			Activity:     s.Activity,
		}) {
			continue
		}
		for slug, id := range ids {
			if id != s.TicketID || active[slug] != nil {
				continue
			}
			sid := s.ID
			active[slug] = &sid
		}
	}
	for i := range ts {
		if id := ids[ts[i].Slug]; id != 0 {
			ts[i].ID = id
		}
		if a := active[ts[i].Slug]; a != nil && ts[i].ActiveSessionID == nil {
			sid := *a
			ts[i].ActiveSessionID = &sid
		}
	}
}

func toJSON(ts []board.Ticket) []ticketJSON {
	out := make([]ticketJSON, 0, len(ts))
	for _, t := range ts {
		out = append(out, ticketJSON{Slug: t.Slug, Ticket: t})
	}
	return out
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func emitTicketValue(out io.Writer, asJSON bool, tj ticketJSON) error {
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(tj)
	}
	t := tj.Ticket
	fmt.Fprintf(out, "%s  [%s]  %s\n", t.Slug, t.Column, t.Title)
	if t.Lane != "" {
		fmt.Fprintf(out, "lane: %s\n", t.Lane)
	}
	if len(t.Labels) > 0 {
		fmt.Fprintf(out, "labels: %s\n", strings.Join(t.Labels, ", "))
	}
	if t.Reporter != "" {
		fmt.Fprintf(out, "reporter: %s\n", t.Reporter)
	}
	if t.Body != "" {
		fmt.Fprintf(out, "\n%s\n", t.Body)
	}
	if t.NeedsUser != nil {
		fmt.Fprintf(out, "\nquestion: %s %v\n", t.NeedsUser.Question, t.NeedsUser.Options)
		if t.NeedsUser.Answer != "" {
			fmt.Fprintf(out, "answer: %s\n", t.NeedsUser.Answer)
		}
	}
	for i, a := range t.Attachments {
		missing := ""
		if _, err := os.Stat(a.Path); errors.Is(err, os.ErrNotExist) {
			missing = " [file missing]"
		}
		fmt.Fprintf(out, "attached %d: %s %s%s\n", i, a.Path, a.Caption, missing)
	}
	for _, n := range t.Notes {
		fmt.Fprintf(out, "%s %s: %s\n", n.At.Format("2006-01-02 15:04"), n.Author, n.Text)
	}
	return nil
}
