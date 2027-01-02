package server

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// ---------- worktree ----------

const maxWorktreeIdleDays = 3650

func validateWorktreeIdleDays(days int) error {
	if days < 0 || days > maxWorktreeIdleDays {
		return fmt.Errorf("--idle-days must be between 0 and %d", maxWorktreeIdleDays)
	}
	return nil
}

func printWorktrees(out io.Writer, res *client.WorktreePruneResult, empty string) {
	for _, e := range res.Entries {
		action := "keep"
		switch {
		case e.Removed && e.KeepBranch:
			action = "removed folder, kept branch"
		case e.Removed:
			action = "removed"
		case e.Action == "remove" && e.KeepBranch:
			action = "would remove folder, keep branch"
		case e.Action == "remove":
			action = "would remove"
		}
		fmt.Fprintf(out, "%s %s (%d bytes): %s\n", action, e.Path, e.Size, e.Reason)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(out, "warning: %s\n", w)
	}
	if len(res.Entries) == 0 {
		fmt.Fprintln(out, empty)
		return
	}
	total := "total freed"
	if res.DryRun {
		total = "total that would be freed"
	}
	fmt.Fprintf(out, "%s: %d bytes (%.1f GB)\n", total, res.FreedBytes, float64(res.FreedBytes)/1e9)
}

func worktreeCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "worktree",
		Short: "Manage session worktrees",
	}
	addServerFlag(parent, &serverURL)

	var (
		wpBoard    string
		wpDryRun   bool
		wpJSON     bool
		wpIdleDays int
	)
	prune := &cobra.Command{
		Use:   "prune",
		Short: "Remove worktrees of Done tickets and orphan worktree directories",
		Long: `Remove worktrees and branches for sessions whose ticket is in Done or
archived, plus worktrees idle for more than --idle-days days, when their branch
is fully merged (patch-equivalent in the base branch), plus orphan directories
under the boards' worktree roots. Worktrees with uncommitted changes, untracked
files are kept with a warning. A ticket in Done with no active session whose
branch has unmerged commits loses only its folder: the branch is kept, and
starting a session recreates the worktree. It is kept whole if it holds
ignored files beyond build output and dependency folders. Other worktrees with
unmerged commits are kept. Tickets not in Done or archived are only considered with --idle-days; idle is measured from the newest
of the session timestamps and any file mtime in the worktree.

Only the board director or user may prune. Without --board, every board is
pruned. With --dry-run nothing is removed: each path is listed with its size
and why it would be kept or removed. Use "kanban worktree report" for a
read-only lifecycle report.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateWorktreeIdleDays(wpIdleDays); err != nil {
				return err
			}
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			c := client.New(url, nil)
			argsReq := client.PruneWorktreesArgs{DryRun: wpDryRun, IdleDays: wpIdleDays}
			if strings.TrimSpace(wpBoard) != "" {
				id, err := c.ResolveBoardID(ctx, strings.TrimSpace(wpBoard))
				if err != nil {
					return err
				}
				argsReq.Board = id
			}
			res, err := c.PruneWorktrees(ctx, argsReq)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if wpJSON {
				return writeJSONOut(out, res)
			}
			printWorktrees(out, res, "nothing to prune")
			return nil
		},
	}
	prune.Flags().StringVar(&wpBoard, "board", "", "Board id or slug to prune (default: all boards)")
	prune.Flags().BoolVar(&wpDryRun, "dry-run", false, "List paths, sizes and reasons without removing anything")
	prune.Flags().IntVar(&wpIdleDays, "idle-days", 0, "Also consider worktrees idle for at least N days (0 disables)")
	prune.Flags().BoolVar(&wpJSON, "json", false, "Print the result as JSON")
	parent.AddCommand(prune)

	var (
		rpBoard    string
		rpIdleDays int
		rpJSON     bool
	)
	report := &cobra.Command{
		Use:   "report",
		Short: "Report Done, archived and idle worktrees and what prune would do",
		Long: `Read-only lifecycle report: runs the same selection and safety checks as
"kanban worktree prune" without removing anything. Done and archived tickets'
worktrees are listed, plus worktrees idle for more than --idle-days days.
A Done ticket whose branch has unmerged commits is listed as "remove folder,
keep branch"; dirty worktrees are listed as kept with the reason. The last line
totals what prune would free.

Only the board director or user may run it. Without --board, every board is
reported.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateWorktreeIdleDays(rpIdleDays); err != nil {
				return err
			}
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			c := client.New(url, nil)
			argsReq := client.PruneWorktreesArgs{IdleDays: rpIdleDays}
			if strings.TrimSpace(rpBoard) != "" {
				id, err := c.ResolveBoardID(ctx, strings.TrimSpace(rpBoard))
				if err != nil {
					return err
				}
				argsReq.Board = id
			}
			res, err := c.ReportWorktrees(ctx, argsReq)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if rpJSON {
				return writeJSONOut(out, res)
			}
			printWorktrees(out, res, "nothing to report")
			return nil
		},
	}
	report.Flags().StringVar(&rpBoard, "board", "", "Board id or slug to report (default: all boards)")
	report.Flags().IntVar(&rpIdleDays, "idle-days", 0, "Also include worktrees idle for at least N days (0 disables)")
	report.Flags().BoolVar(&rpJSON, "json", false, "Print the result as JSON")
	parent.AddCommand(report)
	return parent
}
