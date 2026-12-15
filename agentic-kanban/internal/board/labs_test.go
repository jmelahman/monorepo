package board

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLabsListGetAndRender(t *testing.T) {
	root := t.TempDir()
	s, err := Init(root, Board{Name: "Test", Columns: []string{"Todo"}})
	if err != nil {
		t.Fatal(err)
	}

	// No labs dir -> empty list, no error.
	labs, err := s.ListLabs()
	if err != nil || len(labs) != 0 {
		t.Fatalf("empty ListLabs = %v, %v", labs, err)
	}

	labsDir := filepath.Join(root, Dir, "labs")
	if err := os.MkdirAll(labsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	spec := `{
		"title": "Sun lighting",
		"resource": "gpu",
		"command": "render --angle {angle} --preset {preset} --bloom={bloom}",
		"shots": ["out/*.png"],
		"params": [
			{"name": "angle", "label": "Sun angle", "type": "number", "min": 0, "max": 90, "step": 5, "default": 35},
			{"name": "preset", "type": "enum", "options": ["dawn", "o'clock", "dusk"], "default": "dawn"},
			{"name": "bloom", "type": "bool", "default": true}
		]
	}`
	if err := os.WriteFile(filepath.Join(labsDir, "lighting.json"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}

	labs, err = s.ListLabs()
	if err != nil || len(labs) != 1 || labs[0].Name != "lighting" {
		t.Fatalf("ListLabs = %+v, %v", labs, err)
	}
	if labs[0].Params[0].Label != "Sun angle" {
		t.Errorf("Params[0].Label = %q, want %q", labs[0].Params[0].Label, "Sun angle")
	}
	if labs[0].Params[1].Label != "" {
		t.Errorf("Params[1].Label = %q, want empty", labs[0].Params[1].Label)
	}

	// Defaults work.
	cmd, err := labs[0].RenderCommand(nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "render --angle 35 --preset 'dawn' --bloom=true"; cmd != want {
		t.Errorf("cmd = %q, want %q", cmd, want)
	}

	// Single quote in allowed enum option is safely escaped.
	cmd, err = labs[0].RenderCommand(map[string]any{
		"angle":  45.5,
		"preset": "o'clock",
		"bloom":  false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := `render --angle 45.5 --preset 'o'\''clock' --bloom=false`; cmd != want {
		t.Errorf("cmd = %q, want %q", cmd, want)
	}

	// Validation rejects out-of-range, injection, wrong type, unknown param.
	badCases := []map[string]any{
		{"angle": 120.0},
		{"angle": -1.0},
		{"angle": "35; rm -rf /"},
		{"preset": "dawn; touch /tmp/pwn"},
		{"bloom": "true"},
		{"extra": 1},
	}
	for _, vals := range badCases {
		if _, err := labs[0].RenderCommand(vals); err == nil {
			t.Errorf("RenderCommand(%v) succeeded, want error", vals)
		}
	}

	// Path traversal in lab name is rejected.
	if _, err := s.GetLab("../board"); err == nil {
		t.Errorf("GetLab(../board) succeeded, want error")
	}
}
