package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
)

func (o *filesOpts) newCmd() *cobra.Command {
	var column, lane, body, parent, difficulty string
	var labels []string
	c := o.editCmdVia("new TITLE", "Add a ticket; its slug is made from the title", 1, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Create(board.Ticket{
			Title: args[0], Column: column, Lane: lane, Body: body, Labels: labels, Parent: parent,
			Difficulty: difficulty,
		}, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.CreateFileTicket(ctx, id, client.FileTicket{
			Title: args[0], Column: column, Lane: lane, Body: body, Labels: labels, Parent: parent,
			Difficulty: difficulty, As: o.actor,
		})
		return raw, true, err
	}, false)
	c.Flags().StringVar(&column, "column", "", "column (default: Untriaged for agents when present, else the first non-Untriaged/first column)")
	c.Flags().StringVar(&lane, "lane", "", "roadmap lane")
	c.Flags().StringVar(&body, "body", "", "markdown body")
	c.Flags().StringVar(&parent, "parent", "", "slug of the ticket this was split from")
	c.Flags().StringSliceVar(&labels, "label", nil, "labels")
	c.Flags().StringVar(&difficulty, "difficulty", "", "estimated difficulty: S, M or L")
	return c
}

func (o *filesOpts) editTicketCmd() *cobra.Command {
	var title, body, lane, difficulty string
	var bodyStdin bool
	var edit board.TicketEdit
	c := o.editCmdVia("edit SLUG", "Correct a ticket's title, body, lane or difficulty in place; workers are refused", 1, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Edit(args[0], edit, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.EditFileTicket(ctx, id, args[0], client.FileTicketEdit{
			Title: edit.Title, Body: edit.Body, Lane: edit.Lane, Difficulty: edit.Difficulty, As: o.actor,
		})
		return raw, true, err
	}, false)
	baseRunE := c.RunE
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if os.Getenv("KANBAN_SESSION_ID") != "" || strings.EqualFold(strings.TrimSpace(o.actor), "worker") {
			return board.ErrEditForbidden
		}
		f := cmd.Flags()
		if f.Changed("body") && bodyStdin {
			return errors.New("pass either --body or --body-stdin, not both")
		}
		edit = board.TicketEdit{}
		if f.Changed("title") {
			edit.Title = &title
		}
		if bodyStdin {
			b, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			body = string(b)
			edit.Body = &body
		} else if f.Changed("body") {
			edit.Body = &body
		}
		if f.Changed("lane") {
			edit.Lane = &lane
		}
		if f.Changed("difficulty") {
			edit.Difficulty = &difficulty
		}
		if edit.Title == nil && edit.Body == nil && edit.Lane == nil && edit.Difficulty == nil {
			return errors.New("nothing to edit: pass at least one of --title, --body, --body-stdin, --lane or --difficulty")
		}
		return baseRunE(cmd, args)
	}
	c.Flags().StringVar(&title, "title", "", "new title")
	c.Flags().StringVar(&body, "body", "", "new markdown body")
	c.Flags().BoolVar(&bodyStdin, "body-stdin", false, "read the new markdown body from stdin")
	c.Flags().StringVar(&lane, "lane", "", "new roadmap lane (empty clears it)")
	c.Flags().StringVar(&difficulty, "difficulty", "", "estimated difficulty: S, M or L")
	return c
}

func (o *filesOpts) difficultyCmd() *cobra.Command {
	return o.editCmdVia("difficulty SLUG S|M|L", "Estimate a ticket's difficulty; a change after its first dispatch is kept as a re-estimate", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.SetDifficulty(args[0], args[1], o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.SetFileDifficulty(ctx, id, args[0], args[1], o.actor)
		return raw, true, err
	}, false)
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

func (o *filesOpts) archiveCmd() *cobra.Command {
	return o.editCmd("archive SLUG", "Archive a ticket (its file stays, marked archived)", 1, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Update(args[0], o.actor, func(t *board.Ticket) error { t.Archived = true; return nil })
	})
}
