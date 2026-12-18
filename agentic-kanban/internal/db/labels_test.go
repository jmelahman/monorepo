package db

import (
	"slices"
	"testing"
)

func TestLabelsEncodeDecodeRoundTrip(t *testing.T) {
	cases := [][]string{
		nil,
		{"bug"},
		{"bug", "performance"},
		{`with "quotes"`, `back\slash`, "line\nbreak", "tab\there", "unicode-é-😀", "comma,label"},
	}
	for _, want := range cases {
		encoded := encodeLabels(want)
		got, err := parseLabels(encoded)
		if err != nil {
			t.Fatalf("parseLabels(%q): %v", encoded, err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("labels roundtrip = %#v, want %#v (encoded %q)", got, want, encoded)
		}
	}
	if got, err := parseLabels("[]"); err != nil || got != nil {
		t.Fatalf("parseLabels([]) = %#v, %v; want nil", got, err)
	}
	if got, err := parseLabels(` ["a", "b"] `); err != nil || !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("parseLabels spaced = %#v, %v", got, err)
	}
}
