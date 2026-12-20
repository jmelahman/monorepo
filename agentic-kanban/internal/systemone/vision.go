package systemone

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // register JPEG for image.DecodeConfig
	_ "image/png"  // register PNG for image.DecodeConfig
)

// MaxImageBytes is the per-image decoded byte limit for Clef.
const MaxImageBytes = 4 << 20

// AskStills sends exactly two embedded images, reference first and candidate
// second. Only call this after the user explicitly opts into hosted vision.
func (c *Clef) AskStills(ctx context.Context, state string, questions []Question, reference, candidate []byte) (Result, error) {
	images := make([]string, 0, 2)
	for i, data := range [][]byte{reference, candidate} {
		url, err := stillDataURL(data)
		if err != nil {
			return nil, fmt.Errorf("still %d: %w", i+1, err)
		}
		images = append(images, url)
	}
	return c.ask(ctx, state, questions, images)
}

func stillDataURL(data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxImageBytes {
		return "", errors.New("image must be non-empty and at most 4 MiB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return "", errors.New("expected a PNG or JPEG image")
	}
	const maxPixels = 16_000_000
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxPixels/cfg.Height {
		return "", errors.New("image exceeds the 16 megapixel limit")
	}
	return "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}
