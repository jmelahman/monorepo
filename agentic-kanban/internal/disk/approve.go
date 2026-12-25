package disk

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// approval is one clearable entry the user allowed, with where its fixed
// leading folder resolved at that moment.
type approval struct {
	board.Clearable
	Prefix string `json:"resolved_prefix"`
}

// approvals is the user's file.
type approvals struct {
	// Places are keyed by resolved project root.
	Places map[string][]approval `json:"places"`
	// Excused names processes that cannot be inspected and that the user lets
	// clearing pass over.
	Excused []string `json:"excused_processes,omitempty"`
}

// ApprovalsPath is the file holding the approved places. It sits beside the
// user config because session sandboxes, the director's included, mount that
// read-only: only the user's own terminal can write it. Keep it out of the data
// directory and the API.
func ApprovalsPath() (string, error) {
	cfg, err := kanbantoml.UserPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(cfg), "clearable.json"), nil
}

func loadApprovals(path string) (approvals, error) {
	a := approvals{Places: map[string][]approval{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return a, fmt.Errorf("%s: %w", path, err)
	}
	return a, nil
}

// find returns the approval matching the declared entry exactly: a changed
// entry is not approved.
func (a approvals) find(root string, c board.Clearable) (approval, bool) {
	for _, have := range a.Places[root] {
		if reflect.DeepEqual(have.Clearable, c) {
			return have, true
		}
	}
	return approval{}, false
}

// Approve records places as the user's whole list for the project at root,
// replacing what was there. No places withdraws the approval.
func Approve(path, root, home string, places []board.Clearable) error {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	a, err := loadApprovals(path)
	if err != nil {
		return err
	}
	var list []approval
	for _, c := range places {
		prefix, err := resolvedPrefix(c, root, home)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		list = append(list, approval{Clearable: c, Prefix: prefix})
	}
	if len(list) == 0 {
		delete(a.Places, root)
	} else {
		a.Places[root] = list
	}
	return a.save(path)
}

// resolvedPrefix is where a declared entry's fixed leading folder is now.
func resolvedPrefix(c board.Clearable, root, home string) (string, error) {
	pattern, err := expand(c.Path, root, home)
	if err != nil {
		return "", err
	}
	prefix, _ := split(pattern)
	dest, err := filepath.EvalSymlinks(prefix)
	if errors.Is(err, fs.ErrNotExist) {
		return prefix, nil
	}
	return dest, err
}

// Withdraw drops the project's approvals and reports whether it had any. With
// none, the file is left alone, or not made.
func Withdraw(path, root string) (bool, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, err
	}
	a, err := loadApprovals(path)
	if err != nil {
		return false, err
	}
	if _, ok := a.Places[root]; !ok {
		return false, nil
	}
	delete(a.Places, root)
	return true, a.save(path)
}

// ForgetExcused drops the recorded process names without recording others.
func ForgetExcused(path string) error {
	a, err := loadApprovals(path)
	if err != nil || len(a.Excused) == 0 {
		return err
	}
	a.Excused = nil
	return a.save(path)
}

// Notice says what the user has to do before the declared places can be
// cleared, and is empty when there is nothing to do.
func Notice(env *Env, projects []Project) (string, error) {
	a, err := loadApprovals(env.Approvals)
	if err != nil {
		return "", err
	}
	declared := 0
	var waiting []string
	for _, p := range projects {
		root, ok := resolved(p.Root)
		if !ok {
			continue
		}
		for _, c := range p.Places {
			declared++
			if have, ok := a.find(root, c); ok {
				if prefix, err := resolvedPrefix(c, root, env.Home); err == nil && prefix == have.Prefix {
					continue
				}
			}
			waiting = append(waiting, fmt.Sprintf("%q of %s", c.Name, root))
		}
	}
	switch {
	case declared == 0:
		return "nothing can be cleared: no board declares a place. List places under \"clearable\" in a project's " +
			".board/board.json (docs/guide/disk.md), then run this in your own shell: kanban disk allow", nil
	case len(waiting) > 0:
		return fmt.Sprintf("%d of %d declared places await your approval (%s). Run this in your own shell: kanban disk allow",
			len(waiting), declared, strings.Join(waiting, ", ")), nil
	}
	return "", nil
}

func (a approvals) save(path string) error {
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// expand makes a declared path absolute.
func expand(p, root, home string) (string, error) {
	switch {
	case strings.HasPrefix(p, "~/"):
		p = filepath.Join(home, p[2:])
	case !filepath.IsAbs(p):
		p = filepath.Join(root, p)
	}
	p = filepath.Clean(p)
	if strings.Count(p, string(filepath.Separator)) < 3 {
		return "", fmt.Errorf("path %q is too close to the filesystem root", p)
	}
	return p, nil
}

// split cuts a pattern into its fixed leading folder and the rest, which
// starts at the first component with a wildcard (or is the last component).
func split(pattern string) (prefix, rest string) {
	parts := strings.Split(pattern, string(filepath.Separator))
	i := 0
	for i < len(parts)-1 && !strings.ContainsAny(parts[i], `*?[\`) {
		i++
	}
	return string(filepath.Separator) + filepath.Join(parts[:i]...), filepath.Join(parts[i:]...)
}
