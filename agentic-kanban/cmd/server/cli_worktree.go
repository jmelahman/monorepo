package server

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// ---------- worktree ----------

func worktreeCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "worktree",
		Short: "Manage session worktrees",
	}
	addServerFlag(parent, &serverURL)

	var (
		wpBoard  string
		wpDryRun bool
		wpJSON   bool
	)
	prune := &cobra.Command{
		Use:   "prune",
		Short: "Remove merged worktrees for Done tickets and orphan worktree directories",
		Long: `Remove worktrees and branches for sessions whose ticket is in Done and
whose branch is fully merged (patch-equivalent in the base branch), plus
orphan directories under the boards' worktree roots. Worktrees with
uncommitted tracked changes or unmerged commits are kept with a warning;
untracked files don't block removal. Tickets not in Done are never touched.

Only the board director or user may prune. Without --board, every board is
pruned. With --dry-run nothing is removed: each path is listed with its size
and why it would be kept or removed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			c := client.New(url, nil)
			argsReq := client.PruneWorktreesArgs{DryRun: wpDryRun}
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
			for _, e := range res.Entries {
				action := "keep"
				switch {
				case e.Removed:
					action = "removed"
				case e.Action == "remove":
					action = "would remove"
				}
				fmt.Fprintf(out, "%s %s (%d bytes): %s\n", action, e.Path, e.Size, e.Reason)
			}
			for _, w := range res.Warnings {
				fmt.Fprintf(out, "warning: %s\n", w)
			}
			if len(res.Entries) == 0 {
				fmt.Fprintln(out, "nothing to prune")
			}
			return nil
		},
	}
	prune.Flags().StringVar(&wpBoard, "board", "", "Board id or slug to prune (default: all boards)")
	prune.Flags().BoolVar(&wpDryRun, "dry-run", false, "List paths, sizes and reasons without removing anything")
	prune.Flags().BoolVar(&wpJSON, "json", false, "Print the result as JSON")
	parent.AddCommand(prune)
	return parent
}
