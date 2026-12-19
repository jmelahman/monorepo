package kanbantoml

// WriteUserHarness sets (or clears, when id == "") the [harness].id key in
// the user config, preserving any other top-level keys already in the file.
// Creates the file (and parent directories) when needed; deletes the file
// when clearing leaves it empty. Thin wrapper over EditFile so it shares the
// per-file write lock and atomic write with the generic config API.
func WriteUserHarness(id string) error {
	path, err := UserPath()
	if err != nil {
		return err
	}
	if id == "" {
		return EditFile(path, nil, []string{"harness.id"})
	}
	return EditFile(path, map[string]any{"harness.id": id}, nil)
}

// WriteUserWorktreesRoot sets (or clears, when root == "") the
// [worktrees].root key in the user config.
func WriteUserWorktreesRoot(root string) error {
	path, err := UserPath()
	if err != nil {
		return err
	}
	if root == "" {
		return EditFile(path, nil, []string{"worktrees.root"})
	}
	return EditFile(path, map[string]any{"worktrees.root": root}, nil)
}

// WriteUserSignCommits sets the [git].sign_commits key in the user config when
// enabled, or clears the [git] section when disabled (the default), keeping the
// file minimal.
func WriteUserSignCommits(enabled bool) error {
	path, err := UserPath()
	if err != nil {
		return err
	}
	if !enabled {
		return EditFile(path, nil, []string{"git.sign_commits"})
	}
	return EditFile(path, map[string]any{"git.sign_commits": true}, nil)
}
