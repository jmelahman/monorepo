package server

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// ---------- column ----------

func columnCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "column",
		Short: "Column-level operations",
		Long:  `Column-level operations. Find column ids with "kanban board state".`,
	}
	addServerFlag(parent, &serverURL)

	archiveAll := &cobra.Command{
		Use:   "archive-all <id>",
		Short: "Archive every ticket in a column (numeric column id)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "column id")
			if err != nil {
				return err
			}
			return runColumnArchiveAll(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), id)
		},
	}

	parent.AddCommand(archiveAll)
	return parent
}

func runColumnArchiveAll(ctx context.Context, url string, out io.Writer, columnID int64) error {
	if err := client.New(url, nil).ArchiveColumnTickets(ctx, columnID); err != nil {
		return err
	}
	fmt.Fprintf(out, "archived all tickets in column %d\n", columnID)
	return nil
}
