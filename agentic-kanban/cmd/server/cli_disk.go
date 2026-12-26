package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/disk"
	"github.com/jmelahman/kanban/internal/filesync"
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
		Long: fmt.Sprintf(`Clear named items, or the cheapest to rebuild until --until GB are free.

--until leaves items with a high rebuild cost (rebuild_cost >= %d) alone;
if the target cannot be reached without them, it clears the cheaper items,
stops, and prints the costly items left with their size and rebuild cost.
Name a costly item directly to clear it.`, disk.HighRebuildCost),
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
	clearCmd.Flags().Float64Var(&args.UntilGB, "until", 0, fmt.Sprintf("Clear cheap items until this many GB are free (leaves rebuild_cost >= %d alone)", disk.HighRebuildCost))
	clearCmd.Flags().BoolVar(&args.DryRun, "dry-run", false, "Say what would be cleared and remove nothing")
	clearCmd.Flags().BoolVar(&clearJSON, "json", false, "Print the result as JSON")

	parent.AddCommand(report, clearCmd, diskAllowCmd(&serverURL))
	return parent
}

// diskAllowCmd writes the user's approval. It has no API route, and the file
// sits where no sandbox can write. The server is only asked which boards there
// are.
func diskAllowCmd(serverURL *string) *cobra.Command {
	var forget bool
	cmd := &cobra.Command{
		Use:   "allow [project dir]",
		Short: "Approve the boards' clearable places and excuse uninspectable processes (user only)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Getenv("KANBAN_SESSION_ID") != "" || os.Getenv("KANBAN_ACTOR") != "" {
				return errors.New("only the user may approve clearable places; run this in your own shell")
			}
			every := len(args) == 0
			var roots []string
			if every {
				var err error
				if roots, err = boardRoots(cmd.Context(), resolveURL(cmd, *serverURL)); err != nil {
					return fmt.Errorf("list the boards (to approve one without the server, give its project folder): %w", err)
				}
			} else {
				root, err := filepath.Abs(args[0])
				if err != nil {
					return err
				}
				roots = []string{root}
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			path, err := disk.ApprovalsPath()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			var places []board.Clearable
			failed := 0
			for _, root := range roots {
				file := filepath.Join(root, board.Dir, "board.json")
				listed, withdrew, err := approveProject(path, root, home)
				switch {
				case every && errors.Is(err, board.ErrNoBoard):
				case err != nil && !every:
					return fmt.Errorf("%s: %w", file, err)
				case err != nil:
					failed++
					fmt.Fprintf(out, "not approved, and earlier approvals are left as they were: %s: %v\n", file, err)
				case len(listed) == 0:
					fmt.Fprintf(out, "%s declares no clearable places: the list goes under \"clearable\" (see docs/guide/disk.md)\n", file)
					if withdrew {
						fmt.Fprintf(out, "  earlier approvals for %s are withdrawn\n", root)
					}
				default:
					fmt.Fprintf(out, "approved for %s, from %s, in %s:\n", root, file, path)
					printPlaces(out, listed)
					places = append(places, listed...)
				}
			}
			if len(places) == 0 {
				if forget {
					if err := disk.ForgetExcused(path); err != nil {
						return err
					}
					fmt.Fprintln(out, "dropped the excused process names")
				}
				return errors.New("nothing was approved, so nothing can be cleared: " +
					"list places under \"clearable\" in a project's .board/board.json (docs/guide/disk.md) and run this again")
			}
			recorded, added, refused, err := disk.Excuse(path, "/proc", places, forget)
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
			if failed > 0 {
				return fmt.Errorf("%d project(s) were not approved; see above", failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&forget, "forget-processes", false, "Drop the process names excused before")
	return cmd
}

// boardRoots lists the project folders of the server's boards.
func boardRoots(ctx context.Context, serverURL string) ([]string, error) {
	boards, err := client.New(serverURL, nil).ListBoards(ctx)
	if err != nil {
		return nil, err
	}
	var roots []string
	for _, b := range boards {
		root := filesync.Root(&db.Board{Kind: b.Kind, RepoPath: b.RepoPath, ProjectDir: b.ProjectDir})
		if root != "" && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots, nil
}

// approveProject records what the project's board.json declares. With nothing
// declared it withdraws what was approved before and reports whether it did.
func approveProject(path, root, home string) (places []board.Clearable, withdrew bool, err error) {
	files, err := board.Open(root)
	if err != nil {
		return nil, false, err
	}
	b, err := files.Board()
	if err != nil {
		return nil, false, err
	}
	if len(b.Clearable) == 0 {
		withdrew, err = disk.Withdraw(path, root)
		return nil, withdrew, err
	}
	return b.Clearable, false, disk.Approve(path, root, home, b.Clearable)
}

func printPlaces(out io.Writer, places []board.Clearable) {
	for _, c := range places {
		made := ""
		if c.ToolMade {
			made = ", tool-made: .keep and backup names below the first level are ignored"
		}
		fmt.Fprintf(out, "  %s: %s (keeps newest %d, rebuild cost %d, busy: %s%s)\n",
			c.Name, c.Path, c.KeepNewest, c.RebuildCost, strings.Join(c.Busy, " "), made)
	}
}

func printDisk(out io.Writer, res disk.Result, clearing bool) {
	if res.Notice != "" {
		fmt.Fprintln(out, res.Notice)
	}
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
		var notes []string
		if it.Reason != "" {
			notes = append(notes, it.Reason)
		}
		if it.Costly && !clearing {
			notes = append(notes, fmt.Sprintf("costly: rebuild cost %d, --until skips it", it.Cost))
		}
		if len(notes) > 0 {
			fmt.Fprintf(out, " (%s)", strings.Join(notes, "; "))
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
