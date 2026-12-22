package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jmelahman/kanban/internal/attachstore"
)

// Fixed width buckets for image thumbnails. Requests snap up to the smallest
// bucket >= the requested width; requests above maxThumbWidth or >= the
// source width serve the original without upscaling.
var thumbWidths = []int{160, 320, 640, 960, 1280}

const (
	maxThumbWidth         = 1280
	defaultThumbCacheCap  = 256 << 20 // 256 MiB
	defaultThumbWorkers   = 2
	maxThumbDecodePixels  = 40_000_000 // ~160 MiB RGBA; fits > 8K UHD
	thumbJPEGQuality      = 82
	racyFileWindow        = 2 * time.Second
	immutableCacheControl = "private, max-age=31536000, immutable"
	shortCacheControl     = "private, max-age=60"
)

// parseThumbWidth parses the optional ?w= query parameter into a fixed width
// bucket. An empty value or a value above maxThumbWidth returns (0, true),
// meaning "serve the original". Non-numeric or non-positive values return
// (0, false).
func parseThumbWidth(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	w, err := strconv.Atoi(raw)
	if err != nil || w <= 0 {
		return 0, false
	}
	if w > maxThumbWidth {
		return 0, true
	}
	for _, b := range thumbWidths {
		if w <= b {
			return b, true
		}
	}
	return 0, true
}

type imageIdentity struct {
	size        int64
	modTimeNano int64
	inode       uint64
}

func statIdentity(fi os.FileInfo) imageIdentity {
	var ino uint64
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		ino = st.Ino
	}
	return imageIdentity{
		size:        fi.Size(),
		modTimeNano: fi.ModTime().UnixNano(),
		inode:       ino,
	}
}

type imageMeta struct {
	id          imageIdentity
	width       int
	height      int
	token       string // 12-hex content hash used in URL ?v=
	contentHash string // full 24-hex SHA-256 prefix when computed from bytes
}

type thumbEntry struct {
	name     string // filename within cache dir, e.g. "<hash>-w320.jpg"
	size     int64
	lastUsed time.Time
}

type thumbFlight struct {
	done chan struct{}
	data []byte
	ext  string
	ok   bool
}

type thumbCache struct {
	dir             string
	maxBytes        int64
	maxWorkers      int
	maxDecodePixels int64
	now             func() time.Time

	semOnce sync.Once
	sem     chan struct{}

	inflightMu sync.Mutex
	inflight   map[string]*thumbFlight

	metaMu sync.Mutex
	meta   map[string]imageMeta

	lruMu      sync.Mutex
	indexed    bool
	lru        map[string]thumbEntry
	totalBytes int64
}

func newThumbCache(dataDir string) *thumbCache {
	var dir string
	if dataDir != "" {
		dir = filepath.Join(dataDir, "thumbs")
	}
	return &thumbCache{
		dir:             dir,
		maxBytes:        defaultThumbCacheCap,
		maxWorkers:      defaultThumbWorkers,
		maxDecodePixels: maxThumbDecodePixels,
		now:             time.Now,
	}
}

func (c *thumbCache) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *thumbCache) semaphore() chan struct{} {
	c.semOnce.Do(func() {
		n := c.maxWorkers
		if n <= 0 {
			n = defaultThumbWorkers
		}
		c.sem = make(chan struct{}, n)
	})
	return c.sem
}

func (c *thumbCache) decodePixelLimit() int64 {
	if c != nil && c.maxDecodePixels > 0 {
		return c.maxDecodePixels
	}
	return maxThumbDecodePixels
}

func (c *thumbCache) cacheCap() int64 {
	if c != nil && c.maxBytes > 0 {
		return c.maxBytes
	}
	return defaultThumbCacheCap
}

// isRacy reports whether fi's modification time is recent enough that a
// same-size overwrite could share the same filesystem timestamp tick.
func (c *thumbCache) isRacy(fi os.FileInfo) bool {
	age := c.clock().Sub(fi.ModTime())
	return age < racyFileWindow && age > -racyFileWindow
}

// inspect returns the image's pixel dimensions (0, 0 when unreadable) and a
// 12-hex content token for cache-busting ?v= query parameters.
// Stored attachments reuse their content-hash filename when not racy, avoiding
// reading hundreds of megabytes on a cold Progress list request.
func (c *thumbCache) inspect(path string, fi os.FileInfo, store attachstore.Store) (width, height int, token string) {
	if c == nil {
		return 0, 0, ""
	}
	id := statIdentity(fi)
	racy := c.isRacy(fi)
	if !racy {
		c.metaMu.Lock()
		m, ok := c.meta[path]
		c.metaMu.Unlock()
		if ok && m.id == id && m.token != "" {
			return m.width, m.height, m.token
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return 0, 0, ""
	}
	defer func() { _ = f.Close() }()

	if cfg, _, err := image.DecodeConfig(f); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		width, height = cfg.Width, cfg.Height
	}

	var contentHash string
	if !racy {
		if h := store.ContentHash(path); h != "" {
			token = h
		}
	}
	if token == "" {
		if _, err := f.Seek(0, io.SeekStart); err == nil {
			if sum, err := sha256Reader(f); err == nil {
				contentHash = sum[:24]
				token = sum[:12]
			}
		}
	}

	if !racy && token != "" {
		c.metaMu.Lock()
		if c.meta == nil {
			c.meta = make(map[string]imageMeta)
		}
		prev := c.meta[path]
		if prev.id != id {
			prev = imageMeta{id: id}
		}
		prev.width = width
		prev.height = height
		prev.token = token
		if contentHash != "" {
			prev.contentHash = contentHash
		}
		c.meta[path] = prev
		c.metaMu.Unlock()
	}
	return width, height, token
}

// contentHashFor returns the 24-hex SHA-256 content hash of path, caching it
// by file identity when the file is not within the racy mtime window.
func (c *thumbCache) contentHashFor(path string, fi os.FileInfo) (string, error) {
	id := statIdentity(fi)
	racy := c.isRacy(fi)
	if !racy {
		c.metaMu.Lock()
		m, ok := c.meta[path]
		c.metaMu.Unlock()
		if ok && m.id == id && m.contentHash != "" {
			return m.contentHash, nil
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	sum, err := sha256Reader(f)
	if err != nil {
		return "", err
	}
	ch := sum[:24]
	if !racy {
		c.metaMu.Lock()
		if c.meta == nil {
			c.meta = make(map[string]imageMeta)
		}
		prev := c.meta[path]
		if prev.id != id {
			prev = imageMeta{id: id}
		}
		prev.contentHash = ch
		if prev.token == "" {
			prev.token = sum[:12]
		}
		c.meta[path] = prev
		c.metaMu.Unlock()
	}
	return ch, nil
}

func sha256Reader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// serve writes a downscaled version of path (sized to bucket) to w and
// returns true. It returns false when no thumbnail should be used (the image
// is already <= bucket wide, cannot be decoded, is animated, exceeds the pixel
// limit, or the thumbnail would be larger than the original), letting the
// caller fall back to serving the original file.
func (c *thumbCache) serve(w http.ResponseWriter, r *http.Request, path string, fi os.FileInfo, bucket int, origSize int64, cacheControl string) bool {
	if c == nil || bucket <= 0 {
		return false
	}
	contentHash, err := c.contentHashFor(path, fi)
	if err != nil {
		return false
	}
	key := fmt.Sprintf("%s-w%d", contentHash, bucket)

	// Fast path: already cached on disk.
	if c.serveFromDisk(w, r, key, cacheControl) {
		return true
	}

	// Singleflight per (contentHash, bucket) so duplicate bursts do one resize.
	c.inflightMu.Lock()
	if c.inflight == nil {
		c.inflight = make(map[string]*thumbFlight)
	}
	if fl, busy := c.inflight[key]; busy {
		c.inflightMu.Unlock()
		select {
		case <-fl.done:
			if fl.ok {
				w.Header().Set("Cache-Control", cacheControl)
				http.ServeContent(w, r, key+fl.ext, fi.ModTime(), bytes.NewReader(fl.data))
				return true
			}
			// Winner may have populated disk via a pre-flight race check.
			return c.serveFromDisk(w, r, key, cacheControl)
		case <-r.Context().Done():
			return true
		}
	}
	fl := &thumbFlight{done: make(chan struct{})}
	c.inflight[key] = fl
	c.inflightMu.Unlock()

	defer func() {
		c.inflightMu.Lock()
		delete(c.inflight, key)
		c.inflightMu.Unlock()
		close(fl.done)
	}()

	// Bound concurrent decode/resize operations.
	sem := c.semaphore()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-r.Context().Done():
		return true
	}

	// Another request may have populated disk just before we entered flight.
	if c.serveFromDisk(w, r, key, cacheControl) {
		fl.ok = false
		return true
	}

	data, ext, ok := c.generate(path, bucket, origSize)
	if !ok {
		return false
	}
	c.storeOnDisk(key, ext, data)
	fl.data = data
	fl.ext = ext
	fl.ok = true

	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, key+ext, fi.ModTime(), bytes.NewReader(data))
	return true
}

func (c *thumbCache) ensureIndexLocked() {
	if c.indexed || c.dir == "" {
		return
	}
	c.indexed = true
	c.lru = make(map[string]thumbEntry)
	c.totalBytes = 0
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") || de.IsDir() {
			continue
		}
		fi, err := de.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		key := strings.TrimSuffix(name, filepath.Ext(name))
		c.lru[key] = thumbEntry{name: name, size: fi.Size(), lastUsed: fi.ModTime()}
		c.totalBytes += fi.Size()
	}
}

func (c *thumbCache) serveFromDisk(w http.ResponseWriter, r *http.Request, key, cacheControl string) bool {
	if c.dir == "" {
		return false
	}
	for _, ext := range []string{".jpg", ".png"} {
		name := key + ext
		full := filepath.Join(c.dir, name)
		f, err := os.Open(full)
		if err != nil {
			continue
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			_ = f.Close()
			continue
		}
		c.touchLRU(key, name, fi.Size())
		w.Header().Set("Cache-Control", cacheControl)
		http.ServeContent(w, r, name, fi.ModTime(), f)
		_ = f.Close()
		return true
	}
	return false
}

func (c *thumbCache) touchLRU(key, name string, size int64) {
	now := c.clock()
	c.lruMu.Lock()
	c.ensureIndexLocked()
	if cur, ok := c.lru[key]; ok {
		cur.lastUsed = now
		c.lru[key] = cur
	} else {
		c.lru[key] = thumbEntry{name: name, size: size, lastUsed: now}
		c.totalBytes += size
	}
	c.lruMu.Unlock()
}

func (c *thumbCache) storeOnDisk(key, ext string, data []byte) {
	if c.dir == "" {
		return
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return
	}
	name := key + ext
	dst := filepath.Join(c.dir, name)
	tmp, err := os.CreateTemp(c.dir, ".thumb-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return
	}
	cleanup = false

	now := c.clock()
	size := int64(len(data))
	capBytes := c.cacheCap()

	c.lruMu.Lock()
	c.ensureIndexLocked()
	if prev, ok := c.lru[key]; ok {
		c.totalBytes -= prev.size
		if prev.name != name {
			_ = os.Remove(filepath.Join(c.dir, prev.name))
		}
	}
	c.lru[key] = thumbEntry{name: name, size: size, lastUsed: now}
	c.totalBytes += size

	var evict []string
	if c.totalBytes > capBytes && len(c.lru) > 1 {
		type candidate struct {
			key   string
			entry thumbEntry
		}
		cands := make([]candidate, 0, len(c.lru)-1)
		for k, e := range c.lru {
			if k == key {
				continue
			}
			cands = append(cands, candidate{key: k, entry: e})
		}
		sort.Slice(cands, func(i, j int) bool {
			return cands[i].entry.lastUsed.Before(cands[j].entry.lastUsed)
		})
		for _, cand := range cands {
			if c.totalBytes <= capBytes {
				break
			}
			c.totalBytes -= cand.entry.size
			delete(c.lru, cand.key)
			evict = append(evict, cand.entry.name)
		}
	}
	c.lruMu.Unlock()

	for _, victim := range evict {
		_ = os.Remove(filepath.Join(c.dir, victim))
	}
}

func (c *thumbCache) generate(path string, bucket int, origSize int64) (data []byte, ext string, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", false
	}
	defer func() { _ = f.Close() }()

	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return nil, "", false
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width <= bucket {
		return nil, "", false
	}
	if int64(cfg.Width)*int64(cfg.Height) > c.decodePixelLimit() {
		return nil, "", false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", false
	}

	var src image.Image
	if format == "gif" {
		// Fall back to the original for GIFs so animated files keep animating
		// and multi-frame decode bombs cannot bypass the single-frame pixel cap.
		return nil, "", false
	}
	src, _, err = image.Decode(f)
	if err != nil {
		if errors.Is(err, image.ErrFormat) {
			return nil, "", false
		}
		return nil, "", false
	}
	if src.Bounds().Dx() <= bucket {
		return nil, "", false
	}

	dst := downscaleBox(src, bucket)
	var buf bytes.Buffer
	if isOpaque(dst) {
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: thumbJPEGQuality}); err != nil {
			return nil, "", false
		}
		ext = ".jpg"
	} else {
		if err := png.Encode(&buf, dst); err != nil {
			return nil, "", false
		}
		ext = ".png"
	}
	if origSize > 0 && int64(buf.Len()) >= origSize {
		return nil, "", false
	}
	return buf.Bytes(), ext, true
}

func isOpaque(img *image.NRGBA) bool {
	pix := img.Pix
	for i := 3; i < len(pix); i += 4 {
		if pix[i] != 255 {
			return false
		}
	}
	return true
}

// downscaleBox resizes src down to targetW pixels wide (keeping aspect ratio)
// using an area-averaging box filter over premultiplied RGBA. It uses O(targetW)
// working memory and never reads a source row more than twice at band edges.
func downscaleBox(src image.Image, targetW int) *image.NRGBA {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if targetW >= srcW || srcW <= 0 || srcH <= 0 {
		out := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		for y := range srcH {
			for x := range srcW {
				out.Set(x, y, color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)))
			}
		}
		return out
	}
	dstW := targetW
	dstH := max(1, int(math.Round(float64(srcH)*float64(dstW)/float64(srcW))))
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	// Precompute horizontal span weights for each destination column.
	type span struct {
		start, end int
		wStart     float64
		wEnd       float64
	}
	xScale := float64(srcW) / float64(dstW)
	xSpans := make([]span, dstW)
	for dx := range dstW {
		fx0 := float64(dx) * xScale
		fx1 := float64(dx+1) * xScale
		s := int(math.Floor(fx0))
		e := min(int(math.Ceil(fx1)), srcW)
		ws := float64(s+1) - fx0
		if e == s+1 {
			ws = fx1 - fx0
		}
		we := fx1 - float64(e-1)
		if e == s+1 {
			we = ws
		}
		xSpans[dx] = span{start: s, end: e, wStart: ws, wEnd: we}
	}

	// Row accumulators for premultiplied R, G, B, A (values in [0, 1]).
	accR := make([]float64, dstW)
	accG := make([]float64, dstW)
	accB := make([]float64, dstW)
	accA := make([]float64, dstW)

	// Per-source-row RGBA cache in [0, 1] premultiplied.
	rowR := make([]float64, srcW)
	rowG := make([]float64, srcW)
	rowB := make([]float64, srcW)
	rowA := make([]float64, srcW)
	const inv65535 = 1.0 / 65535.0

	yScale := float64(srcH) / float64(dstH)
	for dy := range dstH {
		clear(accR)
		clear(accG)
		clear(accB)
		clear(accA)

		fy0 := float64(dy) * yScale
		fy1 := float64(dy+1) * yScale
		sy0 := int(math.Floor(fy0))
		sy1 := min(int(math.Ceil(fy1)), srcH)
		var wySum float64
		for sy := sy0; sy < sy1; sy++ {
			wy := 1.0
			if sy1 == sy0+1 {
				wy = fy1 - fy0
			} else if sy == sy0 {
				wy = float64(sy0+1) - fy0
			} else if sy == sy1-1 {
				wy = fy1 - float64(sy1-1)
			}
			wySum += wy
			readPremulRow(src, b.Min.X, b.Min.Y+sy, srcW, rowR, rowG, rowB, rowA, inv65535)
			for dx := range dstW {
				sp := xSpans[dx]
				var sr, sg, sb, sa, wxSum float64
				if sp.end == sp.start+1 {
					sr = rowR[sp.start] * sp.wStart
					sg = rowG[sp.start] * sp.wStart
					sb = rowB[sp.start] * sp.wStart
					sa = rowA[sp.start] * sp.wStart
					wxSum = sp.wStart
				} else {
					sr = rowR[sp.start] * sp.wStart
					sg = rowG[sp.start] * sp.wStart
					sb = rowB[sp.start] * sp.wStart
					sa = rowA[sp.start] * sp.wStart
					wxSum = sp.wStart
					for sx := sp.start + 1; sx < sp.end-1; sx++ {
						sr += rowR[sx]
						sg += rowG[sx]
						sb += rowB[sx]
						sa += rowA[sx]
						wxSum += 1.0
					}
					last := sp.end - 1
					sr += rowR[last] * sp.wEnd
					sg += rowG[last] * sp.wEnd
					sb += rowB[last] * sp.wEnd
					sa += rowA[last] * sp.wEnd
					wxSum += sp.wEnd
				}
				scale := wy / wxSum
				accR[dx] += sr * scale
				accG[dx] += sg * scale
				accB[dx] += sb * scale
				accA[dx] += sa * scale
			}
		}
		invY := 1.0 / wySum
		off := dst.PixOffset(0, dy)
		for dx := range dstW {
			a := accA[dx] * invY
			var r, g, bl float64
			if a > 1e-6 {
				invA := invY / a
				r = accR[dx] * invA
				g = accG[dx] * invA
				bl = accB[dx] * invA
			}
			dst.Pix[off+dx*4+0] = clampU8(r * 255.0)
			dst.Pix[off+dx*4+1] = clampU8(g * 255.0)
			dst.Pix[off+dx*4+2] = clampU8(bl * 255.0)
			dst.Pix[off+dx*4+3] = clampU8(a * 255.0)
		}
	}
	return dst
}

func readPremulRow(src image.Image, minX, y, w int, rr, rg, rb, ra []float64, inv65535 float64) {
	switch im := src.(type) {
	case *image.NRGBA:
		const inv255 = 1.0 / 255.0
		off := im.PixOffset(minX, y)
		for x := range w {
			p := im.Pix[off+x*4:]
			a := float64(p[3]) * inv255
			rr[x] = float64(p[0]) * inv255 * a
			rg[x] = float64(p[1]) * inv255 * a
			rb[x] = float64(p[2]) * inv255 * a
			ra[x] = a
		}
	case *image.RGBA:
		const inv255 = 1.0 / 255.0
		off := im.PixOffset(minX, y)
		for x := range w {
			p := im.Pix[off+x*4:]
			rr[x] = float64(p[0]) * inv255
			rg[x] = float64(p[1]) * inv255
			rb[x] = float64(p[2]) * inv255
			ra[x] = float64(p[3]) * inv255
		}
	case *image.YCbCr:
		const inv255 = 1.0 / 255.0
		for x := range w {
			yi := im.YOffset(minX+x, y)
			ci := im.COffset(minX+x, y)
			r, g, b := color.YCbCrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
			rr[x] = float64(r) * inv255
			rg[x] = float64(g) * inv255
			rb[x] = float64(b) * inv255
			ra[x] = 1.0
		}
	default:
		for x := range w {
			r, g, b, a := src.At(minX+x, y).RGBA()
			rr[x] = float64(r) * inv65535
			rg[x] = float64(g) * inv65535
			rb[x] = float64(b) * inv65535
			ra[x] = float64(a) * inv65535
		}
	}
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
