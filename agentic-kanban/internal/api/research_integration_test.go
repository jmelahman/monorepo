package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

func TestResearchListAndFetch(t *testing.T) {
	type summary struct {
		Slug      string `json:"slug"`
		Title     string `json:"title"`
		UpdatedAt string `json:"updated_at"`
		Bytes     int64  `json:"bytes"`
	}
	type report struct {
		Slug      string `json:"slug"`
		Title     string `json:"title"`
		UpdatedAt string `json:"updated_at"`
		Markdown  string `json:"markdown"`
	}
	e := newEnv(t)
	b := e.seedBoard("Research")
	e.initBoardFiles("Research", nil)

	researchDir := filepath.Join(e.repoPath, board.Dir, "research")
	if err := os.MkdirAll(researchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	first := "# Rendering options\n\nCompare the renderers.\n\n## Recommendation\n\nUse X.\n"
	firstPath := filepath.Join(researchDir, "rendering-options.md")
	if err := os.WriteFile(firstPath, []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	if err := os.Chtimes(firstPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	second := "Audio backends\nSecond line\n"
	secondPath := filepath.Join(researchDir, "audio-backends.md")
	if err := os.WriteFile(secondPath, []byte(second), 0o644); err != nil {
		t.Fatal(err)
	}
	newTime := time.Date(2026, 12, 16, 12, 30, 0, 0, time.UTC)
	if err := os.Chtimes(secondPath, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	// Non-report files, directories and invalid slugs are ignored.
	for name, content := range map[string]string{
		"notes.txt":      "not a report",
		"Bad_Slug.md":    "invalid slug",
		".hidden.md":     "invalid slug",
		"empty-title.md": "\n\nNo heading title\n",
	} {
		if err := os.WriteFile(filepath.Join(researchDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	emptyTime := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(researchDir, "empty-title.md"), emptyTime, emptyTime); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(researchDir, "nested.md"), 0o755); err != nil {
		t.Fatal(err)
	}

	listResp := e.get(fmt.Sprintf("/api/boards/%d/research", b.ID))
	assertStatus(t, listResp, http.StatusOK)
	list := decodeJSON[[]summary](t, listResp)
	if len(list) != 3 {
		t.Fatalf("list = %v; want 3 reports", list)
	}
	if list[0].Slug != "audio-backends" {
		t.Errorf("list newest first: got first %q; want audio-backends", list[0].Slug)
	}
	bySlug := map[string]summary{}
	for _, item := range list {
		bySlug[item.Slug] = item
	}
	if _, ok := bySlug["empty-title"]; !ok {
		t.Fatalf("list slugs = %v; want empty-title included", bySlug)
	}
	if got := bySlug["rendering-options"].Title; got != "Rendering options" {
		t.Errorf("rendering-options title = %q; want Rendering options", got)
	}
	if got := bySlug["rendering-options"].Bytes; got != int64(len(first)) {
		t.Errorf("rendering-options bytes = %d; want %d", got, len(first))
	}
	if got := bySlug["rendering-options"].UpdatedAt; got != "2026-12-15T10:00:00Z" {
		t.Errorf("rendering-options updated_at = %q; want 2026-12-15T10:00:00Z", got)
	}
	if got := bySlug["audio-backends"].Title; got != "Audio backends" {
		t.Errorf("audio-backends title = %q; want Audio backends", got)
	}
	if got := bySlug["empty-title"].Title; got != "empty-title" {
		t.Errorf("empty-title title = %q; want empty-title", got)
	}

	fetchResp := e.get(fmt.Sprintf("/api/boards/%d/research/rendering-options", b.ID))
	assertStatus(t, fetchResp, http.StatusOK)
	got := decodeJSON[report](t, fetchResp)
	if got.Slug != "rendering-options" || got.Title != "Rendering options" {
		t.Errorf("fetch = %+v", got)
	}
	if got.Markdown != first {
		t.Errorf("markdown = %q; want %q", got.Markdown, first)
	}
	if got.UpdatedAt != "2026-12-15T10:00:00Z" {
		t.Errorf("fetch updated_at = %q", got.UpdatedAt)
	}

	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/research/missing", b.ID)), http.StatusNotFound)
}

func TestResearchListLargeReportUsesFileSize(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Research Large")
	e.initBoardFiles("Research Large", nil)
	researchDir := filepath.Join(e.repoPath, board.Dir, "research")
	if err := os.MkdirAll(researchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "# Large report\n" + strings.Repeat("body text\n", 4096)
	if err := os.WriteFile(filepath.Join(researchDir, "large-report.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	type summary struct {
		Slug  string `json:"slug"`
		Title string `json:"title"`
		Bytes int64  `json:"bytes"`
	}
	resp := e.get(fmt.Sprintf("/api/boards/%d/research", b.ID))
	assertStatus(t, resp, http.StatusOK)
	list := decodeJSON[[]summary](t, resp)
	if len(list) != 1 {
		t.Fatalf("list = %+v; want 1 report", list)
	}
	if list[0].Title != "Large report" {
		t.Errorf("title = %q; want Large report", list[0].Title)
	}
	if list[0].Bytes != int64(len(content)) {
		t.Errorf("bytes = %d; want %d", list[0].Bytes, len(content))
	}
}

func TestResearchEmptyAndNonFileBoard(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Research Empty")
	// No .board/ files at all: the server restores the mirror from the
	// database, so there is an empty set of reports.
	resp := e.get(fmt.Sprintf("/api/boards/%d/research", b.ID))
	assertStatus(t, resp, http.StatusOK)
	list := decodeJSON[[]map[string]any](t, resp)
	if len(list) != 0 {
		t.Fatalf("list = %v; want []", list)
	}
	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/research/any", b.ID)), http.StatusNotFound)
}

func TestResearchRejectsInvalidSlugs(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Research Slugs")
	e.initBoardFiles("Research Slugs", nil)

	secretPath := filepath.Join(e.repoPath, "secret.md")
	secret := []byte("# Secret\n\ndo not read\n")
	if err := os.WriteFile(secretPath, secret, 0o644); err != nil {
		t.Fatal(err)
	}

	bad := []string{
		"..%2F..%2Fsecret",
		"..%2Fx",
		"%2Fetc%2Fpasswd",
		"%2E%2E%2Fx",
		"Bad_Slug",
		".hidden",
	}
	for _, raw := range bad {
		t.Run(raw, func(t *testing.T) {
			path := fmt.Sprintf("/api/boards/%d/research/%s", b.ID, raw)
			resp := e.get(path)
			status := resp.StatusCode
			body := readBody(t, resp)
			if status != http.StatusBadRequest {
				t.Errorf("GET %s status = %d; want 400 (body %s)", path, status, body)
			}
		})
	}
	got, err := os.ReadFile(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(secret) {
		t.Fatalf("outside secret.md changed: got %q, want %q", got, secret)
	}
}
