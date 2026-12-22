package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/modeltext"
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
	cmd.AddCommand(frictionReportCmd(&serverURL), frictionListCmd(&serverURL), frictionLinkCmd(&serverURL), frictionAnalyzeCmd(&serverURL), frictionSessionsCmd(&serverURL), frictionMetaReviewCmd(&serverURL))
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

func frictionLinkCmd(serverURL *string) *cobra.Command {
	var (
		ticket, boardIdent string
		unlink, asJSON     bool
	)
	cmd := &cobra.Command{
		Use:   "link <report-id>... (--ticket <slug> | --unlink) [--board <id|slug>] [--json]",
		Short: "Link friction reports to the ticket meant to fix them",
		Long: `Link one or more friction report IDs to a ticket slug so Insights can compare
reports and minutes lost before and after the fix landed. Pass the same report
ID with a different --ticket to relink it, or --unlink to clear the link.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ticket = strings.TrimSpace(ticket)
			if unlink && ticket != "" {
				return errors.New("cannot use both --ticket and --unlink")
			}
			if !unlink && ticket == "" {
				return errors.New("pass --ticket <slug> to link, or --unlink to clear")
			}
			ids := make([]int64, 0, len(args))
			for _, a := range args {
				id, err := strconv.ParseInt(a, 10, 64)
				if err != nil || id <= 0 {
					return fmt.Errorf("report id %q: want a positive integer", a)
				}
				ids = append(ids, id)
			}
			c := client.New(resolveURL(cmd, *serverURL), nil)
			var boardID int64
			if boardIdent != "" {
				var err error
				if boardID, err = c.ResolveBoardID(cmd.Context(), boardIdent); err != nil {
					return err
				}
			}
			raw, err := c.LinkFriction(cmd.Context(), ids, boardID, ticket, unlink)
			if err != nil {
				return err
			}
			if asJSON {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return err
			}
			var updated []db.FrictionReport
			if err := json.Unmarshal(raw, &updated); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			if unlink {
				_, err = fmt.Fprintf(cmd.OutOrStdout(), "unlinked %d friction report(s)\n", len(updated))
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "linked %d friction report(s) to %s\n", len(updated), updated[0].FixTicket)
			return err
		},
	}
	cmd.Flags().StringVar(&ticket, "ticket", "", "ticket slug meant to fix these reports")
	cmd.Flags().StringVar(&boardIdent, "board", "", "board id or slug to disambiguate the fix ticket")
	cmd.Flags().BoolVar(&unlink, "unlink", false, "clear the fix ticket link")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the updated reports as JSON")
	return cmd
}

// formatFriction prints reports as a table: when, category, minutes, where
// (ticket and harness), linked fix ticket and what happened.
func formatFriction(w io.Writer, reports []db.FrictionReport) {
	if len(reports) == 0 {
		fmt.Fprintln(w, "no friction reports")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tWHEN\tCATEGORY\tMIN\tTICKET\tFIX\tHARNESS\tTEXT")
	for _, r := range reports {
		mins := "-"
		if r.Minutes > 0 {
			mins = strconv.Itoa(r.Minutes)
		}
		where := r.TicketSlug
		if where == "" {
			where = "-"
		}
		fix := r.FixTicket
		if fix == "" {
			fix = "-"
		}
		harness := r.Harness
		if r.Model != "" {
			harness += "/" + r.Model
		}
		if harness == "" {
			harness = "-"
		}
		text := strings.Join(strings.Fields(r.Text), " ")
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.CreatedAt.Local().Format("2006-01-02 15:04"), r.Category, mins, where, fix, harness, text)
	}
	_ = tw.Flush()
}

func frictionAnalyzeCmd(serverURL *string) *cobra.Command {
	var id int64
	var since string
	cmd := &cobra.Command{
		Use: "analyze [--session N | --since 30d]", Short: "Score one session or backfill recently stopped sessions", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("session") && id <= 0 {
				return errors.New("--session must be positive")
			}
			window, err := parseSinceWindow(since)
			if err != nil {
				return err
			}
			raw, err := client.New(resolveURL(cmd, *serverURL), nil).AnalyzeFriction(cmd.Context(), id, time.Now().Add(-window))
			if err != nil {
				return err
			}
			var result struct {
				Sessions []db.SessionFriction
				Errors   []string
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				return err
			}
			formatSessionFriction(cmd.OutOrStdout(), result.Sessions)
			if len(result.Errors) > 0 {
				return fmt.Errorf("incomplete analysis: %s", strings.Join(result.Errors, "; "))
			}
			return nil
		},
	}
	cmd.Flags().Int64Var(&id, "session", 0, "analyze one session")
	cmd.Flags().StringVar(&since, "since", "30d", "look back Nd, Nh or Nm (maximum 90 days)")
	cmd.MarkFlagsMutuallyExclusive("session", "since")
	return cmd
}

func frictionSessionsCmd(serverURL *string) *cobra.Command {
	var flagged, asJSON bool
	cmd := &cobra.Command{Use: "sessions [--flagged] [--json]", Short: "List analyzed sessions, highest friction first", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			raw, err := client.New(resolveURL(cmd, *serverURL), nil).ListSessionFriction(cmd.Context(), 0, flagged, time.Time{})
			if err != nil {
				return err
			}
			if asJSON {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(raw))
				return err
			}
			var rows []db.SessionFriction
			if err := json.Unmarshal(raw, &rows); err != nil {
				return err
			}
			formatSessionFriction(cmd.OutOrStdout(), rows)
			return nil
		}}
	cmd.Flags().BoolVar(&flagged, "flagged", false, "show only flagged sessions")
	cmd.Flags().BoolVar(&asJSON, "json", false, "include signals and evidence as JSON")
	return cmd
}

func frictionMetaReviewCmd(serverURL *string) *cobra.Command {
	var sessionID int64
	var dryRun, asJSON bool
	cmd := &cobra.Command{
		Use:   "meta-review --session N [--dry-run] [--json]",
		Short: "Run the opt-in decision-model review of a flagged session trace",
		Long: `Builds the bounded, redacted condensed trace for a session and, unless
--dry-run is set, sends it to the board's configured reviewer harness with the
fixed friction rubric. --dry-run prints only the condensed trace and never
calls a model. The board must opt in through director.meta_review in
.board/board.json.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if sessionID <= 0 {
				return errors.New("--session must be positive")
			}
			raw, err := client.New(resolveURL(cmd, *serverURL), nil).MetaReviewFriction(cmd.Context(), sessionID, dryRun)
			if err != nil {
				return err
			}
			if asJSON {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return err
			}
			var out struct {
				SessionID int64           `json:"session_id"`
				DryRun    bool            `json:"dry_run"`
				Condensed json.RawMessage `json:"condensed_trace"`
				Verdict   *db.MetaReview  `json:"verdict"`
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			if dryRun {
				var pretty bytes.Buffer
				if err := json.Indent(&pretty, out.Condensed, "", "  "); err != nil {
					return fmt.Errorf("the server's condensed trace: %w", err)
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), pretty.String())
				return err
			}
			if out.Verdict == nil {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
				return err
			}
			formatMetaVerdict(cmd.OutOrStdout(), out.Verdict)
			return nil
		},
	}
	cmd.Flags().Int64Var(&sessionID, "session", 0, "session id to review (required)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print the condensed trace without calling a model")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the full response as JSON")
	_ = cmd.MarkFlagRequired("session")
	return cmd
}

func formatMetaVerdict(w io.Writer, v *db.MetaReview) {
	dup := ""
	if v.DuplicateOf != "" {
		dup = " (duplicate of " + modeltext.Inline(v.DuplicateOf) + ")"
	}
	fmt.Fprintf(w, "meta-review session %d: %s/%s confidence %.2f%s\n", v.SessionID,
		modeltext.Inline(v.Category), modeltext.Inline(v.Cause), v.Confidence, dup)
	fmt.Fprintf(w, "root cause: %s\n", modeltext.Inline(v.RootCause))
	fmt.Fprintf(w, "suggested fix: %s\n", modeltext.Inline(v.SuggestedFix))
	if len(v.Evidence) > 0 {
		ev := make([]string, len(v.Evidence))
		for i, ref := range v.Evidence {
			ev[i] = modeltext.Inline(ref)
		}
		fmt.Fprintf(w, "evidence: %s\n", strings.Join(ev, ", "))
	}
}

func formatSessionFriction(w io.Writer, rows []db.SessionFriction) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SESSION\tSCORE\tFLAGGED\tHARNESS\tTICKET\tLOGS\tMETA-REVIEW")
	for _, r := range rows {
		meta := "-"
		if m := r.MetaReview; m != nil {
			meta = fmt.Sprintf("%s/%s %.2f", modeltext.Inline(m.Category), modeltext.Inline(m.Cause), m.Confidence)
			if m.DuplicateOf != "" {
				meta += " (dup " + modeltext.Inline(m.DuplicateOf) + ")"
			}
		}
		fmt.Fprintf(tw, "%d\t%d\t%t\t%s\t%s\t%d\t%s\n", r.SessionID, r.Score, r.Flagged, r.Harness, r.TicketSlug, len(r.Sources), meta)
	}
	_ = tw.Flush()
	for _, r := range rows {
		if r.MetaReview != nil {
			fmt.Fprintln(w)
			formatMetaVerdict(w, r.MetaReview)
		}
	}
}
