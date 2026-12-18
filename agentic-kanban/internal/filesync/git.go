package filesync

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
)

// GitCommit commits the board's files under root, and nothing else, if they
// changed. The message's scope is root's directory within its repo.
func GitCommit(ctx context.Context, root string) error {
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()+out.String()))
		}
		return out.String(), nil
	}
	// Research reports are part of the board's git history even when the
	// repository ignores .board/ (the monorepo ignores all board state).
	researchDir := filepath.Join(board.Dir, "research")
	if info, statErr := os.Stat(filepath.Join(root, researchDir)); statErr == nil && info.IsDir() {
		if _, err := git("add", "-f", "--", researchDir); err != nil {
			return err
		}
	}
	status, err := git("status", "--porcelain", "--", board.Dir)
	if err != nil || strings.TrimSpace(status) == "" {
		return err
	}
	top, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	subject := "chore: update the board"
	if rel, err := filepath.Rel(strings.TrimSpace(top), root); err == nil && rel != "." {
		subject = fmt.Sprintf("chore(%s): update the board", filepath.Base(rel))
	}
	tracked, err := git("ls-files", "--", board.Dir)
	if err != nil {
		return err
	}
	if strings.TrimSpace(tracked) != "" {
		if _, err := git("add", "--update", "--", board.Dir); err != nil {
			return err
		}
	}
	untracked, err := git("ls-files", "--others", "--exclude-standard", "--", board.Dir)
	if err != nil {
		return err
	}
	if paths := strings.Fields(untracked); len(paths) > 0 {
		args := append([]string{"add", "--"}, paths...)
		if _, err := git(args...); err != nil {
			return err
		}
	}
	_, err = git("commit", "-q", "-m", subject, "--", board.Dir)
	return err
}
