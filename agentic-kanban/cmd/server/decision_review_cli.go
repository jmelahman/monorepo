package server

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/systemone"
)

// decisionCmd is `kanban decision`: list, inspect, and review recorded
// decision-model calls. Director and user only (workers get 403).
func decisionCmd() *cobra.Command {
	var serverURL string
	cmd := &cobra.Command{
		Use:   "decision",
		Short: "Inspect and review decision-model calls (director and user only)",
		Long: `Inspect recorded decision-model calls (state sent, answers, full
probabilities, timing and errors) and record whether each answer was correct,
wrong, or unsure. Restricted to the director and the user; worker sessions
are rejected by the server.`,
	}
	addServerFlag(cmd, &serverURL)
	cmd.AddCommand(decisionListCmd(&serverURL), decisionShowCmd(&serverURL), decisionReviewCmd(&serverURL))
	return cmd
}

func decisionListCmd(serverURL *string) *cobra.Command {
	var (
		site, model, since string
		unreviewed, asJSON bool
		limit              int
	)
	cmd := &cobra.Command{
		Use:   "list [--site S] [--model M] [--unreviewed] [--since D] [--limit N] [--json]",
		Short: "List recorded decision-model calls, newest first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sinceParam := ""
			if strings.TrimSpace(since) != "" {
				if t, err := time.Parse(time.RFC3339, strings.TrimSpace(since)); err == nil {
					sinceParam = t.UTC().Format(time.RFC3339)
				} else if d, err := parseSinceWindow(since); err == nil {
					sinceParam = time.Now().UTC().Add(-d).Format(time.RFC3339)
				} else if d, err := time.ParseDuration(strings.TrimSpace(since)); err == nil && d > 0 {
					sinceParam = time.Now().UTC().Add(-d).Format(time.RFC3339)
				} else {
					return fmt.Errorf("--since %q: want a positive duration (e.g. 24h, 7d, 30m) or RFC3339 timestamp", since)
				}
			}
			raw, err := client.New(resolveURL(cmd, *serverURL), nil).ListDecisions(cmd.Context(), client.DecisionListOptions{
				Site:       strings.TrimSpace(site),
				Model:      strings.TrimSpace(model),
				Unreviewed: unreviewed,
				Since:      sinceParam,
				Limit:      limit,
			})
			if err != nil {
				return err
			}
			if asJSON {
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					return err
				}
				return writeJSONOut(cmd.OutOrStdout(), v)
			}
			var payload struct {
				Calls []api.DecisionCallView `json:"calls"`
			}
			if err := json.Unmarshal(raw, &payload); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			formatDecisionCallList(cmd.OutOrStdout(), payload.Calls)
			return nil
		},
	}
	cmd.Flags().StringVar(&site, "site", "", "filter by call site (e.g. finished_triage, error_pretriage, checkin_worker_state)")
	cmd.Flags().StringVar(&model, "model", "", "filter by model name")
	cmd.Flags().BoolVar(&unreviewed, "unreviewed", false, "show only answered calls with unreviewed questions")
	cmd.Flags().StringVar(&since, "since", "", "only calls since this look-back window (e.g. 24h, 7d) or RFC3339 time")
	cmd.Flags().IntVar(&limit, "limit", 50, "maximum calls to show (1-500)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func decisionShowCmd(serverURL *string) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show <id> [--json]",
		Short: "Show one decision-model call, its redacted state, probabilities and reviews",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return fmt.Errorf("decision call id %q: want a positive integer", args[0])
			}
			raw, err := client.New(resolveURL(cmd, *serverURL), nil).GetDecision(cmd.Context(), id)
			if err != nil {
				return err
			}
			if asJSON {
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					return err
				}
				return writeJSONOut(cmd.OutOrStdout(), v)
			}
			var view api.DecisionCallView
			if err := json.Unmarshal(raw, &view); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			formatDecisionCallDetail(cmd.OutOrStdout(), view)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func decisionReviewCmd(serverURL *string) *cobra.Command {
	var (
		question, expected, note string
		asJSON                   bool
	)
	cmd := &cobra.Command{
		Use:   "review <id> correct|wrong|unsure [--question Q] [--expected ANSWER] [--note T] [--json]",
		Short: "Record whether a decision-model answer was right, wrong, or unsure",
		Long: `Record whether a decision-model answer matched what really happened.
Timeouts and errors are tracked separately and cannot be reviewed (the server
returns 409 Conflict).`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return fmt.Errorf("decision call id %q: want a positive integer", args[0])
			}
			verdict := strings.ToLower(strings.TrimSpace(args[1]))
			if !db.ValidDecisionVerdict(verdict) {
				return fmt.Errorf("verdict %q: want correct, wrong, or unsure", args[1])
			}
			raw, err := client.New(resolveURL(cmd, *serverURL), nil).ReviewDecision(cmd.Context(), id, client.DecisionReviewRequest{
				Question: strings.TrimSpace(question),
				Verdict:  verdict,
				Expected: strings.TrimSpace(expected),
				Note:     strings.TrimSpace(note),
			})
			if err != nil {
				return err
			}
			if asJSON {
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					return err
				}
				return writeJSONOut(cmd.OutOrStdout(), v)
			}
			var rev db.DecisionReview
			if err := json.Unmarshal(raw, &rev); err != nil {
				return fmt.Errorf("the server's reply: %w", err)
			}
			msg := fmt.Sprintf("reviewed decision #%d (%s): %s", rev.CallID, rev.QuestionID, rev.Verdict)
			if rev.Expected != "" {
				msg += fmt.Sprintf(" (expected %s)", rev.Expected)
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), msg)
			return err
		},
	}
	cmd.Flags().StringVar(&question, "question", "", "question id to review (required when a call has multiple questions)")
	cmd.Flags().StringVar(&expected, "expected", "", "what the right answer was")
	cmd.Flags().StringVar(&note, "note", "", "short note explaining the verdict")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return cmd
}

func formatDecisionCallList(w io.Writer, calls []api.DecisionCallView) {
	if len(calls) == 0 {
		fmt.Fprintln(w, "no decision calls")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tWHEN\tSITE\tMODEL\tSUBJECT\tSTATUS\tANSWER\tREVIEW")
	for _, c := range calls {
		model := c.Model
		if model == "" {
			model = c.Backend
		}
		if model == "" {
			model = "-"
		}
		subj := c.Subject
		if subj == "" {
			subj = "-"
		}
		status := fmt.Sprintf("%s (%dms)", c.Status, c.LatencyMS)
		ans := summarizeDecisionAnswers(c.Answer)
		if c.Status != systemone.StatusOK {
			ans = c.Error
			if len(ans) > 48 {
				ans = ans[:47] + "…"
			}
		}
		if ans == "" {
			ans = "-"
		}
		rev := summarizeDecisionReviews(c.Reviews, c.Answer)
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			c.ID, c.CreatedAt.Local().Format("2006-01-02 15:04"), c.CallSite, model, subj, status, ans, rev)
	}
	_ = tw.Flush()
}

func summarizeDecisionAnswers(answers map[string]systemone.RecordedAnswer) string {
	if len(answers) == 0 {
		return ""
	}
	parts := make([]string, 0, len(answers))
	for _, id := range slices.Sorted(maps.Keys(answers)) {
		a := answers[id]
		switch a.Type {
		case systemone.KindChoice:
			if a.Confidence != nil {
				parts = append(parts, fmt.Sprintf("%s=%s (%.2f)", id, a.Choice, *a.Confidence))
			} else {
				parts = append(parts, fmt.Sprintf("%s=%s", id, a.Choice))
			}
		case systemone.KindNoul:
			if a.Noul != nil {
				parts = append(parts, fmt.Sprintf("%s=%.2f", id, *a.Noul))
			}
		case systemone.KindScore:
			if a.Score != nil {
				parts = append(parts, fmt.Sprintf("%s=%.2f", id, *a.Score))
			}
		}
	}
	return strings.Join(parts, "; ")
}

func summarizeDecisionReviews(reviews []db.DecisionReview, answers map[string]systemone.RecordedAnswer) string {
	if len(reviews) == 0 {
		if len(answers) == 0 {
			return "-"
		}
		return "unreviewed"
	}
	if len(answers) <= 1 && len(reviews) == 1 {
		return reviews[0].Verdict
	}
	parts := make([]string, 0, len(reviews))
	for _, r := range reviews {
		parts = append(parts, fmt.Sprintf("%s:%s", r.QuestionID, r.Verdict))
	}
	return strings.Join(parts, ", ")
}

func formatDecisionCallDetail(w io.Writer, c api.DecisionCallView) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "ID\t%d\n", c.ID)
	fmt.Fprintf(tw, "When\t%s\n", c.CreatedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(tw, "Site\t%s\n", c.CallSite)
	fmt.Fprintf(tw, "Backend\t%s\n", c.Backend)
	if c.Model != "" {
		fmt.Fprintf(tw, "Model\t%s\n", c.Model)
	}
	if c.BoardID != 0 {
		fmt.Fprintf(tw, "Board\t%d\n", c.BoardID)
	}
	if c.Subject != "" {
		fmt.Fprintf(tw, "Subject\t%s\n", c.Subject)
	}
	fmt.Fprintf(tw, "Status\t%s (%dms)\n", c.Status, c.LatencyMS)
	if c.Applied {
		applied := "yes"
		if c.Outcome != "" {
			applied += " (" + c.Outcome + ")"
		}
		fmt.Fprintf(tw, "Applied\t%s\n", applied)
	} else {
		fmt.Fprintf(tw, "Applied\tno\n")
	}
	if c.QueueDepth != nil {
		fmt.Fprintf(tw, "Queue depth\t%d\n", *c.QueueDepth)
	}
	if c.Error != "" {
		fmt.Fprintf(tw, "Error\t%s\n", c.Error)
	}
	_ = tw.Flush()

	if len(c.Answer) > 0 {
		fmt.Fprintln(w, "\nAnswers")
		revByQ := map[string]db.DecisionReview{}
		for _, r := range c.Reviews {
			revByQ[r.QuestionID] = r
		}
		for _, id := range slices.Sorted(maps.Keys(c.Answer)) {
			a := c.Answer[id]
			switch a.Type {
			case systemone.KindChoice:
				if a.Confidence != nil {
					fmt.Fprintf(w, "  %s (%s): %s (confidence %.4f)\n", id, a.Type, a.Choice, *a.Confidence)
				} else {
					fmt.Fprintf(w, "  %s (%s): %s\n", id, a.Type, a.Choice)
				}
			case systemone.KindNoul:
				if a.Noul != nil {
					fmt.Fprintf(w, "  %s (%s): %.4f\n", id, a.Type, *a.Noul)
				}
			case systemone.KindScore:
				if a.Score != nil {
					fmt.Fprintf(w, "  %s (%s): %.4f\n", id, a.Type, *a.Score)
				}
			}
			if len(a.Probabilities) > 0 {
				probs := make([]string, 0, len(a.Probabilities))
				for _, k := range slices.Sorted(maps.Keys(a.Probabilities)) {
					probs = append(probs, fmt.Sprintf("%s=%.4f", k, a.Probabilities[k]))
				}
				fmt.Fprintf(w, "    probabilities: %s\n", strings.Join(probs, ", "))
			}
			if rev, ok := revByQ[id]; ok {
				line := "    review: " + rev.Verdict
				if rev.Expected != "" {
					line += fmt.Sprintf(" (expected: %s)", rev.Expected)
				}
				if rev.Note != "" {
					line += " — " + rev.Note
				}
				if rev.Reviewer != "" {
					line += fmt.Sprintf(" [%s %s]", rev.Reviewer, rev.ReviewedAt.UTC().Format("2006-01-02 15:04"))
				}
				fmt.Fprintln(w, line)
			} else {
				fmt.Fprintln(w, "    review: unreviewed")
			}
		}
	}

	if c.State != "" {
		fmt.Fprintln(w, "\nState (redacted)")
		fmt.Fprintln(w, c.State)
	}
}
