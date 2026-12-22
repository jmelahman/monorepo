package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/spf13/cobra"
)

func workerLimitsCmd() *cobra.Command {
	var server, total string
	var harnesses []string
	var asJSON bool
	root := &cobra.Command{
		Use:   "worker-limits",
		Short: "Show or set how many workers may run across all boards",
		Long: `Show or set how many workers may run at once across all boards.

These limits add to each board's own ("kanban board update --max-sessions" and
"--harness-limit"): a worker starts only when its board and these limits all
have room. With none set, only the boards' own limits apply. Lowering a limit
doesn't stop workers that are running.

Without a subcommand it prints the limits and how many workers they count now.`,
		Example: `  kanban worker-limits
  kanban worker-limits set --total 8 --harness claude=4 --harness agy=2
  kanban worker-limits set --harness claude=none`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			limits, err := client.New(resolveURL(cmd, server), nil).WorkerLimits(cmd.Context())
			if err != nil {
				return err
			}
			return printWorkerLimits(cmd.OutOrStdout(), limits, asJSON)
		},
	}
	addServerFlag(root, &server)
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "Print JSON")
	set := &cobra.Command{
		Use:   "set [--total N] [--harness HARNESS=N]...",
		Short: "Set or remove limits across all boards",
		Long: `Set limits on the workers running at once across all boards. A number sets a
limit, 0 allows no workers, and "none" removes the limit. Limits you don't name
stay as they are.

Only the user can change these: a director or worker is refused.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			patch := map[string]any{}
			if cmd.Flags().Changed("total") {
				n, limited, err := parseWorkerLimit(total)
				if err != nil {
					return fmt.Errorf("invalid --total %q: %w", total, err)
				}
				patch["total"] = nil
				if limited {
					patch["total"] = n
				}
			}
			if len(harnesses) > 0 {
				caps := map[string]any{}
				for _, spec := range harnesses {
					id, value, ok := strings.Cut(spec, "=")
					if !ok {
						return fmt.Errorf("invalid --harness %q: want HARNESS=N or HARNESS=none", spec)
					}
					n, limited, err := parseWorkerLimit(value)
					if err != nil {
						return fmt.Errorf("invalid --harness %q: %w", spec, err)
					}
					caps[strings.TrimSpace(id)] = nil
					if limited {
						caps[strings.TrimSpace(id)] = n
					}
				}
				patch["harnesses"] = caps
			}
			if len(patch) == 0 {
				return errors.New("nothing to set: give --total or --harness")
			}
			limits, err := client.New(resolveURL(cmd, server), nil).SetWorkerLimits(cmd.Context(), patch)
			if err != nil {
				return err
			}
			return printWorkerLimits(cmd.OutOrStdout(), limits, asJSON)
		},
	}
	set.Flags().StringVar(&total, "total", "", "Most workers of any harness across all boards: a number, or none")
	set.Flags().StringArrayVar(&harnesses, "harness", nil, "Most workers of one harness across all boards, as HARNESS=N or HARNESS=none (repeatable)")
	root.AddCommand(set)
	return root
}

// parseWorkerLimit reads a limit: a number, or "none" for no limit (limited is
// false).
func parseWorkerLimit(s string) (n int, limited bool, err error) {
	s = strings.TrimSpace(s)
	if s == "none" {
		return 0, false, nil
	}
	n, err = strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false, errors.New(`want a whole number from 0 up, or "none" for no limit`)
	}
	return n, true, nil
}

func printWorkerLimits(w io.Writer, limits client.WorkerLimits, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(limits)
	}
	line := func(name string, l client.WorkerLimit) {
		if l.Limit == nil {
			fmt.Fprintf(w, "%s: %d running, no limit across all boards\n", name, l.Used)
			return
		}
		fmt.Fprintf(w, "%s: %d/%d running across all boards\n", name, l.Used, *l.Limit)
	}
	line("all workers", limits.Total)
	for _, id := range slices.Sorted(maps.Keys(limits.Harnesses)) {
		if l := limits.Harnesses[id]; l.Limit != nil || l.Used > 0 {
			line(id, l)
		}
	}
	return nil
}
