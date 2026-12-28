package kanbantoml

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// Kind classifies a config key so callers can validate, coerce, and render it
// without hard-coding per-key types. Top-level keys are scalars, arrays, maps,
// or arrays-of-tables; the nested fields of table entries (TaskEntry) are
// validated by unmarshaling into their Go structs.
type Kind string

const (
	KindBool        Kind = "bool"
	KindString      Kind = "string"
	KindStringArray Kind = "string_array"
	KindStringMap   Kind = "string_map"
	KindFloat       Kind = "float"
	KindTableArray  Kind = "table_array"
)

// KeySpec describes one configurable key. Validate, when non-nil, runs on the
// normalized Go value (e.g. a parsed duration string or a []TaskEntry) and
// returns a user-facing error. Validations that depend on other packages
// (e.g. harness.IsKnown) live in the API handler to avoid import cycles.
type KeySpec struct {
	Key      string
	Kind     Kind
	Validate func(v any) error
}

// schema is the ordered registry of every writable config key. Ordering drives
// `config list` output; keep it grouped by section.
var schema = []KeySpec{
	{Key: "board.default", Kind: KindString},

	{Key: "server.allowed_hosts", Kind: KindStringArray},

	{Key: "harness.id", Kind: KindString},
	{Key: "harness.opencode_model", Kind: KindString},
	{Key: "harness.agy_worker_model", Kind: KindString},
	{Key: "harness.codex_worker_model", Kind: KindString},
	{Key: "harness.codex_director_model", Kind: KindString},
	{Key: "harness.codex_model", Kind: KindString},

	{Key: "sync.allow_rebase", Kind: KindBool},
	{Key: "sync.allow_merge", Kind: KindBool},

	{Key: "merge.allow_merge_commit", Kind: KindBool},
	{Key: "merge.allow_squash", Kind: KindBool},
	{Key: "merge.allow_rebase", Kind: KindBool},
	{Key: "merge.ai_commit_message", Kind: KindBool},
	{Key: "merge.default_strategy", Kind: KindString, Validate: validateMergeStrategy},

	{Key: "worktrees.root", Kind: KindString},

	{Key: "agents.bin_dir", Kind: KindString},

	{Key: "git.sign_commits", Kind: KindBool},

	{Key: "plans.dir", Kind: KindString},

	{Key: "branches.prefix", Kind: KindString},

	{Key: "sandbox.enabled", Kind: KindBool},
	{Key: "sandbox.profile", Kind: KindString, Validate: validateSandboxProfile},
	{Key: "sandbox.nix_develop", Kind: KindString},
	{Key: "sandbox.binds", Kind: KindStringArray},
	{Key: "sandbox.ro_binds", Kind: KindStringArray},
	{Key: "sandbox.inherit_env", Kind: KindStringArray},
	{Key: "sandbox.env", Kind: KindStringMap},

	{Key: "errors.enabled", Kind: KindBool},
	{Key: "errors.board_name", Kind: KindString},
	{Key: "errors.notify_staff", Kind: KindString},
	{Key: "errors.notify_board", Kind: KindString},

	{Key: "decision.backend", Kind: KindString, Validate: validateDecisionBackend},
	{Key: "decision.endpoint", Kind: KindString},
	{Key: "decision.account_id", Kind: KindString},
	{Key: "decision.model", Kind: KindString},
	{Key: "decision.sre_threshold", Kind: KindFloat, Validate: validateSreThreshold},
	{Key: "decision.checkin_progressing_threshold", Kind: KindFloat, Validate: validateCheckinProgressingThreshold},
	{Key: "decision.permission_threshold", Kind: KindFloat, Validate: func(v any) error {
		f, _ := v.(float64)
		if !(f >= 0 && f <= 1) {
			return errors.New("decision.permission_threshold must be between 0 and 1")
		}
		return nil
	}},
	{Key: "decision.capacity_alerts_enabled", Kind: KindBool},
	{Key: "decision.idle_capacity_cooldown", Kind: KindString, Validate: validateDecisionDuration("decision.idle_capacity_cooldown")},
	{Key: "decision.ready_stall_after", Kind: KindString, Validate: validateDecisionDuration("decision.ready_stall_after")},
	{Key: "decision.timeout", Kind: KindString, Validate: validatePositiveDuration("decision.timeout")},
	{Key: "decision.finished_timeout", Kind: KindString, Validate: validatePositiveDuration("decision.finished_timeout")},
	{Key: "decision.error_timeout", Kind: KindString, Validate: validatePositiveDuration("decision.error_timeout")},
	{Key: "decision.checkin_timeout", Kind: KindString, Validate: validatePositiveDuration("decision.checkin_timeout")},
	{Key: "decision.checkin_total_timeout", Kind: KindString, Validate: validatePositiveDuration("decision.checkin_total_timeout")},

	{Key: "disk.warn_free_gb", Kind: KindFloat, Validate: validateDiskWarnGB},
	{Key: "disk.warn_free_percent", Kind: KindFloat, Validate: validateDiskWarnPercent},

	{Key: "dev_toolbar.enabled", Kind: KindBool},

	{Key: "task", Kind: KindTableArray, Validate: validateTasks},
}

// Schema returns the ordered list of writable config keys.
func Schema() []KeySpec {
	out := make([]KeySpec, len(schema))
	copy(out, schema)
	return out
}

// Lookup resolves a dotted key to its spec. For a StringMap key it also
// accepts a single-entry address (e.g. "sandbox.env.FOO"),
// returning the spec and the trailing map key ("FOO"). mapSubkey is "" for an
// exact key match.
func Lookup(key string) (spec KeySpec, mapSubkey string, ok bool) {
	for _, s := range schema {
		if s.Key == key {
			return s, "", true
		}
	}
	for _, s := range schema {
		if s.Kind == KindStringMap && strings.HasPrefix(key, s.Key+".") {
			sub := strings.TrimPrefix(key, s.Key+".")
			if sub != "" && !strings.Contains(sub, ".") {
				return s, sub, true
			}
		}
	}
	return KeySpec{}, "", false
}

// MergeStrategies is the set of strategies `POST /api/tickets/{id}/merge`
// accepts, in the order they are offered. Exported so the API layer and the
// config validator agree on one list.
var MergeStrategies = []string{"merge-commit", "squash", "rebase"}

func validateMergeStrategy(v any) error {
	s, _ := v.(string)
	if slices.Contains(MergeStrategies, s) {
		return nil
	}
	return fmt.Errorf("merge.default_strategy must be one of %s", strings.Join(MergeStrategies, ", "))
}

func validateSandboxProfile(v any) error {
	s, _ := v.(string)
	switch s {
	case "", "default", "restricted":
		return nil
	}
	return errors.New("sandbox.profile must be empty, default, or restricted")
}

func validateDecisionBackend(v any) error {
	s, _ := v.(string)
	switch s {
	case "", "kev", "clef":
		return nil
	}
	return errors.New("decision.backend must be empty, kev, or clef")
}

func validateSreThreshold(v any) error {
	f, _ := v.(float64)
	if f < 0 || f > 1 {
		return errors.New("decision.sre_threshold must be between 0 and 1")
	}
	return nil
}

func validateCheckinProgressingThreshold(v any) error {
	f, _ := v.(float64)
	if f < 0 || f > 1 {
		return errors.New("decision.checkin_progressing_threshold must be between 0 and 1")
	}
	return nil
}

func validateDecisionDuration(key string) func(any) error {
	return func(v any) error {
		raw, _ := v.(string)
		if d, err := time.ParseDuration(raw); err != nil || d < 0 {
			return fmt.Errorf("%s must be a non-negative duration (such as 10m, or 0 to disable)", key)
		}
		return nil
	}
}

func validatePositiveDuration(key string) func(any) error {
	return func(v any) error {
		raw, _ := v.(string)
		if d, err := time.ParseDuration(raw); err != nil || d <= 0 {
			return fmt.Errorf("%s must be a positive duration (such as 30s or 2m)", key)
		}
		return nil
	}
}

func validateDiskWarnGB(v any) error {
	f, _ := v.(float64)
	if f < 0 {
		return errors.New("disk.warn_free_gb must be a non-negative number (0 disables the GB bound)")
	}
	return nil
}

func validateDiskWarnPercent(v any) error {
	f, _ := v.(float64)
	if f < 0 || f > 100 {
		return errors.New("disk.warn_free_percent must be between 0 and 100 (0 disables the percent bound)")
	}
	return nil
}

func validateTasks(v any) error {
	ts, _ := v.([]TaskEntry)
	for i, t := range ts {
		if strings.TrimSpace(t.Label) == "" {
			return fmt.Errorf("task[%d]: label is required", i)
		}
	}
	return nil
}

func typeErr(key, want string) error {
	return fmt.Errorf("%s expects a %s", key, want)
}

// NormalizeValue validates a raw JSON value for the given dotted key and
// converts it to a Go value suitable for writing via go-toml (bool, string,
// []string, map[string]string, []TaskEntry, or a string for a
// single map entry). A JSON null is rejected — callers clear keys via unset.
func NormalizeValue(key string, raw json.RawMessage) (any, error) {
	spec, sub, ok := Lookup(key)
	if !ok {
		return nil, fmt.Errorf("unknown config key %q", key)
	}
	if isJSONNull(raw) {
		return nil, fmt.Errorf("null value for %q; use unset to clear it", key)
	}
	if sub != "" {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, typeErr(key, "string")
		}
		return s, nil
	}

	var val any
	switch spec.Kind {
	case KindBool:
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, typeErr(key, "boolean")
		}
		val = b
	case KindString:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, typeErr(key, "string")
		}
		val = s
	case KindStringArray:
		var a []string
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, typeErr(key, "array of strings")
		}
		val = a
	case KindStringMap:
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, typeErr(key, "object of strings")
		}
		val = m
	case KindFloat:
		var f float64
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, typeErr(key, "number")
		}
		val = f
	case KindTableArray:
		switch key {
		case "task":
			var t []TaskEntry
			if err := json.Unmarshal(raw, &t); err != nil {
				return nil, typeErr(key, "array of {label, container_port}")
			}
			val = t
		default:
			return nil, fmt.Errorf("unsupported table key %q", key)
		}
	default:
		return nil, fmt.Errorf("unsupported kind for %q", key)
	}

	if spec.Validate != nil {
		if err := spec.Validate(val); err != nil {
			return nil, err
		}
	}
	return val, nil
}

// CoerceCLIValue turns a CLI string argument into a Go value for the given
// key. Booleans accept true/false; strings pass through; collections expect a
// JSON document (e.g. '["--a"]' or '[{"label":"web","container_port":3000}]').
// A single map entry (sandbox.env.FOO) takes a bare string.
func CoerceCLIValue(key, raw string) (any, error) {
	spec, sub, ok := Lookup(key)
	if !ok {
		return nil, fmt.Errorf("unknown config key %q", key)
	}
	if sub != "" {
		return raw, nil
	}
	switch spec.Kind {
	case KindBool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("%s expects true or false, got %q", key, raw)
		}
		return b, nil
	case KindString:
		return raw, nil
	case KindFloat:
		f, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("%s expects a number, got %q", key, raw)
		}
		return f, nil
	case KindStringArray, KindStringMap, KindTableArray:
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, fmt.Errorf("%s expects a JSON value: %w", key, err)
		}
		return v, nil
	default:
		return nil, fmt.Errorf("unsupported kind for %q", key)
	}
}

// GetValue returns the value of a dotted key from a loaded File and whether it
// is set. Collection values are returned as their typed slices/maps. Map
// sub-keys (sandbox.env.FOO) are not resolved here — callers
// index the returned map themselves.
func GetValue(f File, key string) (any, bool) {
	for _, get := range []func(File, string) (any, bool){
		getCoreValue, getHarnessValue, getRepoValue, getSandboxValue, getServiceValue, getDecisionValue, getDiskValue,
	} {
		if v, ok := get(f, key); ok {
			return v, true
		}
	}
	return nil, false
}

// getCoreValue resolves the board/harness/sync/merge keys for GetValue.
func getCoreValue(f File, key string) (any, bool) {
	switch key {
	case "board.default":
		if f.Board != nil && f.Board.Default != nil {
			return *f.Board.Default, true
		}
	case "sync.allow_rebase":
		if f.Sync != nil && f.Sync.AllowRebase != nil {
			return *f.Sync.AllowRebase, true
		}
	case "sync.allow_merge":
		if f.Sync != nil && f.Sync.AllowMerge != nil {
			return *f.Sync.AllowMerge, true
		}
	case "merge.allow_merge_commit":
		if f.Merge != nil && f.Merge.AllowMergeCommit != nil {
			return *f.Merge.AllowMergeCommit, true
		}
	case "merge.allow_squash":
		if f.Merge != nil && f.Merge.AllowSquash != nil {
			return *f.Merge.AllowSquash, true
		}
	case "merge.allow_rebase":
		if f.Merge != nil && f.Merge.AllowRebase != nil {
			return *f.Merge.AllowRebase, true
		}
	case "merge.ai_commit_message":
		if f.Merge != nil && f.Merge.AICommitMessage != nil {
			return *f.Merge.AICommitMessage, true
		}
	case "merge.default_strategy":
		if f.Merge != nil && f.Merge.DefaultStrategy != nil {
			return *f.Merge.DefaultStrategy, true
		}
	}
	return nil, false
}

// getHarnessValue resolves the harness keys for GetValue.
func getHarnessValue(f File, key string) (any, bool) {
	h := f.Harness
	if h == nil {
		return nil, false
	}
	switch key {
	case "harness.id":
		if h.ID != nil {
			return *h.ID, true
		}
	case "harness.opencode_model":
		if h.OpencodeModel != nil {
			return *h.OpencodeModel, true
		}
	case "harness.agy_worker_model":
		if h.AgyWorkerModel != nil {
			return *h.AgyWorkerModel, true
		}
	case "harness.codex_worker_model":
		if h.CodexWorkerModel != nil {
			return *h.CodexWorkerModel, true
		}
	case "harness.codex_director_model":
		if h.CodexDirectorModel != nil {
			return *h.CodexDirectorModel, true
		}
	case "harness.codex_model":
		if h.CodexModel != nil {
			return *h.CodexModel, true
		}
	}
	return nil, false
}

// getRepoValue resolves the worktrees/git/plans/branches keys for GetValue.
func getRepoValue(f File, key string) (any, bool) {
	switch key {
	case "worktrees.root":
		if f.Worktrees != nil && f.Worktrees.Root != nil {
			return *f.Worktrees.Root, true
		}
	case "agents.bin_dir":
		if f.Agents != nil && f.Agents.BinDir != nil {
			return *f.Agents.BinDir, true
		}
	case "git.sign_commits":
		if f.Git != nil && f.Git.SignCommits != nil {
			return *f.Git.SignCommits, true
		}
	case "plans.dir":
		if f.Plans != nil && f.Plans.Dir != nil {
			return *f.Plans.Dir, true
		}
	case "branches.prefix":
		if f.Branches != nil && f.Branches.Prefix != nil {
			return *f.Branches.Prefix, true
		}
	}
	return nil, false
}

// getSandboxValue resolves the sandbox keys for GetValue.
func getSandboxValue(f File, key string) (any, bool) {
	s := f.Sandbox
	if s == nil {
		return nil, false
	}
	switch key {
	case "sandbox.enabled":
		if s.Enabled != nil {
			return *s.Enabled, true
		}
	case "sandbox.profile":
		if s.Profile != nil {
			return *s.Profile, true
		}
	case "sandbox.nix_develop":
		if s.NixDevelop != nil {
			return *s.NixDevelop, true
		}
	case "sandbox.binds":
		if s.Binds != nil {
			return s.Binds, true
		}
	case "sandbox.ro_binds":
		if s.ROBinds != nil {
			return s.ROBinds, true
		}
	case "sandbox.inherit_env":
		if s.InheritEnv != nil {
			return s.InheritEnv, true
		}
	case "sandbox.env":
		if s.Env != nil {
			return s.Env, true
		}
	}
	return nil, false
}

// getServiceValue resolves the errors/dev_toolbar/task keys for GetValue.
func getServiceValue(f File, key string) (any, bool) {
	switch key {
	case "server.allowed_hosts":
		if f.Server != nil && f.Server.AllowedHosts != nil {
			return f.Server.AllowedHosts, true
		}
	case "errors.enabled":
		if f.Errors != nil && f.Errors.Enabled != nil {
			return *f.Errors.Enabled, true
		}
	case "errors.board_name":
		if f.Errors != nil && f.Errors.BoardName != nil {
			return *f.Errors.BoardName, true
		}
	case "errors.notify_staff":
		if f.Errors != nil && f.Errors.NotifyStaff != nil {
			return *f.Errors.NotifyStaff, true
		}
	case "errors.notify_board":
		if f.Errors != nil && f.Errors.NotifyBoard != nil {
			return *f.Errors.NotifyBoard, true
		}
	case "dev_toolbar.enabled":
		if f.DevToolbar != nil && f.DevToolbar.Enabled != nil {
			return *f.DevToolbar.Enabled, true
		}
	case "task":
		if f.Tasks != nil {
			return f.Tasks, true
		}
	}
	return nil, false
}

// getDiskValue resolves the disk free-space warning keys.
func getDiskValue(f File, key string) (any, bool) {
	d := f.Disk
	if d == nil {
		return nil, false
	}
	switch key {
	case "disk.warn_free_gb":
		if d.WarnFreeGB != nil {
			return *d.WarnFreeGB, true
		}
	case "disk.warn_free_percent":
		if d.WarnFreePercent != nil {
			return *d.WarnFreePercent, true
		}
	}
	return nil, false
}

// getDecisionValue resolves the shared decision-model keys.
func getDecisionValue(f File, key string) (any, bool) {
	d := f.Decision
	if d == nil {
		return nil, false
	}
	switch key {
	case "decision.backend":
		if d.Backend != nil {
			return *d.Backend, true
		}
	case "decision.endpoint":
		if d.Endpoint != nil {
			return *d.Endpoint, true
		}
	case "decision.account_id":
		if d.AccountID != nil {
			return *d.AccountID, true
		}
	case "decision.model":
		if d.Model != nil {
			return *d.Model, true
		}
	case "decision.sre_threshold":
		if d.SreThreshold != nil {
			return *d.SreThreshold, true
		}
	case "decision.checkin_progressing_threshold":
		if d.CheckinProgressingThreshold != nil {
			return *d.CheckinProgressingThreshold, true
		}
	case "decision.permission_threshold":
		if d.PermissionThreshold != nil {
			return *d.PermissionThreshold, true
		}
	case "decision.capacity_alerts_enabled":
		if d.CapacityAlertsEnabled != nil {
			return *d.CapacityAlertsEnabled, true
		}
	case "decision.idle_capacity_cooldown":
		if d.IdleCapacityCooldown != nil {
			return *d.IdleCapacityCooldown, true
		}
	case "decision.ready_stall_after":
		if d.ReadyStallAfter != nil {
			return *d.ReadyStallAfter, true
		}
	case "decision.timeout":
		if d.Timeout != nil {
			return *d.Timeout, true
		}
	case "decision.finished_timeout":
		if d.FinishedTimeout != nil {
			return *d.FinishedTimeout, true
		}
	case "decision.error_timeout":
		if d.ErrorTimeout != nil {
			return *d.ErrorTimeout, true
		}
	case "decision.checkin_timeout":
		if d.CheckinTimeout != nil {
			return *d.CheckinTimeout, true
		}
	case "decision.checkin_total_timeout":
		if d.CheckinTotalTimeout != nil {
			return *d.CheckinTotalTimeout, true
		}
	}
	return nil, false
}

// LoadLayers reads the project file (for repoPath) and the user file
// separately, without merging, so callers can attribute each effective value
// to the layer that set it. Either layer may be empty.
func LoadLayers(repoPath string) (project, user File) {
	project = readProjectAt(repoPath, repoPath)
	if path, err := UserPath(); err == nil {
		user = readFileAt(path)
	}
	return project, user
}

// EditFile applies dotted-key sets and unsets to a TOML file, preserving every
// other key already present. Set values may be scalars, []string,
// map[string]string, or typed table slices — go-toml marshals them via their
// struct tags. Unset removes the leaf and prunes any sections it leaves empty;
// an empty result deletes the file. Writes are atomic (temp file + rename) and
// serialized per path so concurrent callers (e.g. /api/settings and
// /api/config) never clobber each other.
func EditFile(path string, sets map[string]any, unsets []string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("config file path is empty")
	}
	path = filepath.Clean(path)
	// Edit a symlink's target rather than replacing the link: undot keeps
	// .kanban.toml as a root link into .config/, and the atomic rename (or the
	// remove of an emptied file) below would otherwise act on the link itself.
	path = resolveLink(path)

	mu := fileMutex(path)
	mu.Lock()
	defer mu.Unlock()

	root := map[string]any{}
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		if err := toml.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	for key, val := range sets {
		setPath(root, strings.Split(key, "."), val)
	}
	for _, key := range unsets {
		unsetPath(root, strings.Split(key, "."))
	}

	if len(root) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := toml.Marshal(root)
	if err != nil {
		return err
	}
	return atomicWrite(path, out)
}

// setPath assigns value at the nested map location named by segs, creating
// intermediate maps as needed. A single segment writes a top-level key (e.g.
// "task"). A non-map intermediate is replaced with a fresh map.
func setPath(root map[string]any, segs []string, value any) {
	m := root
	for _, s := range segs[:len(segs)-1] {
		next, ok := m[s].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[s] = next
		}
		m = next
	}
	m[segs[len(segs)-1]] = value
}

// unsetPath removes the leaf named by segs and prunes any ancestor maps left
// empty by the removal.
func unsetPath(root map[string]any, segs []string) {
	if len(segs) == 1 {
		delete(root, segs[0])
		return
	}
	chain := []map[string]any{root}
	m := root
	for _, s := range segs[:len(segs)-1] {
		next, ok := m[s].(map[string]any)
		if !ok {
			return // nothing to unset
		}
		chain = append(chain, next)
		m = next
	}
	delete(m, segs[len(segs)-1])
	for i := len(chain) - 1; i >= 1; i-- {
		if len(chain[i]) == 0 {
			delete(chain[i-1], segs[i-1])
		} else {
			break
		}
	}
}

// resolveLink follows path through any symlinks to the file they name, even
// when that file doesn't exist yet (a dangling link is followed hop by hop).
// A path that isn't a link, or a loop, comes back as given.
func resolveLink(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	cur := path
	for range 40 {
		fi, err := os.Lstat(cur)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			return cur
		}
		dest, err := os.Readlink(cur)
		if err != nil {
			return cur
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(cur), dest)
		}
		cur = filepath.Clean(dest)
	}
	return path
}

// atomicWrite writes data to a fresh temp file beside path and renames it
// into place. The temp file is created exclusively under a random name: a
// fixed name like path+".tmp" can be pre-planted as a symlink, and writing
// through it overwrites whatever it points at.
func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, 0o644)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

var fileMutexes sync.Map // path -> *sync.Mutex

func fileMutex(path string) *sync.Mutex {
	m, _ := fileMutexes.LoadOrStore(path, &sync.Mutex{})
	mu, ok := m.(*sync.Mutex)
	if !ok {
		mu = &sync.Mutex{}
	}
	return mu
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}
