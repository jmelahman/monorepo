package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/director"
)

// envBoard returns --board, or $KANBAN_BOARD_ID when the flag is unset.
func envBoard(id int64) (int64, error) {
	if id != 0 {
		return id, nil
	}
	if v := os.Getenv("KANBAN_BOARD_ID"); v != "" {
		return parseInt64(v, "$KANBAN_BOARD_ID")
	}
	return 0, errors.New("--board is required outside a director or session")
}

// envActor is $KANBAN_ACTOR, falling back to def.
func envActor(def string) string {
	if v := os.Getenv("KANBAN_ACTOR"); v != "" {
		return v
	}
	return def
}

// ---------- queue ----------

func queueCmd() *cobra.Command {
	var (
		serverURL string
		boardID   int64
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "queue",
		Short: "Show whether a board's work queue is running, stalled, or idle",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := envBoard(boardID)
			if err != nil {
				return err
			}
			q, err := client.New(resolveURL(cmd, serverURL), nil).Queue(cmd.Context(), id)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return writeJSONOut(out, q)
			}
			fmt.Fprintln(out, formatQueueLine(q))
			return nil
		},
	}
	addServerFlag(cmd, &serverURL)
	cmd.Flags().Int64Var(&boardID, "board", 0, "Board id (default $KANBAN_BOARD_ID)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

// formatHarnessSlots lists each harness's slot use in parentheses, such as
// " (agy 0/2, claude 1/2 here, 4/4 overall)". It is empty for no slots.
func formatHarnessSlots(slots map[string]client.HarnessSlot) string {
	if len(slots) == 0 {
		return ""
	}
	caps := make([]string, 0, len(slots))
	for _, id := range slices.Sorted(maps.Keys(slots)) {
		hs := slots[id]
		count := id + " " + hs.Count()
		if hs.UsageStatus != "" {
			count += " (" + hs.UsageStatus + ")"
		}
		caps = append(caps, count)
	}
	return " (" + strings.Join(caps, ", ") + ")"
}

func formatQueueLine(q client.QueueSummary) string {
	state := strings.ToUpper(q.State)
	if state == "" {
		state = "IDLE"
	}
	slotStr := state + " " + board.SlotCount(q.RunningWorkers, &q.Slots, q.GlobalUsed, q.GlobalLimit)
	slotStr += formatHarnessSlots(q.HarnessSlots)
	parts := []string{slotStr}
	if q.WaitingWorkers > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting", q.WaitingWorkers))
	}
	parts = append(parts, fmt.Sprintf("Queued %d", q.Queued()))
	line := strings.Join(parts, " · ")
	if q.Reason != "" {
		line += " — " + q.Reason
	}
	return line
}

// ---------- wait ----------

// defaultConsumer names a wait that gave no --consumer. A worker's is its
// session; otherwise it's $KANBAN_ACTOR (or cli) at the board, so each
// board's director keeps its own cursor even on the project boards a root
// director also waits on. The server marks a director under the same name.
func defaultConsumer(boardID int64) string {
	if v := os.Getenv("KANBAN_SESSION_ID"); v != "" {
		return "session-" + v
	}
	return activity.Consumer(envActor("cli"), boardID)
}

func waitCmd() *cobra.Command {
	var (
		serverURL string
		boardID   int64
		args      client.WaitArgs
		kinds     string
		timeout   time.Duration
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "wait",
		Short: "Block until something happens on a board",
		Long: `Block until something happens on a board, then print everything that happened
since this consumer last waited: ticket moves, notes, questions and answers,
finished jobs, and worker sessions that went idle, are waiting or failed.

Run it as a background command to wake on the board's events without polling.
It prints nothing and exits 0 when --timeout passes first. Your own edits
(--skip-actor, default $KANBAN_ACTOR) don't wake you.

Kinds: noted, moved, created, archived, asked, answered, job.done,
session.idle, session.finished, session.waiting, session.error, session.stopped.`,
		Example: `  kanban wait --timeout 30m
  kanban wait --event answered,job.done --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := envBoard(boardID)
			if err != nil {
				return err
			}
			args.BoardID = id
			// A director that runs its repo's other boards waits on them
			// too, unless --board picked one.
			if boardID == 0 {
				for v := range strings.SplitSeq(os.Getenv("KANBAN_PROJECT_BOARDS"), ",") {
					if p, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && p != id {
						args.Also = append(args.Also, p)
					}
				}
			}
			if kinds != "" {
				args.Kinds = strings.Split(kinds, ",")
			}
			if !cmd.Flags().Changed("skip-actor") {
				args.SkipActor = os.Getenv("KANBAN_ACTOR")
			}
			if args.Consumer == "" {
				args.Consumer = defaultConsumer(id)
			}
			ctx := cmd.Context()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			got, err := client.New(resolveURL(cmd, serverURL), nil).Wait(ctx, args)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				if got == nil {
					got = []client.Activity{}
				}
				return writeJSONOut(out, got)
			}
			for _, e := range got {
				fmt.Fprintln(out, describeActivity(e))
			}
			return nil
		},
	}
	addServerFlag(cmd, &serverURL)
	f := cmd.Flags()
	f.Int64Var(&boardID, "board", 0, "Board id (default $KANBAN_BOARD_ID)")
	f.StringVar(&kinds, "event", "", "Comma-separated kinds to wait for (default all)")
	f.StringVar(&args.SkipActor, "skip-actor", "", "Ignore edits by this actor (default $KANBAN_ACTOR)")
	f.StringVar(&args.Consumer, "consumer", "", "Name this waiter: each consumer sees every event once (default session-$KANBAN_SESSION_ID in a session, else $KANBAN_ACTOR@<board>, or cli@<board>)")
	f.DurationVar(&timeout, "timeout", 30*time.Minute, "Give up after this long; 0 waits forever")
	f.BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

func describeActivity(e client.Activity) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s", e.At.Local().Format("15:04:05"), e.Kind)
	if e.BoardID != 0 {
		fmt.Fprintf(&b, " board=%d", e.BoardID)
	}
	if e.Slug != "" {
		fmt.Fprintf(&b, " %s", e.Slug)
	}
	if e.SessionID != 0 {
		fmt.Fprintf(&b, " session=%d", e.SessionID)
	}
	if e.JobID != 0 {
		fmt.Fprintf(&b, " job=%d", e.JobID)
	}
	if e.State != "" {
		fmt.Fprintf(&b, " %s", e.State)
	}
	if e.Actor != "" {
		fmt.Fprintf(&b, " by %s", e.Actor)
	}
	if e.Text != "" {
		fmt.Fprintf(&b, ": %s", oneLine(e.Text, 200))
	}
	return b.String()
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "…"
	}
	return s
}

// ---------- session agents ----------

// sessionAgentCmds are the session subcommands a director drives workers with.
func sessionAgentCmds(serverURL *string) []*cobra.Command {
	cl := func(cmd *cobra.Command) *client.Client { return client.New(resolveURL(cmd, *serverURL), nil) }

	var (
		lsBoard  int64
		lsJSON   bool
		lsActive bool
		lsTicket string
	)
	list := &cobra.Command{
		Use:   "list",
		Short: "List a board's sessions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := envBoard(lsBoard)
			if err != nil {
				return err
			}
			c := cl(cmd)
			ss, err := c.BoardSessions(cmd.Context(), id)
			if err != nil {
				return err
			}
			ticketID := int64(0)
			if lsTicket != "" {
				ticketID, err = resolveSessionListTicket(cmd.Context(), c, id, lsTicket)
				if err != nil {
					return err
				}
			}
			filtered := ss[:0]
			for _, s := range ss {
				if lsActive && !sessionListActive(s) {
					continue
				}
				if ticketID != 0 && s.TicketID != ticketID {
					continue
				}
				filtered = append(filtered, s)
			}
			ss = filtered
			out := cmd.OutOrStdout()
			if lsJSON {
				return writeJSONOut(out, ss)
			}
			tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tTICKET\tACTIVITY\tHARNESS\tMODEL\tAGENT")
			for _, s := range ss {
				agent := "-"
				if s.AgentRunning {
					agent = "running"
				}
				fmt.Fprintf(tw, "%d\t%d\t%s\t%s\t%s\t%s\n", s.ID, s.TicketID, cmp.Or(s.Activity, s.Status), cmp.Or(s.AgentHarness, "-"), cmp.Or(s.AgentModel, s.Model, "-"), agent)
			}
			return tw.Flush()
		},
	}
	list.Flags().Int64Var(&lsBoard, "board", 0, "Board id (default $KANBAN_BOARD_ID)")
	list.Flags().BoolVar(&lsJSON, "json", false, "Print JSON")
	list.Flags().BoolVar(&lsActive, "active", false, "Only sessions whose agent hasn't exited (working, waiting, idle-running, reviewing)")
	list.Flags().StringVar(&lsTicket, "ticket", "", "Only this ticket's sessions (slug or id)")

	var (
		runBoard       int64
		runTicket      string
		runPrompt      string
		runHarness     string
		runModel       string
		runJSON        bool
		runPromptStdin bool
	)
	run := &cobra.Command{
		Use:   "run",
		Short: "Give a ticket to a worker agent",
		Long: `Give a ticket to a worker agent: start the ticket's session if it isn't
running and its agent with the prompt, or type the prompt into the agent that
already is. --harness picks the harness the session's agent runs (stopping one
running another harness); without it the session keeps its current one.
--model sets a persisted per-session model override for Claude Code, Codex and
Antigravity (agy). A running agent is restarted when the requested model
changes, and --model default clears the override so the session uses its
configured worker model (for Claude, the model in your settings.json). Use agy
models to list Antigravity model IDs; Claude accepts aliases such as opus or
sonnet and full model IDs. A model must be one word without whitespace and
must not start with "-".

The board's director.max_sessions caps how many agents run at once, and
director.harness_limits how many run each harness; a full cap is refused
(HTTP 429) naming the limit. Agents that have exited don't count. The limits
across all boards apply on top; see ` + "`kanban worker-limits`" + `.`,
		Example: `  kanban session run --ticket fix-guardrail --prompt "Read the ticket and do it."
  kanban session run --ticket fix-guardrail --harness claude --prompt "Read the ticket and do it."
  kanban session run --ticket fix-guardrail --harness codex --model gpt-5.2-codex --prompt "Read the ticket and do it."`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			id, err := envBoard(runBoard)
			if err != nil {
				return err
			}
			if runPromptStdin {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				runPrompt = string(b)
			}
			if strings.TrimSpace(runPrompt) == "" {
				return errors.New("non-empty prompt is required (--prompt or --prompt-stdin)")
			}
			res, err := cl(cmd).RunTicket(cmd.Context(), id, runTicket, runPrompt, runHarness, runModel)
			if err != nil {
				return err
			}
			if res.Warning != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+res.Warning)
			}
			out := cmd.OutOrStdout()
			if runJSON {
				return writeJSONOut(out, res)
			}
			verb := "sent to"
			if res.Started {
				verb = "started"
			}
			fmt.Fprintf(out, "%s session %d\n", verb, res.Session.ID)
			return nil
		},
	}
	run.Flags().Int64Var(&runBoard, "board", 0, "Board id (default $KANBAN_BOARD_ID)")
	run.Flags().StringVar(&runTicket, "ticket", "", "Ticket slug or id (required)")
	run.Flags().StringVar(&runPrompt, "prompt", "", "What to tell the agent")
	run.Flags().BoolVar(&runPromptStdin, "prompt-stdin", false, "Read the prompt from stdin")
	run.Flags().StringVar(&runHarness, "harness", "", "Harness the worker runs, such as claude, agy, opencode or codex (default: the session's current one)")
	run.Flags().StringVar(&runModel, "model", "", "Model override for a Claude, Codex or Antigravity (agy) worker, saved on the session; \"default\" clears it")
	run.Flags().BoolVar(&runJSON, "json", false, "Print JSON")
	_ = run.MarkFlagRequired("ticket")

	var (
		sendStdin     bool
		sendBoard     int64
		sendInterrupt bool
		sendAnswer    bool
	)
	send := &cobra.Command{
		Use:   "send <id> [text...]",
		Short: "Type a message into a session's running agent",
		Long: `Type a message into a session's running agent and press Enter. With
--stdin the message is read from stdin instead of the arguments, so it can
span multiple lines; it is sent as one bracketed paste followed by Enter.

It prints what became of the message:

  delivered  the agent was at its prompt and has it
  queued     a turn is running; the agent has NOT read it yet
  unknown    the server can't tell; check "kanban session screen"

While a permission prompt or other dialog is showing, it refuses and sends
nothing, so a message can't approve anything by accident. --answer says the
text is your answer to that dialog and types it.

--interrupt ends the running turn first (Escape for Claude Code and Codex,
Escape twice for OpenCode), then sends the message. At an idle prompt it
just sends. It refuses, sending nothing, while a permission prompt or other
dialog is showing, when it can't tell whether a turn is running, and for
harnesses with no safe interrupt (Antigravity).

--board is accepted for consistency with other session commands and ignored:
session ids are global, so the id identifies the session on its own.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("requires a session id")
			}
			if sendStdin {
				if len(args) > 1 {
					return errors.New("--stdin cannot be combined with message arguments")
				}
				return nil
			}
			if len(args) < 2 {
				return errors.New("requires a message argument or --stdin")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "session id")
			if err != nil {
				return err
			}
			var text string
			if sendStdin {
				b, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				text = string(b)
			} else {
				text = strings.Join(args[1:], " ")
			}
			if strings.TrimSpace(text) == "" {
				return errors.New("message is empty")
			}
			report, err := cl(cmd).SendSession(cmd.Context(), id, text, sendInterrupt, sendAnswer)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", report.Delivery, report.Detail)
			return nil
		},
	}
	send.Flags().BoolVar(&sendStdin, "stdin", false, "Read the message from stdin (multi-line, sent as one paste plus Enter)")
	send.Flags().BoolVar(&sendInterrupt, "interrupt", false, "End the running turn first, then send (refused while a permission prompt shows)")
	send.Flags().BoolVar(&sendAnswer, "answer", false, "The text answers the permission prompt or dialog on screen")
	send.MarkFlagsMutuallyExclusive("interrupt", "answer")
	send.Flags().Int64Var(&sendBoard, "board", 0, "Board id (accepted for consistency; session ids are global and --board is ignored)")

	var logN int
	logCmd := &cobra.Command{
		Use:   "log <id>",
		Short: "Print the last messages of a session's conversation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "session id")
			if err != nil {
				return err
			}
			turns, err := cl(cmd).SessionLog(cmd.Context(), id, logN)
			if err != nil {
				return err
			}
			printTurns(cmd.OutOrStdout(), turns)
			return nil
		},
	}
	logCmd.Flags().IntVarP(&logN, "n", "n", 10, "How many messages")

	var (
		screenLines int
		screenBoard int64
	)
	screen := &cobra.Command{
		Use:   "screen <id>",
		Short: "Print the bottom of a session agent's terminal",
		Long: `Print the bottom of the agent's terminal as plain text. --board is accepted
for consistency with other session commands and ignored: session ids are
global, so the id identifies the session on its own.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseInt64(args[0], "session id")
			if err != nil {
				return err
			}
			return cl(cmd).SessionScreen(cmd.Context(), id, screenLines, cmd.OutOrStdout())
		},
	}
	screen.Flags().IntVar(&screenLines, "lines", 40, "How many lines")
	screen.Flags().Int64Var(&screenBoard, "board", 0, "Board id (accepted for consistency; session ids are global and --board is ignored)")

	return []*cobra.Command{list, run, send, logCmd, screen}
}

// resolveSessionListTicket turns session list --ticket's slug or numeric id
// into a ticket id, asking the board state for a slug's id.
func resolveSessionListTicket(ctx context.Context, c *client.Client, boardID int64, ref string) (int64, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	raw, err := c.BoardState(ctx, boardID)
	if err != nil {
		return 0, err
	}
	var state struct {
		Tickets []struct {
			ID   int64  `json:"id"`
			Slug string `json:"slug"`
		} `json:"tickets"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return 0, fmt.Errorf("decode board state: %w", err)
	}
	for _, t := range state.Tickets {
		if t.Slug == ref {
			return t.ID, nil
		}
	}
	return 0, fmt.Errorf("ticket %q not found on board %d", ref, boardID)
}

// sessionListActive reports whether a session's agent hasn't exited.
func sessionListActive(s client.BoardSession) bool {
	if s.Status == "stopped" || s.Status == "error" {
		return false
	}
	if s.AgentRunning {
		return true
	}
	switch s.Activity {
	case "exited":
		return false
	case "reviewing":
		return true
	case "":
		switch s.Status {
		case "working", "idle", "awaiting_perm", "reviewing", "starting":
			return true
		}
		return false
	default:
		return true
	}
}

func printTurns(w io.Writer, turns []client.Turn) {
	for i, t := range turns {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "## %s\n%s\n", t.Role, strings.TrimSpace(t.Text))
	}
}

// ---------- pause everything ----------

func pauseCmd() *cobra.Command {
	return setPauseCmd("pause", "Pause everything: stop all directors and block new workers and auto-review", true)
}

func resumeCmd() *cobra.Command {
	return setPauseCmd("resume", "Resume everything: restart directors and allow new workers and auto-review", false)
}

func setPauseCmd(use, short string, paused bool) *cobra.Command {
	var serverURL string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := client.New(resolveURL(cmd, serverURL), nil).SetPaused(cmd.Context(), paused)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return writeJSONOut(out, st)
			}
			if st.Paused {
				fmt.Fprintln(out, "paused")
			} else {
				fmt.Fprintln(out, "running")
			}
			return nil
		},
	}
	addServerFlag(cmd, &serverURL)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
	return cmd
}

// ---------- director ----------

func directorCmd() *cobra.Command {
	var (
		serverURL string
		boardID   int64
	)
	parent := &cobra.Command{
		Use:   "director",
		Short: "Run a board's director agent",
		Long: `Run a board's director: an AI agent (Claude Code, Antigravity, Codex or OpenCode) at
the board's checkout that keeps the board moving. It turns .board/director.md into tickets, gives ready
tickets to worker agents, queues jobs, reviews the results and asks you what
only you can decide. Its budgets are board.json's "director" settings.`,
	}
	addServerFlag(parent, &serverURL)
	parent.PersistentFlags().Int64Var(&boardID, "board", 0, "Board id (default $KANBAN_BOARD_ID)")
	cl := func(cmd *cobra.Command) (*client.Client, int64, error) {
		id, err := envBoard(boardID)
		return client.New(resolveURL(cmd, serverURL), nil), id, err
	}
	statusCmd := func(use, short string, do func(context.Context, *client.Client, int64) (client.DirectorStatus, error)) *cobra.Command {
		var asJSON bool
		c := &cobra.Command{
			Use:   use,
			Short: short,
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				c, id, err := cl(cmd)
				if err != nil {
					return err
				}
				st, err := do(cmd.Context(), c, id)
				if err != nil {
					return err
				}
				if asJSON {
					return writeJSONOut(cmd.OutOrStdout(), st)
				}
				printDirector(cmd.OutOrStdout(), st)
				return nil
			},
		}
		c.Flags().BoolVar(&asJSON, "json", false, "Print JSON")
		return c
	}
	var (
		statusAllBoards bool
		statusJSON      bool
	)
	status := &cobra.Command{
		Use:   "status",
		Short: "Show whether the director runs, and its budgets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c := client.New(resolveURL(cmd, serverURL), nil)
			out := cmd.OutOrStdout()
			if statusAllBoards {
				summary, err := c.ResumedSummary(cmd.Context())
				if err != nil {
					return err
				}
				if statusJSON {
					return writeJSONOut(out, summary)
				}
				_, err = fmt.Fprint(out, summary.Text())
				return err
			}
			id, err := envBoard(boardID)
			if err != nil {
				return err
			}
			st, err := c.Director(cmd.Context(), id)
			if err != nil {
				return err
			}
			if statusJSON {
				return writeJSONOut(out, st)
			}
			printDirector(out, st)
			return nil
		},
	}
	status.Flags().BoolVar(&statusAllBoards, "all-boards", false, "Show the compact resumed-state summary for every board")
	status.Flags().BoolVar(&statusJSON, "json", false, "Print JSON")
	start := statusCmd("start", "Start the director, resuming its conversation",
		func(ctx context.Context, c *client.Client, id int64) (client.DirectorStatus, error) {
			return c.StartDirector(ctx, id)
		})
	stop := statusCmd("stop", "Stop the director and turn it off",
		func(ctx context.Context, c *client.Client, id int64) (client.DirectorStatus, error) {
			return c.StopDirector(ctx, id)
		})

	send := &cobra.Command{
		Use:   "send <text>...",
		Short: "Tell the director something",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, id, err := cl(cmd)
			if err != nil {
				return err
			}
			return c.SendDirector(cmd.Context(), id, strings.Join(args, " "))
		},
	}

	var logN int
	logCmd := &cobra.Command{
		Use:   "log",
		Short: "Print the director's last messages",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, id, err := cl(cmd)
			if err != nil {
				return err
			}
			turns, err := c.DirectorLog(cmd.Context(), id, logN)
			if err != nil {
				return err
			}
			printTurns(cmd.OutOrStdout(), turns)
			return nil
		},
	}
	logCmd.Flags().IntVarP(&logN, "n", "n", 10, "How many messages")

	var screenLines int
	screen := &cobra.Command{
		Use:   "screen",
		Short: "Print the bottom of the director's terminal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, id, err := cl(cmd)
			if err != nil {
				return err
			}
			return c.DirectorScreen(cmd.Context(), id, screenLines, cmd.OutOrStdout())
		},
	}
	screen.Flags().IntVar(&screenLines, "lines", 40, "How many lines")

	var detachKeys string
	attach := &cobra.Command{
		Use:   "attach",
		Short: "Attach your terminal to the director's agent",
		Long: `Attach your terminal to the board's director PTY at full terminal size.
If the director is not running, it is started first. Press the detach keys
(default ctrl-p,ctrl-q) to detach while leaving the director running.`,
		Example: `  kanban director attach
  kanban director attach --board 1`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			url := resolveURL(cmd, serverURL)
			id, err := resolveDirectorBoard(cmd.Context(), url, boardID)
			if err != nil {
				return err
			}
			return runDirectorAttach(cmd.Context(), url, cmd.OutOrStdout(), id, detachKeys)
		},
	}
	attach.Flags().StringVar(&detachKeys, "detach-keys", defaultDetachKeys, "Key sequence to detach without stopping the director (e.g. ctrl-p,ctrl-q or ctrl-])")

	parent.AddCommand(status, start, stop, attach, send, logCmd, screen)
	return parent
}

// resolveDirectorBoard picks the board for director commands that can infer it:
// --board, then $KANBAN_BOARD_ID, then board.default / current git repo.
func resolveDirectorBoard(ctx context.Context, url string, flagID int64) (int64, error) {
	if id, err := envBoard(flagID); err == nil {
		return id, nil
	}
	ident, err := resolveBoardIdent(ctx, url, nil)
	if err != nil {
		return 0, err
	}
	return parseInt64(ident, "board id")
}

func printDirector(w io.Writer, st client.DirectorStatus) {
	state := "off"
	switch {
	case st.Running:
		state = "running"
	case st.Enabled:
		state = "on, not running"
	}
	fmt.Fprintf(w, "board %d director: %s\n", st.BoardID, state)
	if st.Root != "" {
		fmt.Fprintf(w, "root: %s\n", st.Root)
	}
	if !st.Brief {
		fmt.Fprintln(w, "brief: none (write .board/director.md)")
	}
	sessions := fmt.Sprintf("%d sessions", st.Limits.MaxSessions)
	if len(st.Limits.HarnessLimits) > 0 {
		caps := make([]string, 0, len(st.Limits.HarnessLimits))
		for _, id := range slices.Sorted(maps.Keys(st.Limits.HarnessLimits)) {
			caps = append(caps, fmt.Sprintf("%s %d", id, st.Limits.HarnessLimits[id]))
		}
		sessions += " (" + strings.Join(caps, ", ") + ")"
	}
	fmt.Fprintf(w, "budgets: %s, %d jobs/hour\n", sessions, st.Limits.MaxJobsPerHour)
	if ws := st.WorkerSlots; ws != nil {
		fmt.Fprintf(w, "worker slots: %s%s\n",
			board.SlotCount(ws.Used, &ws.Limit, ws.GlobalUsed, ws.GlobalLimit), formatHarnessSlots(ws.HarnessSlots))
	}
	if st.Disk != nil {
		fmt.Fprintf(w, "disk: %s\n", director.FormatDiskSummary(
			st.Disk.FreeBytes, st.Disk.TotalBytes, st.Disk.LimitBytes,
			st.Disk.DoneWorktreesBytes, st.Disk.JobLogsBytes, st.Disk.CachesBytes,
		))
	}
}
