package kanbantoml

import (
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// Load reads the user file and the project file (either may be missing or
// unparseable, in which case it is treated as empty) and returns a merged
// File where user values win.
func Load(repoPath string) File {
	return LoadFrom(repoPath, "")
}

// LoadFrom is Load with a monorepo subproject layered between the repo root
// and the user file, so precedence runs repo root < subproject < user.
//
// The subproject layer matters because a board scoped to a subdirectory runs
// its tasks from there: .vscode/tasks.json is discovered in the subproject,
// so the label -> port mapping that pairs with it has to come from the same
// place. Merging rather than replacing keeps repo-wide settings — a root
// [sandbox] section, say — applying to every subproject that doesn't
// override them. An empty or repo-root-equal projectPath is a no-op.
func LoadFrom(repoPath, projectPath string) File {
	out := readProjectAt(repoPath, repoPath)
	if projectPath != "" && projectPath != repoPath {
		out = merge(out, readProjectAt(repoPath, projectPath))
	}
	user := File{}
	if path, err := UserPath(); err == nil {
		user = readFileAt(path)
	}
	return merge(out, user)
}

// DefaultBoard returns the board.default that applies to a command run in dir,
// or "" when none does. The user file wins, then the project file nearest dir,
// walking up to the repo at root. An empty value in any of them means "no
// default" and stops the lookup, so a subproject can opt out of its repo root's
// default and a user can opt out of a checked-in one. The board isn't known yet
// here, so unlike LoadFrom there's no project_dir to name the subproject layer.
// An empty root means dir is outside any repo: only the user file applies.
func DefaultBoard(root, dir string) string {
	if path, err := UserPath(); err == nil {
		if b := readFileAt(path).Board; b != nil && b.Default != nil {
			return *b.Default
		}
	}
	if root == "" {
		return ""
	}
	for {
		if b := readProjectAt(root, dir).Board; b != nil && b.Default != nil {
			return *b.Default
		}
		parent := filepath.Dir(dir)
		if dir == root || parent == dir {
			return ""
		}
		dir = parent
	}
}

func readFileAt(path string) File {
	if path == "" {
		return File{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}
	}
	var f File
	if err := toml.Unmarshal(data, &f); err != nil {
		return File{}
	}
	return f
}
