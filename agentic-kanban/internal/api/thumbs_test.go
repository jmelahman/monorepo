package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		if tc.serve(rec, req, p, fi, 160, fi.Size(), immutableCacheControl) != thumbServed {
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

func TestThumbCache_CancelledLeaderWaiterTakesOver(t *testing.T) {
	dir := t.TempDir()
	past := time.Now().Add(-10 * time.Second)
	tc := newThumbCache(dir)
	tc.maxWorkers = 1

	src := filepath.Join(dir, "hero.png")
	if err := os.WriteFile(src, makeUnitPNG(t, 640, 360, color.NRGBA{R: 30, G: 120, B: 200, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(src, past, past)
	fi, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := tc.contentHashFor(src, fi)
	if err != nil {
		t.Fatal(err)
	}
	key := ch + "-w160"

	// Hold the only semaphore slot so the leader waits before resizing.
	sem := tc.semaphore()
	sem <- struct{}{}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderRec := httptest.NewRecorder()
	leaderReq := httptest.NewRequest(http.MethodGet, "/thumb?w=160", nil).WithContext(leaderCtx)
	waiterRec := httptest.NewRecorder()
	waiterReq := httptest.NewRequest(http.MethodGet, "/thumb?w=160", nil)

	leaderDone := make(chan thumbServeStatus, 1)
	go func() {
		leaderDone <- tc.serve(leaderRec, leaderReq, src, fi, 160, fi.Size(), immutableCacheControl)
	}()

	// Wait until the leader has registered its inflight entry.
	var fl *thumbFlight
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tc.inflightMu.Lock()
		fl = tc.inflight[key]
		tc.inflightMu.Unlock()
		if fl != nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if fl == nil {
		t.Fatal("leader never registered inflight flight")
	}

	waiterDone := make(chan thumbServeStatus, 1)
	go func() {
		waiterDone <- tc.serve(waiterRec, waiterReq, src, fi, 160, fi.Size(), immutableCacheControl)
	}()

	// Wait until the waiter has joined the leader's flight.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && fl.waiters.Load() < 1 {
		time.Sleep(time.Millisecond)
	}
	if fl.waiters.Load() < 1 {
		t.Fatal("waiter never joined leader flight")
	}

	// Cancel the leader and free the semaphore slot. The waiter must take over
	// and serve a resized thumbnail instead of falling back to the original.
	cancelLeader()
	<-sem

	if got := <-leaderDone; got != thumbServed {
		t.Errorf("cancelled leader status = %v, want thumbServed", got)
	}
	if got := <-waiterDone; got != thumbServed {
		t.Fatalf("waiter status = %v after leader cancel, want thumbServed", got)
	}
	if ct := waiterRec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/jpeg") {
		t.Errorf("waiter Content-Type = %q, want image/jpeg", ct)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(waiterRec.Body.Bytes()))
	if err != nil {
		t.Fatalf("decode waiter thumb: %v", err)
	}
	if cfg.Width != 160 {
		t.Errorf("waiter thumb width = %d, want 160", cfg.Width)
	}
}

func TestThumbCache_SkipsVideoFiles(t *testing.T) {
	dir := t.TempDir()
	past := time.Now().Add(-10 * time.Second)
	tc := newThumbCache(dir)

	clip := filepath.Join(dir, "demo.mp4")
	if err := os.WriteFile(clip, []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(clip, past, past)
	fi, err := os.Stat(clip)
	if err != nil {
		t.Fatal(err)
	}
	w, h, token := tc.inspect(clip, fi, attachstore.Store{})
	if w != 0 || h != 0 || len(token) != 12 {
		t.Fatalf("inspect(mp4) = (%d, %d, %q), want (0, 0, 12-hex)", w, h, token)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/clip.mp4?w=320", nil)
	if got := tc.serve(rec, req, clip, fi, 320, fi.Size(), shortCacheControl); got == thumbServed {
		t.Fatalf("serve(mp4) = %v, want non-served fallback", got)
	}
}

func makeRIFFWebP(chunks ...struct {
	tag  string
	data []byte
}) []byte {
	var body bytes.Buffer
	body.WriteString("WEBP")
	for _, c := range chunks {
		body.WriteString(c.tag)
		var sz [4]byte
		binary.LittleEndian.PutUint32(sz[:], uint32(len(c.data)))
		body.Write(sz[:])
		body.Write(c.data)
		if len(c.data)&1 == 1 {
			body.WriteByte(0)
		}
	}
	out := make([]byte, 8+body.Len())
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(body.Len()))
	copy(out[8:], body.Bytes())
	return out
}

func makeVP8LHeaderChunk(w, h int) []byte {
	// Signature 0x2f, followed by 14-bit (w-1), 14-bit (h-1), alpha bit, version.
	bits := uint32(w-1)&0x3fff | (uint32(h-1)&0x3fff)<<14
	buf := make([]byte, 5)
	buf[0] = 0x2f
	binary.LittleEndian.PutUint32(buf[1:5], bits)
	return buf
}

func makeVP8XChunk(flags byte, canvasW, canvasH int) []byte {
	var buf [10]byte
	buf[0] = flags
	putUint24LE(buf[4:7], canvasW-1)
	putUint24LE(buf[7:10], canvasH-1)
	return buf[:]
}

func TestDecodeWebPFirstFrame_StillOverPixelLimit(t *testing.T) {
	type chunk = struct {
		tag  string
		data []byte
	}
	// Plain still VP8L declaring 16000x16000 (256M pixels, far over limit).
	oversizedStill := makeRIFFWebP(chunk{tag: "VP8L", data: makeVP8LHeaderChunk(16000, 16000)})
	if _, ok := decodeWebPWithLimit(bytes.NewReader(oversizedStill), maxThumbDecodePixels); ok {
		t.Fatal("decodeWebPWithLimit accepted oversized still VP8L")
	}
	if _, ok := decodeWebPFirstFrame(bytes.NewReader(oversizedStill), maxThumbDecodePixels); ok {
		t.Fatal("decodeWebPFirstFrame accepted oversized still VP8L")
	}

	// Still WebP claiming a tiny VP8X canvas (10x10) with an oversized VP8L bitstream.
	mismatchedStill := makeRIFFWebP(
		chunk{tag: "VP8X", data: makeVP8XChunk(0, 10, 10)},
		chunk{tag: "VP8L", data: makeVP8LHeaderChunk(16000, 16000)},
	)
	if _, ok := decodeWebPFirstFrame(bytes.NewReader(mismatchedStill), maxThumbDecodePixels); ok {
		t.Fatal("decodeWebPFirstFrame accepted still WebP with oversized VP8L behind small VP8X")
	}
}

func TestDecodeWebPFirstFrame_AnimatedFrameOverPixelLimit(t *testing.T) {
	type chunk = struct {
		tag  string
		data []byte
	}
	makeANMF := func(frameW, frameH int, subchunks ...chunk) []byte {
		var anmf [16]byte
		putUint24LE(anmf[6:9], frameW-1)
		putUint24LE(anmf[9:12], frameH-1)
		var buf bytes.Buffer
		buf.Write(anmf[:])
		for _, c := range subchunks {
			buf.WriteString(c.tag)
			var sz [4]byte
			binary.LittleEndian.PutUint32(sz[:], uint32(len(c.data)))
			buf.Write(sz[:])
			buf.Write(c.data)
			if len(c.data)&1 == 1 {
				buf.WriteByte(0)
			}
		}
		return buf.Bytes()
	}

	// Case 1: tiny 10x10 animated canvas, ANMF VP8L frame declares 16000x16000.
	animVP8L := makeRIFFWebP(
		chunk{tag: "VP8X", data: makeVP8XChunk(0x02, 10, 10)},
		chunk{tag: "ANIM", data: make([]byte, 6)},
		chunk{tag: "ANMF", data: makeANMF(16000, 16000,
			chunk{tag: "VP8L", data: makeVP8LHeaderChunk(16000, 16000)},
		)},
	)
	if _, ok := decodeWebPFirstFrame(bytes.NewReader(animVP8L), maxThumbDecodePixels); ok {
		t.Fatal("decodeWebPFirstFrame accepted animated WebP with oversized VP8L frame")
	}

	// Case 2: tiny 10x10 animated canvas, ANMF ALPH+VP8 frame declares 16000x16000.
	// Without DecodeConfig before Decode, webp.Decode would allocate frameW*frameH for ALPH.
	vp8Hdr := []byte{0x00, 0x00, 0x00, 0x9d, 0x01, 0x2a, 0x80, 0x3e, 0x80, 0x3e}
	animAlphaVP8 := makeRIFFWebP(
		chunk{tag: "VP8X", data: makeVP8XChunk(0x12, 10, 10)},
		chunk{tag: "ANIM", data: make([]byte, 6)},
		chunk{tag: "ANMF", data: makeANMF(16000, 16000,
			chunk{tag: "ALPH", data: []byte{0x00}},
			chunk{tag: "VP8 ", data: vp8Hdr},
		)},
	)
	if _, ok := decodeWebPFirstFrame(bytes.NewReader(animAlphaVP8), maxThumbDecodePixels); ok {
		t.Fatal("decodeWebPFirstFrame accepted animated WebP with oversized ALPH+VP8 frame")
	}
}
