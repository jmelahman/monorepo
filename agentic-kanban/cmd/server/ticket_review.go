package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// ticketReview is the one-call read-only review summary `kanban ticket
// review <slug>` prints.
type ticketReview struct {
	Ticket         reviewTicket   `json:"ticket"`
	Branch         string         `json:"branch,omitempty"`
	BaseBranch     string         `json:"base_branch,omitempty"`
	Commits        []string       `json:"commits"`
	Diffstat       string         `json:"diffstat"`
	RebaseClean    bool           `json:"rebase_clean"`
	RebaseError    string         `json:"rebase_error,omitempty"`
	ActiveSession  *reviewSession `json:"active_session,omitempty"`
	LastWorkerNote *reviewNote    `json:"last_worker_note,omitempty"`
	// Usage is the body of GET /api/tickets/{id}/usage, null when the server
	// couldn't say.
	Usage *api.TicketUsage `json:"usage"`
}

type reviewTicket struct {
	ID     int64  `json:"id"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Column string `json:"column"`
}

type reviewSession struct {
	ID       int64  `json:"id"`
	Status   string `json:"status"`
	Activity string `json:"activity,omitempty"`
	Harness  string `json:"harness,omitempty"`
	Branch   string `json:"branch,omitempty"`
}

type reviewNote struct {
	At     time.Time `json:"at"`
	Author string    `json:"author"`
	Text   string    `json:"text"`
}

func ticketReviewCmd(serverURL, boardIdent *string) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "review <slug>",
		Short: "Review a ticket's branch, commits, diffstat, rebase status and latest note in one call",
		Long: `Print a read-only review summary for one ticket: its title and column,
its branch, the commits ahead of the board's base branch, the diffstat,
whether the branch rebases cleanly onto the base (using the land dry-run),
the active session and its state, the last worker note, and the tokens of its
work and automatic reviews by model, with an estimated cost at list prices.`,
		Example: `  kanban ticket review fix-login
  kanban ticket review fix-login --board 3 --json`,
		Args: cobra.ExactArgs(1),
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
			return runTicketReview(ctx, c, cmd.OutOrStdout(), boardID, args[0], asJSON)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the review as JSON")
	return cmd
}

func runTicketReview(ctx context.Context, c *client.Client, out io.Writer, boardID int64, slug string, asJSON bool) error {
	raw, err := c.BoardState(ctx, boardID)
	if err != nil {
		return err
	}
	var state struct {
		Board struct {
			ID           int64  `json:"id"`
			Name         string `json:"name"`
			Slug         string `json:"slug"`
			RepoPath     string `json:"repo_path"`
			ProjectDir   string `json:"project_dir"`
			BaseBranch   string `json:"base_branch"`
			BranchPrefix string `json:"branch_prefix"`
		} `json:"board"`
		Columns []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"columns"`
		Tickets []struct {
			ID       int64  `json:"id"`
			Slug     string `json:"slug"`
			Title    string `json:"title"`
			ColumnID int64  `json:"column_id"`
		} `json:"tickets"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return fmt.Errorf("decode board state: %w", err)
	}
	var ticket *struct {
		ID       int64  `json:"id"`
		Slug     string `json:"slug"`
		Title    string `json:"title"`
		ColumnID int64  `json:"column_id"`
	}
	column := ""
	for i := range state.Tickets {
		if state.Tickets[i].Slug == slug {
			ticket = &state.Tickets[i]
			break
		}
	}
	if ticket == nil {
		return fmt.Errorf("ticket %q not found on board %s", slug, state.Board.Slug)
	}
	for _, col := range state.Columns {
		if col.ID == ticket.ColumnID {
			column = col.Name
			break
		}
	}
	review := ticketReview{
		Ticket:   reviewTicket{ID: ticket.ID, Slug: ticket.Slug, Title: ticket.Title, Column: column},
		Commits:  []string{},
		Diffstat: "",
	}

	sessions, _ := c.BoardSessions(ctx, boardID)
	var ticketSessions []client.BoardSession
	for _, s := range sessions {
		if s.TicketID == ticket.ID {
			ticketSessions = append(ticketSessions, s)
		}
	}
	for i := range ticketSessions {
		s := &ticketSessions[i]
		if !sessionListActive(*s) {
			continue
		}
		review.ActiveSession = &reviewSession{
			ID: s.ID, Status: s.Status, Activity: s.Activity,
			Harness: s.AgentHarness, Branch: s.BranchName,
		}
		break
	}

	base := strings.TrimSpace(state.Board.BaseBranch)
	if base == "" {
		base = "master"
	}
	branch := reviewTicketBranch(state.Board.RepoPath, state.Board.Slug, state.Board.ProjectDir, state.Board.BranchPrefix, slug, ticketSessions)

	dryRun, dryErr := c.LandTicket(ctx, boardID, slug, client.LandArgs{DryRun: true})
	if dryErr == nil && dryRun != nil {
		review.RebaseClean = true
		if dryRun.Branch != "" {
			branch = dryRun.Branch
		}
		if dryRun.BaseBranch != "" {
			base = dryRun.BaseBranch
		}
	} else if dryErr != nil {
		msg := dryErr.Error()
		if strings.Contains(strings.ToLower(msg), "nothing to land") {
			review.RebaseClean = true
		} else {
			review.RebaseError = msg
		}
	}
	review.Branch, review.BaseBranch = branch, base

	commits, diffstat := reviewGitSummary(state.Board.RepoPath, base, branch)
	if len(commits) == 0 && dryRun != nil {
		for _, c := range dryRun.Commits {
			commits = append(commits, strings.TrimSpace(c.Short+" "+c.Subject))
		}
	}
	if commits != nil {
		review.Commits = commits
	}
	review.Diffstat = diffstat

	if raw, err := c.GetFileTicket(ctx, boardID, slug); err == nil {
		var ft struct {
			Notes []reviewNote `json:"notes"`
		}
		if json.Unmarshal(raw, &ft) == nil {
			for _, v := range slices.Backward(ft.Notes) {
				if strings.EqualFold(strings.TrimSpace(v.Author), "worker") {
					n := v
					review.LastWorkerNote = &n
					break
				}
			}
		}
	}

	if raw, err := c.TicketUsage(ctx, ticket.ID); err == nil {
		var u api.TicketUsage
		if json.Unmarshal(raw, &u) == nil {
			review.Usage = &u
		}
	}

	if asJSON {
		return writeJSONOut(out, review)
	}
	return writeTicketReview(out, review)
}

func reviewTicketBranch(repoPath, boardSlug, projectDir, branchPrefix, slug string, sessions []client.BoardSession) string {
	prefix := strings.TrimSpace(branchPrefix)
	if prefix == "" && repoPath != "" {
		cfg := kanbantoml.Load(repoPath)
		if cfg.Branches != nil && cfg.Branches.Prefix != nil {
			prefix = strings.TrimSpace(*cfg.Branches.Prefix)
		}
	}
	if prefix == "" {
		prefix = "kanban/" + boardSlug
	}
	var candidates []string
	add := func(b string) {
		b = strings.TrimSpace(b)
		if b == "" || strings.HasPrefix(b, "-") {
			return
		}
		if slices.Contains(candidates, b) {
			return
		}
		candidates = append(candidates, b)
	}
	for _, s := range sessions {
		add(s.BranchName)
	}
	add(prefix + "/" + slug)
	if projectDir != "" {
		add("kanban/" + path.Base(filepath.ToSlash(projectDir)) + "/" + slug)
	}
	add("kanban/" + boardSlug + "/" + slug)
	if repoPath != "" {
		for _, b := range candidates {
			if _, err := gitReviewOutput(repoPath, "rev-parse", "--verify", "--quiet", "refs/heads/"+b); err == nil {
				return b
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}

func reviewGitSummary(repoPath, base, branch string) ([]string, string) {
	if repoPath == "" || base == "" || branch == "" {
		return nil, ""
	}
	var commits []string
	if out, err := gitReviewOutput(repoPath, "log", "--oneline", base+".."+branch); err == nil {
		for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				commits = append(commits, line)
			}
		}
	}
	diffstat, err := gitReviewOutput(repoPath, "diff", "--stat", base+"..."+branch)
	if err != nil {
		diffstat, _ = gitReviewOutput(repoPath, "diff", "--stat", base+".."+branch)
	}
	return commits, strings.TrimRight(diffstat, "\n")
}

func gitReviewOutput(repoPath string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", repoPath}, args...)...)
	out, err := cmd.Output()
	return string(out), err
}

func writeTicketReview(out io.Writer, r ticketReview) error {
	if _, err := fmt.Fprintf(out, "#%d %s (%s) — %s\n", r.Ticket.ID, r.Ticket.Title, r.Ticket.Slug, r.Ticket.Column); err != nil {
		return err
	}
	fmt.Fprintf(out, "branch: %s\n", cmpOrDash(r.Branch))
	fmt.Fprintf(out, "base: %s\n", cmpOrDash(r.BaseBranch))
	if len(r.Commits) == 0 {
		fmt.Fprintln(out, "commits: none")
	} else {
		fmt.Fprintln(out, "commits:")
		for _, line := range r.Commits {
			fmt.Fprintf(out, "  %s\n", line)
		}
	}
	if strings.TrimSpace(r.Diffstat) == "" {
		fmt.Fprintln(out, "diffstat: none")
	} else {
		fmt.Fprintln(out, "diffstat:")
		for line := range strings.SplitSeq(r.Diffstat, "\n") {
			fmt.Fprintf(out, "  %s\n", line)
		}
	}
	if r.RebaseClean {
		fmt.Fprintln(out, "rebase: clean")
	} else {
		fmt.Fprintf(out, "rebase: conflicts (%s)\n", r.RebaseError)
	}
	if r.ActiveSession == nil {
		fmt.Fprintln(out, "session: none")
	} else {
		s := r.ActiveSession
		fmt.Fprintf(out, "session: #%d %s (activity %s, harness %s)\n",
			s.ID, cmpOrDash(s.Status), cmpOrDash(s.Activity), cmpOrDash(s.Harness))
	}
	if r.LastWorkerNote == nil {
		fmt.Fprintln(out, "last worker note: none")
	} else {
		n := r.LastWorkerNote
		fmt.Fprintf(out, "last worker note: %s %s: %s\n", n.At.Format("2006-01-02 15:04"), n.Author, oneLine(n.Text, 300))
	}
	writeTicketUsage(out, r.Usage)
	return nil
}

func writeTicketUsage(out io.Writer, u *api.TicketUsage) {
	if u == nil || u.Known == "unknown" {
		fmt.Fprint(out, "tokens: unknown")
		if u != nil && u.Note != "" {
			fmt.Fprintf(out, " (%s)", u.Note)
		}
		fmt.Fprintln(out)
		return
	}
	split := func(name string, s api.UsageSplit) {
		if len(s.Models) == 0 {
			return
		}
		fmt.Fprintf(out, "%s: %s\n", name, usageCostText(s.UsageTotals, false))
		for _, m := range s.Models {
			fmt.Fprintf(out, "  %s: %s; %s new in, %s cache read, %s cache written, %s out\n",
				cmp.Or(m.Model, "unknown model"), usageCostText(m.UsageTotals, false), formatTokens(m.InputTokens),
				formatTokens(m.CacheReadTokens), formatTokens(m.CacheWriteTokens), formatTokens(m.OutputTokens))
		}
	}
	fmt.Fprintf(out, "cost: %s\n", usageCostText(u.Total, u.Known != "full"))
	split("work", u.Work)
	split("automatic reviews", u.Reviews)
	fmt.Fprintf(out, "costs are estimates at public API list prices of %s, not what you pay\n", u.PricesChecked)
	if u.Note != "" {
		fmt.Fprintln(out, u.Note)
	}
}

// usageCostText is a cost in dollars. The web's costText and the Linux app's
// cost_text say it the same way.
func usageCostText(t api.UsageTotals, partial bool) string {
	if t.CostUSD == nil {
		return "no list price"
	}
	text := formatDollars(*t.CostUSD)
	if partial || t.UnpricedTokens > 0 {
		return "at least " + text
	}
	return text
}

// formatDollars is an amount to the cent, or finer when it is under one.
func formatDollars(usd float64) string {
	if usd > 0 && usd < 0.01 {
		return fmt.Sprintf("$%.4f", usd)
	}
	return fmt.Sprintf("$%.2f", usd)
}

func cmpOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
