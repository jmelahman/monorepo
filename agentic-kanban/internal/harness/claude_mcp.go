package harness

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// maxMCPConfigBytes caps reads of .mcp.json and Claude settings files so a
// malformed or unexpectedly large file cannot stall worker startup.
const maxMCPConfigBytes = 1 << 20

// ClaudeMCPCommand returns cmd with a per-session --settings override that
// disables any .mcp.json servers not already approved for the project, matching
// "Continue without using this MCP server" without modifying ~/.claude.json,
// ~/.claude/settings.json, or .mcp.json, and without turning on
// enableAllProjectMcpServers.
//
// workDir is the worker's launch directory; projectRoot is the board's main
// git checkout (or "" for repo-less boards). In Claude Code 2.1.354:
//   - .mcp.json is discovered in workDir and every ancestor directory above it
//     (it does not stop at .git).
//   - For git worktrees, project approvals in .claude.json and
//     .claude/settings.local.json are keyed by the main checkout path, not the
//     worktree path.
//   - Multiple --settings flags are not merged (the last one wins), so an
//     existing inline JSON --settings object is merged in place.
func ClaudeMCPCommand(cmd []string, workDir, projectRoot, stateHome string, env map[string]string, direct bool) []string {
	if len(cmd) == 0 || workDir == "" || !filepath.IsAbs(workDir) {
		return cmd
	}
	userSettings, userConfig := claudeMCPPaths(stateHome, env, direct)
	disabled := claudeUnapprovedMCPServers(workDir, projectRoot, userSettings, userConfig)
	if len(disabled) == 0 {
		return cmd
	}
	return mergeClaudeDisabledMCPSettings(cmd, disabled)
}

// claudeMCPPaths resolves the host-side paths of Claude Code's user
// settings.json and .claude.json for a session without writing anything.
func claudeMCPPaths(stateHome string, env map[string]string, direct bool) (userSettings, userConfig string) {
	if stateHome != "" {
		configDir := ClaudeStateDir(stateHome, env)
		if configDir == "" {
			// Restricted sandbox pointed CLAUDE_CONFIG_DIR outside $HOME; never
			// fall back to host state.
			return "", ""
		}
		if env != nil && strings.TrimSpace(env["CLAUDE_CONFIG_DIR"]) != "" {
			return filepath.Join(configDir, "settings.json"), filepath.Join(configDir, ".claude.json")
		}
		return filepath.Join(configDir, "settings.json"), filepath.Join(stateHome, ".claude.json")
	}
	if env != nil {
		if v := strings.TrimSpace(env["CLAUDE_CONFIG_DIR"]); v != "" {
			dir := expandHomeDir(v)
			return filepath.Join(dir, "settings.json"), filepath.Join(dir, ".claude.json")
		}
	}
	if direct {
		if v := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); v != "" {
			dir := expandHomeDir(v)
			return filepath.Join(dir, "settings.json"), filepath.Join(dir, ".claude.json")
		}
	}
	home := ""
	if env != nil {
		home = strings.TrimSpace(env["HOME"])
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return "", ""
	}
	return filepath.Join(home, ".claude", "settings.json"), filepath.Join(home, ".claude.json")
}

// claudeMCPApproval mirrors the MCP project-approval keys in Claude Code's
// settings.json, settings.local.json, and .claude.json projects[path] entries.
type claudeMCPApproval struct {
	EnableAllProjectMcpServers *bool    `json:"enableAllProjectMcpServers"`
	EnabledMcpjsonServers      []string `json:"enabledMcpjsonServers"`
	DisabledMcpjsonServers     []string `json:"disabledMcpjsonServers"`
}

func claudeUnapprovedMCPServers(workDir, projectRoot, userSettings, userConfig string) []string {
	servers := discoverClaudeMCPJSONServers(workDir)
	if len(servers) == 0 {
		return nil
	}
	workDir = filepath.Clean(workDir)
	projectKey := workDir
	if projectRoot != "" && filepath.IsAbs(projectRoot) {
		projectKey = filepath.Clean(projectRoot)
	}

	var (
		enableAll bool
		enabled   = map[string]bool{}
		disabled  = map[string]bool{}
	)
	apply := func(a claudeMCPApproval) {
		if a.EnableAllProjectMcpServers != nil {
			enableAll = *a.EnableAllProjectMcpServers
		}
		for _, name := range a.EnabledMcpjsonServers {
			if name == "" {
				continue
			}
			enabled[name] = true
			delete(disabled, name)
		}
		for _, name := range a.DisabledMcpjsonServers {
			if name == "" {
				continue
			}
			disabled[name] = true
			delete(enabled, name)
		}
	}

	// Lowest to highest precedence matching Claude Code 2.1.354:
	// 1. User settings.json (may be a symlink into /nix/store on NixOS).
	if userSettings != "" {
		if a, ok := readClaudeMCPApproval(userSettings, false); ok {
			apply(a)
		}
	}
	// 2. Project .claude/settings.json at workDir (tracked; git worktree safe).
	if a, ok := readClaudeMCPApproval(filepath.Join(workDir, ".claude", "settings.json"), true); ok {
		apply(a)
	}
	// 3. Local .claude/settings.local.json at workDir.
	if a, ok := readClaudeMCPApproval(filepath.Join(workDir, ".claude", "settings.local.json"), true); ok {
		apply(a)
	}
	// 4. Main checkout .claude/settings.local.json when launching in a worktree
	//    or subproject (Claude Code honors this across worktrees and subdirs).
	if projectKey != workDir {
		if a, ok := readClaudeMCPApproval(filepath.Join(projectKey, ".claude", "settings.local.json"), true); ok {
			apply(a)
		}
	}
	// 5. .claude.json projects[projectKey] (overrides user settings.json).
	if userConfig != "" {
		if a, ok := readClaudeProjectMCPApproval(userConfig, projectKey); ok {
			apply(a)
		}
	}

	var out []string
	for _, name := range servers {
		if disabled[name] || (!enableAll && !enabled[name]) {
			out = append(out, name)
		}
	}
	return out
}

func discoverClaudeMCPJSONServers(workDir string) []string {
	names := map[string]bool{}
	for current := filepath.Clean(workDir); filepath.IsAbs(current); current = filepath.Dir(current) {
		data, ok := readRegularFile(filepath.Join(current, ".mcp.json"), true)
		if ok {
			var doc struct {
				MCPServers map[string]json.RawMessage `json:"mcpServers"`
			}
			if json.Unmarshal(data, &doc) == nil {
				for name := range doc.MCPServers {
					if name != "" {
						names[name] = true
					}
				}
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
	}
	if len(names) == 0 {
		return nil
	}
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func readClaudeMCPApproval(path string, noFollow bool) (claudeMCPApproval, bool) {
	data, ok := readRegularFile(path, noFollow)
	if !ok {
		return claudeMCPApproval{}, false
	}
	var a claudeMCPApproval
	if json.Unmarshal(data, &a) != nil {
		return claudeMCPApproval{}, false
	}
	return a, true
}

func readClaudeProjectMCPApproval(configPath, projectKey string) (claudeMCPApproval, bool) {
	data, ok := readRegularFile(configPath, false)
	if !ok {
		return claudeMCPApproval{}, false
	}
	var doc struct {
		Projects map[string]claudeMCPApproval `json:"projects"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return claudeMCPApproval{}, false
	}
	a, ok := doc.Projects[projectKey]
	return a, ok
}

// readRegularFile reads up to maxMCPConfigBytes from a regular file without
// blocking on FIFOs. When noFollow is true (for sandbox-writable worktree
// paths), symlinks are refused via O_NOFOLLOW.
func readRegularFile(path string, noFollow bool) ([]byte, bool) {
	flags := syscall.O_RDONLY | syscall.O_NONBLOCK
	if noFollow {
		flags |= syscall.O_NOFOLLOW
	}
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMCPConfigBytes))
	if err != nil {
		return nil, false
	}
	return data, true
}

// mergeClaudeDisabledMCPSettings adds disabled to disabledMcpjsonServers in
// cmd. If cmd already carries an inline JSON --settings flag, it merges into
// the last one (since Claude Code ignores earlier --settings flags). If the
// last --settings flag is not inline JSON (e.g. a file path), cmd is returned
// unchanged rather than overriding it.
func mergeClaudeDisabledMCPSettings(cmd, disabled []string) []string {
	idx, inlineVal, equalsForm := -1, "", false
	for i := 1; i < len(cmd); i++ {
		arg := cmd[i]
		if arg == "--" {
			break
		}
		if arg == "--settings" && i+1 < len(cmd) {
			idx, inlineVal, equalsForm = i, cmd[i+1], false
			i++
		} else if v, ok := strings.CutPrefix(arg, "--settings="); ok {
			idx, inlineVal, equalsForm = i, v, true
		}
	}
	if idx < 0 {
		raw, err := json.Marshal(struct {
			DisabledMcpjsonServers []string `json:"disabledMcpjsonServers"`
		}{DisabledMcpjsonServers: disabled})
		if err != nil {
			return cmd
		}
		out := make([]string, 0, len(cmd)+2)
		out = append(out, cmd[0], "--settings", string(raw))
		return append(out, cmd[1:]...)
	}
	obj := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(inlineVal), &obj); err != nil {
		return cmd
	}
	var existing []string
	if raw, ok := obj["disabledMcpjsonServers"]; ok {
		_ = json.Unmarshal(raw, &existing)
	}
	merged := map[string]bool{}
	for _, s := range existing {
		if s != "" {
			merged[s] = true
		}
	}
	for _, s := range disabled {
		if s != "" {
			merged[s] = true
		}
	}
	list := make([]string, 0, len(merged))
	for s := range merged {
		list = append(list, s)
	}
	slices.Sort(list)
	listRaw, err := json.Marshal(list)
	if err != nil {
		return cmd
	}
	obj["disabledMcpjsonServers"] = listRaw
	outRaw, err := json.Marshal(obj)
	if err != nil {
		return cmd
	}
	out := slices.Clone(cmd)
	if equalsForm {
		out[idx] = "--settings=" + string(outRaw)
	} else {
		out[idx+1] = string(outRaw)
	}
	return out
}
