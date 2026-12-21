package db

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHarnessLimitsSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	now := time.Now().UTC().Truncate(time.Second)
	until := now.Add(time.Hour)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessLimit(t.Context(), "agy", until); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.HarnessLimits(t.Context(), now); err != nil || !got["agy"].Equal(until) {
		t.Fatal(got, err)
	}
	if got, err := s.HarnessLimits(t.Context(), until); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

func TestHarnessLimitNoticesSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	until := time.Date(2026, 12, 21, 0, 0, 0, 123456789, time.UTC)
	notices := map[string]HarnessLimitNotice{
		"codex":  {Until: until, Source: "weekly"},
		"claude": {Until: until.Add(time.Hour), Source: "manual"},
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessLimitNotices(t.Context(), notices); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.HarnessLimitNotices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range notices {
		if g := got[id]; !g.Until.Equal(want.Until) || g.Source != want.Source {
			t.Fatalf("notice[%q] = %+v, want %+v", id, g, want)
		}
	}
	if len(got) != len(notices) {
		t.Fatalf("notices = %+v", got)
	}
	if err := s.SetHarnessLimitNotices(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got, err := s.HarnessLimitNotices(t.Context()); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
