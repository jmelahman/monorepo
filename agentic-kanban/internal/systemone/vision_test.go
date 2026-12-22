package systemone

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
)

func encodeStill(t *testing.T, pixel color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.SetRGBA(0, 0, pixel)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestClefAskStillsWire(t *testing.T) {
	t.Setenv("KANBAN_CLEF_TOKEN", "vision-test")
	ref := encodeStill(t, color.RGBA{R: 255, A: 255})
	shot := encodeStill(t, color.RGBA{G: 255, A: 255})
	calls := make(chan struct{}, 4)
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- struct{}{}
		if r.Method != http.MethodPost || r.URL.Path != "/accounts/test/ai/run/@cf/cloudflare/clef-flash" ||
			r.Header.Get("Authorization") != "Bearer vision-test" {
			t.Error("incorrect Clef vision endpoint or credentials")
		}
		var payload clefRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload.Model != "clef-flash" || payload.State != "reference first" ||
			len(payload.Questions) != 1 || payload.Questions["matches"].Type != KindNoul {
			t.Error("unexpected request state or question set")
		}
		if len(payload.Images) != 2 {
			t.Errorf("got %d embedded images, want two", len(payload.Images))
		} else {
			for i, data := range [][]byte{ref, shot} {
				want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
				if payload.Images[i] != want {
					t.Errorf("image %d sent incorrectly or out of order", i)
				}
			}
		}
		fmt.Fprint(w, `{"success":true,"result":{"answers":{"matches":{"type":"noul","noul":0.85}}}}`)
	}))
	defer srv.Close()
	c := newClef(srv.URL, "test", "clef-flash", srv.Client())
	q := []Question{{ID: "matches", Type: KindNoul, Instructions: "Do the stills match?"}}
	result, err := c.AskStills(t.Context(), "reference first", q, ref, shot)
	if err != nil || result["matches"].Noul != 0.85 {
		t.Fatalf("result = %v, err = %v", result, err)
	}
	for _, invalid := range [][]byte{nil, []byte("not an image"), make([]byte, MaxImageBytes+1)} {
		if _, err := c.AskStills(t.Context(), "reference first", q, ref, invalid); err == nil {
			t.Error("invalid image accepted")
		}
	}
	if len(calls) != 1 {
		t.Errorf("sent %d requests, want only one", len(calls))
	}
}

func TestFixtureKevRejectsNonFixtureEndpoints(t *testing.T) {
	for _, endpoint := range []string{
		"http://127.0.0.1:7474/v1/systemone",
		"http://[::1]:7474/v1/systemone",
		"http://example.com:8085/v1/systemone",
		"http://127.0.0.1:8085/api/boards",
	} {
		if _, err := NewFixtureKev(endpoint); err == nil {
			t.Errorf("accepted %q", endpoint)
		}
	}
}
