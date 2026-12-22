package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
)

func ticketVerdictCmd(serverURL, boardIdent *string) *cobra.Command {
	var reason string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "verdict <slug> approve|changes [text]",
		Short: "Record your review of a ticket's work and write its Review: note",
		Long: `Record the director's review verdict on a ticket's work.

approve writes a "Review: approved" note naming the branch's current commit,
which is what a board that requires reviews checks before landing. changes needs
--reason and a text saying what to fix, writes a "Review: changes needed" note,
and doesn't let that commit land. Neither sends the text to the worker.

Reasons: ` + strings.Join(db.VerdictReasons, ", ") + `.`,
		Example: `  kanban ticket verdict fix-login approve "diff reads correctly, tests pass"
  kanban ticket verdict fix-login changes --reason bug "the retry never stops"`,
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, *serverURL)
			ident := *boardIdent
			if ident == "" {
				ident = os.Getenv("KANBAN_BOARD_ID")
			}
			resolved, err := resolveBoardIdent(ctx, url, boardArgs(ident))
			if err != nil {
				return err
			}
			c := client.New(url, nil)
			boardID, err := c.ResolveBoardID(ctx, resolved)
			if err != nil {
				return err
			}
			text := ""
			if len(args) == 3 {
				text = args[2]
			}
			raw, err := c.AddFileVerdict(ctx, boardID, args[0], args[1], reason, text)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return writeJSONOut(out, raw)
			}
			var t board.Ticket
			if err := json.Unmarshal(raw, &t); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			if len(t.Notes) == 0 {
				return errors.New("the server's reply has no note")
			}
			note := t.Notes[len(t.Notes)-1]
			fmt.Fprintln(out, note.Text)
			if strings.EqualFold(args[1], "approve") {
				if note.ReviewedSHA == "" {
					fmt.Fprintln(cmd.ErrOrStderr(), "warning: the ticket has no branch to review, so this doesn't approve a commit for landing")
				} else {
					fmt.Fprintf(out, "approved commit %s\n", note.ReviewedSHA)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why changes are needed: "+strings.Join(db.VerdictReasons, ", "))
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the updated ticket as JSON")
	return cmd
}
