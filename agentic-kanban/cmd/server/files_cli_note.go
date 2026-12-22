package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
)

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
	var withdraw bool
	c := o.editCmdVia("ask SLUG QUESTION | ask SLUG --withdraw [REASON]", "Put a decision to the user; the ticket shows in their inbox until answered", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Ask(args[0], args[1], options, o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.AskFileQuestion(ctx, id, args[0], args[1], options, o.actor)
		return raw, true, err
	}, false)
	c.Flags().StringArrayVar(&options, "option", nil, "an answer to offer (repeatable)")
	c.Flags().BoolVar(&withdraw, "withdraw", false, "take back the open question, which was settled some other way")
	c.MarkFlagsMutuallyExclusive("option", "withdraw")
	ask, take := c.RunE, o.withdrawCmd().RunE
	c.Args = func(cmd *cobra.Command, args []string) error {
		if withdraw {
			return cobra.RangeArgs(1, 2)(cmd, args)
		}
		return cobra.ExactArgs(2)(cmd, args)
	}
	c.RunE = func(cmd *cobra.Command, args []string) error {
		if withdraw {
			return take(cmd, args)
		}
		return ask(cmd, args)
	}
	return c
}

// withdrawCmd is `ask --withdraw`. A session's goes to the server first, which
// holds a worker to its own ticket.
func (o *filesOpts) withdrawCmd() *cobra.Command {
	return o.editCmdVia("withdraw SLUG [REASON]", "", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		t, _, err := s.Withdraw(args[0], reasonArg(args), o.actor)
		return t, err
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.WithdrawQuestion(ctx, id, args[0], reasonArg(args), o.actor)
		return raw, true, err
	}, true)
}

func (o *filesOpts) dismissCmd() *cobra.Command {
	c := o.editCmdVia("dismiss SLUG [REASON]", "Close a ticket's open question without answering it (the user only)", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		if os.Getenv("KANBAN_SESSION_ID") != "" || os.Getenv("KANBAN_ACTOR") != "" || board.IsAgentActor(o.actor) {
			return board.Ticket{}, errors.New("only the user can dismiss a question; use `kanban files ask SLUG --withdraw`")
		}
		t, _, err := s.Dismiss(args[0], reasonArg(args), o.actor)
		return t, err
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.DismissQuestion(ctx, id, args[0], reasonArg(args), o.actor)
		return raw, true, err
	}, true)
	c.Args = cobra.RangeArgs(1, 2)
	return c
}

// reasonArg is the optional REASON after the slug.
func reasonArg(args []string) string {
	if len(args) > 1 {
		return args[1]
	}
	return ""
}

func (o *filesOpts) answerCmd() *cobra.Command {
	return o.editCmdVia("answer SLUG ANSWER", "Answer a ticket's open question", 2, func(s *board.Store, args []string) (board.Ticket, error) {
		return s.Answer(args[0], args[1], o.actor)
	}, func(ctx context.Context, c *client.Client, id int64, args []string) (json.RawMessage, bool, error) {
		raw, err := c.AnswerQuestion(ctx, id, args[0], args[1], o.actor)
		return raw, true, err
	}, true)
}
