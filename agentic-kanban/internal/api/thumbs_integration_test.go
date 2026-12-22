package api_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
)

func makeTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(123456789) ^ (uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B))
	next := func() int {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		return int(state%31) - 15
	}
	for y := range h {
		for x := range w {
			n := next()
			clamp := func(v int) uint8 {
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(v)
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: clamp(int(c.R) + (x*40)/max(1, w) + n),
				G: clamp(int(c.G) + (y*40)/max(1, h) + n),
				B: clamp(int(c.B) + ((x+y)*20)/max(1, w+h) + n),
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

func makeTestJPEG(t *testing.T, w, h int, base uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((int(base) + x*3 + y*5) % 256),
				G: uint8((int(base) + x*7 + y*2) % 256),
				B: uint8((int(base) + x*2 + y*11) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readRespBody(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAttachmentThumbnails_SizesAccessFallbackAndCaching(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Thumbs")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Thumbs", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Shots", Column: "Doing"}, "user")
	if err != nil {
		t.Fatal(err)
	}

	largePNG := makeTestPNG(t, 1200, 675, color.NRGBA{R: 40, G: 120, B: 200, A: 255})
	alphaPNG := makeTestPNG(t, 800, 400, color.NRGBA{R: 200, G: 50, B: 50, A: 128})
	smallPNG := makeTestPNG(t, 200, 100, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	largeJPG := makeTestJPEG(t, 1000, 500, 20)
	gifBytes := makeTestGIF(t, 800, 400)
	webpBytes := []byte("RIFF\x14\x00\x00\x00WEBPVP8 \x08\x00\x00\x00corruptwebp")
	corruptBytes := []byte("not-actually-a-png")
	txtBytes := []byte("secret")

	files := []struct {
		name    string
		data    []byte
		caption string
	}{
		{"large.png", largePNG, "Large"},
		{"alpha.png", alphaPNG, "Alpha"},
		{"small.png", smallPNG, "Small"},
		{"large.jpg", largeJPG, "Photo"},
		{"anim.gif", gifBytes, "Anim"},
		{"shot.webp", webpBytes, "WebP"},
		{"corrupt.png", corruptBytes, "Corrupt"},
		{"notes.txt", txtBytes, "Text"},
	}
	for _, f := range files {
		p := filepath.Join(e.repoPath, f.name)
		if err := os.WriteFile(p, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Attach(tk.Slug, board.Attachment{Path: p, Caption: f.caption}, "user"); err != nil {
			t.Fatal(err)
		}
	}

	progress := decodeJSON[[]api.ProgressStill](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	byCaption := map[string]api.ProgressStill{}
	for _, s := range progress {
		byCaption[s.Caption] = s
	}
	if s := byCaption["Large"]; s.Width != 1200 || s.Height != 675 || len(s.Hash) != 12 {
		t.Fatalf("Large progress metadata = %+v, want 1200x675 with 12-hex hash", s)
	}
	if s := byCaption["Photo"]; s.Width != 1000 || s.Height != 500 || len(s.Hash) != 12 {
		t.Fatalf("Photo progress metadata = %+v, want 1000x500 with 12-hex hash", s)
	}

	base := fmt.Sprintf("/api/boards/%d/files/%s/attachments", b.ID, tk.Slug)

	// Invalid ?w= returns 400.
	assertStatus(t, e.get(base+"/0?w=0"), http.StatusBadRequest)
	assertStatus(t, e.get(base+"/0?w=-5"), http.StatusBadRequest)
	assertStatus(t, e.get(base+"/0?w=wide"), http.StatusBadRequest)

	// Same access checks apply when ?w= is set.
	assertStatus(t, e.get(base+"/7?w=160"), http.StatusForbidden)
	assertStatus(t, e.get(base+"/99?w=160"), http.StatusNotFound)
	assertStatus(t, e.get(fmt.Sprintf("/api/boards/%d/files/bad..slug/attachments/0?w=160", b.ID)), http.StatusBadRequest)

	const wantImmutable = "private, max-age=31536000, immutable"
	const wantShort = "private, max-age=60"

	// Snaps requested width 200 -> bucket 320, encodes opaque PNG thumb as smaller JPEG.
	largeHash := byCaption["Large"].Hash
	resp := e.get(base + "/0?w=200&v=" + largeHash)
	assertStatus(t, resp, http.StatusOK)
	if cc := resp.Header.Get("Cache-Control"); cc != wantImmutable {
		t.Errorf("matching ?v= Cache-Control = %q, want %q", cc, wantImmutable)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/jpeg") {
		t.Errorf("opaque thumb Content-Type = %q, want image/jpeg", ct)
	}
	body := readRespBody(t, resp)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("decode thumb: %v", err)
	}
	if cfg.Width != 320 || cfg.Height != 180 {
		t.Errorf("thumb size = %dx%d, want 320x180", cfg.Width, cfg.Height)
	}
	if len(body) >= len(largePNG) {
		t.Errorf("thumb bytes = %d, want < original %d", len(body), len(largePNG))
	}

	// Missing or mismatched ?v= gets short Cache-Control (never immutable).
	respNoV := e.get(base + "/0?w=200")
	assertStatus(t, respNoV, http.StatusOK)
	if cc := respNoV.Header.Get("Cache-Control"); cc != wantShort {
		t.Errorf("no ?v= Cache-Control = %q, want %q", cc, wantShort)
	}
	_ = respNoV.Body.Close()

	respBadV := e.get(base + "/0?w=200&v=deadbeef0000")
	assertStatus(t, respBadV, http.StatusOK)
	if cc := respBadV.Header.Get("Cache-Control"); cc != wantShort {
		t.Errorf("mismatched ?v= Cache-Control = %q, want %q", cc, wantShort)
	}
	_ = respBadV.Body.Close()

	// Original with matching ?v= gets immutable Cache-Control and exact bytes.
	respOrig := e.get(base + "/0?v=" + largeHash)
	assertStatus(t, respOrig, http.StatusOK)
	if cc := respOrig.Header.Get("Cache-Control"); cc != wantImmutable {
		t.Errorf("original matching ?v= Cache-Control = %q, want %q", cc, wantImmutable)
	}
	if !bytes.Equal(readRespBody(t, respOrig), largePNG) {
		t.Errorf("original bytes changed")
	}

	// Width > maxThumbWidth serves original.
	respBig := e.get(base + "/0?w=2048")
	assertStatus(t, respBig, http.StatusOK)
	if !bytes.Equal(readRespBody(t, respBig), largePNG) {
		t.Errorf("?w=2048 should serve original bytes")
	}

	// Transparent PNG thumbnail stays PNG to preserve alpha.
	respAlpha := e.get(base + "/1?w=320")
	assertStatus(t, respAlpha, http.StatusOK)
	if ct := respAlpha.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Errorf("alpha thumb Content-Type = %q, want image/png", ct)
	}
	alphaCfg, _, err := image.DecodeConfig(bytes.NewReader(readRespBody(t, respAlpha)))
	if err != nil {
		t.Fatalf("decode alpha thumb: %v", err)
	}
	if alphaCfg.Width != 320 || alphaCfg.Height != 160 {
		t.Errorf("alpha thumb size = %dx%d, want 320x160", alphaCfg.Width, alphaCfg.Height)
	}

	// Never upscale: 200px wide image requested at w=640 returns original bytes.
	respSmall := e.get(base + "/2?w=640")
	assertStatus(t, respSmall, http.StatusOK)
	if !bytes.Equal(readRespBody(t, respSmall), smallPNG) {
		t.Errorf("small image should not be upscaled")
	}

	// JPEG downscales cleanly.
	respJPG := e.get(base + "/3?w=320")
	assertStatus(t, respJPG, http.StatusOK)
	jpgCfg, _, err := image.DecodeConfig(bytes.NewReader(readRespBody(t, respJPG)))
	if err != nil {
		t.Fatalf("decode jpg thumb: %v", err)
	}
	if jpgCfg.Width != 320 || jpgCfg.Height != 160 {
		t.Errorf("jpg thumb size = %dx%d, want 320x160", jpgCfg.Width, jpgCfg.Height)
	}

	// Fallbacks: GIF, WebP, and corrupt PNG all serve original bytes cleanly.
	for _, tc := range []struct {
		idx  int
		want []byte
		name string
	}{
		{4, gifBytes, "gif"},
		{5, webpBytes, "webp"},
		{6, corruptBytes, "corrupt"},
	} {
		r := e.get(fmt.Sprintf("%s/%d?w=320", base, tc.idx))
		assertStatus(t, r, http.StatusOK)
		if !bytes.Equal(readRespBody(t, r), tc.want) {
			t.Errorf("%s fallback did not return original bytes", tc.name)
		}
	}
}

func TestAttachmentThumbnail_ReplacedFileNeverServesOld(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Replace")
	fs, err := board.Init(e.repoPath, board.Board{Name: "Replace", Columns: []string{"Doing"}})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Replace", Column: "Doing"}, "user")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(e.repoPath, "shot.png")
	red := makeTestPNG(t, 640, 360, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	blue := makeTestPNG(t, 640, 360, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
	if err := os.WriteFile(path, red, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Attach(tk.Slug, board.Attachment{Path: path, Caption: "Hero"}, "user"); err != nil {
		t.Fatal(err)
	}

	p1 := decodeJSON[[]api.ProgressStill](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	if len(p1) != 1 || p1[0].Hash == "" {
		t.Fatalf("unexpected progress: %+v", p1)
	}
	url := fmt.Sprintf("/api/boards/%d/files/%s/attachments/0", b.ID, tk.Slug)
	firstThumb := readRespBody(t, e.get(url+"?w=160&v="+p1[0].Hash))
	firstImg, _, err := image.Decode(bytes.NewReader(firstThumb))
	if err != nil {
		t.Fatal(err)
	}
	r1, _, b1, _ := firstImg.At(0, 0).RGBA()

	// Overwrite in place immediately (same path, inside racy mtime window).
	if err := os.WriteFile(path, blue, 0o644); err != nil {
		t.Fatal(err)
	}
	p2 := decodeJSON[[]api.ProgressStill](t, e.get(fmt.Sprintf("/api/boards/%d/progress", b.ID)))
	if p2[0].Hash == p1[0].Hash {
		t.Fatalf("hash did not change after replacing file: %q", p2[0].Hash)
	}

	// Even requesting the OLD ?v= hash must serve the NEW thumbnail without immutable caching.
	oldURLResp := e.get(url + "?w=160&v=" + p1[0].Hash)
	assertStatus(t, oldURLResp, http.StatusOK)
	if cc := oldURLResp.Header.Get("Cache-Control"); cc != "private, max-age=60" {
		t.Errorf("stale ?v= Cache-Control = %q, want private, max-age=60", cc)
	}
	secondThumb := readRespBody(t, oldURLResp)
	secondImg, _, err := image.Decode(bytes.NewReader(secondThumb))
	if err != nil {
		t.Fatal(err)
	}
	r2, _, b2, _ := secondImg.At(0, 0).RGBA()
	if r2 == r1 && b2 == b1 {
		t.Errorf("thumbnail after replace still matched old pixel color (%d,%d)", r1, b1)
	}
}
