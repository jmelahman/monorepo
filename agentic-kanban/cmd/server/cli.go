package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// addClientCommands attaches the user-facing CLI subcommand groups
// (`board`, `ticket`, `column`, `session`) to root. They're thin wrappers
// over the kanban HTTP API, useful for scripting and remote control of a
// running `kanban serve`.
func addClientCommands(root *cobra.Command) {
	root.AddCommand(filesCmd(), boardCmd(), ticketCmd(), columnCmd(), sessionCmd(), jobCmd(), waitCmd(), queueCmd(), harnessCmd(), workerLimitsCmd(), pauseCmd(), resumeCmd(), insightsCmd(), decisionCmd(), frictionCmd(), directorCmd(), staffCmd(), configCmd(), envCmd(), serverCmd(), worktreeCmd(), diskCmd())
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

// boardArgs adapts an optional --board value to the positional-arg slice
// resolveBoardIdent takes.
func boardArgs(ident string) []string {
	if ident == "" {
		return nil
	}
	return []string{ident}
}

// parseInt64 wraps strconv.ParseInt with a descriptive error.
func parseInt64(s, label string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", label, s, err)
	}
	return id, nil
}
