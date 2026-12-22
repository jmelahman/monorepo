package api

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/attachstore"
)

func makeUnitPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((int(c.R) + x*3 + y*5) % 256),
				G: uint8((int(c.G) + x*7 + y*2) % 256),
				B: uint8((int(c.B) + x*2 + y*11) % 256),
				A: c.A,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseThumbWidth(t *testing.T) {
	cases := []struct {
		raw  string
		want int
		ok   bool
	}{
		{"", 0, true},
		{"  ", 0, true},
		{"1", 160, true},
		{"160", 160, true},
		{"161", 320, true},
		{"320", 320, true},
		{"500", 640, true},
		{"640", 640, true},
		{"800", 960, true},
		{"960", 960, true},
		{"1000", 1280, true},
		{"1280", 1280, true},
		{"1281", 0, true},
		{"4096", 0, true},
		{"0", 0, false},
		{"-10", 0, false},
		{"abc", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseThumbWidth(tc.raw)
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseThumbWidth(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestThumbCache_CapPixelLimitAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Add(-10 * time.Second)
	tc := newThumbCache(dir)
	tc.now = func() time.Time { return now }
	tc.maxDecodePixels = 1000

	bigPath := filepath.Join(dir, "big.png")
	if err := os.WriteFile(bigPath, makeUnitPNG(t, 100, 20, color.NRGBA{R: 10, G: 20, B: 30, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	// 100*20 = 2000 > maxDecodePixels (1000): must fall back without decoding.
	if _, _, ok := tc.generate(bigPath, 16, 0); ok {
		t.Fatal("expected oversized image to fall back")
	}

	tc.maxDecodePixels = maxThumbDecodePixels
	tc.maxBytes = 100 // keep at most the newest thumbnail
	srcA := filepath.Join(dir, "a.png")
	srcB := filepath.Join(dir, "b.png")
	srcC := filepath.Join(dir, "c.png")
	for i, p := range []string{srcA, srcB, srcC} {
		data := makeUnitPNG(t, 640, 360, color.NRGBA{R: uint8(i * 70), G: 100, B: 180, A: 255})
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, now, now)
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/thumb?w=160", nil)
		if !tc.serve(rec, req, p, fi, 160, fi.Size(), immutableCacheControl) {
			t.Fatalf("serve %s failed", p)
		}
	}

	entries, err := os.ReadDir(tc.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("cache entries after eviction = %d, want 1 (newest kept)", len(entries))
	}

	// Verify store.ContentHash matches attachstore filenames only inside the store.
	st := attachstore.New(t.TempDir())
	kept, err := st.Keep("1", "slug-a", srcA)
	if err != nil {
		t.Fatal(err)
	}
	if h := st.ContentHash(kept); len(h) != 12 {
		t.Errorf("ContentHash(%q) = %q, want 12-hex prefix", kept, h)
	}
	if h := st.ContentHash(srcA); h != "" {
		t.Errorf("ContentHash(outside) = %q, want empty", h)
	}

	// Verify concurrency semaphore never allows more than maxWorkers simultaneously.
	concCache := newThumbCache(t.TempDir())
	concCache.maxWorkers = 2
	sem := concCache.semaphore()
	if cap(sem) != 2 {
		t.Fatalf("semaphore cap = %d, want 2", cap(sem))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	cur, peak := 0, 0
	for range 8 {
		wg.Go(func() {
			sem <- struct{}{}
			mu.Lock()
			cur++
			if cur > peak {
				peak = cur
			}
			mu.Unlock()
			time.Sleep(15 * time.Millisecond)
			mu.Lock()
			cur--
			mu.Unlock()
			<-sem
		})
	}
	wg.Wait()
	if peak > 2 {
		t.Errorf("peak concurrent workers = %d, want <= 2", peak)
	}
}
