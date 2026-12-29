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

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
)

// ---------- board ----------

func boardCmd() *cobra.Command {
	var serverURL string
	parent := &cobra.Command{
		Use:   "board",
		Short: "Manage kanban boards",
		Long: `Manage kanban boards.

Subcommands that take an optional board id use $KANBAN_BOARD_ID first, then
the board.default config key. Otherwise they infer it from the git repo
containing the current directory. If several boards use that repo, the one
whose project directory best matches the current directory wins. Subcommands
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
		Short: "Print a single board (defaults to $KANBAN_BOARD_ID, board.default, or the current repo's board)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			url := resolveURL(cmd, serverURL)
			ident, err := resolveBoardCommandIdent(cmd.Context(), url, args)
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
		buMaxSessions                                int
		buHarnessLimits                              []string
		buJobMinMemory                               []string
	)
	update := &cobra.Command{
		Use:   "update <id>",
		Short: "Update fields on a board",
		Long: `Update fields on a board.

Worker limits live in the board's .board/board.json: --max-sessions caps
concurrent workers and --harness-limit caps one harness (repeatable, as
HARNESS=N). Other keys in board.json are kept. Only the user may change
worker limits; a worker session or the director asking to raise them is
refused with a message saying this is a worker session or the director's
session and the exact command for the user to run in their own terminal (not
with ! in the agent's terminal).
Changing limits notifies the board's running director with one line.

--job-min-memory sets the memory that must be free before a job on a resource
starts, as RESOURCE=GB (repeatable; 0 removes that resource;
resource_min_memory_gb in board.json). Other resources and keys are kept, and
it applies at once. It is a safety setting rather than a worker limit: the
user and the director may change it, worker sessions may not. A command that
also changes something the caller may not is refused whole.`,
		Args: cobra.ExactArgs(1),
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
			if cmd.Flags().Changed("max-sessions") {
				maxSessions := buMaxSessions
				a.MaxSessions = &maxSessions
			}
			if len(buHarnessLimits) > 0 {
				limits, err := parseHarnessLimits(buHarnessLimits)
				if err != nil {
					return err
				}
				a.HarnessLimits = &limits
			}
			if len(buJobMinMemory) > 0 {
				limits, err := parseJobMinMemory(buJobMinMemory)
				if err != nil {
					return err
				}
				a.ResourceMinMemoryGB = limits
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
	update.Flags().IntVar(&buMaxSessions, "max-sessions", 0, "Cap how many worker agents run at once (director.max_sessions in board.json)")
	update.Flags().StringArrayVar(&buHarnessLimits, "harness-limit", nil, "Cap workers of one harness at once, as HARNESS=N (repeatable; director.harness_limits in board.json)")
	update.Flags().StringArrayVar(&buJobMinMemory, "job-min-memory", nil, "Free memory a resource's jobs wait for, as RESOURCE=GB; 0 removes it (repeatable; resource_min_memory_gb in board.json)")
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
			ident, err := resolveBoardCommandIdent(cmd.Context(), url, args)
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
			ident, err := resolveBoardCommandIdent(cmd.Context(), url, args)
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

// Read-only board commands default to the worker's board before consulting
// config or the current directory. A bad worker board ID must not select another board.
func resolveBoardCommandIdent(ctx context.Context, url string, args []string) (string, error) {
	if len(args) == 0 {
		if value := os.Getenv("KANBAN_BOARD_ID"); value != "" {
			id, err := parseInt64(value, "$KANBAN_BOARD_ID")
			if err != nil {
				return "", err
			}
			if id <= 0 {
				return "", fmt.Errorf("invalid $KANBAN_BOARD_ID %q: expected a positive board ID", value)
			}
			return strconv.FormatInt(id, 10), nil
		}
	}
	return resolveBoardIdent(ctx, url, args)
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

// parseHarnessLimits parses repeated --harness-limit HARNESS=N flags into the
// map PATCH /api/boards/{id} expects. The server validates the harness name
// and the range so bad input gets its usual error there.
func parseHarnessLimits(specs []string) (map[string]int, error) {
	out := make(map[string]int, len(specs))
	for _, spec := range specs {
		name, count, ok := strings.Cut(spec, "=")
		if !ok {
			return nil, fmt.Errorf("invalid --harness-limit %q: want HARNESS=N", spec)
		}
		name = strings.TrimSpace(name)
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if err != nil {
			return nil, fmt.Errorf("invalid --harness-limit %q: %q is not an integer", spec, count)
		}
		out[name] = n
	}
	return out, nil
}

// parseJobMinMemory parses repeated --job-min-memory RESOURCE=GB flags. It
// validates as board.json does, because JSON can't carry NaN or infinity to
// the server.
func parseJobMinMemory(specs []string) (map[string]float64, error) {
	out := make(map[string]float64, len(specs))
	for _, spec := range specs {
		name, amount, ok := strings.Cut(spec, "=")
		if !ok {
			return nil, fmt.Errorf("invalid --job-min-memory %q: want RESOURCE=GB", spec)
		}
		gb, err := strconv.ParseFloat(strings.TrimSpace(amount), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid --job-min-memory %q: %q is not a number", spec, amount)
		}
		out[strings.TrimSpace(name)] = gb
	}
	if err := board.ValidateResourceMinMemory(out); err != nil {
		return nil, fmt.Errorf("invalid --job-min-memory: %w", err)
	}
	return out, nil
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
