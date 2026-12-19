package harness

import (
	"os"
	"path/filepath"
	"strings"
)

// stateHomeDir returns the home directory whose agent state should be read:
// the restricted sandbox's dedicated state home when set, else the host's.
func stateHomeDir(stateHome string) string {
	if stateHome != "" {
		return stateHome
	}
	home, _ := os.UserHomeDir()
	return home
}

// effectiveEnvValue resolves a sandbox environment key: explicit sandbox env
// overrides (config/board/protect) win over the base environment inherited
// from the host.
func effectiveEnvValue(env map[string]string, key string) string {
	if env != nil {
		if v, ok := env[key]; ok {
			return v
		}
	}
	return os.Getenv(key)
}

// restrictedStatePath maps an absolute path as seen inside a restricted
// sandbox (whose $HOME is the host's home path) into the dedicated state home
// that backs it. Paths outside $HOME, relative paths and an unset state home
// map to "" so host-side helpers treat them as unavailable.
func restrictedStatePath(stateHome, insidePath string) string {
	if stateHome == "" || insidePath == "" || !filepath.IsAbs(insidePath) {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	home = filepath.Clean(home)
	clean := filepath.Clean(insidePath)
	if clean == home {
		return stateHome
	}
	rel, ok := strings.CutPrefix(clean, home+string(filepath.Separator))
	if !ok {
		return ""
	}
	return filepath.Join(stateHome, rel)
}
