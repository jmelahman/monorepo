package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/check"
	"github.com/jmelahman/kanban/internal/client"
)

type checkExitError struct {
	code   int
	status string
}

func (e checkExitError) Error() string {
	return "check " + e.status
}

func (e checkExitError) ExitCode() int { return e.code }

func ticketCheckCmd(serverURL, boardIdent *string) *cobra.Command {
	var (
		withSlugs []string
		branch    string
		timeout   time.Duration
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "check <slug>",
		Short: "Rebase a ticket branch on a clean temporary copy and run the board's check command",
		Long: `Rebase a ticket branch onto the board's base branch in a temporary worktree
(reusing the same rebase path as "ticket land --dry-run"), run the board's
director.check command(s) from .board/board.json there through the job system,
and remove the temporary worktree whatever happens.

With --with, stack other tickets' branches linearly on top to check them
together. Prints a short per-command summary with the commit and base tested,
names of failed Go/pytest tests, and the full log path. Failed Go tests are
rerun once alone and labeled "failed, then passed alone" if they pass alone;
that is still reported and exits non-zero.`,
		Example: `  kanban ticket check fix-login
  kanban ticket check fix-login --board 3 --with other-fix --timeout 20m
  kanban ticket check fix-login --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if timeout < 0 {
				return errors.New("--timeout must not be negative")
			}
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
			var timeoutSec int
			if timeout > 0 {
				timeoutSec = int(math.Ceil(timeout.Seconds()))
			}
			return runTicketCheck(ctx, c, cmd.OutOrStdout(), boardID, args[0], client.CheckTicketArgs{
				With:       withSlugs,
				Branch:     branch,
				TimeoutSec: timeoutSec,
			}, asJSON)
		},
	}
	cmd.Flags().StringArrayVar(&withSlugs, "with", nil, "Other ticket slug(s) whose branches to stack on top before checking (repeatable)")
	cmd.Flags().StringVar(&branch, "branch", "", "Explicit branch name to check (default: ticket's session branch or kanban/<project>/<slug>)")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Stop the check job after this long (0 uses the job default, 1h)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the check summary as JSON")
	return cmd
}

func runTicketCheck(ctx context.Context, c *client.Client, out io.Writer, boardID int64, slug string, args client.CheckTicketArgs, asJSON bool) error {
	start, err := c.CheckTicket(ctx, boardID, slug, args)
	if err != nil {
		return err
	}
	j, err := c.WaitJob(ctx, start.Job.ID)
	if err != nil {
		return err
	}
	var logBuf bytes.Buffer
	if err := streamJobLog(ctx, c, j.ID, &logBuf, true); err != nil {
		return err
	}
	cmdResults := check.ParseLog(start.Commands, &logBuf, j.State)
	code := 0
	if j.State != "succeeded" {
		code = jobExitCode(j)
	}
	for _, cr := range cmdResults {
		if cr.Status == check.CmdFail && code == 0 {
			code = 1
		}
	}
	summary := check.Summary{
		Status:       checkStatus(j.State, code),
		ExitCode:     code,
		Branch:       start.Branch,
		With:         start.With,
		WithBranches: start.WithBranches,
		BaseBranch:   start.BaseBranch,
		BaseSHA:      start.BaseSHA,
		CommitSHA:    start.CommitSHA,
		SourceSHA:    start.SourceSHA,
		JobID:        j.ID,
		LogPath:      j.LogPath,
		Error:        j.Error,
		Commands:     cmdResults,
	}
	if asJSON {
		if err := writeJSONOut(out, summary); err != nil {
			return err
		}
	} else {
		if _, err := io.WriteString(out, check.FormatSummary(summary)); err != nil {
			return err
		}
	}
	if code != 0 {
		return checkExitError{code: code, status: summary.Status}
	}
	return nil
}

func checkStatus(jobState string, code int) string {
	switch jobState {
	case "timed_out":
		return "timed_out"
	case "canceled":
		return "canceled"
	}
	if code == 0 {
		return "pass"
	}
	return "fail"
}
