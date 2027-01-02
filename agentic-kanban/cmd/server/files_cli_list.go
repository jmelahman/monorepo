package server

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
)

func (o *filesOpts) listCmd() *cobra.Command {
	var all, inbox, summary bool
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
				tsj, problems, serverStaff, ok, serr := o.serverList(ctx, client.FileListQuery{
					All: all, Summary: !o.asJSON || summary,
					Column: column, Lane: lane, Reporter: reporter, Labels: labels, Inbox: inbox,
				})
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
			if summary || !o.asJSON {
				for i := range ts {
					ts[i] = ts[i].Summary()
				}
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
	c.Flags().BoolVar(&summary, "summary", false, "with --json, omit body, notes and history from each ticket")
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
				o.fillAttachmentStatusFromServer(ctx, &ts[0])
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
