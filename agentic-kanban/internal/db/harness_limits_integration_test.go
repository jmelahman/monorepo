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
