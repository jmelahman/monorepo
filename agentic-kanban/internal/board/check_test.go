package board

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestCheckCommandsJSON(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		var c CheckCommands
		if err := json.Unmarshal([]byte(`"go test ./..."`), &c); err != nil {
			t.Fatalf("unmarshal string: %v", err)
		}
		if !slices.Equal(c, CheckCommands{"go test ./..."}) {
			t.Fatalf("got %q", c)
		}
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("marshal single: %v", err)
		}
		if string(data) != `"go test ./..."` {
			t.Fatalf("marshal single = %s, want string", data)
		}
	})

	t.Run("array", func(t *testing.T) {
		var c CheckCommands
		if err := json.Unmarshal([]byte(`["gofmt -l .","go vet ./..."]`), &c); err != nil {
			t.Fatalf("unmarshal array: %v", err)
		}
		want := CheckCommands{"gofmt -l .", "go vet ./..."}
		if !slices.Equal(c, want) {
			t.Fatalf("got %q, want %q", c, want)
		}
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatalf("marshal array: %v", err)
		}
		if string(data) != `["gofmt -l .","go vet ./..."]` {
			t.Fatalf("marshal array = %s", data)
		}
	})

	t.Run("null", func(t *testing.T) {
		c := CheckCommands{"old"}
		if err := json.Unmarshal([]byte(`null`), &c); err != nil {
			t.Fatalf("unmarshal null: %v", err)
		}
		if len(c) != 0 {
			t.Fatalf("got %q, want empty", c)
		}
	})

	for _, bad := range []string{`""`, `"   "`, `123`, `{"cmd":"true"}`, `[1,2]`} {
		t.Run("reject_"+bad, func(t *testing.T) {
			var c CheckCommands
			if err := json.Unmarshal([]byte(bad), &c); err == nil {
				t.Fatalf("unmarshal %s succeeded, want error", bad)
			}
		})
	}
}

func TestBoardValidateDirectorCheck(t *testing.T) {
	root := t.TempDir()
	b := Board{
		Version:  Version,
		Name:     "Check",
		Columns:  []string{"Doing"},
		Director: &Director{Check: CheckCommands{"go test ./...", "  "}},
	}
	if err := b.validate(root); err == nil {
		t.Fatal("validate accepted empty director.check entry")
	}
	b.Director.Check = CheckCommands{"go vet ./...", "go test ./..."}
	if err := b.validate(root); err != nil {
		t.Fatalf("validate rejected valid director.check: %v", err)
	}
}
