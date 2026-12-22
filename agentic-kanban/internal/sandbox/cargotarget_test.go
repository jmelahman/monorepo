package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrepareCargoTargetsSeedsDependenciesOnly(t *testing.T) {
	const lock = `[[package]]
name = "my-app"
version = "0.1.0"

[[package]]
name = "dep"
version = "1.0.0"
source = "registry+https://github.com/rust-lang/crates.io-index"
`
	files := map[string]string{".gitignore": "target/\n", "native/Cargo.lock": lock}
	repo := newBunCacheRepo(t, files)
	parent := t.TempDir()
	sibling := filepath.Join(parent, "sibling")
	wt := newBunCacheRepo(t, files)
	if err := os.Rename(wt, filepath.Join(parent, "wt")); err != nil {
		t.Fatal(err)
	}
	wt = filepath.Join(parent, "wt")

	// The checkout is the fallback; the sibling is preferred over it.
	writeTestFile(t, filepath.Join(repo, "native/target/debug/.fingerprint/dep-00aa/lib"), "checkout")
	writeTestFile(t, filepath.Join(sibling, "native/Cargo.lock"), lock)
	debug := filepath.Join(sibling, "native/target/debug")
	for _, rel := range []string{
		".fingerprint/dep-00aa/lib",
		".fingerprint/my-app-11bb/bin",
		"deps/libdep-00aa.rlib",
		"deps/my_app-11bb",
		"build/dep-22cc/output",
		"incremental/my_app-33dd/x",
		"my-app",
	} {
		writeTestFile(t, filepath.Join(debug, rel), "sibling")
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(debug, "deps/libdep-00aa.rlib"), old, old); err != nil {
		t.Fatal(err)
	}

	if err := PrepareCargoTargets(context.Background(), repo, wt); err != nil {
		t.Fatal(err)
	}
	got := filepath.Join(wt, "native/target/debug")
	for _, rel := range []string{".fingerprint/dep-00aa/lib", "deps/libdep-00aa.rlib", "build/dep-22cc/output"} {
		data, err := os.ReadFile(filepath.Join(got, rel))
		if err != nil || string(data) != "sibling" {
			t.Errorf("%s = %q, %v; want the sibling's copy", rel, data, err)
		}
	}
	for _, rel := range []string{".fingerprint/my-app-11bb", "deps/my_app-11bb", "incremental", "my-app"} {
		if _, err := os.Lstat(filepath.Join(got, rel)); !os.IsNotExist(err) {
			t.Errorf("%s was seeded (err = %v); the worktree must build its own crates", rel, err)
		}
	}
	info, err := os.Stat(filepath.Join(got, "deps/libdep-00aa.rlib"))
	if err != nil || !info.ModTime().Equal(old) {
		t.Errorf("seeded mtime = %v, %v; want %v", info.ModTime(), err, old)
	}
}

func TestPrepareCargoTargetsSkipsChangedLockfile(t *testing.T) {
	repo := newBunCacheRepo(t, map[string]string{".gitignore": "target/\n", "Cargo.lock": "# old\n"})
	wt := newBunCacheRepo(t, map[string]string{".gitignore": "target/\n", "Cargo.lock": "# new\n"})
	writeTestFile(t, filepath.Join(repo, "target/debug/deps/libdep-00aa.rlib"), "x")

	if err := PrepareCargoTargets(context.Background(), repo, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(wt, "target")); !os.IsNotExist(err) {
		t.Fatalf("target exists for a different lockfile (err = %v)", err)
	}
}
