package attachstore

import (
	"bytes"
	"errors"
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

func TestKeepReader(t *testing.T) {
	s := New(t.TempDir())
	data := []byte("\x89PNG\r\n\x1a\npayload")

	kept, err := s.KeepReader("7", "coast", "Shot 1.PNG", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(kept) != filepath.Join(s.Dir, "7", "coast") || !strings.HasSuffix(kept, "-Shot-1.png") {
		t.Fatalf("kept = %q, want <store>/7/coast/<hash>-Shot-1.png", kept)
	}
	got, err := os.ReadFile(kept)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("stored bytes mismatch: err=%v len=%d", err, len(got))
	}

	if _, err := s.KeepReader("7", "coast", "empty.png", bytes.NewReader(nil)); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty err = %v, want ErrEmpty", err)
	}
	if _, err := s.KeepReader("7", "coast", "notes.txt", bytes.NewReader(data)); !errors.Is(err, ErrNotImage) {
		t.Fatalf("non-image err = %v, want ErrNotImage", err)
	}
	for _, bad := range []string{"", ".", "..", "../escape.png", "sub/shot.png", `sub\shot.png`} {
		if _, err := s.KeepReader("7", "coast", bad, bytes.NewReader(data)); !errors.Is(err, ErrInvalidName) {
			t.Errorf("name %q: err = %v, want ErrInvalidName", bad, err)
		}
	}
	if _, err := s.KeepReader("7", "coast", "huge.png", bytes.NewReader(make([]byte, MaxBytes+1))); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized err = %v, want ErrTooLarge", err)
	}
	if _, err := (Store{}).KeepReader("7", "coast", "shot.png", bytes.NewReader(data)); err == nil {
		t.Fatal("empty store should reject uploads")
	}
}

func TestVideoMediaHelpersAndKeep(t *testing.T) {
	for _, p := range []string{"clip.mp4", "CLIP.MP4", "demo.webm", "/tmp/a.WebM"} {
		if IsImage(p) {
			t.Errorf("IsImage(%q) = true, want false", p)
		}
		if !IsVideo(p) {
			t.Errorf("IsVideo(%q) = false, want true", p)
		}
		if !IsMedia(p) {
			t.Errorf("IsMedia(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"shot.png", "pic.JPG", "anim.gif", "still.webp"} {
		if !IsImage(p) || IsVideo(p) || !IsMedia(p) {
			t.Errorf("unexpected media flags for %q", p)
		}
	}
	for _, p := range []string{"notes.txt", "clip.mov", "clip.mkv"} {
		if IsImage(p) || IsVideo(p) || IsMedia(p) {
			t.Errorf("unexpected media flags for %q", p)
		}
	}

	s := New(t.TempDir())
	mp4Data := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	webmData := []byte("\x1a\x45\xdf\xa3webm-payload")

	src := filepath.Join(t.TempDir(), "Demo Clip.MP4")
	if err := os.WriteFile(src, mp4Data, 0o644); err != nil {
		t.Fatal(err)
	}
	kept, err := s.Keep("7", "coast", src)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(kept, "-Demo-Clip.mp4") {
		t.Fatalf("kept = %q, want -Demo-Clip.mp4 suffix", kept)
	}
	got, err := s.KeepReader("7", "coast", "clip.webm", bytes.NewReader(webmData))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "-clip.webm") {
		t.Fatalf("kept webm = %q, want -clip.webm suffix", got)
	}
	if _, err := s.KeepReader("7", "coast", "clip.mov", bytes.NewReader(mp4Data)); !errors.Is(err, ErrNotImage) {
		t.Fatalf("mov err = %v, want ErrNotImage", err)
	}
	if _, err := s.KeepReader("7", "coast", "huge.mp4", bytes.NewReader(make([]byte, MaxBytes+1))); !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "25 MiB") {
		t.Fatalf("oversized mp4 err = %v, want ErrTooLarge mentioning 25 MiB", err)
	}
}

func TestKeepFile(t *testing.T) {
	s := New(t.TempDir())
	src := filepath.Join(t.TempDir(), "still.png")
	data := []byte("\x89PNG\r\n\x1a\nfrom-fd")
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	kept, err := s.KeepFile("9", "coast", src, f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(kept)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("stored bytes mismatch: err=%v len=%d", err, len(got))
	}
}

func TestIsSecretPath(t *testing.T) {
	for _, secret := range []string{
		"/home/u/.ssh/id_rsa.png",
		"/home/u/.gnupg/key.png",
		"/home/u/.aws/creds.png",
		"/home/u/.kube/config.png",
		"/home/u/.netrc",
		"/data/secrets.key",
		"/work/.env",
	} {
		if !IsSecretPath(secret) {
			t.Errorf("IsSecretPath(%q) = false, want true", secret)
		}
	}
	for _, okPath := range []string{
		"/tmp/shot.png",
		"/work/aws-diagram.png",
		"/work/.env.example",
		"/work/ui.png",
	} {
		if IsSecretPath(okPath) {
			t.Errorf("IsSecretPath(%q) = true, want false", okPath)
		}
	}
}
