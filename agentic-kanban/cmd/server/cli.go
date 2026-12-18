package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// addClientCommands attaches the user-facing CLI subcommand groups
// (`board`, `ticket`, `column`, `session`) to root. They're thin wrappers
// over the kanban HTTP API, useful for scripting and remote control of a
// running `kanban serve`.
func addClientCommands(root *cobra.Command) {
	root.AddCommand(filesCmd(), boardCmd(), ticketCmd(), columnCmd(), sessionCmd(), jobCmd(), waitCmd(), queueCmd(), pauseCmd(), resumeCmd(), insightsCmd(), directorCmd(), staffCmd(), configCmd(), envCmd(), serverCmd(), worktreeCmd())
}

// resolveURL returns the effective server URL for a leaf command. When
// --server isn't passed, KANBAN_URL wins, then KANBAN_API_URL (which the
// server sets inside sessions).
func resolveURL(cmd *cobra.Command, serverURL string) string {
	if cmd.Flags().Changed("server") {
		return serverURL
	}
	for _, key := range []string{"KANBAN_URL", "KANBAN_API_URL"} {
		if env := os.Getenv(key); env != "" {
			return env
		}
	}
	return serverURL
}

// addServerFlag registers --server as a persistent flag on the parent group
// so every leaf inherits it. The same string variable is reused across the
// group's subcommands.
func addServerFlag(parent *cobra.Command, dst *string) {
	parent.PersistentFlags().StringVar(dst, "server", "http://localhost:7474",
		"Base URL of the kanban HTTP server")
}

// ---------- board ----------

func boardCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "board",
		Short: "Manage kanban boards",
		Long: `Manage kanban boards.

Subcommands that take an optional board id use the board.default config key
when it's set. Otherwise they infer it from the git repo containing the
current directory. If several boards use that repo, the one whose project
directory best matches the current directory wins. Subcommands
that change or delete a board always need an explicit id.`,
	}
	addServerFlag(parent, &serverURL)

	var blJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List kanban boards as a table",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBoardListMode(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), blJSON)
		},
	}
	list.Flags().BoolVar(&blJSON, "json", false, "Print the boards as JSON")

	var (
		bcName, bcRepo, bcMount, bcProjectDir        string
		bcWorktreeRoot, bcBaseBranch, bcBranchPrefix string
		bcJSON                                       bool
	)
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a new board",
		Long: `Create a new board.

Run inside a git repository, every flag is optional: --repo-path defaults
to the repo containing the current directory (resolved to the main working
tree when run from a linked worktree) and --name to that directory's name.
The server detects the base branch and worktree root from the repo.
Explicit flags always win; inference only fills in what you omit.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := inferBoardCreateArgs(client.CreateBoardArgs{
				Name:         bcName,
				RepoPath:     bcRepo,
				MountPath:    bcMount,
				ProjectDir:   bcProjectDir,
				WorktreeRoot: bcWorktreeRoot,
				BaseBranch:   bcBaseBranch,
				BranchPrefix: bcBranchPrefix,
			})
			if err != nil {
				return err
			}
			return runBoardCreate(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), a, bcJSON)
		},
	}
	create.Flags().StringVar(&bcName, "name", "", "Board name (default: the repo directory's name)")
	create.Flags().StringVar(&bcRepo, "repo-path", "", "Path to the git repo on the host (default: the repo containing the current directory)")
	create.Flags().StringVar(&bcMount, "mount-path", "", "Path sessions work in when it differs from the repo path (alternative to --repo-path)")
	create.Flags().StringVar(&bcProjectDir, "project-dir", "", "Repo-relative subdirectory the agent works from, for a monorepo subproject (default: the current directory's path within the repo)")
	create.Flags().StringVar(&bcWorktreeRoot, "worktree-root", "", "Override the parent directory for new session worktrees")
	create.Flags().StringVar(&bcBaseBranch, "base-branch", "", "Branch session worktrees fork from (default: detected from the repo)")
	create.Flags().StringVar(&bcBranchPrefix, "branch-prefix", "", "Optional prefix prepended to session branch names")
	create.Flags().BoolVar(&bcJSON, "json", false, "Print the full board JSON instead of a one-line summary")

	var bgJSON bool
	get := &cobra.Command{
		Use:   "get [id]",
		Short: "Print a single board (defaults to board.default, else the board for the repo in the current directory)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			url := resolveURL(cmd, serverURL)
			ident, err := resolveBoardIdent(cmd.Context(), url, args)
			if err != nil {
				return err
			}
			return runBoardGet(cmd.Context(), url, cmd.OutOrStdout(), ident, bgJSON)
		},
	}
	get.Flags().BoolVar(&bgJSON, "json", false, "Print the full board JSON instead of a one-line summary")

	var (
		buName, buRepo, buMount, buProjectDir        string
		buWorktreeRoot, buBaseBranch, buBranchPrefix string
		buJSON                                       bool
	)
	update := &cobra.Command{
		Use:   "update <id>",
		Short: "Update fields on a board",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a := client.UpdateBoardArgs{}
			if cmd.Flags().Changed("name") {
				a.Name = &buName
			}
			if cmd.Flags().Changed("repo-path") {
				a.RepoPath = &buRepo
			}
			if cmd.Flags().Changed("mount-path") {
				a.MountPath = &buMount
			}
			if cmd.Flags().Changed("project-dir") {
				a.ProjectDir = &buProjectDir
			}
			if cmd.Flags().Changed("worktree-root") {
				a.WorktreeRoot = &buWorktreeRoot
			}
			if cmd.Flags().Changed("base-branch") {
				a.BaseBranch = &buBaseBranch
			}
			if cmd.Flags().Changed("branch-prefix") {
				a.BranchPrefix = &buBranchPrefix
			}
			return runBoardUpdate(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), args[0], a, buJSON)
		},
	}
	update.Flags().StringVar(&buName, "name", "", "Rename the board")
	update.Flags().StringVar(&buRepo, "repo-path", "", "Update repo path")
	update.Flags().StringVar(&buMount, "mount-path", "", "Update mount path")
	update.Flags().StringVar(&buProjectDir, "project-dir", "", "Update the repo-relative project directory (pass an empty value to clear it)")
	update.Flags().StringVar(&buWorktreeRoot, "worktree-root", "", "Update worktree root")
	update.Flags().StringVar(&buBaseBranch, "base-branch", "", "Update base branch")
	update.Flags().StringVar(&buBranchPrefix, "branch-prefix", "", "Update branch prefix")
	update.Flags().BoolVar(&buJSON, "json", false, "Print the full board JSON instead of a one-line summary")

	del := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a board (and destroy all its sessions)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBoardDelete(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), args[0])
		},
	}

	state := &cobra.Command{
		Use:   "state [id]",
		Short: "Print full board state (board, columns, tickets, sessions) as JSON",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			url := resolveURL(cmd, serverURL)
			ident, err := resolveBoardIdent(cmd.Context(), url, args)
			if err != nil {
				return err
			}
			return runBoardState(cmd.Context(), url, cmd.OutOrStdout(), ident)
		},
	}

	archived := &cobra.Command{
		Use:   "archived [id]",
		Short: "List archived tickets on a board",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			url := resolveURL(cmd, serverURL)
			ident, err := resolveBoardIdent(cmd.Context(), url, args)
			if err != nil {
				return err
			}
			return runBoardArchived(cmd.Context(), url, cmd.OutOrStdout(), ident)
		},
	}

	archivedClear := &cobra.Command{
		Use:   "archived-clear <id>",
		Short: "Permanently delete every archived ticket on a board",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBoardArchivedClear(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), args[0])
		},
	}

	parent.AddCommand(list, create, get, update, del, state, archived, archivedClear)
	return parent
}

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

func runBoardList(ctx context.Context, url string, out io.Writer) error {
	return runBoardListMode(ctx, url, out, false)
}

func runBoardListMode(ctx context.Context, url string, out io.Writer, asJSON bool) error {
	c := client.New(url, nil)
	if asJSON {
		raw, err := c.ListBoardsJSON(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(raw))
		return err
	}
	boards, err := c.ListBoards(ctx)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	// KIND is last, and blank for ordinary boards, so it explains why a
	// board is skipped by inference without disturbing the leading columns.
	// PROJECT is the board's directory in its repo, "." at the root.
	fmt.Fprintln(tw, "ID\tSLUG\tNAME\tPROJECT\tKIND")
	for _, b := range boards {
		project := b.ProjectDir
		if project == "" {
			project = "."
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", b.ID, b.Slug, b.Name, project, b.Kind)
	}
	return tw.Flush()
}

func runBoardCreate(ctx context.Context, url string, out io.Writer, args client.CreateBoardArgs, asJSON bool) error {
	raw, err := client.New(url, nil).CreateBoard(ctx, args)
	if err != nil {
		return err
	}
	return printBoardSummary(out, raw, asJSON)
}

func runBoardGet(ctx context.Context, url string, out io.Writer, ident string, asJSON bool) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.GetBoard(ctx, id)
	if err != nil {
		return err
	}
	return printBoardSummary(out, raw, asJSON)
}

func runBoardUpdate(ctx context.Context, url string, out io.Writer, ident string, args client.UpdateBoardArgs, asJSON bool) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.UpdateBoard(ctx, id, args)
	if err != nil {
		return err
	}
	return printBoardSummary(out, raw, asJSON)
}

func runBoardDelete(ctx context.Context, url string, out io.Writer, ident string) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	if err := c.DeleteBoard(ctx, id); err != nil {
		return err
	}
	fmt.Fprintf(out, "deleted board %d\n", id)
	return nil
}

func runBoardState(ctx context.Context, url string, out io.Writer, ident string) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.BoardState(ctx, id)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(raw))
	return err
}

func runBoardArchived(ctx context.Context, url string, out io.Writer, ident string) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.ListArchived(ctx, id)
	if err != nil {
		return err
	}
	var tickets []client.Ticket
	if err := json.Unmarshal(raw, &tickets); err != nil {
		_, perr := fmt.Fprintln(out, string(raw))
		return perr
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSLUG\tTITLE")
	for _, t := range tickets {
		fmt.Fprintf(tw, "%d\t%s\t%s\n", t.ID, t.Slug, t.Title)
	}
	return tw.Flush()
}

func runBoardArchivedClear(ctx context.Context, url string, out io.Writer, ident string) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	if err := c.DeleteArchived(ctx, id); err != nil {
		return err
	}
	fmt.Fprintf(out, "cleared archived tickets on board %d\n", id)
	return nil
}

// printBoardSummary prints either the raw JSON or a one-line summary derived
// from id/slug/name.
func printBoardSummary(out io.Writer, raw json.RawMessage, asJSON bool) error {
	if asJSON {
		_, err := fmt.Fprintln(out, string(raw))
		return err
	}
	var b struct {
		ID         int64  `json:"id"`
		Slug       string `json:"slug"`
		Name       string `json:"name"`
		RepoPath   string `json:"repo_path"`
		MountPath  string `json:"mount_path"`
		BaseBranch string `json:"base_branch"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		_, perr := fmt.Fprintln(out, string(raw))
		return perr
	}
	// Echo the resolved repo and base branch so inferred values are visible.
	line := fmt.Sprintf("#%d %s (%s)", b.ID, b.Name, b.Slug)
	switch {
	case b.RepoPath != "":
		line += " repo=" + b.RepoPath
	case b.MountPath != "":
		line += " mount=" + b.MountPath
	}
	if b.BaseBranch != "" {
		line += " base=" + b.BaseBranch
	}
	fmt.Fprintln(out, line)
	return nil
}

// inferBoardCreateArgs fills the gaps a bare `kanban board create` leaves.
// With neither --repo-path nor --mount-path it resolves the git repo
// containing the current directory; --project-dir defaults to where in that
// repo you ran from, and --name to the basename of whichever of the two is
// more specific. Explicit flags always win; inference only fills what's
// missing. The inferred path is only meaningful when the CLI and the server
// share a filesystem — same as a hand-typed --repo-path.
func inferBoardCreateArgs(a client.CreateBoardArgs) (client.CreateBoardArgs, error) {
	inferredRepo := false
	if a.RepoPath == "" && a.MountPath == "" {
		repo, err := cwdRepoRoot()
		if err != nil {
			return a, fmt.Errorf("cannot infer --repo-path: %w (run inside a git repo or pass --repo-path/--mount-path)", err)
		}
		a.RepoPath = repo
		inferredRepo = true
	}
	// Only infer the subproject when the repo itself was inferred: with an
	// explicit --repo-path the cwd says nothing about which repo it is.
	if inferredRepo && a.ProjectDir == "" {
		if prefix, err := cwdRepoPrefix(); err == nil {
			a.ProjectDir = prefix
		}
	}
	if strings.TrimSpace(a.Name) == "" {
		if a.RepoPath == "" {
			return a, errors.New("--name required when --mount-path is set without --repo-path")
		}
		// A subproject board is about the subproject, not the monorepo.
		if a.ProjectDir != "" {
			a.Name = path.Base(a.ProjectDir)
		} else {
			a.Name = filepath.Base(a.RepoPath)
		}
	}
	return a, nil
}

// cwdRepoPrefix returns the current directory's path relative to the git
// working tree containing it, slash-separated with no trailing slash, or ""
// at the top level. Unlike --show-toplevel it reads the same from the main
// checkout and from a linked worktree of the same repo, which is what makes
// it usable for matching a board's project_dir.
func cwdRepoPrefix() (string, error) {
	prefix, err := gitRevParse("--show-prefix")
	if err != nil {
		return "", err
	}
	return strings.Trim(strings.TrimSpace(prefix), "/"), nil
}

// cwdRepoRoot returns the root of the git working tree containing the
// current directory. From a linked worktree it resolves to the main working
// tree instead: session worktrees fork from the board's repo_path, and a
// board pointed at a disposable worktree breaks when that worktree is
// removed.
func cwdRepoRoot() (string, error) {
	top, err := gitRevParse("--show-toplevel")
	if err != nil {
		return "", err
	}
	common, err := gitRevParse("--git-common-dir")
	if err != nil {
		return "", err
	}
	// The common dir ends in "/.git" for a normal repo (shared by all its
	// worktrees); anything else (e.g. a bare repo) keeps the cwd's toplevel.
	if abs, err := filepath.Abs(common); err == nil && filepath.Base(abs) == ".git" {
		return filepath.Dir(abs), nil
	}
	return top, nil
}

func gitRevParse(flags ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"rev-parse"}, flags...)...).Output()
	if err != nil {
		joined := strings.Join(flags, " ")
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("git rev-parse %s: %s", joined, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("git rev-parse %s: %w", joined, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// resolveBoardIdent returns the board identifier for a command whose [id]
// arg is optional: the explicit arg when given, then the board.default config
// key, otherwise the id of the board matching the current directory. Matching
// is two-stage — the git repo containing the cwd, then the most specific
// project_dir that contains it.
// Zero or several matching boards is an error, never a guess — boards may
// legitimately share a repo. Only ordinary boards are candidates: a board with
// a kind (errors, Build Cop) can sit on the same repo as the project's real
// board and is never the one a bare command means, so it is only reachable
// by id, slug, or board.default.
func resolveBoardIdent(ctx context.Context, url string, args []string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if def := configuredDefaultBoard(); def != "" {
		return resolveDefaultBoard(ctx, url, def)
	}
	repo, err := cwdRepoRoot()
	if err != nil {
		return "", fmt.Errorf("no board id given and cannot infer one: %w (run inside a board's git repo or pass an id/slug)", err)
	}
	boards, err := client.New(url, nil).ListBoards(ctx)
	if err != nil {
		return "", err
	}
	var repoMatches []client.Board
	var special []string
	for _, b := range boards {
		if b.RepoPath == "" || !samePath(b.RepoPath, repo) {
			continue
		}
		if b.Kind != "" {
			special = append(special, b.Slug)
			continue
		}
		repoMatches = append(repoMatches, b)
	}
	// Best-effort: an unreadable prefix reads as the repo root, which selects
	// the whole-repo board. cwdRepoRoot already succeeded, so the only way to
	// get here is a git state where --show-toplevel works and --show-prefix
	// does not.
	prefix, _ := cwdRepoPrefix()
	matches := boardsForPrefix(repoMatches, prefix)

	switch len(matches) {
	case 1:
		return strconv.FormatInt(matches[0].ID, 10), nil
	case 0:
		if len(repoMatches) > 0 {
			return "", fmt.Errorf("no board covers %s within repo %s; pass an id or slug", cwdDescription(prefix), repo)
		}
		if len(special) > 0 {
			return "", fmt.Errorf("no ordinary board has repo path %s (%s are never inferred); pass an id or slug", repo, strings.Join(special, ", "))
		}
		return "", fmt.Errorf("no board has repo path %s; pass an id or slug", repo)
	default:
		slugs := make([]string, len(matches))
		for i, b := range matches {
			slugs[i] = b.Slug
		}
		where := repo
		if dir := matches[0].ProjectDir; dir != "" {
			where = repo + "/" + dir
		}
		return "", fmt.Errorf("%d boards use %s (%s); pass an id or slug", len(matches), where, strings.Join(slugs, ", "))
	}
}

// resolveDefaultBoard returns the id of the board that board.default names. A
// value matching no board, or several, is an error rather than a fall through
// to inference, so a stale value can't silently pick another board. It checks
// every value against the server, ids included: client.ResolveBoardID passes a
// number through unchecked and takes the first match on a name.
func resolveDefaultBoard(ctx context.Context, url, def string) (string, error) {
	boards, err := client.New(url, nil).ListBoards(ctx)
	if err != nil {
		return "", err
	}
	var matches []client.Board
	for _, b := range boards {
		if strconv.FormatInt(b.ID, 10) == def || b.Slug == def || b.Name == def {
			matches = append(matches, b)
		}
	}
	switch len(matches) {
	case 1:
		return strconv.FormatInt(matches[0].ID, 10), nil
	case 0:
		return "", fmt.Errorf("board.default %q matches no board; fix the config or pass an id or slug", def)
	default:
		slugs := make([]string, len(matches))
		for i, b := range matches {
			slugs[i] = b.Slug
		}
		return "", fmt.Errorf("board.default %q matches %d boards (%s); fix the config or pass an id or slug", def, len(matches), strings.Join(slugs, ", "))
	}
}

// configuredDefaultBoard returns the board.default that applies to the current
// directory. It reads the checkout the command runs in, not cwdRepoRoot's main
// working tree: a linked worktree's own config is the one its branch carries.
func configuredDefaultBoard() string {
	out, err := gitRevParse("--show-toplevel", "--show-prefix")
	if err != nil {
		return kanbantoml.DefaultBoard("", "")
	}
	top, prefix, _ := strings.Cut(out, "\n")
	return kanbantoml.DefaultBoard(top, filepath.Join(top, filepath.FromSlash(strings.Trim(prefix, "/"))))
}

// boardsForPrefix narrows same-repo boards to those whose project_dir
// contains prefix (the cwd relative to the repo root), keeping only the most
// specific ones. A board with an empty project_dir covers the whole repo and
// so is the catch-all — which is why a single-board repo behaves exactly as
// it did before project_dir existed. Ties (two boards on the same
// project_dir) are preserved so the caller can report the ambiguity.
func boardsForPrefix(boards []client.Board, prefix string) []client.Board {
	best := -1
	var matches []client.Board
	for _, b := range boards {
		dir := strings.Trim(strings.TrimSpace(b.ProjectDir), "/")
		if !prefixContains(dir, prefix) {
			continue
		}
		switch n := len(dir); {
		case n > best:
			best, matches = n, []client.Board{b} //nolint:prealloc // reset on every new best match; the final size is not known up front
		case n == best:
			matches = append(matches, b)
		}
	}
	return matches
}

// prefixContains reports whether the repo-relative directory dir contains
// cwd (also repo-relative), i.e. whether dir is cwd or one of its ancestors.
// Both are slash-separated with no leading or trailing slash; "" is the repo
// root and contains everything.
func prefixContains(dir, cwd string) bool {
	if dir == "" {
		return true
	}
	return cwd == dir || strings.HasPrefix(cwd, dir+"/")
}

func cwdDescription(prefix string) string {
	if prefix == "" {
		return "the repository root"
	}
	return prefix
}

// samePath reports whether two paths name the same location, tolerating
// unresolved symlinks on either side (e.g. a board created with a symlinked
// repo path).
func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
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

	parent.AddCommand(create, info, attach, ticketTasksCmd(&serverURL, &boardIdent), ticketDiffCmd(&serverURL, &boardIdent), ticketReviewCmd(&serverURL, &boardIdent), update, move, archive, unarchive, delTicket, doneCmd, sync, mergeCmd, landCmd, restart)
	// A cancelled picker or a failed API call isn't a usage error; don't
	// bury any of them under the flag table.
	for _, c := range parent.Commands() {
		c.SilenceUsage = true
	}
	return parent
}

// boardArgs adapts an optional --board value to the positional-arg slice
// resolveBoardIdent takes.
func boardArgs(ident string) []string {
	if ident == "" {
		return nil
	}
	return []string{ident}
}

// boardLabel returns "Name (slug)" for the board the ticket form header
// names, so the user can tell an inferred board was the right one before
// typing anything.
func boardLabel(ctx context.Context, url, ident string) (string, error) {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return "", err
	}
	raw, err := c.GetBoard(ctx, id)
	if err != nil {
		return "", err
	}
	var b struct {
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return "", fmt.Errorf("decode board: %w", err)
	}
	return formatBoardLabel(b.Name, b.Slug), nil
}

// ticketArg resolves the optional ticket id every `kanban ticket`
// subcommand accepts: the explicit argument when given, otherwise the
// ticket the user picks out of the board's list.
func ticketArg(ctx context.Context, url string, args []string, boardIdent string, action pickerAction) (int64, error) {
	if len(args) > 0 {
		return parseInt64(args[0], "ticket id")
	}
	return pickTicket(ctx, url, boardIdent, action, false)
}

// ticketArgs is ticketArg for subcommands that act on several tickets: every
// positional id, otherwise the tickets marked (or the one highlighted) in a
// multi-select picker over the board's tickets (its archived ones when
// archived is set).
func ticketArgs(ctx context.Context, url string, args []string, boardIdent string, action pickerAction, archived bool) ([]int64, error) {
	if len(args) == 0 {
		items, err := pickTicketItems(ctx, url, boardIdent, action, archived, pickerPlain, true)
		if err != nil {
			return nil, err
		}
		ids := make([]int64, len(items))
		for i, it := range items {
			ids[i] = it.ID
		}
		return ids, nil
	}
	ids := make([]int64, len(args))
	for i, a := range args {
		id, err := parseInt64(a, "ticket id")
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

// pickTicket resolves the board (an explicit ident, else the cwd repo),
// lists its tickets, and returns the one the user picks. archived selects
// the board's archived tickets, for the subcommands that only act on those.
// The terminal check comes first so nothing is fetched or drawn for a
// picker that can't be shown.
func pickTicket(ctx context.Context, url, boardIdent string, action pickerAction, archived bool) (int64, error) {
	item, err := pickTicketItem(ctx, url, boardIdent, action, archived, pickerPlain)
	return item.ID, err
}

// pickTicketItem is pickTicket returning the whole picked row. withHarness
// adds the picker's harness row; the item's Harness is then the harness to
// switch the ticket's session to, or "" to leave it as is.
func pickTicketItem(ctx context.Context, url, boardIdent string, action pickerAction, archived bool, extra pickerExtra) (pickerItem, error) {
	items, err := pickTicketItems(ctx, url, boardIdent, action, archived, extra, false)
	if err != nil {
		return pickerItem{}, err
	}
	return items[0], nil
}

// pickerExtra selects the ←/→ row a picker shows under its list, if any.
type pickerExtra int

const (
	pickerPlain        pickerExtra = iota
	pickerWithHarness              // `ticket attach`: the session's harness
	pickerWithStrategy             // `ticket merge`: the merge strategy
)

// pickTicketItems is pickTicketItem returning every picked row; multi lets
// the user mark several with Tab. It always returns at least one item or an
// error. With pickerWithStrategy each item's Strategy is the merge strategy
// picked, or "" when the board leaves nothing to choose between.
func pickTicketItems(ctx context.Context, url, boardIdent string, action pickerAction, archived bool, extra pickerExtra, multi bool) ([]pickerItem, error) {
	if !stdinIsTerminal() {
		return nil, errors.New("a ticket id is required when not running in an interactive terminal")
	}
	ident, err := resolveBoardIdent(ctx, url, boardArgs(boardIdent))
	if err != nil {
		return nil, err
	}
	label, items, strategies, err := loadBoardPicker(ctx, url, ident, archived)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		kind := "open"
		if archived {
			kind = "archived"
		}
		return nil, fmt.Errorf("board %s has no %s tickets", label, kind)
	}
	var opts *harnessOptions
	if extra == pickerWithHarness {
		if opts, err = loadHarnessOptions(ctx, url, ident); err != nil {
			return nil, err
		}
	}
	if extra != pickerWithStrategy {
		strategies = nil
	}
	picked, ok, err := promptTicketPicker(action, label, items, opts, strategies, multi)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("cancelled; no ticket selected")
	}
	return picked, nil
}

// runTicketCreate creates the ticket, prints its summary, and returns the
// new ticket's id so callers can act on it (attach a terminal, etc).
func runTicketCreate(ctx context.Context, url string, out io.Writer, args client.CreateTicketArgs, asJSON bool) (int64, error) {
	raw, err := client.New(url, nil).CreateTicket(ctx, args)
	if err != nil {
		return 0, err
	}
	var tk struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(raw, &tk); err != nil {
		return 0, fmt.Errorf("decode ticket: %w", err)
	}
	return tk.ID, printTicketSummary(out, raw, asJSON)
}

func runTicketUpdate(ctx context.Context, url string, out io.Writer, id int64, args client.UpdateTicketArgs, asJSON bool) error {
	raw, err := client.New(url, nil).UpdateTicket(ctx, id, args)
	if err != nil {
		return err
	}
	return printTicketSummary(out, raw, asJSON)
}

func runTicketMove(ctx context.Context, url string, out io.Writer, id int64, args client.MoveTicketArgs) error {
	if err := client.New(url, nil).MoveTicket(ctx, id, args); err != nil {
		return err
	}
	fmt.Fprintf(out, "moved ticket %d to column %d position %d\n", id, args.ColumnID, args.Position)
	return nil
}

// runTicketArchive archives each ticket and, with del, deletes it right
// after. It keeps going past a failed ticket so one bad id doesn't strand
// the rest, and returns every failure joined.
func runTicketArchive(ctx context.Context, url string, out io.Writer, ids []int64, del bool) error {
	c := client.New(url, nil)
	var errs []error
	for _, id := range ids {
		if err := c.ArchiveTicket(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("archive ticket %d: %w", id, err))
			continue
		}
		fmt.Fprintf(out, "archive ticket %d\n", id)
		if !del {
			continue
		}
		if err := c.DeleteTicket(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("delete ticket %d: %w", id, err))
			continue
		}
		fmt.Fprintf(out, "delete ticket %d\n", id)
	}
	return errors.Join(errs...)
}

func runTicketSync(ctx context.Context, url string, out io.Writer, id int64, strategy string) error {
	if err := client.New(url, nil).SyncTicket(ctx, id, strategy); err != nil {
		return err
	}
	fmt.Fprintf(out, "synced ticket %d (%s)\n", id, strategy)
	return nil
}

// runTicketRestart restarts the session working on the ticket, which ends
// its sandbox and starts a new one. A ticket with no session has nothing to
// restart, so that's an error rather than a silent create.
func runTicketRestart(ctx context.Context, url string, out io.Writer, id int64, asJSON bool) error {
	info, err := loadTicketInfo(ctx, url, id)
	if err != nil {
		return err
	}
	if info.Session == nil {
		return fmt.Errorf("ticket %d has no session to restart; start one with `kanban ticket attach %d`", id, id)
	}
	if !asJSON {
		fmt.Fprintf(out, "restarting session #%d...\n", info.Session.ID)
	}
	raw, err := client.New(url, nil).RestartSession(ctx, info.Session.ID)
	if err != nil {
		return err
	}
	return printSessionSummary(out, raw, asJSON)
}

func runTicketMerge(ctx context.Context, url string, out io.Writer, id int64, strategy string) error {
	if err := client.New(url, nil).MergeTicket(ctx, id, strategy); err != nil {
		return err
	}
	// An omitted strategy is resolved server-side from the board config, and
	// the 204 doesn't say which one won — don't invent a name for it.
	if strategy == "" {
		fmt.Fprintf(out, "merged ticket %d\n", id)
		return nil
	}
	fmt.Fprintf(out, "merged ticket %d (%s)\n", id, strategy)
	return nil
}

func runTicketLand(ctx context.Context, c *client.Client, out io.Writer, boardID int64, slug string, args client.LandArgs, asJSON bool) error {
	res, err := c.LandTicket(ctx, boardID, slug, args)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSONOut(out, res)
	}
	shortNew := res.MasterSHA
	if len(shortNew) > 8 {
		shortNew = shortNew[:8]
	}
	shortPrev := res.PreviousSHA
	if len(shortPrev) > 8 {
		shortPrev = shortPrev[:8]
	}
	if res.DryRun {
		fmt.Fprintf(out, "dry-run: would fast-forward %s (%s -> %s) with %d commit(s) from %s:\n",
			res.BaseBranch, shortPrev, shortNew, len(res.Commits), res.Branch)
	} else {
		fmt.Fprintf(out, "landed %s onto %s (%s, %d commit(s)):\n",
			res.Branch, res.BaseBranch, shortNew, len(res.Commits))
	}
	for _, commit := range res.Commits {
		fmt.Fprintf(out, "  %s %s\n", commit.Short, commit.Subject)
	}
	if res.MovedToDone {
		fmt.Fprintf(out, "moved %s to Done\n", slug)
	}
	if res.RemovedWorktree != "" {
		fmt.Fprintf(out, "removed worktree %s\n", res.RemovedWorktree)
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(out, "warning: %s\n", w)
	}
	return nil
}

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

// ---------- env ----------

// envCmd manages per-board environment variables. Values are write-only
// secrets: the server encrypts them at rest and only ever returns key names,
// so no subcommand here can print a value.
func envCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "env",
		Short: "Manage board environment variables (set in every session)",
		Long: "Manage per-board environment variables. They are injected into the board's\n" +
			"sessions at the next session start/restart. Values are encrypted\n" +
			"at rest and write-only: they can be set or removed, never read back.",
		Example: `  kanban env list playground
  kanban env set playground MY_API_KEY=sk-abc123 OTHER_TOKEN=xyz
  kanban env unset playground MY_API_KEY`,
	}
	addServerFlag(parent, &serverURL)

	list := &cobra.Command{
		Use:   "list <board>",
		Short: "List env var key names on a board (values are never shown)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnvList(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), args[0])
		},
	}

	set := &cobra.Command{
		Use:   "set <board> KEY=VALUE [KEY=VALUE...]",
		Short: "Set env vars on a board",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnvSet(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), args[0], args[1:])
		},
	}

	unset := &cobra.Command{
		Use:   "unset <board> KEY [KEY...]",
		Short: "Remove env vars from a board",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnvUnset(cmd.Context(), resolveURL(cmd, serverURL), cmd.OutOrStdout(), args[0], args[1:])
		},
	}

	parent.AddCommand(list, set, unset)
	return parent
}

func runEnvList(ctx context.Context, url string, out io.Writer, ident string) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.ListBoardEnv(ctx, id)
	if err != nil {
		return err
	}
	return printEnvKeys(out, raw)
}

func runEnvSet(ctx context.Context, url string, out io.Writer, ident string, pairs []string) error {
	set := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return fmt.Errorf("expected KEY=VALUE, got %q", pair)
		}
		set[key] = value
	}
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.PatchBoardEnv(ctx, id, client.PatchBoardEnvArgs{Set: set})
	if err != nil {
		return err
	}
	return printEnvKeys(out, raw)
}

func runEnvUnset(ctx context.Context, url string, out io.Writer, ident string, keys []string) error {
	c := client.New(url, nil)
	id, err := c.ResolveBoardID(ctx, ident)
	if err != nil {
		return err
	}
	raw, err := c.PatchBoardEnv(ctx, id, client.PatchBoardEnvArgs{Unset: keys})
	if err != nil {
		return err
	}
	return printEnvKeys(out, raw)
}

func printEnvKeys(out io.Writer, raw json.RawMessage) error {
	var resp struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		_, perr := fmt.Fprintln(out, string(raw))
		return perr
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "KEY")
	for _, k := range resp.Keys {
		fmt.Fprintln(tw, k)
	}
	return tw.Flush()
}

// parseInt64 wraps strconv.ParseInt with a descriptive error.
func parseInt64(s, label string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", label, s, err)
	}
	return id, nil
}
