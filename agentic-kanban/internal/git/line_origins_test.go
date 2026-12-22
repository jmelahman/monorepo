package git

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type originRepo struct {
	t   *testing.T
	dir string
}

func newOriginRepo(t *testing.T) originRepo {
	t.Helper()
	r := originRepo{t: t, dir: t.TempDir()}
	runGitTest(t, r.dir, "init", "-q")
	runGitTest(t, r.dir, "config", "user.name", "test")
	runGitTest(t, r.dir, "config", "user.email", "test@example.com")
	return r
}

// commit writes files (nil content removes one) and returns the commit's SHA.
func (r originRepo) commit(files map[string][]string) string {
	r.t.Helper()
	for name, lines := range files {
		p := filepath.Join(r.dir, name)
		if lines == nil {
			if err := os.Remove(p); err != nil {
				r.t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	runGitTest(r.t, r.dir, "add", "-A")
	runGitTest(r.t, r.dir, "commit", "-q", "-m", "change")
	sha, err := HeadSHA(r.t.Context(), r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return sha
}

func (r originRepo) want(sha string, want map[string]int) {
	r.t.Helper()
	got, err := ChangedLineOrigins(r.t.Context(), r.dir, sha)
	if err != nil {
		r.t.Fatal(err)
	}
	if !maps.Equal(got, want) {
		r.t.Fatalf("origins = %v, want %v", got, want)
	}
}

func numbered(word string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("func %s%d() { return compute(%q, %d) }", word, i, word, i)
	}
	return out
}

func TestChangedLineOriginsCountsLinesByTheCommitThatAddedThem(t *testing.T) {
	r := newOriginRepo(t)
	a, b := numbered("alpha", 10), numbered("beta", 10)
	first := r.commit(map[string][]string{"my file.go": a})
	second := r.commit(map[string][]string{"my file.go": append(append([]string{}, a...), b...)})
	// Lines that look like patch headers must not be read as one.
	fixed := append([]string{"-- a/other.go", "++ b/other.go"}, a[3:]...)
	fixed = append(fixed, b[:5]...)
	fix := r.commit(map[string][]string{"my file.go": fixed})
	r.want(fix, map[string]int{first: 3, second: 5})
	again := r.commit(map[string][]string{"my file.go": fixed[2:]})
	r.want(again, map[string]int{fix: 2})
}

func TestChangedLineOriginsIgnoresMovedAndIndentedLines(t *testing.T) {
	r := newOriginRepo(t)
	a, b := numbered("alpha", 20), numbered("beta", 20)
	wrote := r.commit(map[string][]string{"all.go": append(append([]string{}, a...), b...)})
	split := r.commit(map[string][]string{"all.go": a, "beta.go": b})
	r.want(split, map[string]int{})

	indented := make([]string, len(b))
	for i, l := range b {
		indented[i] = "\t" + l
	}
	r.want(r.commit(map[string][]string{"beta.go": indented}), map[string]int{})

	// A later fix of the moved lines is charged to who wrote them, not to the
	// commit that split the file or indented it.
	fix := r.commit(map[string][]string{"beta.go": indented[6:]})
	r.want(fix, map[string]int{wrote: 6})

	r.commit(map[string][]string{"beta.go": nil, "gamma.go": indented[6:]})
	r.want(r.commit(map[string][]string{"gamma.go": indented[8:]}), map[string]int{wrote: 2})
}

func TestChangedLineOriginsSkipsDerivedFilesAndReportsFailure(t *testing.T) {
	r := newOriginRepo(t)
	root := r.commit(map[string][]string{"bun.lock": numbered("a", 9), "docs/x.ts": numbered("b", 9), "README.md": numbered("c", 9)})
	r.want(root, map[string]int{})
	r.want(r.commit(map[string][]string{"bun.lock": numbered("d", 9), "docs/x.ts": numbered("e", 9), "README.md": numbered("f", 9)}), map[string]int{})
	if _, err := ChangedLineOrigins(t.Context(), r.dir, strings.Repeat("0", 40)); err == nil {
		t.Fatal("a missing commit gave no error")
	}
}

func TestIsDerivedPath(t *testing.T) {
	for p, want := range map[string]bool{
		"go.sum": true, "native/linux/Cargo.lock": true, "web/src/api.gen.ts": true, "a/zz_generated.go": true,
		"docs/guide/a.html": true, "README.md": true, "x.pb.go": true, "web/dist/index.js": true,
		"internal/gen/a.go": false, "cmd/docsify/main.go": false, "web/src/lock.ts": false, "generator.go": false,
	} {
		if got := IsDerivedPath(p); got != want {
			t.Errorf("IsDerivedPath(%q) = %v, want %v", p, got, want)
		}
	}
}
