package server

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
)

// frictionCmd is `kanban friction`: workers report what slowed them down,
// and the director (or the user) lists it.
func frictionCmd() *cobra.Command {
	var serverURL string
	cmd := &cobra.Command{
		Use:   "friction",
		Short: "Report and list what slowed agent sessions down",
		Long: `Workers report friction (anything that cost them more than a few minutes or
forced a workaround) as it happens, with kanban friction report. Inside a
session the server fills in the board, ticket, harness and model. The
director's check-ins summarise recent reports; kanban friction list shows them.`,
	}
	addServerFlag(cmd, &serverURL)
	cmd.AddCommand(frictionReportCmd(&serverURL), frictionListCmd(&serverURL))
	return cmd
}

func frictionReportCmd(serverURL *string) *cobra.Command {
	var (
		category, boardIdent, ticket string
		minutes                      int
		asJSON                       bool
	)
	cmd := &cobra.Command{
		Use:   `report --category CATEGORY [--minutes N] "WHAT HAPPENED, WHAT WOULD HAVE HELPED"`,
		Short: "Record something that slowed this session down",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			category = strings.ToLower(strings.TrimSpace(category))
			if !db.IsFrictionCategory(category) {
				return fmt.Errorf("--category must be one of %s", strings.Join(db.FrictionCategories, ", "))
			}
			url := resolveURL(cmd, *serverURL)
			c := client.New(url, nil)
			r := client.FrictionReport{Category: category, Minutes: minutes, Text: strings.Join(args, " "), Ticket: ticket}
			if boardIdent != "" {
				id, err := c.ResolveBoardID(cmd.Context(), boardIdent)
				if err != nil {
					return err
				}
				r.BoardID = id
			} else if _, id, ok := sessionServer(); ok {
				r.BoardID = id
			}
			raw, err := c.ReportFriction(cmd.Context(), r)
			if err != nil {
				return err
			}
			if asJSON {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return err
			}
			var rep db.FrictionReport
			if err := json.Unmarshal(raw, &rep); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "recorded friction #%d (%s)\n", rep.ID, rep.Category)
			return err
		},
	}
	cmd.Flags().StringVar(&category, "category", "", "one of "+strings.Join(db.FrictionCategories, ", ")+" (required)")
	cmd.Flags().IntVar(&minutes, "minutes", 0, "roughly how many minutes it cost")
	cmd.Flags().StringVar(&boardIdent, "board", "", "board id or slug, outside a session (default: the session's board)")
	cmd.Flags().StringVar(&ticket, "ticket", "", "ticket slug, outside a session")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the stored report as JSON")
	_ = cmd.MarkFlagRequired("category")
	return cmd
}

func frictionListCmd(serverURL *string) *cobra.Command {
	var (
		boardIdent, since string
		asJSON            bool
	)
	cmd := &cobra.Command{
		Use:   "list [--board N] [--since 7d] [--json]",
		Short: "List friction reports, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			window, err := parseSinceWindow(since)
			if err != nil {
				return err
			}
			c := client.New(resolveURL(cmd, *serverURL), nil)
			var boardID int64
			if boardIdent != "" {
				if boardID, err = c.ResolveBoardID(cmd.Context(), boardIdent); err != nil {
					return err
				}
			}
			raw, err := c.ListFriction(cmd.Context(), boardID, time.Now().Add(-window))
			if err != nil {
				return err
			}
			if asJSON {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return err
			}
			var reports []db.FrictionReport
			if err := json.Unmarshal(raw, &reports); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			formatFriction(cmd.OutOrStdout(), reports)
			return nil
		},
	}
	cmd.Flags().StringVar(&boardIdent, "board", "", "board id or slug (default: every board)")
	cmd.Flags().StringVar(&since, "since", "7d", "how far back, as Nd, Nh or Nm")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

// parseSinceWindow parses a look-back window such as 7d, 12h or 90m.
func parseSinceWindow(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	bad := fmt.Errorf("--since %q: want a positive number of days, hours or minutes, like 7d, 12h or 90m", s)
	if len(s) < 2 {
		return 0, bad
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, bad
	}
	switch s[len(s)-1] {
	case 'd':
		return time.Duration(n) * 24 * time.Hour, nil
	case 'h':
		return time.Duration(n) * time.Hour, nil
	case 'm':
		return time.Duration(n) * time.Minute, nil
	}
	return 0, bad
}

// formatFriction prints reports as a table: when, category, minutes, where
// (ticket and harness) and what happened.
func formatFriction(w io.Writer, reports []db.FrictionReport) {
	if len(reports) == 0 {
		fmt.Fprintln(w, "no friction reports")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WHEN\tCATEGORY\tMIN\tTICKET\tHARNESS\tTEXT")
	for _, r := range reports {
		mins := "-"
		if r.Minutes > 0 {
			mins = strconv.Itoa(r.Minutes)
		}
		where := r.TicketSlug
		if where == "" {
			where = "-"
		}
		harness := r.Harness
		if r.Model != "" {
			harness += "/" + r.Model
		}
		if harness == "" {
			harness = "-"
		}
		text := strings.Join(strings.Fields(r.Text), " ")
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.CreatedAt.Local().Format("2006-01-02 15:04"), r.Category, mins, where, harness, text)
	}
	_ = tw.Flush()
}
