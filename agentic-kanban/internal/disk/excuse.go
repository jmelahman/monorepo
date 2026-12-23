package disk

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
)

// A process that cannot be inspected might hold anything, so it keeps
// everything until the user excuses its name with "kanban disk allow". The
// rules for what is never excused are applied again at every clearing, so
// editing the file does not get round them.

// excuses says whether the uninspectable process at dir, called name, may be
// passed over.
type excuses func(dir, name string) bool

// blockedError is a process that could not be inspected.
type blockedError struct {
	name string // "" when even the name cannot be read
	err  error
}

func (b *blockedError) Error() string {
	name := ""
	if b.name != "" {
		name = "(" + b.name + ") "
	}
	return name + "cannot be inspected: " + b.err.Error()
}

func (b *blockedError) Unwrap() error { return b.err }

type excuser struct {
	procRoot string
	// recorded are the names in the user's file.
	recorded []string
	busy     []string
}

// declared are the places the projects declare now.
func declared(projects []Project) []board.Clearable {
	var out []board.Clearable
	for _, p := range projects {
		out = append(out, p.Places...)
	}
	return out
}

func newExcuser(procRoot string, a approvals, places []board.Clearable) excuser {
	x := excuser{procRoot: procRoot, recorded: a.Excused}
	for _, list := range a.Places {
		for _, c := range list {
			x.busy = append(x.busy, c.Busy...)
		}
	}
	for _, c := range places {
		x.busy = append(x.busy, c.Busy...)
	}
	return x
}

func (x excuser) excuses(dir, name string) bool {
	return (slices.Contains(unreadableOK, name) || slices.Contains(x.recorded, name)) && x.never(dir, name) == ""
}

// never says why a process may not be excused, or "".
func (x excuser) never(dir, name string) string {
	switch {
	case name == "":
		return "its name cannot be read"
	case x.kanbans(dir):
		return "it belongs to a kanban job or session"
	case slices.Contains(x.busy, name):
		return "a place lists it as busy"
	case unreal(dir, name):
		return "it is an Unreal program"
	}
	return ""
}

func unreal(dir, name string) bool {
	lower := strings.ToLower(name)
	for _, p := range []string{"unreal", "shadercompile", "crashreport", "automationtool", "livecoding", "interchangework", "veloverse", "ue4", "ue5"} {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil {
		return !gone(err)
	}
	return bytes.Contains(cmdline, []byte("/Engine/Binaries/")) || bytes.Contains(cmdline, []byte("Unreal"))
}

// kanbans reports whether the process at dir, or one above it, is the server,
// a job or a session. When that cannot be told it says yes. It reads what
// stays readable for an uninspectable process: its cgroup, command line and
// parent.
func (x excuser) kanbans(dir string) bool {
	for range 64 {
		cgroup, err := os.ReadFile(filepath.Join(dir, "cgroup"))
		if err != nil && !gone(err) {
			return true
		}
		// The server's unit, and the units it starts for jobs and for session
		// terminals. These still tell once the parent has exited.
		for _, unit := range []string{"/kanban.service", "kanban-job-", "kanban-pty-"} {
			if bytes.Contains(cgroup, []byte(unit)) {
				return true
			}
		}
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil && !gone(err) {
			return true
		}
		args := strings.Split(string(cmdline), "\x00")
		if slices.Contains(args, "_pty-hold") || slices.Contains(args, "--pty-hold") ||
			(len(args) > 1 && filepath.Base(args[0]) == "kanban" && args[1] == "serve") {
			return true
		}
		// The environment is often unreadable here; it only adds to the above.
		environ, _ := os.ReadFile(filepath.Join(dir, "environ"))
		for kv := range bytes.SplitSeq(environ, []byte{0}) {
			for _, k := range []string{"KANBAN_SESSION_ID=", "KANBAN_JOB_ID=", "KANBAN_ACTOR="} {
				if bytes.HasPrefix(kv, []byte(k)) {
					return true
				}
			}
		}
		status, err := os.ReadFile(filepath.Join(dir, "status"))
		if err != nil {
			return !gone(err)
		}
		parent := 0
		for line := range strings.SplitSeq(string(status), "\n") {
			if rest, ok := strings.CutPrefix(line, "PPid:"); ok {
				parent, _ = strconv.Atoi(strings.TrimSpace(rest))
			}
		}
		switch {
		case parent <= 1:
			return false
		// Run inside the server, its own children are its jobs and sessions.
		case parent == os.Getpid():
			return true
		}
		dir = filepath.Join(x.procRoot, strconv.Itoa(parent))
	}
	return true
}

// Blocker is the processes of one name that cannot be inspected.
type Blocker struct {
	Name string
	PIDs []int
	// Never says why they cannot be excused, or is "".
	Never string
}

func (b Blocker) String() string {
	// The name is what matters; a few pids are enough to find one.
	var ids []string
	for _, pid := range b.PIDs[:min(len(b.PIDs), 3)] {
		ids = append(ids, strconv.Itoa(pid))
	}
	if more := len(b.PIDs) - len(ids); more > 0 {
		ids = append(ids, fmt.Sprintf("and %d more", more))
	}
	name := b.Name
	if name == "" {
		name = "unnamed"
	}
	why := ""
	if b.Never != "" {
		why = ": " + b.Never
	}
	return fmt.Sprintf("%s (pid %s%s)", name, strings.Join(ids, ", "), why)
}

// blockers lists every process that keeps everything by being uninspectable.
func (x excuser) blockers() ([]Blocker, error) {
	entries, err := os.ReadDir(x.procRoot)
	if err != nil {
		return nil, fmt.Errorf("cannot list running processes: %w", err)
	}
	var out []Blocker
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		dir := filepath.Join(x.procRoot, e.Name())
		var b *blockedError
		if !errors.As(oneProcessUses(dir, nil, nil, nil, x.excuses), &b) {
			continue
		}
		never := x.never(dir, b.name)
		i := slices.IndexFunc(out, func(o Blocker) bool { return o.Name == b.name && o.Never == never })
		if i < 0 {
			out = append(out, Blocker{Name: b.name, Never: never})
			i = len(out) - 1
		}
		out[i].PIDs = append(out[i].PIDs, pid)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func join(list []Blocker) string {
	parts := make([]string, len(list))
	for i, b := range list {
		parts[i] = b.String()
	}
	return strings.Join(parts, ", ")
}

// Blocked is one line naming the processes that keep everything, or "". Call
// it after Report.
func (env *Env) Blocked() (string, error) {
	all, err := env.excuse.blockers()
	if err != nil {
		return "", err
	}
	var can, cannot []Blocker
	for _, b := range all {
		if b.Never == "" {
			can = append(can, b)
		} else {
			cannot = append(cannot, b)
		}
	}
	if len(all) == 0 {
		return "", nil
	}
	line := "Nothing is cleared while processes cannot be inspected."
	if len(can) > 0 {
		line += " Run \"kanban disk allow\" in your own shell to excuse: " + join(can) + "."
	}
	if len(cannot) > 0 {
		line += " Cannot be excused, so wait for them to end: " + join(cannot) + "."
	}
	return line, nil
}

// Excuse records, in the user's file, the names of the processes that cannot
// be inspected right now, apart from those that are never excused. forget
// drops the names recorded before. It returns every name now recorded, those
// added, and the processes it refused.
func Excuse(path, procRoot string, places []board.Clearable, forget bool) (recorded, added []string, refused []Blocker, err error) {
	a, err := loadApprovals(path)
	if err != nil {
		return nil, nil, nil, err
	}
	if forget {
		a.Excused = nil
	}
	found, err := newExcuser(procRoot, a, places).blockers()
	if err != nil {
		return nil, nil, nil, err
	}
	for _, b := range found {
		switch {
		case b.Never != "":
			refused = append(refused, b)
		case !slices.Contains(a.Excused, b.Name):
			a.Excused = append(a.Excused, b.Name)
			added = append(added, b.Name)
		}
	}
	return a.Excused, added, refused, a.save(path)
}
