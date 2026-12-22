package api

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"io"
	"path/filepath"
	"strings"

	"golang.org/x/image/webp"
)

const maxWebPFrameChunkBytes = 32 << 20 // 32 MiB cap for a single extracted ANMF frame

func isGIFPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".gif")
}

func isWebPPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".webp")
}

// inspectGIF reads a GIF's logical screen dimensions and detects whether it has
// more than one frame, without decompressing any pixel data.
func inspectGIF(r io.ReadSeeker) (width, height int, animated bool, ok bool) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return 0, 0, false, false
	}
	var hdr [13]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, false, false
	}
	sig := string(hdr[:6])
	if sig != "GIF87a" && sig != "GIF89a" {
		return 0, 0, false, false
	}
	width = int(binary.LittleEndian.Uint16(hdr[6:8]))
	height = int(binary.LittleEndian.Uint16(hdr[8:10]))
	if width <= 0 || height <= 0 {
		return 0, 0, false, false
	}
	packed := hdr[10]
	if packed&0x80 != 0 {
		gctSize := 3 * (1 << ((packed & 0x07) + 1))
		if _, err := r.Seek(int64(gctSize), io.SeekCurrent); err != nil {
			return width, height, false, true
		}
	}

	var b [1]byte
	var desc [9]byte
	frames := 0
	for {
		if _, err := io.ReadFull(r, b[:]); err != nil {
			break
		}
		switch b[0] {
		case 0x3B: // trailer
			return width, height, frames > 1, true
		case 0x21: // extension block
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return width, height, frames > 1, true
			}
			if !skipGIFSubBlocks(r) {
				return width, height, frames > 1, true
			}
		case 0x2C: // image descriptor
			frames++
			if frames >= 2 {
				return width, height, true, true
			}
			if _, err := io.ReadFull(r, desc[:]); err != nil {
				return width, height, false, true
			}
			if desc[8]&0x80 != 0 {
				lctSize := 3 * (1 << ((desc[8] & 0x07) + 1))
				if _, err := r.Seek(int64(lctSize), io.SeekCurrent); err != nil {
					return width, height, false, true
				}
			}
			// LZW minimum code size byte
			if _, err := r.Seek(1, io.SeekCurrent); err != nil {
				return width, height, false, true
			}
			if !skipGIFSubBlocks(r) {
				return width, height, false, true
			}
		default:
			return width, height, frames > 1, true
		}
	}
	return width, height, frames > 1, true
}

func skipGIFSubBlocks(r io.ReadSeeker) bool {
	var sz [1]byte
	for {
		if _, err := io.ReadFull(r, sz[:]); err != nil {
			return false
		}
		if sz[0] == 0 {
			return true
		}
		if _, err := r.Seek(int64(sz[0]), io.SeekCurrent); err != nil {
			return false
		}
	}
}

type webPInfo struct {
	width    int
	height   int
	animated bool
}

// parseWebPInfo inspects a RIFF/WEBP container's headers (skipping chunk
// payloads with Seek) to obtain canvas dimensions and whether it is animated.
func parseWebPInfo(r io.ReadSeeker) (webPInfo, bool) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return webPInfo{}, false
	}
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil {
		return webPInfo{}, false
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WEBP" {
		return webPInfo{}, false
	}
	var info webPInfo
	var ch [8]byte
scan:
	for {
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			break
		}
		fourCC := string(ch[0:4])
		size := int64(binary.LittleEndian.Uint32(ch[4:8]))
		padded := size + (size & 1)
		var stop bool
		var ok bool
		info, stop, ok = scanWebPChunk(r, info, fourCC, size, padded)
		if !ok {
			return webPInfo{}, false
		}
		if stop || (info.width > 0 && info.height > 0 && info.animated) {
			break scan
		}
	}
	if info.width <= 0 || info.height <= 0 {
		return webPInfo{}, false
	}
	return info, true
}

func scanWebPChunk(r io.ReadSeeker, info webPInfo, fourCC string, size, padded int64) (webPInfo, bool, bool) {
	seekRest := func(consumed int64) bool {
		if rem := padded - consumed; rem > 0 {
			if _, err := r.Seek(rem, io.SeekCurrent); err != nil {
				return false
			}
		}
		return true
	}
	switch fourCC {
	case "VP8X":
		if size < 10 {
			return info, true, false
		}
		var vp8x [10]byte
		if _, err := io.ReadFull(r, vp8x[:]); err != nil {
			return info, true, true
		}
		if vp8x[0]&0x02 != 0 {
			info.animated = true
		}
		info.width = 1 + uint24LE(vp8x[4:7])
		info.height = 1 + uint24LE(vp8x[7:10])
		return info, !seekRest(10), true
	case "ANIM":
		info.animated = true
		return info, !seekRest(0), true
	case "ANMF":
		info.animated = true
		if info.width == 0 && size >= 16 {
			var anmf [16]byte
			if _, err := io.ReadFull(r, anmf[:]); err == nil {
				info.width = 1 + uint24LE(anmf[6:9])
				info.height = 1 + uint24LE(anmf[9:12])
				return info, info.width > 0 && info.height > 0 || !seekRest(16), true
			}
		}
		return info, !seekRest(0), true
	case "VP8 ":
		if info.width == 0 && size >= 10 {
			var vp8 [10]byte
			if _, err := io.ReadFull(r, vp8[:]); err == nil {
				if vp8[3] == 0x9d && vp8[4] == 0x01 && vp8[5] == 0x2a {
					info.width = int(binary.LittleEndian.Uint16(vp8[6:8]) & 0x3fff)
					info.height = int(binary.LittleEndian.Uint16(vp8[8:10]) & 0x3fff)
				}
				return info, info.width > 0 && info.height > 0 || !seekRest(10), true
			}
		}
		return info, !seekRest(0), true
	case "VP8L":
		if info.width == 0 && size >= 5 {
			var vp8l [5]byte
			if _, err := io.ReadFull(r, vp8l[:]); err == nil {
				if vp8l[0] == 0x2f {
					bits := binary.LittleEndian.Uint32(vp8l[1:5])
					info.width = 1 + int(bits&0x3fff)
					info.height = 1 + int((bits>>14)&0x3fff)
				}
				return info, info.width > 0 && info.height > 0 || !seekRest(5), true
			}
		}
		return info, !seekRest(0), true
	default:
		return info, !seekRest(0), true
	}
}

type webPFirstFrame struct {
	stillWebP []byte
	canvasW   int
	canvasH   int
	frameX    int
	frameY    int
	bg        color.NRGBA
}

// extractWebPFirstFrame pulls the first ANMF frame's sub-chunks (optional ALPH
// plus VP8 or VP8L) out of an animated WebP and wraps them into a standalone
// single-frame RIFF/WEBP image that golang.org/x/image/webp can decode.
func extractWebPFirstFrame(r io.ReadSeeker) (webPFirstFrame, bool) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return webPFirstFrame{}, false
	}
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil {
		return webPFirstFrame{}, false
	}
	if string(riff[0:4]) != "RIFF" || string(riff[8:12]) != "WEBP" {
		return webPFirstFrame{}, false
	}

	var out webPFirstFrame
	var ch [8]byte
	for {
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			return webPFirstFrame{}, false
		}
		fourCC := string(ch[0:4])
		size := int64(binary.LittleEndian.Uint32(ch[4:8]))
		padded := size + (size & 1)
		switch fourCC {
		case "VP8X":
			if size < 10 {
				return webPFirstFrame{}, false
			}
			var vp8x [10]byte
			if _, err := io.ReadFull(r, vp8x[:]); err != nil {
				return webPFirstFrame{}, false
			}
			out.canvasW = 1 + uint24LE(vp8x[4:7])
			out.canvasH = 1 + uint24LE(vp8x[7:10])
			if rem := padded - 10; rem > 0 {
				if _, err := r.Seek(rem, io.SeekCurrent); err != nil {
					return webPFirstFrame{}, false
				}
			}
		case "ANIM":
			if size >= 4 {
				var anim [4]byte
				if _, err := io.ReadFull(r, anim[:]); err != nil {
					return webPFirstFrame{}, false
				}
				// ANIM background color is stored as B, G, R, A.
				out.bg = color.NRGBA{R: anim[2], G: anim[1], B: anim[0], A: anim[3]}
				if rem := padded - 4; rem > 0 {
					if _, err := r.Seek(rem, io.SeekCurrent); err != nil {
						return webPFirstFrame{}, false
					}
				}
			} else if _, err := r.Seek(padded, io.SeekCurrent); err != nil {
				return webPFirstFrame{}, false
			}
		case "ANMF":
			if size < 16 || size > maxWebPFrameChunkBytes {
				return webPFirstFrame{}, false
			}
			anmfData := make([]byte, size)
			if _, err := io.ReadFull(r, anmfData); err != nil {
				return webPFirstFrame{}, false
			}
			out.frameX = 2 * uint24LE(anmfData[0:3])
			out.frameY = 2 * uint24LE(anmfData[3:6])
			frameW := 1 + uint24LE(anmfData[6:9])
			frameH := 1 + uint24LE(anmfData[9:12])
			if frameW <= 0 || frameH <= 0 {
				return webPFirstFrame{}, false
			}
			if out.canvasW <= 0 {
				out.canvasW = frameW
			}
			if out.canvasH <= 0 {
				out.canvasH = frameH
			}
			still, ok := wrapWebPFrameSubchunks(anmfData[16:], frameW, frameH)
			if !ok {
				return webPFirstFrame{}, false
			}
			out.stillWebP = still
			return out, true
		default:
			if _, err := r.Seek(padded, io.SeekCurrent); err != nil {
				return webPFirstFrame{}, false
			}
		}
	}
}

func wrapWebPFrameSubchunks(sub []byte, frameW, frameH int) ([]byte, bool) {
	var alphChunk, imgChunk []byte
	for pos := 0; pos+8 <= len(sub); {
		tag := string(sub[pos : pos+4])
		sz := int(binary.LittleEndian.Uint32(sub[pos+4 : pos+8]))
		if sz < 0 || pos+8+sz > len(sub) {
			return nil, false
		}
		end := pos + 8 + sz
		paddedEnd := end
		if sz&1 == 1 {
			if end < len(sub) {
				paddedEnd = end + 1
			}
		}
		switch tag {
		case "ALPH":
			alphChunk = sub[pos:paddedEnd]
		case "VP8 ", "VP8L":
			imgChunk = sub[pos:paddedEnd]
		}
		pos = paddedEnd
	}
	if len(imgChunk) == 0 {
		return nil, false
	}

	var body bytes.Buffer
	body.WriteString("WEBP")
	if len(alphChunk) > 0 && string(imgChunk[0:4]) == "VP8 " {
		// Lossy VP8 with separate ALPH requires a VP8X header with the alpha flag.
		var vp8x [18]byte
		copy(vp8x[0:4], "VP8X")
		binary.LittleEndian.PutUint32(vp8x[4:8], 10)
		vp8x[8] = 0x10 // alpha flag
		putUint24LE(vp8x[12:15], frameW-1)
		putUint24LE(vp8x[15:18], frameH-1)
		body.Write(vp8x[:])
		body.Write(alphChunk)
		if len(alphChunk)&1 == 1 {
			body.WriteByte(0)
		}
	}
	body.Write(imgChunk)
	if len(imgChunk)&1 == 1 {
		body.WriteByte(0)
	}

	out := make([]byte, 8+body.Len())
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(body.Len()))
	copy(out[8:], body.Bytes())
	return out, true
}

func withinPixelLimit(w, h int, pixelLimit int64) bool {
	return w > 0 && h > 0 && pixelLimit > 0 && int64(w) <= pixelLimit/int64(h)
}

// decodeWebPWithLimit checks webp.DecodeConfig against pixelLimit before
// decoding so a small file cannot declare huge frame dimensions (e.g. an ANMF
// frame larger than its VP8X canvas) and trigger a massive allocation.
func decodeWebPWithLimit(r io.ReadSeeker, pixelLimit int64) (image.Image, bool) {
	cfg, err := webp.DecodeConfig(r)
	if err != nil || !withinPixelLimit(cfg.Width, cfg.Height, pixelLimit) {
		return nil, false
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, false
	}
	img, err := webp.Decode(r)
	if err != nil {
		return nil, false
	}
	return img, true
}

func decodeWebPFirstFrame(r io.ReadSeeker, pixelLimit int64) (image.Image, bool) {
	info, ok := parseWebPInfo(r)
	if !ok || !withinPixelLimit(info.width, info.height, pixelLimit) {
		return nil, false
	}
	if !info.animated {
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return nil, false
		}
		return decodeWebPWithLimit(r, pixelLimit)
	}
	frame, ok := extractWebPFirstFrame(r)
	if !ok {
		return nil, false
	}
	img, ok := decodeWebPWithLimit(bytes.NewReader(frame.stillWebP), pixelLimit)
	if !ok {
		return nil, false
	}
	if frame.canvasW > 0 && frame.canvasH > 0 &&
		(frame.frameX != 0 || frame.frameY != 0 || img.Bounds().Dx() != frame.canvasW || img.Bounds().Dy() != frame.canvasH) {
		canvas := image.NewNRGBA(image.Rect(0, 0, frame.canvasW, frame.canvasH))
		if frame.bg.A > 0 {
			draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: frame.bg}, image.Point{}, draw.Src)
		}
		dstRect := image.Rect(frame.frameX, frame.frameY, frame.frameX+img.Bounds().Dx(), frame.frameY+img.Bounds().Dy())
		draw.Draw(canvas, dstRect, img, img.Bounds().Min, draw.Over)
		return canvas, true
	}
	return img, true
}

func decodeGIFFirstFrame(r io.ReadSeeker, pixelLimit int64) (image.Image, bool) {
	width, height, _, ok := inspectGIF(r)
	if !ok || width <= 0 || height <= 0 {
		return nil, false
	}
	if int64(width)*int64(height) > pixelLimit {
		return nil, false
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, false
	}
	// gif.Decode decodes only the first frame, avoiding multi-frame decode bombs.
	img, err := gif.Decode(r)
	if err != nil {
		return nil, false
	}
	return img, true
}

func uint24LE(b []byte) int {
	return int(b[0]) | int(b[1])<<8 | int(b[2])<<16
}

func putUint24LE(b []byte, v int) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
}
