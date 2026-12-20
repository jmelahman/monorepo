package server

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/spf13/cobra"
)

func harnessCmd() *cobra.Command {
	var server, until string
	root := &cobra.Command{
		Use:   "harness",
		Short: "Manage server-wide harness limit overrides",
	}
	addServerFlag(root, &server)
	cl := func(cmd *cobra.Command) *client.Client { return client.New(resolveURL(cmd, server), nil) }
	limit := &cobra.Command{
		Use:   "limit <id> --until <time>",
		Short: "Block new dispatches on all boards until a timestamp",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			t, err := time.Parse(time.RFC3339, until)
			if err != nil {
				t, err = time.Parse("2006-01-02T15:04Z07:00", until)
			}
			if t.IsZero() && err == nil {
				return errors.New("--until must be in the future")
			}
			if err != nil {
				return fmt.Errorf("--until requires a timestamp with zone, e.g. 2026-12-21T22:08Z: %w", err)
			}
			return cl(cmd).SetHarnessLimit(cmd.Context(), args[0], t)
		},
	}
	limit.Flags().StringVar(&until, "until", "", "Reset time with timezone")
	remove := &cobra.Command{
		Use:   "clear <id>",
		Short: "Remove a manual limit on all boards",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cl(cmd).SetHarnessLimit(cmd.Context(), args[0], time.Time{})
		},
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List active manual limits on all boards",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			limits, err := cl(cmd).HarnessLimits(cmd.Context())
			if err != nil {
				return err
			}
			for _, id := range slices.Sorted(maps.Keys(limits)) {
				fmt.Fprintf(cmd.OutOrStdout(), "%s limited until %s\n", id, limits[id].UTC().Format(time.RFC3339))
			}
			return nil
		},
	}
	root.AddCommand(limit, remove, list)
	return root
}
