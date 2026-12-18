package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

// ResearchReportSummary is one report in GET /api/boards/{id}/research.
type ResearchReportSummary struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
	Bytes     int64     `json:"bytes"`
}

// ResearchReport is GET /api/boards/{id}/research/{slug}.
type ResearchReport struct {
	Slug      string    `json:"slug"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
	Markdown  string    `json:"markdown"`
}

// researchDir returns the board's .board/research/ directory.
func (h *handlers) researchDir(r *http.Request) (string, int, error) {
	fs, code, err := h.boardFiles(r)
	if err != nil {
		return "", code, err
	}
	return filepath.Join(fs.Root(), board.Dir, "research"), 0, nil
}

// researchTitleHeadLimit bounds how much of a report the listing reads to
// extract its first-line title. The summary's byte size comes from FileInfo.
const researchTitleHeadLimit = 8 << 10

// researchTitle reads the title from a report's first line, which is either
// plain text or a markdown heading. An empty first line falls back to slug.
func researchTitle(markdown []byte, slug string) string {
	text := strings.TrimPrefix(string(markdown), "\ufeff")
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	line = strings.TrimSpace(strings.TrimLeft(line, "#"))
	if line == "" {
		return slug
	}
	return line
}

// listResearch lists the board's research reports, newest first:
// GET /api/boards/{id}/research.
func (h *handlers) listResearch(w http.ResponseWriter, r *http.Request) {
	dir, code, err := h.researchDir(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		writeJSON(w, http.StatusOK, []ResearchReportSummary{})
		return
	}
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	out := []ResearchReportSummary{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		slug := strings.TrimSuffix(name, ".md")
		if !board.ValidSlug(slug) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		head, err := io.ReadAll(io.LimitReader(f, researchTitleHeadLimit))
		f.Close()
		if err != nil {
			continue
		}
		out = append(out, ResearchReportSummary{
			Slug:      slug,
			Title:     researchTitle(head, slug),
			UpdatedAt: info.ModTime().UTC(),
			Bytes:     info.Size(),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].Slug < out[j].Slug
	})
	writeJSON(w, http.StatusOK, out)
}

// getResearch returns one research report:
// GET /api/boards/{id}/research/{slug}.
func (h *handlers) getResearch(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if !board.ValidSlug(slug) {
		h.httpError(w, fmt.Errorf("%w: %q", board.ErrInvalidSlug, slug), http.StatusBadRequest)
		return
	}
	dir, code, err := h.researchDir(r)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	path := filepath.Join(dir, slug+".md")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		h.httpError(w, errors.New("research report not found"), http.StatusNotFound)
		return
	}
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if !info.Mode().IsRegular() {
		h.httpError(w, errors.New("research report not found"), http.StatusNotFound)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, ResearchReport{
		Slug:      slug,
		Title:     researchTitle(data, slug),
		UpdatedAt: info.ModTime().UTC(),
		Markdown:  string(data),
	})
}
