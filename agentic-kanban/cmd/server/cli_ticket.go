package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
)

// ticketCreateCmd builds `kanban ticket create`.
func ticketCreateCmd(serverURLp, boardIdentp *string) *cobra.Command {
	var (
		tcTitle, tcBody, tcColumn, tcDetachKeys, tcHarness string
		tcJSON, tcAttach                                   bool
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a ticket, interactively when run without --title, and drop into its agent",
		Example: `  # Describe the task, then work with the agent.
  kanban ticket create

  # Create it but stay in your shell.
  kanban ticket create --attach=false

  # From a script.
  kanban ticket create --board playground --title "Wire CI" --column Doing`,
		Long: `Create a ticket on a board.

Without --board the board is the board.default config key, else it is
inferred from the git repo containing the current directory (an error if
zero or several boards use that repo).

Without --title, a terminal form asks for a title and an optional
description; on submit the ticket is created, its session is started, and
your terminal attaches to the agent running in its sandbox (see
"kanban ticket attach"). The form's Harness row picks which agent CLI the
session launches: Tab to it and use Left/Right to cycle. With --title the
command is non-interactive and only prints the created ticket unless
--attach is also given; --harness picks the agent there.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			serverURL, boardIdent := *serverURLp, *boardIdentp
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			out := cmd.OutOrStdout()

			board, err := resolveBoardIdent(ctx, url, boardArgs(boardIdent))
			if err != nil {
				return err
			}

			interactive := strings.TrimSpace(tcTitle) == ""
			attach := tcAttach
			if !cmd.Flags().Changed("attach") {
				attach = interactive
			}
			// Both the form and the attach need a real terminal; say so
			// before creating anything rather than half-way through.
			if interactive && !stdinIsTerminal() {
				return errors.New("--title is required when not running in an interactive terminal")
			}
			if attach && !stdinIsTerminal() {
				return errors.New("--attach needs an interactive terminal on stdin and stdout")
			}
			if tcHarness != "" && !attach {
				return errors.New("--harness needs --attach: the harness is picked when the ticket's session starts")
			}
			if err := validateHarnessFlag(ctx, url, tcHarness); err != nil {
				return err
			}
			a := client.CreateTicketArgs{Board: board, Title: tcTitle, Body: tcBody, Column: tcColumn}
			harnessID := tcHarness
			if interactive {
				label, err := boardLabel(ctx, url, board)
				if err != nil {
					return err
				}
				// The harness row only means something when we go on to
				// start the session and attach to its agent.
				var opts *harnessOptions
				if attach {
					if opts, err = loadHarnessOptions(ctx, url, board); err != nil {
						return err
					}
				}
				res, ok, err := promptTicketForm(label, tcBody, opts, tcHarness)
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("cancelled; no ticket created")
				}
				a.Title, a.Body = res.Title, res.Body
				harnessID = formHarness(opts, tcHarness, res.Harness)
			}

			id, err := runTicketCreate(ctx, url, out, a, tcJSON)
			if err != nil {
				return err
			}
			if !attach {
				return nil
			}
			return runTicketAttach(ctx, url, out, id, "agent", tcDetachKeys, harnessID)
		},
	}
	create.Flags().StringVar(&tcTitle, "title", "", "Ticket title (omit to be prompted)")
	create.Flags().StringVar(&tcBody, "body", "", "Ticket body / description (pre-fills the prompt when --title is omitted)")
	create.Flags().StringVar(&tcColumn, "column", "", "Column name or id (default: leftmost column)")
	create.Flags().BoolVar(&tcJSON, "json", false, "Print the full ticket JSON instead of a one-line summary")
	create.Flags().BoolVar(&tcAttach, "attach", false, "Start the ticket's session and attach to its agent after creating (default: true when prompted, false with --title)")
	create.Flags().StringVar(&tcDetachKeys, "detach-keys", defaultDetachKeys, "Key sequence that detaches from the agent, docker-style (e.g. ctrl-p,ctrl-q or ctrl-])")
	create.Flags().StringVar(&tcHarness, "harness", "", "Agent harness for the ticket's session, e.g. claude, agy, opencode or codex (default: the user/project harness; needs --attach)")
	return create
}

// ticketAttachCmd builds `kanban ticket attach`.
func ticketAttachCmd(serverURLp, boardIdentp *string) *cobra.Command {
	var (
		taDetachKeys, taHarness string
		taShell                 bool
	)
	attach := &cobra.Command{
		Use:   "attach [id]",
		Short: "Attach your terminal to a ticket's agent (starting its session if needed)",
		Long: `Attach the current terminal to the agent running in a ticket's session
container, the same PTY the web UI shows. The session is created and
started first if it isn't running. Input is forwarded as typed; the
terminal size follows your window.

Without an id, the board's open tickets are listed for you to pick from:
the board is the board.default config key, else it is inferred from the
git repo containing the current directory (an error if zero or several
boards use that repo) unless --board names one. Typing narrows the list;
Enter attaches, Esc cancels. Left/Right cycle the agent harness for the
highlighted ticket.

Picking a different harness (in the list, or with --harness) stores it on
the ticket's session. If its agent is already running under another
harness, that agent is stopped (hung up, then killed if it lingers) and the
new one launched; the container, worktree and shell are left alone.

Detaching (default ctrl-p,ctrl-q) leaves the agent running — reattach any
time, or keep using it from the web UI. With --shell an interactive login
shell in the container is attached instead of the agent.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			serverURL, boardIdent := *serverURLp, *boardIdentp
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			// A bad --detach-keys would only fail after the list; reject it
			// before anything is fetched or drawn.
			if _, err := parseDetachKeys(taDetachKeys); err != nil {
				return err
			}
			if taShell && taHarness != "" {
				return errors.New("--harness picks the agent; it can't be combined with --shell")
			}
			if err := validateHarnessFlag(ctx, url, taHarness); err != nil {
				return err
			}
			action := pickerAction{"Attach to ticket", "attach"}
			harnessID := taHarness
			var id int64
			var err error
			if len(args) > 0 || taShell || taHarness != "" {
				// Nothing to pick a harness for: an explicit id, the shell,
				// or --harness already decided it.
				id, err = ticketArg(ctx, url, args, boardIdent, action)
			} else {
				var item pickerItem
				item, err = pickTicketItem(ctx, url, boardIdent, action, false, pickerWithHarness)
				id, harnessID = item.ID, item.Harness
			}
			if err != nil {
				return err
			}
			kind := "agent"
			if taShell {
				kind = "shell"
			}
			return runTicketAttach(ctx, url, cmd.OutOrStdout(), id, kind, taDetachKeys, harnessID)
		},
	}
	attach.Flags().BoolVar(&taShell, "shell", false, "Attach an interactive shell in the session's sandbox instead of the agent")
	attach.Flags().StringVar(&taDetachKeys, "detach-keys", defaultDetachKeys, "Key sequence that detaches, docker-style (e.g. ctrl-p,ctrl-q or ctrl-])")
	attach.Flags().StringVar(&taHarness, "harness", "", "Switch the ticket's agent to this harness, e.g. claude, agy, opencode or codex (restarts a running agent on another harness)")
	return attach
}

// ---------- ticket ----------

func ticketCmd() *cobra.Command {
	var serverURL, boardIdent string
	parent := &cobra.Command{
		Use:   "ticket",
		Short: "Manage tickets on a kanban board",
		Long: `Manage tickets on a kanban board.

Every subcommand takes the ticket id as an optional positional argument.
Without one, the board's tickets are listed for you to pick from: the
board is the board.default config key, else it is inferred from the git
repo containing the current directory (an error if zero or several boards
use that repo) unless --board names one.
Typing narrows the list; Enter runs the subcommand on the highlighted
ticket, Esc cancels. The list needs a real terminal, so in scripts and
pipes the id is required.`,
	}
	addServerFlag(parent, &serverURL)
	// --board is persistent so every subcommand's picker can be pointed at a
	// board from outside its repo with the same flag.
	parent.PersistentFlags().StringVar(&boardIdent, "board", "",
		"Board id or slug (default: board.default, else the board for the repo in the current directory)")

	create := ticketCreateCmd(&serverURL, &boardIdent)

	var tiJSON bool
	info := &cobra.Command{
		Use:   "info [id]",
		Short: "Show a ticket's details, with each value copyable to the clipboard",
		Long: `Show everything the web UI's Info tab does for a ticket: its description
and board placement, its session and container, the worktree and branch,
any pull request, and the ports its session has allocated.

On a terminal this opens a full-screen view. Up/Down move between values,
Enter (or "c" / "y") copies the highlighted one to the clipboard, and Esc
closes. Piped or redirected it prints the same fields as plain text, and
--json prints them as a single JSON object.`,
		Example: `  kanban ticket info 42 --json | jq -r .session.worktree_path`,
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			id, err := ticketArg(ctx, url, args, boardIdent, pickerAction{"Ticket info", "show"})
			if err != nil {
				return err
			}
			return runTicketInfo(ctx, url, cmd.OutOrStdout(), id, tiJSON)
		},
	}
	info.Flags().BoolVar(&tiJSON, "json", false, "Print the ticket's info as JSON instead of opening the viewer")

	attach := ticketAttachCmd(&serverURL, &boardIdent)

	var (
		tuTitle, tuBody string
		tuJSON          bool
	)
	update := &cobra.Command{
		Use:   "update [id]",
		Short: "Update title/body of a ticket",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			id, err := ticketArg(ctx, url, args, boardIdent, pickerAction{"Update ticket", "update"})
			if err != nil {
				return err
			}
			a := client.UpdateTicketArgs{}
			if cmd.Flags().Changed("title") {
				a.Title = &tuTitle
			}
			if cmd.Flags().Changed("body") {
				a.Body = &tuBody
			}
			return runTicketUpdate(ctx, url, cmd.OutOrStdout(), id, a, tuJSON)
		},
	}
	update.Flags().StringVar(&tuTitle, "title", "", "New title")
	update.Flags().StringVar(&tuBody, "body", "", "New body")
	update.Flags().BoolVar(&tuJSON, "json", false, "Print the full ticket JSON instead of a one-line summary")

	var (
		tmColumnID int64
		tmPosition int
	)
	move := &cobra.Command{
		Use:   "move [id]",
		Short: "Move a ticket to a different column / position",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			id, err := ticketArg(ctx, url, args, boardIdent, pickerAction{"Move ticket", "move"})
			if err != nil {
				return err
			}
			return runTicketMove(ctx, url, cmd.OutOrStdout(), id,
				client.MoveTicketArgs{ColumnID: tmColumnID, Position: tmPosition})
		},
	}
	move.Flags().Int64Var(&tmColumnID, "column-id", 0, "Target column id (numeric, required)")
	move.Flags().IntVar(&tmPosition, "position", 0, "Target position within the column (0-indexed)")
	_ = move.MarkFlagRequired("column-id")

	var archiveDelete bool
	archive := &cobra.Command{
		Use:   "archive [id...]",
		Short: "Archive tickets (--delete to also permanently delete them)",
		Long: `Archive tickets and stop their sessions. With --delete, permanently delete
them too. If one ticket fails, the rest are still processed and the command
exits with an error.`,
		Example: `  kanban ticket archive 12 14 --delete`,
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			action := pickerAction{"Archive tickets", "archive"}
			if archiveDelete {
				action = pickerAction{"Archive and delete tickets", "archive + delete"}
			}
			ids, err := ticketArgs(ctx, url, args, boardIdent, action, false)
			if err != nil {
				return err
			}
			return runTicketArchive(ctx, url, cmd.OutOrStdout(), ids, archiveDelete)
		},
	}
	archive.Flags().BoolVar(&archiveDelete, "delete", false, "Permanently delete each ticket after archiving it")
	unarchive := simpleTicketCmd("unarchive", "Unarchive tickets", pickerAction{"Unarchive tickets", "unarchive"}, true,
		&serverURL, &boardIdent,
		func(c *client.Client, ctx context.Context, id int64) error { return c.UnarchiveTicket(ctx, id) })
	delTicket := simpleTicketCmd("delete", "Permanently delete tickets (must be archived first)", pickerAction{"Delete tickets", "delete"}, true,
		&serverURL, &boardIdent,
		func(c *client.Client, ctx context.Context, id int64) error { return c.DeleteTicket(ctx, id) })
	doneCmd := simpleTicketCmd("done", "Move tickets to the rightmost column and stop their sessions", pickerAction{"Finish tickets", "finish"}, false,
		&serverURL, &boardIdent,
		func(c *client.Client, ctx context.Context, id int64) error { return c.DoneTicket(ctx, id) })

	var syncStrategy string
	sync := &cobra.Command{
		Use:   "sync [id]",
		Short: "Sync a ticket branch from base (rebase|merge)",
		Long:  "Bring the base branch into the ticket's branch, by rebasing by default.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			id, err := ticketArg(ctx, url, args, boardIdent, pickerAction{"Sync ticket branch", "sync"})
			if err != nil {
				return err
			}
			return runTicketSync(ctx, url, cmd.OutOrStdout(), id, syncStrategy)
		},
	}
	sync.Flags().StringVar(&syncStrategy, "strategy", "rebase", "Sync strategy: rebase or merge")

	var restartJSON bool
	restart := &cobra.Command{
		Use:   "restart [id]",
		Short: "Restart a ticket's session",
		Long: "End the ticket's session sandbox and every process in it, then start a fresh one.\n" +
			"The worktree, branch, and port allocations are kept.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			id, err := ticketArg(ctx, url, args, boardIdent, pickerAction{"Restart ticket session", "restart"})
			if err != nil {
				return err
			}
			return runTicketRestart(ctx, url, cmd.OutOrStdout(), id, restartJSON)
		},
	}
	restart.Flags().BoolVar(&restartJSON, "json", false, "Print the full session JSON instead of a one-line summary")

	var mergeStrategy string
	mergeCmd := &cobra.Command{
		Use:   "merge [id]",
		Short: "Merge a ticket branch into base (merge-commit|squash|rebase)",
		Long: `Merge the ticket's branch into the base branch. The base branch must be
checked out in the repo with no uncommitted changes to tracked files.

With a ticket id and no --strategy, the board's default strategy is used, or
its only allowed one; otherwise --strategy is required. Without an id or
--strategy, the ticket list has a Strategy row when the board allows more
than one: Left/Right choose among them.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			action := pickerAction{"Merge ticket branch", "merge"}
			if len(args) > 0 || mergeStrategy != "" {
				// Nothing to pick a strategy for: with an explicit id the
				// server resolves it, and --strategy already decided it.
				id, err := ticketArg(ctx, url, args, boardIdent, action)
				if err != nil {
					return err
				}
				return runTicketMerge(ctx, url, cmd.OutOrStdout(), id, mergeStrategy)
			}
			item, err := pickTicketItem(ctx, url, boardIdent, action, false, pickerWithStrategy)
			if err != nil {
				return err
			}
			return runTicketMerge(ctx, url, cmd.OutOrStdout(), item.ID, item.Strategy)
		},
	}
	mergeCmd.Flags().StringVar(&mergeStrategy, "strategy", "", "Merge strategy: merge-commit, squash, or rebase (default: merge.default_strategy)")

	var (
		landDryRun bool
		landDone   bool
		landBranch string
		landJSON   bool
	)
	landCmd := &cobra.Command{
		Use:   "land <slug>",
		Short: "Rebase a ticket branch onto master and fast-forward linearly",
		Long: `Linearly replay a ticket branch's commits onto the board's base branch
(master) in a temporary worktree, then fast-forward the base branch to the
result without creating merge commits, pushing, or force-updating.

If the main checkout has the base branch checked out, fast-forwarding uses
git merge --ff-only so uncommitted changes in touched files are refused
rather than overwritten. Only the board director or user may land branches.`,
		Example: `  kanban ticket land fix-login
  kanban ticket land fix-login --dry-run
  kanban ticket land fix-login --done --board 3`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, serverURL)
			ident := boardIdent
			if ident == "" {
				ident = os.Getenv("KANBAN_BOARD_ID")
			}
			resolved, err := resolveBoardIdent(ctx, url, boardArgs(ident))
			if err != nil {
				return err
			}
			c := client.New(url, nil)
			boardID, err := c.ResolveBoardID(ctx, resolved)
			if err != nil {
				return err
			}
			return runTicketLand(ctx, c, cmd.OutOrStdout(), boardID, args[0], client.LandArgs{
				DryRun:     landDryRun,
				MoveToDone: landDone,
				Branch:     landBranch,
			}, landJSON)
		},
	}
	landCmd.Flags().BoolVar(&landDryRun, "dry-run", false, "Rebase in a temporary worktree and show what would land without updating master")
	landCmd.Flags().BoolVar(&landDone, "done", false, "Move the ticket to Done with a note naming the landed commits")
	landCmd.Flags().StringVar(&landBranch, "branch", "", "Explicit branch name to land (default: ticket's session branch or kanban/<project>/<slug>)")
	landCmd.Flags().BoolVar(&landJSON, "json", false, "Print the result as JSON")

	parent.AddCommand(create, info, attach, ticketTasksCmd(&serverURL, &boardIdent), ticketDiffCmd(&serverURL, &boardIdent), ticketReviewCmd(&serverURL, &boardIdent), ticketCheckCmd(&serverURL, &boardIdent), ticketVerdictCmd(&serverURL, &boardIdent), update, move, archive, unarchive, delTicket, doneCmd, sync, mergeCmd, landCmd, restart)
	// A cancelled picker or a failed API call isn't a usage error; don't
	// bury any of them under the flag table.
	for _, c := range parent.Commands() {
		c.SilenceUsage = true
	}
	return parent
}

// simpleTicketCmd builds an unarchive/delete/done style subcommand
// (optional positional ticket ids, no body, no flags) that maps to a one-line
// client call per ticket. The shape is the same for all three commands; this
// avoids three near-identical blocks in ticketCmd(). pick names the
// multi-select picker opened when no id is given, and archived points it at
// the board's archived tickets for the commands that only ever act on those.
func simpleTicketCmd(use, short string, pick pickerAction, archived bool, serverURL, boardIdent *string, action func(c *client.Client, ctx context.Context, id int64) error) *cobra.Command {
	return &cobra.Command{
		Use:   use + " [id...]",
		Short: short,
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := resolveURL(cmd, *serverURL)
			ids, err := ticketArgs(ctx, url, args, *boardIdent, pick, archived)
			if err != nil {
				return err
			}
			return runTicketsEach(ctx, url, cmd.OutOrStdout(), use, ids, action)
		},
	}
}

// runTicketsEach runs action on each ticket, printing "<verb> ticket <id>"
// for each success. Like runTicketArchive it keeps going past a failed
// ticket and returns every failure joined.
func runTicketsEach(ctx context.Context, url string, out io.Writer, verb string, ids []int64, action func(c *client.Client, ctx context.Context, id int64) error) error {
	c := client.New(url, nil)
	var errs []error
	for _, id := range ids {
		if err := action(c, ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("%s ticket %d: %w", verb, id, err))
			continue
		}
		fmt.Fprintf(out, "%s ticket %d\n", verb, id)
	}
	return errors.Join(errs...)
}

func printTicketSummary(out io.Writer, raw json.RawMessage, asJSON bool) error {
	if asJSON {
		_, err := fmt.Fprintln(out, string(raw))
		return err
	}
	var t struct {
		ID    int64  `json:"id"`
		Slug  string `json:"slug"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(raw, &t); err != nil {
		_, perr := fmt.Fprintln(out, string(raw))
		return perr
	}
	fmt.Fprintf(out, "#%d %s (%s)\n", t.ID, t.Title, t.Slug)
	return nil
}
