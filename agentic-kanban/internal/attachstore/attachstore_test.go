package attachstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestKeep(t *testing.T) {
	s := New(t.TempDir())
	src := t.TempDir()
	png := filepath.Join(src, "Coast Shot.PNG")
	write(t, png, 10)

	kept, err := s.Keep("7", "coast", png)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(kept) != filepath.Join(s.Dir, "7", "coast") || !strings.HasSuffix(kept, "-Coast-Shot.png") {
		t.Fatalf("kept = %q, want <store>/7/coast/<hash>-Coast-Shot.png", kept)
	}
	if again, err := s.Keep("7", "coast", png); err != nil || again != kept {
		t.Fatalf("second keep = %q, %v; want the same copy %q", again, err, kept)
	}
	if same, err := s.Keep("7", "coast", kept); err != nil || same != kept {
		t.Fatalf("keeping a stored file = %q, %v; want it unchanged", same, err)
	}

	log := filepath.Join(src, "run.log")
	write(t, log, 10)
	if got, err := s.Keep("7", "coast", log); err != nil || got != log {
		t.Fatalf("non-image keep = %q, %v; want the original", got, err)
	}
	if got, err := (Store{}).Keep("7", "coast", png); err != nil || got != png {
		t.Fatalf("empty store keep = %q, %v; want the original", got, err)
	}
	if _, err := s.Keep("7", "../escape", png); err == nil {
		t.Fatal("a bad slug should be refused")
	}
	if _, err := s.Keep("7", "coast", filepath.Join(src, "gone.png")); err == nil {
		t.Fatal("a missing file should be an error")
	}
}

func TestKeepLeavesOversizedFilesInPlace(t *testing.T) {
	s := New(t.TempDir())
	big := filepath.Join(t.TempDir(), "big.png")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got, err := s.Keep("7", "coast", big); err != nil || got != big {
		t.Fatalf("oversized keep = %q, %v; want the original", got, err)
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("store should be untouched, stat err = %v", err)
	}
}

func TestKey(t *testing.T) {
	for in, want := range map[string]string{"12": "12", "files-My Board": "files-My-Board", "../..": "board", "": "board"} {
		if got := Key(in); got != want {
			t.Errorf("Key(%q) = %q, want %q", in, got, want)
		}
	}
}
