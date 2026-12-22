package check

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildScriptRunsAllCommandsAndPreservesFailure(t *testing.T) {
	dir := t.TempDir()
	cmds := []string{
		"echo first-ok",
		"cd " + shQuote(dir) + " && echo in-sub && exit 7",
		"pwd && echo third-ok",
	}
	script := BuildScript(cmds)
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = t.TempDir()
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit, output:\n%s", out)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 7 {
		t.Fatalf("exit = %v, want 7\noutput:\n%s", err, out)
	}
	results := ParseLog(cmds, bytes.NewReader(out), "failed")
	if len(results) != 3 {
		t.Fatalf("len(results) = %d, want 3", len(results))
	}
	if results[0].Status != CmdPass || results[1].Status != CmdFail || results[2].Status != CmdPass {
		t.Fatalf("statuses = %+v", results)
	}
	if results[1].ExitCode == nil || *results[1].ExitCode != 7 {
		t.Fatalf("cmd 2 exit code = %v, want 7", results[1].ExitCode)
	}
}

func TestBuildScriptRerunsFailedGoTestsOnce(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not installed")
	}
	modDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/checkrerun\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(modDir, "flaky.seen")
	testSrc := `package checkrerun

import (
	"os"
	"testing"
)

func TestFlaky(t *testing.T) {
	const p = ` + "`" + sentinel + "`" + `
	if _, err := os.Stat(p); os.IsNotExist(err) {
		if err := os.WriteFile(p, []byte("1"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Fatal("failed on first run")
	}
}

func TestAlwaysFails(t *testing.T) {
	t.Fatal("still failing alone")
}

func TestAlwaysPasses(t *testing.T) {}
`
	if err := os.WriteFile(filepath.Join(modDir, "sample_test.go"), []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	cmds := []string{"TMPDIR=/tmp go test -p 4 ./..."}
	cmd := exec.Command("sh", "-c", BuildScript(cmds))
	cmd.Dir = modDir
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when Go tests failed, output:\n%s", out)
	}

	results := ParseLog(cmds, bytes.NewReader(out), "failed")
	if len(results) != 1 || results[0].Status != CmdFail {
		t.Fatalf("results = %+v, want single failed command", results)
	}
	got := map[string]string{}
	for _, tr := range results[0].Tests {
		got[tr.Name] = tr.Status
	}
	if got["TestFlaky"] != TestFailedThenPassedAlone {
		t.Fatalf("TestFlaky status = %q, want %q\nfull output:\n%s", got["TestFlaky"], TestFailedThenPassedAlone, out)
	}
	if got["TestAlwaysFails"] != TestFailed {
		t.Fatalf("TestAlwaysFails status = %q, want %q\nfull output:\n%s", got["TestAlwaysFails"], TestFailed, out)
	}
	if _, ok := got["TestAlwaysPasses"]; ok {
		t.Fatalf("passing test appeared in failures: %+v", got)
	}

	summary := FormatSummary(Summary{
		Status:     "fail",
		ExitCode:   1,
		Branch:     "kanban/demo/flaky",
		BaseBranch: "master",
		BaseSHA:    "1111111122222222",
		CommitSHA:  "aaaaaaaabbbbbbbb",
		LogPath:    "/tmp/job.log",
		Commands:   results,
	})
	for _, want := range []string{
		"TestFlaky: failed, then passed alone",
		"TestAlwaysFails: failed",
		"log: /tmp/job.log",
		"base: master (11111111)",
		"commit: aaaaaaaa (rebased)",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary missing %q:\n%s", want, summary)
		}
	}
}

func TestParsePytestAndLongLines(t *testing.T) {
	longLine := strings.Repeat("x", 128*1024)
	logText := strings.Join([]string{
		"=== KANBAN_CHECK_CMD_START 1 ===",
		longLine,
		"tests/test_alpha.py::test_one FAILED [ 50%]",
		"=== short test summary info ===",
		"FAILED tests/test_alpha.py::test_one - AssertionError: boom",
		"FAILED tests/test_beta.py::TestSuite::test_two",
		"ERROR tests/test_broken.py - ImportError: missing",
		"=== KANBAN_CHECK_CMD_END 1 1 ===",
		"",
	}, "\n")
	results := ParseLog([]string{"pytest -q"}, strings.NewReader(logText), "failed")
	if len(results) != 1 || results[0].Status != CmdFail {
		t.Fatalf("results = %+v", results)
	}
	names := make([]string, 0, len(results[0].Tests))
	for _, tr := range results[0].Tests {
		names = append(names, tr.Name)
	}
	want := []string{
		"tests/test_alpha.py::test_one",
		"tests/test_beta.py::TestSuite::test_two",
		"tests/test_broken.py",
	}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("pytest names = %v, want %v", names, want)
	}
}

func TestParseGoBuildFailureHasNoFakeTestNames(t *testing.T) {
	logText := strings.Join([]string{
		"=== KANBAN_CHECK_CMD_START 1 ===",
		"# example.com/broken",
		"./main.go:5:2: undefined: missing",
		"FAIL\texample.com/broken [build failed]",
		"=== KANBAN_CHECK_CMD_END 1 1 ===",
		"",
	}, "\n")
	results := ParseLog([]string{"go test ./..."}, strings.NewReader(logText), "failed")
	if len(results[0].Tests) != 0 {
		t.Fatalf("unexpected tests: %+v", results[0].Tests)
	}
	if len(results[0].FailedPackages) != 1 || results[0].FailedPackages[0] != "example.com/broken" {
		t.Fatalf("failed packages = %v", results[0].FailedPackages)
	}
}

func TestFormatSummaryLabelsTruncatedOutput(t *testing.T) {
	lines := make([]string, 0, 43)
	lines = append(lines, "=== KANBAN_CHECK_CMD_START 1 ===")
	for range 40 {
		lines = append(lines, "lint error line")
	}
	lines = append(lines, "=== KANBAN_CHECK_CMD_END 1 1 ===", "")
	results := ParseLog([]string{"ruff check ."}, strings.NewReader(strings.Join(lines, "\n")), "failed")
	if results[0].TruncatedLines != 10 {
		t.Fatalf("TruncatedLines = %d, want 10", results[0].TruncatedLines)
	}
	summary := FormatSummary(Summary{
		Status:   "fail",
		ExitCode: 1,
		Branch:   "b",
		LogPath:  "/tmp/full.log",
		Commands: results,
	})
	if !strings.Contains(summary, "10 more line(s) in full log") {
		t.Fatalf("summary did not label truncation:\n%s", summary)
	}
}
