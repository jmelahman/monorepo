package api

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLandedVersionControlTicketRequiresLandingInWindow(t *testing.T) {
	now := time.Unix(10_000, 0)
	since := now.Add(-24 * time.Hour)
	itemAt := func(at time.Time) harnessQualityTicket {
		item := harnessQualityTicket{}
		item.et.landedAt = at
		return item
	}
	if !landedVersionControlTicket(itemAt(now.Add(-time.Hour)), since, now) {
		t.Fatal("landed ticket inside the window was rejected")
	}
	for name, at := range map[string]time.Time{
		"zero":   {},
		"before": since.Add(-time.Second),
		"after":  now.Add(time.Second),
	} {
		if landedVersionControlTicket(itemAt(at), since, now) {
			t.Fatalf("%s landing was accepted", name)
		}
	}
}

func TestInsightsGitCacheDoesNotCacheRepoError(t *testing.T) {
	repo := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "test"}, {"config", "user.email", "test@example.com"}, {"commit", "--allow-empty", "-q", "-m", "init"}} {
		cmd := exec.Command(realGit, args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	binDir := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"log\" ]; then\n    echo 'simulated git log failure' >&2\n    exit 128\n  fi\ndone\nexec " + realGit + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cache := &insightsGitCache{}
	if _, err := cache.get(context.Background(), repo); err == nil {
		t.Fatal("cache.get treated failed git log as success")
	}
	if history := cache.repo(repo).history; history != nil {
		t.Fatalf("failed repository was cached: %+v", history)
	}
}
