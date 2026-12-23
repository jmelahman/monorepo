package board

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/harness"
)

var ticketSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidSlug reports whether sl is a valid ticket slug. Slugs become file names
// under .board/tickets, so Store only joins slugs that pass this allowlist.
func ValidSlug(sl string) bool { return ticketSlugRE.MatchString(sl) }

// ErrInvalidSlug is returned when a ticket slug fails ValidSlug.
var ErrInvalidSlug = errors.New("invalid ticket slug")

var staffNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func validateClearable(places []Clearable) error {
	for i, c := range places {
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Path) == "" {
			return fmt.Errorf("clearable[%d] needs a name and a path", i)
		}
		if slices.Contains(strings.Split(c.Path, "/"), "..") || strings.Contains(c.Path, "**") {
			return fmt.Errorf("clearable[%d] path %q may not use \"..\" or \"**\"", i, c.Path)
		}
		if c.KeepNewest < 0 {
			return fmt.Errorf("clearable[%d] keep_newest must be >= 0", i)
		}
	}
	return nil
}

func (b *Board) validate(root string) error {
	if b.Version != Version {
		return fmt.Errorf("version %d, want %d", b.Version, Version)
	}
	if strings.TrimSpace(b.Name) == "" {
		return errors.New("name is empty")
	}
	if len(b.Columns) == 0 {
		return errors.New("no columns")
	}
	if err := uniqueNames("column", b.Columns); err != nil {
		return err
	}
	if err := uniqueNames("lane", b.Lanes); err != nil {
		return err
	}
	for column, mode := range b.ColumnSort {
		if !slices.Contains(b.Columns, column) {
			return fmt.Errorf("column_sort %q is not a column", column)
		}
		if mode != ColumnSortNewestFirst {
			return fmt.Errorf("column_sort %q mode %q is not %q", column, mode, ColumnSortNewestFirst)
		}
	}
	if err := ValidateResourceMinMemory(b.ResourceMinMemoryGB); err != nil {
		return err
	}
	if err := validateClearable(b.Clearable); err != nil {
		return err
	}
	if b.Director != nil {
		if b.Director.Mode != "" {
			switch b.Director.Mode {
			case ModeInteractive, ModeOperator:
			default:
				return fmt.Errorf("director mode %q is not one of %q, %q", b.Director.Mode, ModeInteractive, ModeOperator)
			}
		}
		for id, limit := range b.Director.HarnessLimits {
			if strings.TrimSpace(id) == "" {
				return errors.New("director harness_limits has empty harness name")
			}
			if limit < 0 {
				return fmt.Errorf("director harness_limits[%q] must be >= 0, got %d", id, limit)
			}
		}
		if m := b.Director.CheckinMinutes; m != nil && *m < 0 {
			return fmt.Errorf("director checkin_minutes must be >= 0, got %d", *m)
		}
		if b.Director.CheckinAfterMinutes < 0 {
			return fmt.Errorf("director checkin_after_minutes must be >= 0, got %d", b.Director.CheckinAfterMinutes)
		}
		if a := b.Director.AutoReview; a != nil {
			if err := validateAutoReview(a); err != nil {
				return err
			}
		}
		if m := b.Director.MetaReview; m != nil {
			if m.MaxPerDay < 0 {
				return fmt.Errorf("director meta_review.max_per_day must be >= 0, got %d", m.MaxPerDay)
			}
			if h := strings.TrimSpace(m.Harness); h != "" && h != "opencode" && h != "claude" {
				return fmt.Errorf("director meta_review.harness %q is not supported (use opencode or claude)", m.Harness)
			}
		}
		for i, cmd := range b.Director.Check {
			if strings.TrimSpace(cmd) == "" {
				return fmt.Errorf("director check[%d] is empty", i)
			}
		}
		if err := validateStaff(root, b.Director.Staff); err != nil {
			return err
		}
	}
	return nil
}

func validateAutoReview(a *AutoReview) error {
	if r := strings.TrimSpace(a.Reviewer); r != "" && r != "opencode" && r != "claude" {
		return fmt.Errorf("director auto_review.reviewer %q is not supported (use opencode or claude)", a.Reviewer)
	}
	if r := strings.TrimSpace(a.FallbackReviewer); r != "" && r != "opencode" && r != "claude" {
		return fmt.Errorf("director auto_review.fallback_reviewer %q is not supported (use opencode or claude)", a.FallbackReviewer)
	}
	if a.MaxRounds < 0 {
		return fmt.Errorf("director auto_review.max_rounds must be >= 0, got %d", a.MaxRounds)
	}
	if a.Timeout < 0 {
		return fmt.Errorf("director auto_review.timeout must be >= 0, got %s", a.Timeout)
	}
	if a.Timeout > MaxAutoReviewTimeout {
		return fmt.Errorf("director auto_review.timeout must be at most %s, got %s", MaxAutoReviewTimeout, a.Timeout)
	}
	for _, id := range a.For {
		if strings.TrimSpace(id) == "" {
			return errors.New("director auto_review.for has empty harness name")
		}
	}
	return nil
}

// ValidateResourceMinMemory checks resource_min_memory_gb as loading
// board.json does.
func ValidateResourceMinMemory(limits map[string]float64) error {
	for resource, gb := range limits {
		if strings.TrimSpace(resource) == "" {
			return errors.New("resource_min_memory_gb has empty resource name")
		}
		if math.IsNaN(gb) || math.IsInf(gb, 0) || gb < 0 {
			return fmt.Errorf("resource_min_memory_gb[%q] must be >= 0, got %v", resource, gb)
		}
	}
	return nil
}

func validateStaff(root string, staff []StaffAgent) error {
	seen := map[string]bool{}
	for i, s := range staff {
		if !staffNameRE.MatchString(s.Name) {
			return fmt.Errorf("director staff[%d] name %q must match %s", i, s.Name, staffNameRE)
		}
		if seen[s.Name] {
			return fmt.Errorf("director staff name %q twice", s.Name)
		}
		seen[s.Name] = true
		if s.Harness == "" || !harness.IsKnown(s.Harness) {
			return fmt.Errorf("director staff %q has unknown harness %q", s.Name, s.Harness)
		}
		if !slices.Contains(staffHarnesses, s.Harness) {
			return fmt.Errorf("director staff %q harness %q is not supported for staff agents (use %s)", s.Name, s.Harness, strings.Join(staffHarnesses, ", "))
		}
		if strings.TrimSpace(s.BriefFile) == "" {
			return fmt.Errorf("director staff %q has empty brief_file", s.Name)
		}
		if _, err := StaffBriefPath(root, s.BriefFile); err != nil {
			return fmt.Errorf("director staff %q %w", s.Name, err)
		}
	}
	return nil
}

// StaffBriefPath resolves a staff agent's brief_file under root. Brief files
// come from board.json, so reject absolute paths, paths that escape root,
// symlinks at any component, and targets that resolve outside root.
func StaffBriefPath(root, rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", errors.New("brief_file is empty")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("brief_file %q must be relative to the board root", rel)
	}
	clean := filepath.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("brief_file %q must stay under the board root", rel)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("brief_file %q: resolve board root: %w", rel, err)
	}
	cur := root
	parts := strings.Split(clean, string(filepath.Separator))
	var fi os.FileInfo
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return "", fmt.Errorf("brief_file %q: %w", rel, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("brief_file %q: %s is a symlink", rel, cur)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", fmt.Errorf("brief_file %q: %s is not a directory", rel, cur)
		}
		fi = info
	}
	realPath, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", fmt.Errorf("brief_file %q: %w", rel, err)
	}
	if !pathWithin(realRoot, realPath) {
		return "", fmt.Errorf("brief_file %q resolves outside the board root", rel)
	}
	if fi.IsDir() {
		return "", fmt.Errorf("brief_file %q is a directory", rel)
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("brief_file %q is not a regular file", rel)
	}
	return cur, nil
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func uniqueNames(what string, names []string) error {
	seen := map[string]bool{}
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			return fmt.Errorf("empty %s name", what)
		}
		if seen[n] {
			return fmt.Errorf("%s %q twice", what, n)
		}
		seen[n] = true
	}
	return nil
}

// validate checks a ticket against its board. It doesn't check Parent: a
// dangling parent is a stale link, not a broken ticket.
func (t *Ticket) validate(b *Board) error {
	if strings.TrimSpace(t.Title) == "" {
		return errors.New("title is empty")
	}
	if !slices.Contains(b.Columns, t.Column) {
		return fmt.Errorf("column %q is not one of %q", t.Column, b.Columns)
	}
	if t.Lane != "" && !slices.Contains(b.Lanes, t.Lane) {
		return fmt.Errorf("lane %q is not one of %q", t.Lane, b.Lanes)
	}
	for i, n := range t.Notes {
		if (n.X == nil) != (n.Y == nil) {
			return fmt.Errorf("note %d has only one of x and y", i)
		}
		if n.X != nil && (*n.X < 0 || *n.X > 1 || *n.Y < 0 || *n.Y > 1) {
			return fmt.Errorf("note %d is pinned outside its picture", i)
		}
	}
	if t.NeedsUser != nil && strings.TrimSpace(t.NeedsUser.Question) == "" {
		return errors.New("needs_user has no question")
	}
	return nil
}
