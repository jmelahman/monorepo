package api

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
)

// projectDirector mirrors the clients' choice of the director board: the
// first repo-root board, else the first board that keeps repo files.
func projectDirector(boards []db.Board) *db.Board {
	var first *db.Board
	for i := range boards {
		b := &boards[i]
		if b.RepoPath == "" {
			continue
		}
		if b.ProjectDir == "" {
			return b
		}
		if first == nil {
			first = b
		}
	}
	return first
}

// baseProjectLabel is the clients' old projectLabel: a project board under a
// repo-root director goes by its project_dir, every other board by its name.
func baseProjectLabel(b *db.Board, director *db.Board) string {
	if director != nil && director.ProjectDir == "" && b.ProjectDir != "" {
		return b.ProjectDir
	}
	return b.Name
}

// boardLabelPath is the directory whose folder names can disambiguate a
// board's label: the board's project directory, or its repo for a root board.
func boardLabelPath(b *db.Board) string {
	if root := filesync.Root(b); root != "" {
		return root
	}
	if b.RepoPath != "" {
		return filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir))
	}
	return b.MountPath
}

// inboxBoardLabels returns the project label of every board the inbox would
// list. Boards sharing a directory count once, as the inbox lists them once,
// and a clash is resolved across the whole set so every surface agrees.
func inboxBoardLabels(boards []db.Board) map[string]string {
	var selected []*db.Board
	seen := map[string]bool{}
	for i := range boards {
		b := &boards[i]
		root := filesync.Root(b)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		selected = append(selected, b)
	}
	director := projectDirector(boards)
	labels := make([]string, len(selected))
	paths := make([]string, len(selected))
	for i, b := range selected {
		labels[i] = baseProjectLabel(b, director)
		paths[i] = boardLabelPath(b)
	}
	resolved := disambiguateLabels(labels, paths)
	out := make(map[string]string, len(selected))
	for i, b := range selected {
		out[filesync.Root(b)] = resolved[i]
	}
	return out
}

// projectLabelForBoard picks b's label from the inbox-wide map, falling back
// to its undisambiguated label when no set was computed.
func projectLabelForBoard(b *db.Board, boards []db.Board) string {
	root := filesync.Root(b)
	if labels := inboxBoardLabels(boards); labels[root] != "" {
		return labels[root]
	}
	return baseProjectLabel(b, projectDirector(boards))
}

// disambiguateLabels starts each item with labels[i]. Items whose labels
// collide prepend just enough trailing path components of paths[i] to differ:
// two /work/api and /home/api boards become work/api and home/api. The base
// label counts as path components when it matches the path's suffix (a
// project_dir does); otherwise each prepended component sits before the label.
// Unique labels are unchanged, and identical paths stop at the path root
// instead of climbing forever.
func disambiguateLabels(labels, paths []string) []string {
	n := len(labels)
	out := make([]string, n)
	if n == 0 {
		return out
	}
	parts := make([][]string, n)
	suffix := make([]int, n)
	depth := make([]int, n)
	for i := range labels {
		parts[i] = pathComponents(paths[i])
		suffix[i] = matchingSuffix(labels[i], parts[i])
		out[i] = labels[i]
	}
	build := func(i int) string {
		p := parts[i]
		if suffix[i] > 0 {
			take := min(suffix[i]+depth[i], len(p))
			return strings.Join(p[len(p)-take:], "/")
		}
		if depth[i] == 0 || len(p) == 0 {
			return labels[i]
		}
		take := min(depth[i], len(p))
		return strings.Join(p[len(p)-take:], "/") + "/" + labels[i]
	}
	canExtend := func(i int) bool {
		if suffix[i] > 0 {
			return suffix[i]+depth[i] < len(parts[i])
		}
		return depth[i] < len(parts[i])
	}
	for {
		groups := map[string][]int{}
		for i, label := range out {
			groups[label] = append(groups[label], i)
		}
		progressed := false
		for _, idxs := range groups {
			if len(idxs) < 2 {
				continue
			}
			for _, i := range idxs {
				if canExtend(i) {
					depth[i]++
					out[i] = build(i)
					progressed = true
				}
			}
		}
		if !progressed {
			return out
		}
	}
}

func pathComponents(p string) []string {
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "." || p == "/" || p == "" {
		return nil
	}
	raw := strings.Split(strings.TrimPrefix(p, "/"), "/")
	out := make([]string, 0, len(raw))
	for _, part := range raw {
		if part != "" && part != "." {
			out = append(out, part)
		}
	}
	return out
}

func matchingSuffix(label string, parts []string) int {
	label = strings.Trim(strings.TrimSpace(filepath.ToSlash(label)), "/")
	if label == "" {
		return 0
	}
	lp := strings.Split(label, "/")
	if len(lp) > len(parts) {
		return 0
	}
	if slices.Contains(lp, "") {
		return 0
	}
	if slices.Equal(lp, parts[len(parts)-len(lp):]) {
		return len(lp)
	}
	return 0
}
