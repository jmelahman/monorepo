package session

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// Sync brings the session's branch up to date with the board's base branch
// using either "rebase" or "merge". Aborts on conflict and surfaces the error.
func (m *Manager) Sync(ctx context.Context, sessionID int64, strategy string) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	board, err := m.boardForSession(ctx, sess)
	if err != nil {
		return err
	}
	paths := ResolvePaths(board, sess)
	if !paths.HasRepo {
		return errors.New("session has no associated repository")
	}
	if sess.WorktreePath == "" {
		return errors.New("session has no worktree")
	}
	unlock := m.LockRepo(paths.RepoPath)
	defer unlock()
	clean, err := git.IsClean(sess.WorktreePath)
	if err != nil {
		return fmt.Errorf("check worktree clean: %w", err)
	}
	if !clean {
		return errors.New("worktree has uncommitted changes; commit or stash before syncing")
	}
	switch strategy {
	case "rebase":
		if err := git.Rebase(sess.WorktreePath, board.BaseBranch); err != nil {
			git.RebaseAbort(sess.WorktreePath)
			return fmt.Errorf("rebase aborted: %w", err)
		}
	case "merge":
		if err := git.Merge(sess.WorktreePath, board.BaseBranch); err != nil {
			git.MergeAbort(sess.WorktreePath)
			return fmt.Errorf("merge aborted: %w", err)
		}
	default:
		return fmt.Errorf("unknown strategy %q (want rebase or merge)", strategy)
	}
	return nil
}

// Merge integrates the session's branch into the board's base branch in the
// source repo. The source repo must be clean and have base_branch checked out.
// On any git failure the source repo and worktree are restored to their
// pre-merge state. Strategy is one of "merge-commit", "squash", "rebase".
func (m *Manager) Merge(ctx context.Context, sessionID int64, strategy string) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	board, err := m.boardForSession(ctx, sess)
	if err != nil {
		return err
	}
	paths := ResolvePaths(board, sess)
	if !paths.HasRepo {
		return errors.New("session has no associated repository")
	}
	if sess.WorktreePath == "" || sess.BranchName == "" {
		return errors.New("session has no worktree")
	}
	ticket, err := m.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return err
	}

	unlock := m.LockRepo(paths.RepoPath)
	defer unlock()

	switch strategy {
	case "merge-commit", "squash", "rebase":
	default:
		return fmt.Errorf("unknown strategy %q (want merge-commit, squash, or rebase)", strategy)
	}
	// Tracked files only: this gate exists because MergeSquash/ResetHard can
	// discard uncommitted work, and neither touches untracked files. An
	// untracked scratch dir is no reason to refuse the merge — if it would
	// collide with an incoming path, git itself refuses with a clear error.
	if clean, err := git.IsCleanTracked(paths.RepoPath); err != nil {
		return fmt.Errorf("check source repo clean: %w", err)
	} else if !clean {
		return errors.New("source repo has uncommitted changes; commit or stash before merging")
	}
	cur, err := git.CurrentBranch(paths.RepoPath)
	if err != nil {
		return fmt.Errorf("read source repo branch: %w", err)
	}
	if cur != board.BaseBranch {
		return fmt.Errorf("source repo must have %s checked out (currently on %q)", board.BaseBranch, cur)
	}
	baseHead, err := git.CurrentHead(paths.RepoPath, "HEAD")
	if err != nil {
		return fmt.Errorf("read base head: %w", err)
	}

	id := git.Identity{Name: board.GitAuthorName, Email: board.GitAuthorEmail}
	if clean, err := git.IsClean(sess.WorktreePath); err != nil {
		return fmt.Errorf("check worktree clean: %w", err)
	} else if !clean {
		if err := git.AddAll(sess.WorktreePath); err != nil {
			return fmt.Errorf("stage pending changes: %w", err)
		}
		msg := ticket.Title
		if mc := kanbantoml.Load(paths.RepoPath).Merge; mc != nil && mc.AICommitMessage != nil && *mc.AICommitMessage {
			h := harness.ForSession(sess.Harness, paths.RepoPath)
			if generated, err := m.generateCommitMessage(ctx, sess, h, ticket.Title); err == nil {
				msg = generated
			} else {
				log.Printf("merge: ai commit message unavailable, using ticket title: %v", err)
			}
		}
		if err := git.Commit(sess.WorktreePath, msg, id); err != nil {
			return fmt.Errorf("commit pending changes: %w", err)
		}
	}

	switch strategy {
	case "merge-commit":
		if err := git.MergeNoFF(paths.RepoPath, sess.BranchName, id); err != nil {
			git.MergeAbort(paths.RepoPath)
			return fmt.Errorf("merge aborted: %w", err)
		}
	case "squash":
		msg := fmt.Sprintf("%s (#%d)", ticket.Title, ticket.ID)
		if err := git.MergeSquash(paths.RepoPath, sess.BranchName, msg, id); err != nil {
			git.MergeAbort(paths.RepoPath)
			git.ResetHard(paths.RepoPath, baseHead)
			return fmt.Errorf("squash aborted: %w", err)
		}
	case "rebase":
		if err := git.Rebase(sess.WorktreePath, board.BaseBranch); err != nil {
			git.RebaseAbort(sess.WorktreePath)
			return fmt.Errorf("rebase aborted: %w", err)
		}
		if err := git.MergeFFOnly(paths.RepoPath, sess.BranchName); err != nil {
			return fmt.Errorf("fast-forward aborted: %w", err)
		}
	}
	return nil
}

// generateCommitMessage renders the harness's commit-message script, runs it
// inside the session's container with the staged diff piped via stdin, and
// returns the trimmed first line of stdout. Returns an error (so the caller
// can fall back to the ticket title) when the container is not running, the
// harness has no template, or the script fails.
func (m *Manager) generateCommitMessage(ctx context.Context, sess *db.Session, h harness.Harness, ticketTitle string) (string, error) {
	sb := m.sandboxFor(sess)
	if sb == nil {
		return "", errors.New("session not running")
	}
	prompt := fmt.Sprintf(
		"Write a one-line git commit message in imperative mood for the staged diff piped via stdin. The change is for the ticket %q. Output only the commit message text - no preamble, no quotes, no markdown, no code fences.",
		ticketTitle,
	)
	script, err := h.RenderCommitScript(prompt, sess.WorkspaceDir())
	if err != nil {
		return "", err
	}
	if script == "" {
		return "", fmt.Errorf("harness %q has no commit-message template", h.ID)
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out, err := sb.Run(cctx, []string{"sh", "-lc", script}, "")
	if err != nil {
		return "", err
	}
	msg := strings.TrimSpace(out)
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	msg = strings.Trim(msg, "\"' \t")
	if msg == "" {
		return "", errors.New("empty message")
	}
	return msg, nil
}

// checkProjectRoot validates a board's project_dir and confirms it names a
// real directory inside the worktree.
//
// The existence check is load-bearing: bwrap fails to --chdir into a
// missing directory, so the failure would otherwise surface at the first
// attach, far from its cause.
//
// The validation re-runs against the raw column rather than the resolved
// paths. ResolvePaths clamps an escaping value to "", but silently working
// from the repo root is not what the board asked for; a row written by an
// older binary or edited by hand should say so.
func checkProjectRoot(board *db.Board, paths ResolvedPaths, worktreePath string) error {
	// Callers reach here with a nil board when boardForSession failed, so
	// every message below goes through slug rather than board.Slug.
	slug := "<unknown>"
	if board != nil {
		slug = board.Slug
		if _, err := ValidateProjectDir(board.ProjectDir, board.RepoPath, board.MountPath); err != nil {
			return fmt.Errorf("board %q: %w", slug, err)
		}
	}
	projectRoot := paths.ProjectRoot(worktreePath)
	if projectRoot == worktreePath {
		return nil
	}
	if info, err := os.Stat(projectRoot); err != nil || !info.IsDir() {
		return fmt.Errorf("board %q has project_dir %q, but %s is not a directory in the worktree; fix the board's project directory or create it in the repo", slug, paths.ProjectDir, projectRoot)
	}
	return nil
}

func (m *Manager) boardForSession(ctx context.Context, sess *db.Session) (*db.Board, error) {
	t, err := m.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return nil, err
	}
	return m.store.GetBoard(ctx, t.BoardID)
}
