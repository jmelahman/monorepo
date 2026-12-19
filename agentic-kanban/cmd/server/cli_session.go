package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// ---------- session ----------

func sessionCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "session",
		Short: "Manage agent sessions",
		Long: `Manage agent sessions. These subcommands take a session id, except ensure
and run, which take a ticket.`,
	}
	addServerFlag(parent, &serverURL)

	var (
		seTicket  string
		seBoard   int64
		seHarness string
		seJSON    bool
	)
	ensure := &cobra.Command{
		Use:   "ensure",
		Short: "Ensure a session exists for a ticket (create if absent)",
		Long: `Ensure a session exists for a ticket, creating it if absent. --ticket takes a
ticket id, or a slug on --board (default $KANBAN_BOARD_ID). --harness sets the
harness the session's agent runs before it starts.`,
		Example: `  kanban session ensure --ticket fix-guardrail --harness claude
  kanban session ensure --ticket 42`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSessionEnsure(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), seBoard, seTicket, seHarness, seJSON)
		},
	}
	ensure.Flags().StringVar(&seTicket, "ticket", "", "Ticket id, or slug on --board (required)")
	ensure.Flags().Int64Var(&seBoard, "board", 0, "Board id for a ticket slug (default $KANBAN_BOARD_ID)")
	ensure.Flags().StringVar(&seHarness, "harness", "", "Harness the session's agent runs, such as claude, agy, opencode or codex (default: unchanged)")
	ensure.Flags().BoolVar(&seJSON, "json", false, "Print the full session JSON instead of a one-line summary")
	_ = ensure.MarkFlagRequired("ticket")

	start := sessionLifecycleCmd("start", "Start a stopped session", &serverURL,
		func(c *client.Client, ctx context.Context, id int64) (json.RawMessage, error) {
			return c.StartSession(ctx, id)
		})
	restart := sessionLifecycleCmd("restart", "Restart a session", &serverURL,
		func(c *client.Client, ctx context.Context, id int64) (json.RawMessage, error) {
			return c.RestartSession(ctx, id)
		})

	stop := &cobra.Command{
		Use:   "stop <id>",
		Short: "Stop a running session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "session id")
			if err != nil {
				return err
			}
			if err := client.New(resolveURL(cmd, serverURL), nil).StopSession(cmd.Context(), id); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "stopped session %d\n", id)
			return nil
		},
	}

	parent.AddCommand(ensure, start, stop, restart)
	parent.AddCommand(sessionAgentCmds(&serverURL)...)
	return parent
}

// runSessionEnsure ensures a ticket's session. A numeric ticket with no
// --board is a ticket id; anything else is looked up on the board.
func runSessionEnsure(ctx context.Context, url string, out io.Writer, boardID int64, ticket, harnessID string, asJSON bool) error {
	c := client.New(url, nil)
	var raw json.RawMessage
	if id, err := strconv.ParseInt(ticket, 10, 64); err == nil && boardID == 0 {
		raw, err = c.EnsureSessionHarness(ctx, id, harnessID)
		if err != nil {
			return err
		}
	} else {
		board, err := envBoard(boardID)
		if err != nil {
			return fmt.Errorf("ticket %q: %w", ticket, err)
		}
		if raw, err = c.EnsureBoardSession(ctx, board, ticket, harnessID); err != nil {
			return err
		}
	}
	return printSessionSummary(out, raw, asJSON)
}

// sessionLifecycleCmd builds start/restart subcommands (positional session
// id, --json flag) that return the session body.
func sessionLifecycleCmd(use, short string, serverURL *string, action func(c *client.Client, ctx context.Context, id int64) (json.RawMessage, error)) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   use + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "session id")
			if err != nil {
				return err
			}
			raw, err := action(client.New(resolveURL(cmd, *serverURL), nil), cmd.Context(), id)
			if err != nil {
				return err
			}
			return printSessionSummary(cmd.OutOrStdout(), raw, asJSON)
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "Print the full session JSON instead of a one-line summary")
	return c
}

func printSessionSummary(out io.Writer, raw json.RawMessage, asJSON bool) error {
	if asJSON {
		_, err := fmt.Fprintln(out, string(raw))
		return err
	}
	var s struct {
		ID                int64  `json:"id"`
		TicketID          int64  `json:"ticket_id"`
		Status            string `json:"status"`
		Branch            string `json:"branch_name"`
		Harness           string `json:"harness"`
		WorktreeCleanedAt *int64 `json:"worktree_cleaned_at,omitempty"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		_, perr := fmt.Fprintln(out, string(raw))
		return perr
	}
	if s.Harness == "" {
		s.Harness = "default"
	}
	status := s.Status
	if s.WorktreeCleanedAt != nil {
		status = "cleaned up"
	}
	fmt.Fprintf(out, "session #%d ticket=%d status=%s branch=%s harness=%s\n", s.ID, s.TicketID, status, s.Branch, s.Harness)
	return nil
}
