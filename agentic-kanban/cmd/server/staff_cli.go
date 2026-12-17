package server

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// staffCmd groups commands for a board's long-running staff agents.
func staffCmd() *cobra.Command {
	var (
		serverURL string
		boardID   int64
	)
	parent := &cobra.Command{
		Use:   "staff",
		Short: "Message a board's long-running staff agents",
		Long: `Talk to the specialist staff agents configured in the board's
board.json beside its director, such as a scout. The board's director starts
and restores them along with itself.`,
	}
	addServerFlag(parent, &serverURL)

	var (
		prompt      string
		promptStdin bool
		asJSON      bool
	)
	send := &cobra.Command{
		Use:   "send <name>",
		Short: "Type a message into a staff agent's running terminal",
		Long: `Type a message into the named staff agent's running terminal and press
Enter. Use --prompt-stdin to read the message from stdin so it can span
multiple lines; it is sent as one bracketed paste followed by Enter.`,
		Example: `  kanban staff send scout --board 3 --prompt "scope fix-guardrail"
  kanban staff send scout --board 3 --prompt-stdin --json <<'EOF'
scope fix-guardrail
EOF`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := envBoard(boardID)
			if err != nil {
				return err
			}
			if promptStdin {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				prompt = string(b)
			}
			if strings.TrimSpace(prompt) == "" {
				return errors.New("prompt is required (--prompt or --prompt-stdin)")
			}
			name := args[0]
			if err := client.New(resolveURL(cmd, serverURL), nil).SendStaff(cmd.Context(), id, name, prompt); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return writeJSONOut(out, struct {
					BoardID int64  `json:"board_id"`
					Name    string `json:"name"`
					Sent    bool   `json:"sent"`
				}{BoardID: id, Name: name, Sent: true})
			}
			fmt.Fprintf(out, "sent to staff %s on board %d\n", name, id)
			return nil
		},
	}
	send.Flags().Int64Var(&boardID, "board", 0, "Board id (default $KANBAN_BOARD_ID)")
	send.Flags().StringVar(&prompt, "prompt", "", "What to tell the staff agent")
	send.Flags().BoolVar(&promptStdin, "prompt-stdin", false, "Read the prompt from stdin")
	send.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	parent.AddCommand(send)
	return parent
}
