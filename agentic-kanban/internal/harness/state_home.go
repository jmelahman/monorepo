package harness

import (
	"os"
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
