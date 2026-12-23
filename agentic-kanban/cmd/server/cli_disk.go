package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/disk"
)

func diskCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "disk",
		Short: "See what takes disk space and clear what may safely go",
		Long: `See what takes disk space and clear what may safely go.

Only places a board declares in board.json ("clearable") and the user has
approved with "kanban disk allow" are ever cleared. The server refuses the
rest, whoever asks.`,
	}
	addServerFlag(parent, &serverURL)

	var asJSON bool
	report := &cobra.Command{
		Use:   "report",
		Short: "List the biggest things, and whether each may be cleared or why not",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, err := client.New(resolveURL(cmd, serverURL), nil).DiskReport(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				return writeJSONOut(cmd.OutOrStdout(), res)
			}
			printDisk(cmd.OutOrStdout(), res, false)
			return nil
		},
	}
	report.Flags().BoolVar(&asJSON, "json", false, "Print the result as JSON")

	var args client.ClearDiskArgs
	var clearJSON bool
	clearCmd := &cobra.Command{
		Use:   "clear [item]...",
		Short: "Clear named items, or the cheapest to rebuild until enough is free",
		RunE: func(cmd *cobra.Command, items []string) error {
			if (len(items) == 0) == (args.UntilGB <= 0) {
				return errors.New("name items, or pass --until <free GB>, not both")
			}
			wd, err := os.Getwd()
			if err != nil {
				return err
			}
			args.Items = nil
			for _, item := range items {
				// Joined as text: cleaning "link/.." here would name a
				// different thing from the one the server resolves.
				if !filepath.IsAbs(item) {
					item = wd + string(filepath.Separator) + item
				}
				args.Items = append(args.Items, item)
			}
			res, err := client.New(resolveURL(cmd, serverURL), nil).ClearDisk(cmd.Context(), args)
			if err != nil {
				return err
			}
			if clearJSON {
				return writeJSONOut(cmd.OutOrStdout(), res)
			}
			printDisk(cmd.OutOrStdout(), res, true)
			return nil
		},
	}
	clearCmd.Flags().Float64Var(&args.UntilGB, "until", 0, "Clear until this many GB are free")
	clearCmd.Flags().BoolVar(&args.DryRun, "dry-run", false, "Say what would be cleared and remove nothing")
	clearCmd.Flags().BoolVar(&clearJSON, "json", false, "Print the result as JSON")

	parent.AddCommand(report, clearCmd, diskAllowCmd())
	return parent
}

// diskAllowCmd writes the user's approval. It has no API route, and the file
// sits where no sandbox can write.
func diskAllowCmd() *cobra.Command {
	var forget bool
	cmd := &cobra.Command{
		Use:   "allow [project dir]",
		Short: "Approve a board's clearable places and excuse uninspectable processes (user only)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Getenv("KANBAN_SESSION_ID") != "" || os.Getenv("KANBAN_ACTOR") != "" {
				return errors.New("only the user may approve clearable places; run this in your own shell")
			}
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			root, err := filepath.Abs(dir)
			if err != nil {
				return err
			}
			files, err := board.Open(root)
			if err != nil {
				return err
			}
			b, err := files.Board()
			if err != nil {
				return err
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			path, err := disk.ApprovalsPath()
			if err != nil {
				return err
			}
			if err := disk.Approve(path, root, home, b.Clearable); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(b.Clearable) == 0 {
				fmt.Fprintf(out, "%s declares no clearable places; earlier approvals for it are withdrawn\n", root)
			} else {
				fmt.Fprintf(out, "approved for %s, in %s:\n", root, path)
			}
			for _, c := range b.Clearable {
				made := ""
				if c.ToolMade {
					made = ", tool-made: .keep and backup names below the first level are ignored"
				}
				fmt.Fprintf(out, "  %s: %s (keeps newest %d, rebuild cost %d, busy: %s%s)\n",
					c.Name, c.Path, c.KeepNewest, c.RebuildCost, strings.Join(c.Busy, " "), made)
			}
			recorded, added, refused, err := disk.Excuse(path, "/proc", b.Clearable, forget)
			if err != nil {
				return err
			}
			if len(added) > 0 {
				fmt.Fprintf(out, "excused now, as they cannot be inspected: %s\n", strings.Join(added, ", "))
			}
			if len(recorded) > 0 {
				fmt.Fprintf(out, "recorded in %s: kanban disk clears while processes named %s run, without knowing what they use (--forget-processes drops them)\n",
					path, strings.Join(recorded, ", "))
			}
			for _, r := range refused {
				fmt.Fprintf(out, "not excused, so nothing is cleared while it runs: %s\n", r)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&forget, "forget-processes", false, "Drop the process names excused before")
	return cmd
}

func printDisk(out io.Writer, res disk.Result, clearing bool) {
	if res.Blocked != "" {
		fmt.Fprintln(out, res.Blocked)
	}
	for _, it := range res.Items {
		state := "keep"
		switch {
		case it.Removed:
			state = "removed"
		case it.Clearable && clearing:
			state = "would remove"
		case it.Clearable:
			state = "clearable"
		}
		age := "-"
		if !it.Modified.IsZero() {
			age = fmt.Sprintf("%dd", int(time.Since(it.Modified).Hours()/24))
		}
		fmt.Fprintf(out, "%-12s %8.2f GB %5s  %-20s %s", state, float64(it.Size)/float64(disk.GB), age, it.Made, it.Path)
		if it.Reason != "" {
			fmt.Fprintf(out, " (%s)", it.Reason)
		}
		fmt.Fprintln(out)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(out, "warning: %s\n", w)
	}
	if len(res.Items) == 0 {
		fmt.Fprintln(out, "nothing listed")
	}
	if clearing {
		verb := "freed"
		if res.DryRun {
			verb = "would free"
		}
		fmt.Fprintf(out, "%s %.2f GB; ", verb, float64(res.FreedBytes)/float64(disk.GB))
	}
	fmt.Fprintf(out, "%.2f GB free\n", float64(res.FreeBytes)/float64(disk.GB))
}
