package gittest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type packageGitUsage struct {
	dir      string
	usesGit  bool
	isolates bool
}

// scanTestPackages parses every Go package under cmd, internal and evals and
// reports the ones whose code or tests run git, plus whether their TestMain
// calls IsolateEnv.
func scanTestPackages(t *testing.T, root string) []packageGitUsage {
	t.Helper()
	var pkgs []packageGitUsage
	for _, tree := range []string{"cmd", "internal", "evals"} {
		base := filepath.Join(root, tree)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		err := filepath.WalkDir(base, func(dir string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if dir != base && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "node_modules" || d.Name() == "target") {
				return filepath.SkipDir
			}
			usesGit, isolates, hasTests, err := scanPackageDir(dir)
			if err != nil {
				return err
			}
			if hasTests {
				rel, err := filepath.Rel(root, dir)
				if err != nil {
					return err
				}
				pkgs = append(pkgs, packageGitUsage{dir: filepath.ToSlash(rel), usesGit: usesGit, isolates: isolates})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].dir < pkgs[j].dir })
	return pkgs
}

func scanPackageDir(dir string) (usesGit, isolates, hasTests bool, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, false, false, err
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		isTest := strings.HasSuffix(name, "_test.go")
		if isTest {
			hasTests = true
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			return false, false, false, err
		}
		for _, imp := range file.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			switch p {
			case "github.com/jmelahman/kanban/internal/git",
				"github.com/jmelahman/kanban/internal/gittest",
				"github.com/jmelahman/kanban/internal/kanbantest":
				usesGit = true
			}
		}
		var stack []ast.Node
		ast.Inspect(file, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return false
			}
			var parent ast.Node
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			stack = append(stack, n)
			switch x := n.(type) {
			case *ast.FuncDecl:
				if isTest && x.Name.Name == "TestMain" && x.Body != nil && callsIsolateEnv(x.Body) {
					isolates = true
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING || x.Value != `"git"` {
					break
				}
				// Skip struct tags such as `toml:"git"`.
				if field, ok := parent.(*ast.Field); ok && field.Tag == x {
					break
				}
				usesGit = true
			}
			return true
		})
	}
	return usesGit, isolates, hasTests, nil
}

func callsIsolateEnv(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name == "IsolateEnv" {
				found = true
			}
		case *ast.SelectorExpr:
			if fn.Sel.Name == "IsolateEnv" {
				found = true
			}
		}
		return true
	})
	return found
}

// TestEveryTestPackageThatRunsGitIsolatesEnv enforces the rule in
// REGRESSIONS.md: a package whose tests touch git must call IsolateEnv in
// TestMain, or a pre-commit hook's GIT_DIR/GIT_INDEX_FILE can make its git
// commands write into the checkout being committed to.
func TestEveryTestPackageThatRunsGitIsolatesEnv(t *testing.T) {
	root := filepath.Join("..", "..")
	pkgs := scanTestPackages(t, root)
	var runGit, missing []string
	for _, p := range pkgs {
		if !p.usesGit {
			continue
		}
		runGit = append(runGit, p.dir)
		if !p.isolates {
			missing = append(missing, p.dir)
		}
	}
	if len(runGit) == 0 {
		t.Fatal("scanner found no git-using test packages; repository scan is broken")
	}
	if len(missing) > 0 {
		t.Fatalf("test packages run git without TestMain calling gittest.IsolateEnv (or kanbantest.IsolateEnv): %s; see REGRESSIONS.md \"Tests inherit the caller's git environment and gitconfig\"", strings.Join(missing, ", "))
	}
}

func TestScanPackageDirDetectsGitUseAndIsolation(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("x_test.go", `package x

import (
	"os/exec"
	"testing"
)

func TestGit(t *testing.T) {
	_ = exec.Command("git", "init").Run()
}
`)
	usesGit, isolates, hasTests, err := scanPackageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !hasTests || !usesGit || isolates {
		t.Fatalf("un-isolated git test: got hasTests=%v usesGit=%v isolates=%v; want hasTests=true, usesGit=true, isolates=false", hasTests, usesGit, isolates)
	}

	write("main_test.go", `package x

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
`)
	usesGit, isolates, _, err = scanPackageDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !usesGit || !isolates {
		t.Fatalf("isolated git test: usesGit=%v isolates=%v; want true, true", usesGit, isolates)
	}

	tagDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tagDir, "x_test.go"), []byte("package x\n\ntype C struct {\n\tGit string `toml:\"git\"`\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	usesGit, _, _, err = scanPackageDir(tagDir)
	if err != nil {
		t.Fatal(err)
	}
	if usesGit {
		t.Fatal("struct tag `toml:\"git\"` counted as running git")
	}
}
